package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/truvity/atoom/blob/s3"

	"github.com/truvity/audit/writer/internal/writerd"
)

func runArgs(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(context.Background(), args, &out, &errb)
	return code, out.String() + errb.String()
}

// base is a set of flags that parses: every switch on its socket or directory side, over a directory of the writer's two documents
// signed by a publisher that the pins name.
func base(t *testing.T) []string {
	t.Helper()
	d := newDocs(t)
	d.put(t, "AuditLog", auditLogItem(), 1)
	d.put(t, "AuditCatalogue", catalogueItem(), 1)
	d.putMeters(t, nil, 1)
	return d.flags(t)
}

// without drops a flag and its value.
func without(args []string, name string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		if args[i] == name {
			i++
			continue
		}
		out = append(out, args[i])
	}
	return out
}

func TestVersionAndUnknownCommands(t *testing.T) {
	if code, out := runArgs(t, "version"); code != exitOK || strings.TrimSpace(out) == "" {
		t.Fatalf("version: exit %d, %q", code, out)
	}
	if code, _ := runArgs(t); code != exitUsage {
		t.Fatalf("no command: exit %d", code)
	}
	if code, _ := runArgs(t, "start"); code != exitUsage {
		t.Fatalf("an unknown command: exit %d", code)
	}
}

// Every switch of record 0020 is exactly one, and the start-up settings it names are required.
func TestTheFlagsAreRefusedUnlessEverySwitchIsExactlyOne(t *testing.T) {
	b := base(t)
	if _, err := parse("serve", b, &bytes.Buffer{}); err != nil {
		t.Fatalf("the base flags: %v", err)
	}
	for name, args := range map[string][]string{
		"no project":                     without(b, "--project"),
		"no scope":                       without(b, "--scope"),
		"no seal socket":                 without(b, "--seal-socket"),
		"no publisher pins":              without(b, "--publisher-pins"),
		"no transport":                   without(b, "--transport-socket"),
		"two transports":                 append(b, "--transport-nats", "nats://example.test", "--nats-stream", "s", "--nats-consumer", "c"),
		"nats without its stream":        append(without(b, "--transport-socket"), "--transport-nats", "nats://example.test", "--nats-consumer", "c"),
		"nats without its consumer":      append(without(b, "--transport-socket"), "--transport-nats", "nats://example.test", "--nats-stream", "s"),
		"a nats flag without nats":       append(b, "--nats-stream", "s"),
		"creds and a token":              append(without(b, "--transport-socket"), "--transport-nats", "nats://example.test", "--nats-stream", "s", "--nats-consumer", "c", "--nats-creds", "a", "--nats-token-file", "b"),
		"no blob":                        without(b, "--blob-socket"),
		"two blobs":                      append(b, "--blob-s3", "example"),
		"an s3 flag without s3":          append(b, "--blob-s3-prefix", "logs/"),
		"no source":                      without(b, "--config-dir"),
		"two sources":                    append(b, "--source-appconfig", "app/env"),
		"an appconfig that is not A/E":   append(without(b, "--config-dir"), "--source-appconfig", "app"),
		"an appconfig of three parts":    append(without(b, "--config-dir"), "--source-appconfig", "a/b/c"),
		"an argument after the flags":    append(b, "extra"),
		"a flag the writer does not own": append(b, "--boundary", "dev"),
	} {
		t.Run(name, func(t *testing.T) {
			if code, out := runArgs(t, append([]string{"check"}, args...)...); code != exitUsage {
				t.Fatalf("exit %d, want %d: %s", code, exitUsage, out)
			}
		})
	}
	nats := append(without(b, "--transport-socket"), "--transport-nats", "nats://example.test", "--nats-stream", "s", "--nats-consumer", "c", "--nats-creds", "a", "--nats-ca", "ca.pem")
	if _, err := parse("serve", nats, &bytes.Buffer{}); err != nil {
		t.Fatalf("the NATS switch: %v", err)
	}
	f, err := parse("serve", append(without(b, "--config-dir"), "--source-appconfig", "audit/dev"), &bytes.Buffer{})
	if err != nil || f.appConfigApp != "audit" || f.appConfigEnv != "dev" {
		t.Fatalf("the AppConfig switch: %+v, %v", f, err)
	}
	if f, err := parse("serve", without(b, "--instance"), &bytes.Buffer{}); err != nil || f.instance == "" {
		t.Fatalf("the instance defaults to the host name: %+v, %v", f, err)
	}
}

// The in-process blob/s3 is built with the writer's two pointers declared, and a prefix that is not path segments is a usage error.
func TestTheS3BlobDeclaresTheWritersPointers(t *testing.T) {
	b := base(t)
	f, err := parse("serve", append(without(b, "--blob-socket"), "--blob-s3", "example", "--blob-s3-prefix", "logs/"), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	old := newS3Client
	newS3Client = func(context.Context, bool) (s3.API, error) { return noS3{}, nil }
	t.Cleanup(func() { newS3Client = old })
	h := &host{}
	defer h.close()
	blob, err := h.blob(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	svc, ok := blob.(*s3.Service)
	if !ok || strings.Join(svc.Pointers(), ",") != "checkpoint,writer-state" {
		t.Fatalf("the in-process blob is %T with the pointers %v", blob, svc)
	}
	f.blobS3Prefix = "no-slash"
	if _, err := h.blob(context.Background(), f); !errors.Is(err, errUsage) {
		t.Fatalf("a prefix that is not path segments: %v", err)
	}
}

// A consumer whose ack wait is 30 seconds or less is refused at the start; the 60 seconds of a deployment are taken (record 0026).
//
// verifies: REQ-AUDIT-224
func TestAnAckWaitOfTheBatchBoundOrLessIsRefused(t *testing.T) {
	for _, d := range []time.Duration{0, time.Second, writerd.DefaultBatchWindow, 30 * time.Second} {
		if checkAckWait(d) == nil {
			t.Errorf("an ack wait of %s was taken", d)
		}
	}
	for _, d := range []time.Duration{30*time.Second + time.Millisecond, 60 * time.Second} {
		if err := checkAckWait(d); err != nil {
			t.Errorf("an ack wait of %s: %v", d, err)
		}
	}
}
