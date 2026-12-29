package agent

// F4 oracle: CA 7 Dec 15:07Z, coordination d2cefe8f, plus Q1 A and the
// 13:57Z limit ruling. An answering turn's own system-notice write fails:
// report the existing message-not-saved error, end the turn error, then apply
// the held Stop. Do not recover synthetic answer text through a second save.
// This row is an expected-GREEN control on 959ed524 as well as 0fc6e096:
// the former executor saved a second answer only on a successful turn.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/require"
)

// A real file-to-directory fault works even when the runner is root. Both
// original bytes and the obstruction survive by rename; nothing is deleted.
func l4F4BlockTranscript(path string) (func() error, error) {
	saved, blocked := path+".l4-f4-saved", path+".l4-f4-blocked"
	if err := os.Rename(path, saved); err != nil {
		return nil, fmt.Errorf("preserve transcript: %w", err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		return nil, errors.Join(err, os.Rename(saved, path))
	}
	var once sync.Once
	var restoreErr error
	restore := func() error {
		once.Do(func() {
			if err := os.Rename(path, blocked); err != nil {
				restoreErr = err
				return
			}
			restoreErr = os.Rename(saved, path)
		})
		return restoreErr
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if f != nil {
		if closeErr := f.Close(); closeErr != nil {
			return restore, closeErr
		}
	}
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) {
		return restore, fmt.Errorf("instrument: append to obstruction must fail with PathError, got %w", err)
	}
	return restore, nil
}

func TestL4AnswerSaveFailure_NoticeErrorIsReportedBeforeHeldStopWithoutFallbackAnswer(t *testing.T) {
	control := ho3PlainStopEndingControl(t)
	oldHook := naturalExitSteeringPollTestHook
	t.Cleanup(func() { naturalExitSteeringPollTestHook = oldHook })
	worker := &l4RowsLimitWorker{reWorker: newREWorker(0)}
	al, ji := newGoalLoopTestLoop(t, worker, func(cfg *config.Config) {
		cfg.Agents.Defaults.MaxToolIterations = 2 // two real tool steps in the single answering turn
		cfg.Sandbox.ToolPolicies["tool_limit_test_tool"] = "allow"
	})
	ho3WireTaskRedirectDeps(t, al)
	al.RegisterTool(&toolLimitTestTool{})
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "F4 must not call the Judge"}
	ji.Provider = judge
	tk := newRunLoopTask(t, al, nil)
	roundBefore := taskGoalRecordOf(t, tk.ID).Round

	var mu sync.Mutex
	var events []Event
	var restore func() error
	var armErr, restoreErr error
	armed, restored := false, false
	// Register before execution. Close joins the loop before changing its tap
	// or restoring the global hook (the hook cleanup was registered first).
	t.Cleanup(func() {
		al.Close()
		mu.Lock()
		defer mu.Unlock()
		if restore != nil {
			require.NoError(t, restore(), "F4 cleanup: restore transcript without deleting the obstruction")
		}
		al.SetEventSyncTap(nil)
	})
	al.SetEventSyncTap(func(event Event) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, event)
		if p, ok := event.Payload.(ErrorPayload); ok && event.Kind == EventKindError && p.Stage == "session_save" && restore != nil && !restored {
			// Report-time repair makes any forbidden fallback observable: later
			// classified-error/goal rows and a bad second save can all persist.
			restoreErr = restore()
			restored = true
		}
	})
	naturalExitSteeringPollTestHook = func() {
		if worker.callCount() != 3 { // original call + configured two answering tool steps
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if armed {
			return
		}
		armed = true
		running, err := al.taskStore.Get(tk.ID)
		if err != nil {
			armErr = err
			return
		}
		restore, armErr = l4F4BlockTranscript(filepath.Join(al.GetSessionStore().BaseDir(), running.SessionID, "transcript.jsonl"))
	}

	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))
	worker.awaitCall(t, 1, 10*time.Second)
	running, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	sid := running.SessionID
	require.NotEmpty(t, sid)
	require.NoError(t, al.RedirectSteeredSession(context.Background(), sid,
		steer.Principal{Kind: steer.PrincipalKindHuman, ID: ho3PersonID}, ho3RedirectInstruction))
	answer := worker.awaitCall(t, 2, 20*time.Second)
	instruction, found := ho3LatestRealUserMessage(answer)
	require.True(t, found, "F4 arrange: actual answering request has a user instruction")
	require.Equal(t, ho3RedirectInstruction, instruction, "F4 / US-1: the failing turn answers the redirect")
	ho3RequirePlainStopEnding(t, al, tk, control, judge, roundBefore)
	waitForGoalOutcomeEntry(t, al.GetSessionStore(), sid)
	require.Equal(t, 3, worker.callCount(), "F4 / Q1 A: original request plus two tool steps, no restart")

	mu.Lock()
	captured := append([]Event(nil), events...)
	wasArmed, wasRestored, armFailure, repairFailure := armed, restored, armErr, restoreErr
	mu.Unlock()
	require.True(t, wasArmed, "F4 instrument: reached the answering turn's natural exit after all tool writes")
	require.NoError(t, armFailure, "F4 instrument: install and positively probe the real filesystem fault")
	require.True(t, wasRestored, "F4: the real save-failure report reached the observation boundary")
	require.NoError(t, repairFailure, "F4 instrument: writer is usable again before any fallback could be saved")

	saveIndexes, saveTurnID := []int{}, ""
	for i, event := range captured {
		if p, ok := event.Payload.(ErrorPayload); ok && event.Kind == EventKindError && p.Stage == "session_save" {
			saveIndexes = append(saveIndexes, i)
			saveTurnID = event.Meta.TurnID
			require.Equal(t, wu22NoFinalReplyNotice, p.Message,
				"notifications spec §13.8.5 row B21: the fixed sentence, not raw filesystem detail")
			// CA 20:55Z 28c3fdbe: require the session_save report and error end, not a translated Code.
		}
	}
	require.Len(t, saveIndexes, 1, "F4 / CA 15:07Z: exactly one actual reportSessionSaveFailure notification")
	require.NotEmpty(t, saveTurnID, "F4: save report identifies its answering turn")
	statuses, endIndexes := []TurnEndStatus{}, []int{}
	for i, event := range captured {
		if p, ok := event.Payload.(TurnEndPayload); ok && event.Kind == EventKindTurnEnd && event.Meta.TurnID == saveTurnID {
			statuses = append(statuses, p.Status)
			endIndexes = append(endIndexes, i)
		}
	}
	require.Equal(t, []TurnEndStatus{TurnEndStatusError}, statuses, "F4 / CA 15:07Z: answering turn ends error, never completed")
	require.Greater(t, endIndexes[0], saveIndexes[0], "F4: save failure is reported before that turn ends")

	entries, err := al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err, "F4: read real persisted chat after repair and held-Stop ending")
	classified, outcomeIndex := []int{}, -1
	notices, assistantCopies := 0, 0
	for i, entry := range entries {
		if entry.Status == "error" && entry.TurnID == saveTurnID {
			classified = append(classified, i)
		}
		if entry.SystemSubtype == session.SystemSubtypeGoalOutcome {
			outcomeIndex = i
		}
		if entry.Role == "system" && entry.Content == specToolLimitMessage {
			notices++
		}
		if entry.Role == "assistant" && strings.Contains(entry.Content, specToolLimitMessage) {
			assistantCopies++
		}
	}
	require.Len(t, classified, 1, "F4: exactly one saved error line for the turn")
	require.Equal(t, wu22NoFinalReplyNotice, entries[classified[0]].Content,
		"notifications spec §13.8.5 row B21: the saved error line")
	requireRedirectSaveFailureLines(t, entries, saveTurnID, true)
	require.Greater(t, outcomeIndex, classified[0], "F4 / Q1 A: reported failure precedes the held-Stop goal outcome")
	require.Equal(t, 0, notices, "F4: failed engine notice write did not persist its unsaved text")
	require.Equal(t, 0, assistantCopies, "F4 / CA 15:07Z: no fallback assistant copy, even after the writer is repaired")
}
