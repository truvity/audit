package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha512"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/kms/types"

	"github.com/truvity/atoom/policy"

	"github.com/truvity/audit/config"
	"github.com/truvity/audit/writer/internal/published"
)

// fakeKMS is KMS for the tests: P-384 signing keys made for the test and thrown away after it, by key id, behind the same calls as
// *kms.Client. No test reaches AWS.
type fakeKMS struct {
	keys map[string]*ecdsa.PrivateKey
	// forge, when set, signs every digest with this key instead of the one asked for: a signature that does not verify.
	forge *ecdsa.PrivateKey
	signs int
}

func newFakeKMS(t *testing.T, ids ...string) *fakeKMS {
	t.Helper()
	f := &fakeKMS{keys: map[string]*ecdsa.PrivateKey{}}
	for _, id := range ids {
		f.keys[id] = newKey(t, elliptic.P384())
	}
	return f
}

func newKey(t *testing.T, c elliptic.Curve) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(c, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func (f *fakeKMS) GetPublicKey(_ context.Context, in *kms.GetPublicKeyInput, _ ...func(*kms.Options)) (*kms.GetPublicKeyOutput, error) {
	k, ok := f.keys[*in.KeyId]
	if !ok {
		return nil, errors.New("NotFoundException")
	}
	der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		return nil, err
	}
	spec := types.KeySpecEccNistP384
	alg := types.SigningAlgorithmSpecEcdsaSha384
	if k.Curve != elliptic.P384() {
		spec, alg = types.KeySpecEccNistP256, types.SigningAlgorithmSpecEcdsaSha256
	}
	return &kms.GetPublicKeyOutput{KeyId: in.KeyId, PublicKey: der, KeySpec: spec, KeyUsage: types.KeyUsageTypeSignVerify,
		SigningAlgorithms: []types.SigningAlgorithmSpec{alg}}, nil
}

func (f *fakeKMS) Sign(_ context.Context, in *kms.SignInput, _ ...func(*kms.Options)) (*kms.SignOutput, error) {
	k, ok := f.keys[*in.KeyId]
	if !ok {
		return nil, errors.New("NotFoundException")
	}
	if in.MessageType != types.MessageTypeDigest || in.SigningAlgorithm != types.SigningAlgorithmSpecEcdsaSha384 || len(in.Message) != sha512.Size384 {
		return nil, errors.New("ValidationException: want a SHA-384 digest signed with ECDSA_SHA_384")
	}
	if f.forge != nil {
		k = f.forge
	}
	f.signs++
	sig, err := ecdsa.SignASN1(rand.Reader, k, in.Message)
	if err != nil {
		return nil, err
	}
	return &kms.SignOutput{KeyId: in.KeyId, Signature: sig, SigningAlgorithm: in.SigningAlgorithm}, nil
}

// useKMS gives audit-config the fake for the test.
func useKMS(t *testing.T, f *fakeKMS) {
	t.Helper()
	old := newKMS
	newKMS = func(context.Context) (kmsAPI, error) { return f, nil }
	t.Cleanup(func() { newKMS = old })
}

func runArgs(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(context.Background(), args, &out, &errb)
	return code, out.String() + errb.String()
}

const (
	testProject = "example-a"
	testScope   = "dev"
)

func auditLogItem() map[string]any {
	return map[string]any{
		"project": testProject,
		"scope":   testScope,
		"bucket":  map[string]any{"driver": "s3", "name": "example-a-audit", "lock_mode": "compliance", "bucket_guard": "require"},
		"logs": []any{map[string]any{
			"kind": "audit", "id": "main", "origin": "audit.example.com/dev/example-a/audit/main", "retention_days": 400, "floors": "report",
		}},
		"products": []string{"example"},
	}
}

func catalogueItem() map[string]any {
	return map[string]any{
		"release": "1.4.0",
		"policy":  1,
		"actions": []string{"example.thing.create"},
		"schemas": []any{
			map[string]any{"name": "defs.schema.json", "json": `{"$defs":{}}`},
			map[string]any{"name": "example.thing.create.schema.json", "json": `{"type":"object"}`},
		},
	}
}

// files is a directory of the test: payloads, signed documents served as --config-dir serves them, and a pins file.
type files struct {
	t   *testing.T
	dir string // the payloads and the pins
	cfg string // the signed documents, <name>.jws
}

func newFiles(t *testing.T) *files {
	t.Helper()
	f := &files{t: t, dir: t.TempDir(), cfg: t.TempDir()}
	return f
}

// payload writes the JSON of v as the payload file name and returns its path.
func (f *files) payload(name string, v any) string {
	f.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		f.t.Fatal(err)
	}
	p := filepath.Join(f.dir, name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		f.t.Fatal(err)
	}
	return p
}

// doc is where the document of kind is read from the config directory.
func (f *files) doc(kind config.Kind) string { return filepath.Join(f.cfg, kind.Name()+".jws") }

// pin is one entry of the pins file.
type pin struct {
	kid     string
	key     *ecdsa.PublicKey
	coSigns []string
}

// pins writes the publisher pins file, as the installation renders it, and returns its path.
func (f *files) pins(ps ...pin) string {
	f.t.Helper()
	var list []any
	for _, p := range ps {
		der, err := x509.MarshalPKIXPublicKey(p.key)
		if err != nil {
			f.t.Fatal(err)
		}
		sum := sha512.Sum384(der)
		e := map[string]any{"kid": p.kid, "public_key": string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), "spki_sha384": hex.EncodeToString(sum[:])}
		if len(p.coSigns) > 0 {
			e["co_signs"] = p.coSigns
		}
		list = append(list, e)
	}
	b, err := json.Marshal(map[string]any{"publishers": list})
	if err != nil {
		f.t.Fatal(err)
	}
	p := filepath.Join(f.dir, "pins.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		f.t.Fatal(err)
	}
	return p
}

// sign runs audit-config sign and fails the test on an exit status that is not want.
func (f *files) sign(want int, args ...string) string {
	f.t.Helper()
	code, out := runArgs(f.t, append([]string{"sign"}, args...)...)
	if code != want {
		f.t.Fatalf("sign %v: exit %d, want %d: %s", args, code, want, out)
	}
	return out
}

// load starts the writer's loader over the config directory with the pins, as audit-writer does: AuditLog and AuditCatalogue.
func (f *files) load(pinsFile string) (*config.Loader, error) {
	f.t.Helper()
	pins, err := published.ReadPins(pinsFile)
	if err != nil {
		f.t.Fatal(err)
	}
	src, stop, err := config.OpenSource(config.SourceOptions{ConfigDir: f.cfg})
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(stop)
	return config.New(context.Background(), config.Options{Source: src, Publishers: pins, Project: testProject, Scope: testScope})
}

// The installation's keys: the config publisher and the owner co-signing key, in KMS (record 0032).
const (
	publisherKey = "alias/example/config-publisher"
	ownerKey     = "alias/example/owner-cosign"
)

// setup is a fake KMS with both keys, and the writer's pins: the config publisher, and the owner co-signing key with co_signs
// [AuditLog].
func setup(t *testing.T) (*files, *fakeKMS, string) {
	t.Helper()
	k := newFakeKMS(t, publisherKey, ownerKey)
	useKMS(t, k)
	f := newFiles(t)
	pins := f.pins(pin{"publisher-1", &k.keys[publisherKey].PublicKey, nil}, pin{"owner-1", &k.keys[ownerKey].PublicKey, []string{"AuditLog"}})
	return f, k, pins
}

// signLog signs an AuditLog with both keys at seq, into the config directory.
func (f *files) signLog(seq uint64, item map[string]any) {
	f.t.Helper()
	f.sign(exitOK, "--kind", "AuditLog", "--in", f.payload("audit-log.json", map[string]any{"default": item}), "--seq", strconv.FormatUint(seq, 10),
		"--publisher-kms", publisherKey, "--publisher-kid", "publisher-1", "--cosign-kms", ownerKey, "--cosign-kid", "owner-1",
		"--out", f.doc(config.KindAuditLog))
}

// signCatalogue signs an AuditCatalogue with the config publisher alone.
func (f *files) signCatalogue(seq uint64) {
	f.t.Helper()
	f.sign(exitOK, "--kind", "AuditCatalogue", "--in", f.payload("audit-catalogue.json", map[string]any{"default": catalogueItem()}),
		"--seq", strconv.FormatUint(seq, 10), "--publisher-kms", publisherKey, "--publisher-kid", "publisher-1", "--out", f.doc(config.KindAuditCatalogue))
}

// What sign writes, the writer's loader takes: an AuditLog signed by the config publisher and the owner co-signing key, and a
// catalogue signed by the config publisher alone; verify takes them too.
//
// verifies: REQ-AUDIT-269, REQ-AUDIT-270, REQ-AUDIT-271
func TestASignedDocumentLoadsInTheWritersLoader(t *testing.T) {
	f, k, pins := setup(t)
	f.signLog(1, auditLogItem())
	f.signCatalogue(1)
	if k.signs != 3 {
		t.Fatalf("KMS signed %d times, want one signature for each key of each document", k.signs)
	}

	l, err := f.load(pins)
	if err != nil {
		t.Fatalf("the writer's loader: %v", err)
	}
	d, _ := l.Current().Document(config.KindAuditLog)
	if d.Seq != 1 || strings.Join(d.KIDs, ",") != "publisher-1,owner-1" {
		t.Fatalf("the AuditLog in force: seq %d, signed by %v", d.Seq, d.KIDs)
	}
	payload, err := os.ReadFile(filepath.Join(f.dir, "audit-log.json"))
	if err != nil {
		t.Fatal(err)
	}
	if d.Digest != sha512.Sum384(payload) {
		t.Fatal("the signed payload is not the file as it was reviewed")
	}

	code, out := runArgs(t, "verify", "--pins", pins, "--in", f.doc(config.KindAuditLog), "--project", testProject, "--scope", testScope)
	if code != exitOK || !strings.Contains(out, "kind: AuditLog") || !strings.Contains(out, "signed by: publisher-1, owner-1") ||
		!strings.Contains(out, "sha384: "+d.DigestHex()) {
		t.Fatalf("verify: exit %d: %s", code, out)
	}
	if code, out := runArgs(t, "verify", "--pins", pins, "--in", f.doc(config.KindAuditCatalogue)); code != exitOK {
		t.Fatalf("verify of the catalogue: exit %d: %s", code, out)
	}
	if code, out := runArgs(t, "verify", "--pins", pins, "--in", f.doc(config.KindAuditCatalogue), "--kind", "AuditLog"); code != exitRefused ||
		!strings.Contains(out, "kind is not the kind") {
		t.Fatalf("a catalogue verified as an AuditLog: exit %d: %s", code, out)
	}
}

// An AuditLog that the pins ask the owner to co-sign is refused without the owner's signature, by the writer's loader and by verify;
// a catalogue, which the owner does not co-sign, is taken with the config publisher's alone.
//
// verifies: REQ-AUDIT-269, REQ-AUDIT-271
func TestAnAuditLogWithoutTheOwnersCoSignatureIsRefused(t *testing.T) {
	f, _, pins := setup(t)
	f.sign(exitOK, "--kind", "AuditLog", "--in", f.payload("audit-log.json", map[string]any{"default": auditLogItem()}), "--seq", "1",
		"--publisher-kms", publisherKey, "--publisher-kid", "publisher-1", "--out", f.doc(config.KindAuditLog))
	f.signCatalogue(1)

	var refused *policy.Refused
	if _, err := f.load(pins); !errors.As(err, &refused) || !strings.Contains(err.Error(), "co-signer's signature is missing") {
		t.Fatalf("the writer's loader took an AuditLog without the co-signature: %v", err)
	}
	if code, out := runArgs(t, "verify", "--pins", pins, "--in", f.doc(config.KindAuditLog)); code != exitRefused ||
		!strings.Contains(out, "co-signer's signature is missing") {
		t.Fatalf("verify: exit %d: %s", code, out)
	}
	if code, out := runArgs(t, "verify", "--pins", pins, "--in", f.doc(config.KindAuditCatalogue)); code != exitOK {
		t.Fatalf("a catalogue needs no co-signature: exit %d: %s", code, out)
	}
	// The co-signer's signature alone is no publisher's.
	f.sign(exitOK, "--kind", "AuditLog", "--in", filepath.Join(f.dir, "audit-log.json"), "--seq", "1",
		"--publisher-kms", ownerKey, "--publisher-kid", "owner-1", "--out", f.doc(config.KindAuditLog))
	if code, out := runArgs(t, "verify", "--pins", pins, "--in", f.doc(config.KindAuditLog)); code != exitRefused ||
		!strings.Contains(out, "no publisher key signed it") {
		t.Fatalf("an AuditLog signed by the co-signer alone: exit %d: %s", code, out)
	}
}

// A signature under a kid the pins do not hold, or under a pinned kid by another key, is refused by the writer's loader and by verify.
//
// verifies: REQ-AUDIT-271
func TestAWrongKidIsRefused(t *testing.T) {
	f, k, pins := setup(t)
	f.signCatalogue(1)
	f.sign(exitOK, "--kind", "AuditLog", "--in", f.payload("audit-log.json", map[string]any{"default": auditLogItem()}), "--seq", "1",
		"--publisher-kms", publisherKey, "--publisher-kid", "publisher-2", "--cosign-kms", ownerKey, "--cosign-kid", "owner-1",
		"--out", f.doc(config.KindAuditLog))
	if _, err := f.load(pins); err == nil || !strings.Contains(err.Error(), "a kid is not pinned") {
		t.Fatalf("the writer's loader: %v", err)
	}
	if code, out := runArgs(t, "verify", "--pins", pins, "--in", f.doc(config.KindAuditLog)); code != exitRefused || !strings.Contains(out, "a kid is not pinned") {
		t.Fatalf("verify: exit %d: %s", code, out)
	}

	// The owner's key signs under the publisher's kid: the kid is pinned, the key is not the one pinned under it.
	k.keys["alias/example/other"] = newKey(t, elliptic.P384())
	f.sign(exitOK, "--kind", "AuditLog", "--in", filepath.Join(f.dir, "audit-log.json"), "--seq", "1",
		"--publisher-kms", "alias/example/other", "--publisher-kid", "publisher-1", "--cosign-kms", ownerKey, "--cosign-kid", "owner-1",
		"--out", f.doc(config.KindAuditLog))
	if _, err := f.load(pins); err == nil || !strings.Contains(err.Error(), "does not verify") {
		t.Fatalf("the writer's loader: %v", err)
	}
	if code, out := runArgs(t, "verify", "--pins", pins, "--in", f.doc(config.KindAuditLog)); code != exitRefused || !strings.Contains(out, "does not verify") {
		t.Fatalf("verify: exit %d: %s", code, out)
	}
}

// The seq: sign takes a positive integer below 2^53 only; the writer's loader and verify take a newer document and the same one, and
// refuse an older one and the same seq over another payload.
//
// verifies: REQ-AUDIT-270, REQ-AUDIT-271
func TestTheSeq(t *testing.T) {
	f, _, pins := setup(t)
	in := f.payload("audit-catalogue.json", map[string]any{"default": catalogueItem()})
	for _, seq := range []string{"0", "-1", "9007199254740992", "1.5", "x"} {
		if code, out := runArgs(t, "sign", "--kind", "AuditCatalogue", "--in", in, "--seq", seq, "--publisher-kms", publisherKey,
			"--publisher-kid", "publisher-1", "--out", filepath.Join(f.dir, "x.jws")); code != exitUsage {
			t.Errorf("seq %s: exit %d: %s", seq, code, out)
		}
	}
	f.sign(exitOK, "--kind", "AuditCatalogue", "--in", in, "--seq", "9007199254740991", "--publisher-kms", publisherKey,
		"--publisher-kid", "publisher-1", "--out", filepath.Join(f.dir, "max.jws"))

	// The writer's loader: seq 2 in force, then 1 is older, 2 over another payload a conflict, and 3 newer.
	f.signLog(2, auditLogItem())
	f.signCatalogue(1)
	l, err := f.load(pins)
	if err != nil {
		t.Fatal(err)
	}
	seq2 := filepath.Join(f.dir, "seq2.jws")
	copyFile(t, f.doc(config.KindAuditLog), seq2)
	f.signLog(1, auditLogItem())
	if out := l.Reload(context.Background()); out.Result != config.Rejected || !errors.Is(out.Err, policy.ErrOlder) {
		t.Fatalf("an older AuditLog: %v %v", out.Result, out.Err)
	}
	seq1 := filepath.Join(f.dir, "seq1.jws")
	copyFile(t, f.doc(config.KindAuditLog), seq1)
	other := auditLogItem()
	other["products"] = []string{"example", "example-b"}
	f.signLog(2, other)
	if out := l.Reload(context.Background()); out.Result != config.Rejected || !errors.Is(out.Err, policy.ErrConflict) {
		t.Fatalf("the same seq over another payload: %v %v", out.Result, out.Err)
	}
	conflict := filepath.Join(f.dir, "conflict.jws")
	copyFile(t, f.doc(config.KindAuditLog), conflict)
	f.signLog(3, other)
	if out := l.Reload(context.Background()); out.Result != config.Applied {
		t.Fatalf("a newer AuditLog: %v %v", out.Result, out.Err)
	}

	// verify against the document in force makes the same calls.
	for name, c := range map[string]struct {
		in, inForce string
		code        int
		want        string
	}{
		"newer":     {f.doc(config.KindAuditLog), seq2, exitOK, "seq: 3"},
		"the same":  {seq2, seq2, exitOK, "the same as the document in force"},
		"older":     {seq1, seq2, exitRefused, "a lower seq"},
		"conflict":  {conflict, seq2, exitRefused, "the same seq with another payload"},
		"no seq in": {seq1, filepath.Join(f.dir, "audit-log.json"), exitRefused, "--in-force"},
	} {
		code, out := runArgs(t, "verify", "--pins", pins, "--in", c.in, "--in-force", c.inForce)
		if code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%s: exit %d, want %d and %q: %s", name, code, c.code, c.want, out)
		}
	}
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from) //nolint:gosec // a test path under a temporary directory
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, b, 0o600); err != nil { //nolint:gosec // a test path under a temporary directory
		t.Fatal(err)
	}
}

// sign refuses to write a document that does not verify under the keys' own public keys, and a key that is not a P-384 signing key;
// a payload that does not fit its kind is refused before KMS is asked.
//
// verifies: REQ-AUDIT-270
func TestSignRefusesWhatWouldNotVerify(t *testing.T) {
	f, k, _ := setup(t)
	out := filepath.Join(f.dir, "audit-catalogue.jws")
	in := f.payload("audit-catalogue.json", map[string]any{"default": catalogueItem()})
	args := []string{"--kind", "AuditCatalogue", "--in", in, "--seq", "1", "--publisher-kms", publisherKey, "--publisher-kid", "publisher-1", "--out", out}

	k.forge = newKey(t, elliptic.P384())
	if msg := f.sign(exitRefused, args...); !strings.Contains(msg, "does not verify under the keys' public keys") {
		t.Fatalf("a forged signature: %s", msg)
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a document that does not verify was written: %v", err)
	}
	k.forge = nil

	k.keys["alias/example/p256"] = newKey(t, elliptic.P256())
	if msg := f.sign(exitFailure, append(args[:len(args):len(args)], "--publisher-kms", "alias/example/p256")...); !strings.Contains(msg, "not an ECC_NIST_P384 key") {
		t.Fatalf("a P-256 key: %s", msg)
	}
	if msg := f.sign(exitUsage, append(args[:len(args):len(args)], "--cosign-kms", publisherKey, "--cosign-kid", "owner-1")...); !strings.Contains(msg, "the same key") {
		t.Fatalf("one key as both: %s", msg)
	}

	signs := k.signs
	bad := catalogueItem()
	bad["owner"] = "x"
	if msg := f.sign(exitRefused, "--kind", "AuditCatalogue", "--in", f.payload("bad.json", map[string]any{"default": bad}), "--seq", "1",
		"--publisher-kms", publisherKey, "--publisher-kid", "publisher-1", "--out", out); !strings.Contains(msg, "does not fit the kind") {
		t.Fatalf("a member the kind does not have: %s", msg)
	}
	if k.signs != signs {
		t.Fatal("KMS signed a payload that does not fit its kind")
	}
}

// render checks a payload by the loader's rules and the writer's check of a catalogue, and prints the SHA-384 of the bytes sign signs.
//
// verifies: REQ-AUDIT-270
func TestRenderChecksAPayloadAsTheWriterReadsIt(t *testing.T) {
	f := newFiles(t)
	in := f.payload("audit-log.json", map[string]any{"default": auditLogItem()})
	b, err := os.ReadFile(in) //nolint:gosec // a test path under a temporary directory
	if err != nil {
		t.Fatal(err)
	}
	sum := sha512.Sum384(b)
	code, out := runArgs(t, "render", "--kind", "AuditLog", "--in", in, "--seq", "7", "--project", testProject, "--scope", testScope)
	if code != exitOK || out != "kind: AuditLog\nseq: 7\nsha384: "+hex.EncodeToString(sum[:])+"\n" {
		t.Fatalf("exit %d: %q", code, out)
	}
	if code, out := runArgs(t, "render", "--kind", "Meter", "--in", f.payload("meter.json", map[string]any{
		"example.things": map[string]any{"name": "example.things", "unit": "things", "kind": "count"},
	}), "--seq", "1"); code != exitOK {
		t.Fatalf("a Meter: exit %d: %s", code, out)
	}

	cat := catalogueItem()
	cat["policy"] = 99
	unknown := auditLogItem()
	unknown["owner"] = "x"
	for name, c := range map[string]struct {
		args []string
		code int
		want string
	}{
		"another project":       {[]string{"--kind", "AuditLog", "--in", in, "--seq", "1", "--project", "example-b"}, exitRefused, "default.project"},
		"another scope":         {[]string{"--kind", "AuditLog", "--in", in, "--seq", "1", "--scope", "prod"}, exitRefused, "default.scope"},
		"a member it lacks":     {[]string{"--kind", "AuditLog", "--in", f.payload("u.json", map[string]any{"default": unknown}), "--seq", "1"}, exitRefused, "does not fit the kind"},
		"a policy of no writer": {[]string{"--kind", "AuditCatalogue", "--in", f.payload("c.json", map[string]any{"default": cat}), "--seq", "1"}, exitRefused, "policy"},
		"another kind":          {[]string{"--kind", "KeyPlan", "--in", in, "--seq", "1"}, exitUsage, "--kind"},
		"no seq":                {[]string{"--kind", "AuditLog", "--in", in}, exitUsage, "--seq"},
	} {
		code, out := runArgs(t, append([]string{"render"}, c.args...)...)
		if code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%s: exit %d, want %d and %q: %s", name, code, c.code, c.want, out)
		}
	}
	if strings.Contains(out, "example-b") {
		t.Error("an error quotes a value")
	}
}

// The usage errors of sign and verify.
func TestUsage(t *testing.T) {
	base := []string{"--kind", "AuditLog", "--in", "x.json", "--seq", "1", "--out", "x.jws", "--publisher-kms", publisherKey, "--publisher-kid", "publisher-1"}
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"cosign kms without its kid": {append(base[:len(base):len(base)], "--cosign-kms", ownerKey), "go together"},
		"cosign kid without its key": {append(base[:len(base):len(base)], "--cosign-kid", "owner-1"), "go together"},
		"one kid twice":              {append(base[:len(base):len(base)], "--cosign-kms", ownerKey, "--cosign-kid", "publisher-1"), "must not be"},
		"a kid of capitals":          {append(base[:len(base):len(base)], "--publisher-kid", "Publisher"), "kebab-case"},
		"no out":                     {base[:6], "--out"},
		"an argument":                {append(base[:len(base):len(base)], "extra"), "unexpected argument"},
	} {
		code, out := runArgs(t, append([]string{"sign"}, c.args...)...)
		if code != exitUsage || !strings.Contains(out, c.want) {
			t.Errorf("sign, %s: exit %d: %s", name, code, out)
		}
	}
	if code, out := runArgs(t, "verify", "--in", "x.jws"); code != exitUsage || !strings.Contains(out, "--pins") {
		t.Errorf("verify without pins: exit %d: %s", code, out)
	}
	if code, _ := runArgs(t, "nothing"); code != exitUsage {
		t.Errorf("an unknown command: exit %d", code)
	}
	if code, out := runArgs(t, "--version"); code != exitOK || out == "" {
		t.Errorf("--version: exit %d: %s", code, out)
	}
}
