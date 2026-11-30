package writerd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"connectrpc.com/connect"
	"filippo.io/torchwood"
	"golang.org/x/mod/sumdb/note"

	sealv1alpha1 "github.com/truvity/atoom/blocks/seal/gen/atoom/seal/v1alpha1"
)

// A writer writes two logs, the audit log and the usage log (record 0008, "Tiled log"). Each has its own prefix, origin, checkpoints and
// pointer, and one log key signs both (REQ-AUDIT-167). The state registers the positions of both in one conditional put (REQ-AUDIT-166).

// tlogW is one log the writer writes.
type tlogW struct {
	kind, id string
	origin   string // the origin line of its checkpoints, which also names its verifier key
	prefix   string // <kind>/<id>/
	name     string // <kind>/<id>: the key of its position in the state
	key      *logKey

	// Set by recover; after that only the consuming goroutine uses them.
	tree        *logTree
	cur         treeState
	pointerETag string
}

func newTlogW(kind, id, origin string) *tlogW {
	return &tlogW{kind: kind, id: id, origin: origin, prefix: kind + "/" + id + "/", name: kind + "/" + id}
}

// logs are the logs of the writer in the order a batch writes them: the usage log first, then the audit log (record 0029), so that
// a record in the audit log always has its usage events behind it.
func (s *Server) logs() []*tlogW {
	if s.usage == nil {
		return []*tlogW{s.audit}
	}
	return []*tlogW{s.usage, s.audit}
}

// recover brings the logs, the state and the pointers to one place after a start. It reads the state and adopts the entries a crash
// left in the blob beyond it, in both logs: the bundles are written before the state, and the same bytes cannot be created again
// with other contents, so the entries that are there are the ones the logs take. It registers them in one put of the state: the
// ids of the adopted records, so that the transport's repeat of them is dropped, and the ids of the adopted usage events whose
// record was not written, so that the repeat of their message stores its record and not those events again (record 0029). It then
// makes sure a signed checkpoint covers each log's size (signing the one a crash left missing) and moves each pointer.
func (s *Server) recover(ctx context.Context) error {
	st, err := loadState(ctx, s.blob)
	if err != nil {
		return err
	}
	if err := s.fence(st.doc); err != nil {
		return err
	}
	s.state = st
	orphans := map[*tlogW][][]byte{}
	for _, l := range s.logs() {
		l.tree = newLogTree(s.blob, l.prefix)
		l.pointerETag = ""
		size, root, err := st.position(l.name)
		if err != nil {
			return err
		}
		tail, err := l.tree.loadTail(ctx, size)
		if err != nil {
			return err
		}
		l.cur = treeState{size: size, root: root, tail: tail}
		orph, err := l.tree.orphans(ctx, size, tail)
		if err != nil {
			return err
		}
		if len(orph) > 0 {
			slog.Warn("adopting entries a crash left beyond the last checkpoint", "log", l.name, "entries", len(orph))
			orphans[l] = orph
		}
	}
	if len(orphans) > 0 {
		next := map[*tlogW]treeState{}
		for l, orph := range orphans {
			if next[l], err = l.tree.extend(ctx, l.cur, orph); err != nil {
				return err
			}
		}
		var ids []string
		recorded := map[string]bool{}
		for _, e := range orphans[s.audit] {
			if uid, ok := recordUID(e); ok {
				ids = append(ids, uid)
				recorded[uid] = true
			}
		}
		var held []string
		for _, e := range orphans[s.usage] {
			if id, uid, ok := usageEntryID(e); ok && !recorded[uid] {
				held = append(held, id)
			}
		}
		if len(held) > 0 {
			slog.Warn("usage events whose record a crash did not write are held, so that the repeat of their message stores them once", "events", len(held))
		}
		// The state first, as in a batch: a writer that lost the fence must not have signed.
		now := s.now()
		trusted := s.clockTrust(now).ok
		audit := s.audit.cur
		if n, ok := next[s.audit]; ok {
			audit = n
		}
		doc, err := st.next(ctx, s.audit.name, audit.size, audit.root, ids, now.UnixMilli(), trusted)
		if err != nil {
			return err
		}
		doc.Epoch = s.epoch
		if n, ok := next[s.usage]; ok {
			doc.place(s.usage.name, n)
		}
		// A record adopted now completes the events an earlier start held for it: they are done.
		doc.UsageHeld = heldAfter(st.doc.UsageHeld, held, recorded, cutoffMS(doc.Head, now.UnixMilli(), trusted))
		if err := st.commit(ctx, s.blob, doc); err != nil {
			return s.explain(ctx, err)
		}
		for l, n := range next {
			l.cur = n
		}
	}
	// A new holder names its epoch in the state before anything else it writes, so a stale holder's next read or put of the
	// state finds it moved (audit's record 0020).
	if s.lease != nil && st.doc.Epoch < s.epoch {
		doc := st.doc
		doc.Epoch = s.epoch
		if err := st.commit(ctx, s.blob, doc); err != nil {
			return s.explain(ctx, err)
		}
	}
	for _, l := range s.logs() {
		if l.cur.size == 0 {
			continue
		}
		// The state is the commit. A checkpoint that is there must verify and name the state's root (another key's or another
		// root is the fence); one that is missing is a crash between the state and the signature, and is signed now.
		data, err := s.checkpointAt(ctx, l, l.cur.size, l.cur.root)
		if err != nil {
			return err
		}
		if err := s.movePointer(ctx, l, data, l.cur.size); err != nil {
			return err
		}
	}
	return nil
}

// recordUID reads metadata.uid from the clear envelope of a record entry.
func recordUID(entry []byte) (string, bool) {
	v, err := parseStrict(entry)
	if err != nil {
		return "", false
	}
	m, _ := v.(map[string]any)
	if m["entry"] != entryRecord {
		return "", false
	}
	md, _ := m["metadata"].(map[string]any)
	uid, ok := md["uid"].(string)
	return uid, ok
}

// usageEntryID reads the event id, <uid>/<n>, and the message id from the clear envelope of a usage entry.
func usageEntryID(entry []byte) (id, uid string, ok bool) {
	v, err := parseStrict(entry)
	if err != nil {
		return "", "", false
	}
	m, _ := v.(map[string]any)
	if m["entry"] != entryUsage {
		return "", "", false
	}
	id, _ = m["id"].(string)
	uid, _, ok = strings.Cut(id, "/")
	return id, uid, ok
}

// readCheckpoint reads checkpoints/<size> of the log and checks its signature with the log key.
func (s *Server) readCheckpoint(ctx context.Context, l *tlogW, size int64) (torchwood.Checkpoint, []byte, error) {
	data, _, err := s.blob.get(ctx, fmt.Sprintf("%scheckpoints/%d", l.prefix, size))
	if err != nil {
		return torchwood.Checkpoint{}, nil, err
	}
	cp, err := openNote(l, data)
	if err != nil {
		return torchwood.Checkpoint{}, nil, err
	}
	if cp.N != size {
		return torchwood.Checkpoint{}, nil, errors.New("the checkpoint names another size")
	}
	return cp, data, nil
}

// openNote verifies a signed note with the log key, under the log's own origin, and reads its body. A checkpoint of the writer's
// other log does not open: its signature names the other origin (REQ-AUDIT-126).
func openNote(l *tlogW, data []byte) (torchwood.Checkpoint, error) {
	n, err := note.Open(data, note.VerifierList(l.key))
	if err == nil && !l.key.everyLineVerifies(data, n.Text) {
		err = errors.New("a signature line of the log key does not verify")
	}
	if err != nil {
		return torchwood.Checkpoint{}, errors.New("the note does not verify with the log key")
	}
	cp, err := parseCheckpoint(n.Text)
	if err != nil || cp.Origin != l.origin {
		return torchwood.Checkpoint{}, errors.New("not a checkpoint of this log")
	}
	return cp, nil
}

// checkpointAt makes sure checkpoints/<size> of the log exists and returns its bytes. One that is there is used, after its signature
// and root are checked; otherwise the seal port signs one and it is created once.
func (s *Server) checkpointAt(ctx context.Context, l *tlogW, size int64, root [32]byte) ([]byte, error) {
	if cp, data, err := s.readCheckpoint(ctx, l, size); err == nil {
		if cp.Hash != root {
			return nil, fmt.Errorf("%w: a checkpoint of this size names another root", ErrFence)
		}
		return data, nil
	} else if !errors.Is(err, errAbsent) {
		return nil, fmt.Errorf("%w: the checkpoint at this size is not the writer's: %w", ErrFence, err)
	}
	if err := s.fence(s.state.doc); err != nil {
		return nil, err
	}
	body := checkpointBody(l.origin, size, root, s.epoch)
	data, err := l.key.signedNote(body, func(body []byte) ([]byte, error) {
		res, err := s.keys.Sign(ctx, connect.NewRequest(&sealv1alpha1.SignRequest{Purpose: logKeyPurpose, Content: body}))
		if err != nil {
			return nil, fmt.Errorf("sign the checkpoint: %w", err)
		}
		return res.Msg.GetSignatureDer(), nil
	})
	if err != nil {
		return nil, err
	}
	if err := l.tree.createOnce(ctx, fmt.Sprintf("checkpoints/%d", size), data); err != nil {
		return nil, err
	}
	return data, nil
}

// movePointer writes the log's checkpoint pointer (the tlog-tiles "checkpoint" object, the one object of the format that is
// rewritten) with a conditional put on the entity tag the writer last wrote. At a start, when it holds none, it reads the pointer
// first: a pointer that is not the writer's, or is ahead of the log, is another writer's. A put that loses means another writer
// moved the pointer, and is the fence.
func (s *Server) movePointer(ctx context.Context, l *tlogW, data []byte, size int64) error {
	if err := s.fence(s.state.doc); err != nil {
		return err
	}
	path := l.prefix + "checkpoint"
	etag := l.pointerETag
	if etag == "" {
		have, tag, err := s.blob.get(ctx, path)
		switch {
		case errors.Is(err, errAbsent):
		case err != nil:
			return err
		default:
			cp, err := openNote(l, have)
			if err != nil {
				return fmt.Errorf("%w: the pointer is not the writer's: %w", ErrFence, err)
			}
			if cp.N > size {
				return fmt.Errorf("%w: the pointer is ahead of the log", ErrFence)
			}
			if cp.N == size {
				l.pointerETag = tag
				return nil
			}
			etag = tag
		}
	}
	etag, err := s.blob.put(ctx, path, data, etag)
	if errors.Is(err, errStale) {
		return fmt.Errorf("%w: the checkpoint pointer has moved", ErrFence)
	}
	if err != nil {
		return err
	}
	l.pointerETag = etag
	return nil
}
