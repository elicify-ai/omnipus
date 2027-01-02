package agent

import (
	"context"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// Only explicit own-turn writes use this option. It never follows a turn
// into its routing destination, a person-input write or a later finalizer.
func (ts *turnState) chatWriteContext(ctx context.Context, destination string) context.Context {
	if !ts.saveBoundaryPassed.Load() {
		return ts.toolChatWriteContext(ctx, destination)
	}
	return ctx
}

// An already-dispatched native tool may write its valid receipt after the
// first terminal cut. It must neither join that cut nor wait for its own.
func (ts *turnState) toolChatWriteContext(ctx context.Context, destination string) context.Context {
	if ts.nativeChatWrites.Load() && destination != "" && destination == ts.transcriptSessionID {
		return session.WithTurnWaitsLater(ctx)
	}
	return ctx
}

func (ts *turnState) modelChatWriteContext(ctx context.Context, store session.ContextWindowStore) context.Context {
	if own, ok := store.(*session.UnifiedStore); ok && own == ts.transcriptStore &&
		(ts.sessionKey == ts.transcriptSessionID || sessionIDFromScopeKey(ts.sessionKey) == ts.transcriptSessionID) {
		return ts.chatWriteContext(ctx, ts.transcriptSessionID)
	}
	return ctx
}

func (ts *turnState) appendOwnTurnTranscript(entry session.TranscriptEntry) error {
	ctx := ts.chatWriteContext(context.Background(), ts.transcriptSessionID)
	_, err := ts.transcriptStore.AppendTranscriptAddressedContext(ctx, ts.transcriptSessionID, entry)
	return err
}

// Only the turn's finalizer calls this. done and turn.end run in the same
// goroutine; whichever is first closes the opt-in and captures the cut.
func (ts *turnState) confirmTurnSave() (err error, first bool) {
	if ts.saveBoundaryPassed.Swap(true) {
		return ts.saveBoundaryErr, false
	}
	if ts.transcriptStore != nil && ts.transcriptSessionID != "" {
		ts.saveBoundaryErr = ts.transcriptStore.WaitSavedIfPresent(context.Background(), ts.transcriptSessionID)
	}
	return ts.saveBoundaryErr, true
}

func (ts *turnState) applySaveFailure(result *turnResult, runErr *error, err error) {
	if err == nil {
		return
	}
	ts.markTurnFailed()
	result.finalContent = ""
	result.turnFailed = true
	result.status = TurnEndStatusError
	result.stopped = false
	if *runErr == nil || session.IsChatSaveRefused(err) && !session.IsChatSaveRefused(*runErr) {
		*runErr = &messageNotSavedError{role: "assistant", cause: err}
	}
}

type streamerChatSaveBoundary interface {
	SetChatSaveBoundary(store *session.UnifiedStore, owner string, earlier bool, wait func() error)
}

func (ts *turnState) bindStreamerChatSave(s streamerChatSaveBoundary) {
	// A refusal this turn already reported needs no second notice at done.
	earlier := ts.saveBoundaryPassed.Load() || ts.saveRefusalReported.Load()
	s.SetChatSaveBoundary(ts.transcriptStore, ts.transcriptSessionID, earlier, func() error {
		ts.liveSaveWaiting.Store(true)
		defer ts.liveSaveWaiting.Store(false)
		err, _ := ts.confirmTurnSave()
		return err
	})
}

func (ts *turnState) addOwnTurnModelMessage(msg providers.Message) error {
	if store, ok := ts.agent.Sessions.(*session.UnifiedStore); ok {
		return store.AddFullMessageContext(ts.modelChatWriteContext(context.Background(), store), ts.sessionKey, msg)
	}
	return ts.agent.Sessions.AddFullMessage(ts.sessionKey, msg)
}

// steeredAfterTurnSaveTestHook pauses only the calling turn, not the saver.
// It runs after confirmation, before turn.end and upward completion.
var steeredAfterTurnSaveTestHook func(sessionID string, captured, waiting bool)

func (al *AgentLoop) confirmBeforeTurnEnd(ts *turnState, status *TurnEndStatus, result *turnResult, runErr *error) {
	if hook, sessionID := steeredAfterTurnSaveTestHook, ts.opts.SteeredSessionID; hook != nil && sessionID != "" {
		defer func() {
			wait := result.steeredDescendants
			captured := wait != nil && wait.err == nil
			hook(sessionID, captured, captured && wait.waiting)
		}()
	}
	ts.mu.RLock()
	_, streamerOwnsSave := ts.lastStreamer.(streamerChatSaveBoundary)
	ts.mu.RUnlock()
	// For a live stream, done is the chat's terminal frame. Its finalizer
	// writes the answer and exit notices before capturing the only save cut.
	// Keep turn.end in its existing position for internal bookkeeping.
	if streamerOwnsSave && !ts.abandoned.Load() && ts.transcriptStore != nil && ts.transcriptSessionID != "" {
		return
	}
	err, first := ts.confirmTurnSave()
	if err == nil {
		return
	}
	if first && !session.IsChatSaveRefused(*runErr) {
		al.reportSessionSaveFailure(ts, err)
	}
	ts.applySaveFailure(result, runErr, err)
	*status = TurnEndStatusError
}

// A late strict write does not rewrite the end signal, but it must still
// report the refusal and prevent a later result from claiming success.
func (ts *turnState) noteLateSaveRefusal(role string, err error) {
	if ts.saveBoundaryPassed.Load() && session.IsChatSaveRefused(err) {
		ts.lateSaveRefusal.CompareAndSwap(nil, &messageNotSavedError{role: role, cause: err})
	}
}

func (al *AgentLoop) finishFallbackNotes(ts *turnState, result *turnResult, runErr *error) {
	if refusal := ts.lateSaveRefusal.Load(); refusal != nil {
		if ts.saveBoundaryErr == nil && !session.IsChatSaveRefused(*runErr) {
			al.reportSessionSaveFailure(ts, refusal)
		}
		ts.applySaveFailure(result, runErr, refusal)
	}
	err := ts.writePendingFallbackNotes()
	if err == nil {
		return
	}
	if ts.saveBoundaryErr == nil && !session.IsChatSaveRefused(*runErr) {
		al.reportSessionSaveFailure(ts, &messageNotSavedError{role: "system", cause: err})
	}
	ts.applySaveFailure(result, runErr, err)
}
