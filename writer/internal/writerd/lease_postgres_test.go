package writerd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/truvity/atoom/common/call"
	"github.com/truvity/atoom/socket"
	storev1alpha1 "github.com/truvity/atoom/store/gen/atoom/store/v1alpha1"
	"github.com/truvity/atoom/store/gen/atoom/store/v1alpha1/storev1alpha1connect"
	storepg "github.com/truvity/atoom/store/postgres"
)

// The lease over atoom's store/postgres against a real PostgreSQL: the store a product keeps its lease in, in its own database (record
// 0037). The tests run when ATOOM_POSTGRES_DSN, the variable of atoom's own PostgreSQL tests, holds a connection string; each makes the
// store's tables in a schema of its own and drops it at the end. Without the variable they skip and say so, and ATOOM_REQUIRE_POSTGRES=1
// turns the skip into a failure (CI sets both where it runs a PostgreSQL). atoom's conformance kit of the store port, which holds the
// driver to the whole contract, is a Rust program that atoom runs against this driver; these tests hold it to what the lease asks.

var pgSchemaSeq atomic.Int64

// postgresStore is a store/postgres driver linked in the process, on tables of its own in the PostgreSQL of ATOOM_POSTGRES_DSN, or a
// skip.
func postgresStore(t *testing.T) Store {
	t.Helper()
	dsn := os.Getenv("ATOOM_POSTGRES_DSN")
	if dsn == "" {
		if os.Getenv("ATOOM_REQUIRE_POSTGRES") != "" {
			t.Fatal("ATOOM_POSTGRES_DSN is not set and the run is required to use PostgreSQL")
		}
		t.Skip("SKIP: ATOOM_POSTGRES_DSN is not set: the lease's PostgreSQL tests need a PostgreSQL")
	}
	ctx := context.Background()
	pool, err := storepg.Open(ctx, storepg.Settings{DSN: dsn})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	schema := fmt.Sprintf("audit_lease_test_%d_%d", os.Getpid(), pgSchemaSeq.Add(1))
	if err := storepg.EnsureSchema(ctx, pool, schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DROP SCHEMA IF EXISTS "`+schema+`" CASCADE`) })
	svc, err := storepg.New(storepg.Options{Pool: pool, Schema: schema})
	if err != nil {
		t.Fatal(err)
	}
	hc, stop := socket.InProcess(svc.Handler())
	t.Cleanup(stop)
	return storev1alpha1connect.NewItemServiceClient(hc, "http://store", call.ClientOptions()...)
}

// The lease's operations hold on PostgreSQL: the store is taken as strict, the first holder creates the item at version 1, a create
// over it and a renewal at a version that is gone are refused by the version guard, and a standby takes the lease over only when the
// version has not moved for the lease and the margin on its own clock, by a conditional write whose version is its epoch.
//
// verifies: REQ-AUDIT-231
func TestTheLeaseHoldsOnPostgreSQL(t *testing.T) {
	ctx := context.Background()
	st := postgresStore(t)
	cfg := Lease{Store: st, Duration: time.Minute, Renew: 10 * time.Second, Skew: time.Second}
	replica := func(name string, c *manualClock) *lease {
		t.Helper()
		l, err := newLease(&cfg, testScope, testProject, name, time.Now, c.mono, c.sleep)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	key := []byte(LeaseKey(testScope, testProject))
	at := func(v uint64) *storev1alpha1.Condition {
		return &storev1alpha1.Condition{Key: key, Expect: &storev1alpha1.Condition_Version{Version: v}}
	}
	holder := func() (string, uint64) {
		t.Helper()
		res, err := st.Get(ctx, connect.NewRequest(&storev1alpha1.ItemGetRequest{Key: key, Linearizable: true}))
		if err != nil {
			t.Fatal(err)
		}
		var v leaseValue
		if err := json.Unmarshal(res.Msg.GetItem().GetValue(), &v); err != nil {
			t.Fatal(err)
		}
		return v.Owner, res.Msg.GetItem().GetVersion()
	}

	a := replica("replica-a", newManualClock())
	if err := a.strict(ctx); err != nil {
		t.Fatalf("the PostgreSQL store is not taken as strict: %v", err)
	}
	if epoch, err := a.acquire(ctx); err != nil || epoch != 1 {
		t.Fatalf("A's epoch = %d, %v; want 1, the version that created the item", epoch, err)
	}
	if _, _, err := a.write(ctx, &storev1alpha1.Condition{Key: key, Expect: &storev1alpha1.Condition_Absent{Absent: true}}); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("a create over the lease = %v, want aborted", err)
	}
	if v, _, err := a.write(ctx, at(1)); err != nil || v != 2 {
		t.Fatalf("A's renewal = %d, %v; want version 2", v, err)
	}

	// B sees version 2 and waits as a standby. One step short of the lease and the margin on its clock it still waits; at the step
	// that reaches them it takes the lease over.
	bclk := newManualClock()
	b := replica("replica-b", bclk)
	type took struct {
		epoch uint64
		err   error
	}
	done := make(chan took, 1)
	bctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		epoch, err := b.acquire(bctx)
		done <- took{epoch, err}
	}()
	wait(t, "B to wait as a standby", func() bool { return bclk.seen() > 0 })
	n := bclk.seen()
	bclk.advance(cfg.Duration + cfg.Skew - time.Second)
	// Two ticks: B saw the move, then began a new wait instead of a takeover.
	wait(t, "B to wait again", func() bool { return bclk.seen() >= n+2 })
	select {
	case r := <-done:
		t.Fatalf("B took the lease before the lease and the margin had passed: %+v", r)
	default:
	}
	if owner, v := holder(); !strings.HasPrefix(owner, "replica-a-") || v != 2 {
		t.Fatalf("the lease is %s at version %d, want A's at 2", owner, v)
	}
	bclk.advance(time.Second)
	var r took
	select {
	case r = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("B did not take the lease over")
	}
	if r.err != nil || r.epoch != 3 {
		t.Fatalf("B's epoch = %d, %v; want 3, the version of its conditional write", r.epoch, r.err)
	}
	if owner, v := holder(); !strings.HasPrefix(owner, "replica-b-") || v != 3 {
		t.Fatalf("the lease is %s at version %d, want B's at 3", owner, v)
	}

	// A's next renewal, at the version it last wrote, is refused: A learns that another replica wrote the lease.
	if _, _, err := a.write(ctx, at(2)); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("A's renewal after the takeover = %v, want aborted", err)
	}
}

// The fence on PostgreSQL: A writes under epoch 1, B takes the lease over and writes under epoch 2, and A's next batch, its start and
// a writer without a lease are refused, as in TestAStaleWriterFailsAtItsFirstWriteAndSaysWhy.
//
// verifies: REQ-AUDIT-235
func TestAStaleWriterFailsOnPostgreSQL(t *testing.T) {
	staleWriterFails(t, postgresStore(t))
}

// The fence where the state is put, on PostgreSQL, as in TestALostPutOfTheStateNamesTheNewerEpoch.
//
// verifies: REQ-AUDIT-235, REQ-AUDIT-254
func TestALostPutOfTheStateNamesTheNewerEpochOnPostgreSQL(t *testing.T) {
	lostPutNamesTheNewerEpoch(t, postgresStore(t))
}
