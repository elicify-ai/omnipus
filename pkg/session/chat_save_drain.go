package session

import (
	"context"
	"errors"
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
	if _, err := us.readMetaLocked(id); err != nil {
		return nil, 0, err
	}
	return us.saver.admit(store, chatSaveBatch{}, true)
}

// lockDrainedChat returns the identity shard only when no admitted work can
// still change the archive. Same-chat writes in the wait/retake gap require a
// new cut, as opposed to a fixed-cut turn acknowledgement.
func (us *UnifiedStore) lockDrainedChat(id string) (*sessionLockHandle, error) {
	meta, err := us.GetMeta(id)
	if err != nil {
		return nil, err
	}
	store, err := us.openArchiveForUse(id)
	if err != nil {
		return nil, err
	}
	for {
		h := us.lockSession(id)
		current, readErr := us.readMetaLocked(id)
		if readErr != nil || !meta.CreatedAt.Equal(current.CreatedAt) {
			h.Unlock()
			if readErr != nil {
				return nil, readErr
			}
			return nil, errors.New("chat changed while waiting for its save")
		}
		store.hadIdentity = true
		state, cut, wait, captureErr := us.saver.captureOutstanding(store)
		if captureErr == nil && !wait {
			return h, nil
		}
		h.Unlock()
		if captureErr != nil {
			return nil, captureErr
		}
		if waitErr := us.saver.wait(context.Background(), state, cut); waitErr != nil {
			return nil, waitErr
		}
	}
}

func (s *chatSaver) captureOutstanding(store *ArchiveDayStore) (*pendingChatSave, uint64, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.stateLocked(store)
	if state.failure != nil {
		return nil, 0, false, state.failure
	}
	cut := state.accepted
	if cut <= state.confirmed {
		return nil, 0, false, nil
	}
	state.waiters[cut]++
	return state, cut, true, nil
}
