package logverify

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// keepFile puts checkpoints/<name> of one copy of a log into another, as a person does who kept it from an earlier run
// (docs/runbooks/verify-a-log.md#keep-a-checkpoint-for-the-next-run).
func keepFile(t *testing.T, from, to *fixtureLog, name string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(from.dir, "checkpoints", name)) //nolint:gosec // test fixture
	if err != nil {
		t.Fatal(err)
	}
	to.write(t, filepath.Join("checkpoints", name), b)
}

// A log that the holder of the signing key has written again with another history verifies on its own. With the
// checkpoints/<size> file kept from an earlier run put into the copy, it is refused.
//
// verifies: REQ-AUDIT-408
func TestAKeptCheckpointShowsARewrittenLog(t *testing.T) {
	const kept = "600"
	key := newFixtureKey(t)
	honest := newFixtureLog(t, key, fixtureEntries, 300, 600)
	rewrittenEntry := func(i int) []byte {
		if i == 10 {
			return []byte("another entry 10")
		}
		return fixtureEntry(i)
	}
	cases := []struct {
		name   string
		copyOf func(t *testing.T) *fixtureLog
		reason string
	}{
		{"rewritten, the same size", func(t *testing.T) *fixtureLog {
			return newFixtureLogOf(t, key, fixtureEntries, rewrittenEntry, 300, 600)
		}, "checkpoints/600.fork"},
		{"rewritten, larger, with its own checkpoint of that size", func(t *testing.T) *fixtureLog {
			return newFixtureLogOf(t, key, 900, rewrittenEntry, 300, 600, 900)
		}, "checkpoints/600.inconsistent"},
		{"rewritten, larger, with no checkpoint of that size", func(t *testing.T) *fixtureLog {
			return newFixtureLogOf(t, key, 900, rewrittenEntry, 900)
		}, "checkpoints/600.inconsistent"},
		{"cut back, the later files gone", func(t *testing.T) *fixtureLog {
			return newFixtureLog(t, key, 400, 300, 400)
		}, ".missing"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := c.copyOf(t)
			if _, err := Verify(l.dir, mustKey(t, key.vkey), fixtureOrigin); err != nil {
				t.Fatalf("without the kept file: %v", err)
			}
			keepFile(t, honest, l, kept)
			_, err := Verify(l.dir, mustKey(t, key.vkey), fixtureOrigin)
			if got := reasonOf(t, err); !strings.HasSuffix(got, c.reason) {
				t.Fatalf("reason = %q, want %q", got, c.reason)
			}
		})
	}
}

// A log that only grew verifies with the kept file, and a log whose pointer alone was cut back, with the later files
// still there, is read up to the kept size.
//
// verifies: REQ-AUDIT-408
func TestAKeptCheckpointOfALogThatStillHoldsIt(t *testing.T) {
	key := newFixtureKey(t)
	honest := newFixtureLog(t, key, fixtureEntries, 300, 600)

	grown := newFixtureLog(t, key, 900, 300, 900)
	keepFile(t, honest, grown, "600")
	res, err := Verify(grown.dir, mustKey(t, key.vkey), fixtureOrigin)
	if err != nil || res.Size != 900 {
		t.Fatalf("a log that grew: %+v, %v", res, err)
	}

	cut := newFixtureLog(t, key, fixtureEntries, 300)
	// A writer leaves the partial tiles and bundles of earlier batches in place, so the log as it was at 300 entries is
	// still there too.
	shorter := newFixtureLog(t, key, 300)
	if err := os.CopyFS(filepath.Join(cut.dir, "tile/1/000.p"), os.DirFS(filepath.Join(shorter.dir, "tile/1/000.p"))); err != nil {
		t.Fatal(err)
	}
	cut.write(t, "checkpoint", cut.checkpoint(t, key, 300, cut.rootAt(t, 300)))
	res, err = Verify(cut.dir, mustKey(t, key.vkey), fixtureOrigin)
	if err != nil || res.Size != 300 {
		t.Fatalf("the pointer cut back: %+v, %v", res, err)
	}
	keepFile(t, honest, cut, "600")
	res, err = Verify(cut.dir, mustKey(t, key.vkey), fixtureOrigin)
	if err != nil || res.Size != fixtureEntries {
		t.Fatalf("the pointer cut back, with the kept file: %+v, %v", res, err)
	}
}
