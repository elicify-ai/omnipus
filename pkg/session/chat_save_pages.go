package session

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// Snapshot the legacy diagnostics on admission, not from a background
// goroutine after the append returned. No transcript content goes in this queue.
type pageSaveHooks struct {
	publication func(chatHistoryPublicationEvent) error
	read        func(context.Context, chatHistoryReadEvent) error
	checkpoint  func(string, []byte, os.FileMode) error
}

func snapshotPageSaveHooks() pageSaveHooks {
	return pageSaveHooks{chatHistoryPublicationHook, chatHistoryReadHook, chatHistoryWriteCheckpoint}
}

// The queue entry remains installed while its confirmed suffix is published.
// done broadcasts the result to all readers that joined this batch.
type pendingPageSave struct {
	ready uint64
	hooks pageSaveHooks
	done  chan struct{}
	err   error // read after done closes
}

type pageSaveRuntime struct {
	saver      *chatSaver
	state      *pendingChatSave
	hooks      pageSaveHooks
	background bool
	readDemand bool // return a live queue that races a demand reservation to its reader
}

type pageSaveKey struct{}

func runtimePageSave(ctx context.Context) *pageSaveRuntime {
	runtime, _ := ctx.Value(pageSaveKey{}).(*pageSaveRuntime)
	return runtime
}

// reserveDemandPage is for cold recovery, not queued live work. Its fixed
// suffix can be read alongside ordinary append confirmations. Only rollover
// needs to wait for the source paths, and only derived publication needs
// exclusive confirmation for this chat.
func (s *chatSaver) reserveDemandPage(state *pendingChatSave, hooks pageSaveHooks) *pageSaveRuntime {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || state.store.removed.Load() || state.page != nil || state.pageBusy || state.failure != nil || state.accepted != state.confirmed {
		return nil
	}
	state.pageBusy = true
	return &pageSaveRuntime{saver: s, state: state, hooks: hooks}
}

// reservePublication excludes a same-chat canonical confirmation only for the
// derived write phase. A later canonical cut already in flight takes priority.
func (r *pageSaveRuntime) reservePublication() bool {
	if r.background {
		return true // already running on the confirmation worker
	}
	r.saver.mu.Lock()
	defer r.saver.mu.Unlock()
	if r.state.pageConfirming {
		return r.state.failure == nil
	}
	if r.state.accepted != r.state.confirmed || r.state.failure != nil {
		return false
	}
	if r.state.pageWriteDone == nil {
		r.state.pageWriteDone = make(chan struct{})
	}
	r.state.pageConfirming = true
	return true
}

// The rebuild inventories the source before and after reading it. It can
// observe and report rollover, unlike a bounded read of a fixed suffix.
func (r *pageSaveRuntime) allowRebuildRollover() {
	r.saver.mu.Lock()
	r.state.pageAllowsRollover = true
	r.saver.mu.Unlock()
	r.saver.signal()
}

// The new generation is durable but not yet named by the checkpoint. Its
// fixed cut can stand while later canonical appends confirm. Keep ownership
// and the completion channel until the root and readiness proof finish.
func (r *pageSaveRuntime) yieldRebuildConfirmation() {
	r.saver.mu.Lock()
	r.state.pageConfirming = false
	r.saver.mu.Unlock()
	r.saver.signal()
}

func (r *pageSaveRuntime) release() {
	r.saver.mu.Lock()
	if r.state.pageWriteDone != nil {
		close(r.state.pageWriteDone)
		r.state.pageWriteDone = nil
	}
	r.state.pageBusy = false
	r.state.pageAllowsRollover = false
	r.state.pageConfirming = false
	r.saver.mu.Unlock()
	r.saver.signal()
}

func (r *pageSaveRuntime) sync(f *os.File) error {
	if err := r.saver.syncFile(f); err != nil {
		return r.refuse(err)
	}
	return nil
}

func (r *pageSaveRuntime) refuse(err error) error {
	r.saver.mu.Lock()
	refusal := r.state.refuse(err, nil, false)
	r.saver.us.backend.kept.drop(r.state.store)
	r.saver.mu.Unlock()
	slog.Error("chat page confirmation refused", "session_id", r.state.store.sessionID, "error", err)
	return refusal
}

func (r *pageSaveRuntime) checkConfirmation(err error) error {
	if fileutil.IsFileConfirmationError(err) && !IsChatSaveRefused(err) {
		return r.refuse(err)
	}
	return err
}

func (state *pendingChatSave) refuse(err error, previous *archiveBackendMeta, windowRepair bool) error {
	if state.failure == nil {
		state.failure = &chatSaveRefusedError{cause: err, windowRepair: windowRepair, queuedPage: state.page != nil}
		state.finishConfirmations(time.Now(), state.failure)
		for _, part := range state.pending {
			state.exclude(part)
		}
		state.pending = nil
		state.store.windowSave.refuse(previous)
		state.finishPage(nil)
		close(state.changed)
		state.changed = make(chan struct{})
	}
	return state.failure
}

func (state *pendingChatSave) finishPage(err error) {
	if state.page != nil {
		state.page.err = err
		state.pageErr = err
		close(state.page.done)
		state.page = nil
	}
}

func (s *chatSaver) queuePageLocked(state *pendingChatSave, hooks pageSaveHooks) {
	if state.page == nil {
		s.next++
		state.page = &pendingPageSave{ready: s.next, done: make(chan struct{})}
		state.pageErr = nil
	}
	state.page.hooks = hooks
}

// waitLivePages does not hold the page owner or a save lock while the worker
// makes progress. An unconfirmed own-chat write is never a prerequisite for
// reading the published cut.
func (s *chatSaver) waitLivePages(ctx context.Context, state *pendingChatSave) error {
	s.mu.Lock()
	work := state.page
	canWait := !s.closed && work != nil && state.accepted == state.confirmed
	s.mu.Unlock()
	if !canWait {
		return nil
	}
	s.signal()
	return historyWait(ctx, func() error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-work.done:
			return work.err
		}
	})
}

// The worker never waits for an owner: taking a page behind a demand recovery
// would also hold up confirmations for other chats. Leave busy work queued.
func (s *chatSaver) takePage() (*pageSaveRuntime, *chatHistoryOwner, *pendingPageSave) {
	type candidate struct {
		state *pendingChatSave
		work  *pendingPageSave
	}
	s.mu.Lock()
	if s.hasPendingLocked() {
		s.mu.Unlock()
		return nil, nil, nil
	}
	var candidates []candidate
	for _, state := range s.chats {
		if state.page != nil && !state.pageBusy && state.failure == nil {
			candidates = append(candidates, candidate{state, state.page})
		}
	}
	s.mu.Unlock()
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].work.ready < candidates[j].work.ready })
	for _, c := range candidates {
		owner := s.us.historyOwner(c.state.store.sessionID)
		if !owner.mu.TryLock() {
			continue
		}
		if r := s.reserveQueuedPage(c.state, c.work); r != nil {
			return r, owner, c.work
		}
		owner.mu.Unlock()
	}
	return nil, nil, nil
}

func (s *chatSaver) reserveQueuedPage(state *pendingChatSave, work *pendingPageSave) *pageSaveRuntime {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chats[state.store] != state || state.page != work || state.pageBusy || state.failure != nil ||
		state.accepted != state.confirmed || s.hasPendingLocked() {
		return nil
	}
	state.pageBusy = true
	state.pageWriteDone = make(chan struct{})
	return &pageSaveRuntime{saver: s, state: state, background: true, hooks: work.hooks}
}

func (s *chatSaver) publishOnePage() bool {
	r, owner, work := s.takePage()
	if r == nil {
		return false
	}
	sid := r.state.store.sessionID
	defer owner.mu.Unlock()
	defer r.release()
	ctx := context.WithValue(context.Background(), pageSaveKey{}, r)
	var result chatHistoryReconcileResult
	err := historyPagePublication(ctx, chatHistoryPublicationEvent{SessionID: sid, Operation: "append", Point: "canonical_synced"})
	if err != nil {
		err = historyUnavailable("storage_error", err)
	} else {
		result, err = s.us.reconcileHistoryOwned(ctx, sid)
	}
	owner.failure = err
	owner.logFailure(sid)
	s.mu.Lock()
	if r.state.page == work {
		if err != nil || !result.more {
			r.state.finishPage(err)
		} else {
			// Yield to canonical work and give other queued pages a turn.
			s.next++
			work.ready = s.next
		}
	}
	s.mu.Unlock()
	return true
}

func historyPagePublication(ctx context.Context, e chatHistoryPublicationEvent) error {
	if r := runtimePageSave(ctx); r != nil {
		if r.hooks.publication != nil {
			return r.hooks.publication(e)
		}
		return nil
	}
	return historyPublication(e)
}

func historyPageReadHook(ctx context.Context) func(context.Context, chatHistoryReadEvent) error {
	if r := runtimePageSave(ctx); r != nil {
		return r.hooks.read
	}
	return chatHistoryReadHook
}

func historyPageSync(ctx context.Context, f *os.File) error {
	if r := runtimePageSave(ctx); r != nil {
		return r.sync(f)
	}
	return f.Sync()
}

func historyPageWrite(ctx context.Context, path string, data []byte) error {
	if r := runtimePageSave(ctx); r != nil {
		return r.checkConfirmation(fileutil.WriteFileAtomicConfirmed(path, data, 0o600, r.sync))
	}
	return fileutil.WriteFileAtomicSyncDir(path, data, 0o600)
}

func historyPageSyncDirectory(ctx context.Context, dir string) error {
	if r := runtimePageSave(ctx); r != nil {
		return fileutil.SyncDirWith(dir, r.sync)
	}
	return historySyncDirectory(dir)
}

// A reader can use a previously confirmed page cut while a later prefix waits
// for disk. It never forces an unconfirmed archive prefix into a page root.
func (us *UnifiedStore) readPublishedPageRoot(ctx context.Context, sid string) (chatHistoryReconcileResult, error) {
	dir := filepath.Join(us.baseDir, sid)
	cp, err := historyLoadCheckpoint(ctx, dir, sid)
	if err != nil {
		return chatHistoryReconcileResult{}, err
	}
	t, err := historyOpenTree(ctx, dir, cp, false)
	if err != nil {
		return chatHistoryReconcileResult{}, historyUnavailable("index_inconsistent", err)
	}
	return chatHistoryReconcileResult{IndexGeneration: cp.Generation, RetentionGeneration: cp.RetentionGeneration}, t.file.Close()
}

// Rebuild writes must not confirm alongside a canonical cut. Admission can
// continue: the inventory proved the exact source prefix before this phase.
func reserveRebuildPublication(ctx context.Context) error {
	r := runtimePageSave(ctx)
	if r == nil || r.reservePublication() {
		return nil
	}
	if err := r.saver.failure(r.state.store); err != nil {
		return err
	}
	return historyBuildFailure("source_changed", errors.New("chat received an unconfirmed write during the rebuild"))
}

func (s *chatSaver) pageWorkActiveLocked() bool {
	for _, state := range s.chats {
		if state.pageBusy {
			return true
		}
	}
	return false
}
