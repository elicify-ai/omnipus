package session

import (
	"context"
	"errors"
	"io/fs"

	"github.com/elicify-ai/omnipus/pkg/memory"
)

// ContextWindowStore is the error-returning checkpoint seam. It is separate
// from the legacy fire-and-forget session interface, not a second archive.
type ContextWindowStore interface {
	// WindowView is the bounded snapshot (live slots, anchor, turn counters).
	WindowView(ctx context.Context, key string) (WindowView, error)
	// AppendModelMessage is the checked append: producer-chosen membership,
	// trusted source and, for a tool result, the issuing assistant's address.
	AppendModelMessage(ctx context.Context, key string, in ModelAppend) (ModelSlot, WindowView, error)
	// PlaceSavedInput places a saved chat-only input into model order once.
	PlaceSavedInput(ctx context.Context, key string, source ArchiveAddress) (ModelSlot, WindowView, error)
	// ReadModelSlots streams the slots with ordinals in [from, to] through the
	// ordinal index, with each slot's literal stored model_message JSON.
	ReadModelSlots(ctx context.Context, key string, from, to int, fn func(ModelSlot, []byte) error) error

	CommitWindow(ctx context.Context, key string, before, after memory.WindowState) error
	RestoreWindow(ctx context.Context, key string, before, after memory.WindowState) error
	RollbackWindow(ctx context.Context, key string, start memory.WindowState) error
}

func (us *UnifiedStore) CommitWindow(ctx context.Context, key string, before, after memory.WindowState) error {
	return us.commitChatWindow(ctx, key, before, after, false)
}

func (us *UnifiedStore) RestoreWindow(ctx context.Context, key string, before, after memory.WindowState) error {
	return us.commitChatWindow(ctx, key, before, after, true)
}

func (us *UnifiedStore) commitChatWindow(ctx context.Context, key string, before, after memory.WindowState, restore bool) error {
	// Own-turn checkpoints and compensation remain opt-in. A strict clear
	// or restore drains the previous cut before changing its window.
	waitsLater := ctx.Value(turnWaitsLaterOptionKey{}) == true
	w, err := us.beginModelWrite(ctx, key, false, !waitsLater)
	if err != nil {
		return err
	}
	return w.finish(ctx, us.backend.commitWindowLocked(key, before, after, restore, &w.batch))
}

func (us *UnifiedStore) RollbackWindow(ctx context.Context, key string, start memory.WindowState) error {
	// Take-back is protected even when invoked during a running turn.
	ctx = context.WithValue(ctx, turnWaitsLaterOptionKey{}, false)
	w, err := us.beginModelWrite(ctx, key, false, true)
	if err != nil {
		return err
	}
	return w.finish(ctx, us.backend.rollbackWindowLocked(key, start, &w.batch))
}

func (us *UnifiedStore) WindowView(ctx context.Context, key string) (WindowView, error) {
	if err := ctx.Err(); err != nil {
		return WindowView{}, err
	}
	store, err := us.openArchiveForUse(owningSessionID(key))
	if err != nil {
		return WindowView{}, err
	}
	gate := us.backend.chatGate(key)
	gate.Lock()
	if saveErr := us.saver.failure(store); saveErr != nil {
		defer gate.Unlock()
		var refusal *chatSaveRefusedError
		if errors.As(saveErr, &refusal) && !refusal.windowRepair {
			// A normal refused save leaves a usable confirmed window. A
			// refused read repair never established that window as usable.
			return us.backend.viewLocked(key, nil, true)
		}
		return WindowView{}, saveErr
	}
	if !us.saver.enterWriter() {
		gate.Unlock()
		return WindowView{}, errChatStorageClosing
	}
	var batch chatSaveBatch
	view, err := us.backend.viewLocked(key, &batch, true)
	if err != nil || batch.empty() {
		us.saver.leaveWriter()
		gate.Unlock()
		return view, err
	}
	// A WindowView batch can only contain the older image's replacement.
	batch.repairWindow = true
	state, cut, err := us.saver.admit(store, batch, true)
	us.saver.leaveWriter()
	gate.Unlock()
	if err != nil {
		return WindowView{}, err
	}
	if err := us.saver.wait(ctx, state, cut); err != nil {
		return WindowView{}, err
	}
	return view, nil
}

func (us *UnifiedStore) AppendModelMessage(ctx context.Context, key string, in ModelAppend) (ModelSlot, WindowView, error) {
	w, err := us.beginModelWrite(ctx, key, true, false)
	if err != nil {
		return ModelSlot{}, WindowView{}, err
	}
	slot, view, err := us.backend.appendModelAndViewLocked(key, in, &w.batch)
	if err = w.finish(ctx, err); err != nil {
		return ModelSlot{}, WindowView{}, err
	}
	return slot, view, nil
}

func (us *UnifiedStore) PlaceSavedInput(ctx context.Context, key string, source ArchiveAddress) (ModelSlot, WindowView, error) {
	sessionID := owningSessionID(key)
	w, err := us.beginExistingArchiveWrite(ctx, key)
	if err != nil {
		return ModelSlot{}, WindowView{}, err
	}
	fromOrdinal, indexed, err := us.savedInputFromOrdinalLocked(sessionID, source)
	if err != nil {
		w.unlock()
		return ModelSlot{}, WindowView{}, err
	}
	if !indexed {
		fromOrdinal = 0
	}
	slot, view, err := us.backend.placeSavedInputLocked(key, source, fromOrdinal, &w.batch)
	if saveErr := w.finish(context.Background(), err); saveErr != nil && !errors.Is(saveErr, ErrAlreadyConsumed) {
		return ModelSlot{}, WindowView{}, saveErr
	}
	if indexed {
		h := us.lockSession(sessionID)
		defer h.Unlock()
		if w.store.removed.Load() {
			return ModelSlot{}, WindowView{}, fs.ErrNotExist
		}
		if _, metaErr := us.readMetaLocked(sessionID); metaErr != nil && !w.store.hasExistingArchive() {
			return ModelSlot{}, WindowView{}, metaErr
		}
		if retireErr := us.retireSavedInputByAddressLocked(sessionID, source); retireErr != nil {
			return slot, view, errors.Join(err, retireErr)
		}
	}
	return slot, view, err
}

func (us *UnifiedStore) ReadModelSlots(ctx context.Context, key string, from, to int, fn func(ModelSlot, []byte) error) error {
	return us.backend.ReadModelSlots(ctx, key, from, to, fn)
}
