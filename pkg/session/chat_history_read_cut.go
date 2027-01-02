package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

// historyReadSnapshot owns one published root and, for live work, the source
// ends admitted at the same cut. Neither the shard nor the archive mutex is
// held while collecting, selecting, or waiting for confirmation.
type historyReadSnapshot struct {
	dir, current string
	store        *ArchiveDayStore
	state        *pendingChatSave
	accepted     uint64
	cp           historyCheckpoint
	tree         *chatHistoryIndexTree
	release      func() error
	streams      []historyCapturedStream
	disposition  int64
	expired      []string
	live         bool
	coldOverflow bool
}

// A real read failure must not be mistaken for an overlay that needs the writer.
var errHistoryNeedsPublishedRoot = errors.New("history overlay requires a published checkpoint")

// captureHistoryRead returns a nil snapshot for a cold path that still needs
// demand reconciliation, or a rollover barrier that must be waited on first.
func (us *UnifiedStore) captureHistoryRead(ctx context.Context, store *ArchiveDayStore, checkedCold, publishedOnly bool) (*historyReadSnapshot, <-chan struct{}, error) {
	sid := store.sessionID
	h := us.lockSession(sid)
	defer h.Unlock()
	gate := us.backend.chatGate(sid)
	gate.Lock()
	defer gate.Unlock()
	if store.rolling != nil {
		return nil, store.rolling, nil
	}
	owner := us.historyOwner(sid)
	us.saver.mu.Lock()
	state := us.saver.chats[store]
	coldOverflow := owner.coldOverflow.Load()
	var live bool
	var accepted uint64
	var firstDay string
	if state != nil {
		accepted, firstDay = state.accepted, state.firstDay
		// Even a fully confirmed queue is live work. A later canonical
		// save could prevent the worker from publishing it at any moment.
		live = !publishedOnly && (accepted != state.confirmed || state.failure != nil || state.page != nil && !coldOverflow)
	}
	us.saver.mu.Unlock()
	if !live && !checkedCold {
		return nil, nil, nil
	}
	c := &historyReadSnapshot{dir: store.dir(), store: store, state: state, accepted: accepted, live: live, coldOverflow: coldOverflow}
	var err error
	if c.cp, err = historyLoadCheckpoint(ctx, c.dir, sid); err != nil {
		return nil, nil, err
	}
	if live {
		catalog := c.cp
		if catalog.CurrentKey == "" {
			catalog.CurrentKey = firstDay
		}
		store.mu.Lock()
		c.streams, c.disposition, c.expired, c.current, err = historyCaptureStreams(c.dir, catalog)
		store.mu.Unlock()
		if err != nil {
			return nil, nil, historyUnavailable("index_inconsistent", err)
		}
		ctx = context.WithValue(ctx, historyArchiveReadKey{}, c)
	}
	if c.tree, err = historyOpenTree(ctx, c.dir, c.cp, false); err != nil {
		return nil, nil, historyUnavailable("index_inconsistent", err)
	}
	c.release = owner.retain(filepath.Join(historyIndexPath(c.dir), "generations", c.cp.File))
	return c, nil, nil
}

func (c *historyReadSnapshot) close() error {
	return errors.Join(c.tree.file.Close(), c.release())
}

type historyArchiveReadKey struct{}

// Opening the active day and its rollover rename use the same short lock.
// After the rename that day is addressed by its rolled file, even during the
// interval before the writer publishes the next day mark.
func historyOpenReadSource(ctx context.Context, path, day string) (*os.File, error) {
	c, _ := ctx.Value(historyArchiveReadKey{}).(*historyReadSnapshot)
	if c == nil || day == "" || day != c.current {
		return os.Open(path)
	}
	c.store.mu.Lock()
	defer c.store.mu.Unlock()
	f, err := os.Open(filepath.Join(c.dir, day+".jsonl"))
	if !errors.Is(err, os.ErrNotExist) {
		return f, err
	}
	return os.Open(filepath.Join(c.dir, archiveCurrentFile))
}

// prefix does not recapture ends. A refusal trims only the excluded suffix of
// the original cut, including corrections and dispositions staged with it.
func (c *historyReadSnapshot) prefix(s *chatSaver) ([]historyCapturedStream, int64, error) {
	streams, dispEnd := c.streams, c.disposition
	if c.state == nil {
		return streams, dispEnd, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.state.failure == nil {
		return streams, dispEnd, nil
	}
	streams = append([]historyCapturedStream(nil), streams...)
	for i := range streams {
		if end, refused := c.state.refusedFrom[streams[i].key]; refused {
			streams[i].end = min(streams[i].end, end)
		}
	}
	if end := c.state.refusedDisposition; end != nil {
		dispEnd = min(dispEnd, *end)
	}
	return streams, dispEnd, c.state.failure
}

func (c *historyReadSnapshot) project(s *chatSaver, selectAtCut historySelector) (ChatHistoryPage, error, error) {
	streams, disposition, refusal := c.prefix(s)
	for {
		candidate := c.cp
		// A refusal can arrive while reading. Reuse the same handle and start
		// again at its published root, without any of the now-excluded nodes.
		t := &chatHistoryIndexTree{ctx: c.tree.ctx, file: c.tree.file, end: c.tree.end, root: c.cp.Root, sid: c.cp.SessionID, readOnly: true, readCache: c.tree.readCache}
		var err error
		if c.live {
			candidate, err = c.apply(t, streams, disposition, refusal)
			if refusal != nil && historyOverlayNeedsPublishedRoot(err) {
				candidate, err = c.cp, nil
				t.root, t.buffer, t.pending, t.order = c.cp.Root, nil, nil, nil
			}
		}
		var page ChatHistoryPage
		if err == nil && selectAtCut != nil {
			if h, ok := t.ctx.Value(historyPreparationKey{}).(historyReadPreparation); ok {
				h.reset()
			}
			page, err = selectAtCut(t, c.dir, candidate)
		}
		if refusal == nil {
			var after error
			streams, disposition, after = c.prefix(s)
			if after != nil {
				refusal = after
				// A cold cut already contains only published records.
				if c.live && t.ctx.Err() == nil && historyCanReplayRefusal(err) {
					continue
				}
			}
		}
		return page, refusal, err
	}
}

func historyOverlayNeedsPublishedRoot(err error) bool {
	return historyFailureReason(err) == "catchup_limit" && errors.Is(err, errHistoryNeedsPublishedRoot)
}

func historyCanReplayRefusal(err error) bool {
	return err == nil || historyOverlayNeedsPublishedRoot(err) || err == ErrHistoryPositionNotFound //nolint:errorlint // a wrapped position error must not count as a replayable refusal
}

func (c *historyReadSnapshot) apply(t *chatHistoryIndexTree, streams []historyCapturedStream, disposition int64, refusal error) (historyCheckpoint, error) {
	if len(c.expired) != 0 {
		// Only the writer can make a root with the new retained set.
		return c.cp, historyUnavailable("catchup_limit", errHistoryNeedsPublishedRoot)
	}
	candidate := historyCloneCheckpoint(c.cp)
	var refused *chatSaveRefusedError
	queuedAtRefusal := errors.As(refusal, &refused) && refused.queuedPage
	if c.coldOverflow || refusal != nil && !queuedAtRefusal {
		// A known cold gap stays bounded. A refused write cannot itself
		// establish a live backlog: only confirmed work queued before the
		// refusal can justify replaying a larger trimmed suffix.
		items, _, err := historyCollectMutations(t.ctx, c.dir, c.cp, streams, disposition, nil)
		if err != nil {
			if len(items) > chatHistoryRecoveryMaxItems && historyFailureReason(err) == "catchup_limit" {
				err = historyUnavailable("catchup_limit", errHistoryNeedsPublishedRoot)
			}
			return c.cp, err
		}
		if err = historyApplyMutations(t, &candidate, items); err != nil {
			return c.cp, err
		}
	} else if err := c.applyLive(t, &candidate, streams, disposition); err != nil {
		return c.cp, err
	}
	candidate.CurrentKey = c.current
	return candidate, nil
}

// Keep one tree (and its cumulative held-node budget) for every chunk. The
// walker reads each canonical fact once, against the originally captured ends.
func (c *historyReadSnapshot) applyLive(t *chatHistoryIndexTree, candidate *historyCheckpoint, streams []historyCapturedStream, disposition int64) error {
	var batch [chatHistoryRecoveryMaxItems]historyMutation
	n := 0
	flush := func() error {
		err := historyApplyMutations(t, candidate, batch[:n])
		clear(batch[:n])
		n = 0
		return err
	}
	err := historyWalkSuffix(t.ctx, c.dir, c.cp, streams, disposition, func() string { return "suffix" }, func(m historyMutation) error {
		if metrics := historyMetrics(t.ctx); metrics != nil && m.empty == "" {
			metrics.RecoveryItems++
		}
		batch[n] = m
		n++
		if n == len(batch) {
			return flush()
		}
		return nil
	})
	if err != nil {
		return err
	}
	return flush()
}

// waitHistoryPublication waits only for the recorded save cut, then for its
// queued page. Later admissions do not move that save target. The writer does
// not publish during canonical work; its queue closes on a refusal as well.
func (s *chatSaver) waitHistoryPublication(ctx context.Context, state *pendingChatSave, accepted uint64) error {
	return historyWait(ctx, func() error {
		s.mu.Lock()
		state.waiters[accepted]++
		s.mu.Unlock()
		if err := s.wait(ctx, state, accepted); err != nil {
			return err
		}
		s.mu.Lock()
		work, refused, pageErr := state.page, state.failure, state.pageErr
		s.mu.Unlock()
		if refused != nil {
			return refused
		}
		if work == nil {
			return pageErr
		}
		s.signal()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-work.done:
			return work.err
		}
	})
}

// WithChatHistoryReadPreparation lets a carrier release its permit during a
// disk wait and discard cached encodings before selecting a different cut.
func WithChatHistoryReadPreparation(ctx context.Context, wait func(func() error) error, reset func()) context.Context {
	return context.WithValue(ctx, historyPreparationKey{}, historyReadPreparation{wait: wait, reset: reset})
}

type historyPreparationKey struct{}

type historyReadPreparation struct {
	wait  func(func() error) error
	reset func()
}

func historyWait(ctx context.Context, wait func() error) error {
	if h, ok := ctx.Value(historyPreparationKey{}).(historyReadPreparation); ok {
		return h.wait(wait)
	}
	return wait()
}
