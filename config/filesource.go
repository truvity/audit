package config

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"syscall"
	"time"

	"connectrpc.com/connect"

	sourcev1alpha1 "github.com/truvity/atoom/source/gen/atoom/source/v1alpha1"
	"github.com/truvity/atoom/source/gen/atoom/source/v1alpha1/sourcev1alpha1connect"
)

// The file source: the source port over a directory of plain documents (record 0041). Atoom's file driver reads `<name>.jws`, the
// signed format, and has no other extension, so audit serves its own plain documents from `<name>.json`. It behaves as that driver
// does: a path is opened below the directory with os.Root, a link that stays below it is followed (a mounted ConfigMap is a tree of
// them) and one that leaves it is refused, a file is opened without blocking, only a regular file is read, the version label is the
// SHA-384 of the bytes in hex, and Watch looks at the file again every watchEvery.

const (
	// fileExtension is the extension of a document in the config directory.
	fileExtension = ".json"
	// watchEvery is how often a watcher looks at its file again.
	watchEvery = 200 * time.Millisecond
)

// kindNameRE is the kebab-case name of a kind: it cannot hold a "/" or a ".", so it cannot leave the directory.
var kindNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

var (
	errName   = errors.New("the name is not a kebab-case name")
	errAbsent = errors.New("no such document")
	errBound  = errors.New("the document is over the limit, is not a regular file, or is behind a link that leaves the directory")
)

// fileSource is the SourceService of one directory.
type fileSource struct {
	sourcev1alpha1connect.UnimplementedSourceServiceHandler
	root *os.Root
}

var _ sourcev1alpha1connect.SourceServiceHandler = (*fileSource)(nil)

type fileDoc struct {
	data    []byte
	version string
}

// read reads the document of the kind with this kebab-case name.
func (s *fileSource) read(name string) (fileDoc, error) {
	if !kindNameRE.MatchString(name) {
		return fileDoc{}, errName
	}
	// O_NONBLOCK: the open of a FIFO returns at once, and the regular-file check below refuses it.
	f, err := s.root.OpenFile(name+fileExtension, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return fileDoc{}, errAbsent
		case errors.Is(err, syscall.ELOOP), errors.Is(err, syscall.EXDEV), strings.Contains(err.Error(), "path escapes from parent"):
			return fileDoc{}, errBound
		}
		return fileDoc{}, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return fileDoc{}, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxDocument {
		return fileDoc{}, errBound
	}
	// One byte over the limit, so a file that grew since Stat is caught too.
	data, err := io.ReadAll(io.LimitReader(f, maxDocument+1))
	if err != nil {
		return fileDoc{}, err
	}
	if len(data) > maxDocument {
		return fileDoc{}, errBound
	}
	sum := sha512.Sum384(data)
	return fileDoc{data: data, version: hex.EncodeToString(sum[:])}, nil
}

// version is the version label of the document now, and false when there is none (an absent document).
func (s *fileSource) version(name string) (string, bool, error) {
	d, err := s.read(name)
	switch {
	case err == nil:
		return d.version, true, nil
	case errors.Is(err, errAbsent):
		return "", false, nil
	}
	return "", false, err
}

// refuse is the Connect error of an error of the directory. The message is the reason only, never the text of the filesystem: that is
// for the operator's log.
func refuse(err error) error {
	switch {
	case errors.Is(err, errName):
		return connect.NewError(connect.CodeInvalidArgument, errName)
	case errors.Is(err, errAbsent):
		return connect.NewError(connect.CodeNotFound, errAbsent)
	case errors.Is(err, errBound):
		return connect.NewError(connect.CodeFailedPrecondition, errBound)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	slog.Error("config directory failed", "err", err)
	return connect.NewError(connect.CodeUnavailable, errors.New("the config directory could not be read"))
}

// Capabilities says that Watch notifies.
func (s *fileSource) Capabilities(context.Context, *connect.Request[sourcev1alpha1.CapabilitiesRequest]) (*connect.Response[sourcev1alpha1.CapabilitiesResponse], error) {
	return connect.NewResponse(&sourcev1alpha1.CapabilitiesResponse{Watch: sourcev1alpha1.Watch_NOTIFY}), nil
}

// Read returns the bytes of a document and its label, or nothing but the label when the caller holds it already.
func (s *fileSource) Read(_ context.Context, req *connect.Request[sourcev1alpha1.ReadRequest]) (*connect.Response[sourcev1alpha1.ReadResponse], error) {
	d, err := s.read(req.Msg.GetName())
	if err != nil {
		return nil, refuse(err)
	}
	if held := req.Msg.GetIfNoneMatch(); held != "" && held == d.version {
		return connect.NewResponse(&sourcev1alpha1.ReadResponse{Unchanged: true, Version: d.version}), nil
	}
	return connect.NewResponse(&sourcev1alpha1.ReadResponse{Data: d.data, Version: d.version}), nil
}

// Watch says when the label of a document changes. The first look sets what the watcher holds without telling it. An absent document
// is told as the empty label. A failing look ends the stream with its error, and the watcher dials again.
func (s *fileSource) Watch(ctx context.Context, req *connect.Request[sourcev1alpha1.SourceWatchRequest], stream *connect.ServerStream[sourcev1alpha1.SourceWatchResponse]) error {
	name := req.Msg.GetName()
	if !kindNameRE.MatchString(name) {
		return refuse(errName)
	}
	seen, held, err := s.version(name)
	if err != nil {
		return refuse(err)
	}
	openStream(ctx)
	tick := time.NewTicker(watchEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
		now, there, err := s.version(name)
		if err != nil {
			return refuse(err)
		}
		if now == seen && there == held {
			continue
		}
		seen, held = now, there
		if err := stream.Send(&sourcev1alpha1.SourceWatchResponse{Name: name, Version: now}); err != nil {
			return err
		}
	}
}

type writerKey struct{}

// handler is the Connect handler of the source service. Watch has to send the headers of its response before it has anything to say,
// so that the call of a watcher returns and the stream is open; Connect sends the headers with the first message, so the handler is
// given the response writer to flush with.
func (s *fileSource) handler() (string, http.Handler) {
	path, h := sourcev1alpha1connect.NewSourceServiceHandler(s)
	return path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), writerKey{}, w)))
	})
}

func openStream(ctx context.Context) {
	if w, ok := ctx.Value(writerKey{}).(http.ResponseWriter); ok {
		_ = http.NewResponseController(w).Flush()
	}
}
