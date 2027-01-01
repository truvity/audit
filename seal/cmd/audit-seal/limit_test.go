package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"

	atoomseal "atoom.id/blocks/seal"
	sealv1 "atoom.id/blocks/seal/gen/atoom/seal/v1alpha1"
	storev1alpha1 "atoom.id/store/gen/atoom/store/v1alpha1"

	"github.com/truvity/audit/seal"
)

// The seal host reads at most seal.RequestMax of a request message (atoom's socket, 0.21.0) and answers a larger one
// resource_exhausted before the block sees it. A Seal of the most the block seals (1 MiB), which is what the writer sends of a refused
// message at most, passes; one of RequestMax and a byte is refused for its size before the block.
func TestARequestOverTheReadLimitIsRefused(t *testing.T) {
	skipForbiddenUID(t)
	dir := shortDir(t)
	keyDir := filepath.Join(dir, "keys")
	if err := os.Mkdir(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	storeSock := filepath.Join(dir, "store.sock")
	serveStore(t, newTestStore(storev1alpha1.Durability_DURABILITY_STRICT), storeSock)
	sock := filepath.Join(dir, "seal.sock")
	startSeal(t, sock, "--installation", "example-a", "--scope", testScope, "--key-driver", "software", "--key-dir", keyDir,
		"--store-driver", "socket", "--store-socket", storeSock, "--config-dir", erasedDir(t, 1), "--caller", ownUID()+"=writer:project-a",
		"--no-recovery-key")
	c := sealClient(sock)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	addr := []string{testScope, "example-a", "audit-quarantine", "project-a/quarantine/main/message-1"}
	seals := func(n int) error {
		_, err := c.Seal(ctx, connect.NewRequest(&sealv1.SealRequest{Purpose: seal.PurposeEvidence, Scope: "example-a", Address: addr, Plaintext: make([]byte, n)}))
		return err
	}
	if err := seals(atoomseal.MaxValue); err != nil {
		t.Fatalf("a Seal of %d bytes: %v", atoomseal.MaxValue, err)
	}
	if err := seals(seal.RequestMax + 1); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("a Seal of %d bytes: %v, want resource_exhausted", seal.RequestMax+1, err)
	}
}
