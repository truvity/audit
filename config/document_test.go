package config

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
)

// verifies: REQ-AUDIT-278
func TestParseDocumentReadsThePlainForm(t *testing.T) {
	p, err := ParseDocument(KindAuditLog, []byte(" {\n \"payload\": {\"default\": { \"a\": 1 }}, \"seq\": 7, \"kind\": \"AuditLog\"}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Seq != 7 || string(p.Payload) != `{"default":{"a":1}}` {
		t.Fatalf("seq %d, payload %s", p.Seq, p.Payload)
	}
	// A document that is only laid out again has the same digest.
	q, err := ParseDocument(KindAuditLog, []byte(`{"kind":"AuditLog","seq":7,"payload":{"default":{"a":1}}}`))
	if err != nil || q.Digest() != p.Digest() {
		t.Fatalf("the digest of a document laid out again: %v", err)
	}
}

// verifies: REQ-AUDIT-278
func TestParseDocumentRefusesWhatIsNotThePlainForm(t *testing.T) {
	cases := map[string]string{
		"empty":                    ``,
		"not an object":            `[1]`,
		"a string":                 `"AuditLog"`,
		"no kind":                  `{"seq":1,"payload":{}}`,
		"no seq":                   `{"kind":"AuditLog","payload":{}}`,
		"no payload":               `{"kind":"AuditLog","seq":1}`,
		"an unknown member":        `{"kind":"AuditLog","seq":1,"payload":{},"signatures":[]}`,
		"a member twice":           `{"kind":"AuditLog","seq":1,"seq":2,"payload":{}}`,
		"the signed form":          `{"payload":"e30","signatures":[{"protected":"e30","signature":"e30"}]}`,
		"another kind":             `{"kind":"AuditCatalogue","seq":1,"payload":{}}`,
		"the kind in lower case":   `{"kind":"auditlog","seq":1,"payload":{}}`,
		"a kind that is a number":  `{"kind":1,"seq":1,"payload":{}}`,
		"seq zero":                 `{"kind":"AuditLog","seq":0,"payload":{}}`,
		"seq negative":             `{"kind":"AuditLog","seq":-1,"payload":{}}`,
		"seq a fraction":           `{"kind":"AuditLog","seq":1.5,"payload":{}}`,
		"seq with an exponent":     `{"kind":"AuditLog","seq":1e2,"payload":{}}`,
		"seq a string":             `{"kind":"AuditLog","seq":"1","payload":{}}`,
		"seq of 2^53":              `{"kind":"AuditLog","seq":9007199254740992,"payload":{}}`,
		"a payload that is a list": `{"kind":"AuditLog","seq":1,"payload":[]}`,
		"a payload that is null":   `{"kind":"AuditLog","seq":1,"payload":null}`,
		"a payload that is text":   `{"kind":"AuditLog","seq":1,"payload":"e30"}`,
		"more after the object":    `{"kind":"AuditLog","seq":1,"payload":{}} {}`,
		"a cut document":           `{"kind":"AuditLog","seq":1,"payload":{`,
	}
	for name, doc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ParseDocument(KindAuditLog, []byte(doc))
			var iv *Invalid
			if !errors.As(err, &iv) || iv.Field != "document" {
				t.Fatalf("ParseDocument = %v, want the document refused", err)
			}
		})
	}
	if _, err := ParseDocument(Kind("Boundary"), []byte(`{"kind":"Boundary","seq":1,"payload":{}}`)); err == nil {
		t.Error("a kind that is not audit's was read")
	}
	big := `{"kind":"AuditLog","seq":1,"payload":{"default":"` + strings.Repeat("a", maxDocument) + `"}}`
	if _, err := ParseDocument(KindAuditLog, []byte(big)); err == nil {
		t.Error("a document over the bound was read")
	}
}

// The largest seq a document may carry, 2^53 - 1, is read.
func TestParseDocumentReadsTheLargestSeq(t *testing.T) {
	if p, err := ParseDocument(KindMeter, []byte(`{"kind":"Meter","seq":9007199254740991,"payload":{}}`)); err != nil || p.Seq != 1<<53-1 {
		t.Fatalf("ParseDocument = %+v, %v", p, err)
	}
}

// verifies: REQ-AUDIT-278
func TestEncodeDocumentMakesAPlainDocument(t *testing.T) {
	payload := mustJSON(t, one(catalogueItem()))
	doc, err := EncodeDocument(KindAuditCatalogue, 3, append([]byte(" "), payload...))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(doc, []byte("}\n")) || bytes.Count(doc, []byte("\n")) != 1 {
		t.Fatalf("the document is not one line: %q", doc)
	}
	p, err := ParseDocument(KindAuditCatalogue, doc)
	if err != nil || p.Seq != 3 || !bytes.Equal(p.Payload, payload) {
		t.Fatalf("the document does not read back: %+v, %v", p, err)
	}
	if _, err := EncodeDocument(KindAuditCatalogue, 0, payload); err == nil {
		t.Error("a document with seq 0 was made")
	}
	if _, err := EncodeDocument(KindAuditCatalogue, 1, []byte(`{"default":`)); err == nil {
		t.Error("a document with a payload that is not JSON was made")
	}
	if _, err := EncodeDocument(KindAuditCatalogue, 1, []byte(`[]`)); err == nil {
		t.Error("a document with a payload that is not an object was made")
	}
	// A "<" in the payload stays as it is.
	html, err := EncodeDocument(KindMeter, 1, []byte(`{"a":"<b>"}`))
	if err != nil || !bytes.Contains(html, []byte(`"<b>"`)) {
		t.Fatalf("the payload's bytes were changed: %q, %v", html, err)
	}
}

// The file source reads `<kind in kebab case>.json`, and nothing of the signed format.
//
// verifies: REQ-AUDIT-278
func TestTheFileSourceReadsTheJSONOfAKind(t *testing.T) {
	c := newConfigDir(t)
	c.writerSet()
	// A document of the signed format's name is not read.
	if err := os.WriteFile(filepath.Join(c.dir, "meter.jws"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := c.options()
	opts.Kinds = []Kind{KindAuditLog, KindAuditCatalogue, KindMeter}
	if l, err := New(context.Background(), opts); l != nil || connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("New = %v, %v: a .jws file was read as a document", l, err)
	}
	for _, k := range []Kind{KindAuditLog, KindAuditCatalogue} {
		if _, err := os.Stat(filepath.Join(c.dir, k.Name()+".json")); err != nil {
			t.Fatalf("the document of %s: %v", k, err)
		}
	}
}

func TestTheFileSourceRefusesWhatIsNotARegularFileBelowTheDirectory(t *testing.T) {
	c := newConfigDir(t)
	outside := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(outside, plain(t, KindAuditLog, 1, mustJSON(t, one(auditLogItem()))), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(c.dir, "audit-log.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(c.dir, "audit-catalogue.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	opts := c.options()
	for _, k := range []Kind{KindAuditLog, KindAuditCatalogue} {
		opts.Kinds = []Kind{k}
		if k == KindAuditLog {
			opts.Project, opts.Scope = testProject, testScope
		}
		if l, err := New(context.Background(), opts); l != nil || connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("%s: New = %v, %v, want the document refused", k, l, err)
		}
	}
}
