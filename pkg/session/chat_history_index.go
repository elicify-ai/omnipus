package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

const chatHistoryRecoveryMaxItems = 64
const ChatHistoryIndexDirectory = ".chat-history"
const ChatHistoryIndexFormatVersion = 1

type chatHistoryReconcileResult struct {
	ObservedItems, AppliedItems, ArchiveRecords, DispositionRecords, ExpiredPartitions int
	Published, more                                                                    bool
	IndexGeneration, RetentionGeneration                                               string
}

// historyFailureReason is the public reason of a derived-index failure. It
// never exposes the private cause to a caller.
func historyFailureReason(err error) string {
	var unavailable *ChatHistoryUnavailableError
	if errors.As(err, &unavailable) {
		return unavailable.Reason
	}
	return "unknown"
}

// historyFailureCause is the mechanism of a derived-index failure: a catalog
// check, a storage error. It carries no record content.
func historyFailureCause(err error) string {
	if cause := errors.Unwrap(err); cause != nil {
		return cause.Error()
	}
	return err.Error()
}

// CheckChatHistoryReadiness validates the derived baseline and bounded suffix
// without preparing or claiming that a public history page was loaded. The
// gateway uses it for journal-only control catch-up. It is a demand path: an
// index too far behind for the bounded catch-up may self-heal here.
func (us *UnifiedStore) CheckChatHistoryReadiness(ctx context.Context, sessionID string) error {
	_, err := us.reconcileChatHistoryIndexOnDemand(ctx, sessionID)
	return err
}

// reconcileChatHistoryIndex is the non-healing bounded reconcile used by boot
// and the retention sweep: it never rebuilds an index.
func (us *UnifiedStore) reconcileChatHistoryIndex(ctx context.Context, sessionID string) (chatHistoryReconcileResult, error) {
	return us.reconcileChatHistoryIndexWith(ctx, sessionID, false)
}

// reconcileChatHistoryIndexOnDemand is the user-demand variant (readiness and
// page reads): a catchup_limit failure may trigger one bounded self-heal.
func (us *UnifiedStore) reconcileChatHistoryIndexOnDemand(ctx context.Context, sessionID string) (chatHistoryReconcileResult, error) {
	return us.reconcileChatHistoryIndexWith(ctx, sessionID, true)
}

func (us *UnifiedStore) reconcileChatHistoryIndexWith(ctx context.Context, sessionID string, heal bool) (chatHistoryReconcileResult, error) {
	if err := validateSessionID(sessionID); err != nil {
		return chatHistoryReconcileResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return chatHistoryReconcileResult{}, err
	}
	store, err := us.openArchiveForUse(sessionID)
	if err != nil {
		return chatHistoryReconcileResult{}, err
	}
	us.saver.mu.Lock()
	state := us.saver.stateLocked(store)
	us.saver.mu.Unlock()
	owner := us.historyOwner(sessionID)
	var runtime *pageSaveRuntime
	for {
		if waitErr := us.saver.waitLivePages(ctx, state); waitErr != nil {
			return chatHistoryReconcileResult{}, waitErr
		}
		owner.mu.Lock()
		runtime = us.saver.reserveDemandPage(state, snapshotPageSaveHooks())
		if runtime != nil {
			break
		}
		us.saver.mu.Lock()
		queued := !us.saver.closed && state.page != nil && state.accepted == state.confirmed
		us.saver.mu.Unlock()
		if !queued {
			defer us.unlockHistoryOwner(owner)
			return us.readPublishedPageRoot(ctx, sessionID)
		}
		us.unlockHistoryOwner(owner)
	}
	defer us.unlockHistoryOwner(owner)
	defer owner.logFailure(sessionID)
	defer runtime.release()
	ctx = context.WithValue(ctx, pageSaveKey{}, runtime)
	result, err := us.reconcileHistoryOwned(ctx, sessionID)
	if heal && historyFailureReason(err) == "catchup_limit" {
		if runtime.reservePublication() {
			result, err = us.healChatHistoryOwned(ctx, sessionID, owner, err)
		} else {
			result, err = us.readPublishedPageRoot(ctx, sessionID)
		}
	}
	owner.failure = err
	return result, err
}

// When an owner unlocks, the worker may be waiting to retry a queued page.
func (us *UnifiedStore) unlockHistoryOwner(owner *chatHistoryOwner) {
	owner.mu.Unlock()
	us.saver.signal()
}

func (us *UnifiedStore) initEmptyChatHistoryIndexLocked(sessionID string) error {
	dir := filepath.Join(us.baseDir, sessionID)
	// This entry point is only called by the new-identity publication path.
	// Never replace content or a derived baseline. A verified empty baseline
	// whose identity was never published can resume that same publication.
	info, err := os.Stat(filepath.Join(dir, archiveCurrentFile))
	if err == nil && info.Size() != 0 {
		return errors.New("cannot initialize history over existing content")
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if info, indexErr := os.Lstat(historyIndexPath(dir)); indexErr == nil {
		if !info.IsDir() {
			return errors.New("invalid existing history baseline")
		}
		cp, resumeErr := historyVerifyEmptyUnpublished(dir, sessionID)
		if resumeErr != nil {
			return resumeErr
		}
		return historyPublication(chatHistoryPublicationEvent{SessionID: sessionID, Operation: "create", Point: "empty_checkpoint_ready", IndexGeneration: cp.Generation})
	} else if !errors.Is(indexErr, os.ErrNotExist) {
		return indexErr
	}
	if err = fileutilHistoryEmptyTranscript(dir); err != nil {
		return err
	}
	t, cp, err := historyCreateTree(context.Background(), dir, sessionID)
	if err != nil {
		return err
	}
	defer t.file.Close()
	if err = historyWriteFormat(context.Background(), dir); err != nil {
		return err
	}
	if err = historyPublish(dir, t, &cp, "create", 0); err != nil {
		return err
	}
	return historyPublication(chatHistoryPublicationEvent{SessionID: sessionID, Operation: "create", Point: "empty_checkpoint_ready", IndexGeneration: cp.Generation})
}

func (us *UnifiedStore) reconcileExistingChatHistory(ctx context.Context) error {
	entries, err := os.ReadDir(us.baseDir)
	if err != nil {
		return err
	}
	var failures error
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		sid := e.Name()
		if validateSessionID(sid) != nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(us.baseDir, sid, ChatHistoryIndexDirectory)); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		_, err := us.reconcileChatHistoryIndex(ctx, sid)
		if err != nil && !historyIndexStateFailure(err) {
			failures = errors.Join(failures, err)
		}
	}
	return failures
}

// historyIndexStateFailure reports a per-chat derived-index state failure
// (catchup_limit, index_inconsistent, index_missing). It is local to that
// chat and already reported once per episode by the owner's warning, so the
// boot and retention passes over all chats do not fail because of it. Storage
// and every other error stay returned.
func historyIndexStateFailure(err error) bool {
	switch historyFailureReason(err) {
	case "catchup_limit", "index_inconsistent", "index_missing":
		return true
	}
	return false
}
