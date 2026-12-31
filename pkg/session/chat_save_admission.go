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

type chatWriteIdentity uint8

const (
	chatIdentityRequired chatWriteIdentity = iota
	chatIdentityForModel
	chatIdentityOrArchive
)

// beginChatWrite takes the identity shard and the chat gate for bounded disk
// writes. It never returns with either lock taken while a cut is awaited.
func (us *UnifiedStore) beginChatWrite(ctx context.Context, key string, dayNeeded bool) (*chatWrite, error) {
	return us.beginChatWriteMode(ctx, key, dayNeeded, false, chatIdentityRequired)
}

// The model store also serves task and chat contexts without a persisted
// identity. This does not change the identity requirement of chat mutations.
func (us *UnifiedStore) beginModelWrite(ctx context.Context, key string, dayNeeded, drain bool) (*chatWrite, error) {
	return us.beginChatWriteMode(ctx, key, dayNeeded, drain, chatIdentityForModel)
}

// Addressed archive effects already verify their exact saved target. They
// can append to an existing archive without interpreting chat metadata.
func (us *UnifiedStore) beginExistingArchiveWrite(ctx context.Context, key string) (*chatWrite, error) {
	return us.beginChatWriteMode(ctx, key, true, false, chatIdentityOrArchive)
}

// A protected window change cannot stage its replacement until the earlier
// prefix is confirmed. Recheck the same identity and prefix on every retake.
func (us *UnifiedStore) beginChatWriteMode(ctx context.Context, key string, dayNeeded, drain bool, identityMode chatWriteIdentity) (*chatWrite, error) {
	id := owningSessionID(key)
	var identity *UnifiedMeta
	if drain {
		var err error
		identity, err = us.GetMeta(id)
		if err != nil && (identityMode != chatIdentityForModel || !errors.Is(err, os.ErrNotExist)) {
			return nil, err
		}
	}
	store, err := us.openArchiveForUse(id)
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
		current, metaErr := us.readMetaLocked(id)
		if metaErr != nil {
			legacyModelOnly := identityMode == chatIdentityForModel && errors.Is(metaErr, os.ErrNotExist)
			if !legacyModelOnly && (!dayNeeded || identityMode == chatIdentityRequired || !store.hasExistingArchive()) {
				w.unlock()
				return nil, metaErr
			}
			w.strict = true
		}
		if drain && ((identity == nil) != (current == nil) || identity != nil && !identity.CreatedAt.Equal(current.CreatedAt)) {
			w.unlock()
			return nil, errors.New("chat changed while waiting for its save")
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
		if drain {
			state, cut, wait, captureErr := us.saver.captureOutstanding(store)
			if captureErr != nil || wait {
				w.unlock()
				if captureErr != nil {
					return nil, captureErr
				}
				if waitErr := us.saver.wait(ctx, state, cut); waitErr != nil {
					return nil, waitErr
				}
				continue
			}
		}
		if !us.saver.enterWriter() {
			w.unlock()
			return nil, errChatStorageClosing
		}
		w.writer = true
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
	writer  bool
	strict  bool
}

func (w *chatWrite) unlock() {
	if w.writer {
		w.us.saver.leaveWriter()
	}
	w.us.backend.chatGate(w.store.sessionID).Unlock()
	w.shard.Unlock()
}

func (w *chatWrite) finish(ctx context.Context, writeErr error) error {
	wait := w.strict || ctx.Value(turnWaitsLaterOptionKey{}) != true || writeErr != nil
	if w.batch.empty() {
		w.unlock()
		return writeErr
	}
	if w.batch.archive || w.batch.disposition {
		w.batch.pageHooks = snapshotPageSaveHooks()
	}
	receipt, _ := ctx.Value(chatWriteConfirmationKey{}).(*ChatWriteConfirmation)
	state, cut, err := w.us.saver.admitEntry(w.store, w.batch, wait, w.entryID, receipt)
	if err == nil && w.strict {
		w.store.modelWriteWithoutIdentity = true
	}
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
	if active == nil && rolled == nil {
		w.unlock()
		return fmt.Errorf("archive: cannot roll day %s: destination already exists", from)
	}
	if (rolled != nil && !errors.Is(rolled, os.ErrNotExist)) ||
		(active != nil && !errors.Is(active, os.ErrNotExist)) {
		w.unlock()
		return fmt.Errorf("archive: cannot roll day %s without changing existing addresses", from)
	}
	moving := make(chan struct{})
	w.store.rolling = moving
	state, cut, err := w.us.saver.admit(w.store, chatSaveBatch{roll: &chatDayRoll{from, to}, pageHooks: snapshotPageSaveHooks()}, true)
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

func (s *chatSaver) confirmRoll(store *ArchiveDayStore, roll *chatDayRoll) error {
	if err := store.moveActivePartition(roll.from); err != nil {
		return err
	}
	dir := store.dir()
	// The old mark with an absent active file is a valid intermediate state.
	// A previous process may have performed the rename but not confirmed it.
	if err := s.confirmDirectory(dir); err != nil {
		return err
	}
	return fileutil.WriteFileAtomicConfirmed(filepath.Join(dir, archiveDayMarkFile), []byte(roll.to+"\n"), 0o600, s.syncFile)
}

// Keep path selection and pinning atomic with the rename, but never hold this
// lock while the drive confirms the renamed file or the day mark.
func (s *ArchiveDayStore) moveActivePartition(from string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := s.dir()
	current, rolled := filepath.Join(dir, archiveCurrentFile), filepath.Join(dir, from+".jsonl")
	if _, activeErr := os.Stat(current); activeErr != nil {
		if errors.Is(activeErr, os.ErrNotExist) {
			return nil
		}
		return activeErr
	}
	if _, rolledErr := os.Stat(rolled); !errors.Is(rolledErr, os.ErrNotExist) {
		return fmt.Errorf("archive: cannot roll day %s: destination is not free", from)
	}
	return os.Rename(current, rolled)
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
