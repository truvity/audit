package main

// audit-seal rewrap wraps every data key for the recipients of the reviewed configuration (record 0051). It shows what would change
// and does nothing without --yes; it removes a recipient only when that one is named; and it never brings back a key of an erased
// tenant.
//
// The block's own Rewrap has no form that only shows, and it removes every recipient that its list does not hold. So the plan is read
// from the wraps in the store, and the block is given a view of the store that holds only the recipients of the configuration and the
// named ones, and no wrap of an erased key: what the view does not hold, the block can neither write nor remove.

import (
	"context"
	"crypto/ecdh"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	atoomseal "atoom.id/blocks/seal"
	sealv1alpha1 "atoom.id/blocks/seal/gen/atoom/seal/v1alpha1"
	storev1alpha1 "atoom.id/store/gen/atoom/store/v1alpha1"
	"atoom.id/store/gen/atoom/store/v1alpha1/storev1alpha1connect"

	"github.com/truvity/audit/seal"
)

// The keys of the wraps in the store, as the seal block documents them ("Wraps in the store"):
// <prefix>wrap2/<scope>/<purpose>/<generation>/<recipient>, and wrap/ for the first form; "-" is the installation's own scope.
const (
	provenPrefix = atoomseal.DefaultKeyPrefix + "wrap2/"
	firstPrefix  = atoomseal.DefaultKeyPrefix + "wrap/"
)

// dataKeyRef names one data key.
type dataKeyRef struct{ scope, purpose, generation string }

// parseWrapItem reads the key of a wrap; ok is false for any other item of the store.
func parseWrapItem(key string) (ref dataKeyRef, recipient string, proven, ok bool) {
	rest, proven := strings.CutPrefix(key, provenPrefix)
	if !proven {
		if rest, ok = strings.CutPrefix(key, firstPrefix); !ok {
			return dataKeyRef{}, "", false, false
		}
	}
	p := strings.Split(rest, "/")
	if len(p) != 4 {
		return dataKeyRef{}, "", false, false
	}
	scope := p[0]
	if scope == "-" {
		scope = ""
	}
	return dataKeyRef{scope: scope, purpose: p[1], generation: p[2]}, p[3], proven, true
}

// wrapCounts are the wraps that a pass wrote and removed, as the store took them.
type wrapCounts struct{ written, deleted atomic.Int64 }

// wrapView is the store as the block of a command sees it.
type wrapView struct {
	storev1alpha1connect.ItemServiceClient
	erased  seal.Erased
	visible map[string]bool // the recipients the block sees; nil is all
	// unproven are the data keys that the installation's wrapping key has no proven wrap of: their wraps of the first form are left alone.
	unproven map[dataKeyRef]bool
	counts   *wrapCounts
}

func (v wrapView) hidden(key []byte) bool {
	ref, recipient, proven, ok := parseWrapItem(string(key))
	return ok && (v.erased(ref.scope, ref.purpose) || v.visible != nil && !v.visible[recipient] || !proven && v.unproven[ref])
}

func (v wrapView) Get(ctx context.Context, req *connect.Request[storev1alpha1.ItemGetRequest]) (*connect.Response[storev1alpha1.ItemGetResponse], error) {
	if v.hidden(req.Msg.GetKey()) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such item"))
	}
	return v.ItemServiceClient.Get(ctx, req)
}

func (v wrapView) Query(ctx context.Context, req *connect.Request[storev1alpha1.QueryRequest]) (*connect.Response[storev1alpha1.QueryResponse], error) {
	res, err := v.ItemServiceClient.Query(ctx, req)
	if err != nil {
		return nil, err
	}
	res.Msg.Items = slices.DeleteFunc(res.Msg.Items, func(it *storev1alpha1.DriverItem) bool { return v.hidden(it.GetKey()) })
	return res, nil
}

// Transact refuses every write to a wrap that the view hides, whatever asked for it.
func (v wrapView) Transact(ctx context.Context, req *connect.Request[storev1alpha1.TransactRequest]) (*connect.Response[storev1alpha1.TransactResponse], error) {
	for _, p := range req.Msg.GetPuts() {
		if v.hidden(p.GetKey()) {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("a write to a wrap that is left alone"))
		}
	}
	for _, d := range req.Msg.GetDeletes() {
		if v.hidden(d.GetKey()) {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("a delete of a wrap that is left alone"))
		}
	}
	res, err := v.ItemServiceClient.Transact(ctx, req)
	if err == nil {
		for _, p := range req.Msg.GetPuts() {
			if _, _, _, ok := parseWrapItem(string(p.GetKey())); ok {
				v.counts.written.Add(1)
			}
		}
		for _, d := range req.Msg.GetDeletes() {
			if _, _, _, ok := parseWrapItem(string(d.GetKey())); ok {
				v.counts.deleted.Add(1)
			}
		}
	}
	return res, err
}

// rewrapPlan is what a rewrap would change, read from the store. Every number but keys, erased, notOurs and firstForm counts wraps,
// by recipient.
type rewrapPlan struct {
	keys, erased, notOurs, firstForm int
	add, remove, keep                map[string]int
	// stays are the wraps of a recipient named for removal that no pass removes: of an erased tenant's keys, and of keys that this
	// command cannot rewrap.
	staysErased, staysUnopened map[string]int
	// staysFirst are wraps of the first form of a key for which the installation's wrapping key does not hold a wrap of both forms: a
	// pass removes such a wrap only beside an own wrap of the same form, of a key that has a proven own wrap.
	staysFirst map[string]int
	unproven   map[dataKeyRef]bool
	// strange are the items under the wraps' keys that are no wraps. Their text is not printed.
	strange int
	// bad are the wraps of a listed recipient that are not one of the key they stand for.
	bad  map[string]int
	own  int // own wraps that another made, written again
	seen map[string]bool
}

func sum(m map[string]int) (n int) {
	for _, c := range m {
		n += c
	}
	return n
}

// changes is the number of wraps that a pass would write or remove.
func (p rewrapPlan) changes() int { return p.own + sum(p.add) + sum(p.remove) }

// left is the number of wraps of the named recipients that stay.
func (p rewrapPlan) left() int { return sum(p.staysErased) + sum(p.staysUnopened) + sum(p.staysFirst) }

// dataKeyWraps is what the store holds for one data key.
type dataKeyWraps struct {
	proven map[string]*sealv1alpha1.DataKeyWrap // by recipient; nil for an item that does not decode
	first  map[string]bool                      // recipients of a wrap of the first form
}

// wellFormed says whether w can be a wrap of this data key for this recipient, made by a host that the configuration knows. Whether
// it opens only the recipient's private key can say.
func wellFormed(w *sealv1alpha1.DataKeyWrap, ref dataKeyRef, recipient string, makers []string) bool {
	if w == nil {
		return false
	}
	generation, err := strconv.ParseUint(ref.generation, 10, 32)
	if err != nil || w.GetPurpose() != ref.purpose || uint64(w.GetGeneration()) != generation || w.GetRecipient() != recipient ||
		!slices.Contains(makers, w.GetMaker()) {
		return false
	}
	_, err = ecdh.P384().NewPublicKey(w.GetEphemeralPublic())
	return err == nil && len(w.GetWrappedKey()) == wrappedKeyLen
}

// wrappedKeyLen is a 32-octet data key under AES key wrap (RFC 3394).
const wrappedKeyLen = 40

func listWraps(ctx context.Context, items storev1alpha1connect.ItemServiceClient) (map[dataKeyRef]*dataKeyWraps, map[string]bool, int, error) {
	keys, seen, strange := map[dataKeyRef]*dataKeyWraps{}, map[string]bool{}, 0
	for _, prefix := range []string{provenPrefix, firstPrefix} {
		var token []byte
		for {
			res, err := items.Query(ctx, connect.NewRequest(&storev1alpha1.QueryRequest{Prefix: []byte(prefix), PageSize: 500, PageToken: token, Linearizable: true}))
			if err != nil {
				return nil, nil, 0, fmt.Errorf("the wraps cannot be listed: %w", err)
			}
			for _, it := range res.Msg.GetItems() {
				ref, recipient, proven, ok := parseWrapItem(string(it.GetKey()))
				// A recipient is a label. Anything else is not a wrap, and is not printed.
				if !ok || !recipientForm.MatchString(recipient) {
					strange++
					continue
				}
				seen[recipient] = true
				k := keys[ref]
				if k == nil {
					k = &dataKeyWraps{proven: map[string]*sealv1alpha1.DataKeyWrap{}, first: map[string]bool{}}
					keys[ref] = k
				}
				if !proven {
					k.first[recipient] = true
					continue
				}
				w := &sealv1alpha1.DataKeyWrap{}
				if proto.Unmarshal(it.GetValue(), w) != nil {
					w = nil
				}
				k.proven[recipient] = w
			}
			if token = res.Msg.GetNextPageToken(); len(token) == 0 {
				break
			}
		}
	}
	return keys, seen, strange, nil
}

func planRewrap(ctx context.Context, items storev1alpha1connect.ItemServiceClient, erased seal.Erased, own string, listed, named []string) (rewrapPlan, error) {
	p := rewrapPlan{
		add: map[string]int{}, remove: map[string]int{}, keep: map[string]int{}, staysErased: map[string]int{},
		staysUnopened: map[string]int{}, staysFirst: map[string]int{}, bad: map[string]int{},
		unproven: map[dataKeyRef]bool{},
	}
	keys, seen, strange, err := listWraps(ctx, items)
	if err != nil {
		return p, err
	}
	p.seen, p.strange = seen, strange
	for ref, k := range keys {
		// held is the number of wraps of a recipient, in both forms.
		held := map[string]int{}
		for r := range k.proven {
			held[r]++
		}
		for r := range k.first {
			held[r]++
		}
		if len(k.first) > 0 {
			p.firstForm++
		}
		if len(k.proven) > 0 {
			p.keys++
		}
		if erased(ref.scope, ref.purpose) {
			p.erased++
			for _, r := range named {
				p.staysErased[r] += held[r]
			}
			continue
		}
		for _, r := range listed {
			if w, ok := k.proven[r]; ok && !wellFormed(w, ref, r, listed) {
				p.bad[r]++
			}
		}
		mine, ours := k.proven[own]
		for _, r := range named {
			if _, ok := k.proven[r]; ok && ours {
				p.remove[r]++
			} else if ok {
				p.staysUnopened[r]++
			}
			switch {
			case !k.first[r]:
			case ours && k.first[own]:
				p.remove[r]++
			default:
				p.staysFirst[r]++
			}
		}
		if !ours {
			p.unproven[ref] = true
			p.notOurs++
			continue
		}
		if mine.GetMaker() != own {
			p.own++
		}
		for _, r := range listed {
			if _, ok := k.proven[r]; !ok {
				p.add[r]++
			}
		}
		for r, n := range held {
			if !slices.Contains(listed, r) && !slices.Contains(named, r) {
				p.keep[r] += n
			}
		}
	}
	for _, m := range []map[string]int{p.staysErased, p.staysUnopened, p.staysFirst} {
		maps.DeleteFunc(m, func(_ string, n int) bool { return n == 0 })
	}
	return p, nil
}

func (p rewrapPlan) print(w io.Writer, names map[string]string) {
	say := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format+"\n", args...) }
	say("data keys in the store: %d", p.keys)
	for _, r := range slices.Sorted(maps.Keys(names)) {
		say("recipient of the configuration: %s (%s): %d wraps to write", r, names[r], p.add[r])
	}
	if p.own > 0 {
		say("own wraps that another made, to write again: %d", p.own)
	}
	for _, r := range slices.Sorted(maps.Keys(p.remove)) {
		say("named for removal: %s: %d wraps to remove", r, p.remove[r])
	}
	for _, r := range slices.Sorted(maps.Keys(p.staysErased)) {
		say("named for removal and STAYS: %s: %d wraps of keys of erased tenants, which are left alone", r, p.staysErased[r])
	}
	for _, r := range slices.Sorted(maps.Keys(p.staysUnopened)) {
		say("named for removal and STAYS: %s: %d wraps of keys that the installation's wrapping key cannot open", r, p.staysUnopened[r])
	}
	for _, r := range slices.Sorted(maps.Keys(p.staysFirst)) {
		say("named for removal and STAYS: %s: %d wraps of the first form of keys for which the installation's wrapping key does not hold both forms", r, p.staysFirst[r])
	}
	for _, r := range slices.Sorted(maps.Keys(p.keep)) {
		say("not in the configuration and left in place (--remove %s takes it out): %d wraps", r, p.keep[r])
	}
	for _, r := range slices.Sorted(maps.Keys(p.bad)) {
		say("BAD wraps of the recipient %s: %d: they are not wraps of their data keys", r, p.bad[r])
	}
	if p.erased > 0 {
		say("keys of erased tenants, left alone: %d", p.erased)
	}
	if p.notOurs > 0 {
		say("keys with no wrap for the installation's wrapping key, which cannot be opened: %d", p.notOurs)
	}
	if p.firstForm > 0 {
		say("keys with wraps of the first form, which this command does not write: %d", p.firstForm)
	}
	if p.strange > 0 {
		say("items under the keys of the wraps that are no wraps, left alone: %d", p.strange)
	}
	say("wraps to write or remove: %d", p.changes())
}

var recipientForm = regexp.MustCompile(`^[a-z2-7]{52}$`)

type rewrapFlags struct {
	config, reason, ticket string
	remove                 []string
	yes                    bool
}

func parseRewrap(args []string, stderr io.Writer) (rewrapFlags, error) {
	var f rewrapFlags
	fs := flag.NewFlagSet("audit-seal rewrap", flag.ContinueOnError)
	fs.SetOutput(stderr)
	onceVar(fs, &f.config, "config", "the settings file of the installation (required)")
	fs.Func("remove", "the label of a recipient that is no longer in the configuration, whose wraps are removed (repeatable)", func(s string) error {
		if !recipientForm.MatchString(s) {
			return errors.New("a recipient is named by its label, as rewrap shows it")
		}
		if slices.Contains(f.remove, s) {
			return errors.New("named twice")
		}
		f.remove = append(f.remove, s)
		return nil
	})
	fs.BoolVar(&f.yes, "yes", false, "make the changes; without it they are shown and nothing is done")
	onceVar(fs, &f.reason, "reason", "why, with --yes: "+strings.Join(reasons, ", "))
	onceVar(fs, &f.ticket, "ticket", "the id of the ticket, with --yes")
	if err := fs.Parse(args); err != nil {
		return f, err
	}
	var problems []string
	if fs.NArg() != 0 {
		problems = append(problems, "no arguments after the flags")
	}
	if f.config == "" {
		problems = append(problems, "--config is required")
	}
	if f.yes {
		problems = append(problems, whyProblems(f.reason, f.ticket)...)
	} else if f.reason != "" || f.ticket != "" {
		problems = append(problems, "--reason and --ticket go with --yes")
	}
	if len(problems) > 0 {
		return f, errors.New(strings.Join(problems, "; "))
	}
	return f, nil
}

func rewrapCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	f, err := parseRewrap(args, stderr)
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			_, _ = fmt.Fprintln(stderr, "audit-seal rewrap:", err)
		}
		return 2
	}
	ctx, stop := interruptible(ctx)
	defer stop()
	if err := protect(stop); err != nil {
		_, _ = fmt.Fprintln(stderr, "audit-seal:", err)
		return 1
	}
	if err := rewrap(ctx, f, stdout); err != nil {
		sayError(stderr, "audit-seal rewrap:", err)
		return 1
	}
	return 0
}

// importMarker is the item that stands in the store while an import of wrapped keys is not finished, as the seal block documents it
// ("While a store is imported"). The block refuses to write while it is there; the command asks too, so that it says why before it
// shows or records anything.
const importMarker = atoomseal.DefaultKeyPrefix + "import"

func importUnfinished(ctx context.Context, items storev1alpha1connect.ItemServiceClient) error {
	_, err := items.Get(ctx, connect.NewRequest(&storev1alpha1.ItemGetRequest{Key: []byte(importMarker), Linearizable: true}))
	switch {
	case err == nil:
		return errors.New("an import of wrapped keys into the store is not finished, and nothing was changed: end the import or take " +
			"it back, then run rewrap again")
	case connect.CodeOf(err) == connect.CodeNotFound:
		return nil
	}
	return fmt.Errorf("whether an import of wrapped keys into the store is unfinished cannot be read: %w", err)
}

func rewrap(ctx context.Context, f rewrapFlags, stdout io.Writer) (err error) {
	s, err := readSettings(f.config)
	if err != nil {
		return err
	}
	if s.NoRecoveryKey && len(f.remove) > 0 {
		return errors.New("--remove with no_recovery_key is refused: the settings name no recovery key, so a removal could leave the " +
			"installation's wrapping key as the only one that opens its data keys")
	}
	o, err := startOperation(ctx, s, f.yes)
	if err != nil {
		return err
	}
	defer o.close()

	own := seal.Fingerprint(o.own)
	listed, names := []string{own}, map[string]string{own: "the installation's wrapping key"}
	for _, k := range o.recovery {
		l := seal.Fingerprint(k.Public)
		listed, names[l] = append(listed, l), "recovery key "+k.File
	}
	for _, r := range f.remove {
		switch {
		case r == own:
			return errors.New("--remove names the installation's wrapping key, which is never removed: a data key would have no wrap it opens by")
		case slices.Contains(listed, r):
			return errors.New("--remove names a recipient of the configuration: take it out of the reviewed configuration first")
		}
	}
	// Before the plan: the wraps of a half-imported store are not what the store will hold.
	if err := importUnfinished(ctx, o.items); err != nil {
		return err
	}
	plan, err := planRewrap(ctx, o.items, o.erased, own, listed, f.remove)
	if err != nil {
		return err
	}
	for _, r := range f.remove {
		if !plan.seen[r] {
			return fmt.Errorf("--remove %s: no wrap in the store is for it", r)
		}
	}
	plan.print(stdout, names)
	switch {
	case sum(plan.bad) > 0 && len(f.remove) > 0:
		return fmt.Errorf("--remove is refused while there are %d bad wraps: a wrap that stays may be the only one beside the one removed", sum(plan.bad))
	case !f.yes:
		_, _ = fmt.Fprintln(stdout, "nothing was changed; --yes makes the changes")
		return badWraps(plan)
	case plan.changes() == 0:
		_, _ = fmt.Fprintln(stdout, "nothing to change, and no key was opened")
		return errors.Join(badWraps(plan), leftWraps(plan))
	}
	if err := strictStore(ctx, o.items); err != nil {
		return err
	}
	log, err := openOperatorLog(ctx, s)
	if err != nil {
		return err
	}
	defer log.close()
	removed := append([]string{}, f.remove...)
	slices.Sort(removed)
	recipients := slices.Sorted(slices.Values(listed))
	if err := log.request(ctx, actionRewrap, "Rewrap", map[string]any{
		"reason": f.reason, "ticket": f.ticket, "recipients": recipients, "removed": removed, "keys": int64(plan.keys - plan.erased - plan.notOurs),
	}); err != nil {
		return err
	}

	outcome, code, counts := outcomeFailed, "rewrap", &wrapCounts{}
	var left int
	defer func() {
		// What the store took, also of a pass that failed in the middle.
		more := map[string]any{"written": counts.written.Load(), "deleted": counts.deleted.Load(), "left": int64(left)}
		if rerr := log.result(ctx, actionRewrapResult, "Rewrap", outcome, code, more); rerr != nil {
			err = errors.Join(err, rerr)
		}
	}()
	left = plan.left()
	visible := map[string]bool{}
	for _, r := range append(slices.Clone(listed), f.remove...) {
		visible[r] = true
	}
	block, err := o.newBlock(ctx, wrapView{ItemServiceClient: o.items, erased: o.erased, visible: visible, unproven: plan.unproven, counts: counts},
		atoomseal.RulesFunc(func(_ context.Context, r atoomseal.Request) (atoomseal.Decision, error) {
			if r.Op == atoomseal.OpRewrap || r.Op == atoomseal.OpRewrapRemove && len(f.remove) > 0 {
				return atoomseal.Decision{}, nil
			}
			return atoomseal.Decision{}, errors.New("audit-seal rewrap wraps and nothing else")
		}))
	if err != nil {
		return err
	}
	defer block.Close()
	_, err = block.Rewrap(ctx, connect.NewRequest(&sealv1alpha1.RewrapRequest{RemoveUnlisted: len(f.remove) > 0}))
	_, _ = fmt.Fprintf(stdout, "written: %d, removed: %d\n", counts.written.Load(), counts.deleted.Load())
	if err != nil {
		return fmt.Errorf("the pass failed after the changes counted above: %w", err)
	}
	after, err := planRewrap(ctx, o.items, o.erased, own, listed, f.remove)
	if err != nil {
		return err
	}
	left = after.left()
	switch n := after.changes(); {
	case sum(after.bad) > 0:
		code = "bad_wraps"
		return badWraps(after)
	case n > 0:
		code = "incomplete"
		return fmt.Errorf("%d changes are still to be made: read the warnings above, and run rewrap again to see them", n)
	case left > 0:
		code = "left"
		return leftWraps(after)
	}
	outcome, code = outcomeRewrapped, ""
	return nil
}

func badWraps(p rewrapPlan) error {
	if n := sum(p.bad); n > 0 {
		return fmt.Errorf("%d wraps of listed recipients are bad: those recipients cannot open their data keys", n)
	}
	return nil
}

func leftWraps(p rewrapPlan) error {
	if n := p.left(); n > 0 {
		return fmt.Errorf("%d wraps of the recipients named for removal STAY: they are not removed by this command", n)
	}
	return nil
}
