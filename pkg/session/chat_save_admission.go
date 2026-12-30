package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

type chatDayRoll struct{ from, to string }

// beginChatWrite takes the identity shard and the chat gate for bounded disk
// writes. It never returns with either lock taken while a cut is awaited.
func (us *UnifiedStore) beginChatWrite(ctx context.Context, key string, dayNeeded bool) (*chatWrite, error) {
	id := owningSessionID(key)
	store, err := us.archiveStore(id)
	if err != nil {
		return nil, err
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h := us.lockSession(id)
		gate := us.backend.chatGate(id)
		gate.Lock()
		w := &chatWrite{us: us, store: store, shard: h}
		if err := us.saver.failure(store); err != nil {
			w.unlock()
			return nil, err
		}
		if _, err := us.readMetaLocked(id); err != nil {
			w.unlock()
			return nil, err
		}
		if store.rolling != nil {
			rolling := store.rolling
			w.unlock()
			select {
			case <-rolling:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if !dayNeeded {
			return w, nil
		}
		mark, err := store.readDayMarkLocked()
		if err != nil {
			w.unlock()
			return nil, err
		}
		day := store.now().UTC().Format(transcriptDayLayout)
		if mark == "" || day <= mark {
			return w, nil
		}
		if err := w.roll(mark, day); err != nil {
			return nil, err
		}
	}
}

type chatWrite struct {
	us      *UnifiedStore
	store   *ArchiveDayStore
	shard   *sessionLockHandle
	batch   chatSaveBatch
	entryID string
}

func (w *chatWrite) unlock() {
	w.us.backend.chatGate(w.store.sessionID).Unlock()
	w.shard.Unlock()
}

func (w *chatWrite) finish(ctx context.Context, writeErr error) error {
	wait := ctx.Value(turnWaitsLaterOptionKey{}) != true || writeErr != nil
	if w.batch.empty() {
		w.unlock()
		return writeErr
	}
	state, cut, err := w.us.saver.admitEntry(w.store, w.batch, wait, w.entryID)
	w.unlock()
	if err != nil {
		return errors.Join(writeErr, err)
	}
	if wait {
		return errors.Join(writeErr, w.us.saver.wait(context.WithoutCancel(ctx), state, cut))
	}
	return writeErr
}

func (w *chatWrite) roll(from, to string) error {
	// Reject an out-of-band collision before asking the worker to do any I/O.
	dir := w.store.dir()
	_, active := os.Stat(filepath.Join(dir, archiveCurrentFile))
	_, rolled := os.Stat(filepath.Join(dir, from+".jsonl"))
	if (active == nil && rolled == nil) || (rolled != nil && !errors.Is(rolled, os.ErrNotExist)) ||
		(active != nil && !errors.Is(active, os.ErrNotExist)) {
		w.unlock()
		return fmt.Errorf("archive: cannot roll day %s without changing existing addresses", from)
	}
	moving := make(chan struct{})
	w.store.rolling = moving
	state, cut, err := w.us.saver.admit(w.store, chatSaveBatch{roll: &chatDayRoll{from, to}}, true)
	w.unlock()
	if err == nil {
		err = w.us.saver.wait(context.Background(), state, cut)
	}
	gate := w.us.backend.chatGate(w.store.sessionID)
	gate.Lock()
	w.store.rolling = nil
	close(moving)
	gate.Unlock()
	return err
}

func (s *chatSaver) confirmRoll(dir string, roll *chatDayRoll) error {
	current, rolled := filepath.Join(dir, archiveCurrentFile), filepath.Join(dir, roll.from+".jsonl")
	if _, err := os.Stat(current); err == nil {
		if _, err := os.Stat(rolled); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("archive: cannot roll day %s: destination is not free", roll.from)
		}
		if err := os.Rename(current, rolled); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// The old mark with an absent active file is a valid intermediate state.
	// A previous process may have performed the rename but not confirmed it.
	if err := s.confirmDirectory(dir); err != nil {
		return err
	}
	return fileutil.WriteFileAtomicConfirmed(filepath.Join(dir, archiveDayMarkFile), []byte(roll.to+"\n"), 0o600, s.syncFile)
}

func (w *chatWrite) appendRecord(rec ArchiveRecord) (ArchiveAddress, error) {
	addr, err := w.store.stageChatRecord(rec, &w.batch)
	if err == nil {
		w.entryID = addr.EntryID
	}
	return addr, err
}

func (w *chatWrite) waitForExisting(ctx context.Context, id string) error {
	state, cut := w.us.saver.entryFence(w.store, id)
	w.unlock()
	return w.us.saver.wait(ctx, state, cut)
}
