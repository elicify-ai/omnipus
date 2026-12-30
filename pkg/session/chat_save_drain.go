package session

import (
	"context"
	"errors"
	"time"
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

func (s *chatSaver) finishWithin(allowance time.Duration) bool {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.signal()
	timer := time.NewTimer(allowance)
	defer timer.Stop()
	select {
	case <-s.done:
		return true
	case <-timer.C:
		return false
	}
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
	store, err := us.archiveStore(id)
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
		us.saver.mu.Lock()
		state := us.saver.stateLocked(store)
		cut, confirmed, failure := state.accepted, state.confirmed, state.failure
		if failure == nil && cut > confirmed {
			state.waiters[cut]++
		}
		us.saver.mu.Unlock()
		if failure == nil && cut <= confirmed {
			return h, nil
		}
		h.Unlock()
		if failure != nil {
			return nil, failure
		}
		if waitErr := us.saver.wait(context.Background(), state, cut); waitErr != nil {
			return nil, waitErr
		}
	}
}
