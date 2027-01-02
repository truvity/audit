package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	sealv1 "atoom.id/blocks/seal/gen/atoom/seal/v1alpha1"
	storev1alpha1 "atoom.id/store/gen/atoom/store/v1alpha1"

	"github.com/truvity/audit/seal"
)

// An untrusted wrap of the running month's pseudonym key is not written over, also where the installation's wrapping key is the
// only recipient: the call is refused and the item stays, so that a wrong setting or a changed item costs no key.
func TestAnUntrustedPseudonymWrapIsNotWrittenOver(t *testing.T) {
	skipForbiddenUID(t)
	dir := shortDir(t)
	keyDir := filepath.Join(dir, "keys")
	if err := os.Mkdir(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	store := newTestStore(storev1alpha1.Durability_DURABILITY_STRICT)
	storeSock, sock := filepath.Join(dir, "store.sock"), filepath.Join(dir, "seal.sock")
	serveStore(t, store, storeSock)
	args := []string{"--installation", "example-a", "--scope", testScope, "--key-driver", "software", "--key-dir", keyDir,
		"--store-driver", "socket", "--store-socket", storeSock, "--config-dir", erasedDir(t, 1), "--no-recovery-key",
		"--caller", ownUID() + "=emitter:project-a", "--pseudonym-label", "project-a=example-pseudonym-v1"}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	now := time.Now().UTC()
	req := &sealv1.MacRequest{Purpose: seal.PurposePseudonym, Scope: "example-a", Label: "example-pseudonym-v1",
		Input: []byte("s"), Generation: uint32(now.Year()*100 + int(now.Month()))} //nolint:gosec // a year and a month

	first := startSeal(t, sock, args...)
	if _, err := sealClient(sock).Mac(ctx, connect.NewRequest(req)); err != nil {
		t.Fatal(err)
	}
	first.stop()

	// One byte of the wrapped key of the only wrap is changed.
	store.mu.Lock()
	var key string
	for k, v := range store.items {
		if _, _, _, ok := parseWrapItem(k); !ok {
			continue
		}
		if key != "" {
			t.Fatal("more than one wrap")
		}
		w := &sealv1.DataKeyWrap{}
		if err := proto.Unmarshal(v.GetValue(), w); err != nil {
			t.Fatal(err)
		}
		w.WrappedKey[0] ^= 1
		b, err := proto.Marshal(w)
		if err != nil {
			t.Fatal(err)
		}
		key, v.Value = k, b
	}
	if key == "" {
		t.Fatal("no wrap")
	}
	before := proto.Clone(store.items[key]).(*storev1alpha1.DriverItem)
	count := len(store.items)
	store.mu.Unlock()

	second := startSeal(t, sock, args...)
	for range 2 {
		_, err := sealClient(sock).Mac(ctx, connect.NewRequest(req))
		if got := refusedFor(err); got != "unavailable/wrap" {
			t.Fatalf("the pseudonym: %s, want unavailable/wrap", got)
		}
	}
	second.stop()

	store.mu.Lock()
	defer store.mu.Unlock()
	after := store.items[key]
	if len(store.items) != count || after.GetVersion() != before.GetVersion() || !bytes.Equal(after.GetValue(), before.GetValue()) {
		t.Fatalf("the store was written: %d items, want %d", len(store.items), count)
	}
}
