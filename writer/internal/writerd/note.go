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
	"strconv"
	"strings"

	"filippo.io/torchwood"
	"golang.org/x/mod/sumdb/note"
	"golang.org/x/mod/sumdb/tlog"
)

// The checkpoint is a standard C2SP signed note of type 0x02 (ECDSA), as the witness implementation of
// transparency-dev reads it (decision D-25; ADR 0006, "Named exceptions"; ADR 0029, "Tiled log"). The note container,
// the checkpoint body and the tile paths come from libraries (REQ-SEC-018): golang.org/x/mod/sumdb/note assembles and
// opens the note, and filippo.io/torchwood writes and parses the checkpoint body. What no approved library has, and
// what stays here, is the type 0x02 key: its verifier key text, its key ID and its signature check, and the adapter
// that has key@ make the signature. For this type the standard fixes:
//
//   - the log key is a P-256 key and the signature is ASN.1 DER ECDSA over the SHA-256 of the note text;
//   - the key ID is the first four octets of the SHA-256 of the DER SubjectPublicKeyInfo;
//   - the verifier key is name+hex(key ID)+base64(0x02 || DER SubjectPublicKeyInfo);
//   - the signature line is "— " name " " base64(key ID || ASN.1 DER ECDSA signature).
//
// github.com/transparency-dev/formats verifies the same notes in a test, independently of this code
// (TestCheckpointsVerifyWithTheTransparencyDevVerifier).
const sigTypeECDSA = 0x02

// logKey is the public half of the log key, as a note.Verifier and as the verifier key text.
type logKey struct {
	name string
	spki []byte
	id   uint32
	pub  *ecdsa.PublicKey
}

// newLogKey reads the DER SubjectPublicKeyInfo key@ returns for the audit-log purpose. The key must be P-256.
func newLogKey(name string, spki []byte) (*logKey, error) {
	if name == "" || strings.ContainsAny(name, " \t\n+") {
		return nil, errors.New("the log's origin cannot name a note key")
	}
	pk, err := x509.ParsePKIXPublicKey(spki)
	if err != nil {
		return nil, errors.New("the log key is not a DER SubjectPublicKeyInfo")
	}
	pub, ok := pk.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return nil, errors.New("the log key is not a P-256 key")
	}
	sum := sha256.Sum256(spki)
	return &logKey{name: name, spki: spki, id: binary.BigEndian.Uint32(sum[:4]), pub: pub}, nil
}

func (k *logKey) Name() string    { return k.name }
func (k *logKey) KeyHash() uint32 { return k.id }
func (k *logKey) Verify(msg, sig []byte) bool {
	d := sha256.Sum256(msg)
	return ecdsa.VerifyASN1(k.pub, d[:], sig)
}

// verifierKey is the text a verifier is given: name+hex(key ID)+base64(0x02 || SubjectPublicKeyInfo).
func (k *logKey) verifierKey() string {
	return fmt.Sprintf("%s+%08x+%s", k.name, k.id, base64.StdEncoding.EncodeToString(append([]byte{sigTypeECDSA}, k.spki...)))
}

// keySigner is the note.Signer that has key@ make the signature: the private key never leaves key@. sign returns the
// DER signature key@ made over the SHA-256 of the body it is given. The signature is checked with the log key before
// it is returned, so a signature that does not verify never reaches the blob.
type keySigner struct {
	key  *logKey
	sign func(body []byte) ([]byte, error)
}

func (s keySigner) Name() string    { return s.key.name }
func (s keySigner) KeyHash() uint32 { return s.key.id }
func (s keySigner) Sign(msg []byte) ([]byte, error) {
	der, err := s.sign(msg)
	if err != nil {
		return nil, err
	}
	if !s.key.Verify(msg, der) {
		return nil, errors.New("the signature of the checkpoint does not verify with the log key")
	}
	return der, nil
}

// checkpointBody is the body of a tlog-checkpoint (C2SP tlog-checkpoint): the origin line, the tree size in
// decimal, the root hash in standard base64, and a newline after the last line. A writer under a lease adds one extension
// line, "epoch <n>", the epoch of its lease in decimal (audit's record 0020); a generic verifier skips it. It is what key@ is
// given to sign.
func checkpointBody(origin string, size int64, root tlog.Hash, epoch uint64) []byte {
	cp := torchwood.Checkpoint{Origin: origin, Tree: tlog.Tree{N: size, Hash: root}}
	if epoch > 0 {
		cp.Extension = epochLine(epoch)
	}
	return []byte(cp.String())
}

// epochLine is the extension line of a checkpoint that names the epoch of the writer's lease.
func epochLine(epoch uint64) string { return "epoch " + strconv.FormatUint(epoch, 10) + "\n" }

// checkpointEpoch reads the epoch of the extension of a checkpoint body: 0 for no extension, and false for any extension but
// one epoch line in its strict decimal form.
func checkpointEpoch(ext string) (uint64, bool) {
	if ext == "" {
		return 0, true
	}
	n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(ext, "epoch "), "\n"), 10, 64)
	if err != nil || n == 0 || epochLine(n) != ext {
		return 0, false
	}
	return n, true
}

// signedNote signs the body through sign (a call to key@) and returns the signed note: the body, a blank line and
// the one signature line (C2SP signed-note).
func (k *logKey) signedNote(body []byte, sign func(body []byte) ([]byte, error)) ([]byte, error) {
	return note.Sign(&note.Note{Text: string(body)}, keySigner{key: k, sign: sign})
}

// everyLineVerifies reports whether every signature line of the log's key in a signed note verifies. note.Open checks
// the first line of a key and drops a repeat of the same name and key ID unchecked, so a good line followed by a bad
// repeat would open. The verifier in Rust refuses such a note, and two verifiers of one log must agree; so each line
// of the key is checked here. Lines of other keys are not ours to check.
func (k *logKey) everyLineVerifies(data []byte, text string) bool {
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

// parseCheckpoint reads a checkpoint body: origin, size, root, and no extension line but the epoch line of a writer under a
// lease. The body must be the one checkpointBody writes, byte for byte, so that a body another encoder wrote is not taken
// for the writer's own.
func parseCheckpoint(text string) (torchwood.Checkpoint, error) {
	cp, err := torchwood.ParseCheckpoint(text)
	if _, ok := checkpointEpoch(cp.Extension); err != nil || cp.Origin == "" || !ok || cp.String() != text {
		return torchwood.Checkpoint{}, errors.New("not a checkpoint")
	}
	return cp, nil
}

// hexOf is the lower-case hex of b; used for the object names of quarantine reports.
func hexOf(b []byte) string { return hex.EncodeToString(b) }
