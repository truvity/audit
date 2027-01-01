package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"

	transportv1alpha1 "atoom.id/transport/gen/atoom/transport/v1alpha1"

	"github.com/truvity/audit/writer/internal/writerd"
)

// audit-writer try judges deliveries by the checks of the writer and keeps nothing, so that a product tests in its own CI, in
// any language, that its messages would pass. It reads the configuration documents from a directory and the deliveries from a
// file or standard input. It has its own flags: none of them names a bucket, a key service, a lease store or a queue, and it
// builds none.

const (
	// exitUnloaded is the exit status of try when the documents do not load, as check answers a writer that could not start.
	exitUnloaded = exitRefused

	// maxLine is the longest line try reads. The largest message an emitter can make is an envelope of one record and 64 usage
	// events of 16 KiB each, about 1.4 MiB in base64; a longer line is not judged.
	maxLine = 4 << 20

	// nothingStored is said with every answer and with the summary.
	nothingStored = "checked, nothing was stored"

	wouldPass   = "would be accepted"
	wouldRefuse = "would be refused"
	unreadable  = "unreadable line"

	outputText = "text"
	outputJSON = "json"
)

// notChecked is what a trial cannot know.
var notChecked = []string{"repeats", "the sealing", "the queue", "the settings of the deployed driver"}

// erasedNotChecked is not checked either when the directory holds no AuditErasure document.
const erasedNotChecked = "erased tenants"

type tryFlags struct {
	project, scope, configDir string
	workloadEmitters          []string
	input, output             string
}

// tryAnswer is the answer for one line, in the JSON form. Stored is always false and always written.
type tryAnswer struct {
	Line   int    `json:"line"`
	Answer string `json:"answer"`
	Reason string `json:"reason,omitempty"`
	Path   string `json:"path,omitempty"`
	Error  string `json:"error,omitempty"`
	Note   string `json:"note"`
	Stored bool   `json:"stored"`
}

// trySummary ends a run, in the JSON form.
type trySummary struct {
	Summary    bool     `json:"summary"`
	Result     string   `json:"result"`
	Failures   []string `json:"failures,omitempty"`
	Passed     int      `json:"would_be_accepted"`
	Refused    int      `json:"would_be_refused"`
	Unreadable int      `json:"unreadable"`
	NotChecked []string `json:"not_checked"`
	Note       string   `json:"note"`
	Stored     bool     `json:"stored"`
}

func parseTry(args []string, stderr io.Writer) (tryFlags, error) {
	var f tryFlags
	fs := flag.NewFlagSet("audit-writer try", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&f.project, "project", "", "the project of the writer whose rules judge (required); its AuditLog must name it")
	fs.StringVar(&f.scope, "scope", "", "the scope of that writer (required); its AuditLog must name it")
	fs.StringVar(&f.configDir, "config-dir", "", "the directory of the plain configuration documents, <kind>.json (required)")
	fs.Func("workload-emitters", "the writer's --workload-emitters: comma separated <component>@<scope>; none by default", func(v string) error {
		for e := range strings.SplitSeq(v, ",") {
			f.workloadEmitters = append(f.workloadEmitters, strings.TrimSpace(e))
		}
		return nil
	})
	fs.StringVar(&f.input, "input", "-", "the file of the deliveries, one in JSON per line; - is standard input")
	fs.StringVar(&f.output, "output", outputText, "the form of the answers: text, or json (one object per line)")
	if err := fs.Parse(args); err != nil {
		return tryFlags{}, err
	}
	switch {
	case fs.NArg() != 0:
		return tryFlags{}, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	case f.project == "" || f.scope == "" || f.configDir == "":
		return tryFlags{}, errors.New("required: --project, --scope, --config-dir")
	case f.input == "":
		return tryFlags{}, errors.New("--input is a file, or - for standard input")
	case f.output != outputText && f.output != outputJSON:
		return tryFlags{}, errors.New("--output is text or json")
	}
	return f, nil
}

// report writes the answers and counts them.
type report struct {
	out                         io.Writer
	json                        bool
	passed, refused, unreadable int
	// erasedChecked says that the run has the AuditErasure document.
	erasedChecked bool
}

func (r *report) object(v any) {
	b, err := json.Marshal(v)
	if err == nil {
		_, _ = fmt.Fprintf(r.out, "%s\n", b)
	}
}

func (r *report) answer(a tryAnswer) {
	a.Note = nothingStored
	switch a.Answer {
	case wouldPass:
		r.passed++
	case wouldRefuse:
		r.refused++
	default:
		r.unreadable++
	}
	if r.json {
		r.object(a)
		return
	}
	said := a.Answer
	switch {
	case a.Reason != "":
		said += ": reason " + a.Reason + ", path " + a.Path
	case a.Error != "":
		said += ": " + a.Error
	}
	_, _ = fmt.Fprintf(r.out, "line %d: %s (%s)\n", a.Line, said, nothingStored)
}

// summary writes the end of a run; failures is empty when the run passed.
func (r *report) summary(failures []string) {
	notChecked := slices.Clone(notChecked)
	if !r.erasedChecked {
		notChecked = append(notChecked, erasedNotChecked)
	}
	s := trySummary{Summary: true, Result: "passed", Failures: failures, Passed: r.passed, Refused: r.refused,
		Unreadable: r.unreadable, NotChecked: notChecked, Note: nothingStored}
	if len(failures) > 0 {
		s.Result = "failed"
	}
	if r.json {
		r.object(s)
		return
	}
	_, _ = fmt.Fprintf(r.out, "summary: %d would be accepted, %d would be refused, %d unreadable (%s)\n", s.Passed, s.Refused, s.Unreadable, nothingStored)
	_, _ = fmt.Fprintf(r.out, "not checked: %s\n", strings.Join(notChecked, ", "))
	said := s.Result
	if len(failures) > 0 {
		said += ": " + strings.Join(failures, "; ")
	}
	_, _ = fmt.Fprintf(r.out, "result: %s (%s)\n", said, nothingStored)
}

// runTry is the try command. The exit status is 0 only when at least one delivery was read and every line would pass.
func runTry(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	f, err := parseTry(args, stderr)
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			_, _ = fmt.Fprintf(stderr, "audit-writer try: %v\n", err)
		}
		return exitUsage
	}
	r := &report{out: stdout, json: f.output == outputJSON}

	// The documents are read by the code of serve and check, with the directory as their only source.
	h := &host{}
	defer h.close()
	var trial *writerd.Trial
	docs, err := h.openDocuments(ctx, flags{project: f.project, scope: f.scope, configDir: f.configDir})
	if err != nil {
		r.summary([]string{"the configuration documents did not load: " + err.Error()})
		return exitUnloaded
	}
	erased, given, err := h.openErased(ctx, flags{scope: f.scope, configDir: f.configDir})
	if err != nil {
		r.summary([]string{"the configuration documents did not load: " + err.Error()})
		return exitUnloaded
	}
	r.erasedChecked = given
	trial, err = writerd.NewTrial(ctx, writerd.TrialConfig{Project: f.project, Scope: f.scope, WorkloadEmitters: f.workloadEmitters,
		Documents: docs, ErasedTenants: erased})
	if err != nil {
		// A document that the loader takes and the writer does not, or a workload emitter of another form or scope.
		r.summary([]string{"a writer would not start on these settings: " + err.Error()})
		return exitUnloaded
	}

	in := stdin
	if f.input != "-" {
		file, err := os.Open(f.input)
		if err != nil {
			r.summary([]string{"the input could not be opened: " + err.Error()})
			return exitFailure
		}
		defer func() { _ = file.Close() }()
		in = file
	}
	var failures []string
	br := bufio.NewReader(in)
	for n := 1; ; n++ {
		line, long, err := readLine(br, maxLine)
		switch {
		case long:
			r.answer(tryAnswer{Line: n, Answer: unreadable, Error: fmt.Sprintf("longer than %d bytes", maxLine)})
		case len(bytes.TrimSpace(line)) > 0:
			r.answer(judgeLine(trial, n, line))
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			failures = append(failures, "the input could not be read to its end")
			break
		}
	}
	if r.refused > 0 {
		failures = append(failures, fmt.Sprintf("refusals: %d", r.refused))
	}
	if r.unreadable > 0 {
		failures = append(failures, fmt.Sprintf("unreadable lines: %d", r.unreadable))
	}
	if r.passed+r.refused+r.unreadable == 0 {
		failures = append(failures, "the input is empty: no delivery was read")
	}
	r.summary(failures)
	if len(failures) > 0 {
		return exitFailure
	}
	return exitOK
}

// judgeLine reads one line as a delivery of the transport's contract in JSON, and judges it. No error of the parser is
// repeated: it may quote the line.
func judgeLine(trial *writerd.Trial, n int, line []byte) tryAnswer {
	var d transportv1alpha1.Delivery
	if err := protojson.Unmarshal(line, &d); err != nil {
		return tryAnswer{Line: n, Answer: unreadable, Error: "not a Delivery of the transport contract in JSON"}
	}
	m := d.GetMessage()
	if m == nil {
		return tryAnswer{Line: n, Answer: unreadable, Error: "the delivery holds no message"}
	}
	v, err := trial.Judge(m.GetId(), d.GetEmitter(), m.GetPayload())
	switch {
	case err != nil:
		return tryAnswer{Line: n, Answer: unreadable, Error: err.Error()}
	case v.Refused():
		return tryAnswer{Line: n, Answer: wouldRefuse, Reason: v.Reason, Path: v.Path}
	}
	return tryAnswer{Line: n, Answer: wouldPass}
}

// readLine reads the next line. A line longer than limit is read to its end and dropped, and long says so, so that the memory
// is bounded and the lines after it are still judged. err is io.EOF with the last line.
func readLine(r *bufio.Reader, limit int) (line []byte, long bool, err error) {
	for {
		part, err := r.ReadSlice('\n')
		if !long {
			if len(line)+len(bytes.TrimSuffix(part, []byte("\n"))) > limit {
				line, long = nil, true
			} else {
				line = append(line, part...)
			}
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, long, err
		}
	}
}
