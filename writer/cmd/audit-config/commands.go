package main

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/truvity/atoom/policy"

	"github.com/truvity/audit/config"
	"github.com/truvity/audit/writer/internal/published"
	"github.com/truvity/audit/writer/internal/writerd"
)

// b64 is base64url without padding, the encoding of a JWS (RFC 7515, section 2).
var b64 = base64.RawURLEncoding

// pinsMax bounds the bytes of a pins file, as the writer does.
const pinsMax = 1 << 20

// signatureRoom is what the JSON around the payload and two signatures takes at most: the members, two protected headers and two
// signatures of 96 bytes, in base64url. A payload is refused when its document would pass the bound of a signed document.
const signatureRoom = 2048

// kindOf is the kind of a --kind flag: one of audit's four kinds.
func kindOf(s string) (config.Kind, error) {
	if k := config.Kind(s); slices.Contains(config.Kinds, k) {
		return k, nil
	}
	return "", usage("--kind must be one of AuditLog, AuditCatalogue, AuditWitnesses or Meter")
}

// readFile reads at most limit bytes of the file at path, and refuses a larger one.
func readFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // the path is the operator's flag
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%w: %s is larger than %d bytes", errRefused, path, limit)
	}
	return b, nil
}

// host is the project and scope that an AuditLog must name, when they are given: the writer refuses an AuditLog of another project or
// scope.
type host struct{ project, scope string }

// checkPayload checks a payload as the writer's loader and the writer's start check it: the rules of its kind (config.Decode), the
// project and the scope of an AuditLog when they are given, and the catalogue as a start of the writer reads it. The error names a
// path and a rule, never a value.
func checkPayload(kind config.Kind, payload []byte, h host) error {
	if b64.EncodedLen(len(payload))+signatureRoom > policy.MaxDocument {
		return fmt.Errorf("%w: the payload makes a signed document larger than %d bytes", errRefused, policy.MaxDocument)
	}
	s, err := config.Decode(kind, payload)
	if err != nil {
		return fmt.Errorf("%w: %w", errRefused, err)
	}
	switch kind {
	case config.KindAuditLog:
		al := s.AuditLog()
		if h.project != "" && al.GetProject() != h.project {
			return fmt.Errorf("%w: auditlog: default.project: is not the one of --project", errRefused)
		}
		if h.scope != "" && al.GetScope() != h.scope {
			return fmt.Errorf("%w: auditlog: default.scope: is not the one of --scope", errRefused)
		}
	case config.KindAuditCatalogue:
		if err := writerd.CheckCatalogue(published.CatalogueOf(s.AuditCatalogue())); err != nil {
			return fmt.Errorf("%w: %w", errRefused, err)
		}
	}
	return nil
}

// summary prints what a document holds: its kind, its seq, the SHA-384 of its payload as sha384sum shows it, and its signers.
func summary(w io.Writer, kind config.Kind, seq uint64, digest [48]byte, kids []string) {
	_, _ = fmt.Fprintf(w, "kind: %s\nseq: %d\nsha384: %s\n", kind, seq, hex.EncodeToString(digest[:]))
	if len(kids) > 0 {
		_, _ = fmt.Fprintf(w, "signed by: %s\n", strings.Join(kids, ", "))
	}
}

// The render command.

type renderFlags struct {
	kind config.Kind
	in   string
	seq  uint64
	host host
}

func parseRender(args []string, stderr io.Writer) (renderFlags, error) {
	var f renderFlags
	var kind string
	fs := newFlagSet("render", stderr)
	fs.StringVar(&kind, "kind", "", "the kind of the payload: AuditLog, AuditCatalogue, AuditWitnesses or Meter (required)")
	fs.StringVar(&f.in, "in", "", "the payload: the JSON file as it was reviewed (required)")
	fs.Var(seqFlag{&f.seq}, "seq", "the seq the document will carry: a positive integer below 2^53 (required)")
	fs.StringVar(&f.host.project, "project", "", "the project an AuditLog must name, as the writer's --project")
	fs.StringVar(&f.host.scope, "scope", "", "the scope an AuditLog must name, as the writer's --scope")
	if err := parse(fs, args); err != nil {
		return f, err
	}
	var err error
	if f.kind, err = kindOf(kind); err != nil {
		return f, err
	}
	if f.in == "" || f.seq == 0 {
		return f, usage("--in and --seq are required")
	}
	return f, nil
}

func render(f renderFlags, stdout io.Writer) error {
	payload, err := readFile(f.in, policy.MaxDocument)
	if err != nil {
		return err
	}
	if err := checkPayload(f.kind, payload, f.host); err != nil {
		return err
	}
	summary(stdout, f.kind, f.seq, sha512.Sum384(payload), nil)
	return nil
}

// The sign command.

type signFlags struct {
	renderFlags
	publisherKMS, publisherKID string
	cosignKMS, cosignKID       string
	out                        string
}

func parseSign(args []string, stderr io.Writer) (signFlags, error) {
	var f signFlags
	var kind string
	fs := newFlagSet("sign", stderr)
	fs.StringVar(&kind, "kind", "", "the kind of the payload: AuditLog, AuditCatalogue, AuditWitnesses or Meter (required)")
	fs.StringVar(&f.in, "in", "", "the payload: the JSON file as it was reviewed (required)")
	fs.Var(seqFlag{&f.seq}, "seq", "the seq of the document: a positive integer below 2^53 (required)")
	fs.StringVar(&f.host.project, "project", "", "the project an AuditLog must name, as the writer's --project")
	fs.StringVar(&f.host.scope, "scope", "", "the scope an AuditLog must name, as the writer's --scope")
	fs.StringVar(&f.publisherKMS, "publisher-kms", "", "the KMS key of the config publisher: a key ID, key ARN or alias name (required)")
	fs.StringVar(&f.publisherKID, "publisher-kid", "", "the config publisher's kid in the pins (required)")
	fs.StringVar(&f.cosignKMS, "cosign-kms", "", "the KMS key of the owner co-signing key: a key ID, key ARN or alias name")
	fs.StringVar(&f.cosignKID, "cosign-kid", "", "the owner co-signing key's kid in the pins")
	fs.StringVar(&f.out, "out", "", "the signed document to write, such as audit-log.jws (required)")
	if err := parse(fs, args); err != nil {
		return f, err
	}
	var err error
	if f.kind, err = kindOf(kind); err != nil {
		return f, err
	}
	var problems []string
	if f.in == "" || f.seq == 0 || f.out == "" {
		problems = append(problems, "--in, --seq and --out are required")
	}
	if f.publisherKMS == "" || f.publisherKID == "" {
		problems = append(problems, "--publisher-kms and --publisher-kid are required")
	}
	if (f.cosignKMS == "") != (f.cosignKID == "") {
		problems = append(problems, "--cosign-kms and --cosign-kid go together")
	}
	for _, kid := range []string{f.publisherKID, f.cosignKID} {
		if kid != "" && !published.ValidKID(kid) {
			problems = append(problems, "a kid must be lower-case kebab-case, 1 to 32 characters, starting with a letter")
			break
		}
	}
	if f.cosignKID != "" && f.cosignKID == f.publisherKID {
		problems = append(problems, "--cosign-kid must not be --publisher-kid")
	}
	if len(problems) > 0 {
		return f, usage("%s", strings.Join(problems, "; "))
	}
	return f, nil
}

// header is a signature's protected header, in the order a reader sees it.
type header struct {
	Alg  string `json:"alg"`
	KID  string `json:"kid"`
	Seq  uint64 `json:"seq"`
	Kind string `json:"kind"`
}

type jwsSignature struct {
	Protected string `json:"protected"`
	Signature string `json:"signature"`
}

// jws is the general JSON serialisation with nothing but the payload and the signatures (RFC 7515, section 7.2.1).
type jws struct {
	Payload    string         `json:"payload"`
	Signatures []jwsSignature `json:"signatures"`
}

// signer is one key that signs: its kid in the pins and its KMS key.
type signer struct {
	kid, key string
	coSigns  bool
}

func sign(ctx context.Context, f signFlags, stdout io.Writer) error {
	payload, err := readFile(f.in, policy.MaxDocument)
	if err != nil {
		return err
	}
	if err := checkPayload(f.kind, payload, f.host); err != nil {
		return err
	}
	signers := []signer{{kid: f.publisherKID, key: f.publisherKMS}}
	if f.cosignKMS != "" {
		signers = append(signers, signer{kid: f.cosignKID, key: f.cosignKMS, coSigns: true})
	}
	api, err := newKMS(ctx)
	if err != nil {
		return fmt.Errorf("aws kms: %w", err)
	}
	p64 := b64.EncodeToString(payload)
	doc := jws{Payload: p64}
	// The keys the document must verify under: each signer's public key, as KMS gives it, pinned under its kid; the co-signer
	// co-signs this kind, so its signature is required, as the writer's pins require it.
	var keys []policy.Publisher
	for i, s := range signers {
		name := [...]string{"--publisher-kms", "--cosign-kms"}[i]
		pub, err := publicKey(ctx, api, s.key, name)
		if err != nil {
			return err
		}
		for _, k := range keys {
			if k.Key.Equal(pub) {
				return usage("--publisher-kms and --cosign-kms are the same key")
			}
		}
		h, err := json.Marshal(header{Alg: "ES384", KID: s.kid, Seq: f.seq, Kind: string(f.kind)})
		if err != nil {
			return err
		}
		protected := b64.EncodeToString(h)
		raw, err := signDigest(ctx, api, s.key, name, []byte(protected+"."+p64))
		if err != nil {
			return err
		}
		doc.Signatures = append(doc.Signatures, jwsSignature{Protected: protected, Signature: b64.EncodeToString(raw)})
		k := policy.Publisher{KID: s.kid, Key: pub}
		if s.coSigns {
			k.CoSigns = []string{string(f.kind)}
		}
		keys = append(keys, k)
	}
	out, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	// Refuse what would not verify: the signatures under the keys' own public keys, by the verifier the writer runs, and the seq and
	// the payload as they were asked for.
	v, err := policy.VerifyDocument(out, string(f.kind), keys)
	if err != nil {
		return fmt.Errorf("%w: the signed document does not verify under the keys' public keys: %w", errRefused, err)
	}
	if v.Seq != f.seq || !bytes.Equal(v.Payload, payload) {
		return fmt.Errorf("%w: the signed document does not carry the payload and the seq it was asked for", errRefused)
	}
	if err := writeFile(f.out, out); err != nil {
		return err
	}
	summary(stdout, f.kind, v.Seq, v.Digest, v.KIDs)
	return nil
}

// writeFile writes the document through a file beside it and a rename, so that a reader of the directory never sees half of it. A
// signed document is public: mode 0644.
func writeFile(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// The verify command.

type verifyFlags struct {
	pins, in, inForce string
	kind              string
	host              host
}

func parseVerify(args []string, stderr io.Writer) (verifyFlags, error) {
	var f verifyFlags
	fs := newFlagSet("verify", stderr)
	fs.StringVar(&f.pins, "pins", "", "the publisher pins file, as the writer's --publisher-pins (required)")
	fs.StringVar(&f.in, "in", "", "the signed document (required)")
	fs.StringVar(&f.kind, "kind", "", "the kind the document must be; by default the kind its header names")
	fs.StringVar(&f.inForce, "in-force", "", "the signed document in force: the document must be newer, or the same")
	fs.StringVar(&f.host.project, "project", "", "the project an AuditLog must name, as the writer's --project")
	fs.StringVar(&f.host.scope, "scope", "", "the scope an AuditLog must name, as the writer's --scope")
	if err := parse(fs, args); err != nil {
		return f, err
	}
	if f.pins == "" || f.in == "" {
		return f, usage("--pins and --in are required")
	}
	if f.kind != "" {
		if _, err := kindOf(f.kind); err != nil {
			return f, err
		}
	}
	return f, nil
}

// headerKind is the kind that the first signature's protected header names, read before anything is verified, so that verify knows
// which kind to verify the document as. VerifyDocument then requires every signature to name it.
func headerKind(doc []byte) (config.Kind, error) {
	var d struct {
		Signatures []struct {
			Protected string `json:"protected"`
		} `json:"signatures"`
	}
	refused := fmt.Errorf("%w: the document names no kind of audit; give --kind", errRefused)
	if json.Unmarshal(doc, &d) != nil || len(d.Signatures) == 0 {
		return "", refused
	}
	raw, err := b64.DecodeString(d.Signatures[0].Protected)
	if err != nil {
		return "", refused
	}
	var h struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal(raw, &h) != nil || !slices.Contains(config.Kinds, config.Kind(h.Kind)) {
		return "", refused
	}
	return config.Kind(h.Kind), nil
}

func verify(f verifyFlags, stdout io.Writer) error {
	b, err := readFile(f.pins, pinsMax)
	if err != nil {
		return err
	}
	// The rules of the pins file but its mode and owner: those are the installation's, and this command runs where the file is
	// reviewed, as sluis's configuration check does.
	pins, err := published.ParsePins(b)
	if err != nil {
		return fmt.Errorf("%w: --pins: %w", errRefused, err)
	}
	if !slices.ContainsFunc(pins, func(p policy.Publisher) bool { return len(p.CoSigns) == 0 }) {
		return fmt.Errorf("%w: --pins: needs a publisher that is not only a co-signer", errRefused)
	}
	doc, err := readFile(f.in, policy.MaxDocument)
	if err != nil {
		return err
	}
	kind := config.Kind(f.kind)
	if kind == "" {
		if kind, err = headerKind(doc); err != nil {
			return err
		}
	}
	v, err := policy.VerifyDocument(doc, string(kind), pins)
	if err != nil {
		return fmt.Errorf("%w: %w", errRefused, err)
	}
	same := false
	if f.inForce != "" {
		old, err := readFile(f.inForce, policy.MaxDocument)
		if err != nil {
			return err
		}
		held, err := policy.VerifyDocument(old, string(kind), pins)
		if err != nil {
			return fmt.Errorf("%w: --in-force: %w", errRefused, err)
		}
		switch policy.Compare(true, held.Seq, held.Digest, v) {
		case policy.Older:
			return fmt.Errorf("%w: %w", errRefused, policy.ErrOlder)
		case policy.Conflict:
			return fmt.Errorf("%w: %w", errRefused, policy.ErrConflict)
		case policy.Same:
			same = true
		case policy.Newer:
		}
	}
	if err := checkPayload(kind, v.Payload, f.host); err != nil {
		return err
	}
	summary(stdout, kind, v.Seq, v.Digest, v.KIDs)
	if same {
		_, _ = fmt.Fprintln(stdout, "the same as the document in force")
	}
	return nil
}
