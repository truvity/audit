package writerd

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	sealv1alpha1 "github.com/truvity/atoom/blocks/seal/gen/atoom/seal/v1alpha1"
	transportv1alpha1 "github.com/truvity/atoom/transport/gen/atoom/transport/v1alpha1"

	audit "github.com/truvity/audit/emitter"
)

// accepted is a message that passed the checks, with the tenant it is sealed under ("" for the scope's own).
type accepted struct {
	d      *transportv1alpha1.Delivery
	info   recordInfo
	tenant string
}

// processBatch handles one batch of deliveries to the end: it sorts them into duplicates, refusals and records,
// seals the records, writes the log, and only then acknowledges every delivery of the batch. A failure before the
// first object is written is returned plain, and the stream is opened again; one after it is fatal.
func (s *Server) processBatch(ctx context.Context, ds []*transportv1alpha1.Delivery) error {
	now := s.now()
	nowMS := now.UnixMilli()
	trust := s.clockTrust(now)
	var (
		acc     []accepted
		refused []refusedMessage
		dupes   int
		inBatch = map[string]struct{}{}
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
			info recordInfo
			rej  *rejection
		)
		if s.slowAttempts(m.GetId()) >= maxSlowAttempts {
			rej = &rejection{reasonSchema, "record"}
		} else if rej = payloadRefusal(m.GetPayload()); rej == nil {
			info, rej = s.chk.check(m.GetId(), d.GetEmitter(), m.GetPayload(), 0)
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
		if rej == nil {
			rej = timeRefusal(info, m.GetId(), nowMS, trust.ok)
		}
		if rej != nil {
			refused = append(refused, refusedMessage{d, rej})
			continue
		}
		// Only a message the checks took is looked up, and by then its time is inside the window: a refusal never
		// reads a segment, so a damaged one cannot make a message that would be quarantined fatal.
		seen, err := s.state.seenID(ctx, m.GetId())
		if err != nil {
			if errors.Is(err, ErrSeenSegment) {
				return &fatalError{err} // an id that cannot be looked up is never taken as new
			}
			return fmt.Errorf("look up a record id: %w", err)
		}
		if seen {
			dupes++
			continue
		}
		// REQ-AUDIT-020: a record of no tenant is sealed under the scope's own evidence key, the seal scope "" (audit's
		// record 0020: the default tenant of sluis's Boundary goes).
		inBatch[m.GetId()] = struct{}{}
		acc = append(acc, accepted{d, info, info.tenant})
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
		groups, err := s.groups(ctx, acc)
		if err != nil {
			return err
		}
		for i, part := range groups {
			// The first group's seal entry counts the repeats and the refusals of the batch; the others count their records.
			n := batchCounts{records: len(part), timeChecks: trust.timeChecks()}
			if i == 0 {
				n.duplicates, n.refused, n.reasons = dupes, len(refused), reasonCounts(refused)
			}
			entries, err := s.sealEntries(ctx, part, n, nowMS)
			if err != nil {
				return err // the groups before are durable; their ids are dropped as repeats when the batch comes again
			}
			ids := make([]string, len(part))
			for j, a := range part {
				ids[j] = a.info.uid
			}
			if err := s.write(ctx, entries, ids, nowMS, trust.ok); err != nil {
				return &fatalError{s.explain(ctx, err)}
			}
		}
	}
	// An empty batch is never sealed, so an idle log signs nothing (0029).
	return s.ack(ctx, ds)
}

// groups splits the records of a batch into the groups it is sealed in, each with its own seal entry. A writer without a lease
// seals one group. Under a lease, a batch must not end at the width of a partial bundle that is already there: a stale holder
// created it after the takeover, and the fence would refuse the batch for ever (audit's record 0020). The batch then steps over
// it in two or more groups, each of at least one record, whose ends are free. A batch that cannot (one record, or a seal entry
// alone) is given back, plainly, and comes again, with the messages that arrived since, until it can.
func (s *Server) groups(ctx context.Context, acc []accepted) ([][]accepted, error) {
	if s.lease == nil {
		return [][]accepted{acc}, nil
	}
	var out [][]accepted
	at := s.cur.size
	for rest := acc; ; {
		g := len(rest)
		for {
			occ, err := s.tree.occupied(ctx, at+int64(g)+1)
			if err != nil {
				return nil, err
			}
			if !occ {
				break
			}
			if g <= 1 {
				slog.Warn("the batch would end on a partial bundle of another writer and cannot step over it; it is given back", "size", at+int64(g)+1)
				return nil, fmt.Errorf("the size %d of the log holds another writer's partial bundle: the batch is delivered again", at+int64(g)+1)
			}
			g--
		}
		out = append(out, rest[:g])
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

// quarantine keeps a refused message until an operator releases it (0029, "Sealing": quarantined and reported; 0030:
// not lost). The whole message, as the transport delivered it, is sealed under the evidence key of the tenant its
// record names (the scope's own when the record names none or cannot be read), and written once to
// quarantine/<SHA-384>. Beside the envelope the object holds the reason, the field path, the emitter, the size, the
// tenant (none for the scope's own) and the digest in clear, and no value of the record: a record that fails its
// checks may hold what 0030 keeps out of a record. The caller acknowledges only after this returns. The object is
// named by the digest, so a message delivered again is kept once.
func (s *Server) quarantine(ctx context.Context, r refusedMessage, nowMS int64) error {
	m := r.d.GetMessage()
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	if err != nil {
		return err
	}
	sum := sha512.Sum384(raw)
	name := hexOf(sum[:])
	tenant := recordTenant(payloadRecord(m.GetPayload()))
	envelope, err := s.seal(ctx, tenant, quarantineKind, SealID(s.project, "quarantine", s.logID, name), raw)
	if err != nil {
		return fmt.Errorf("seal a refused message: %w", err)
	}
	report := map[string]any{
		"at": nowMS, "emitter": bounded(r.d.GetEmitter()), "path": r.rej.Path, "reason": r.rej.Reason,
		"sealed": base64.StdEncoding.EncodeToString(envelope),
		"sha384": name, "size": int64(len(raw)), "uid": bounded(m.GetId()),
	}
	if tenant != "" {
		report["tenant"] = tenant
	}
	body, err := audit.Canonical(report)
	if err != nil {
		return err
	}
	slog.Error("an audit message was refused and quarantined", "reason", r.rej.Reason, "path", r.rej.Path,
		"emitter", bounded(r.d.GetEmitter()), "uid", bounded(m.GetId()), "sha384", name)
	err = s.blob.create(ctx, "quarantine/"+name, body)
	if errors.Is(err, errExists) {
		return nil
	}
	return err
}

// recordTenant reads metadata.tenant_uid from a record that parses, or "".
func recordTenant(rec []byte) string {
	v, err := parseStrict(rec)
	if err != nil {
		return ""
	}
	root, _ := v.(map[string]any)
	md, _ := root["metadata"].(map[string]any)
	if t, ok := md["tenant_uid"].(string); ok && tenantID(t) {
		return t
	}
	return ""
}

// sealEntries seals each record under its tenant's evidence key and returns the entries of the batch in order, the seal
// entry last.
func (s *Server) sealEntries(ctx context.Context, acc []accepted, n batchCounts, nowMS int64) ([][]byte, error) {
	entries := make([][]byte, 0, len(acc)+1)
	for _, a := range acc {
		envelope, err := s.seal(ctx, a.tenant, SealKind, SealID(s.project, auditKind, s.logID, a.info.uid), a.d.GetMessage().GetPayload())
		if err != nil {
			return nil, fmt.Errorf("seal a record: %w", err)
		}
		e, err := recordEntry(a.info, a.tenant, envelope, s.cfg.Instance, nowMS)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	seal, err := sealEntry(n, s.cfg.Instance, s.epoch, nowMS, s.clock())
	if err != nil {
		return nil, err
	}
	return append(entries, seal), nil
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
	if err != nil {
		return nil, err
	}
	return res.Msg.GetEnvelope(), nil
}

// envelopeV1 is the first byte of the envelope of a message that carries usage events (record 0022).
const envelopeV1 = 0x01

// payloadRefusal refuses a payload that is not a bare record, before the record is checked. A bare record is RFC 8785 JSON and
// begins with "{". A payload that begins with 0x01 is the envelope of a message that carries usage (record 0022): the writer's usage
// path is not built yet, so it is refused with the reason usage, as sluis's writer refused a message with a usage part, and kept whole
// in the quarantine. Any other payload, an empty one included, is no message of an emitter: it is refused as canonical.
func payloadRefusal(payload []byte) *rejection {
	switch {
	case len(payload) > 0 && payload[0] == '{':
		return nil
	case len(payload) > 0 && payload[0] == envelopeV1:
		return &rejection{reasonUsage, "usage"}
	}
	return &rejection{reasonCanonical, "record"}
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

// write is the durable part of a batch, in the order of 0029: bundles and tiles, the state in one conditional put,
// the checkpoint at checkpoints/<size>, and the pointer. The state comes before the seal port is asked to sign: a stale writer
// loses the put and never signs, so it cannot leave a signed checkpoint of a fork behind. A crash after the state is
// finished by the next start, which signs the missing checkpoint (recover). Under a lease the state names the lease's epoch, and a
// writer whose lease is lost or older writes nothing (fence).
func (s *Server) write(ctx context.Context, entries [][]byte, ids []string, nowMS int64, trusted bool) error {
	if err := s.fence(s.state.doc); err != nil {
		return err
	}
	next, err := s.tree.extend(ctx, s.cur, entries)
	if err != nil {
		return err
	}
	doc, err := s.state.next(ctx, s.logName, next.size, next.root, ids, nowMS, trusted)
	if err != nil {
		return err
	}
	doc.Epoch = s.epoch
	if err := s.fence(s.state.doc); err != nil {
		return err
	}
	if err := s.state.commit(ctx, s.blob, doc); err != nil {
		return err
	}
	s.cur = next
	data, err := s.checkpointAt(ctx, next.size, next.root)
	if err != nil {
		return err
	}
	return s.movePointer(ctx, data, next.size)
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
