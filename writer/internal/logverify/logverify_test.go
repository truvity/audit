package logverify

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	tdlog "github.com/transparency-dev/formats/log"
	tdnote "github.com/transparency-dev/formats/note"
	"golang.org/x/mod/sumdb/note"
)

// 600 entries make two full tiles, a partial tile of 88 hashes and a partial level-1 tile.
const fixtureEntries = 600

// goWriterLog is a log the writer itself made (writer/internal/writerd, fixture_test.go).
const goWriterLog = "../writerd/testdata/go-writer"

// reasonOf is the reason of a refusal.
func reasonOf(t *testing.T, err error) string {
	t.Helper()
	var r *Refusal
	if !errors.As(err, &r) {
		t.Fatalf("err = %v, want a refusal", err)
	}
	return r.Reason
}

// A log the writer made verifies, byte for byte as stored, and every checkpoint of it opens with
// github.com/transparency-dev/formats, the reference the C2SP signed-note standard names for signature type 0x02, with
// nothing of this package or torchwood in between.
//
// verifies: REQ-AUDIT-026, REQ-AUDIT-408
func TestTheWritersFixtureVerifiesAndOpensWithTheReference(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(goWriterLog, "vkey"))
	if err != nil {
		t.Fatal(err)
	}
	vkey := strings.TrimSpace(string(b))
	dir := filepath.Join(goWriterLog, "audit", "main")
	res, err := Verify(dir, mustKey(t, vkey), "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Checkpoints != 5 || res.Size != 44 {
		t.Fatalf("%+v", res)
	}
	v, err := tdnote.NewECDSAVerifier(vkey)
	if err != nil {
		t.Fatalf("the reference refuses the verifier key: %v", err)
	}
	hist, err := filepath.Glob(filepath.Join(dir, "checkpoints", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range append(hist, filepath.Join(dir, "checkpoint")) {
		raw, err := os.ReadFile(f) //nolint:gosec // a test fixture
		if err != nil {
			t.Fatal(err)
		}
		n, err := note.Open(raw, note.VerifierList(v))
		if err != nil || len(n.Sigs) != 1 {
			t.Fatalf("%s does not open with the reference verifier: %v", f, err)
		}
		var cp tdlog.Checkpoint
		if rest, err := cp.Unmarshal([]byte(n.Text)); err != nil || len(rest) != 0 || len(cp.Hash) != 32 {
			t.Fatalf("%s: the reference parser reads %q: rest %q, %v", f, n.Text, rest, err)
		}
		if base := filepath.Base(f); base != "checkpoint" && base != strconv.FormatUint(cp.Size, 10) {
			t.Fatalf("%s names size %d", f, cp.Size)
		}
	}
}

// verifies: REQ-AUDIT-408
func TestVerify(t *testing.T) {
	l := newFixtureLog(t, newFixtureKey(t), fixtureEntries, 100, 300)
	res, err := Verify(l.dir, mustKey(t, l.key.vkey), fixtureOrigin)
	if err != nil {
		t.Fatal(err)
	}
	if res.Size != fixtureEntries || res.Origin != fixtureOrigin || res.Checkpoints != 3 {
		t.Fatalf("%+v", res)
	}
	empty := newFixtureLog(t, newFixtureKey(t), 0)
	if _, err := Verify(empty.dir, mustKey(t, empty.key.vkey), ""); err != nil {
		t.Fatalf("an empty log: %v", err)
	}
}

// A log that was changed in any part is refused with a reason that names the file.
//
// verifies: REQ-AUDIT-026, REQ-AUDIT-056, REQ-AUDIT-408
func TestVerifyRefusals(t *testing.T) {
	other := newFixtureKey(t)
	cases := []struct {
		name    string
		breakIt func(t *testing.T, l *fixtureLog)
		origin  string
		reason  string
	}{
		{"tampered level-0 tile", func(t *testing.T, l *fixtureLog) { l.flip(t, "tile/0/000", 40) }, "", "tile/0/000.hash"},
		{"tampered partial tile", func(t *testing.T, l *fixtureLog) { l.flip(t, "tile/0/002.p/88", 7) }, "", "tile/0/002.p/88.hash"},
		{"tampered level-1 tile", func(t *testing.T, l *fixtureLog) { l.flip(t, "tile/1/000.p/2", 3) }, "", "tile/1/000.p/2.hash"},
		{"tampered entry", func(t *testing.T, l *fixtureLog) { l.flip(t, "tile/entries/001", 5) }, "", "tile/entries/001.entry"},
		{"truncated entry bundle", func(t *testing.T, l *fixtureLog) {
			p := filepath.Join(l.dir, "tile/entries/000")
			b, _ := os.ReadFile(p)                                       //nolint:gosec // test fixture
			if err := os.WriteFile(p, b[:len(b)-3], 0o644); err != nil { //nolint:gosec // test fixture
				t.Fatal(err)
			}
		}, "", "tile/entries/000.format"},
		{"missing tile", func(t *testing.T, l *fixtureLog) {
			if err := os.Remove(filepath.Join(l.dir, "tile/0/001")); err != nil {
				t.Fatal(err)
			}
		}, "", "tile/0/001.missing"},
		{"tampered checkpoint text", func(t *testing.T, l *fixtureLog) {
			p := filepath.Join(l.dir, "checkpoint")
			b, _ := os.ReadFile(p) //nolint:gosec // test fixture
			b = []byte(strings.Replace(string(b), "\n600\n", "\n599\n", 1))
			if err := os.WriteFile(p, b, 0o644); err != nil { //nolint:gosec // test fixture
				t.Fatal(err)
			}
		}, "", "checkpoint.signature"},
		{"checkpoint signed by another key", func(t *testing.T, l *fixtureLog) {
			l.write(t, "checkpoint", l.checkpoint(t, other, fixtureEntries, l.rootAt(t, fixtureEntries)))
		}, "", "checkpoint.signature"},
		{"size beyond the tiles", func(t *testing.T, l *fixtureLog) {
			// A validly signed checkpoint that claims 900 entries when the blobs hold 600.
			l.write(t, "checkpoint", l.checkpoint(t, l.key, 900, l.rootAt(t, fixtureEntries)))
		}, "", ".missing"},
		{"root hash that does not belong to the size", func(t *testing.T, l *fixtureLog) {
			l.write(t, "checkpoint", l.checkpoint(t, l.key, fixtureEntries, l.rootAt(t, 300)))
		}, "", "checkpoint.hash"},
		{"history checkpoint inconsistent with the head", func(t *testing.T, l *fixtureLog) {
			l.write(t, "checkpoints/300", l.checkpoint(t, l.key, 300, l.rootAt(t, 299)))
		}, "", "checkpoints/300.inconsistent"},
		{"history file named for another size", func(t *testing.T, l *fixtureLog) {
			l.write(t, "checkpoints/301", l.checkpoint(t, l.key, 300, l.rootAt(t, 300)))
		}, "", "checkpoints/301.size"},
		{"other origin", func(*testing.T, *fixtureLog) {}, "example.com/other", "checkpoint.origin"},
		{"no checkpoint", func(t *testing.T, l *fixtureLog) {
			if err := os.Remove(filepath.Join(l.dir, "checkpoint")); err != nil {
				t.Fatal(err)
			}
		}, "", "checkpoint.missing"},
		{"missing entry bundle", func(t *testing.T, l *fixtureLog) {
			if err := os.Remove(filepath.Join(l.dir, "tile/entries/001")); err != nil {
				t.Fatal(err)
			}
		}, "", "tile/entries/001.missing"},
		{"a tile that is a link", func(t *testing.T, l *fixtureLog) { l.link(t, "tile/0/001") }, "", "tile/0/001.type"},
		{"a checkpoint that is a link", func(t *testing.T, l *fixtureLog) { l.link(t, "checkpoints/300") }, "", "checkpoints/300.type"},
		{"a directory of tiles that is a link", func(t *testing.T, l *fixtureLog) { l.link(t, "tile/entries") }, "", "tile/entries.type"},
		{"a history that is a link", func(t *testing.T, l *fixtureLog) { l.link(t, "checkpoints") }, "", "checkpoints.type"},
		{"a pointer that is a directory", func(t *testing.T, l *fixtureLog) {
			p := filepath.Join(l.dir, "checkpoint")
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(p, 0o755); err != nil { //nolint:gosec // test fixture
				t.Fatal(err)
			}
		}, "", "checkpoint.type"},
		{"a name with a line break", func(t *testing.T, l *fixtureLog) { l.write(t, "checkpoints/3\n00", []byte("x")) }, "", `"checkpoints/3\n00".name`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := newFixtureLog(t, newFixtureKey(t), fixtureEntries, 300)
			c.breakIt(t, l)
			_, err := Verify(l.dir, mustKey(t, l.key.vkey), c.origin)
			got := reasonOf(t, err)
			if !strings.Contains(got, c.reason) || strings.Contains(got, "\n") {
				t.Fatalf("reason = %q, want %q", got, c.reason)
			}
		})
	}
}

// link moves rel aside, outside the log, and leaves a symbolic link to it: the bytes are the same, and it is refused.
func (l *fixtureLog) link(t *testing.T, rel string) {
	t.Helper()
	moved := filepath.Join(t.TempDir(), "moved")
	p := filepath.Join(l.dir, rel)
	if err := os.Rename(p, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, p); err != nil {
		t.Fatal(err)
	}
}

// A file that a blob driver over a directory left half written is no object of the log.
//
// verifies: REQ-AUDIT-408
func TestALeftTemporaryFileIsNoPartOfTheLog(t *testing.T) {
	l := newFixtureLog(t, newFixtureKey(t), 300, 100)
	l.write(t, "checkpoints/.tmp-0123456789abcdef", []byte("half"))
	res, err := Verify(l.dir, mustKey(t, l.key.vkey), "")
	if err != nil || res.Checkpoints != 2 {
		t.Fatalf("%+v, %v", res, err)
	}
}

// verifies: REQ-AUDIT-408
func TestParseKeyRejects(t *testing.T) {
	key := newFixtureKey(t)
	if _, err := ParseKey(key.vkey); err != nil {
		t.Fatalf("a good key: %v", err)
	}
	if _, err := ParseKey(strings.Replace(key.vkey, "+", "+ff", 1)); err == nil {
		t.Fatal("a key with a wrong ID is accepted")
	}
	// The key ID of an ECDSA key is the hash of the key alone: the Ed25519 rule (name, newline, type, key) is refused.
	parts := strings.SplitN(key.vkey, "+", 3)
	data, _ := base64.StdEncoding.DecodeString(parts[2])
	sum := sha256.Sum256(append([]byte(parts[0]+"\n"), data...))
	if _, err := ParseKey(parts[0] + "+" + hex.EncodeToString(sum[:4]) + "+" + parts[2]); err == nil {
		t.Fatal("a key ID made with the Ed25519 rule is accepted")
	}
	// Type 0x01 is Ed25519.
	if _, err := ParseKey(parts[0] + "+" + parts[1] + "+" + base64.StdEncoding.EncodeToString(append([]byte{1}, data[1:]...))); err == nil {
		t.Fatal("signature type 0x01 is accepted")
	}
}

// verifies: REQ-AUDIT-408
func TestVerifyRefusesAnotherDigest(t *testing.T) {
	// A checkpoint signed over the SHA-384 digest, is not a standard note and is refused.
	key := newFixtureKey(t)
	l := newFixtureLog(t, key, 300)
	key.digest = func(msg []byte) []byte { d := sha512.Sum384(msg); return d[:] }
	l.write(t, "checkpoint", l.checkpoint(t, key, 300, l.rootAt(t, 300)))
	_, err := Verify(l.dir, mustKey(t, key.vkey), "")
	if got := reasonOf(t, err); got != "checkpoint.signature" {
		t.Fatalf("reason = %q", got)
	}
}

// verifies: REQ-AUDIT-408
func TestParseKeyRefusesAP384LogKey(t *testing.T) {
	// The log key is P-256: a verifier key of a P-384 key is not accepted.
	priv, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	spki, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(spki)
	vkey := fmt.Sprintf("log+%x+%s", sum[:4], base64.StdEncoding.EncodeToString(append([]byte{2}, spki...)))
	if _, err := ParseKey(vkey); err == nil || !strings.Contains(err.Error(), "P-256") {
		t.Fatalf("a P-384 verifier key: %v", err)
	}
}

func TestTilePath(t *testing.T) {
	for _, c := range []struct {
		level int
		n     int64
		w     int
		want  string
	}{
		{0, 0, 256, "tile/0/000"},
		{1, 7, 3, "tile/1/007.p/3"},
		{0, 1234067, 256, "tile/0/x001/x234/067"},
		{-1, 12, 256, "tile/entries/012"},
		{-1, 12, 5, "tile/entries/012.p/5"},
	} {
		if got := filepath.ToSlash(tilePath(c.level, c.n, c.w)); got != c.want {
			t.Errorf("tilePath(%d,%d,%d) = %q, want %q", c.level, c.n, c.w, got, c.want)
		}
	}
}

// A verifier key that the reference reads is read here to the same key, and one the reference refuses is refused.
// verifies: REQ-AUDIT-408
func TestVerifierKeyAgreesWithTheTransparencyDevVerifier(t *testing.T) {
	key := newFixtureKey(t)
	vkey := key.vkey
	ref, err := tdnote.NewECDSAVerifier(vkey)
	if err != nil {
		t.Fatal(err)
	}
	ours, err := ParseKey(vkey)
	if err != nil {
		t.Fatal(err)
	}
	if ours.Name() != ref.Name() || ours.KeyHash() != ref.KeyHash() {
		t.Fatalf("name %q/%q, key hash %08x/%08x", ours.Name(), ref.Name(), ours.KeyHash(), ref.KeyHash())
	}
	// A signature made as the standard says (ASN.1 DER ECDSA over the SHA-256 of the message) passes both; another does not.
	msg := []byte("a message\n")
	sig, err := ecdsa.SignASN1(rand.Reader, key.priv, sha256Of(msg))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []note.Verifier{ours, ref} {
		if !v.Verify(msg, sig) || v.Verify([]byte("another\n"), sig) || v.Verify(msg, sig[1:]) {
			t.Fatalf("%T disagrees on the signature", v)
		}
	}
}

// Parsing a checkpoint body: no panic, and what is accepted names an origin, a size and a root.
// verifies: REQ-AUDIT-026, REQ-AUDIT-408
func FuzzParseCheckpoint(f *testing.F) {
	root := base64.StdEncoding.EncodeToString(make([]byte, 32))
	for _, s := range []string{
		fixtureOrigin + "\n7\n" + root + "\n",
		fixtureOrigin + "\n0\n" + root + "\n",
		fixtureOrigin + "\n7\n" + root + "\nextension line\nanother\n",
		"\n\n\n\n", "a\n1\n\n", "a\n9223372036854775807\n" + root + "\n", "a\n-0\n" + root + "\n",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		cp, err := parseCheckpoint(text)
		if err != nil {
			return
		}
		if cp.Origin == "" || cp.N < 0 {
			t.Fatalf("accepted %q as %+v", text, cp)
		}
		// The body re-parses to the same checkpoint.
		again, err := parseCheckpoint(cp.String())
		if err != nil || again != cp {
			t.Fatalf("%q: %+v, then %+v, %v", text, cp, again, err)
		}
	})
}

func TestParseCheckpointRefusals(t *testing.T) {
	root := base64.StdEncoding.EncodeToString(make([]byte, 32))
	good := fixtureOrigin + "\n7\n" + root + "\n"
	if cp, err := parseCheckpoint(good + "extension\n"); err != nil || cp.Extension != "extension\n" {
		t.Fatalf("an extension line: %+v, %v", cp, err)
	}
	for name, text := range map[string]string{
		"empty":               "",
		"no trailing newline": strings.TrimSuffix(good, "\n"),
		"empty origin":        "\n7\n" + root + "\n",
		"size with a sign":    fixtureOrigin + "\n+7\n" + root + "\n",
		"size with a zero":    fixtureOrigin + "\n07\n" + root + "\n",
		"negative size":       fixtureOrigin + "\n-1\n" + root + "\n",
		"size beyond int64":   fixtureOrigin + "\n9223372036854775808\n" + root + "\n",
		"short root":          fixtureOrigin + "\n7\n" + base64.StdEncoding.EncodeToString(make([]byte, 31)) + "\n",
		"blank extension":     good + "\n",
		"three lines":         fixtureOrigin + "\n7\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseCheckpoint(text); err == nil {
				t.Fatalf("accepted %q", text)
			}
		})
	}
}

// The reader of checkpoints/<size>, audit's own object family: every name is a size, every file a
// checkpoint signed by the log key with that size, and a directory beyond the limits is refused, never read.
// verifies: REQ-AUDIT-026, REQ-AUDIT-408
func TestHistoryReaderRefusals(t *testing.T) {
	root := base64.StdEncoding.EncodeToString(make([]byte, 32))
	cases := []struct {
		name   string
		setup  func(t *testing.T, l *fixtureLog)
		reason string
	}{
		{"leading zero", func(t *testing.T, l *fixtureLog) {
			l.write(t, "checkpoints/0300", l.checkpoint(t, l.key, 300, l.rootAt(t, 300)))
		}, "checkpoints/0300.name"},
		{"sign", func(t *testing.T, l *fixtureLog) {
			l.write(t, "checkpoints/+300", l.checkpoint(t, l.key, 300, l.rootAt(t, 300)))
		}, "checkpoints/+300.name"},
		{"not a number", func(t *testing.T, l *fixtureLog) {
			l.write(t, "checkpoints/latest", l.checkpoint(t, l.key, 300, l.rootAt(t, 300)))
		}, "checkpoints/latest.name"},
		{"name longer than an int64", func(t *testing.T, l *fixtureLog) {
			l.write(t, "checkpoints/"+strings.Repeat("1", maxHistoryName+1), l.checkpoint(t, l.key, 300, l.rootAt(t, 300)))
		}, ".name"},
		{"beyond int64", func(t *testing.T, l *fixtureLog) { l.write(t, "checkpoints/9223372036854775808", []byte("x")) }, "9223372036854775808.name"},
		{"a directory", func(t *testing.T, l *fixtureLog) {
			if err := os.MkdirAll(filepath.Join(l.dir, "checkpoints", "300"), 0o755); err != nil { //nolint:gosec // test fixture
				t.Fatal(err)
			}
		}, "checkpoints/300.name"},
		{"unsigned", func(t *testing.T, l *fixtureLog) {
			l.write(t, "checkpoints/300", []byte(fixtureOrigin+"\n300\n"+root+"\n"))
		}, "checkpoints/300.signature"},
		{"empty file", func(t *testing.T, l *fixtureLog) { l.write(t, "checkpoints/300", nil) }, "checkpoints/300.signature"},
		{"over the length limit", func(t *testing.T, l *fixtureLog) {
			l.write(t, "checkpoints/300", bytes.Repeat([]byte("x"), maxCheckpointFile+1))
		}, "checkpoints/300.length"},
		{"signed but not a checkpoint", func(t *testing.T, l *fixtureLog) {
			l.write(t, "checkpoints/300", l.key.sign(t, "this is a note\n"))
		}, "checkpoints/300.format"},
		{"signed, with an extension line, for another size than its name", func(t *testing.T, l *fixtureLog) {
			r := l.rootAt(t, 299)
			l.write(t, "checkpoints/300", l.key.sign(t, fmt.Sprintf("%s\n299\n%s\nx\n", fixtureOrigin, base64.StdEncoding.EncodeToString(r[:]))))
		}, "checkpoints/300.size"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := newFixtureLog(t, newFixtureKey(t), 300)
			c.setup(t, l)
			_, err := Verify(l.dir, mustKey(t, l.key.vkey), "")
			if got := reasonOf(t, err); !strings.Contains(got, c.reason) {
				t.Fatalf("reason = %q, want %q", got, c.reason)
			}
		})
	}

	t.Run("no directory is an empty history", func(t *testing.T) {
		l := newFixtureLog(t, newFixtureKey(t), 10)
		got, err := historySizes(logDir(l.dir))
		if err != nil || len(got) != 0 {
			t.Fatalf("%v, %v", got, err)
		}
	})
}

// A history has no limit on its count: the writer makes one checkpoint for each sealed batch, for the life of the log,
// and a compliance lock forbids pruning. There is no constant to test at; this history is more than two batches of the
// directory reader (historyBatch), so the reader must go on past the first read.
// verifies: REQ-AUDIT-026, REQ-AUDIT-408
func TestHistoryHasNoLimitOnItsCount(t *testing.T) {
	const n = 2*historyBatch + 500
	sizes := make([]int64, 0, n)
	for s := int64(1); s <= n; s++ {
		sizes = append(sizes, s)
	}
	l := newFixtureLog(t, newFixtureKey(t), n, sizes...)
	got, err := historySizes(logDir(l.dir))
	if err != nil || len(got) != n || !slices.IsSorted(got) {
		t.Fatalf("sizes: %d, sorted %v, %v", len(got), slices.IsSorted(got), err)
	}
	res, err := Verify(l.dir, mustKey(t, l.key.vkey), "")
	if err != nil || res.Checkpoints != n+1 || res.Size != n {
		t.Fatalf("%+v, %v", res, err)
	}
}

// When several files are wrong the refusal is always the same one: names before files, and files in ascending size
// (the directory order does not decide it). The files lie in different reads of the directory.
// verifies: REQ-AUDIT-026, REQ-AUDIT-408
func TestHistoryRefusalIsDeterministic(t *testing.T) {
	const n = historyBatch + 300
	sizes := make([]int64, 0, n)
	for s := int64(1); s <= n; s++ {
		sizes = append(sizes, s)
	}
	run := func(t *testing.T, setup func(*fixtureLog)) string {
		t.Helper()
		l := newFixtureLog(t, newFixtureKey(t), n, sizes...)
		setup(l)
		var first string
		for i := range 5 {
			_, err := Verify(l.dir, mustKey(t, l.key.vkey), "")
			got := reasonOf(t, err)
			if i == 0 {
				first = got
			} else if got != first {
				t.Fatalf("reasons %q, then %q", first, got)
			}
		}
		return first
	}
	t.Run("bad signatures", func(t *testing.T) {
		got := run(t, func(l *fixtureLog) {
			for _, s := range []int{1200, 77, 1300, 400} {
				l.write(t, fmt.Sprintf("checkpoints/%d", s), []byte("not a note"))
			}
		})
		if got != "checkpoints/77.signature" {
			t.Fatalf("reason = %q", got)
		}
	})
	t.Run("bad names", func(t *testing.T) {
		got := run(t, func(l *fixtureLog) {
			for _, name := range []string{"zz", "0900", "-5", "latest"} {
				l.write(t, "checkpoints/"+name, []byte("x"))
			}
			l.write(t, "checkpoints/3", []byte("not a note")) // a bad file, which a bad name outranks
		})
		if got != "checkpoints/-5.name" {
			t.Fatalf("reason = %q", got)
		}
	})
}

// golang.org/x/mod opens a note with the first line of the log's key and drops a repeat of the same name and key
// ID unchecked, so a good line followed by a garbage or bad repeat would open. Two verifiers of one log must agree: every line of the key must verify (everyLineVerifies). A repeat of the same good line
// is no harm and is accepted; a bad line anywhere, first or last, refuses the note.
// verifies: REQ-AUDIT-026, REQ-AUDIT-408
func TestRepeatedSignatureLinesOfTheLogKey(t *testing.T) {
	key := newFixtureKey(t)
	l := newFixtureLog(t, key, 5)
	good := string(l.checkpoint(t, key, 5, l.rootAt(t, 5)))
	goodLine := good[strings.Index(good, "\n\n")+2:] // "— name b64\n"
	text := good[:strings.Index(good, "\n\n")+1]
	// A line of the log's key with a signature over other text: right shape, wrong signature.
	badLine := string(key.sign(t, text+"another line\n"))
	badLine = badLine[strings.Index(badLine, "\n\n")+2:]
	garbage := "\u2014 " + key.name + " " + base64.StdEncoding.EncodeToString(append(slices.Clone(key.id), "garbage"...)) + "\n"
	vk := mustKey(t, key.vkey)
	for name, c := range map[string]struct {
		note string
		ok   bool
	}{
		"one good line":               {text + "\n" + goodLine, true},
		"good, then the same again":   {text + "\n" + goodLine + goodLine, true},
		"good, then a garbage repeat": {text + "\n" + goodLine + garbage, false},
		"good, then a bad repeat":     {text + "\n" + goodLine + badLine, false},
		"bad, good, then good again":  {text + "\n" + badLine + goodLine + goodLine, false},
		"garbage first, then good":    {text + "\n" + garbage + goodLine, false},
		"bad first, then good":        {text + "\n" + badLine + goodLine, false},
		"only a bad line":             {text + "\n" + badLine, false},
	} {
		t.Run(name, func(t *testing.T) {
			l.write(t, "checkpoint", []byte(c.note))
			cp, err := readCheckpoint(logDir(l.dir), "checkpoint", vk)
			if c.ok != (err == nil) {
				t.Fatalf("accepted = %v, err %v", err == nil, err)
			}
			if err == nil && (cp.N != 5 || cp.Origin != fixtureOrigin) {
				t.Fatalf("read %+v", cp.Checkpoint)
			}
		})
	}
}

func mustKey(t *testing.T, vkey string) *Key {
	t.Helper()
	k, err := ParseKey(vkey)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// Reading checkpoints/<size> from a directory of any content: no panic, no hang, no read beyond the limits, and a
// checkpoint that is returned is signed by the log key, at the size its file is named for.
// verifies: REQ-AUDIT-026, REQ-AUDIT-408
func FuzzHistoryReader(f *testing.F) {
	key := newFixtureKey(f)
	l := newFixtureLog(f, key, 5)
	good := l.checkpoint(f, key, 5, l.rootAt(f, 5))
	f.Add("5", good)
	f.Add("5", []byte{})
	f.Add("05", good)
	f.Add("4", good)
	f.Add("-1", good)
	f.Add("9223372036854775807", good)
	f.Add("5", append(bytes.Clone(good), "extra"...))
	f.Add("5", bytes.ReplaceAll(good, []byte("\n\n"), []byte("\n")))
	vk, err := ParseKey(key.vkey)
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, name string, content []byte) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "checkpoints"), 0o755); err != nil { //nolint:gosec // a fuzz directory
			t.Fatal(err)
		}
		if strings.ContainsAny(name, "/\x00") || name == "" || name == "." || name == ".." {
			return // not a name a directory can hold
		}
		if err := os.WriteFile(filepath.Join(dir, "checkpoints", name), content, 0o600); err != nil {
			return // the file system refuses the name
		}
		sizes, err := historySizes(logDir(dir))
		if err != nil {
			return
		}
		for _, size := range sizes {
			cp, err := readHistoryFile(logDir(dir), size, fixtureOrigin, vk)
			if err != nil {
				continue
			}
			want, nerr := historySize(name)
			if nerr != nil || cp.N != size || size != want || cp.Origin != fixtureOrigin || len(content) > maxCheckpointFile {
				t.Fatalf("%q read as %+v", name, cp)
			}
			if _, err := parseCheckpoint(cp.String()); err != nil {
				t.Fatalf("%q: %+v does not re-parse", name, cp)
			}
		}
	})
}

// historySize is the one reader of a name.
// verifies: REQ-AUDIT-408
func FuzzHistorySize(f *testing.F) {
	for _, s := range []string{"0", "1", "300", "9223372036854775807", "9223372036854775808", "-1", "+1", "01", "", " 1", "1 ", "１２"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		size, err := historySize(name)
		if err != nil {
			return
		}
		if size < 0 || strconv.FormatInt(size, 10) != name || len(name) > maxHistoryName {
			t.Fatalf("%q read as %d", name, size)
		}
	})
}
