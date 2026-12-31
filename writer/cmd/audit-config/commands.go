package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/truvity/audit/config"
	"github.com/truvity/audit/writer/internal/published"
	"github.com/truvity/audit/writer/internal/writerd"
)

// inMax bounds the bytes of a file that render reads: the bound of a document that the loader reads (3 MiB).
const inMax = 3 << 20

// kindOf is the kind of a --kind flag: one of audit's kinds.
func kindOf(s string) (config.Kind, error) {
	if k := config.Kind(s); slices.Contains(config.Kinds, k) {
		return k, nil
	}
	return "", usage("--kind must be one of AuditLog, AuditCatalogue, AuditWitnesses, Meter or AuditErasure")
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

// host is the project and scope that an AuditLog must name, and the scope that an AuditErasure must, when they are given: the writer and
// the seal host refuse a document of another.
type host struct{ project, scope string }

// checkPayload checks a payload as the writer's loader and the writer's start check it: the rules of its kind (config.Decode), the
// project and the scope of an AuditLog when they are given, and the catalogue as a start of the writer reads it. The error names a
// path and a rule, never a value.
func checkPayload(kind config.Kind, payload []byte, h host) error {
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
	case config.KindAuditErasure:
		if h.scope != "" && s.AuditErasure().GetScope() != h.scope {
			return fmt.Errorf("%w: auditerasure: default.scope: is not the one of --scope", errRefused)
		}
	case config.KindAuditCatalogue:
		if err := writerd.CheckCatalogue(published.CatalogueOf(s.AuditCatalogue())); err != nil {
			return fmt.Errorf("%w: %w", errRefused, err)
		}
	}
	return nil
}

// summary prints what a document holds: its kind, its seq, and the SHA-384 of its payload in compact form, the digest that the loader
// keeps.
func summary(w io.Writer, kind config.Kind, p config.Plain) {
	d := p.Digest()
	_, _ = fmt.Fprintf(w, "kind: %s\nseq: %d\nsha384: %x\n", kind, p.Seq, d[:])
}

// The render command.

type renderFlags struct {
	kind     config.Kind
	in       string
	seq      uint64
	document bool
	previous string
	out      string
	host     host
}

func parseRender(args []string, stderr io.Writer) (renderFlags, error) {
	var f renderFlags
	var kind string
	fs := newFlagSet("render", stderr)
	fs.StringVar(&kind, "kind", "", "the kind of the document: AuditLog, AuditCatalogue, AuditWitnesses, Meter or AuditErasure (required)")
	fs.StringVar(&f.in, "in", "", "the payload as it was reviewed (a JSON file), or with --document the plain document (required)")
	fs.Var(seqFlag{&f.seq}, "seq", "the seq the document will carry: a positive integer below 2^53 (required with a payload)")
	fs.BoolVar(&f.document, "document", false, "--in is a plain document {kind, seq, payload}: check it and its payload, and write nothing")
	fs.StringVar(&f.previous, "previous", "", "the plain document that this one replaces: its seq must be lower, and an AuditErasure must hold every line of it")
	fs.StringVar(&f.out, "out", "", "write the plain document {kind, seq, payload} to this file, such as audit-log.json (with a payload)")
	fs.StringVar(&f.host.project, "project", "", "the project an AuditLog must name, as the writer's --project")
	fs.StringVar(&f.host.scope, "scope", "", "the scope an AuditLog or an AuditErasure must name, as the host's --scope")
	if err := parse(fs, args); err != nil {
		return f, err
	}
	var err error
	if f.kind, err = kindOf(kind); err != nil {
		return f, err
	}
	switch {
	case f.in == "":
		return f, usage("--in is required")
	case f.document && (f.seq != 0 || f.out != ""):
		return f, usage("--document takes neither --seq nor --out: the document carries its seq")
	case !f.document && f.seq == 0:
		return f, usage("--seq is required with a payload")
	}
	return f, nil
}

// render checks a payload by the loader's rules of its kind and prints what the document will hold; with --out it writes the plain
// document. With --document it checks a plain document the same way, the form of the document as well as its payload.
func render(f renderFlags, stdout io.Writer) error {
	in, err := readFile(f.in, inMax)
	if err != nil {
		return err
	}
	var doc []byte
	if f.document {
		doc = in
	} else if doc, err = config.EncodeDocument(f.kind, f.seq, in); err != nil {
		return fmt.Errorf("%w: %w", errRefused, err)
	}
	p, err := config.ParseDocument(f.kind, doc)
	if err != nil {
		return fmt.Errorf("%w: %w", errRefused, err)
	}
	if err := checkPayload(f.kind, p.Payload, f.host); err != nil {
		return err
	}
	if f.previous != "" {
		if err := follows(f.kind, f.previous, p); err != nil {
			return err
		}
	}
	if f.out != "" {
		if err := writeFile(f.out, doc); err != nil {
			return err
		}
	}
	summary(stdout, f.kind, p)
	return nil
}

// follows refuses a document that a host would not take after the one at path: a seq that is not higher, and an AuditErasure that takes back
// a line. A running host checks the same against the document it holds; one that starts holds none, so this check belongs in the review of
// every change.
func follows(kind config.Kind, path string, next config.Plain) error {
	b, err := readFile(path, inMax)
	if err != nil {
		return err
	}
	prev, err := config.ParseDocument(kind, b)
	if err != nil {
		return fmt.Errorf("%w: --previous: %w", errRefused, err)
	}
	if next.Seq <= prev.Seq {
		return fmt.Errorf("%w: the seq is not higher than the one of --previous", errRefused)
	}
	if kind != config.KindAuditErasure {
		return nil
	}
	was, err := config.Decode(kind, prev.Payload)
	if err != nil {
		return fmt.Errorf("%w: --previous: %w", errRefused, err)
	}
	is, err := config.Decode(kind, next.Payload)
	if err != nil {
		return fmt.Errorf("%w: %w", errRefused, err)
	}
	if err := config.CheckErasure(was.AuditErasure(), is.AuditErasure()); err != nil {
		return fmt.Errorf("%w: %w", errRefused, err)
	}
	return nil
}

// writeFile writes the document through a file beside it and a rename, so that a reader of the directory never sees half of it. A
// plain document is not secret: mode 0644.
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
