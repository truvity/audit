// Command audit-config checks audit's configuration documents (records 0015, 0023 and 0041): the plain document that the writer's
// loader reads, one JSON object with the members `kind`, `seq` and `payload`. It signs nothing: trust in a document is who may write
// its source, and the review of the change in git.
//
//	audit-config render --kind KIND --in PAYLOAD --seq N [--out FILE] [--project NAME --scope NAME] [--previous DOCUMENT]
//	audit-config render --kind KIND --in DOCUMENT --document [--project NAME --scope NAME] [--previous DOCUMENT]
//	audit-config version  (also --version)
//
// render checks a payload by the loader's rules of its kind, and by the writer's check of a catalogue, and prints the kind, the seq and
// the SHA-384 of the payload in compact form. With --out it writes the plain document {kind, seq, payload}, through a rename. With
// --document the input is a plain document: render checks its form (the three members and no other, the kind asked for, the seq) as
// well as its payload, and writes nothing.
//
// The settings are these flags and nothing else. The exit status is 0 on success, 1 on a failure, 2 on a usage error, and 3 when a
// document or a payload is refused.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"syscall"
)

// version is stamped at build time (-ldflags "-X main.version=..."); a build without it reports the module version.
var version = ""

// The exit statuses.
const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 2
	exitRefused = 3
)

// errRefused marks a document or a payload that is refused: exit status 3.
var errRefused = errors.New("refused")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(_ context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: audit-config render|version")
		return exitUsage
	}
	var err error
	switch args[0] {
	case "version", "--version":
		_, _ = fmt.Fprintln(stdout, versionString())
		return exitOK
	case "render":
		var f renderFlags
		if f, err = parseRender(args[1:], stderr); err == nil {
			err = render(f, stdout)
		}
	default:
		_, _ = fmt.Fprintf(stderr, "audit-config: unknown command %q (render or version)\n", args[0])
		return exitUsage
	}
	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, flag.ErrHelp):
		return exitUsage
	case errors.Is(err, errUsage):
		_, _ = fmt.Fprintf(stderr, "audit-config %s: %v\n", args[0], err)
		return exitUsage
	case errors.Is(err, errRefused):
		_, _ = fmt.Fprintf(stderr, "audit-config %s: %v\n", args[0], err)
		return exitRefused
	default:
		_, _ = fmt.Fprintf(stderr, "audit-config %s: %v\n", args[0], err)
		return exitFailure
	}
}

func versionString() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}
	return "(devel)"
}

// errUsage marks a usage error: exit status 2.
var errUsage = errors.New("usage")

func usage(format string, a ...any) error {
	return fmt.Errorf("%w: %s", errUsage, fmt.Sprintf(format, a...))
}

// seqFlag is --seq: a positive integer below 2^53, so that a JSON number holds it exactly in every reader.
type seqFlag struct{ n *uint64 }

func (f seqFlag) String() string {
	if f.n == nil || *f.n == 0 {
		return ""
	}
	return strconv.FormatUint(*f.n, 10)
}

func (f seqFlag) Set(s string) error {
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil || n < 1 || n >= seqLimit {
		return errors.New("must be a positive integer below 2^53")
	}
	*f.n = n
	return nil
}

// seqLimit: a seq is below 2^53.
const seqLimit = 1 << 53

// newFlagSet is a flag set that reports its own errors and the usage to stderr.
func newFlagSet(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("audit-config "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

// parse parses args and refuses a positional argument.
func parse(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	if fs.NArg() > 0 {
		return usage("unexpected argument %q", fs.Arg(0))
	}
	return nil
}
