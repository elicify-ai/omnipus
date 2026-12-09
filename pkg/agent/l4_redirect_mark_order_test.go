package agent

// CA Q-A (7 Dec 12:42Z) and MC A: first cleanup cannot erase a second
// redirect's mark or end its held task while its answering revive is pending.
// This is the real mark/end/Stop/store boundary, not a second copy of the
// checker's probe. Order b additionally drives the real redirect revive and
// answering engine. Channels select the ordering; timeouts only bound hangs.
// The separately accepted end-decision/store-write gap is NOT tested here.

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

func l4OrderAwait(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(30 * time.Second):
		t.Fatalf("ordering barrier not reached: %s", what)
	}
}

func l4OrderRestoreHooks(t *testing.T) {
	t.Helper()
	end, held := redirectStopEndTestHook, reviveRedirectAnswerHeldTestHook
	t.Cleanup(func() {
		redirectStopEndTestHook = end
		reviveRedirectAnswerHeldTestHook = held
	})
}

// Real initial run and Stop produce the held task and stopped lifecycle used by
// both order tests. The ids below are only the real call's ownership handles.
func l4OrderHeldTask(t *testing.T) (*AgentLoop, *task.Task, string, uint64, *reWorker, *b6ScriptedJudge) {
	t.Helper()
	worker := newREWorker(0)
	al, ji := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "unused in mark-order tests"}
	ji.Provider = judge
	tk := newRunLoopTask(t, al, nil)
	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))
	worker.awaitCall(t, 1, 10*time.Second)
	running, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	sid := running.SessionID
	require.NotEmpty(t, sid)
	id := l4OrderMark(al.taskExecutor, sid)
	t.Cleanup(func() { l4OrderEnd(al.taskExecutor, sid, id) })
	res, err := al.StopSession(context.Background(), StopRequest{
		SessionID: sid, By: steer.Principal{Kind: steer.PrincipalKindHuman, ID: ho3PersonID},
	})
	require.NoError(t, err)
	require.NoError(t, res.RootErr)
	waitExecutorRunsDone(t, al.taskExecutor)
	cur, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusInProgress, cur.Status, "arrange: the real Stop is held for a redirect")
	return al, tk, sid, id, worker, judge
}

func TestL4MarkOrderA_FirstCleanupKeepsTheLaterRedirectStopHeld(t *testing.T) {
	l4OrderRestoreHooks(t) // restore last, after fixture/goroutine cleanup
	al, tk, sid, firstID, _, _ := l4OrderHeldTask(t)
	te := al.taskExecutor
	// The first answer was dispatched; its mark was retired, but its waiter's
	// defer has not run. This is the specific ordering the old cleanup broke.
	l4OrderRevived(te, sid, firstID)
	atEnd, releaseEnd, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(releaseEnd) })
	var once sync.Once
	redirectStopEndTestHook = func(got string) {
		if got == sid {
			once.Do(func() { close(atEnd); <-releaseEnd })
		}
	}
	go func() {
		defer close(ended)
		defer l4OrderEnd(te, sid, firstID) // the first waiter's deferred operation
	}()
	var secondID uint64
	t.Cleanup(func() {
		release()
		l4OrderAwait(t, ended, "first cleanup joined")
		if secondID != 0 {
			l4OrderEnd(te, sid, secondID)
		}
	})
	l4OrderAwait(t, atEnd, "first cleanup is before its decision")
	secondID = l4OrderMark(te, sid)
	release()
	l4OrderAwait(t, ended, "first cleanup completed after the second mark")
	held := te.holdForRedirect(sid, tk.ID, "Stopped: order-a input held for the second redirect")
	require.Equal(t, true, held,
		"RACE-A / CA Q-A: the first waiter's deferred end must leave the later mark in place so its Stop is held")
	cur, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusInProgress, cur.Status,
		"RACE-A / CA Q-A: the first cleanup does not end the second redirect's held task")
}

func TestL4MarkOrderB_FirstEndKeepsTheTaskAndAnswerDuringLaterRevive(t *testing.T) {
	l4OrderRestoreHooks(t)
	control := ho3PlainStopEndingControl(t)
	al, tk, sid, firstID, worker, judge := l4OrderHeldTask(t)
	te := al.taskExecutor
	roundBefore := taskGoalRecordOf(t, tk.ID).Round
	atEnd, releaseEnd, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
	atRevive, releaseRevive, revived := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblockEnd := sync.OnceFunc(func() { close(releaseEnd) })
	unblockRevive := sync.OnceFunc(func() { close(releaseRevive) })
	var endOnce, reviveOnce sync.Once
	redirectStopEndTestHook = func(got string) {
		if got == sid {
			endOnce.Do(func() { close(atEnd); <-releaseEnd })
		}
	}
	reviveRedirectAnswerHeldTestHook = func(got string, _ int) {
		if got == sid {
			reviveOnce.Do(func() { close(atRevive); <-releaseRevive })
		}
	}
	go func() { defer close(ended); defer l4OrderEnd(te, sid, firstID) }()
	var secondID uint64
	var reviveStarted bool
	t.Cleanup(func() {
		unblockEnd()
		unblockRevive()
		l4OrderAwait(t, ended, "first cleanup joined")
		if reviveStarted {
			l4OrderAwait(t, revived, "second revive joined")
		}
		if secondID != 0 {
			l4OrderEnd(te, sid, secondID)
		}
	})
	l4OrderAwait(t, atEnd, "first cleanup is held before its decision")
	secondID = l4OrderMark(te, sid)
	// The pending second redirect owns a stopped-turn input. This is an
	// arrangement at the real hold boundary, not a fabricated StopResult.
	require.True(t, te.holdForRedirect(sid, tk.ID, control.Result), "arrange: second Stop is held")
	var didRevive bool
	var reviveErr error
	reviveStarted = true
	go func() {
		defer close(revived)
		didRevive, reviveErr = al.ReviveStoppedSessionAsRedirect(l4OrderContext(context.Background(), secondID), sid,
			steer.Principal{Kind: steer.PrincipalKindHuman, ID: ho3PersonID}, ho3SecondRedirectInstruction)
	}()
	l4OrderAwait(t, atRevive, "second answer held before dispatch and mark retirement")
	unblockEnd()
	l4OrderAwait(t, ended, "first end decision ran while second revive is held")
	cur, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusInProgress, cur.Status,
		"RACE-B / CA Q-A: the first end decision must not end the task while the second redirect is inside its answering revive")
	require.Zero(t, ho3GoalOutcomeCount(t, al, sid), "RACE-B: no goal ending while the second answer is pending")
	unblockRevive()
	l4OrderAwait(t, revived, "second revive dispatch returned")
	require.NoError(t, reviveErr, "RACE-B: the second answering revive is accepted")
	require.True(t, didRevive, "RACE-B: the second redirect owns its answering dispatch")
	answer := worker.awaitCall(t, 2, 20*time.Second)
	latest, found := ho3LatestRealUserMessage(answer)
	require.True(t, found)
	require.Equal(t, ho3SecondRedirectInstruction, latest, "RACE-B / MC A: the second instruction is kept")
	ho3RequirePlainStopEnding(t, al, tk, control, judge, roundBefore)
	entries, err := al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err)
	saved := []string{}
	for _, entry := range entries {
		if entry.Role == "assistant" && entry.Content == reAnsweringTurnAnswer {
			saved = append(saved, entry.Content)
		}
	}
	require.Equal(t, []string{reAnsweringTurnAnswer}, saved, "RACE-B / US-1: the second redirect's one answer is retained in its chat")
	require.Equal(t, 2, worker.callCount(), "RACE-B: original run plus the one pending answer, no extra turn")
}
