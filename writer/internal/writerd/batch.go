package writerd

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	sealv1alpha1 "atoom.id/blocks/seal/gen/atoom/seal/v1alpha1"
	"atoom.id/common/refusal"
	transportv1alpha1 "atoom.id/transport/gen/atoom/transport/v1alpha1"

	audit "github.com/truvity/audit/emitter"
)

// accepted is a message that passed the checks, with the tenant it is sealed under ("" for the scope's own), its security record
// and its usage events.
type accepted struct {
	d      *transportv1alpha1.Delivery
	info   recordInfo
	tenant string
	rec    []byte       // the security record: the payload, or the record of its envelope
	usage  []usageEvent // its usage events; none for a bare record
}

// processBatch handles one batch of deliveries to the end (sortAndWrite). When the seal host answers that the evidence keys of a tenant
// are erased, the batch is sorted again, now with that tenant known, and its messages are refused as any other (record 0048): they can
// never be sealed, and must not stop the log for the others. Each turn learns one tenant more, so the turns end.
func (s *Server) processBatch(ctx context.Context, ds []*transportv1alpha1.Delivery) error {
	for {
		err := s.sortAndWrite(ctx, ds)
		var e *erasedError
		if !errors.As(err, &e) || s.erased[e.tenant] {
			return err
		}
		slog.Error("the evidence keys of a tenant are erased and its records still come: they are refused, and their content is not kept", "tenant", e.tenant)
		s.erased[e.tenant] = true
	}
}

// erasedReason is the reason of the seal host for a call under a key that is erased (the seal module's ReasonErased).
const erasedReason = "erased"

// erasedError is a Seal that the seal host refused because the evidence keys of the tenant are erased. The tenant "" is never erased.
type erasedError struct {
	tenant string
	err    error
}

func (e *erasedError) Error() string {
	return "the evidence keys of the tenant are erased: " + e.err.Error()
}
func (e *erasedError) Unwrap() error { return e.err }

// sortAndWrite handles one batch of deliveries: it sorts them into duplicates, refusals and records,
// seals the records, writes the log, and only then acknowledges every delivery of the batch. A failure before the
// first object is written is returned plain, and the stream is opened again; one after it is fatal.
func (s *Server) sortAndWrite(ctx context.Context, ds []*transportv1alpha1.Delivery) error {
	now := s.now()
	nowMS := now.UnixMilli()
	trust := s.clockTrust(now)
	var (
		acc     []accepted
		refused []refusedMessage
		dupes   int
		inBatch = map[string]struct{}{}
		// repeats are the repeats whose ids the state lists as owing a publication (record 0033): their events are published again.
		repeats  []accepted
		repeated = map[string]struct{}{}
	)
	for _, d := range ds {
		m := d.GetMessage()
		if _, twice := inBatch[m.GetId()]; twice {
			dupes++
			continue
		}
		// A record that has already timed out maxSlowAttempts times is refused at once, without a validation that would cost
		// the full budget again.
		var (
			info  recordInfo
			rej   *rejection
			rec   []byte
			usage []usageEvent
		)
		if s.slowAttempts(m.GetId()) >= maxSlowAttempts {
			rej = &rejection{reasonSchema, "record"}
		} else {
			info, rec, usage, rej = s.chk.message(m.GetId(), d.GetEmitter(), m.GetPayload(), s.usage != nil, s.erased, nowMS, trust.ok)
		}
		if rej != nil && rej.Reason == reasonRetry && rej.Path == pathStuck {
			// Validations that timed out are still running (the engine, or the board's CPU, is stuck). No attempt is charged to
			// this record or to any other: the batch is given back and delivered again, loudly, until they finish.
			slog.Error("audit validations that timed out are still running; the batch is given back and no record is charged", "stuck", maxStuck)
			return errors.New("validations that timed out are still running: the batch is delivered again")
		}
		if rej != nil && rej.Reason == reasonRetry {
			// The validation did not finish in time. A slow moment (a re-sync, a loaded CPU) must not take a legitimate record out
			// of the log, so the first attempts give the batch back with a loud error and the transport delivers it again;
			// only a record that times out maxSlowAttempts times is refused as it would be for a schema it fails.
			n := s.slowAttempt(m.GetId())
			slog.Error("the schema validation of a record did not finish in time", "uid", bounded(m.GetId()), "attempt", n, "of", maxSlowAttempts)
			if n < maxSlowAttempts {
				return fmt.Errorf("validation of a record did not finish in time (attempt %d of %d): the batch is delivered again", n, maxSlowAttempts)
			}
			rej = &rejection{reasonSchema, "record"}
		}
		if rej != nil && rej.Reason != reasonErased {
			refused = append(refused, refusedMessage{d, rej})
			continue
		}
		// Only a message the checks took, or one refused for nothing but its tenant's erased keys, is looked up, and by then its
		// time is inside the window: no other refusal reads a segment, so a damaged one cannot make a message that would be
		// quarantined fatal. An erased tenant's message that is stored already is a repeat, and not refused (record 0048).
		seen, err := s.state.seenID(ctx, m.GetId())
		if err != nil {
			if errors.Is(err, ErrSeenSegment) {
				return &fatalError{err} // an id that cannot be looked up is never taken as new
			}
			return fmt.Errorf("look up a record id: %w", err)
		}
		if seen {
			if _, again := repeated[m.GetId()]; !again && s.pub != nil && len(usage) > 0 && s.owes(m.GetId()) {
				repeated[m.GetId()] = struct{}{}
				repeats = append(repeats, accepted{d, info, info.tenant, rec, usage})
			}
			dupes++
			continue
		}
		if rej != nil {
			refused = append(refused, refusedMessage{d, rej})
			continue
		}
		// REQ-AUDIT-020: a record of no tenant is sealed under the scope's own evidence key, the seal scope "" (audit's
		// record 0020: the default tenant of sluis's Boundary goes).
		inBatch[m.GetId()] = struct{}{}
		acc = append(acc, accepted{d, info, info.tenant, rec, usage})
	}

	// Under a lease the state is read before the first object of the batch is written: a writer whose lease another replica
	// has taken stops here, says why, and writes nothing (audit's record 0020).
	if len(acc) > 0 || len(refused) > 0 {
		if err := s.stateUnmoved(ctx); err != nil {
			return &fatalError{err}
		}
	}
	// A refusal is reported before anything is acknowledged: it is never silently dropped.
	for _, r := range refused {
		if err := s.quarantine(ctx, r, nowMS); err != nil {
			return fmt.Errorf("report a refused message: %w", err)
		}
	}
	// A batch that took no record but refused some is sealed too: the seal entry inside the tree is the signed trace that
	// the writer refused messages, with how many and why, so a catalogue older than the emitters, which refuses every
	// record, cannot stop the log without a trace. A batch of repeats alone is not: an idle log signs nothing (0029).
	if len(refused) > 0 {
		slog.Error("an audit batch refused messages", "refused", len(refused), "taken", len(acc), "reasons", reasonCounts(refused))
	}
	if len(acc) > 0 || len(refused) > 0 {
		void, voided := s.voids(refused)
		groups, err := s.groups(ctx, acc, len(void) > 0)
		if err != nil {
			return err
		}
		for i, part := range groups {
			// The first group's seal entries count the repeats and the refusals of the batch and name its voids; the others count
			// their records.
			n := batchCounts{records: len(part), timeChecks: trust.timeChecks()}
			var gvoid, gvoided []string
			if i == 0 {
				n.duplicates, n.refused, n.reasons = dupes, len(refused), reasonCounts(refused)
				gvoid, gvoided = void, voided
			}
			entries, usage, err := s.sealEntries(ctx, part, n, gvoid, nowMS)
			if err != nil {
				return err // the groups before are durable; their ids are dropped as repeats when the batch comes again
			}
			ids := make([]string, len(part))
			for j, a := range part {
				ids[j] = a.info.uid
			}
			if err := s.write(ctx, entries, usage, ids, s.owing(part), gvoided, nowMS, trust.ok); err != nil {
				return &fatalError{s.explain(ctx, err)}
			}
			for _, a := range part {
				s.noteSender(a.d.GetEmitter())
			}
		}
	}
	// Record 0033: the events of what the batch stored, and of the repeats that still owe a publication, go to the consumption stream
	// after the state and the checkpoints are durable and before the acknowledgement.
	if s.pub != nil {
		if err := s.publishUsage(ctx, append(slices.Clone(acc), repeats...)); err != nil {
			return err
		}
	}
	// An empty batch is never sealed, so an idle log signs nothing (0029).
	return s.ack(ctx, ds)
}

// voids are the held usage events of the refused messages of a batch, sorted, and the ids of those messages: a message whose usage
// events a start adopted without its record and that is refused when it comes again will never have its record, so its events are
// voided in the usage log's seal entry, and every reader of the usage log subtracts them (record 0030).
func (s *Server) voids(refused []refusedMessage) (void, uids []string) {
	held := s.state.doc.UsageHeld
	if len(held) == 0 || len(refused) == 0 {
		return nil, nil
	}
	of := map[string]bool{}
	for _, r := range refused {
		of[r.d.GetMessage().GetId()] = true
	}
	for _, id := range held {
		if uid, _, _ := strings.Cut(id, "/"); of[uid] {
			void = append(void, id)
			if !slices.Contains(uids, uid) {
				uids = append(uids, uid)
			}
		}
	}
	slices.Sort(void)
	if len(void) > 0 {
		slog.Error("held usage events of a refused message are voided in the usage log", "events", len(void))
	}
	return void, uids
}

// groups splits the records of a batch into the groups it is sealed in, each with its own seal entries. A writer without a lease
// seals one group. Under a lease, a batch must not end, in either log it writes, at the width of a partial bundle that is already
// there: a stale holder created it after the takeover, and the fence would refuse the batch for ever (audit's record 0020). The
// batch then steps over it in two or more groups, each of at least one record with its usage events, whose ends in the audit log
// and, when the group writes it, in the usage log are free. A batch that cannot (one record, or a seal entry alone) is given back,
// plainly, and comes again, with the messages that arrived since, until it can. void says that the batch voids held events, which
// its first group writes to the usage log.
func (s *Server) groups(ctx context.Context, acc []accepted, void bool) ([][]accepted, error) {
	if s.lease == nil {
		return [][]accepted{acc}, nil
	}
	held := s.state.held()
	events := func(part []accepted) int { // the usage entries a group writes, as sealEntries counts them
		n := 0
		for _, a := range part {
			for _, ev := range a.usage {
				if !held[ev.id] {
					n++
				}
			}
		}
		return n
	}
	writesUsage := func(part []accepted, first bool) bool {
		return s.usage != nil && (events(part) > 0 || (void && first))
	}
	var out [][]accepted
	at := s.audit.cur.size
	var uat int64
	if s.usage != nil {
		uat = s.usage.cur.size
	}
	for rest := acc; ; {
		g := len(rest)
		for {
			end := at + int64(g) + 1
			occ, err := s.audit.tree.occupied(ctx, end)
			if err == nil && !occ && writesUsage(rest[:g], len(out) == 0) {
				end = uat + int64(events(rest[:g])) + 1
				occ, err = s.usage.tree.occupied(ctx, end)
			}
			if err != nil {
				return nil, err
			}
			if !occ {
				break
			}
			if g <= 1 {
				slog.Warn("the batch would end on a partial bundle of another writer and cannot step over it; it is given back", "size", end)
				return nil, fmt.Errorf("the size %d of a log holds another writer's partial bundle: the batch is delivered again", end)
			}
			g--
		}
		part := rest[:g]
		if writesUsage(part, len(out) == 0) {
			uat += int64(events(part)) + 1
		}
		out = append(out, part)
		at += int64(g) + 1
		if rest = rest[g:]; len(rest) == 0 {
			return out, nil
		}
	}
}

// reasonCounts counts the refused messages of a batch by the reason of their refusal.
func reasonCounts(refused []refusedMessage) map[string]int {
	if len(refused) == 0 {
		return nil
	}
	out := map[string]int{}
	for _, r := range refused {
		out[r.rej.Reason]++
	}
	return out
}

type refusedMessage struct {
	d   *transportv1alpha1.Delivery
	rej *rejection
}

// quarantineKind is the kind of the address a refused message is sealed at; the id is
// <project>/quarantine/<log>/<SHA-384 of the message>.
const quarantineKind = "audit-quarantine"

// quarantinePart is the most of a refused message that one seal holds: the seal block's limit on a plaintext (atoom's
// seal.MaxValue, 1 MiB; a test holds the two equal). A larger message is sealed in parts of this size.
const quarantinePart = 1 << 20

// quarantine keeps a refused message until an operator releases it (0029, "Sealing": quarantined and reported; 0030:
// not lost). The whole message, as the transport delivered it, is sealed under the evidence key of the tenant its
// record names (the scope's own when the record names none or cannot be read), and written once to
// quarantine/<SHA-384>. Beside the envelope the object holds the reason, the field path, the emitter, the size, the
// tenant (none for the scope's own) and the digest in clear, and no value of the record: a record that fails its
// checks may hold what 0030 keeps out of a record. The caller acknowledges only after this returns. The object is
// named by the digest, so a message delivered again is kept once.
//
// A message of at most quarantinePart bytes is one seal, in the report's member "sealed", at the address id
// <project>/quarantine/<log>/<SHA-384>. A larger one is cut into parts of quarantinePart bytes, the last one shorter. Part n
// (from 0) is sealed at the address id of the message followed by /<n>, and its envelope is written once, as it is, to
// quarantine/parts/<SHA-384>/<n>: every object stays near one seal's size, whatever the size of the message, so no blob
// driver's request limit can refuse it. The report is written last and lists the parts in order, each with its size and
// its own SHA-384, in the member "parts", with no "sealed". The parts joined in order are the message, whose size and
// SHA-384 the report holds. A report is there only when all its parts are; a part that a delivery before wrote is kept.
//
// Of a tenant whose evidence keys are erased nothing can be sealed (record 0048). The report then holds the member "content" with the word
// "erased", and neither "sealed" nor "parts": the message is not kept, and its digest is.
func (s *Server) quarantine(ctx context.Context, r refusedMessage, nowMS int64) error {
	m := r.d.GetMessage()
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	if err != nil {
		return err
	}
	sum := sha512.Sum384(raw)
	name := hexOf(sum[:])
	tenant := recordTenant(payloadRecord(m.GetPayload()))
	id := SealID(s.project, "quarantine", s.audit.id, name)
	report := map[string]any{
		"at": nowMS, "emitter": bounded(r.d.GetEmitter()), "path": r.rej.Path, "reason": r.rej.Reason,
		"sha384": name, "size": int64(len(raw)), "uid": bounded(m.GetId()),
	}
	switch {
	case s.erased[tenant]:
		report["content"] = "erased"
	case len(raw) <= quarantinePart:
		envelope, err := s.seal(ctx, tenant, quarantineKind, id, raw)
		if err != nil {
			return fmt.Errorf("seal a refused message: %w", err)
		}
		report["sealed"] = base64.StdEncoding.EncodeToString(envelope)
	default:
		parts, err := s.quarantineParts(ctx, tenant, id, name, raw)
		if err != nil {
			return err
		}
		report["parts"] = parts
	}
	if tenant != "" {
		report["tenant"] = tenant
	}
	body, err := audit.Canonical(report)
	if err != nil {
		return err
	}
	slog.Error("an audit message was refused and quarantined", "reason", r.rej.Reason, "path", r.rej.Path,
		"emitter", bounded(r.d.GetEmitter()), "uid", bounded(m.GetId()), "sha384", name, "size", len(raw))
	err = s.blob.create(ctx, "quarantine/"+name, body)
	if errors.Is(err, errExists) {
		return nil
	}
	return err
}

// quarantineParts seals each part of a refused message larger than one seal and writes its envelope to its own object
// (quarantinePartPath), and returns the list of the report: n, size and SHA-384 of each part, in order. A part object that
// exists already was written by an earlier delivery of the same message, whose digest names it: it is the same part, and
// it is kept.
func (s *Server) quarantineParts(ctx context.Context, tenant, id, name string, raw []byte) ([]any, error) {
	var parts []any
	for n, off := 0, 0; off < len(raw); n, off = n+1, off+quarantinePart {
		part := raw[off:min(off+quarantinePart, len(raw))]
		envelope, err := s.seal(ctx, tenant, quarantineKind, quarantinePartID(id, n), part)
		if err != nil {
			return nil, fmt.Errorf("seal part %d of a refused message of %d bytes: %w", n, len(raw), err)
		}
		if err := s.blob.create(ctx, quarantinePartPath(name, n), envelope); err != nil && !errors.Is(err, errExists) {
			return nil, fmt.Errorf("write part %d of a refused message of %d bytes: %w", n, len(raw), err)
		}
		psum := sha512.Sum384(part)
		parts = append(parts, map[string]any{"n": n, "sha384": hexOf(psum[:]), "size": int64(len(part))})
	}
	return parts, nil
}

// quarantinePartID is the seal address id of part n of a refused message whose own id is id: id/<n>.
func quarantinePartID(id string, n int) string { return id + "/" + strconv.Itoa(n) }

// quarantinePartPath is the object of part n of the refused message named by its SHA-384: quarantine/parts/<SHA-384>/<n>,
// beside the reports at quarantine/<SHA-384>, which a list of quarantine/ with the delimiter / gives alone.
func quarantinePartPath(name string, n int) string {
	return "quarantine/parts/" + name + "/" + strconv.Itoa(n)
}

// recordTenant is the tenant under whose key a refused message is sealed: metadata.tenant_uid of its record, or "" when none can be
// told. A record that does not parse as one (a duplicate key, a float, a break in the JSON) is read as far as it goes, and names its
// tenant when every tenant id found in it is the same one.
func recordTenant(rec []byte) string {
	v, err := parseStrict(rec)
	if err != nil {
		found := readTenants(rec)
		if len(found) == 0 || slices.ContainsFunc(found, func(t string) bool { return t != found[0] }) {
			return ""
		}
		return found[0]
	}
	root, _ := v.(map[string]any)
	md, _ := root["metadata"].(map[string]any)
	if t, ok := md["tenant_uid"].(string); ok && tenantID(t) {
		return t
	}
	return ""
}

// readTenants walks the JSON tokens of a record and collects the tenant ids at metadata.tenant_uid of its top level, every time they
// stand there, up to the point where the JSON breaks.
func readTenants(rec []byte) []string {
	dec := json.NewDecoder(bytes.NewReader(rec))
	dec.UseNumber()
	var found []string
	// path holds, for each open object or list, the name of the member being read in it; named says that the name is read and its
	// value comes next.
	type level struct {
		object, named bool
		member        string
	}
	var path []level
	for {
		tok, err := dec.Token()
		if err != nil {
			return found
		}
		if d, ok := tok.(json.Delim); ok && (d == '}' || d == ']') {
			if path = path[:len(path)-1]; len(path) == 0 {
				return found // what follows the record is not it
			}
			continue
		}
		if n := len(path); n > 0 && path[n-1].object {
			top := &path[n-1]
			if top.named = !top.named; top.named {
				top.member, _ = tok.(string)
				continue
			}
		}
		if t, ok := tok.(string); ok && len(path) == 2 && path[0].member == "metadata" && path[1].member == "tenant_uid" &&
			path[0].object && path[1].object && tenantID(t) {
			found = append(found, t)
		}
		if d, ok := tok.(json.Delim); ok {
			path = append(path, level{object: d == '{'})
		} else if len(path) == 0 {
			return found
		}
	}
}

// sealEntries seals each record and each usage event under its tenant's evidence key and returns the entries of the batch in each
// log, in order, each log's seal entry last. The usage log takes a batch only when the batch took a usage event (record 0029): its
// seal entry counts the usage entries as its records, and the events of a held message as its duplicates; the refusals are traced
// once, in the audit log's seal entry. A usage event that a start adopted without its record (held) is not written again.
// void are the held usage events of the refused messages of the batch (voids), which the usage log's seal entry names: the usage log
// takes a batch for them even when the batch took no usage event (record 0030).
func (s *Server) sealEntries(ctx context.Context, acc []accepted, n batchCounts, void []string, nowMS int64) (entries, usage [][]byte, _ error) {
	clock := s.clock()
	entries = make([][]byte, 0, len(acc)+1)
	held := s.state.held()
	skipped := 0
	for _, a := range acc {
		envelope, err := s.seal(ctx, a.tenant, SealKind, SealID(s.project, auditKind, s.audit.id, a.info.uid), a.rec)
		if err != nil {
			return nil, nil, fmt.Errorf("seal a record: %w", err)
		}
		e, err := recordEntry(a.info, a.tenant, envelope, s.cfg.Instance, nowMS)
		if err != nil {
			return nil, nil, err
		}
		entries = append(entries, e)
		for _, ev := range a.usage {
			if held[ev.id] {
				skipped++
				continue
			}
			// REQ-AUDIT-168: under the evidence key of the record's tenant, at the event's own address in the usage log.
			envelope, err := s.seal(ctx, a.tenant, SealKind, SealID(s.project, usageKind, s.usage.id, ev.id), ev.raw)
			if err != nil {
				return nil, nil, fmt.Errorf("seal a usage event: %w", err)
			}
			e, err := usageEntry(a.info, ev, a.tenant, envelope, s.cfg.Instance, nowMS)
			if err != nil {
				return nil, nil, err
			}
			usage = append(usage, e)
		}
	}
	seal, err := sealEntry(n, s.cfg.Instance, s.epoch, nowMS, clock)
	if err != nil {
		return nil, nil, err
	}
	entries = append(entries, seal)
	if s.usage != nil && (len(usage) > 0 || len(void) > 0) {
		seal, err := sealEntry(batchCounts{records: len(usage), duplicates: skipped, timeChecks: n.timeChecks, void: void}, s.cfg.Instance, s.epoch, nowMS, clock)
		if err != nil {
			return nil, nil, err
		}
		usage = append(usage, seal)
	}
	return entries, usage, nil
}

// seal has the seal port seal a value under the evidence key of the tenant ("" is the scope's own), bound to its address
// (SealAddress). The writer presents no grant: the seal host admits it by who it is (audit's record 0020, "The grants of
// sluis's policy go"), and may make a missing key for the tenant.
func (s *Server) seal(ctx context.Context, tenant, kind, id string, plaintext []byte) ([]byte, error) {
	res, err := s.keys.Seal(ctx, connect.NewRequest(&sealv1alpha1.SealRequest{
		Purpose:   evidencePurpose,
		Scope:     tenant,
		Address:   SealAddress(s.cfg.Scope, tenant, kind, id),
		Plaintext: plaintext,
	}))
	if reason, ok := refusal.Reason(err); ok && reason == erasedReason && tenant != "" {
		return nil, &erasedError{tenant, err}
	}
	if err != nil {
		return nil, err
	}
	return res.Msg.GetEnvelope(), nil
}

// envelopeV1 is the first byte of the envelope of a message that carries usage events (record 0022).
const envelopeV1 = audit.EnvelopeVersion

// splitPayload reads a payload into its security record and its usage events, before either is checked. A bare record is RFC 8785
// JSON and begins with "{", and carries no usage. A payload that begins with 0x01 is the envelope of a message that carries usage
// (record 0022), split by the emitter module's SplitPayload: an envelope it refuses, and any envelope when the AuditLog declares no
// usage log (usageLog false), is refused with the reason usage and kept whole in the quarantine (REQ-AUDIT-241). Any other payload,
// an empty one included, is no message of an emitter: it is refused as canonical.
func splitPayload(payload []byte, usageLog bool) (rec []byte, events [][]byte, _ *rejection) {
	switch {
	case len(payload) > 0 && payload[0] == '{':
		return payload, nil, nil
	case len(payload) > 0 && payload[0] == envelopeV1:
		if !usageLog {
			return nil, nil, &rejection{reasonUsage, "usage"}
		}
		rec, events, err := audit.SplitPayload(payload)
		if err != nil {
			return nil, nil, &rejection{reasonUsage, "usage"}
		}
		return rec, events, nil
	}
	return nil, nil, &rejection{reasonCanonical, "record"}
}

// payloadRecord is the security record of a payload, for the tenant of its quarantined copy: the record of an envelope that the
// emitter module splits, and the payload itself otherwise.
func payloadRecord(payload []byte) []byte {
	if len(payload) > 0 && payload[0] == envelopeV1 {
		if rec, _, err := audit.SplitPayload(payload); err == nil {
			return rec
		}
	}
	return payload
}

// write is the durable part of a batch, in the order of 0029: the bundles and tiles of the usage log, then those of the audit log,
// the state in one conditional put that registers both, then for each log the checkpoint at checkpoints/<size> and the pointer.
// The usage log comes first so that a record that a crash left in the audit log has its usage events behind it (record 0029). The
// state comes before the seal port is asked to sign: a stale writer loses the put and never signs, so it cannot leave a signed
// checkpoint of a fork behind. A crash after the state is finished by the next start, which signs the missing checkpoints
// (recover). Under a lease the state names the lease's epoch, and a writer whose lease is lost or older writes
// nothing (fence). usage is empty when the batch took no usage event, and the usage log is then left as it is.
func (s *Server) write(ctx context.Context, entries, usage [][]byte, ids, owing, voided []string, nowMS int64, trusted bool) error {
	if err := s.fence(s.state.doc); err != nil {
		return err
	}
	next := map[*tlogW]treeState{}
	if len(usage) > 0 {
		n, err := s.usage.tree.extend(ctx, s.usage.cur, usage)
		if err != nil {
			return err
		}
		next[s.usage] = n
		// The lease may have been lost while the usage log was written: a writer that may no longer write stops before the audit log.
		if err := s.fence(s.state.doc); err != nil {
			return err
		}
	}
	n, err := s.audit.tree.extend(ctx, s.audit.cur, entries)
	if err != nil {
		return err
	}
	next[s.audit] = n
	doc, err := s.state.next(ctx, s.audit.name, n.size, n.root, ids, nowMS, trusted)
	if err != nil {
		return err
	}
	doc.Epoch = s.epoch
	if u, ok := next[s.usage]; ok {
		doc.place(s.usage.name, u)
	}
	// REQ-AUDIT-191: the held events of a message that is now stored are done, and so are those that this batch voids.
	done := make(map[string]bool, len(ids)+len(voided))
	for _, id := range append(slices.Clone(ids), voided...) {
		done[id] = true
	}
	doc.UsageHeld = heldAfter(s.state.doc.UsageHeld, nil, done, cutoffMS(doc.Head, nowMS, trusted))
	// Record 0033: the messages of this group that carry usage owe a publication; those that this process has published since the
	// last put no longer do.
	if s.pub != nil {
		doc.UsageToPublish = heldAfter(s.state.doc.UsageToPublish, owing, s.published, cutoffMS(doc.Head, nowMS, trusted))
	}
	if err := s.fence(s.state.doc); err != nil {
		return err
	}
	if err := s.state.commit(ctx, s.blob, doc); err != nil {
		return err
	}
	clear(s.published)
	for l, n := range next {
		l.cur = n
	}
	for _, l := range s.logs() {
		n, ok := next[l]
		if !ok {
			continue
		}
		data, err := s.checkpointAt(ctx, l, n.size, n.root)
		if err != nil {
			return err
		}
		if err := s.movePointer(ctx, l, data, n.size); err != nil {
			return err
		}
	}
	return nil
}

// ack acknowledges every delivery of the batch, once the checkpoint that covers them is durable.
func (s *Server) ack(ctx context.Context, ds []*transportv1alpha1.Delivery) error {
	ids := make([]uint64, len(ds))
	for i, d := range ds {
		ids[i] = d.GetDeliveryId()
	}
	if err := s.tr.Ack(ctx, ids); err != nil {
		return fmt.Errorf("acknowledge: %w", err)
	}
	return nil
}

// timeRefusal holds a message that the checks took to the window of the writer's clock (0029, "Sealing"): the
// time of its record and the time of its id must be inside the last 14 days and not more than timeSkew ahead of the
// clock, and within uidSkew of each other. A message outside is quarantined and acknowledged; it never blocks the log.
// The first two need a clock the writer can believe (trusted): without one every message would look old or new by the
// clock's own error, and a backlog stamped by the right clock would be parked with no way back. The third uses no clock.
func timeRefusal(info recordInfo, uid string, nowMS int64, trusted bool) *rejection {
	uidMS, _ := uidTime(uid)
	old, ahead := nowMS-seenFor.Milliseconds(), nowMS+timeSkew.Milliseconds()
	switch {
	case max(uidMS-info.timeMS, info.timeMS-uidMS) > uidSkew.Milliseconds():
		return &rejection{reasonSchema, "metadata.uid"}
	case !trusted:
		return nil
	case info.timeMS < old:
		return &rejection{reasonStale, "time"}
	case uidMS < old:
		return &rejection{reasonStale, "metadata.uid"}
	case info.timeMS > ahead:
		return &rejection{reasonFuture, "time"}
	case uidMS > ahead:
		return &rejection{reasonFuture, "metadata.uid"}
	}
	return nil
}
