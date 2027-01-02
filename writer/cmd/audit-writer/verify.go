// `audit-writer verify` checks a tiled log from a copy of its files (docs/reference/audit-verify.md). The plan is a program
// `audit` with `audit verify`; until it exists, the command is here. The check itself is writer/internal/logverify, which
// shares no code with the writer.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/truvity/audit/writer/internal/logverify"
)

const verifyUsage = `usage: audit-writer verify (--key VERIFIER_KEY | --key-file FILE) [--origin ORIGIN] DIRECTORY

Checks a tiled log from a copy of its files: DIRECTORY holds the objects of one <kind>/<log>/ prefix of the project's
bucket. It opens no record and needs no network, no cloud credentials and no key but the log's public verifier key.
Take that key from somewhere other than the bucket.

Copy a log that is being written in this order: the checkpoint and checkpoints/ first, then tile/. A copy may then hold
later entries than its newest checkpoint; they are not checked, and the output says so.

This is the form that ` + "`audit verify`" + ` has until the program audit exists.

Exit status: 0 the log verifies, 1 it does not or cannot be read, 2 a usage error.
`

// maxKeyFile is far more than a verifier key of a P-256 key takes.
const maxKeyFile = 4096

func runVerify(args []string, stdout, stderr io.Writer) int {
	var key, keyFile, origin string
	fs := flag.NewFlagSet("audit-writer verify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&key, "key", "", "the verifier key of the log: name+hash+key, as a C2SP signed-note verifier key")
	fs.StringVar(&keyFile, "key-file", "", "a file that holds the verifier key")
	fs.StringVar(&origin, "origin", "", "the origin line the checkpoints must name; any when empty")
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, verifyUsage, "\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return exitUsage // the flag set has said why, or printed the help
	}
	fail := func(code int, err error) int {
		_, _ = fmt.Fprintf(stderr, "audit-writer verify: %v\n", err)
		return code
	}
	if fs.NArg() != 1 {
		return fail(exitUsage, errors.New("one argument, the directory of the log, after the flags"))
	}
	if (key == "") == (keyFile == "") {
		return fail(exitUsage, errors.New("name the log key with --key or --key-file"))
	}
	if keyFile != "" {
		b, err := readKeyFile(keyFile)
		if err != nil {
			return fail(exitFailure, fmt.Errorf("--key-file: %w", err))
		}
		key = strings.TrimSpace(string(b))
	}
	vk, err := logverify.ParseKey(key)
	if err != nil {
		return fail(exitUsage, fmt.Errorf("the verifier key: %w", err))
	}
	res, err := logverify.Verify(fs.Arg(0), vk, origin)
	var r *logverify.Refusal
	if errors.As(err, &r) && strings.HasSuffix(r.Reason, ".missing") {
		return fail(exitFailure, fmt.Errorf("%w: the file is not in the copy; copy the log again: checkpoints first, then the tiles", err))
	}
	if err != nil {
		return fail(exitFailure, err)
	}
	later := ""
	if res.Later {
		later = " (the copy holds later entries, which were not checked)"
	}
	_, _ = fmt.Fprintf(stdout, "ok: %s, %d entries, root %s, %d checkpoints%s\n", res.Origin, res.Size, res.RootHash, res.Checkpoints, later)
	return exitOK
}

func readKeyFile(name string) ([]byte, error) {
	f, err := os.Open(name) //nolint:gosec // the person names the file of the key
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, maxKeyFile))
}
