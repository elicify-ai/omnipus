package agent

// M11 oracle: CA F4, 7 Dec 15:07Z (coordination d2cefe8f), and Q1 A:
// a failed engine notice save in the redirect-answering turn reports exactly
// one messageNotSavedError before the error turn-end and held-Stop ending.
// The two-step notice comes from tool-iteration-limit-spec.md::Tool-limit message.
// This row isolates the actual report, not gateway/socket or durable-error replay.
//
// Repair NEVER depends on the report. The matching answering turn_end event
// repairs the real obstruction even when M11 removes reportSessionSaveFailure.
// The report count is checked after the end/repair barrier and non-transcript
// task drain, before any transcript read; the chat's saved lines are read only
// after it.
// Existing F4 and O5 deliberately remain unchanged; their report-triggered
// repairs and earlier transcript reads do not supply this row's oracle.

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/require"
)

func TestL4NoticeSaveFailure_ReportsExactlyOnceBeforeAnyTranscriptRead(t *testing.T) {
	control := ho3PlainStopEndingControl(t)
	oldHook := naturalExitSteeringPollTestHook
	t.Cleanup(func() { naturalExitSteeringPollTestHook = oldHook })
	worker := &l4RowsLimitWorker{reWorker: newREWorker(0)}
	al, ji := newGoalLoopTestLoop(t, worker, func(cfg *config.Config) {
		cfg.Agents.Defaults.MaxToolIterations = 2 // two real steps, one answering turn
		cfg.Sandbox.ToolPolicies["tool_limit_test_tool"] = "allow"
	})
	ho3WireTaskRedirectDeps(t, al)
	al.RegisterTool(&toolLimitTestTool{})
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "M11 report row must not call the Judge"}
	ji.Provider = judge
	tk := newRunLoopTask(t, al, nil)
	roundBefore := taskGoalRecordOf(t, tk.ID).Round

	var mu sync.Mutex
	var events []Event
	var restore func() error
	var armErr, restoreErr error
	var faultSID, answeringTurnID string
	armed, ended := false, false
	repairs := 0
	answerEnded := make(chan struct{})
	t.Cleanup(func() {
		al.Close() // drain before replacing the event tap or restoring the hook
		mu.Lock()
		defer mu.Unlock()
		if restore != nil {
			require.NoError(t, restore(), "M11 cleanup: rename-only repair preserves both fault objects")
		}
		al.SetEventSyncTap(nil)
	})
	al.SetEventSyncTap(func(event Event) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, event) // observation only: no session_save-triggered repair
		if p, ok := event.Payload.(TurnEndPayload); ok && event.Kind == EventKindTurnEnd &&
			armed && p.SessionID == faultSID && !ended {
			answeringTurnID = event.Meta.TurnID
			if restore != nil {
				restoreErr = restore() // independent of whether any error report was emitted
				repairs++
			}
			ended = true
			close(answerEnded)
		}
	})
	naturalExitSteeringPollTestHook = func() {
		if worker.callCount() != 3 { // initial request plus two answering tool steps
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
		faultSID = running.SessionID
		restore, armErr = l4F4BlockTranscript(filepath.Join(al.GetSessionStore().BaseDir(), faultSID, "transcript.jsonl"))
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
	require.True(t, found, "M11 arrange: actual answering call has the instruction")
	require.Equal(t, ho3RedirectInstruction, instruction, "M11 / US-1: the failing notice belongs to the redirect answer")
	select {
	case <-answerEnded:
	case <-time.After(20 * time.Second):
		t.Fatal("M11 instrument: answering turn_end barrier not reached; this is not a report-count kill")
	}
	// This helper reads only task/goal state and joins task goroutines. It does
	// not read the transcript. Its implementation is part of the frozen input.
	ho3RequirePlainStopEnding(t, al, tk, control, judge, roundBefore)

	mu.Lock()
	captured := append([]Event(nil), events...)
	wasArmed, wasEnded, armFailure, repairFailure := armed, ended, armErr, restoreErr
	turnID, repairedSID, repairCount := answeringTurnID, faultSID, repairs
	mu.Unlock()
	require.True(t, wasArmed, "M11 instrument: actual natural exit armed the real append fault")
	require.NoError(t, armFailure, "M11 instrument: append obstruction positively probed with PathError")
	require.True(t, wasEnded, "M11 instrument: answering turn_end observed independently of the report")
	require.Equal(t, 1, repairCount, "M11 instrument: exactly one turn_end-triggered repair, even with no report")
	require.NoError(t, repairFailure, "M11 instrument: independent rename-only repair succeeded")
	require.Equal(t, sid, repairedSID, "M11 instrument: same answering session was faulted and repaired")
	require.NotEmpty(t, turnID, "M11 instrument: actual answering turn identity from turn_end")
	require.Equal(t, 3, worker.callCount(), "M11 / Q1 A: initial request plus two answering steps, no restart")

	reportIndexes, endIndexes := []int{}, []int{}
	statuses := []TurnEndStatus{}
	for index, event := range captured {
		if event.Meta.TurnID != turnID {
			continue
		}
		if p, ok := event.Payload.(ErrorPayload); ok && event.Kind == EventKindError && p.Stage == "session_save" {
			reportIndexes = append(reportIndexes, index)
		}
		if p, ok := event.Payload.(TurnEndPayload); ok && event.Kind == EventKindTurnEnd {
			endIndexes = append(endIndexes, index)
			statuses = append(statuses, p.Status)
		}
	}
	t.Logf("M11 REPORT ORACLE REACHED: report_count=%d repair=turn_end transcript_helper_reads=0", len(reportIndexes))
	require.Equal(t, 1, len(reportIndexes), "M11 / CA F4 15:07Z: exactly one save-failure report before any transcript read")
	report, ok := captured[reportIndexes[0]].Payload.(ErrorPayload)
	require.True(t, ok, "M11 instrument: the captured save-failure report must have ErrorPayload type")
	require.Equal(t, wu22NoFinalReplyNotice, report.Message,
		"notifications spec §13.8.5 row B21: the turn ended without a final reply")
	// CA 20:20Z a5836b48: require one session_save report and error end, not an implementation-specific Code.
	require.Equal(t, sid, report.SessionID, "M11 / F4: report addresses the actual answering session")
	require.Equal(t, []TurnEndStatus{TurnEndStatusError}, statuses, "M11 / CA F4: answering turn ends error")
	require.Greater(t, endIndexes[0], reportIndexes[0], "M11 / CA F4: save failure reported before the answering turn ends")

	// The fault stays on until the answering turn ends, so that turn's own line
	// cannot be written here; the two redirect tests check it.
	entries, err := al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err, "M11: the chat is read after the report checks")
	requireRedirectSaveFailureLines(t, entries, turnID, false)
}
