package writerd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	storev1alpha1 "atoom.id/store/gen/atoom/store/v1alpha1"

	"github.com/truvity/audit/writer/internal/logverify"
)

// The verifier of `audit-writer verify` (writer/internal/logverify) over logs that the writer itself writes, with the
// test verifier of verify_test.go as the second opinion. The two share no code, and neither shares code with the writer.

// sameAsLogverify fails unless logverify accepts the log that the test verifier summarised, with the same size and root.
func sameAsLogverify(t *testing.T, dir, vkey, summary string) {
	t.Helper()
	res := logverified(t, dir, vkey)
	want := fmt.Sprintf("ok: %s\nsize %d\nroot %s\n", res.Origin, res.Size, res.RootHash)
	if !strings.HasPrefix(summary, want) {
		t.Fatalf("logverify reads %q, the test verifier %q", want, summary)
	}
}

func logverified(t *testing.T, dir, vkey string) *logverify.Result {
	t.Helper()
	k, err := logverify.ParseKey(vkey)
	if err != nil {
		t.Fatal(err)
	}
	res, err := logverify.Verify(dir, k, "")
	if err != nil {
		t.Fatalf("logverify does not accept the writer's log: %v", err)
	}
	return res
}

// verifies: REQ-AUDIT-236, REQ-AUDIT-408
func TestLogverifyTakesTheEpochLineOfAWriterUnderALease(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	s := e.replica("replica-a", newLeaseStore(storev1alpha1.Durability_DURABILITY_STRICT), longLease).holder(t)
	process(t, s, newMessage(t, em, "key.sign", "acme"))
	process(t, s, newMessage(t, em, "key.sign", "globex"))
	if ext := checkpointExt(t, e, "checkpoint"); !slices.Equal(ext, []string{"epoch 1"}) {
		t.Fatalf("the checkpoint has the extension %q", ext)
	}
	e.mustVerify(t)
}

// verifies: REQ-AUDIT-167, REQ-AUDIT-408
func TestLogverifyTakesAUsageLog(t *testing.T) {
	e := newEnv(t)
	e.metered()
	em := usageEmitter(t)
	s := e.direct(t)
	process(t, s, usageMessage(t, em, "acme", nil, twoUses()...))
	process(t, s, usageMessage(t, em, "globex", nil, twoUses()...))

	const origin = "example.test/dev/example/usage/main"
	vkey := e.key.verifier(t, origin)
	summary, err := verifyLog(e.usageDir(), vkey)
	if err != nil {
		t.Fatalf("the usage log does not verify: %v", err)
	}
	sameAsLogverify(t, e.usageDir(), vkey, summary)
	e.mustVerify(t)

	// One key, another name: the audit log's verifier key does not open the usage log.
	k, err := logverify.ParseKey(e.verifier())
	if err != nil {
		t.Fatal(err)
	}
	_, err = logverify.Verify(e.usageDir(), k, "")
	wantReason(t, err, "checkpoint.signature")
}

func wantReason(t *testing.T, err error, reason string) {
	t.Helper()
	var r *logverify.Refusal
	if !errors.As(err, &r) || r.Reason != reason {
		t.Fatalf("err = %v, want the refusal %q", err, reason)
	}
}

func copyTree(t *testing.T, from string) string {
	t.Helper()
	to := t.TempDir()
	if err := os.CopyFS(to, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	return to
}

// A log of more than two full tiles, written by the writer in three batches, then damaged one way at a time.
//
// verifies: REQ-AUDIT-026, REQ-AUDIT-056, REQ-AUDIT-408
func TestLogverifyRefusesADamagedLogOfTheWriter(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	s := e.direct(t)
	for range 3 {
		ms := make([]message, 200)
		for i := range ms {
			ms[i] = newMessage(t, em, "key.sign", "acme")
		}
		if err := s.processBatch(context.Background(), deliveries(ms...)); err != nil {
			t.Fatal(err)
		}
	}
	e.mustVerify(t)
	size := logverified(t, e.logDir(), e.verifier()).Size

	var files []string
	if err := fs.WalkDir(os.DirFS(e.logDir()), ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, p)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// The newest of each kind, which the head reads.
	partial := func(prefix string) string {
		want := fmt.Sprintf("%s.p/%d", prefix, size%256)
		if !slices.Contains(files, want) {
			t.Fatalf("no %s among %v", want, files)
		}
		return want
	}
	lastBundle := partial(fmt.Sprintf("tile/entries/%03d", size/256))
	lastTile := partial(fmt.Sprintf("tile/0/%03d", size/256))
	upperTile := fmt.Sprintf("tile/1/000.p/%d", size/256)
	var history string
	for _, f := range files {
		if strings.HasPrefix(f, "checkpoints/") {
			history = f
			break
		}
	}

	flip := func(rel string, at int) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			p := filepath.Join(dir, filepath.FromSlash(rel))
			b, err := os.ReadFile(p) //nolint:gosec // a test directory
			if err != nil {
				t.Fatal(err)
			}
			if at < 0 {
				at += len(b)
			}
			b[at] ^= 1
			if err := os.WriteFile(p, b, 0o600); err != nil { //nolint:gosec // a test directory
				t.Fatal(err)
			}
		}
	}
	remove := func(rel string) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
				t.Fatal(err)
			}
		}
	}
	cut := func(rel string) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			p := filepath.Join(dir, filepath.FromSlash(rel))
			st, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(p, st.Size()-3); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, c := range map[string]struct {
		damage func(*testing.T, string)
		reason string
	}{
		"a byte of an entry bundle":        {flip("tile/entries/000", -1), "tile/entries/000.entry"},
		"a byte of the newest bundle":      {flip(lastBundle, -1), lastBundle + ".entry"},
		"a byte of a full hash tile":       {flip("tile/0/000", 40), "tile/0/000.hash"},
		"a byte of the newest hash tile":   {flip(lastTile, 7), lastTile + ".hash"},
		"a byte of a tile of level 1":      {flip(upperTile, 3), upperTile + ".hash"},
		"a byte of the checkpoint":         {flip("checkpoint", 2), "checkpoint.signature"},
		"a byte of a checkpoint of before": {flip(history, 2), history + ".signature"},
		"a missing hash tile":              {remove("tile/0/001"), "tile/0/001.missing"},
		"a missing entry bundle":           {remove("tile/entries/001"), "tile/entries/001.missing"},
		"a cut entry bundle":               {cut("tile/entries/000"), "tile/entries/000.format"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := copyTree(t, e.logDir())
			c.damage(t, dir)
			k, err := logverify.ParseKey(e.verifier())
			if err != nil {
				t.Fatal(err)
			}
			_, err = logverify.Verify(dir, k, "")
			wantReason(t, err, c.reason)
			if out, err := verifyLog(dir, e.verifier()); err == nil {
				t.Fatalf("the test verifier accepts it: %s", out)
			}
		})
	}
	t.Run("another key", func(t *testing.T) {
		vkey := newEnv(t).verifier()
		k, err := logverify.ParseKey(vkey)
		if err != nil {
			t.Fatal(err)
		}
		_, err = logverify.Verify(e.logDir(), k, "")
		wantReason(t, err, "checkpoint.signature")
		if _, err := verifyLog(e.logDir(), vkey); err == nil {
			t.Fatal("the test verifier accepts another key")
		}
	})
	t.Run("another origin", func(t *testing.T) {
		k, err := logverify.ParseKey(e.verifier())
		if err != nil {
			t.Fatal(err)
		}
		_, err = logverify.Verify(e.logDir(), k, "example.test/other")
		wantReason(t, err, "checkpoint.origin")
	})
}

// copyLog copies the objects of the log's directory that want takes, as a client that copies a bucket does: one object at
// a time, while the writer may be writing. A file of the blob's own making (a temporary one, a pointer half replaced) is no
// object and is left.
func copyLog(t *testing.T, from, to string, want func(rel string) bool) {
	t.Helper()
	err := fs.WalkDir(os.DirFS(from), ".", func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // a temporary file that went while the directory was read
		}
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") || strings.HasSuffix(p, ".new") || !want(p) {
			return err
		}
		b, err := os.ReadFile(filepath.Join(from, filepath.FromSlash(p))) //nolint:gosec // a test directory
		if err != nil {
			return err
		}
		q := filepath.Join(to, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(q), 0o750); err != nil {
			return err
		}
		return os.WriteFile(q, b, 0o600) //nolint:gosec // a test directory
	})
	if err != nil {
		t.Error(err)
	}
}

func isTile(rel string) bool   { return strings.HasPrefix(rel, "tile/") }
func notATile(rel string) bool { return !isTile(rel) }
func isMissing(err error) bool {
	var r *logverify.Refusal
	return errors.As(err, &r) && strings.HasSuffix(r.Reason, ".missing")
}

// A copy taken while the writer writes: checkpoints first and then the tiles always verifies, with the entries past the
// newest checkpoint left unchecked; the other order says that a file is missing and never that one does not fit.
//
// verifies: REQ-AUDIT-408, REQ-AUDIT-411
func TestLogverifyOfACopyTakenWhileTheWriterWrites(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	s := e.direct(t)
	batch := func(n int) {
		ms := make([]message, n)
		for i := range ms {
			ms[i] = newMessage(t, em, "key.sign", "acme")
		}
		if err := s.processBatch(context.Background(), deliveries(ms...)); err != nil {
			t.Error(err)
		}
	}
	k, err := logverify.ParseKey(e.verifier())
	if err != nil {
		t.Fatal(err)
	}
	batch(5)

	// Between the two halves of a copy the writer goes on, inside one bundle and across the end of one.
	for _, n := range []int{3, 300} {
		before := logverified(t, e.logDir(), e.verifier()).Size

		right := t.TempDir()
		copyLog(t, e.logDir(), right, notATile)
		wrong := t.TempDir()
		copyLog(t, e.logDir(), wrong, isTile)
		batch(n)
		copyLog(t, e.logDir(), right, isTile)
		copyLog(t, e.logDir(), wrong, notATile)

		res, err := logverify.Verify(right, k, "")
		if err != nil || res.Size != before || !res.Later {
			t.Fatalf("checkpoints first, %d more: %+v, %v", n, res, err)
		}
		if _, err := logverify.Verify(wrong, k, ""); !isMissing(err) {
			t.Fatalf("tiles first, %d more: %v, want a missing file", n, err)
		}
	}
	if res := logverified(t, e.logDir(), e.verifier()); res.Later {
		t.Fatalf("a whole log has no later entries: %+v", res)
	}

	// And with the writer running beside the copies.
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			select {
			case <-stop:
				return
			default:
				batch(1 + i%40)
			}
		}
	}()
	defer func() { close(stop); <-done }()
	for range 15 {
		right := t.TempDir()
		copyLog(t, e.logDir(), right, notATile)
		copyLog(t, e.logDir(), right, isTile)
		if _, err := logverify.Verify(right, k, ""); err != nil {
			t.Fatalf("checkpoints first: %v", err)
		}
		wrong := t.TempDir()
		copyLog(t, e.logDir(), wrong, isTile)
		copyLog(t, e.logDir(), wrong, notATile)
		if _, err := logverify.Verify(wrong, k, ""); err != nil && !isMissing(err) {
			t.Fatalf("tiles first: %v", err)
		}
	}
}
