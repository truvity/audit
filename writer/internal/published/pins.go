// Package published is what the writer and audit-config read of the published documents: the publisher pins file (record 0027) and
// the writer's view of the kinds' messages. audit-writer and audit-config share it, so that audit-config verifies a document as the
// writer does.
package published

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha512"
	"crypto/subtle"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/truvity/atoom/policy"

	"github.com/truvity/audit/config"
)

// The file of --publisher-pins holds sluis's `publishers` block, as sluis's bootstrap file has it (record 0027): one publisher list,
// rendered once, serves sluis's documents and audit's.
//
//	{"publishers": [
//	  {"kid": "publisher-1",
//	   "public_key": "-----BEGIN PUBLIC KEY-----\n...\n-----END PUBLIC KEY-----\n",
//	   "spki_sha384": "<the SHA-384 of the DER SubjectPublicKeyInfo, lower-case hex>",
//	   "co_signs": ["AuditCatalogue"]}
//	]}
//
// The file is plain JSON, which is the data of sluis's strict YAML profile: one value, no duplicate key, no trailing data. It holds the
// `publishers` list and nothing else. Each entry has a kid of lower-case kebab-case, 1 to 32 characters starting with a letter, unique
// in the list; a public key that is one PEM PUBLIC KEY block of an EC P-384 key; the pin of that key, refused when it does not match;
// and, for a co-signer, the kinds whose documents need its signature as well. A file that group or others can write is refused. An
// error names a path and a rule, never a value.

// kidPattern is the name of a kid, as in sluis's bootstrap file.
var kidPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// ValidKID reports whether kid is a kid of the publishers block: lower-case kebab-case, 1 to 32 characters, starting with a letter.
func ValidKID(kid string) bool { return kidPattern.MatchString(kid) }

// kindPattern is a kind name of the shape sluis's registry gives its config kinds: lower-case, dashes between words.
var kindPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

// kindName reports whether a co-signer's kind is one of audit's four kinds or a lower-case kind name (one of sluis's, when the list is
// shared).
func kindName(s string) bool {
	return slices.Contains(config.Kinds, config.Kind(s)) || kindPattern.MatchString(s)
}

// pinsMax bounds the bytes of a pins file.
const pinsMax = 1 << 20

// ReadPins reads the publisher pins of the file at path. The mode and the owner are those of the file it opened, not of a path that
// could be swapped between a check and the read: a file that group or others can write, or whose owner is neither root nor this
// process's uid, is refused, as sluis refuses such a bootstrap file.
func ReadPins(path string) ([]policy.Publisher, error) {
	f, err := os.Open(path) //nolint:gosec // the path is the operator's flag
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return nil, errors.New("the file can be written by group or others")
	}
	if uid, ok := ownerOf(fi); ok && !OwnerOK(uid, uint32(os.Getuid())) { //nolint:gosec // a uid is non-negative
		return nil, errors.New("the file's owner is neither root nor this process's user")
	}
	b, err := io.ReadAll(io.LimitReader(f, pinsMax+1))
	if err != nil {
		return nil, err
	}
	if len(b) > pinsMax {
		return nil, errors.New("the file is too large")
	}
	return ParsePins(b)
}

// OwnerOK says whether a file of owner uid may pin the keys of a process of uid self: root's, or its own.
func OwnerOK(uid, self uint32) bool { return uid == 0 || uid == self }

// ParsePins reads the publishers block: every rule of the file but its mode and owner, which are the installation's (ReadPins).
func ParsePins(b []byte) ([]policy.Publisher, error) {
	v, err := strictJSON(b)
	if err != nil {
		return nil, err
	}
	top, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("not a mapping")
	}
	for k := range top {
		if k != "publishers" {
			return nil, errors.New("<key>: unknown key")
		}
	}
	list, ok := top["publishers"].([]any)
	if !ok || len(list) == 0 {
		return nil, errors.New("publishers: must hold at least one publisher")
	}
	out := make([]policy.Publisher, 0, len(list))
	for i, item := range list {
		p, err := publisherOf(item)
		if err != nil {
			return nil, fmt.Errorf("publishers[%d].%w", i, err)
		}
		for _, o := range out {
			if o.KID == p.KID {
				return nil, fmt.Errorf("publishers[%d].kid: not unique", i)
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// publisherOf reads one entry of the block.
func publisherOf(item any) (policy.Publisher, error) {
	m, ok := item.(map[string]any)
	if !ok {
		return policy.Publisher{}, errors.New("<item>: must be a mapping")
	}
	for k := range m {
		switch k {
		case "kid", "public_key", "spki_sha384", "co_signs":
		default:
			return policy.Publisher{}, errors.New("<key>: unknown key")
		}
	}
	str := func(k string) (string, error) {
		s, ok := m[k].(string)
		if !ok {
			return "", fmt.Errorf("%s: must be a string", k)
		}
		return s, nil
	}
	kid, err := str("kid")
	if err != nil {
		return policy.Publisher{}, err
	}
	if !kidPattern.MatchString(kid) {
		return policy.Publisher{}, errors.New("kid: must be lower-case kebab-case, 1 to 32 characters, starting with a letter")
	}
	text, err := str("public_key")
	if err != nil {
		return policy.Publisher{}, err
	}
	pin, err := str("spki_sha384")
	if err != nil {
		return policy.Publisher{}, err
	}
	block, rest := pem.Decode([]byte(text))
	// Text before the block is refused as text after it is: the value is one PEM block and nothing else.
	if !strings.HasPrefix(strings.TrimSpace(text), "-----BEGIN PUBLIC KEY-----") || block == nil || block.Type != "PUBLIC KEY" || len(bytes.TrimSpace(rest)) != 0 {
		return policy.Publisher{}, errors.New("public_key: must be one PEM PUBLIC KEY block")
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return policy.Publisher{}, errors.New("public_key: not an EC P-384 SubjectPublicKeyInfo")
	}
	if key, ok := pub.(*ecdsa.PublicKey); !ok || key.Curve != elliptic.P384() {
		return policy.Publisher{}, errors.New("public_key: not an EC P-384 SubjectPublicKeyInfo")
	}
	sum := sha512.Sum384(block.Bytes)
	if want := hex.EncodeToString(sum[:]); len(pin) != len(want) || subtle.ConstantTimeCompare([]byte(pin), []byte(want)) != 1 {
		return policy.Publisher{}, errors.New("spki_sha384: does not match the key")
	}
	// No co_signs is a publisher; a co-signer names at least one kind.
	var coSigns []string
	if c, present := m["co_signs"]; present {
		l, ok := c.([]any)
		if !ok || len(l) == 0 {
			return policy.Publisher{}, errors.New("co_signs: must be a list of at least one kind")
		}
		for j, k := range l {
			s, ok := k.(string)
			if !ok || !kindName(s) {
				return policy.Publisher{}, fmt.Errorf("co_signs[%d]: must be one of audit's kinds or a lower-case kind name", j)
			}
			coSigns = append(coSigns, s)
		}
	}
	p, err := policy.PublisherFromSPKI(kid, block.Bytes, coSigns...)
	if err != nil {
		return policy.Publisher{}, errors.New("public_key: not an EC P-384 SubjectPublicKeyInfo")
	}
	return p, nil
}

var errNotPlain = errors.New("not plain JSON data: one value, no duplicate key, no trailing data")

// strictJSON reads one JSON value into nil, bool, string, json.Number, []any and map[string]any, and refuses a duplicate key and
// trailing data.
func strictJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	v, err := jsonValue(dec, 0)
	if err != nil {
		return nil, errNotPlain
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errNotPlain
	}
	return v, nil
}

func jsonValue(dec *json.Decoder, depth int) (any, error) {
	if depth > 16 {
		return nil, errNotPlain
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	d, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	switch d {
	case '{':
		m := map[string]any{}
		for dec.More() {
			k, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key, _ := k.(string)
			if _, dup := m[key]; dup {
				return nil, errNotPlain
			}
			if m[key], err = jsonValue(dec, depth+1); err != nil {
				return nil, err
			}
		}
		_, err := dec.Token()
		return m, err
	case '[':
		l := []any{}
		for dec.More() {
			e, err := jsonValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			l = append(l, e)
		}
		_, err := dec.Token()
		return l, err
	}
	return nil, errNotPlain
}
