// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// task_stop_secret_runchat_status_2181_test.go — #2181 "after Stop: what the
// person is told", RED round (teamb/2181-stop-cancel).
//
// The case: a task whose run is waiting on a secret request; the person
// presses Stop in the run chat. Ruled outcome (founder answer #delivery 21 Dec
// 2026 16:16Z, option 1: the person "must not be informed about the password
// in that case, only the task status must be properly done"; CA shape 20 Dec
// 07:06Z option C and CA 21 Dec 16:16Z / 16:18Z, PM agreed 16:19Z): the
// run-chat Stop stamps the EXISTING cancel reason "stopped by user" through
// the existing person-vs-gateway check (task_trigger_once_settle.go's
// stoppedTurnReason / onceRunInterruptedByGatewayStop), so the task ends
// `failed` with cancel_reason "stopped_by_user" — the API's existing
// person-cancel shape (contracts Task.yaml cancel_reason enum, example
// "stopped_by_user"; openapi.yaml: "status: failed, cancel_reason:
// stopped_by_user" — an EXPLICIT user ending) and the task-ended
// notification the UI uses stays silent (no red error pop-up). The screens
// then show the existing orange "Cancelled" marker (ADR-052 FR-015/US-8,
// statusColors.ts taskDisplayLabel's literal "Cancelled"), NOT "Failed".
// No new status, no new text; the special Stop notice from the old shape is
// NOT built; the existing finished-task line (secret_request_steering.go's
// secretFinishedTaskNotice) stays for its own case (a secret saved into a
// task that had already ended) and is not this round's target.
//
// Today's defect (read-only finding on this head, commit 9c17f327a6): a
// run-chat Stop sets NO cancel reason — the run loop's stopped-turn branch
// (task_run_loop.go:317) calls endTaskWithoutAttempt (task_run_loop.go:949),
// whose write (completeTaskWithResult) sets Status/Result/CompletedAt and no
// CancelReason — so header, board and pop-up say "Failed" and the
// notification centre publishes task_failed.
//
// Rows (each RED on this head for the quoted predicted reason):
//  1. Test2181RunChatStop_SecretCardRun_TaskIsCancelledNotFailed — the
//     #2181 case: the task carries cancel_reason "stopped_by_user" and its
//     Result text stays "Stopped: …" (F1, CA 21 Dec 16:51Z), never a plain
//     failure; a task_status_changed
//     event with status "failed" fires (the UI's refetch signal); the
//     notification centre receives NO task_failed event for the task.
//  2. Test2181RunChatStop_PlainRun_TaskIsCancelledNotFailed — the same
//     expected outcome for an ordinary run-chat Stop without a secret
//     request: the SAME code path decides it (the run loop's stopped-turn
//     branch above runs for every person Stop that cancels a task run's
//     turn, secret request or not).
//  3. Test2181RunChatStop_SecretRun_NoSecretWordingAfterStop — the guard
//     row (CA 21 Dec 16:16Z): after the Stop, nothing the person is shown
//     carries password/secret/key/"the value you entered" wording. Expected
//     GREEN already on this head (the CA's 19 Dec diagnosis: the
//     finished-task line does not fire after a person's Stop); proven
//     killable by the round's overlay mutant, which makes the stopped-turn
//     ending carry the finished-task line's wording.
//
// Round 2 (CA 21 Dec 16:51Z rulings F1-F3, rows 4-6):
//  4. Test2181RunChatStop_MainChat_GetsStopHandbackNotError — F2: after the
//     Stop the main chat receives NO line containing "reported an error"
//     and DOES receive the stop handback carrying the existing header
//     "Task run stopped:" (the completion notice's own header for a failed
//     task whose cancel reason is stopped_by_user).
//  5. Test2181RunChatStop_SavedThenStopped_NoSecretLine — F3 red row: the
//     person saves the secret (card answered, value stored) and THEN presses
//     Stop; nothing shown carries the banned wording (today the finished-
//     task line fires through the vetoed-continuation path).
//  6. Test2181SecretSaved_NaturalTaskEnd_FinishedTaskLineStays — F3 guard:
//     a task that ended some other way (the run ran to its natural end) still
//     shows the finished-task line exactly once (GREEN, must stay green).
//
// Every expected value comes from the rulings and the existing contracts/UI
// copy quoted above, never from the code under test. No existing test is
// changed (R2); the known existing tests that assert today's "Stopped: ..."
// outcome and will go red after the developer's fix are listed in the RED
// report, not edited here.
package agent

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// Expected values, as literals from the rulings and contracts (never built
// from product constants or helpers).
const (
	want2181CancelReason = "stopped_by_user" // contracts Task.yaml cancel_reason enum
	want2181FailedStatus = "failed"          // the Task status the event frame carries
	want2181PersonID     = "frozen2181-person"

	// Round 2 (CA 21 Dec 16:51Z): F1 keeps the task's Result text exactly as
	// it is ("Stopped: …"), so the rows pin the "Stopped" prefix, not any
	// cancel marker. The finished-task line's two agreed forms stay literal
	// here for row 6: the bare line in the run's own chat and the Task-
	// prefixed form for the chat where the person saved (CA 05:58Z).
	want2181NoticeLine = "Your secret is saved. This task has finished, so I can't ask you to approve steps in it. To use the secret, start a new task."
	want2181SaveChat   = "Task \"Frozen 2181 secret main run\" (Omnipus): " + want2181NoticeLine
)

// banned2181Wording is the founder 21 Dec 16:16Z list: nothing the person is
// shown after the Stop may carry password/secret/key wording (CA 21 Dec
// 16:16Z adds "the value you entered").
var banned2181Wording = []string{"password", "secret", "key", "the value you entered"}

// pressStopInRunChat is the person's Stop button in the run chat: a real
// StopSession of the run's own session with a human principal — the same
// drive as the existing person-Stop fixtures (task_stop_barrier_test.go's
// pressStop, security_secret_notice_veto_livetask_2181_test.go).
func pressStopInRunChat(t *testing.T, al *AgentLoop, sessionID string) StopResult {
	t.Helper()
	res, err := al.StopSession(context.Background(), StopRequest{
		SessionID: sessionID,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: want2181PersonID},
		Channel:   "web",
		Cause:     session.StopCauseStop,
	})
	require.NoError(t, err, "the person's run-chat Stop must be accepted on the live run")
	return res
}

// deliverSavedContinuation2181 delivers the saved continuation once and
// deliberately discards its return values: the F2/F3 oracles are the main
// chat's handback text and the wording sweeps, not the resume response.
func deliverSavedContinuation2181(al *AgentLoop, wake bus.InboundMessage) {
	resp, _, runErr := al.processSecretResume(context.Background(), wake)
	_, _ = resp, runErr
}

// runStopStatus2181 bundles what the rows observe around one person Stop.
type runStopStatus2181 struct {
	al         *AgentLoop
	tk         *task.Task
	sid        string
	root       string
	notify     *t2EventLog
	statusEvts *taskStatusEventLog2181
}

// taskStatusEventLog2181 records task_status_changed payloads off the agent
// event bus — the frame the SPA receives (contracts asyncapi.yaml
// TaskStatusChangedFrame) to know a task's status changed.
type taskStatusEventLog2181 struct {
	mu     sync.Mutex
	events []TaskStatusChangedPayload
}

func (l *taskStatusEventLog2181) start(t *testing.T, al *AgentLoop) {
	t.Helper()
	sub := al.SubscribeEvents(256)
	done := make(chan struct{})
	t.Cleanup(func() {
		al.UnsubscribeEvents(sub.ID)
		close(done)
	})
	go func() {
		for {
			select {
			case ev, ok := <-sub.C:
				if !ok {
					return
				}
				if p, is := ev.Payload.(TaskStatusChangedPayload); is {
					l.mu.Lock()
					l.events = append(l.events, p)
					l.mu.Unlock()
				}
			case <-done:
				return
			}
		}
	}()
}

// hasFailedEventFor reports whether a task_status_changed event carried
// status failed for taskID.
func (l *taskStatusEventLog2181) hasFailedEventFor(taskID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, p := range l.events {
		if p.TaskID == taskID && p.Status == want2181FailedStatus {
			return true
		}
	}
	return false
}

// startRun2181 starts the frozen secret-run fixture: a real person-started
// task run, live at its first model call, with the notification hook and the
// task_status_changed tap already installed. withCard raises the secret card
// (pending, unanswered) on the run's chat — the #2181 case; the plain row
// raises none.
func startRun2181(t *testing.T, withCard bool) *runStopStatus2181 {
	t.Helper()
	r := newFrozenSecretRun(t)
	if withCard {
		r.raiseCard(t)
	}
	row := &runStopStatus2181{al: r.f.al, tk: r.tk, sid: r.sid, root: r.f.root, notify: &t2EventLog{}}
	row.al.SetTaskNotificationHook(row.notify.record)
	row.statusEvts = &taskStatusEventLog2181{}
	row.statusEvts.start(t, row.al)
	return row
}

// stopAndSettle presses Stop in the run chat and waits for the whole tail:
// the run record landed Stopped, the task terminal, the executor drained.
func (row *runStopStatus2181) stopAndSettle(t *testing.T) {
	t.Helper()
	pressStopInRunChat(t, row.al, row.sid)
	rec, err := row.al.GetSessionLifecycleStore().Load(row.sid)
	require.NoError(t, err)
	require.True(t, rec.Stopped(), "instrument: the person's Stop really landed on the run (the row must not pass by skipping the Stop)")
	require.Eventually(t, func() bool {
		got, err := GetTaskStore(row.al).Get(row.tk.ID)
		return err == nil && got != nil && task.IsTerminal(got.Status)
	}, 20*time.Second, 20*time.Millisecond, "the task must be terminal after the person's Stop")
	row.al.taskExecutor.Drain(20 * time.Second)
}

// requireCancelledNotFailed2181 pins the ruled outcome on the task record:
// failed + cancel_reason "stopped_by_user", with the Result text's existing
// "Stopped: …" wording unchanged (F1, CA 21 Dec 16:51Z) — never a plain
// failure without the reason.
func requireCancelledNotFailed2181(t *testing.T, al *AgentLoop, tk *task.Task) {
	t.Helper()
	got, err := GetTaskStore(al).Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusFailed, got.Status, "the person's Stop ends the task failed (the lifecycle's only person ending)")
	require.Equal(t, want2181CancelReason, string(got.CancelReason),
		"CA 21 Dec 16:16Z: the run-chat Stop stamps the existing cancel reason %q through the person-vs-gateway check — got %q (a run-chat Stop that sets no cancel reason ends Failed, and header, board and pop-up say Failed)", want2181CancelReason, got.CancelReason)
	require.True(t, strings.HasPrefix(got.Result, "Stopped"),
		"F1 (CA 21 Dec 16:51Z): the task's Result text stays exactly as it is (\"Stopped: …\"), got %q", got.Result)
}

// Test2181RunChatStop_SecretCardRun_TaskIsCancelledNotFailed is row 1, the
// #2181 case. RED on this head at the cancel_reason assert: the run loop's
// stopped-turn branch ends the task with NO cancel reason.
func Test2181RunChatStop_SecretCardRun_TaskIsCancelledNotFailed(t *testing.T) {
	row := startRun2181(t, true)
	row.stopAndSettle(t)

	requireCancelledNotFailed2181(t, row.al, row.tk)

	// The UI's refetch signal: a task_status_changed event carried status
	// failed for this task (contracts asyncapi TaskStatusChangedFrame).
	require.True(t, row.statusEvts.hasFailedEventFor(row.tk.ID),
		"a task_status_changed event with status failed must fire for the stopped task")

	// The notification centre (notifications spec §8.1, "Task outcome
	// source") must receive NO task_failed event: the ruled outcome carries a
	// cancel reason, and a cancelled task is not a failure the centre should
	// pop up (CA 21 Dec 16:16Z: no red error pop-up).
	for _, ev := range row.notify.events {
		require.NotEqual(t, generated.NotificationKindTaskFailed, ev.Kind,
			"no task_failed notification for a person-stopped task (got one for task %s, cause %q)", ev.TaskID, ev.Cause)
	}
}

// Test2181RunChatStop_PlainRun_TaskIsCancelledNotFailed is row 2: an ordinary
// run-chat Stop without any secret request. The SAME code path decides the
// outcome — the run loop's stopped-turn branch runs for every person Stop
// that cancels a task run's turn, secret request or not — so the same ruled
// outcome applies.
func Test2181RunChatStop_PlainRun_TaskIsCancelledNotFailed(t *testing.T) {
	row := startRun2181(t, false)
	row.stopAndSettle(t)

	requireCancelledNotFailed2181(t, row.al, row.tk)
	require.True(t, row.statusEvts.hasFailedEventFor(row.tk.ID),
		"a task_status_changed event with status failed must fire for the stopped task")
	for _, ev := range row.notify.events {
		require.NotEqual(t, generated.NotificationKindTaskFailed, ev.Kind,
			"no task_failed notification for a person-stopped task (got one for task %s, cause %q)", ev.TaskID, ev.Cause)
	}
}

// Test2181RunChatStop_SecretRun_NoSecretWordingAfterStop is row 3, the guard
// row (CA 21 Dec 16:16Z, founder 21 Dec 16:16Z: "not inform ... anything
// password related"). The card stays PENDING (the person never answers it —
// they stop instead), exactly the round's case. Everything the person is
// shown after the Stop (new chat lines in the run's and the root's chat,
// notification centre events, the task's status text) is swept for the
// founder's banned wording. Expected GREEN on this head (the CA's 19 Dec
// diagnosis: the finished-task line does not fire after a person's Stop —
// with the card unanswered there is no answered secret whose continuation
// could write it); proven killable by the round's overlay mutant, which
// makes the stopped-turn ending carry the finished-task line's wording.
func Test2181RunChatStop_SecretRun_NoSecretWordingAfterStop(t *testing.T) {
	r := newFrozenSecretRun(t)
	r.raiseCard(t)
	notify := &t2EventLog{}
	r.f.al.SetTaskNotificationHook(notify.record)

	// The founder's wording ban targets what the PRODUCT adds about the
	// secret, not the person's own task title: the frozen fixture's title
	// carries the word "secret" by name, and the run's completion notice
	// (the I-5 upward delivery, task_executor_judge.go
	// deliverTaskCompletionUpward) quotes the title back into the root chat.
	// Neutralize the fixture's input so the oracle stays on product-added
	// wording (founder 21 Dec 2026 16:16Z; CA 21 Dec 16:16Z).
	neutralTitle := "Frozen 2181 main run"
	_, err := GetTaskStore(r.f.al).Update(r.tk.ID, task.Patch{Title: &neutralTitle})
	require.NoError(t, err, "instrument: the fixture title must be renamable for this row")

	// Transcript snapshot before the Stop: only entries that appear AFTER
	// the Stop are swept (the card's own chat furniture predates it).
	seen := make(map[string]bool)
	for _, sid := range []string{r.sid, r.f.root} {
		entries, readErr := r.f.al.GetSessionStore().ReadTranscript(sid)
		require.NoError(t, readErr)
		for _, e := range entries {
			seen[e.ID] = true
		}
	}

	pressStopInRunChat(t, r.f.al, r.sid)
	require.Eventually(t, func() bool {
		got, checkErr := GetTaskStore(r.f.al).Get(r.tk.ID)
		return checkErr == nil && got != nil && task.IsTerminal(got.Status)
	}, 20*time.Second, 20*time.Millisecond, "the task must be terminal after the person's Stop")
	r.f.al.taskExecutor.Drain(20 * time.Second)

	// Sweep 1: every NEW chat line in the run's and the root's chat.
	for _, sid := range []string{r.sid, r.f.root} {
		entries, readErr := r.f.al.GetSessionStore().ReadTranscript(sid)
		require.NoError(t, readErr)
		for _, e := range entries {
			if seen[e.ID] {
				continue
			}
			lower := strings.ToLower(e.Content)
			for _, word := range banned2181Wording {
				require.NotContains(t, lower, word,
					"CA 21 Dec 16:16Z: after the person's Stop nothing shown in chat may carry %q wording (session %s, entry %s: %q)", word, sid, e.ID, e.Content)
			}
		}
	}
	// Sweep 2: the notification centre's events (kind + cause text).
	for _, ev := range notify.events {
		lower := strings.ToLower(string(ev.Kind) + " " + ev.Cause)
		for _, word := range banned2181Wording {
			require.NotContains(t, lower, word,
				"CA 21 Dec 16:16Z: no notification wording may carry %q (kind %s cause %q)", word, ev.Kind, ev.Cause)
		}
	}
	// Sweep 3: the task's own status text (what header, board and pop-up read).
	got, err := GetTaskStore(r.f.al).Get(r.tk.ID)
	require.NoError(t, err)
	lower := strings.ToLower(got.Result)
	for _, word := range banned2181Wording {
		require.NotContains(t, lower, word,
			"CA 21 Dec 16:16Z: the task's status text must not carry %q (result %q)", word, got.Result)
	}
}

// Test2181RunChatStop_MainChat_GetsStopHandbackNotError is row 4 (F2, CA 21
// Dec 16:51Z): after a person run-chat Stop the main chat receives NO line
// containing "reported an error" (today's completion notice is delivered as
// an error message, rendered with exactly that phrase) and DOES receive the
// stop handback whose text carries the existing header "Task run stopped:" —
// the completion notice's own header for a failed task whose cancel reason
// is stopped_by_user (the notice builder's status word for that pair in
// task_executor_judge.go). RED on this head at the no-error assert: the
// error-framed completion notice still fires.
func Test2181RunChatStop_MainChat_GetsStopHandbackNotError(t *testing.T) {
	row := startRun2181(t, true)

	// Main-chat snapshot before the Stop: only new entries are judged.
	seen := make(map[string]bool)
	entries, err := row.al.GetSessionStore().ReadTranscript(row.root)
	require.NoError(t, err)
	for _, e := range entries {
		seen[e.ID] = true
	}

	row.stopAndSettle(t)

	entries, err = row.al.GetSessionStore().ReadTranscript(row.root)
	require.NoError(t, err)
	handback := false
	for _, e := range entries {
		if seen[e.ID] {
			continue
		}
		require.NotContains(t, e.Content, "reported an error",
			"F2 (CA 21 Dec 16:51Z): after the person's Stop the main chat must not receive the error-framed completion notice (entry %s: %q)", e.ID, e.Content)
		if strings.Contains(e.Content, "Task run stopped:") {
			handback = true
		}
	}
	require.True(t, handback,
		"F2 (CA 21 Dec 16:51Z): the main chat receives the stop handback — its text carries the existing header \"Task run stopped:\" (the completion notice's header for failed+stopped_by_user), got none")
}

// Test2181RunChatStop_SavedThenStopped_NoSecretLine is row 5 (F3 red row, CA
// 21 Dec 16:51Z): the person SAVES the secret (the card answered, the value
// stored) and THEN presses Stop in the run chat. Nothing the person is shown
// after that — no chat line in the run's or the root's chat, no notification
// wording, no task status text — carries the banned wording. RED on this
// head: with the task ended by the Stop, the saved continuation's delivery
// fires the finished-task line ("Your secret is saved. …") through the
// vetoed-continuation path (noteVetoedSecretIntoFinishedRun in
// secret_request_steering.go), and the founder 21 Dec 16:16Z banned-wording
// list catches it. F3 gates that line off when the task ended by a person
// Stop (cancel reason stopped_by_user).
func Test2181RunChatStop_SavedThenStopped_NoSecretLine(t *testing.T) {
	r := newFrozenSecretRun(t)
	r.raiseCard(t)
	notify := &t2EventLog{}
	r.f.al.SetTaskNotificationHook(notify.record)

	// The founder's wording ban targets what the PRODUCT adds about the
	// secret, not the person's own task title (see row 3): neutralize the
	// fixture title so the oracle stays on product-added wording.
	neutralTitle := "Frozen 2181 main run"
	_, err := GetTaskStore(r.f.al).Update(r.tk.ID, task.Patch{Title: &neutralTitle})
	require.NoError(t, err, "instrument: the fixture title must be renamable for this row")

	// Transcript snapshot before the save: only entries newer than the whole
	// drive are judged (the card's own chat furniture predates it).
	seen := make(map[string]bool)
	for _, sid := range []string{r.sid, r.f.root} {
		entries, readErr := r.f.al.GetSessionStore().ReadTranscript(sid)
		require.NoError(t, readErr)
		for _, e := range entries {
			seen[e.ID] = true
		}
	}

	// The person saves the secret. Submit refuses into a STOPPED session, so
	// the save happens before the Stop (the fixture's own rule).
	wake := r.submit(t)

	pressStopInRunChat(t, r.f.al, r.sid)
	vetoRec, err := r.f.al.SecretRequests().Get(r.card.Card.RequestId, r.card.Owner)
	require.NoError(t, err)
	require.True(t, vetoRec.ResumeStopped,
		"instrument: the person's Stop vetoed the saved request (ResumeStopped) — without the veto this row proves nothing")
	require.Eventually(t, func() bool {
		got, checkErr := GetTaskStore(r.f.al).Get(r.tk.ID)
		return checkErr == nil && got != nil && task.IsTerminal(got.Status)
	}, 20*time.Second, 20*time.Millisecond, "the task must be terminal after the person's Stop")
	r.f.al.taskExecutor.Drain(20 * time.Second)

	// The saved continuation is delivered after the task ended.
	deliverSavedContinuation2181(r.f.al, wake)

	// Sweep 1: every NEW chat line in the run's and the root's chat.
	for _, sid := range []string{r.sid, r.f.root} {
		entries, readErr := r.f.al.GetSessionStore().ReadTranscript(sid)
		require.NoError(t, readErr)
		for _, e := range entries {
			if seen[e.ID] {
				continue
			}
			lower := strings.ToLower(e.Content)
			for _, word := range banned2181Wording {
				require.NotContains(t, lower, word,
					"F3 (CA 21 Dec 16:51Z): after a save-then-Stop nothing shown in chat may carry %q wording (session %s, entry %s: %q)", word, sid, e.ID, e.Content)
			}
		}
	}
	// Sweep 2: the notification centre's events (kind + cause text).
	for _, ev := range notify.events {
		lower := strings.ToLower(string(ev.Kind) + " " + ev.Cause)
		for _, word := range banned2181Wording {
			require.NotContains(t, lower, word,
				"F3 (CA 21 Dec 16:51Z): no notification wording may carry %q (kind %s cause %q)", word, ev.Kind, ev.Cause)
		}
	}
	// Sweep 3: the task's own status text (what header, board and pop-up read).
	got, err := GetTaskStore(r.f.al).Get(r.tk.ID)
	require.NoError(t, err)
	lower := strings.ToLower(got.Result)
	for _, word := range banned2181Wording {
		require.NotContains(t, lower, word,
			"F3 (CA 21 Dec 16:51Z): the task's status text must not carry %q (result %q)", word, got.Result)
	}
}

// Test2181SecretSaved_NaturalTaskEnd_FinishedTaskLineStays is row 6 (F3
// guard, CA 21 Dec 16:51Z: the finished-task line "stays for tasks that ended
// any other way"): a task that ended on its own — the run ran to its natural
// end, no person Stop, no cancel reason — still shows the finished-task line
// exactly once in the run's own chat, and a repeated delivery of the same
// request adds no second line. GREEN on this head (the existing F5-4/F5-1
// behaviour); it must stay green through the F3 fix, which gates the line off
// only for a stopped_by_user ending.
func Test2181SecretSaved_NaturalTaskEnd_FinishedTaskLineStays(t *testing.T) {
	r := newFrozenSecretRun(t)
	r.endRunForReal(t)
	r.raiseCard(t)
	wake := r.submit(t)

	deliverSavedContinuation2181(r.f.al, wake)
	require.Eventually(t, func() bool { return r.f.al.getActiveTurnState(r.sid) == nil },
		15*time.Second, 20*time.Millisecond)

	exact, prefixed, _ := r.noticeLinesInExact(t, r.sid, want2181NoticeLine)
	require.Equal(t, 1, exact,
		"F3 guard: the finished-task line stays, bare, exactly once in the run's own chat")
	require.Equal(t, 1, prefixed,
		"F3 guard: exactly one finished-task notice entry")

	// A repeated delivery of the same request adds no second line.
	deliverSavedContinuation2181(r.f.al, wake)
	exact2, prefixed2, _ := r.noticeLinesInExact(t, r.sid, want2181NoticeLine)
	require.Equal(t, 1, exact2, "F3 guard: the repeat adds no second line")
	require.Equal(t, 1, prefixed2, "F3 guard: still exactly one notice entry")
}
