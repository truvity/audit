// Command audit-config checks, signs and verifies audit's configuration documents (records 0015, 0023, 0027 and 0032): the signed
// config format that the writer's loader reads, a JWS in the general JSON serialisation whose protected header is {alg, kid, seq, kind},
// with one ES384 signature for each key.
//
//	audit-config render --kind KIND --in PAYLOAD --seq N [--project NAME --scope NAME]
//	audit-config sign   --kind KIND --in PAYLOAD --seq N --publisher-kms KEY --publisher-kid KID [--cosign-kms KEY --cosign-kid KID]
//	                    --out FILE [--project NAME --scope NAME]
//	audit-config verify --pins FILE --in FILE [--kind KIND] [--in-force FILE] [--project NAME --scope NAME]
//	audit-config version  (also --version)
//
// render checks a payload by the loader's rules of its kind, and by the writer's check of a catalogue, and prints the kind, the seq and
// the SHA-384 of the bytes that sign signs: the payload as it was reviewed, byte for byte. sign makes the same check, then signs with
// the installation's config publisher and, for a kind that the owner co-signs, the owner co-signing key: KMS Sign (ECDSA_SHA_384) over
// the SHA-384 of each signature's signing input, the DER signature converted to r||s. It refuses to write a document that does not
// verify under the keys' own public keys. verify makes the writer's checks of one document: the rules of the pins file, the
// signatures (a co-signer's included), the seq against a document in force, and the payload's rules.
//
// The settings are these flags and nothing else. The AWS region and credentials of KMS come from the AWS SDK's own chain. The exit
// status is 0 on success, 1 on a failure, 2 on a usage error, and 3 when a document or a payload is refused.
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

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: audit-config render|sign|verify|version")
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
	case "sign":
		var f signFlags
		if f, err = parseSign(args[1:], stderr); err == nil {
			err = sign(ctx, f, stdout)
		}
	case "verify":
		var f verifyFlags
		if f, err = parseVerify(args[1:], stderr); err == nil {
			err = verify(f, stdout)
		}
	default:
		_, _ = fmt.Fprintf(stderr, "audit-config: unknown command %q (render, sign, verify or version)\n", args[0])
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

// seqFlag is --seq: a positive integer below 2^53, so that a JSON number holds it exactly in every reader (atoom's policy loader).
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
