package sealmac

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	atoomseal "atoom.id/blocks/seal"
	"atoom.id/blocks/seal/gen/atoom/seal/v1alpha1/sealv1alpha1connect"
	"atoom.id/common/call"
	"atoom.id/common/refusal"
	"atoom.id/key/gen/atoom/key/v1alpha1/keyv1alpha1connect"
	"atoom.id/key/software"
	"atoom.id/socket"
	"atoom.id/store/gen/atoom/store/v1alpha1/storev1alpha1connect"
	"atoom.id/store/memory"

	"github.com/truvity/audit/emitter"
)

// realBlock is atoom's seal block in memory, over the software key driver and the memory store, with rules that refuse as audit's
// seal host does: rule for another label than the project's, erased for the tenant "gone".
func realBlock(t *testing.T) (*Mac, *logBuffer) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	purposes := []atoomseal.Purpose{{Name: emitter.PseudonymPurpose, Use: atoomseal.UseMac, CallerGeneration: true}}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // the key driver wants a directory that is its user's alone
		t.Fatal(err)
	}
	keys, err := software.New(software.Options{StateDir: dir, Purposes: atoomseal.KeyPurposes(atoomseal.DefaultWrappingPurpose, purposes)})
	if err != nil {
		t.Fatal(err)
	}
	store, err := memory.New(memory.Options{})
	if err != nil {
		t.Fatal(err)
	}
	khc, kstop := socket.InProcess(keys.Handler())
	t.Cleanup(kstop)
	shc, sstop := socket.InProcess(store.Handler())
	t.Cleanup(sstop)
	block, err := atoomseal.New(ctx, atoomseal.Options{
		Keys:     keyv1alpha1connect.NewKeyStoreServiceClient(khc, "http://key", call.ClientOptions()...),
		Items:    storev1alpha1connect.NewItemServiceClient(shc, "http://store", call.ClientOptions()...),
		Purposes: purposes, Installation: "example-a", Wraps: atoomseal.WrapsProven,
		Rules: atoomseal.RulesFunc(func(_ context.Context, r atoomseal.Request) (atoomseal.Decision, error) {
			switch {
			case r.Label != "example/pseudonym":
				return atoomseal.Decision{}, context.Canceled // any error that is not a Connect error is rule
			case r.Scope == "gone":
				return atoomseal.Decision{}, refusal.New(connect.CodePermissionDenied, "erased", "")
			case r.Scope == "unmade":
				return atoomseal.Decision{}, nil // may make no key
			}
			return atoomseal.Decision{MayCreate: true}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(block.Close)
	hc, stop := socket.InProcess(block.Handler())
	t.Cleanup(stop)
	log := &logBuffer{}
	return New(sealv1alpha1connect.NewSealServiceClient(hc, "http://seal", call.ClientOptions()...),
		slog.New(slog.NewJSONHandler(log, nil))), log
}

func TestWithTheRealSealBlock(t *testing.T) {
	m, log := realBlock(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	first, err := m.Mac(ctx, request())
	if err != nil {
		t.Fatal(err)
	}
	again, err := m.Mac(ctx, request())
	if err != nil || !bytes.Equal(first, again) {
		t.Fatalf("the same input gave another hash: %v", err)
	}
	if p, err := emitter.FormatPseudonym("202701", first); err != nil || !strings.HasPrefix(p, "p1.202701.") {
		t.Fatalf("%q %v", p, err)
	}
	next := request()
	next.Epoch = "202702"
	if other, err := m.Mac(ctx, next); err != nil || bytes.Equal(first, other) {
		t.Fatalf("another month gave the same hash: %v", err)
	}

	for name, c := range map[string]struct {
		change func(*emitter.MacRequest)
		reason string
		kind   emitter.RefusalKind
	}{
		"erased":        {func(r *emitter.MacRequest) { r.Tenant = "gone" }, "erased", emitter.KindRowWrong},
		"another label": {func(r *emitter.MacRequest) { r.Label = "other" }, "rule", emitter.KindRowWaits},
		"no new key":    {func(r *emitter.MacRequest) { r.Tenant = "unmade" }, "keys", emitter.KindRowWaits},
	} {
		r := request()
		c.change(&r)
		_, err := m.Mac(ctx, r)
		reason, _ := refusal.Reason(err)
		if reason != c.reason || emitter.RefusalKindOf(err) != c.kind {
			t.Errorf("%s: %v (%s), want %s (%s)", name, err, emitter.RefusalKindOf(err), c.reason, c.kind)
		}
		leaks(t, "the error of "+name, everything(err))
	}
	leaks(t, "the log", log.String())
}
