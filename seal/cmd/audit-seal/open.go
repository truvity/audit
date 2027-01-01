package main

// audit-seal open opens one entry of a log (record 0051). The first record of the operator log is stored before anything is opened,
// an entry of an erased tenant is refused, and the content goes to a new file of mode 0600 or to the terminal, never into a log, an
// error or a record.

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"filippo.io/torchwood"
	"golang.org/x/mod/sumdb/tlog"
	"golang.org/x/term"

	blobv1alpha1 "atoom.id/blob/gen/atoom/blob/v1alpha1"
	"atoom.id/blob/gen/atoom/blob/v1alpha1/blobv1alpha1connect"
	atoomseal "atoom.id/blocks/seal"
	sealv1alpha1 "atoom.id/blocks/seal/gen/atoom/seal/v1alpha1"
	"atoom.id/common/refusal"

	audit "github.com/truvity/audit/emitter"
	"github.com/truvity/audit/seal"
)

const (
	tileWidth = 256
	// entrySealKind is the kind of the address an entry is sealed at (docs/reference/record-format.md, "The entry in a log").
	entrySealKind = "audit-entry"
)

// notProven is said with every entry that is opened, until the verification of a log is built.
const notProven = "the entry's place in the log was NOT proved: no checkpoint signature and no hash of the tree was checked"

var (
	nameForm = regexp.MustCompile(`^[a-z0-9._-]{1,128}$`)
	recordID = regexp.MustCompile(`^[0-9a-f-]{36}$`)
)

func plainName(s string) bool { return nameForm.MatchString(s) && s != "." && s != ".." }

// entryName names one entry: its log and its number, from 0.
type entryName struct {
	project, kind, log string
	number             int64
}

type openFlags struct {
	config, reason, ticket, out string
	terminal                    bool
	entry                       entryName
}

func parseOpen(args []string, stderr io.Writer) (openFlags, error) {
	var f openFlags
	var logName, number string
	fs := flag.NewFlagSet("audit-seal open", flag.ContinueOnError)
	fs.SetOutput(stderr)
	onceVar(fs, &f.config, "config", "the settings file of the installation (required)")
	onceVar(fs, &logName, "log", "the log of the entry, PROJECT/audit/LOG or PROJECT/usage/LOG (required)")
	onceVar(fs, &number, "number", "the number of the entry in its log, from 0 (required)")
	onceVar(fs, &f.reason, "reason", "why: "+strings.Join(reasons, ", ")+" (required)")
	onceVar(fs, &f.ticket, "ticket", "the id of the ticket (required)")
	onceVar(fs, &f.out, "out", "the new file the content is written to, mode 0600 (this or --terminal)")
	fs.BoolVar(&f.terminal, "terminal", false, "show the content on the terminal")
	if err := fs.Parse(args); err != nil {
		return f, err
	}
	var problems []string
	add := func(s string) { problems = append(problems, s) }
	if fs.NArg() != 0 {
		add("no arguments after the flags: one entry for each start")
	}
	if f.config == "" {
		add("--config is required")
	}
	p := strings.Split(logName, "/")
	if len(p) != 3 || !plainName(p[0]) || p[1] != "audit" && p[1] != "usage" || !plainName(p[2]) {
		add("--log is PROJECT/audit/LOG or PROJECT/usage/LOG")
	} else {
		f.entry.project, f.entry.kind, f.entry.log = p[0], p[1], p[2]
	}
	n, err := strconv.ParseInt(number, 10, 64)
	if err != nil || n < 0 || n > 1<<53-1 || strconv.FormatInt(n, 10) != number {
		add("--number is the number of one entry, from 0")
	}
	f.entry.number = n
	problems = append(problems, whyProblems(f.reason, f.ticket)...)
	if (f.out == "") == !f.terminal {
		add("exactly one of --out and --terminal")
	}
	if len(problems) > 0 {
		return f, errors.New(strings.Join(problems, "; "))
	}
	return f, nil
}

// isTerminal says whether w is a terminal; a test replaces it.
var isTerminal = func(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// checkOutput refuses, before anything is done, a file that exists and a terminal that is none.
func checkOutput(f openFlags, stdout io.Writer) error {
	if f.terminal {
		if !isTerminal(stdout) {
			return errors.New("--terminal: the standard output is not a terminal, and the content goes into no pipe and no log: use --out")
		}
		return nil
	}
	if _, err := os.Lstat(f.out); err == nil {
		return fmt.Errorf("--out %s exists: the content goes to a new file", f.out)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("--out: %w", err)
	}
	if st, err := os.Stat(filepath.Dir(f.out)); err != nil || !st.IsDir() {
		return fmt.Errorf("--out %s: its directory does not exist", f.out)
	}
	return nil
}

// outputFlags make the file of the content: a new one, never one that exists and never through a link.
const outputFlags = os.O_WRONLY | os.O_CREATE | os.O_EXCL | syscall.O_NOFOLLOW

// writeNew writes the content to a file that did not exist, which only the caller may read. No error holds any of the content.
func writeNew(path string, content []byte) error {
	f, err := os.OpenFile(path, outputFlags, 0o600) //nolint:gosec // the flag names the file
	if err != nil {
		return fmt.Errorf("--out: %w", err)
	}
	err = f.Chmod(0o600) // whatever the umask took
	if err == nil {
		_, err = f.Write(content)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("--out: %w", err)
	}
	return nil
}

// refusedError is a refusal of the command after its first record: code is the closed word that the second record says.
type refusedError struct{ code, message string }

func (e *refusedError) Error() string { return e.message }

func refused(code, format string, args ...any) error {
	return &refusedError{code, fmt.Sprintf(format, args...)}
}

// logReader reads one log of one project.
type logReader struct {
	blob   blobv1alpha1connect.BlobServiceClient
	prefix string // <kind>/<log>/
}

func (r logReader) get(ctx context.Context, path string) ([]byte, error) {
	res, err := r.blob.Get(ctx, connect.NewRequest(&blobv1alpha1.BlobGetRequest{Path: r.prefix + path}))
	if err != nil {
		return nil, err
	}
	return res.Msg.GetData(), nil
}

// entry reads the entry of a number, which the log's newest checkpoint must cover. scope and project are held against the origin
// of that checkpoint. The checkpoint's signature is not checked (notProven).
func (r logReader) entry(ctx context.Context, scope string, n entryName) ([]byte, error) {
	note, err := r.get(ctx, "checkpoint")
	if connect.CodeOf(err) == connect.CodeNotFound {
		return nil, refused("no_log", "there is no such log: it has no checkpoint")
	}
	if err != nil {
		return nil, fmt.Errorf("the log's checkpoint cannot be read: %w", err)
	}
	lines := strings.SplitN(string(note), "\n", 3)
	if len(lines) < 3 || !strings.HasSuffix(lines[0], "/"+scope+"/"+n.project+"/"+n.kind+"/"+n.log) {
		return nil, errors.New("the log's checkpoint is not one of this log")
	}
	size, err := strconv.ParseInt(lines[1], 10, 64)
	if err != nil || size < 0 {
		return nil, errors.New("the log's checkpoint names no size")
	}
	if n.number >= size {
		return nil, refused("no_entry", "the log has %d entries, numbered from 0: there is no entry %d", size, n.number)
	}
	bundle := n.number / tileWidth
	width := int(min(size-bundle*tileWidth, tileWidth))
	data, err := r.get(ctx, torchwood.TilePath(tlog.Tile{H: 8, L: -1, N: bundle, W: width}))
	if connect.CodeOf(err) == connect.CodeNotFound && width < tileWidth {
		// A log that has grown since may have replaced the partial bundle by the full one.
		data, err = r.get(ctx, torchwood.TilePath(tlog.Tile{H: 8, L: -1, N: bundle, W: tileWidth}))
	}
	if err != nil {
		return nil, fmt.Errorf("the entries cannot be read: %w", err)
	}
	want := int(n.number % tileWidth)
	for i := 0; len(data) >= 2; i++ {
		l := int(binary.BigEndian.Uint16(data))
		if len(data) < 2+l {
			break
		}
		if i == want {
			return data[2 : 2+l], nil
		}
		data = data[2+l:]
	}
	return nil, errors.New("the bundle of the entry does not hold it")
}

// logEntry is the readable part of an entry and its sealed content.
type logEntry struct {
	kind, uid, id, tenant, meter string
	record                       map[string]any
	sealed                       []byte
}

func parseEntry(data []byte, kind string) (logEntry, error) {
	var e logEntry
	v, err := audit.ParseJSON(data)
	root, ok := v.(map[string]any)
	if err != nil || !ok {
		return e, errors.New("the entry is not an entry of a log")
	}
	e.kind, _ = root["entry"].(string)
	if e.kind == "seal" {
		return e, refused("no_content", "the entry ends a batch: it is in clear and holds no sealed content")
	}
	if want := map[string]string{"audit": "record", "usage": "usage"}[kind]; e.kind != want {
		return e, errors.New("the entry is not of a kind this log holds")
	}
	md, _ := root["metadata"].(map[string]any)
	e.uid, _ = md["uid"].(string)
	e.tenant, _ = md["tenant_uid"].(string)
	e.id, _ = root["id"].(string)
	e.meter, _ = root["type"].(string)
	e.record = root
	sealed, _ := root["sealed"].(string)
	e.sealed, err = base64.StdEncoding.Strict().DecodeString(sealed)
	if err != nil || len(e.sealed) == 0 || e.uid == "" || e.kind == "usage" && !strings.HasPrefix(e.id, e.uid+"/") {
		return e, errors.New("the entry is not whole")
	}
	return e, nil
}

// address is the address the entry was sealed at, made from the installation's scope and the log that was asked for, and not from
// what the entry says of them: an entry copied from another log does not open.
func (e logEntry) address(scope string, n entryName) []string {
	tenant := e.tenant
	if tenant == "" {
		tenant = "-"
	}
	id := e.uid
	if e.kind == "usage" {
		id = e.id
	}
	return []string{scope, tenant, entrySealKind, n.project + "/" + n.kind + "/" + n.log + "/" + id}
}

// disagreements names the members of the readable part that the content does not say the same of; a time that the content lacks, or
// says in another form, is one of them. It names members, never values.
func (e logEntry) disagreements(content []byte) []string {
	v, err := audit.ParseJSON(content)
	c, ok := v.(map[string]any)
	if err != nil || !ok {
		return []string{"the content does not read as one"}
	}
	var out []string
	differ := func(name string, a, b any) {
		if a != b {
			out = append(out, name)
		}
	}
	member := func(m map[string]any, path ...string) any {
		for _, p := range path[:len(path)-1] {
			m, _ = m[p].(map[string]any)
		}
		switch x := m[path[len(path)-1]].(type) {
		case string, int64, bool, nil:
			return x
		}
		return "(another kind of value)"
	}
	if e.kind == "usage" {
		differ("id", member(e.record, "id"), member(c, "id"))
		differ("type", member(e.record, "type"), member(c, "type"))
		s, ok := member(c, "time").(string)
		t, terr := time.Parse(time.RFC3339Nano, s)
		if !ok || terr != nil || member(e.record, "time") != t.UnixMilli() {
			out = append(out, "time")
		}
		return out
	}
	for _, path := range [][]string{{"metadata", "uid"}, {"metadata", "tenant_uid"}, {"time"}, {"class_uid"}, {"activity_id"}, {"status_id"}, {"actor", "user", "type_id"}} {
		differ(strings.Join(path, "."), member(e.record, path...), member(c, path...))
	}
	if _, ok := member(c, "time").(int64); !ok && !slices.Contains(out, "time") {
		out = append(out, "time")
	}
	return out
}

func openCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	f, err := parseOpen(args, stderr)
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			_, _ = fmt.Fprintln(stderr, "audit-seal open:", err)
		}
		return 2
	}
	ctx, stop := interruptible(ctx)
	defer stop()
	if err := protect(stop); err != nil {
		_, _ = fmt.Fprintln(stderr, "audit-seal:", err)
		return 1
	}
	if err := open(ctx, f, stdout, stderr); err != nil {
		sayError(stderr, "audit-seal open:", err)
		return 1
	}
	return 0
}

func open(ctx context.Context, f openFlags, stdout, stderr io.Writer) (err error) {
	s, err := readSettings(f.config)
	if err != nil {
		return err
	}
	place, ok := s.Logs[f.entry.project]
	if !ok {
		return fmt.Errorf("the settings name no bucket of the project %s", f.entry.project)
	}
	if err := checkOutput(f, stdout); err != nil {
		return err
	}
	o, err := startOperation(ctx, s, false)
	if err != nil {
		return err
	}
	defer o.close()
	blob, stopBlob, err := blobOf(ctx, place)
	if err != nil {
		return err
	}
	defer stopBlob()
	log, err := openOperatorLog(ctx, s)
	if err != nil {
		return err
	}
	defer log.close()

	// The record first (record 0051): nothing below runs unless it is stored durably.
	if err := log.request(ctx, actionOpen, "Open", map[string]any{
		"reason": f.reason, "ticket": f.ticket, "project": f.entry.project, "kind": f.entry.kind, "log": f.entry.log, "number": f.entry.number,
	}); err != nil {
		return err
	}
	outcome, code, more := outcomeFailed, "open", map[string]any{}
	defer func() {
		if rerr := log.result(ctx, actionOpenResult, "Open", outcome, code, more); rerr != nil {
			err = errors.Join(err, rerr)
		}
	}()
	refusal := func(err error) error {
		var r *refusedError
		if errors.As(err, &r) {
			outcome, code = outcomeRefused, r.code
		}
		return err
	}

	data, err := logReader{blob: blob, prefix: f.entry.kind + "/" + f.entry.log + "/"}.entry(ctx, s.Scope, f.entry)
	if err != nil {
		return refusal(err)
	}
	e, err := parseEntry(data, f.entry.kind)
	if err != nil {
		return refusal(err)
	}
	if recordID.MatchString(e.uid) {
		more["uid"] = e.uid // which record was at this number: the log is not proved, and may be another's by tomorrow
	}
	if e.tenant != "" && !plainName(e.tenant) {
		return errors.New("the entry names no tenant id")
	}
	if o.erased(e.tenant, seal.PurposeEvidence) {
		return refusal(refused("erased", "the keys of the entry's tenant are erased (record 0048): it is not opened"))
	}
	content, err := o.open(ctx, e, e.address(s.Scope, f.entry))
	if err != nil {
		return err
	}
	defer clear(content)
	// The content is open in this process from here on: the record says so, whatever becomes of the output.
	differ := e.disagreements(content)
	outcome, code = outcomeOpened, "output"
	more["agrees"] = len(differ) == 0
	if f.terminal {
		shown := printable(content)
		defer clear(shown)
		if _, err := stdout.Write(shown); err != nil {
			return fmt.Errorf("the terminal: %w", err)
		}
	} else if err := writeNew(f.out, content); err != nil {
		return err
	}
	code = ""
	_, _ = fmt.Fprintln(stderr, "audit-seal open:", notProven)
	if len(differ) > 0 {
		return fmt.Errorf("the content was written, and it does NOT agree with the readable part of the entry: %s", strings.Join(differ, ", "))
	}
	return nil
}

// open opens the sealed content of one entry with a block of this process, which may open it and nothing else.
func (o *operation) open(ctx context.Context, e logEntry, address []string) ([]byte, error) {
	block, err := o.newBlock(ctx, o.items, atoomseal.RulesFunc(func(_ context.Context, r atoomseal.Request) (atoomseal.Decision, error) {
		if r.Op != atoomseal.OpOpen || r.Purpose != seal.PurposeEvidence || r.Scope != e.tenant || o.erased(r.Scope, r.Purpose) {
			return atoomseal.Decision{}, errors.New("audit-seal open opens the one entry and nothing else")
		}
		return atoomseal.Decision{}, nil
	}))
	if err != nil {
		return nil, err
	}
	defer block.Close()
	res, err := block.Open(ctx, connect.NewRequest(&sealv1alpha1.OpenRequest{Items: []*sealv1alpha1.OpenItem{
		{Purpose: seal.PurposeEvidence, Scope: e.tenant, Address: address, Envelope: e.sealed},
	}}))
	if err != nil {
		reason, _ := refusal.Reason(err)
		return nil, fmt.Errorf("the entry does not open (%s): %w", reason, err)
	}
	return res.Msg.GetPlaintexts()[0], nil
}
