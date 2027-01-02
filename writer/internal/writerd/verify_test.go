package writerd

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"filippo.io/torchwood"
	"golang.org/x/mod/sumdb/note"
	"golang.org/x/mod/sumdb/tlog"
)

// The verifier of a log directory that the tests use in place of sluis's `sluis audit verify`, until `audit verify` moves to
// this repository (plan step 4). It reads the log as an auditor does, from its files and the verifier key alone, and shares
// no code with the writer: the note opens with golang.org/x/mod/sumdb/note and a verifier of type 0x02 written from the
// C2SP standard, the tile paths are torchwood's, and the tree is recomputed from the entry bundles with x/mod's tlog.
//
// It checks what docs/reference/log-layout.md lists: the signature of the checkpoint and of every checkpoints/<size>, their
// origin and form, the name of each against its size, every entry against the hash tile that holds it, every hash tile of
// every level against the entries, and the root of each checkpoint against the tree of the entries. A refusal names the file and the reason with the suffixes of that page
// (.signature, .format, .origin, .name, .size, .entry, .inconsistent).

// parseC2SPVerifier parses a verifier key the way the standard says, and refuses a key that is not type 0x02 over P-256.
func parseC2SPVerifier(vkey string) (*c2spECDSAVerifier, error) {
	parts := strings.SplitN(vkey, "+", 3)
	if len(parts) != 3 {
		return nil, fmt.Errorf("not name+hash+key: %q", vkey)
	}
	h, err := hex.DecodeString(parts[1])
	if err != nil || len(h) != 4 {
		return nil, fmt.Errorf("the key hash is not eight hex digits: %q", parts[1])
	}
	data, err := base64.StdEncoding.DecodeString(parts[2])
	if err != nil || len(data) < 2 || data[0] != 0x02 {
		return nil, errors.New("the key data is not 0x02 || SubjectPublicKeyInfo")
	}
	sum := sha256.Sum256(data[1:])
	if binary.BigEndian.Uint32(sum[:4]) != binary.BigEndian.Uint32(h) {
		return nil, errors.New("the key hash is not SHA-256(SubjectPublicKeyInfo)[:4]")
	}
	k, err := x509.ParsePKIXPublicKey(data[1:])
	if err != nil {
		return nil, err
	}
	pub, ok := k.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return nil, errors.New("the log key is not a P-256 key")
	}
	return &c2spECDSAVerifier{name: parts[0], hash: binary.BigEndian.Uint32(h), pub: pub}, nil
}

// sizeName is the strict decimal form of a size in a file name.
var sizeName = regexp.MustCompile(`^(0|[1-9][0-9]{0,18})$`)

// verifiedCheckpoint is what a signed checkpoint says.
type verifiedCheckpoint struct {
	origin string
	size   int64
	root   tlog.Hash
	ext    []string // the extension lines
}

// openCheckpointFile opens one checkpoint file with the verifier and reads its text.
func openCheckpointFile(path string, v *c2spECDSAVerifier) (verifiedCheckpoint, error) {
	base := filepath.Base(path)
	raw, err := os.ReadFile(path) //nolint:gosec // a test directory
	if err != nil {
		return verifiedCheckpoint{}, fmt.Errorf("%s: %w", base, err)
	}
	n, err := note.Open(raw, note.VerifierList(v))
	if err != nil {
		return verifiedCheckpoint{}, fmt.Errorf("%s.signature: %w", base, err)
	}
	// Every line of the log's key must verify, not only the first that note.Open checks.
	for _, s := range n.UnverifiedSigs {
		if s.Name == v.name && s.Hash == v.hash {
			return verifiedCheckpoint{}, fmt.Errorf("%s.signature: a line of the log key does not verify", base)
		}
	}
	// The origin, the size, the root and the extension lines that tlog-checkpoint allows, each not empty: a writer under a lease
	// writes one, its epoch, and a verifier reads past it.
	lines := strings.Split(n.Text, "\n")
	if len(lines) < 4 || lines[0] == "" || lines[len(lines)-1] != "" || slices.Contains(lines[3:len(lines)-1], "") {
		return verifiedCheckpoint{}, fmt.Errorf("%s.format: not a tlog-checkpoint", base)
	}
	size, err := strconv.ParseInt(lines[1], 10, 64)
	if err != nil || !sizeName.MatchString(lines[1]) {
		return verifiedCheckpoint{}, fmt.Errorf("%s.format: the size is not a size", base)
	}
	h, err := base64.StdEncoding.Strict().DecodeString(lines[2])
	if err != nil || len(h) != tlog.HashSize {
		return verifiedCheckpoint{}, fmt.Errorf("%s.format: the root is not a hash", base)
	}
	var root tlog.Hash
	copy(root[:], h)
	return verifiedCheckpoint{origin: lines[0], size: size, root: root, ext: lines[3 : len(lines)-1]}, nil
}

// verifyLog checks the log in dir with the verifier key vkey and returns a summary that is the same for the same log, or the
// first refusal.
func verifyLog(dir, vkey string) (string, error) {
	v, err := parseC2SPVerifier(vkey)
	if err != nil {
		return "", err
	}
	head, err := openCheckpointFile(filepath.Join(dir, "checkpoint"), v)
	if err != nil {
		return "", err
	}
	if head.origin != v.name {
		return "", errors.New("checkpoint.origin: not the origin of the verifier key")
	}

	// The entries, bundle by bundle, each against the hash tile of level 0 that holds it, and the tree they make.
	var stored []tlog.Hash
	reader := tlog.HashReaderFunc(func(idx []int64) ([]tlog.Hash, error) {
		out := make([]tlog.Hash, len(idx))
		for i, x := range idx {
			if x < 0 || x >= int64(len(stored)) {
				return nil, errors.New("a hash beyond the tree")
			}
			out[i] = stored[x]
		}
		return out, nil
	})
	for n := int64(0); n*256 < head.size; n++ {
		w := int(min(256, head.size-n*256))
		bpath := torchwood.TilePath(tlog.Tile{H: 8, L: -1, N: n, W: w})
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(bpath))) //nolint:gosec // a test directory
		if err != nil {
			return "", fmt.Errorf("%s.entry: %w", bpath, err)
		}
		var entries [][]byte
		for len(b) > 0 {
			if len(b) < 2 || len(b) < 2+int(binary.BigEndian.Uint16(b)) {
				return "", fmt.Errorf("%s.entry: a cut entry", bpath)
			}
			l := int(binary.BigEndian.Uint16(b))
			entries = append(entries, b[2:2+l])
			b = b[2+l:]
		}
		if len(entries) != w {
			return "", fmt.Errorf("%s.entry: %d entries, want %d", bpath, len(entries), w)
		}
		tpath := torchwood.TilePath(tlog.Tile{H: 8, L: 0, N: n, W: w})
		tile, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(tpath))) //nolint:gosec // a test directory
		if err != nil {
			return "", fmt.Errorf("%s.inconsistent: the hash tile of the bundle: %w", tpath, err)
		}
		if len(tile) != w*tlog.HashSize {
			return "", fmt.Errorf("%s.inconsistent: the hash tile is %d octets", tpath, len(tile))
		}
		for i, e := range entries {
			leaf := tlog.RecordHash(e)
			if !bytes.Equal(leaf[:], tile[i*tlog.HashSize:(i+1)*tlog.HashSize]) {
				return "", fmt.Errorf("%s.entry: entry %d does not hash to its tile", bpath, n*256+int64(i))
			}
			hs, err := tlog.StoredHashes(n*256+int64(i), e, reader)
			if err != nil {
				return "", err
			}
			stored = append(stored, hs...)
		}
	}
	// Every hash tile of every level that the tree of the checkpoint is read from holds the hashes of the entries, as
	// tlog.TileHashReader reads them against the signed root.
	for _, tile := range tlog.NewTiles(8, 0, head.size) {
		tpath := torchwood.TilePath(tile)
		have, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(tpath))) //nolint:gosec // a test directory
		if err != nil {
			return "", fmt.Errorf("%s.inconsistent: %w", tpath, err)
		}
		want, err := tlog.ReadTileData(tile, reader)
		if err != nil {
			return "", err
		}
		if !bytes.Equal(have, want) {
			return "", fmt.Errorf("%s.inconsistent: the tile is not the hashes of the entries", tpath)
		}
	}
	rootAt := func(size int64) (tlog.Hash, error) { return tlog.TreeHash(size, reader) }
	root, err := rootAt(head.size)
	if err != nil {
		return "", fmt.Errorf("checkpoint.inconsistent: %w", err)
	}
	if root != head.root {
		return "", errors.New("checkpoint.inconsistent: the root is not the tree hash of the entries")
	}

	// The history: every checkpoints/<size> is a checkpoint of this log, of the size in its name, whose root is the tree hash
	// of the first <size> entries.
	ents, err := os.ReadDir(filepath.Join(dir, "checkpoints"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var sizes []int64
	for _, de := range ents {
		if de.IsDir() || !sizeName.MatchString(de.Name()) {
			return "", fmt.Errorf("checkpoints/%s.name: not a size", de.Name())
		}
		cp, err := openCheckpointFile(filepath.Join(dir, "checkpoints", de.Name()), v)
		if err != nil {
			return "", fmt.Errorf("checkpoints/%w", err)
		}
		if cp.origin != head.origin {
			return "", fmt.Errorf("checkpoints/%s.origin", de.Name())
		}
		if strconv.FormatInt(cp.size, 10) != de.Name() {
			return "", fmt.Errorf("checkpoints/%s.size", de.Name())
		}
		if cp.size > head.size {
			return "", fmt.Errorf("checkpoints/%s.inconsistent: beyond the checkpoint", de.Name())
		}
		r, err := rootAt(cp.size)
		if err != nil || r != cp.root {
			return "", fmt.Errorf("checkpoints/%s.inconsistent", de.Name())
		}
		sizes = append(sizes, cp.size)
	}
	slices.Sort(sizes)
	return fmt.Sprintf("ok: %s\nsize %d\nroot %s\ncheckpoints %v\n", head.origin, head.size, base64.StdEncoding.EncodeToString(head.root[:]), sizes), nil
}

// mustVerify verifies the environment's log and returns the summary. The verifier that `audit-writer verify` runs
// (writer/internal/logverify) must accept what this one accepts, and read the same size and root.
func (e *env) mustVerify(t *testing.T) string {
	t.Helper()
	out, err := verifyLog(e.logDir(), e.verifier())
	if err != nil {
		t.Fatalf("the log does not verify: %v", err)
	}
	sameAsLogverify(t, e.logDir(), e.verifier(), out)
	return out
}
