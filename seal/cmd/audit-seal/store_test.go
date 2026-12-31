package main

import (
	"bytes"
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"

	atoomseal "atoom.id/blocks/seal"
	"atoom.id/common/refusal"
	atoomsocket "atoom.id/socket"
	storev1alpha1 "atoom.id/store/gen/atoom/store/v1alpha1"
	"atoom.id/store/gen/atoom/store/v1alpha1/storev1alpha1connect"
)

// testStore is a stand-in of the store port for the tests: items in a map, with the conditions (absent, version), the key order and the
// paging of the contract, and no expiry or change log, which the block does not use. atoom ships no Go store driver that keeps items in
// memory (store/memory is Rust), so the tests serve this one on a socket, as audit-seal reaches a driver beside it. It declares the
// durability the test gives it; capabilities false makes Capabilities answer unimplemented, as a driver from before the call.
type testStore struct {
	storev1alpha1connect.UnimplementedItemServiceHandler
	durability   storev1alpha1.Durability
	capabilities bool

	mu    sync.Mutex
	items map[string]*storev1alpha1.DriverItem
}

func newTestStore(d storev1alpha1.Durability) *testStore {
	return &testStore{durability: d, capabilities: true, items: map[string]*storev1alpha1.DriverItem{}}
}

func (s *testStore) Capabilities(context.Context, *connect.Request[storev1alpha1.CapabilitiesRequest]) (*connect.Response[storev1alpha1.CapabilitiesResponse], error) {
	if !s.capabilities {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("no capabilities"))
	}
	name := "test-strict"
	if s.durability != storev1alpha1.Durability_DURABILITY_STRICT {
		name = "test-other"
	}
	return connect.NewResponse(&storev1alpha1.CapabilitiesResponse{Store: name, Durability: s.durability}), nil
}

func (s *testStore) Get(_ context.Context, req *connect.Request[storev1alpha1.ItemGetRequest]) (*connect.Response[storev1alpha1.ItemGetResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[string(req.Msg.GetKey())]
	if !ok {
		return nil, refusal.New(connect.CodeNotFound, "absent", "key")
	}
	return connect.NewResponse(&storev1alpha1.ItemGetResponse{Item: it}), nil
}

func (s *testStore) Query(_ context.Context, req *connect.Request[storev1alpha1.QueryRequest]) (*connect.Response[storev1alpha1.QueryResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keys []string
	for k := range s.items {
		if strings.HasPrefix(k, string(req.Msg.GetPrefix())) && k > string(req.Msg.GetPageToken()) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	size := int(req.Msg.GetPageSize())
	if size <= 0 || size > 500 {
		size = 100
	}
	out := &storev1alpha1.QueryResponse{}
	for i, k := range keys {
		if i == size {
			out.NextPageToken = []byte(keys[i-1])
			break
		}
		out.Items = append(out.Items, s.items[k])
	}
	return connect.NewResponse(out), nil
}

func (s *testStore) Transact(_ context.Context, req *connect.Request[storev1alpha1.TransactRequest]) (*connect.Response[storev1alpha1.TransactResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range req.Msg.GetConditions() {
		it, exists := s.items[string(c.GetKey())]
		switch e := c.GetExpect().(type) {
		case *storev1alpha1.Condition_Absent:
			if exists {
				return nil, refusal.New(connect.CodeAborted, "version", "conditions[0]")
			}
		case *storev1alpha1.Condition_Version:
			if !exists || it.GetVersion() != e.Version {
				return nil, refusal.New(connect.CodeAborted, "version", "conditions[0]")
			}
		default:
			return nil, refusal.New(connect.CodeInvalidArgument, "batch", "conditions[0]")
		}
	}
	for _, d := range req.Msg.GetDeletes() {
		delete(s.items, string(d.GetKey()))
	}
	out := &storev1alpha1.TransactResponse{}
	for _, p := range req.Msg.GetPuts() {
		v := uint64(1)
		if old, ok := s.items[string(p.GetKey())]; ok {
			v = old.GetVersion() + 1
		}
		it := &storev1alpha1.DriverItem{Key: bytes.Clone(p.GetKey()), Version: v, Value: bytes.Clone(p.GetValue())}
		s.items[string(p.GetKey())] = it
		out.Items = append(out.Items, it)
	}
	return connect.NewResponse(out), nil
}

// count is the number of items under a prefix.
func (s *testStore) count(prefix string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for k := range s.items {
		if strings.HasPrefix(k, prefix) {
			n++
		}
	}
	return n
}

// serveStore serves s on a UNIX socket at path until the test ends.
func serveStore(t *testing.T, s *testStore, path string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done, exited := make(chan error, 1), make(chan error, 1)
	p, h := storev1alpha1connect.NewItemServiceHandler(s)
	go func() {
		err := atoomsocket.Serve(ctx, atoomsocket.Config{Socket: path}, p, h)
		done <- err
		exited <- err
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("the test store: %v", err)
		}
	})
	waitSocket(t, path, exited)
}

// TestTheDomainOfTheEnvelopes: audit-seal takes atoom's default domain, and a log that exists depends on it: every sealed entry is bound to
// it (docs/reference/record-format.md). A release of atoom that changes the default must not pass here unseen.
func TestTheDomainOfTheEnvelopes(t *testing.T) {
	if atoomseal.DefaultSealDomain != "atoom-seal-v1" {
		t.Fatalf("atoom's default seal domain is %q now: audit-seal must name the old one", atoomseal.DefaultSealDomain)
	}
}
