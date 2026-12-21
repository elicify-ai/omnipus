// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// r9_stop_actor_2181_test.go — #2181 R9 security-review rows (CA #cross-team
// 21 Dec 2026 21:05Z: S-1, S-4 and S-6 are fixed inside #2181, S-5 is tested
// before the push). The oracle is the ruling and the founder's words
// (#delivery 21 Dec 2026 16:16Z: "the user must not be informed about the
// passwort in that case, only the task status must be properly done ... not
// ... anything password related"), never the code under test.
//
// Rows:
//  1. Test2181AgentStoppedRun_CountsAsFailure_KeepsSecretLine — S-1 (a): a
//     task-run session stopped by an AGENT must end with no stopped_by_user
//     cancel reason, the main chat keeps the existing error-framed message
//     (never the stop handback), and the saved-secret finished-task line is
//     still sent. RED on the audited head, where the recorded-Stop check
//     ignores who stopped.
//  2. Test2181PersonStoppedRun_CountsAsPersonStop_Control — S-1 (b), the
//     control: the same flow with a PERSON's Stop gives stopped_by_user,
//     the handback, and no secret line.
//  3. Test2181SecretLineFailsClosed_WhenChainReadFails — S-4: when the
//     chain read fails (the run's task is unreadable), the finished-task
//     line is NOT sent (fail closed). RED on the audited head, where the
//     unreadable chain classifies as not-person-stopped and sends the line.
//  4. Test2181SecretSubmitIntoPersonStoppedRun_StartsNothing — S-5: after a
//     person Stop and the task's finalise, submitting the secret into the
//     stopped run starts no model turn and no secret wording reaches either
//     chat. Not necessarily red: the verdict is reported plainly.
//  5. Test2181PersonStoppedRun_SidePanelStateNotFailed — S-6: the
//     subagent_state row the parent's side panel receives for a
//     person-stopped run is not "failed"; it carries the existing
//     stopped-family state (the SPA's six-state domain where 'stopped'
//     replaces 'cancelled'). RED on the audited head.
//  6. Test2181NoLoginHumanStop_CountsAsPersonStop_Control — S-1 (c), CA
//     21:21Z: a stop whose landed note actor is the exact bare value
//     "human" (session.StopActorHumanUser for an empty user id — an install
//     with no login) counts as a person: stopped_by_user, the handback, no
//     secret line. Control, green on the audited head.
//  7. Test2181BareAgentStop_DoesNotCountAsPerson — S-1 (d), CA 21:21Z: a
//     stop whose landed note actor is the exact bare value "agent" does NOT
//     count as a person: no stopped_by_user, the error-framed message, the
//     secret line kept. RED on the audited head.
//  8. Test2181NoLoginQueuedStop_EndsTheTaskAtOnce — S-1 (e), CA Q-B 21:21Z
//     + 21:32Z: a no-login person's stop (bare "human" actor) of a task
//     launch still QUEUED ends the task at once — failed with
//     stopped_by_user — through the #1557 queued-launch close; it does not
//     stay in progress until the next boot. RED on the audited head, where
//     the bare "human" actor is not accepted, so the task stays in
//     progress. The Result text's name part is not asserted: its empty name
//     is a known, accepted pre-existing text, filed for Tuesday.
package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// r9SeenChats snapshots the transcript entry ids of the given chats, so the
// rows judge only entries their own drive created.
func r9SeenChats(t *testing.T, al *AgentLoop, chats ...string) map[string]bool {
	t.Helper()
	seen := make(map[string]bool)
	for _, chat := range chats {
		entries, err := al.GetSessionStore().ReadTranscript(chat)
		require.NoError(t, err)
		for _, e := range entries {
			seen[e.ID] = true
		}
	}
	return seen
}

// r9StopAndSettle waits for the stopped run's whole tail: the task terminal
// and the executor drained.
func r9StopAndSettle(t *testing.T, al *AgentLoop, tk *task.Task) {
	t.Helper()
	require.Eventually(t, func() bool {
		got, err := GetTaskStore(al).Get(tk.ID)
		return err == nil && got != nil && task.IsTerminal(got.Status)
	}, 20*time.Second, 20*time.Millisecond, "the task must be terminal after the stop")
	al.taskExecutor.Drain(20 * time.Second)
}

// Test2181AgentStoppedRun_CountsAsFailure_KeepsSecretLine is S-1 (a): an
// AGENT's stop of a task-run session — the same StopSession shape the
// delegate stop_all and the failure cascade land, whose stop note carries By
// "agent:<id>" — must not read as the person's Stop: no stopped_by_user
// cancel reason, the main chat keeps the existing error-framed message (not
// the stop handback), and the person still gets the saved-secret
// finished-task line. RED on the audited head.
func Test2181AgentStoppedRun_CountsAsFailure_KeepsSecretLine(t *testing.T) {
	r := newFrozenSecretRun(t)
	r.raiseCard(t)
	seen := r9SeenChats(t, r.f.al, r.sid, r.f.root)

	// The person saves the secret before the stop (submit refuses into a
	// stopped session — the fixture's own rule).
	wake := r.submit(t)

	_, stopErr := r.f.al.StopSession(context.Background(), StopRequest{
		SessionID: r.sid,
		By:        steer.Principal{Kind: steer.PrincipalKindAgent, ID: "r9-agent-1"},
	})
	require.NoError(t, stopErr, "the agent's stop is accepted on the live run")
	r9StopAndSettle(t, r.f.al, r.tk)
	vetoRec, vetoErr := r.f.al.SecretRequests().Get(r.card.Card.RequestId, r.card.Owner)
	require.NoError(t, vetoErr)
	require.True(t, vetoRec.ResumeStopped,
		"instrument: the stop vetoed the saved request (ResumeStopped) — without the veto this row proves nothing")

	// 1. The ending is a plain failure, not the person's cancel reason.
	got, getErr := GetTaskStore(r.f.al).Get(r.tk.ID)
	require.NoError(t, getErr)
	require.Equal(t, task.StatusFailed, got.Status, "instrument: the agent-stopped run's task ends Failed")
	require.NotEqual(t, want2181CancelReason, string(got.CancelReason),
		"S-1 (CA 21 Dec 21:05Z): a run stopped by an AGENT must not carry the person's stopped_by_user cancel reason — only a person's Stop counts as stopped by the person")

	// 2. The main chat keeps the existing error-framed message, never the
	// stop handback.
	entries, readErr := r.f.al.GetSessionStore().ReadTranscript(r.f.root)
	require.NoError(t, readErr)
	errorShown, stopHandback := false, false
	for _, e := range entries {
		if seen[e.ID] {
			continue
		}
		if strings.Contains(e.Content, "reported an error") {
			errorShown = true
		}
		if strings.Contains(e.Content, "Task run stopped:") {
			stopHandback = true
		}
	}
	require.True(t, errorShown,
		"S-1 (CA 21 Dec 21:05Z): a run an agent stopped still gives the main chat the existing error-framed completion message")
	require.False(t, stopHandback,
		"S-1 (CA 21 Dec 21:05Z): the stop handback (\"Task run stopped:\") is only for a person's Stop — an agent's stop must not send it")

	// 3. The person is still told about the saved secret (the finished-task
	// line) — only a person's Stop hides it.
	deliverSavedContinuation2181(r.f.al, wake)
	require.Eventually(t, func() bool {
		for _, chat := range []string{r.sid, r.f.root} {
			chatEntries, chatErr := r.f.al.GetSessionStore().ReadTranscript(chat)
			if chatErr != nil {
				return false
			}
			for _, e := range chatEntries {
				if !seen[e.ID] && strings.Contains(e.Content, want2181NoticeLine) {
					return true
				}
			}
		}
		return false
	}, 20*time.Second, 20*time.Millisecond,
		"S-1 + founder 21 Dec 16:16Z: a run an agent stopped still shows the saved-secret finished-task line — only a person's Stop hides it")
}

// Test2181PersonStoppedRun_CountsAsPersonStop_Control is S-1 (b), the
// control: the same saved-secret run stopped by a PERSON ends with
// stopped_by_user, the main chat gets the stop handback (not the error
// message), and no secret line is shown. Green on the audited head.
func Test2181PersonStoppedRun_CountsAsPersonStop_Control(t *testing.T) {
	r := newFrozenSecretRun(t)
	r.raiseCard(t)
	seen := r9SeenChats(t, r.f.al, r.sid, r.f.root)
	wake := r.submit(t)

	pressStopInRunChat(t, r.f.al, r.sid)
	r9StopAndSettle(t, r.f.al, r.tk)
	vetoRec, vetoErr := r.f.al.SecretRequests().Get(r.card.Card.RequestId, r.card.Owner)
	require.NoError(t, vetoErr)
	require.True(t, vetoRec.ResumeStopped,
		"instrument: the person's stop vetoed the saved request (ResumeStopped) — without the veto this row proves nothing")

	got, getErr := GetTaskStore(r.f.al).Get(r.tk.ID)
	require.NoError(t, getErr)
	require.Equal(t, task.StatusFailed, got.Status, "control: the person's Stop ends the task Failed")
	require.Equal(t, want2181CancelReason, string(got.CancelReason),
		"control (CA 21 Dec 16:16Z): a person's Stop stamps the stopped_by_user cancel reason")

	entries, readErr := r.f.al.GetSessionStore().ReadTranscript(r.f.root)
	require.NoError(t, readErr)
	errorShown, stopHandback := false, false
	for _, e := range entries {
		if seen[e.ID] {
			continue
		}
		if strings.Contains(e.Content, "reported an error") {
			errorShown = true
		}
		if strings.Contains(e.Content, "Task run stopped:") {
			stopHandback = true
		}
	}
	require.False(t, errorShown, "control: a person's Stop does not frame the ending as an error")
	require.True(t, stopHandback, "control (CA 21 Dec 16:51Z): a person's Stop hands the run back with the stop header")

	deliverSavedContinuation2181(r.f.al, wake)
	for _, chat := range []string{r.sid, r.f.root} {
		chatEntries, chatErr := r.f.al.GetSessionStore().ReadTranscript(chat)
		require.NoError(t, chatErr)
		for _, e := range chatEntries {
			if seen[e.ID] {
				continue
			}
			require.NotContains(t, e.Content, want2181NoticeLine,
				"founder 21 Dec 16:16Z: after a person's Stop the person is told only the task's status — the finished-task line stays hidden (chat %s, entry %s)", chat, e.ID)
		}
	}
}

// Test2181SecretLineFailsClosed_WhenChainReadFails is S-4: when the chain
// read fails (the run session's task is unreadable), the finished-task line
// is NOT sent — fail closed, the same direction the attendance rules take
// (#1263 R1). RED on the audited head, where the unreadable chain classifies
// as not-person-stopped and sends the line anyway.
func Test2181SecretLineFailsClosed_WhenChainReadFails(t *testing.T) {
	al, lifecycle, inbox, deliverer := newDeliverTestLoop(t)
	require.NotNil(t, lifecycle, "instrument: the loop has a lifecycle store")
	require.NotNil(t, inbox, "instrument: the loop has an inbox store")
	require.NotNil(t, deliverer, "instrument: the loop has a deliverer")
	store := al.GetSessionStore()
	require.NotNil(t, store, "instrument: the loop has a session store")
	rootID, rootErr := store.NewSession(session.SessionTypeChat, "webchat", "parent-agent")
	require.NoError(t, rootErr)
	runID := "r9-chain-child"
	_, createErr := store.CreateSessionWithID(runID, rootID.ID, session.SessionTypeChat, "webchat", "parent-agent")
	require.NoError(t, createErr)
	missing := "r9-missing-task"
	require.NoError(t, store.SetMeta(runID, session.MetaPatch{TaskID: &missing}),
		"instrument: the run session's chain names a task that cannot be read")

	card := generated.SessionStateSecretRequest{
		SessionId: runID, RequestId: "r9-chain-req-1", ActingAgentName: "R9 Agent",
	}
	al.noteSecretIntoFinishedTaskChats(card, "r9-agent-1")

	entries, readErr := store.ReadTranscript(runID)
	require.NoError(t, readErr)
	for _, e := range entries {
		require.NotContains(t, e.Content, want2181NoticeLine,
			"S-4 (CA 21 Dec 21:05Z): the chain read failed (task unreadable) — the finished-task line must not be sent (fail closed), entry %s: %q", e.ID, e.Content)
	}
}

// Test2181SecretSubmitIntoPersonStoppedRun_StartsNothing is S-5: after a
// person's Stop and the task's finalise, submitting the secret into the
// stopped run starts no model turn (the scripted provider's call count for
// the run's session does not move) and no secret wording reaches either
// chat. Not necessarily red: the row records plainly what the audited head
// does, and its verdict is reported.
func Test2181SecretSubmitIntoPersonStoppedRun_StartsNothing(t *testing.T) {
	r := newFrozenSecretRun(t)
	r.raiseCard(t)

	// The founder's wording ban targets what the PRODUCT adds about the
	// secret, not the person's own task title (the same neutralization the
	// saved-then-stopped row uses): the status handback quotes the title, so
	// neutralize it before the snapshot or the sweep would flag the person's
	// own naming.
	neutralTitle := "Frozen 2181 main run"
	_, renameErr := GetTaskStore(r.f.al).Update(r.tk.ID, task.Patch{Title: &neutralTitle})
	require.NoError(t, renameErr, "instrument: the fixture title must be renamable for this row")

	seen := r9SeenChats(t, r.f.al, r.sid, r.f.root)

	pressStopInRunChat(t, r.f.al, r.sid)
	r9StopAndSettle(t, r.f.al, r.tk)
	got, getErr := GetTaskStore(r.f.al).Get(r.tk.ID)
	require.NoError(t, getErr)
	require.Equal(t, want2181CancelReason, string(got.CancelReason),
		"instrument: the row submits into a run a PERSON stopped (the ruled ending)")

	callsBefore := len(r.f.provider.calls(r.sid))
	values := map[string]string{"api_key": frozen2181FakeSecret}
	submitted, submitErr := r.f.al.SecretRequests().Submit(r.card.Card.RequestId, r.card.Owner,
		generated.SecretSubmitRequest{Values: &values})
	if submitErr != nil {
		t.Logf("S-5 observation: Submit refused the secret into the stopped run (err=%v)", submitErr)
	} else {
		t.Logf("S-5 observation: Submit accepted the secret into the stopped run (card state %q)", submitted.Card.State)
	}
	r.f.al.taskExecutor.Drain(20 * time.Second)

	require.Equal(t, callsBefore, len(r.f.provider.calls(r.sid)),
		"S-5 (CA 21 Dec 21:05Z): a secret submitted into a person-stopped, finalised run starts no model turn")
	for _, chat := range []string{r.sid, r.f.root} {
		chatEntries, chatErr := r.f.al.GetSessionStore().ReadTranscript(chat)
		require.NoError(t, chatErr)
		for _, e := range chatEntries {
			if seen[e.ID] {
				continue
			}
			lower := strings.ToLower(e.Content)
			for _, word := range banned2181Wording {
				require.NotContains(t, lower, word,
					"S-5 (CA 21 Dec 21:05Z): nothing the submitted secret starts may reach the stopped run's or the main chat carrying %q wording (chat %s, entry %s: %q)", word, chat, e.ID, e.Content)
			}
			require.NotContains(t, e.Content, want2181NoticeLine,
				"S-5: no finished-task line for a secret the stopped run never used (chat %s, entry %s)", chat, e.ID)
		}
	}
}

// Test2181PersonStoppedRun_SidePanelStateNotFailed is S-6: the
// subagent_state row the parent's side panel receives for a person-stopped
// task run is not "failed" — it carries the existing stopped-family state of
// the SPA's six-state domain ('stopped' replaces 'cancelled', so no new
// string is needed). RED on the audited head, where the row reads "failed".
func Test2181PersonStoppedRun_SidePanelStateNotFailed(t *testing.T) {
	al, lifecycle, inbox, deliverer := newDeliverTestLoop(t)
	require.NotNil(t, lifecycle, "instrument: the loop has a lifecycle store")
	require.NotNil(t, inbox, "instrument: the loop has an inbox store")
	require.NotNil(t, deliverer, "instrument: the loop has a deliverer")
	const parentID, childID = "r9-sidepanel-parent", "r9-sidepanel-child"
	seedParentAndChild(t, lifecycle, parentID, childID)

	// The child is a PERSON-stopped task run, readable through its whole
	// chain: the run session names the task, and the task's record carries
	// the person's cancel reason (stopped_by_user) and the stopped result.
	store := GetTaskStore(al)
	require.NotNil(t, store, "instrument: the loop has a task store")
	tk := &task.Task{
		ID: "r9-sidepanel-task", Title: "r9 side panel task",
		// The chain's workspace, the same value the parent and child
		// lifecycle records carry — the store requires it on Create.
		WorkspaceID: "ws-1",
		Status:      task.StatusFailed, CancelReason: task.CancelReasonStoppedByUser,
		Result: "Stopped: This turn was stopped before it finished.",
	}
	require.NoError(t, store.Create(tk), "instrument: the stopped task record exists")
	sessions := al.GetSessionStore()
	require.NotNil(t, sessions, "instrument: the loop has a session store")
	rootID, rootErr := sessions.NewSession(session.SessionTypeChat, "webchat", "parent-agent")
	require.NoError(t, rootErr)
	// The parent must exist in the store under its own id — transcript
	// appends are strict about it (the parent, by definition, has a live
	// chat session by the time anything is delegated to a child).
	_, parentErr := sessions.CreateSessionWithID(parentID, rootID.ID, session.SessionTypeChat, "webchat", "parent-agent")
	require.NoError(t, parentErr)
	_, createErr := sessions.CreateSessionWithID(childID, parentID, session.SessionTypeChat, "webchat", "worker")
	require.NoError(t, createErr)
	require.NoError(t, sessions.SetMeta(childID, session.MetaPatch{TaskID: &tk.ID}),
		"instrument: the run session's chain names the person-stopped task")

	// The run's upward delivery with the failed outcome a stopped run
	// carries — the same delivery boundary the side-panel row is built on.
	_, delErr := deliverer.Deliver(context.Background(), steer.UpwardEvent{
		ChildSessionID: childID,
		Outcome:        steer.OutcomeFailed,
		Message:        handbackEvent(childID, "r9-sidepanel-final").Message,
	})
	require.NoError(t, delErr, "instrument: the final handback delivers (a final handback is valid under OutcomeFailed)")

	allEntries, readErr := sessions.ReadTranscript(parentID)
	require.NoError(t, readErr)
	stateRows := 0
	for _, e := range allEntries {
		if e.SystemSubtype == session.SystemSubtypeSubagentState && e.SubagentState != nil {
			stateRows++
		}
	}
	require.NotEmpty(t, stateRows,
		"premise: the parent's side panel received this run's subagent_state row at all (the delivery path ran)")
	require.Empty(t, subagentStateRowIDs(t, al, parentID, "failed"),
		"S-6 (CA 21 Dec 21:05Z): the side-panel state row for a person-stopped run is not \"failed\" — the parent's panel must not show the run as failed")
	require.NotEmpty(t, subagentStateRowIDs(t, al, parentID, "stopped"),
		"S-6 (CA 21 Dec 21:05Z + Q-A 21:21Z): the row carries the existing \"stopped\" state (the SPA's six-state domain, where 'stopped' replaces 'cancelled'; the panel's word for it is \"stopped\", src/lib/subagentStatus.tsx 'stopped' case) — no new string")
}

// Test2181NoLoginHumanStop_CountsAsPersonStop_Control is S-1 (c): a stop
// whose landed note actor is the exact bare value "human" — what
// session.StopActorHumanUser writes for an empty user id, an install with no
// login — counts as a person's Stop: stopped_by_user, the stop handback, no
// secret line. Control, green on the audited head (the recorded-Stop check
// accepts any recorded stop).
func Test2181NoLoginHumanStop_CountsAsPersonStop_Control(t *testing.T) {
	r := newFrozenSecretRun(t)
	r.raiseCard(t)
	seen := r9SeenChats(t, r.f.al, r.sid, r.f.root)
	wake := r.submit(t)

	_, stopErr := r.f.al.StopSession(context.Background(), StopRequest{
		SessionID: r.sid,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: ""},
	})
	require.NoError(t, stopErr, "the no-login stop is accepted on the live run")
	rec, loadErr := r.f.al.GetSessionLifecycleStore().Load(r.sid)
	require.NoError(t, loadErr)
	require.NotNil(t, rec.StopNote, "instrument: the stop landed a note")
	require.Equal(t, "human", rec.StopNote.By,
		"instrument: the landed note's actor is the exact bare value session.StopActorHumanUser writes for an empty user id")
	r9StopAndSettle(t, r.f.al, r.tk)
	vetoRec, vetoErr := r.f.al.SecretRequests().Get(r.card.Card.RequestId, r.card.Owner)
	require.NoError(t, vetoErr)
	require.True(t, vetoRec.ResumeStopped,
		"instrument: the stop vetoed the saved request (ResumeStopped) — without the veto this row proves nothing")

	got, getErr := GetTaskStore(r.f.al).Get(r.tk.ID)
	require.NoError(t, getErr)
	require.Equal(t, task.StatusFailed, got.Status, "control: the no-login person stop ends the task Failed")
	require.Equal(t, want2181CancelReason, string(got.CancelReason),
		"S-1 (c) (CA 21:21Z): a stop whose actor is the bare value \"human\" counts as a person's Stop — stopped_by_user is stamped")

	entries, readErr := r.f.al.GetSessionStore().ReadTranscript(r.f.root)
	require.NoError(t, readErr)
	errorShown, stopHandback := false, false
	for _, e := range entries {
		if seen[e.ID] {
			continue
		}
		if strings.Contains(e.Content, "reported an error") {
			errorShown = true
		}
		if strings.Contains(e.Content, "Task run stopped:") {
			stopHandback = true
		}
	}
	require.False(t, errorShown, "control: a person's stop does not frame the ending as an error")
	require.True(t, stopHandback, "S-1 (c) (CA 21:21Z): the bare-\"human\" stop hands the run back with the stop header")

	deliverSavedContinuation2181(r.f.al, wake)
	for _, chat := range []string{r.sid, r.f.root} {
		chatEntries, chatErr := r.f.al.GetSessionStore().ReadTranscript(chat)
		require.NoError(t, chatErr)
		for _, e := range chatEntries {
			if seen[e.ID] {
				continue
			}
			require.NotContains(t, e.Content, want2181NoticeLine,
				"S-1 (c) + founder 21 Dec 16:16Z: the bare-\"human\" stop hides the finished-task line, as any person's Stop does (chat %s, entry %s)", chat, e.ID)
		}
	}
}

// Test2181BareAgentStop_DoesNotCountAsPerson is S-1 (d): a stop whose landed
// note actor is the exact bare value "agent" does NOT count as a person: no
// stopped_by_user cancel reason, the main chat keeps the error-framed
// message (never the stop handback), and the person still gets the
// saved-secret finished-task line. RED on the audited head, where any
// recorded stop counts.
func Test2181BareAgentStop_DoesNotCountAsPerson(t *testing.T) {
	r := newFrozenSecretRun(t)
	r.raiseCard(t)
	seen := r9SeenChats(t, r.f.al, r.sid, r.f.root)
	wake := r.submit(t)

	_, stopErr := r.f.al.StopSession(context.Background(), StopRequest{
		SessionID: r.sid,
		By:        steer.Principal{Kind: steer.PrincipalKindAgent, ID: ""},
	})
	require.NoError(t, stopErr, "the bare-agent stop is accepted on the live run")
	rec, loadErr := r.f.al.GetSessionLifecycleStore().Load(r.sid)
	require.NoError(t, loadErr)
	require.NotNil(t, rec.StopNote, "instrument: the stop landed a note")
	require.Equal(t, "agent", rec.StopNote.By,
		"instrument: the landed note's actor is the exact bare value \"agent\"")
	r9StopAndSettle(t, r.f.al, r.tk)
	vetoRec, vetoErr := r.f.al.SecretRequests().Get(r.card.Card.RequestId, r.card.Owner)
	require.NoError(t, vetoErr)
	require.True(t, vetoRec.ResumeStopped,
		"instrument: the stop vetoed the saved request (ResumeStopped) — without the veto this row proves nothing")

	got, getErr := GetTaskStore(r.f.al).Get(r.tk.ID)
	require.NoError(t, getErr)
	require.Equal(t, task.StatusFailed, got.Status, "instrument: the bare-agent-stopped run's task ends Failed")
	require.NotEqual(t, want2181CancelReason, string(got.CancelReason),
		"S-1 (d) (CA 21:21Z): a stop whose actor is the bare value \"agent\" must not carry the person's stopped_by_user cancel reason — only a person counts")

	entries, readErr := r.f.al.GetSessionStore().ReadTranscript(r.f.root)
	require.NoError(t, readErr)
	errorShown, stopHandback := false, false
	for _, e := range entries {
		if seen[e.ID] {
			continue
		}
		if strings.Contains(e.Content, "reported an error") {
			errorShown = true
		}
		if strings.Contains(e.Content, "Task run stopped:") {
			stopHandback = true
		}
	}
	require.True(t, errorShown,
		"S-1 (d) (CA 21:21Z): a bare-\"agent\" stop still gives the main chat the existing error-framed completion message")
	require.False(t, stopHandback,
		"S-1 (d) (CA 21:21Z): the stop handback (\"Task run stopped:\") is only for a person's stop — a bare-\"agent\" stop must not send it")

	deliverSavedContinuation2181(r.f.al, wake)
	require.Eventually(t, func() bool {
		for _, chat := range []string{r.sid, r.f.root} {
			chatEntries, chatErr := r.f.al.GetSessionStore().ReadTranscript(chat)
			if chatErr != nil {
				return false
			}
			for _, e := range chatEntries {
				if !seen[e.ID] && strings.Contains(e.Content, want2181NoticeLine) {
					return true
				}
			}
		}
		return false
	}, 20*time.Second, 20*time.Millisecond,
		"S-1 (d) + founder 21 Dec 16:16Z: a bare-\"agent\" stop still shows the saved-secret finished-task line — only a person's stop hides it")
}

// Test2181NoLoginQueuedStop_EndsTheTaskAtOnce is S-1 (e): a person's stop
// with NO login — the landed note's actor is the exact bare value "human" —
// of a task launch that is still QUEUED ends the task at once, the same way
// task cancel ends it (the #1557 queued-launch close, whose person check the
// same actor rule governs): failed with the person's stopped_by_user cancel
// reason. It must not stay in progress until the next boot relabels it.
// RED on the audited head, where the bare "human" actor is not accepted, so
// the queued launch's task stays in progress.
func Test2181NoLoginQueuedStop_EndsTheTaskAtOnce(t *testing.T) {
	home, clk := t.TempDir(), newTriggerFakeClock()
	worker := newU2bAsyncWorker()
	p := newU2bLauncherProcess(t, home, clk, worker)
	taskID, sessionID := p.fireQueuedPersonStop(t, worker)
	beforeRuns := p.runs(t, taskID)
	require.Len(t, beforeRuns, 1, "instrument: the delivered queued launch has one real run identity")

	_, stopErr := p.loop.StopSession(context.Background(), StopRequest{
		SessionID: sessionID,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: ""},
	})
	require.NoError(t, stopErr, "the no-login person's stop is accepted on the queued launch")
	u2bAsyncJoin(t, "queued person stop and any executor settlement tail", p.loop.taskExecutor.wg.Wait)

	rec, loadErr := p.loop.GetSessionLifecycleStore().Load(sessionID)
	require.NoError(t, loadErr)
	require.NotNil(t, rec.StopNote, "instrument: the stop landed a note on the queued child")
	require.Equal(t, "human", rec.StopNote.By,
		"instrument: the landed note's actor is the exact bare value session.StopActorHumanUser writes for an empty user id")

	got, getErr := p.loop.taskStore.Get(taskID)
	require.NoError(t, getErr)
	require.Equal(t, task.StatusFailed, got.Status,
		"S-1 (e) (CA Q-B 21:21Z): a no-login person's stop ends the queued launch's task AT ONCE — not in progress until the next boot")
	require.Equal(t, want2181CancelReason, string(got.CancelReason),
		"S-1 (e) (CA Q-B 21:21Z): the queued launch's task carries the person's stopped_by_user cancel reason — the bare \"human\" actor counts as the person here, as everywhere")

	assert.NotEqual(t, InterruptedTaskResult, got.Result,
		"a person's stop is not a gateway interruption (the queued-close contract)")
	p.stop()
}
