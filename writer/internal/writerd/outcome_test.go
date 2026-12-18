package writerd

import (
	"context"
	"errors"
	"math"
	"os"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"

	blobv1alpha1 "github.com/truvity/atoom/blob/gen/atoom/blob/v1alpha1"
	"github.com/truvity/atoom/blob/s3"
	"github.com/truvity/atoom/common/refusal"
)

// The blob driver of atoom 0.21.0 makes one attempt at a conditional write, and reports any failure but S3's own refusal of the
// condition as unavailable / engine: the write may or may not have been made. The tests below hold the writer to reading the object
// back before it decides what became of such a write.

// engineDown is the answer of a driver that could not say what became of a write.
func engineDown() error { return refusal.New(connect.CodeUnavailable, "engine", "") }

// answerLost makes a write and then answers unavailable / engine, as the driver does when S3 made the write and the answer was lost.
type answerLost struct {
	Blob
	lose func(op, path string) bool

	mu   sync.Mutex
	lost int
}

func (b *answerLost) answerLost(op, path string) bool {
	if b.lose == nil || !b.lose(op, path) {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lost++
	return true
}

func (b *answerLost) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lost
}

func (b *answerLost) Create(ctx context.Context, r *connect.Request[blobv1alpha1.CreateRequest]) (*connect.Response[blobv1alpha1.CreateResponse], error) {
	res, err := b.Blob.Create(ctx, r)
	if err == nil && b.answerLost("create", r.Msg.GetPath()) {
		return nil, engineDown()
	}
	return res, err
}

func (b *answerLost) Put(ctx context.Context, r *connect.Request[blobv1alpha1.PutRequest]) (*connect.Response[blobv1alpha1.PutResponse], error) {
	res, err := b.Blob.Put(ctx, r)
	if err == nil && b.answerLost("put", r.Msg.GetPath()) {
		return nil, engineDown()
	}
	return res, err
}

// firstOf loses the answer of the first write that match picks, and of no other.
func firstOf(match func(op, path string) bool) func(op, path string) bool {
	var once sync.Once
	return func(op, path string) bool {
		hit := false
		if match(op, path) {
			once.Do(func() { hit = true })
		}
		return hit
	}
}

// bucketGone is a driver whose bucket is missing: every call is unavailable / engine, as blob/s3 answers (0.21.0), and none is
// absent.
type bucketGone struct{}

func (bucketGone) Create(context.Context, *connect.Request[blobv1alpha1.CreateRequest]) (*connect.Response[blobv1alpha1.CreateResponse], error) {
	return nil, engineDown()
}

func (bucketGone) Put(context.Context, *connect.Request[blobv1alpha1.PutRequest]) (*connect.Response[blobv1alpha1.PutResponse], error) {
	return nil, engineDown()
}

func (bucketGone) Get(context.Context, *connect.Request[blobv1alpha1.BlobGetRequest]) (*connect.Response[blobv1alpha1.BlobGetResponse], error) {
	return nil, engineDown()
}

func (bucketGone) List(context.Context, *connect.Request[blobv1alpha1.BlobListRequest]) (*connect.Response[blobv1alpha1.BlobListResponse], error) {
	return nil, engineDown()
}

const ptr = "audit/main/checkpoint" // a path of a pointer the fake blob takes

func putRaw(t *testing.T, b Blob, path, data, ifMatch string) string {
	t.Helper()
	r, err := b.Put(context.Background(), connect.NewRequest(&blobv1alpha1.PutRequest{Path: path, Data: []byte(data), IfMatch: ifMatch}))
	if err != nil {
		t.Fatal(err)
	}
	return r.Msg.GetEtag()
}

// A create whose answer was lost after the object was made is read back: the object holds the bytes that were sent, so it is made.
// Where the object is not there the failure stands, and it is neither "exists" nor the fence; where it holds other bytes it is
// another writer's, and createOnce says the fence.
func TestACreateWhoseAnswerWasLostIsReadBack(t *testing.T) {
	ctx := context.Background()
	t.Run("made", func(t *testing.T) {
		e := newEnv(t)
		b := blobIO{c: &answerLost{Blob: e.blob, lose: func(string, string) bool { return true }}}
		if err := b.create(ctx, "audit/main/tile/entries/000", []byte("one")); err != nil {
			t.Fatalf("a create that was made and answered unavailable / engine: %v", err)
		}
		if err := b.createOnce(ctx, "audit/main/tile/entries/001", []byte("two")); err != nil {
			t.Fatalf("createOnce: %v", err)
		}
		if got, _, err := (blobIO{c: e.blob}).get(ctx, "audit/main/tile/entries/001"); err != nil || string(got) != "two" {
			t.Fatalf("the object holds %q (%v)", got, err)
		}
	})
	t.Run("not made", func(t *testing.T) {
		e := newEnv(t)
		e.blob.before = func(op, _ string) error {
			if op == "create" {
				return engineDown()
			}
			return nil
		}
		b := blobIO{c: e.blob}
		err := b.createOnce(ctx, "audit/main/tile/entries/000", []byte("one"))
		if err == nil || errors.Is(err, errExists) || errors.Is(err, ErrFence) || connect.CodeOf(err) != connect.CodeUnavailable {
			t.Fatalf("a create that was not made and answered unavailable / engine: %v, want that failure itself", err)
		}
	})
	t.Run("another writer's object", func(t *testing.T) {
		e := newEnv(t)
		if _, err := e.blob.Create(ctx, connect.NewRequest(&blobv1alpha1.CreateRequest{Path: "audit/main/tile/entries/000", Data: []byte("theirs")})); err != nil {
			t.Fatal(err)
		}
		e.blob.before = func(op, _ string) error {
			if op == "create" {
				return engineDown()
			}
			return nil
		}
		b := blobIO{c: e.blob}
		if err := b.create(ctx, "audit/main/tile/entries/000", []byte("ours")); !errors.Is(err, errExists) {
			t.Fatalf("a create over another writer's object that answered unavailable / engine: %v, want exists", err)
		}
		if err := b.createOnce(ctx, "audit/main/tile/entries/000", []byte("ours")); !errors.Is(err, ErrFence) {
			t.Fatalf("createOnce over another writer's object: %v, want the fence", err)
		}
	})
}

// A replace whose answer was lost after it was made is read back: the pointer holds the bytes that were sent, and its tag is the one
// read. A pointer that another writer moved, or that is as it was, is told apart from it: the first is the fence, the second a
// failure that stands.
func TestAReplaceWhoseAnswerWasLostIsReadBack(t *testing.T) {
	ctx := context.Background()
	t.Run("made", func(t *testing.T) {
		e := newEnv(t)
		old := putRaw(t, e.blob, ptr, "old", "")
		b := blobIO{c: &answerLost{Blob: e.blob, lose: func(string, string) bool { return true }}}
		tag, err := b.put(ctx, ptr, []byte("new"), old)
		if err != nil || tag != etagOf([]byte("new")) {
			t.Fatalf("a replace that was made and answered unavailable / engine: tag %q, %v", tag, err)
		}
		// The tag it returns is the tag of the pointer: the next replace on it is accepted.
		if _, err := (blobIO{c: e.blob}).put(ctx, ptr, []byte("newer"), tag); err != nil {
			t.Fatalf("the next replace on the tag it gave: %v", err)
		}
	})
	t.Run("first write made", func(t *testing.T) {
		e := newEnv(t)
		b := blobIO{c: &answerLost{Blob: e.blob, lose: func(string, string) bool { return true }}}
		tag, err := b.put(ctx, ptr, []byte("first"), "")
		if err != nil || tag != etagOf([]byte("first")) {
			t.Fatalf("the first write of a pointer that was made and answered unavailable / engine: tag %q, %v", tag, err)
		}
	})
	t.Run("not made", func(t *testing.T) {
		e := newEnv(t)
		old := putRaw(t, e.blob, ptr, "old", "")
		e.blob.before = func(op, _ string) error {
			if op == "put" {
				return engineDown()
			}
			return nil
		}
		_, err := blobIO{c: e.blob}.put(ctx, ptr, []byte("new"), old)
		if err == nil || errors.Is(err, errStale) || connect.CodeOf(err) != connect.CodeUnavailable {
			t.Fatalf("a replace that was not made and answered unavailable / engine: %v, want that failure itself", err)
		}
	})
	t.Run("moved by another writer", func(t *testing.T) {
		e := newEnv(t)
		old := putRaw(t, e.blob, ptr, "old", "")
		putRaw(t, e.blob, ptr, "theirs", old)
		e.blob.before = func(op, _ string) error {
			if op == "put" {
				return engineDown()
			}
			return nil
		}
		if _, err := (blobIO{c: e.blob}).put(ctx, ptr, []byte("ours"), old); !errors.Is(err, errStale) {
			t.Fatalf("a replace that lost to another writer and answered unavailable / engine: %v, want stale", err)
		}
	})
}

// A missing bucket is unavailable / engine on every call: the writer takes none of them for an empty store, for a refusal of a
// condition, or for the fence, and it does not start a log on it.
func TestAMissingBucketIsNotAnEmptyStore(t *testing.T) {
	ctx := context.Background()
	b := blobIO{c: bucketGone{}}
	if _, err := loadState(ctx, b); err == nil || errors.Is(err, errAbsent) {
		t.Fatalf("loadState on a missing bucket: %v, want a failure that is not absent", err)
	}
	if _, _, err := b.get(ctx, statePath); err == nil || errors.Is(err, errAbsent) {
		t.Fatalf("get on a missing bucket: %v", err)
	}
	if err := b.createOnce(ctx, "audit/main/checkpoints/1", []byte("x")); err == nil || errors.Is(err, errExists) || errors.Is(err, ErrFence) {
		t.Fatalf("createOnce on a missing bucket: %v", err)
	}
	if _, err := b.put(ctx, ptr, []byte("x"), "tag"); err == nil || errors.Is(err, errStale) {
		t.Fatalf("put on a missing bucket: %v", err)
	}
	e := newEnv(t)
	e.cfg.Blob = bucketGone{}
	s := e.writer()
	if err := s.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.recover(ctx); err == nil {
		t.Fatal("the writer recovered a log on a missing bucket")
	}
	if entries, _ := os.ReadDir(e.root); len(entries) != 0 {
		t.Fatalf("the writer wrote %d objects on a missing bucket", len(entries))
	}
}

// The answer of a write that was made can be lost anywhere in a batch: a tile, the checkpoint, the state, the pointer. None of them
// stops the writer or fences it, and the log goes on and verifies.
func TestALostAnswerOfAWriteDoesNotStopTheWriter(t *testing.T) {
	for name, match := range map[string]func(op, path string) bool{
		"an entry bundle": func(op, p string) bool { return op == "create" && strings.Contains(p, "/tile/entries/") },
		"a hash tile":     func(op, p string) bool { return op == "create" && strings.Contains(p, "/tile/0/") },
		"a checkpoint":    func(op, p string) bool { return op == "create" && strings.Contains(p, "/checkpoints/") },
		"the state":       func(op, p string) bool { return op == "put" && p == statePath },
		"the pointer":     func(op, p string) bool { return op == "put" && strings.HasSuffix(p, "/checkpoint") },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			lost := &answerLost{Blob: e.blob, lose: firstOf(match)}
			e.cfg.Blob = lost
			em := emitterOf(t, e)
			r := e.start()
			e.push(newMessage(t, em, "key.sign", "acme"))
			wait(t, "the first batch", func() bool { return e.tr.ackedCount() == 1 })
			if lost.count() != 1 {
				t.Fatalf("the answer of %d writes was lost, want 1", lost.count())
			}
			second := newMessage(t, em, "key.sign", "acme")
			e.push(second)
			wait(t, "the second batch", func() bool { return e.tr.ackedCount() == 2 })
			select {
			case <-r.finished:
				t.Fatalf("the writer stopped: %v", r.err)
			default:
			}
			e.mustVerify(t)
			if recs := recordEntries(logEntries(t, e.logDir())); len(recs) != 2 {
				t.Fatalf("%d record entries, want 2", len(recs))
			}
		})
	}
}

// Every path the writer builds is at most the 32 segments that a blob driver takes (atoom 0.21.0), with room for a key prefix of the
// operator: the log's own two segments and the deepest tile of the format (an index of 19 digits in groups of three, a partial
// tile's width) come to a dozen.
func TestEveryPathTheWriterBuildsFitsTheBlobDepth(t *testing.T) {
	depth := func(p string) int { return strings.Count(p, "/") + 1 }
	prefix := newTlogW(auditKind, strings.Repeat("a", 128), "origin").prefix
	deepest := 0
	for _, level := range []int{-1, 0, 1, 2, 3, 4, 5, 6, 7} {
		for _, n := range []int64{0, 1, 999, 1000, 1 << 40, math.MaxInt64} {
			for _, w := range []int{tileWidth, 1, tileWidth - 1} {
				deepest = max(deepest, depth(prefix+tilePath(level, n, w)))
			}
		}
	}
	for _, p := range []string{
		prefix + "checkpoint", prefix + "checkpoints/9223372036854775807", statePath, "quarantine/" + strings.Repeat("f", 96),
		quarantinePartPath(strings.Repeat("f", 96), math.MaxInt),
		seenDir + "9223372036854775807-" + strings.Repeat("f", 32),
	} {
		deepest = max(deepest, depth(p))
	}
	if deepest > s3.DepthMax-8 {
		t.Fatalf("the deepest path of the writer has %d segments, of the %d a blob driver takes, leaving too little for a key prefix", deepest, s3.DepthMax)
	}
	t.Logf("the deepest path of the writer has %d segments", deepest)
}
