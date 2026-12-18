package writerd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"connectrpc.com/connect"

	blobv1alpha1 "github.com/truvity/atoom/blob/gen/atoom/blob/v1alpha1"
)

// The answers of the blob port that the writer acts on.
var (
	errExists = errors.New("blob: the object exists") // already_exists: a create-if-absent found the path taken
	errStale  = errors.New("blob: the entity tag has moved")
	errAbsent = errors.New("blob: no such object")
)

// blobIO is the blob port as the writer uses it (0029, "The write-once fence").
type blobIO struct {
	c Blob
	// stop, under a lease, is the holder's stop point: every write carries it as its deadline (audit's record 0020).
	stop func() (time.Time, bool)
}

// bound gives a write the deadline of the holder's stop point, when there is one.
func (b blobIO) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	if b.stop != nil {
		if at, ok := b.stop(); ok {
			return context.WithDeadline(ctx, at)
		}
	}
	return ctx, func() {}
}

// stopped says why a write failed when it reached the holder's stop point: the lease is lost to this replica, which becomes a
// standby, and not a failure the writer must stop for.
func stopped(parent, bounded context.Context, err error) error {
	if err != nil && parent.Err() == nil && errors.Is(bounded.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%w: a write reached the holder's stop point: %w", errLeaseLost, err)
	}
	return err
}

// unknownOutcome says that a failed write may have been made. A blob driver makes one attempt at a conditional write (atoom 0.21.0):
// only the answers of the contract, already_exists for a create and aborted for a replace, say that the write was not made, and
// any other failure, no answer or a 5xx of the store, a missing bucket and a dropped connection included, is unavailable or
// unknown and leaves the write made or not.
func unknownOutcome(err error) bool {
	switch connect.CodeOf(err) {
	case connect.CodeUnavailable, connect.CodeUnknown, connect.CodeInternal, connect.CodeDeadlineExceeded, connect.CodeCanceled:
		return true
	}
	return false
}

// create writes an object that must not exist. errExists says it did. A write whose outcome is unknown is read back (afterCreate)
// before the writer decides what happened to it.
func (b blobIO) create(ctx context.Context, path string, data []byte) error {
	bctx, cancel := b.bound(ctx)
	defer cancel()
	_, err := b.c.Create(bctx, connect.NewRequest(&blobv1alpha1.CreateRequest{Path: path, Data: data}))
	if err != nil && unknownOutcome(err) && bctx.Err() == nil {
		err = b.afterCreate(bctx, path, data, err)
	}
	return stopped(ctx, bctx, mapBlob("create", err))
}

// afterCreate reads the path back after a create whose outcome is unknown. The path holds the bytes that were sent: the create was
// made, and it is a success. It holds other bytes: another writer's object is there, as already_exists says. It holds nothing, or
// cannot be read: nothing is known, and the failure of the write stands for its caller to give back or to stop on.
func (b blobIO) afterCreate(ctx context.Context, path string, data []byte, werr error) error {
	have, _, err := b.get(ctx, path)
	switch {
	case err == nil && bytes.Equal(have, data):
		slog.Warn("a blob create whose outcome was unknown was read back and had been made", "path", path, "err", werr)
		return nil
	case err == nil:
		return connect.NewError(connect.CodeAlreadyExists, werr)
	}
	return werr
}

// createOnce writes an object that must not exist. An object that exists with the same bytes is the same write
// repeated, and passes; one with other bytes is the fence.
func (b blobIO) createOnce(ctx context.Context, path string, data []byte) error {
	err := b.create(ctx, path, data)
	if err == nil || !errors.Is(err, errExists) {
		return err
	}
	have, _, gerr := b.get(ctx, path)
	if gerr != nil {
		return gerr
	}
	if !bytes.Equal(have, data) {
		return fmt.Errorf("%w: %s", ErrFence, path)
	}
	return nil
}

// put overwrites a pointer when its entity tag is ifMatch; an empty ifMatch means the pointer must be absent.
// errStale says another writer got there first. A write whose outcome is unknown is read back (afterPut) before the writer decides
// what happened to it.
func (b blobIO) put(ctx context.Context, path string, data []byte, ifMatch string) (string, error) {
	bctx, cancel := b.bound(ctx)
	defer cancel()
	r, err := b.c.Put(bctx, connect.NewRequest(&blobv1alpha1.PutRequest{Path: path, Data: data, IfMatch: ifMatch}))
	if err != nil {
		if unknownOutcome(err) && bctx.Err() == nil {
			etag, rerr := b.afterPut(bctx, path, data, ifMatch, err)
			if rerr == nil {
				return etag, nil
			}
			err = rerr
		}
		return "", stopped(ctx, bctx, mapBlob("put", err))
	}
	return r.Msg.GetEtag(), nil
}

// afterPut reads the pointer back after a replace whose outcome is unknown. It holds the bytes that were sent: the replace was
// made, and its entity tag is the one read. It holds other bytes under another tag than the one the replace was conditioned on:
// another writer moved it, as aborted says. It holds the old tag, or nothing, or cannot be read: nothing is known, and the failure
// of the write stands.
func (b blobIO) afterPut(ctx context.Context, path string, data []byte, ifMatch string, werr error) (string, error) {
	have, tag, err := b.get(ctx, path)
	switch {
	case err == nil && bytes.Equal(have, data):
		slog.Warn("a blob replace whose outcome was unknown was read back and had been made", "path", path, "err", werr)
		return tag, nil
	case err == nil && tag != ifMatch:
		return "", connect.NewError(connect.CodeAborted, werr)
	}
	return "", werr
}

// get reads an object and its entity tag. errAbsent says there is none.
func (b blobIO) get(ctx context.Context, path string) ([]byte, string, error) {
	r, err := b.c.Get(ctx, connect.NewRequest(&blobv1alpha1.BlobGetRequest{Path: path}))
	if err != nil {
		return nil, "", mapBlob("get", err)
	}
	return r.Msg.GetData(), r.Msg.GetEtag(), nil
}

// list returns every path with the prefix, page by page.
func (b blobIO) list(ctx context.Context, prefix string) ([]string, error) {
	var out []string
	token := ""
	for {
		r, err := b.c.List(ctx, connect.NewRequest(&blobv1alpha1.BlobListRequest{Prefix: prefix, PageToken: token}))
		if err != nil {
			return nil, mapBlob("list", err)
		}
		out = append(out, r.Msg.GetPaths()...)
		if token = r.Msg.GetNextPageToken(); token == "" {
			return out, nil
		}
	}
}

func mapBlob(op string, err error) error {
	if err == nil {
		return nil
	}
	switch connect.CodeOf(err) {
	case connect.CodeAlreadyExists:
		return fmt.Errorf("blob %s: %w: %w", op, errExists, err)
	case connect.CodeAborted:
		return fmt.Errorf("blob %s: %w: %w", op, errStale, err)
	case connect.CodeNotFound:
		return fmt.Errorf("blob %s: %w: %w", op, errAbsent, err)
	}
	return fmt.Errorf("blob %s: %w", op, err)
}
