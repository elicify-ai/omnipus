package session

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"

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

type pageSaveRuntime struct {
	saver      *chatSaver
	state      *pendingChatSave
	hooks      pageSaveHooks
	background bool
}

type pageSaveKey struct{}

func runtimePageSave(ctx context.Context) *pageSaveRuntime {
	runtime, _ := ctx.Value(pageSaveKey{}).(*pageSaveRuntime)
	return runtime
}

// reservePage is used with owner.mu held. Canonical admission remains open;
// that chat's next confirmation waits until this publication has returned.
func (s *chatSaver) reservePage(state *pendingChatSave, background bool, hooks pageSaveHooks) *pageSaveRuntime {
	s.mu.Lock()
	defer s.mu.Unlock()
	if state.pageBusy || state.failure != nil || state.accepted != state.confirmed {
		return nil
	}
	if background {
		if s.hasPendingLocked() {
			return nil
		}
	} else if s.closed {
		return nil
	}
	state.pageBusy = true
	return &pageSaveRuntime{saver: s, state: state, background: background, hooks: hooks}
}

func (r *pageSaveRuntime) release() {
	r.saver.mu.Lock()
	r.state.pageBusy = false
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
	refusal := r.state.refuse(err)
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

func (state *pendingChatSave) refuse(err error) error {
	if state.failure == nil {
		state.failure = &chatSaveRefusedError{cause: err}
		for _, part := range state.pending {
			state.exclude(part)
		}
		state.pending = nil
		state.pageReady = 0
		close(state.changed)
		state.changed = make(chan struct{})
	}
	return state.failure
}

func (s *chatSaver) takePage() (*pendingChatSave, pageSaveHooks, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hasPendingLocked() {
		return nil, pageSaveHooks{}, 0
	}
	var first *pendingChatSave
	for _, state := range s.chats {
		if state.pageReady == 0 || state.pageBusy || state.failure != nil {
			continue
		}
		if first == nil || state.pageReady < first.pageReady {
			first = state
		}
	}
	if first == nil {
		return nil, pageSaveHooks{}, 0
	}
	serial := first.pageReady
	first.pageReady = 0
	hooks := first.pageHooks
	first.pageHooks = pageSaveHooks{}
	return first, hooks, serial
}

func (s *chatSaver) publishOnePage() bool {
	state, hooks, serial := s.takePage()
	if state == nil {
		return false
	}
	sid := state.store.sessionID
	owner := s.us.historyOwner(sid)
	if !owner.mu.TryLock() {
		return true // a demand reader owns this page; the next read checks lag
	}
	defer owner.mu.Unlock()
	defer owner.logFailure(sid)
	r := s.reservePage(state, true, hooks)
	if r == nil {
		s.mu.Lock()
		if state.failure == nil && state.pageReady == 0 && !state.pageBusy {
			state.pageReady, state.pageHooks = serial, hooks
		}
		s.mu.Unlock()
		return true
	}
	defer r.release()
	ctx := context.WithValue(context.Background(), pageSaveKey{}, r)
	if err := historyPagePublication(ctx, chatHistoryPublicationEvent{SessionID: sid, Operation: "append", Point: "canonical_synced"}); err != nil {
		owner.failure = historyUnavailable("storage_error", err)
		return true
	}
	_, owner.failure = s.us.reconcileHistoryOwned(ctx, sid)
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

// A demand rebuild's final inventory must still describe the quiet chat it
// started on. Admission may resume after this check: the built cut is fixed.
func historyPageStillCurrent(ctx context.Context) error {
	r := runtimePageSave(ctx)
	if r == nil {
		return nil
	}
	r.saver.mu.Lock()
	defer r.saver.mu.Unlock()
	if r.state.accepted != r.state.confirmed {
		return historyBuildFailure("source_changed", errors.New("chat received an unconfirmed write during the rebuild"))
	}
	return r.state.failure
}

func (s *chatSaver) pageWorkActiveLocked() bool {
	for _, state := range s.chats {
		if state.pageBusy {
			return true
		}
	}
	return false
}
