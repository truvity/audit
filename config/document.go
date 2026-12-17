package config

import (
	"bytes"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
)

// The plain document (record 0041): one JSON object with exactly three members.
//
//	{"kind": "AuditLog", "seq": 3, "payload": { ... the payload of record 0023 or 0028 ... }}
//
// No signature is carried or checked. Trust in a document is who may write its source, and the review of the change in git.

const (
	// maxDocument is the largest document the loader reads: 3 MiB. A larger one is refused before a byte of it is parsed.
	maxDocument = 3 << 20
	// seqLimit: a seq is below 2^53, so that a JSON number holds it exactly in every reader.
	seqLimit = 1 << 53
)

// Plain is a plain document that fits its form: the seq it carries and its payload, in compact form. It says nothing of whether the
// payload fits its kind (Decode does) or whether the seq is newer than the one in force (the loader does).
type Plain struct {
	Seq     uint64
	Payload []byte
}

// Digest is the SHA-384 of the payload in compact form, so that a document that is only laid out again has the same digest.
func (p Plain) Digest() [48]byte { return sha512.Sum384(p.Payload) }

// ParseDocument reads a plain document of the kind: one JSON object with the members `kind`, `seq` and `payload`, each once, and no
// other. It refuses a document whose kind is not the one asked for, a seq that is not a positive integer below 2^53, a payload that is
// not an object, and anything after the object. The error is an *Invalid that names the rule and never quotes the document.
func ParseDocument(kind Kind, data []byte) (Plain, error) {
	if kind.Name() == "" {
		return Plain{}, fmt.Errorf("config: unknown kind %q", kind)
	}
	bad := func(rule string) error { return &Invalid{Kind: kind, Field: "document", Rule: rule} }
	if len(data) > maxDocument {
		return Plain{}, bad("the document is larger than the bound")
	}
	const notObject = "the document is not one JSON object"
	d := json.NewDecoder(bytes.NewReader(data))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return Plain{}, bad(notObject)
	}
	members := map[string]json.RawMessage{}
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return Plain{}, bad(notObject)
		}
		name, _ := t.(string)
		if _, twice := members[name]; twice {
			return Plain{}, bad("a member is used twice")
		}
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			return Plain{}, bad(notObject)
		}
		members[name] = raw
	}
	if _, err := d.Token(); err != nil {
		return Plain{}, bad(notObject)
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return Plain{}, bad("the document has more after its object")
	}
	if len(members) != 3 || members["kind"] == nil || members["seq"] == nil || members["payload"] == nil {
		return Plain{}, bad("the document has the members kind, seq and payload, and no other")
	}

	var named string
	if err := json.Unmarshal(members["kind"], &named); err != nil {
		return Plain{}, bad("kind is not a string")
	}
	if named != string(kind) {
		return Plain{}, bad("kind is not the kind asked for")
	}
	seq, err := strconv.ParseUint(string(bytes.TrimSpace(members["seq"])), 10, 64)
	if err != nil || seq < 1 || seq >= seqLimit {
		return Plain{}, bad("seq must be a positive integer below 2^53")
	}
	var payload bytes.Buffer
	if err := json.Compact(&payload, members["payload"]); err != nil || payload.Bytes()[0] != '{' {
		return Plain{}, bad("payload is not a JSON object")
	}
	return Plain{Seq: seq, Payload: payload.Bytes()}, nil
}

// EncodeDocument makes the plain document of a payload: the kind, the seq and the payload as it was given (in compact form), on
// one line and with a newline after it. It checks the form of the document (ParseDocument) and not the payload's rules (Decode).
func EncodeDocument(kind Kind, seq uint64, payload []byte) ([]byte, error) {
	if kind.Name() == "" {
		return nil, fmt.Errorf("config: unknown kind %q", kind)
	}
	var doc bytes.Buffer
	enc := json.NewEncoder(&doc)
	enc.SetEscapeHTML(false) // the payload's bytes are kept: a "<" in a schema stays a "<"
	err := enc.Encode(struct {
		Kind    string          `json:"kind"`
		Seq     uint64          `json:"seq"`
		Payload json.RawMessage `json:"payload"`
	}{string(kind), seq, payload})
	if err != nil {
		return nil, &Invalid{Kind: kind, Field: "document", Rule: "payload is not JSON"}
	}
	if _, err := ParseDocument(kind, doc.Bytes()); err != nil {
		return nil, err
	}
	return doc.Bytes(), nil
}
