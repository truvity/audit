// Package logverify checks a tiled log of audit from a copy of its files and the log's verifier key: the files of one
// <kind>/<log>/ prefix (docs/reference/log-layout.md). It opens no record, asks no key service and calls no network.
//
// It is the reading side of `audit verify` (docs/reference/audit-verify.md), which `audit-writer verify` offers until the
// program audit exists. It imports nothing of the writer (writer/internal/writerd): a verifier that shared code with the
// writer would agree with its mistakes. It never puts the content of a file into an error, only a closed reason and a path.
package logverify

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
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"filippo.io/torchwood"
	"golang.org/x/mod/sumdb/note"
	"golang.org/x/mod/sumdb/tlog"
)

// Result is what a log that verifies holds.
type Result struct {
	Origin      string // the origin line of the checkpoints
	Size        int64  // the entries of the tree, the seal entries among them
	RootHash    string // the root of the newest checkpoint, in standard base64
	Checkpoints int    // the `checkpoint` object and every checkpoints/<size>
	// Later says that the directory holds entries past the newest checkpoint, which were not checked: a copy taken while the
	// writer wrote, the checkpoints before the tiles, holds them.
	Later bool
}

// Refusal is a log that does not verify. Reason is a path below the log's directory with the suffix that says what is
// wrong with it: .missing, .type, .name, .length, .signature, .format, .size, .origin, .fork, .inconsistent, .hash or
// .entry (docs/reference/audit-verify.md#closed-reasons).
type Refusal struct{ Reason string }

func (r *Refusal) Error() string { return "refused: " + r.Reason }

// refused makes a Refusal. A name in the reason comes from the directory, so one that would not stay on one line, or
// that holds a control character, is quoted.
func refused(rel, what string) error {
	p := filepath.ToSlash(rel)
	if strings.ContainsFunc(p, func(c rune) bool { return !unicode.IsPrint(c) }) {
		p = strconv.Quote(p)
	}
	return &Refusal{Reason: p + "." + what}
}

// sigTypeECDSA is the signature type byte of an ECDSA key in a signed note (C2SP signed-note, "Signature types": 0x02).
// The standard fixes, for this type:
//
//   - the key ID is the first four octets of the SHA-256 of the DER SubjectPublicKeyInfo (not of the name and type as for
//     Ed25519);
//   - the verifier key is name+hex(key ID)+base64(0x02 || DER SubjectPublicKeyInfo);
//   - the signature line carries base64(key ID || ASN.1 DER ECDSA signature), over the SHA-256 of the note text.
const sigTypeECDSA = 0x02

// Key is the verifier of a log's checkpoints, as a note.Verifier.
type Key struct {
	name string
	id   uint32
	pub  *ecdsa.PublicKey
}

// Name is the name of the key, which the writer sets to the origin of the log.
func (k *Key) Name() string { return k.name }

// KeyHash is the key ID.
func (k *Key) KeyHash() uint32 { return k.id }

// Verify checks an ASN.1 DER ECDSA signature over the SHA-256 of msg.
func (k *Key) Verify(msg, sig []byte) bool {
	d := sha256.Sum256(msg)
	return ecdsa.VerifyASN1(k.pub, d[:], sig)
}

// ParseKey reads `name+hex(key ID)+base64(0x02 || SubjectPublicKeyInfo)`, with a P-256 key.
func ParseKey(s string) (*Key, error) {
	parts := strings.SplitN(s, "+", 3) // the base64 key data may hold a plus sign
	if len(parts) != 3 || parts[0] == "" || strings.ContainsAny(parts[0], " \t\n") {
		return nil, errors.New("not a verifier key: expected name+hash+key")
	}
	h, err := hex.DecodeString(parts[1])
	if err != nil || len(h) != 4 {
		return nil, errors.New("the key ID is not eight hex digits")
	}
	data, err := base64.StdEncoding.DecodeString(parts[2])
	if err != nil || len(data) < 2 {
		return nil, errors.New("the key data is not base64")
	}
	if data[0] != sigTypeECDSA {
		return nil, errors.New("the signature type is not 0x02 (ECDSA)")
	}
	spki := data[1:]
	sum := sha256.Sum256(spki)
	if binary.BigEndian.Uint32(sum[:4]) != binary.BigEndian.Uint32(h) {
		return nil, errors.New("the key ID does not match the key")
	}
	pk, err := x509.ParsePKIXPublicKey(spki)
	if err != nil {
		return nil, errors.New("the key is not a DER SubjectPublicKeyInfo")
	}
	pub, ok := pk.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return nil, errors.New("the key is not a P-256 key")
	}
	return &Key{name: parts[0], id: binary.BigEndian.Uint32(h), pub: pub}, nil
}

// tileHeight is the height of every tlog-tiles tile (C2SP tlog-tiles: 8, so 256 hashes or entries).
const tileHeight = torchwood.TileHeight

// tilePath is the path of a hash tile, or of an entry bundle when level is -1, below the log's directory
// (C2SP tlog-tiles, "Merkle Tree"): tile/<L>/<N>, tile/entries/<N>, and a partial tile as <N>.p/<W>. torchwood writes it.
func tilePath(level int, n int64, width int) string {
	return filepath.FromSlash(torchwood.TilePath(tlog.Tile{H: tileHeight, L: level, N: n, W: width}))
}

// logDir reads the files of one log directory. It reads regular files alone, through real directories: a symbolic link,
// a pipe or a device inside the log is refused and not opened. A file is limited in size so a damaged directory cannot
// fill the memory.
type logDir string

const maxFile = 1 << 25 // an entry bundle of 256 entries of up to 65535 octets is the largest object

// errTooLarge is a file over the limit it was read with.
var errTooLarge = errors.New("too large")

// lstat walks rel below the directory without following a link. The directory itself is the one the person named.
func (d logDir) lstat(rel string) (fs.FileInfo, error) {
	var (
		st  fs.FileInfo
		err error
	)
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i := range parts {
		sub := filepath.Join(parts[:i+1]...)
		if st, err = os.Lstat(filepath.Join(string(d), sub)); err != nil {
			return nil, err
		}
		if last := i == len(parts)-1; (!last && !st.IsDir()) || st.Mode()&fs.ModeSymlink != 0 {
			return nil, refused(sub, "type")
		}
	}
	return st, nil
}

func (d logDir) read(rel string) ([]byte, error) { return d.readLimit(rel, maxFile) }

func (d logDir) readLimit(rel string, limit int) ([]byte, error) {
	st, err := d.lstat(rel)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, refused(rel, "type")
	}
	f, err := os.Open(filepath.Join(string(d), rel)) //nolint:gosec // the person names the log directory; rel is built here
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > limit {
		return nil, fmt.Errorf("%s: %w", rel, errTooLarge)
	}
	return b, nil
}

// tileOrFull reads a tile of the width asked for. When a partial tile is absent, the full tile may hold it (C2SP
// tlog-tiles: a client falls back to the full tile); its first width units are the same bytes, and are checked against the
// tree like any other.
func (d logDir) tileOrFull(level int, n int64, width, unit int, bundle bool) (b []byte, rel string, exact bool, err error) {
	rel = tilePath(level, n, width)
	b, err = d.read(rel)
	if err == nil || !errors.Is(err, os.ErrNotExist) || width == 1<<tileHeight {
		return b, rel, true, err
	}
	full, ferr := d.read(tilePath(level, n, 1<<tileHeight))
	if ferr != nil {
		return nil, rel, false, err
	}
	if bundle {
		return full, rel, false, nil
	}
	if len(full) < width*unit {
		return nil, rel, false, refused(tilePath(level, n, 1<<tileHeight), "hash")
	}
	return full[:width*unit], rel, false, nil
}

// tileReader serves the hash tiles of the directory to tlog.TileHashReader, which checks them against the tree. It
// keeps the tiles it read last, since the checkpoints of a long history ask for the same few tiles again and again.
type tileReader struct {
	dir   logDir
	cache map[tlog.Tile][]byte
}

// tileCache is the number of tiles kept (8 KiB each at most).
const tileCache = 1024

func (*tileReader) Height() int                     { return tileHeight }
func (*tileReader) SaveTiles([]tlog.Tile, [][]byte) {}
func (r *tileReader) ReadTiles(tiles []tlog.Tile) ([][]byte, error) {
	out := make([][]byte, len(tiles))
	for i, t := range tiles {
		if b, ok := r.cache[t]; ok {
			out[i] = b
			continue
		}
		b, rel, _, err := r.dir.tileOrFull(t.L, t.N, t.W, tlog.HashSize, false)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, refused(rel, "missing")
			}
			return nil, err
		}
		if r.cache == nil || len(r.cache) >= tileCache {
			r.cache = make(map[tlog.Tile][]byte, tileCache)
		}
		r.cache[t] = b
		out[i] = b
	}
	return out, nil
}

// checkpoint is a parsed tlog-checkpoint (C2SP tlog-checkpoint: origin, size, root hash, extension lines) and the file
// it came from.
type checkpoint struct {
	torchwood.Checkpoint
	file string
}

// parseCheckpoint reads a checkpoint body with torchwood, extension lines included (a writer under a lease adds its
// epoch). It adds the one rule the standard states in prose: the origin is a non-empty line.
func parseCheckpoint(text string) (torchwood.Checkpoint, error) {
	cp, err := torchwood.ParseCheckpoint(text)
	if err != nil || cp.Origin == "" {
		return torchwood.Checkpoint{}, errors.New("not a checkpoint")
	}
	return cp, nil
}

// everyLineVerifies reports whether every signature line of the log's key in a signed note verifies. note.Open checks
// the first line of a key and drops a repeat of the same name and key ID unchecked, so a good line followed by a bad
// repeat would open. Two verifiers of one log must agree, so each line of the key is checked here. Lines of other keys are
// not ours to check.
func everyLineVerifies(data []byte, text string, k *Key) bool {
	sigs, ok := bytes.CutPrefix(data, []byte(text+"\n"))
	if !ok {
		return false
	}
	for line := range strings.SplitSeq(strings.TrimSuffix(string(sigs), "\n"), "\n") {
		rest, ok := strings.CutPrefix(line, "\u2014 ")
		if !ok {
			return false
		}
		name, b64, _ := strings.Cut(rest, " ")
		if name != k.name {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil || len(raw) < 4 {
			return false
		}
		if binary.BigEndian.Uint32(raw) != k.KeyHash() {
			continue
		}
		if !k.Verify([]byte(text), raw[4:]) {
			return false
		}
	}
	return true
}

// readCheckpoint opens a signed note with the log key and parses its body.
func readCheckpoint(d logDir, rel string, vk *Key) (checkpoint, error) {
	b, err := d.readLimit(rel, maxCheckpointFile)
	switch {
	case errors.Is(err, errTooLarge):
		return checkpoint{}, refused(rel, "length")
	case errors.Is(err, os.ErrNotExist):
		return checkpoint{}, refused(rel, "missing")
	case err != nil:
		return checkpoint{}, err
	}
	n, err := note.Open(b, note.VerifierList(vk))
	if err == nil && !everyLineVerifies(b, n.Text, vk) {
		err = errors.New("a signature line of the log key does not verify")
	}
	if err != nil {
		return checkpoint{}, refused(rel, "signature")
	}
	cp, err := parseCheckpoint(n.Text)
	if err != nil {
		return checkpoint{}, refused(rel, "format")
	}
	return checkpoint{Checkpoint: cp, file: rel}, nil
}

// The limits of checkpoints/<size>. A log has no limit on how many checkpoints it holds: the writer makes one for each
// sealed batch, so the count grows for the life of the log and a compliance lock forbids pruning it. The reader streams the
// directory instead, and keeps 8 octets of memory for each checkpoint.
const (
	historyBatch      = 1024    // directory entries read at a time
	maxHistoryName    = 19      // octets of a name: the decimal digits of the largest int64
	maxCheckpointFile = 1 << 20 // octets of a checkpoint file; torchwood bounds a checkpoint at the same order
)

// tempPrefix begins the name of a file that a blob driver over a directory was writing when it stopped. No object of a log
// begins with a dot, so such a file is no part of the log.
const tempPrefix = ".tmp-"

// historySize reads the name of a checkpoints/<size> file: the size as a decimal integer without sign, leading zero or
// space. It is the only way a name is read.
func historySize(name string) (int64, error) {
	if name == "" || len(name) > maxHistoryName {
		return 0, errors.New("not a size")
	}
	size, err := strconv.ParseInt(name, 10, 64)
	if err != nil || size < 0 || strconv.FormatInt(size, 10) != name {
		return 0, errors.New("not a size")
	}
	return size, nil
}

// historySizes lists the checkpoints directory in batches and returns the sizes its names stand for, in ascending
// order. An absent directory is an empty list. A name that is not a size, or a directory, is a refusal; when several
// are wrong the smallest name (in byte order) is the one reported, so the same log always gives the same refusal.
func historySizes(d logDir) ([]int64, error) {
	st, err := d.lstat("checkpoints")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, refused("checkpoints", "type")
	}
	f, err := os.Open(filepath.Join(string(d), "checkpoints"))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var sizes []int64
	var bad *string
	for {
		entries, err := f.ReadDir(historyBatch)
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), tempPrefix) && e.Type().IsRegular() {
				continue
			}
			size, perr := historySize(e.Name())
			if perr != nil || e.IsDir() {
				if bad == nil || e.Name() < *bad {
					n := e.Name()
					bad = &n
				}
				continue
			}
			sizes = append(sizes, size)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if bad != nil {
		return nil, refused(filepath.Join("checkpoints", *bad), "name")
	}
	slices.Sort(sizes)
	return sizes, nil
}

// readHistoryFile reads checkpoints/<size> and checks it: signed by the log key, a checkpoint of that size, of the
// origin the log's pointer names.
func readHistoryFile(d logDir, size int64, origin string, vk *Key) (checkpoint, error) {
	rel := filepath.Join("checkpoints", strconv.FormatInt(size, 10))
	cp, err := readCheckpoint(d, rel, vk)
	if err != nil {
		return checkpoint{}, err
	}
	if cp.N != size {
		return checkpoint{}, refused(cp.file, "size")
	}
	if cp.Origin != origin {
		return checkpoint{}, refused(cp.file, "origin")
	}
	return cp, nil
}

// Verify checks the log in dir from its files alone. It verifies the signature of the `checkpoint` object, and of every
// checkpoint of the history in checkpoints/<size>; takes the largest as the head; rebuilds the tree from the hash tiles
// with the RFC 6962 hashes (tlog.TileHashReader authenticates every tile against the head); checks that each entry bundle
// hashes to the leaf hashes; and checks that every other checkpoint is a prefix of the head. The history is read one file
// at a time, in ascending order of size. An empty origin takes any. A log that does not verify is a *Refusal.
func Verify(dir string, vk *Key, origin string) (*Result, error) {
	d := logDir(dir)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("%s: not a directory", dir)
	}
	head, err := readCheckpoint(d, "checkpoint", vk)
	if err != nil {
		return nil, err
	}
	if origin != "" && head.Origin != origin {
		return nil, refused(head.file, "origin")
	}
	sizes, err := historySizes(d)
	if err != nil {
		return nil, err
	}
	// The top is the largest checkpoint of the pointer and the history.
	top := head
	if n := len(sizes); n > 0 && sizes[n-1] > head.N {
		if top, err = readHistoryFile(d, sizes[n-1], head.Origin, vk); err != nil {
			return nil, err
		}
	}
	if head.N == top.N && head.Hash != top.Hash {
		return nil, refused(head.file, "fork")
	}

	hr := tlog.TileHashReader(top.Tree, &tileReader{dir: d})
	if top.N == 0 {
		if top.Hash != tlog.Hash(sha256.Sum256(nil)) {
			return nil, refused(top.file, "hash")
		}
	} else {
		root, err := tlog.TreeHash(top.N, hr)
		if err != nil {
			return nil, tileFailure(d, top, err)
		}
		if root != top.Hash {
			return nil, refused(top.file, "hash")
		}
	}
	for _, size := range sizes {
		cp, err := readHistoryFile(d, size, head.Origin, vk)
		if err != nil {
			return nil, err
		}
		if err := prefixOfTop(d, cp, top, hr); err != nil {
			return nil, err
		}
	}
	if head.N != top.N {
		if err := prefixOfTop(d, head, top, hr); err != nil {
			return nil, err
		}
	}
	if err := verifyEntries(d, top, hr); err != nil {
		return nil, err
	}
	return &Result{
		Origin:      top.Origin,
		Size:        top.N,
		RootHash:    base64.StdEncoding.EncodeToString(top.Hash[:]),
		Checkpoints: 1 + len(sizes),
		Later:       laterEntries(d, top.N),
	}, nil
}

// laterEntries reports whether the directory holds an entry bundle that goes past size entries. The writer writes the
// bundles of a log in order and never removes one, so it is enough to look at the bundle that follows the last entry: the
// full one, or a partial one that is wider than what size takes of it.
func laterEntries(d logDir, size int64) bool {
	n, w := size>>tileHeight, int(size%(1<<tileHeight))
	if _, err := d.lstat(tilePath(-1, n, 1<<tileHeight)); err == nil {
		return true
	}
	dir := filepath.Dir(tilePath(-1, n, 1))
	if st, err := d.lstat(dir); err != nil || !st.IsDir() {
		return false
	}
	names, err := os.ReadDir(filepath.Join(string(d), dir))
	if err != nil {
		return false
	}
	return slices.ContainsFunc(names, func(e fs.DirEntry) bool {
		width, err := strconv.Atoi(e.Name())
		return err == nil && width > w && width < 1<<tileHeight && e.Type().IsRegular()
	})
}

// prefixOfTop checks that cp is a checkpoint of the tree that top commits to: of the same size it names the same root,
// of a smaller size its root is the tree hash of that size, recomputed from the tiles.
func prefixOfTop(d logDir, cp, top checkpoint, hr tlog.HashReader) error {
	if cp.N == top.N {
		if cp.Hash != top.Hash {
			return refused(cp.file, "fork")
		}
		return nil
	}
	if cp.N == 0 {
		return nil
	}
	root, err := tlog.TreeHash(cp.N, hr)
	if err != nil {
		return tileFailure(d, top, err)
	}
	if root != cp.Hash {
		return refused(cp.file, "inconsistent")
	}
	return nil
}

// tileFailure turns an error of the tile reader into a refusal. A refusal of the reader (a tile that is absent) stays.
// tlog says of a tile that does not lead to the head only that one does not, so the file is looked for here.
func tileFailure(d logDir, top checkpoint, err error) error {
	var r *Refusal
	if errors.As(err, &r) {
		return r
	}
	if strings.Contains(err.Error(), "inconsistent") || strings.Contains(err.Error(), "bad result slice") {
		return blame(d, top)
	}
	return err
}

// blame names the file at fault when the hash tiles do not lead to the head. It makes the tree from the entry bundles,
// which takes 64 octets of memory for each entry, so it runs only after a failure. When the entries give the signed root,
// the first tile that differs from their hashes is the damaged one. When they do not, the files do not lead to the root of
// the checkpoint, and the checkpoint is named.
func blame(d logDir, top checkpoint) error {
	var stored []tlog.Hash
	all := tlog.HashReaderFunc(func(idx []int64) ([]tlog.Hash, error) {
		out := make([]tlog.Hash, len(idx))
		for i, x := range idx {
			if x < 0 || x >= int64(len(stored)) {
				return nil, errors.New("a hash beyond the tree")
			}
			out[i] = stored[x]
		}
		return out, nil
	})
	var n int64
	for ; n < top.N; n += 1 << tileHeight {
		width := int(min(1<<tileHeight, top.N-n))
		b, _, _, err := d.tileOrFull(-1, n>>tileHeight, width, 0, true)
		if err != nil {
			return refused(top.file, "hash")
		}
		for i := range width {
			entry, rest, err := torchwood.ReadTileEntry(b)
			if err != nil {
				return refused(top.file, "hash")
			}
			hs, err := tlog.StoredHashes(n+int64(i), entry, all)
			if err != nil {
				return err
			}
			stored, b = append(stored, hs...), rest
		}
	}
	if root, err := tlog.TreeHash(top.N, all); err != nil || root != top.Hash {
		return refused(top.file, "hash")
	}
	for _, t := range tlog.NewTiles(tileHeight, 0, top.N) {
		have, rel, _, err := d.tileOrFull(t.L, t.N, t.W, tlog.HashSize, false)
		if errors.Is(err, os.ErrNotExist) {
			return refused(rel, "missing")
		}
		if err != nil {
			return err
		}
		want, err := tlog.ReadTileData(t, all)
		if err != nil {
			return err
		}
		if !bytes.Equal(have, want) {
			return refused(rel, "hash")
		}
	}
	return refused(top.file, "hash")
}

// verifyEntries reads every entry bundle (C2SP tlog-tiles, "Log entries": each entry is a two-octet length and the
// entry) and checks the leaf hash of each entry (RFC 6962 section 2.1: SHA-256 of 0x00 and the entry) against the
// authenticated level-0 hashes.
func verifyEntries(d logDir, top checkpoint, hr tlog.HashReader) error {
	full := int64(1) << tileHeight
	for n := int64(0); n*full < top.N; n++ {
		width := int(min(full, top.N-n*full))
		b, rel, exact, err := d.tileOrFull(-1, n, width, 0, true)
		if errors.Is(err, errTooLarge) {
			return refused(rel, "length")
		}
		if errors.Is(err, os.ErrNotExist) {
			return refused(rel, "missing")
		}
		if err != nil {
			return err
		}
		idx := make([]int64, width)
		leaves := make([]tlog.Hash, 0, width)
		rest := b
		for i := range width {
			entry, after, err := torchwood.ReadTileEntry(rest)
			if err != nil {
				return refused(rel, "format")
			}
			leaves = append(leaves, tlog.RecordHash(entry))
			rest = after
			idx[i] = tlog.StoredHashIndex(0, n*full+int64(i))
		}
		// A bundle read from its own path holds exactly its entries; a full bundle that stands in for a partial one holds more.
		if exact && len(rest) != 0 {
			return refused(rel, "format")
		}
		stored, err := hr.ReadHashes(idx)
		if err != nil {
			return tileFailure(d, top, err)
		}
		for i := range stored {
			if stored[i] != leaves[i] {
				return refused(rel, "entry")
			}
		}
	}
	return nil
}
