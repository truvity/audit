package main

import (
	"bytes"
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	storedyn "github.com/truvity/atoom/store/dynamodb"
	storev1alpha1 "github.com/truvity/atoom/store/gen/atoom/store/v1alpha1"

	"github.com/truvity/audit/writer/internal/writerd"
)

// The lease is optional: without --lease-store the writer writes alone; with it, the store is named once and the figures of the lease
// are checked as the writer checks them (record 0020).
//
// verifies: REQ-AUDIT-232
func TestTheLeaseFlagsAreRefusedUnlessTheyHold(t *testing.T) {
	b := base(t)
	f, err := parse("serve", b, &bytes.Buffer{})
	if err != nil || f.leaseStore != "" {
		t.Fatalf("without --lease-store: %+v, %v", f, err)
	}
	sock := []string{"--lease-store", "socket", "--lease-store-socket", "/run/store.sock"}
	f, err = parse("serve", append(b, sock...), &bytes.Buffer{})
	if err != nil || f.leaseDuration != writerd.DefaultLeaseDuration || f.leaseRenew != writerd.DefaultLeaseRenew || f.leaseSkew != writerd.DefaultLeaseSkew {
		t.Fatalf("the defaults of a lease: %+v, %v", f, err)
	}
	if _, err := parse("serve", append(append(b, sock...), "--lease-duration", "90s", "--lease-renew", "30s", "--lease-skew", "1ms"), &bytes.Buffer{}); err != nil {
		t.Fatalf("a renewal of a third of the lease: %v", err)
	}
	if _, err := parse("serve", append(b, "--lease-store", "dynamodb", "--lease-dynamodb-table", "example-lease"), &bytes.Buffer{}); err != nil {
		t.Fatalf("the dynamodb store: %v", err)
	}
	for name, args := range map[string][]string{
		"a table without a store":         append(b, "--lease-dynamodb-table", "example-lease"),
		"a socket without a store":        append(b, "--lease-store-socket", "/run/store.sock"),
		"figures without a store":         append(b, "--lease-renew", "5s"),
		"dynamodb without its table":      append(b, "--lease-store", "dynamodb"),
		"dynamodb with a socket":          append(b, "--lease-store", "dynamodb", "--lease-dynamodb-table", "example-lease", "--lease-store-socket", "/run/store.sock"),
		"a socket store without a socket": append(b, "--lease-store", "socket"),
		"a socket store with a table":     append(append(b, sock...), "--lease-dynamodb-table", "example-lease"),
		"an unknown store":                append(b, "--lease-store", "memory"),
		"renewal over a third":            append(append(b, sock...), "--lease-renew", "11s"),
		"renewal of the whole lease":      append(append(b, sock...), "--lease-duration", "10s", "--lease-renew", "10s"),
		"no lease":                        append(append(b, sock...), "--lease-duration", "0s"),
		"a negative margin":               append(append(b, sock...), "--lease-skew", "-1s"),
		"a margin of zero":                append(append(b, sock...), "--lease-skew", "0s"),
	} {
		t.Run(name, func(t *testing.T) {
			if code, out := runArgs(t, append([]string{"check"}, args...)...); code != exitUsage {
				t.Fatalf("exit %d, want %d: %s", code, exitUsage, out)
			}
		})
	}
}

// stubDynamoDB is a DynamoDB client that the tests never let reach AWS: every call fails.
type stubDynamoDB struct{ storedyn.API }

// --lease-store dynamodb links store/dynamodb in the process, which declares strict durability, with the figures of the flags. Building
// it calls nothing of DynamoDB.
//
// verifies: REQ-AUDIT-231
func TestTheDynamoDBLeaseStoreIsLinked(t *testing.T) {
	old := newDynamoDB
	newDynamoDB = func(context.Context) (storedyn.API, error) { return stubDynamoDB{}, nil }
	t.Cleanup(func() { newDynamoDB = old })
	f, err := parse("serve", append(base(t), "--lease-store", "dynamodb", "--lease-dynamodb-table", "example-lease", "--lease-duration", "45s"), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	h := &host{}
	defer h.close()
	l, err := h.lease(context.Background(), f)
	if err != nil || l == nil {
		t.Fatalf("the lease: %+v, %v", l, err)
	}
	if l.Duration != 45*time.Second || l.Renew != writerd.DefaultLeaseRenew || l.Skew != writerd.DefaultLeaseSkew {
		t.Fatalf("the figures: %+v", l)
	}
	res, err := l.Store.Capabilities(context.Background(), connect.NewRequest(&storev1alpha1.CapabilitiesRequest{}))
	if err != nil || res.Msg.GetStore() != "dynamodb" || res.Msg.GetDurability() != storev1alpha1.Durability_DURABILITY_STRICT {
		t.Fatalf("the linked store: %v, %v", res, err)
	}
	f.leaseStore = ""
	if l, err := h.lease(context.Background(), f); err != nil || l != nil {
		t.Fatalf("without --lease-store: %+v, %v", l, err)
	}
}
