package seal

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base32"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
)

// A recovery key (record 0045) is a P-384 key of which the seal host holds the public half alone. Every data key the host makes is
// wrapped for it beside the host's own wrapping key, so its private half opens every such wrap without the wrapping key. The block takes
// each listed key as a maker of data keys too, so the list comes from the host's flags and never from the store of wraps.

// MaxRecoveryKeys is the most recovery keys a seal host takes. Each one is one more key agreement for each data key that is made, inside
// the fixed time the block gives that, and each must be guarded as strictly as the wrapping key, which nobody can do for many.
const MaxRecoveryKeys = 8

// recoveryFileMax is the most bytes read of a recovery key's file: a P-384 public key in PEM takes 215.
const recoveryFileMax = 16 << 10

// publicKeyBlock is the PEM type of a SubjectPublicKeyInfo.
const publicKeyBlock = "PUBLIC KEY"

// errPrivateKey is the refusal of a private key where a recovery key's public half belongs.
var errPrivateKey = errors.New("holds a PRIVATE key: give the public half alone, as SPKI PEM. audit never holds the private half of a " +
	"recovery key (record 0045), so take this file off the seal host and treat the key as exposed")

// RecoveryKey is the public half of one recovery key, and the file it came from.
type RecoveryKey struct {
	File   string
	Public *ecdh.PublicKey
}

// Fingerprint is the block's recipient label of a P-384 public key: the lower-case base32, without padding, of its RFC 7638 thumbprint. It
// names the key in the log and in the keys of its wraps in the store.
func Fingerprint(pub *ecdh.PublicKey) string {
	// The uncompressed point is 0x04 | X | Y, each coordinate at the full length of the curve.
	p := pub.Bytes()
	n := (len(p) - 1) / 2
	enc := base64.RawURLEncoding
	sum := sha256.Sum256([]byte(`{"crv":"P-384","kty":"EC","x":"` + enc.EncodeToString(p[1:1+n]) + `","y":"` + enc.EncodeToString(p[1+n:]) + `"}`))
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:]))
}

// ParsePublicKey reads a SubjectPublicKeyInfo in DER that holds an EC key on P-384. Its error names the type or the curve it found, and
// no part of the key.
func ParsePublicKey(spki []byte) (*ecdh.PublicKey, error) {
	k, err := x509.ParsePKIXPublicKey(spki)
	if err != nil {
		return nil, errors.New("does not hold a public key that parses")
	}
	switch k := k.(type) {
	case *ecdsa.PublicKey:
		if name := k.Curve.Params().Name; name != "P-384" {
			return nil, fmt.Errorf("holds a key on the curve %s: a recovery key is on P-384", name)
		}
		pub, err := k.ECDH()
		if err != nil {
			return nil, errors.New("does not hold a public key that parses")
		}
		return pub, nil
	case *rsa.PublicKey:
		return nil, errors.New("holds an RSA key: a recovery key is an EC key on P-384")
	case ed25519.PublicKey:
		return nil, errors.New("holds an Ed25519 key: a recovery key is an EC key on P-384")
	case *ecdh.PublicKey:
		return nil, errors.New("holds an X25519 key: a recovery key is an EC key on P-384")
	}
	return nil, errors.New("holds a key of another type: a recovery key is an EC key on P-384")
}

// parseRecoveryPEM reads the content of a recovery key's file: one PEM block "PUBLIC KEY" and nothing else. A private key anywhere in it
// is refused as such, in PEM or in DER.
func parseRecoveryPEM(data []byte) (*ecdh.PublicKey, error) {
	if bytes.Contains(data, []byte("PRIVATE KEY")) {
		return nil, errPrivateKey
	}
	if _, err := x509.ParsePKCS8PrivateKey(data); err == nil {
		return nil, errPrivateKey
	}
	if _, err := x509.ParseECPrivateKey(data); err == nil {
		return nil, errPrivateKey
	}
	block, rest := pem.Decode(data)
	if block == nil || block.Type != publicKeyBlock || !bytes.HasPrefix(bytes.TrimSpace(data), []byte("-----BEGIN ")) ||
		len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New(`is not one public key as SPKI PEM: a single "PUBLIC KEY" block and nothing else`)
	}
	return ParsePublicKey(block.Bytes)
}

// readRecoveryKey reads the file of one recovery key.
func readRecoveryKey(file string, open func(string) (*os.File, error)) (*ecdh.PublicKey, error) {
	var data []byte
	f, err := open(file)
	if err == nil {
		data, err = io.ReadAll(io.LimitReader(f, recoveryFileMax+1))
		_ = f.Close()
	}
	defer clear(data) // it may hold a private key that does not belong here
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return nil, fmt.Errorf("cannot be read: %w", err)
	}
	if len(data) > recoveryFileMax {
		return nil, fmt.Errorf("is longer than %d octets: it is not one public key", recoveryFileMax)
	}
	return parseRecoveryPEM(data)
}

// ReadRecoveryKeys reads the public halves of the recovery keys from their files, and refuses a file that is not one P-384 public key in
// SPKI PEM, a private key, the same key twice and more than MaxRecoveryKeys. No error holds more of a key than its fingerprint.
func ReadRecoveryKeys(files []string) ([]RecoveryKey, error) {
	return ReadRecoveryKeysWith(files, os.Open)
}

// ReadRecoveryKeysWith is ReadRecoveryKeys for a caller that opens the files itself, such as one that checks who may write a file
// before it is read: what is read is what open returned.
func ReadRecoveryKeysWith(files []string, open func(string) (*os.File, error)) ([]RecoveryKey, error) {
	if len(files) > MaxRecoveryKeys {
		return nil, TooManyRecoveryKeys(len(files))
	}
	out := make([]RecoveryKey, 0, len(files))
	seen := map[string]string{}
	for _, file := range files {
		pub, err := readRecoveryKey(file, open)
		if err != nil {
			return nil, fmt.Errorf("--recovery-key %s: %w", file, err)
		}
		fp := Fingerprint(pub)
		if first, dup := seen[fp]; dup {
			return nil, fmt.Errorf("--recovery-key %s: the same key as --recovery-key %s (fingerprint %s): give each key once", file, first, fp)
		}
		seen[fp] = file
		out = append(out, RecoveryKey{File: file, Public: pub})
	}
	return out, nil
}

// TooManyRecoveryKeys is the refusal of n recovery keys, n over MaxRecoveryKeys.
func TooManyRecoveryKeys(n int) error {
	return fmt.Errorf("--recovery-key is given %d times: at most %d, because each one is one more key agreement for each data key "+
		"inside a fixed time, and each is guarded as strictly as the wrapping key", n, MaxRecoveryKeys)
}

// CheckRecoveryKeys refuses the seal host's own wrapping key among the recovery keys: it would recover nothing when that key is lost.
func CheckRecoveryKeys(own *ecdh.PublicKey, keys []RecoveryKey) error {
	for _, k := range keys {
		if k.Public.Equal(own) {
			return fmt.Errorf("--recovery-key %s: this is the seal host's own wrapping key (fingerprint %s): a recovery key is another key, "+
				"kept elsewhere", k.File, Fingerprint(own))
		}
	}
	return nil
}
