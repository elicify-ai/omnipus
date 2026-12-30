package session

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

var errChatStorageClosing = errors.New("chat storage is closing")

// A writer already in admission may finish staging after Close seals the
// store. Closing cannot let the worker leave before that writer queues its cut.
func (s *chatSaver) enterWriter() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.writers++
	return true
}

func (s *chatSaver) leaveWriter() {
	s.mu.Lock()
	s.writers--
	s.mu.Unlock()
	s.signal()
}

func (s *chatSaver) hasPendingLocked() bool {
	for _, state := range s.chats {
		if len(state.pending) != 0 && state.failure == nil {
			return true
		}
	}
	return false
}

func (s *chatSaver) seal() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.signal()
}

func (us *UnifiedStore) captureChatSaveLocked(id string, store *ArchiveDayStore) (*pendingChatSave, uint64, error) {
	// An admitted compatibility write is an actual cut, not a fabricated
	// identity. A wait on an unknown chat still returns the original error.
	if _, err := us.readMetaLocked(id); err != nil {
		if !store.modelWriteWithoutIdentity || !errors.Is(err, fs.ErrNotExist) && !store.hasExistingArchive() {
			return nil, 0, err
		}
	}
	return us.saver.admit(store, chatSaveBatch{}, true)
}

// WaitSavedIfPresent drains an existing chat's captured cut without opening or
// repairing its archive. Use it only for endpoints that may have no saved chat.
// WaitSaved still requires an existing chat or an admitted model-only context.
func (us *UnifiedStore) WaitSavedIfPresent(ctx context.Context, sessionID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	id := owningSessionID(sessionID)
	if err := validateSessionID(id); err != nil {
		return err
	}
	h := us.lockSession(id)
	gate := us.backend.chatGate(id)
	gate.Lock()
	state, cut, err := us.captureOptionalChatSaveLocked(id)
	gate.Unlock()
	h.Unlock()
	if err != nil || state == nil {
		return err
	}
	return us.saver.wait(ctx, state, cut)
}

func (us *UnifiedStore) captureOptionalChatSaveLocked(id string) (*pendingChatSave, uint64, error) {
	dir := filepath.Join(us.baseDir, id)
	// A cached identity cannot prove the file is still readable or present.
	_, identityErr := u5ReadIdentityFile(dir)
	if errors.Is(identityErr, fs.ErrNotExist) {
		// A dangling identity link is not an absent identity.
		if _, statErr := os.Lstat(filepath.Join(dir, "meta.json")); !errors.Is(statErr, fs.ErrNotExist) {
			return nil, 0, errors.Join(identityErr, statErr)
		}
	}
	identityUnreadable := identityErr != nil && !errors.Is(identityErr, fs.ErrNotExist)
	us.archiveMu.Lock()
	store := us.archives[id]
	us.archiveMu.Unlock()
	if store == nil {
		if identityUnreadable {
			return nil, 0, identityErr
		}
		return nil, 0, nil // no existing archive can have a cut
	}
	select {
	case <-store.opened:
		if store.openErr != nil {
			return nil, 0, store.openErr
		}
	default: // first open cannot have admitted a cut yet
		if identityUnreadable {
			return nil, 0, identityErr
		}
		return nil, 0, nil
	}
	compatible := identityErr != nil && store.modelWriteWithoutIdentity && store.hasExistingArchive()
	s := us.saver
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.chats[store]
	if state != nil && state.failure != nil {
		return nil, 0, state.failure
	}
	if !compatible && (identityUnreadable || identityErr != nil && state != nil && state.accepted != state.confirmed) {
		return nil, 0, identityErr // an unverified destination cannot hide pending work
	}
	if state == nil || state.accepted == state.confirmed {
		return nil, 0, nil
	}
	cut := state.accepted
	state.waiters[cut]++
	return state, cut, nil
}

type drainedChat struct {
	us    *UnifiedStore
	store *ArchiveDayStore
	owner *chatHistoryOwner
	shard *sessionLockHandle
	gate  *sync.Mutex
}

func (h *drainedChat) unlock() {
	h.gate.Unlock()
	h.shard.Unlock()
	h.owner.mu.Unlock()
}

// Before any destructive change, drain canonical work outside the owner,
// shard and gate. Retention also lets queued pages record their occurrences
// before rolling files can disappear. Whole-chat deletion can discard pages.
func (us *UnifiedStore) lockDrainedChat(id string, observed os.FileInfo, preservePages bool) (*drainedChat, error) {
	store, err := us.archiveStore(id)
	if err != nil {
		return nil, err
	}
	owner, gate := us.historyOwner(id), us.backend.chatGate(id)
	for {
		state, cut, wait, err := us.saver.captureOutstanding(store)
		if err != nil {
			return nil, err
		}
		if wait {
			if waitErr := us.saver.wait(context.Background(), state, cut); waitErr != nil {
				return nil, waitErr
			}
			continue
		}
		owner.mu.Lock()
		shard := us.lockSession(id)
		gate.Lock()
		h := &drainedChat{us: us, store: store, owner: owner, shard: shard, gate: gate}
		current, err := os.Stat(filepath.Join(us.baseDir, id))
		if err != nil {
			h.unlock()
			return nil, err
		}
		if store.removed.Load() || !os.SameFile(observed, current) {
			h.unlock()
			return nil, fs.ErrNotExist
		}
		us.saver.mu.Lock()
		quiet := state.accepted == state.confirmed && state.failure == nil
		work := state.page
		if !preservePages || us.saver.closed {
			work = nil
		}
		us.saver.mu.Unlock()
		if quiet && work == nil {
			return h, nil
		}
		h.unlock()
		if quiet && work != nil {
			<-work.done
			if work.err != nil && !historyIndexStateFailure(work.err) {
				return nil, work.err
			}
		}
	}
}

// Forget only after directory removal succeeded and while this identity's
// owner, shard and gate still exclude write admission and publication.
func (h *drainedChat) forget() {
	us, store := h.us, h.store
	id := store.sessionID
	store.removed.Store(true)
	us.backend.kept.drop(store)
	us.saver.mu.Lock()
	if state := us.saver.chats[store]; state != nil {
		state.finishPage(fs.ErrNotExist)
		delete(us.saver.chats, store)
	}
	us.saver.mu.Unlock()
	us.archiveMu.Lock()
	delete(us.archives, id)
	us.archiveMu.Unlock()
	us.historyMu.Lock()
	delete(us.historyOwners, id)
	us.historyMu.Unlock()
}

func (s *chatSaver) captureOutstanding(store *ArchiveDayStore) (*pendingChatSave, uint64, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if store.removed.Load() {
		return nil, 0, false, fs.ErrNotExist
	}
	state := s.stateLocked(store)
	if state.failure != nil {
		return nil, 0, false, state.failure
	}
	cut := state.accepted
	if cut <= state.confirmed {
		// Removal still needs this state to recheck the cut and queued pages
		// after taking the owner, shard and gate.
		return state, cut, false, nil
	}
	state.waiters[cut]++
	return state, cut, true, nil
}
