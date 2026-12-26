package agent

// FROZEN SECURITY TESTS for #2181 fix round 4 (test author's versions; the
// developer's zz_* files are uncommitted evidence only — qa-lead owns the
// frozen tests). Expected values come from the spec and the CA rulings only,
// never from the implementation:
//
//   - spec L27 rules (a)/(b)/(c) via founder B4 answer A (10 Dec 2026,
//     17:59:58Z): a person-started run asks in its own run chat (a); a run
//     asks only when a person can be reached, proven by a readable person
//     chat origin (b); a scheduled/heartbeat/verifier/system-originated
//     entry with nobody driving is refused at once (c).
//   - CA U3 (13:58Z sort): the re-entry follows the ROOT — a system entry
//     into a finished root is rule (c); CA-B4-1/B4-2 (10 Dec 18:48Z);
//     CA F2 condition 1 (23:15Z): the chat-origin walk follows only the
//     delegate-hop link the launcher writes at run creation.
//   - CHECK-fix4-sonnet.md requirements F-T1 (the walk test must prove the
//     walk follows a real delegate hop, not only refuse at the first step)
//     and F-T2 ((a) and (b) need positive controls).
//
// RED on eafdd429c3 (fix round 3) where the old code differs; GREEN on
// 40a17552d4 (fix round 4). Proven -race -count=3, plain heavy.

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// (a) A steered system wake into a FINISHED person-started task root is
// refused at once (rule (c): a system-originated entry has nobody driving —
// the person who started the root is not on this turn; CA U3 13:58Z), with
// the R4 task/plan refusal wording. The F-T2 positive control: a person's
// REVIVAL of the same finished root (wake == nil) still asks — the refusal
// keys on the system origin, never on the finished state.
func Test2181Frozen_SteeredWakeIntoFinishedTaskRoot_Refused_RevivalAsks(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Home = filepath.Join(home, "workspace")
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "frozen2181-script"}
	cfg.Agents.Defaults.MaxToolIterations = 3
	cfg.Agents.List = []config.AgentConfig{{ID: testDefaultAgentID, Name: "Mia"}}
	cfg.Planning.GoalMaxRounds = 1
	provider := testutil.NewScenario().WithText("done")
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustNewAgentLoop(t, cfg, msgBus, provider)
	t.Cleanup(al.Close)
	installTestSessionLauncher(t, al)

	oneAttempt := 1
	tk := createTaskWithGoal(t, al, &task.Task{
		Title:       "Frozen 2181 person run",
		Prompt:      "Say done.",
		Description: "A person-started task run that ends before the wake arrives.",
		AgentID:     testDefaultAgentID,
		Action:      task.ActionLLM,
		Priority:    3,
		WorkspaceID: testHarnessWorkspaceMembershipID,
		Status:      task.StatusNext,
		MaxAttempts: &oneAttempt,
		Criteria:    []task.AcceptanceCriterion{proseCriterion("c1", "The run has run.")},
	}, "The run has run.")
	// The person's Board Start, as the production route does it: the status
	// moves to in_progress, then StartTaskNow with no initiator (spec row T2).
	inProgress := task.StatusInProgress
	_, err := GetTaskStore(al).Update(tk.ID, task.Patch{Status: &inProgress})
	require.NoError(t, err)
	_, err = GetTaskExecutor(al).StartTaskNow(context.Background(), tk.ID)
	require.NoError(t, err)
	final := waitForUnattendedRunEnd(t, al, tk.ID)
	require.NotEmpty(t, final.SessionID)

	// Instrument: the finished root is an attended (a) root whose task has
	// ended — otherwise the wake below proves nothing.
	att := al.classifySessionChain(final.SessionID, "")
	require.False(t, att.Unattended, "instrument: a person-started run is attended (T2; rule (a))")
	require.Equal(t, final.SessionID, att.ApprovalSessionID,
		"instrument: the (a) root asks in its own run chat")
	require.True(t, att.RootFinished, "instrument: the root's task has ended")

	rec, err := al.GetSessionLifecycleStore().Load(final.SessionID)
	require.NoError(t, err)

	// The steered system wake (reconstructSteeredTurn's wake entry — the
	// processSteeredSystemWake path): rule (c) refuses at once.
	ts, err := al.reconstructSteeredTurn(rec, &steer.WakeInput{MessageID: "frozen2181-wake", Generation: rec.Generation})
	require.NoError(t, err, "the steered wake path must build the turn for this record")
	require.True(t, ts.opts.AutoDenyAsk,
		"rule (c) / CA U3: a system wake into a finished person-started task root has nobody driving it: refused at once, never asked")
	require.Equal(t, autoDenyTaskPlanReason, ts.opts.askRefusalReason,
		"R4: the task/plan refusal wording for a task chain")

	// F-T2 positive control: the person's revival of the SAME finished root
	// still asks — a revival (wake == nil) is not a system-originated entry.
	rev, err := al.reconstructSteeredTurn(rec, nil)
	require.NoError(t, err, "the revival path must build the turn for this record")
	require.False(t, rev.opts.AutoDenyAsk,
		"F-T2: a person's revival of the same finished root still asks (rule (a)); the refusal keys on the system origin, never on the finished state")
}

// (b) Rule (b) fails closed: a run asks only when a person can be REACHED,
// and a person chat is proven by a readable lifecycle record with a person
// origin. A session with no record — a plan-engine-minted owner, its
// supervision session, or any chat whose record is gone — proves no person
// chat, so the run is refused there, never asked in a session nobody
// watches. The F-T2 positive control: a recorded person chat still counts.
// Complement: a recorded session whose origin is not a person chat
// (scheduled) is refused too.
func Test2181Frozen_NoLifecycleRecordFailsClosed_RecordedPersonChatAsks(t *testing.T) {
	h := newPlanWakeHarness(t)
	withLifecycleStore(t, h)

	ownerID, err := h.pe.mintPlanSession(testPlanOwnerAgentID, "Plan: frozen2181")
	require.NoError(t, err)
	supID, err := h.pe.mintPlanSession(testPlanOwnerAgentID, "Plan supervision: frozen2181")
	require.NoError(t, err)
	// Instrument: the plan engine mints sessions with no lifecycle record —
	// that absence is exactly what rule (b) must refuse on.
	_, loadErr := h.al.GetSessionLifecycleStore().Load(ownerID)
	require.ErrorIs(t, loadErr, session.ErrLifecycleNotFound,
		"instrument: plan-engine sessions have no lifecycle record")

	sessions := h.al.GetSessionStore()
	// A legacy chat with no record (the refusals must not depend on where a
	// session came from, only on the missing proof).
	noRecordChat, err := sessions.NewSession(session.SessionTypeChat, "webchat", testPlanOwnerAgentID)
	require.NoError(t, err)
	// A recorded session whose origin is NOT a person chat.
	scheduledRec, err := sessions.NewSession(session.SessionTypeTask, "", testPlanOwnerAgentID)
	require.NoError(t, err)
	require.NoError(t, h.al.GetSessionLifecycleStore().Persist(&session.LifecycleRecord{
		SessionID: scheduledRec.ID, Generation: 1, State: session.LifecycleRunning,
		Origin: &session.Origin{Kind: session.OriginKindScheduled}, AgentID: testPlanOwnerAgentID,
		OwnerScopeKind: session.OwnerScopeHuman,
	}))
	// F-T2 positive control: a recorded person chat.
	personChat, err := sessions.NewSession(session.SessionTypeChat, "webchat", testPlanOwnerAgentID)
	require.NoError(t, err)
	require.NoError(t, h.al.GetSessionLifecycleStore().Persist(&session.LifecycleRecord{
		SessionID: personChat.ID, Generation: 1, State: session.LifecycleRunning,
		Origin: &session.Origin{Kind: session.OriginKindChat}, AgentID: testPlanOwnerAgentID,
		OwnerScopeKind: session.OwnerScopeHuman,
	}))

	for name, id := range map[string]string{
		"plan owner":                    ownerID,
		"plan supervision":              supID,
		"chat with no lifecycle record": noRecordChat.ID,
	} {
		require.Empty(t, h.al.initiatorPersonChat(id),
			"rule (b), %s: a session with no lifecycle record proves no person chat — the run is refused (fail closed), never asked in a session nobody watches", name)
	}
	require.Empty(t, h.al.initiatorPersonChat(scheduledRec.ID),
		"rule (b): a recorded session with a non-person origin (scheduled) is no person chat either")
	require.Equal(t, personChat.ID, h.al.initiatorPersonChat(personChat.ID),
		"F-T2 control: a recorded person chat still counts as the run's chat origin")
}

// (c) CA F2 condition 1 (23:15Z) + CHECK F-T1: the chat-origin walk follows
// ONLY the delegate-hop link the launcher writes at run creation, and rule
// (b)'s fail-closed applies at EVERY hop. The proof needs both directions:
//
//   - POSITIVE (F-T1): a REAL helper launched (via the real delegate tool)
//     from a recorded person chat resolves, through its delegate hop, to
//     that person chat — the run asks there. A walk that never followed
//     hops must fail this.
//   - NEGATIVE real hop: a helper launched from a plan-shaped initiator
//     (a task-type session with no lifecycle record, as the plan engine
//     mints them) is refused: the hop IS followed, and the initiator's
//     missing record fails the walk closed mid-chain.
//   - NEGATIVE forged links: a parent link on a session that was not
//     launched as a helper is never followed — neither on a recordless
//     session (first-step refusal) nor on a scheduled-origin record.
func Test2181Frozen_WalkFollowsRealDelegateHop_ForgedLinksNotFollowed(t *testing.T) {
	al, _, _ := newSR2181Loop(t, 0 /* parks */, false /* ignoreCtx */)
	sessions := al.GetSessionStore()
	lifecycle := al.GetSessionLifecycleStore()

	// The recorded person chat the positive hop hangs from.
	personChat, err := sessions.NewSession(session.SessionTypeChat, "webchat", testDefaultAgentID)
	require.NoError(t, err)
	require.NoError(t, lifecycle.Persist(&session.LifecycleRecord{
		SessionID: personChat.ID, Generation: 1, State: session.LifecycleRunning,
		Origin: &session.Origin{Kind: session.OriginKindChat}, AgentID: testDefaultAgentID,
		WorkspaceID: testHarnessWorkspaceMembershipID, OwnerScopeKind: session.OwnerScopeHuman,
	}))

	// POSITIVE (F-T1): a real delegate launch from the person chat.
	sr2181Launch(t, al, personChat.ID)
	helperOfPerson := sr2181HelperSession
	require.Eventually(t, func() bool {
		rec, loadErr := lifecycle.Load(helperOfPerson)
		meta, metaErr := sessions.GetMeta(helperOfPerson)
		return loadErr == nil && rec != nil && rec.Origin != nil &&
			rec.Origin.Kind == session.OriginKindDelegate &&
			metaErr == nil && meta != nil && meta.ParentSessionID == personChat.ID
	}, 15*time.Second, 10*time.Millisecond,
		"instrument: the real delegate launch wrote the helper's delegate origin and its parent link")
	require.Equal(t, personChat.ID, al.initiatorPersonChat(helperOfPerson),
		"F-T1 positive: the walk follows the real delegate hop and resolves to the person chat — the run asks there (rule (b))")

	// NEGATIVE real hop (F-T1): a delegate-origin record whose hop leads to a
	// plan-shaped initiator (a task-type session with no lifecycle record —
	// as the plan engine mints them; CA-B4-2: no record proves no person
	// chat). The delegate TOOL itself refuses to launch from such a
	// initiator (observed identically on both proof trees, launcher
	// validation: "origin kind task requires origin.task_id"), so the
	// helper-of-recordless-initiator record is built as a WALK-LEVEL fixture:
	// a byte-for-byte copy of the real helper's launcher-written record under
	// its own session id, with its hop retargeted at the initiator. The walk
	// is the unit under test; it must follow the hop and fail closed at the
	// recordless initiator.
	ownerShaped, err := sessions.NewSession(session.SessionTypeTask, "", testDefaultAgentID)
	require.NoError(t, err)
	recOfPerson, err := lifecycle.Load(helperOfPerson)
	require.NoError(t, err)
	helperOfOwnerSession, err := sessions.NewSession(session.SessionTypeTask, "", testDefaultAgentID)
	require.NoError(t, err)
	helperOfOwner := *recOfPerson
	helperOfOwner.SessionID = helperOfOwnerSession.ID
	require.NoError(t, lifecycle.Persist(&helperOfOwner))
	require.NoError(t, sessions.SetMeta(helperOfOwnerSession.ID, session.MetaPatch{ParentSessionID: &ownerShaped.ID}))
	require.Empty(t, al.initiatorPersonChat(helperOfOwner.SessionID),
		"F-T1 negative: the hop to the initiator IS followed, and the initiator's missing record fails the walk closed — the run is refused, never asked at the helper or at the recordless initiator")

	// NEGATIVE forged links: a parent link written by nobody's launch.
	forgedNoRecord, err := sessions.NewSession(session.SessionTypeTask, "", testDefaultAgentID)
	require.NoError(t, err)
	parent := personChat.ID
	require.NoError(t, sessions.SetMeta(forgedNoRecord.ID, session.MetaPatch{ParentSessionID: &parent}))
	require.Empty(t, al.initiatorPersonChat(forgedNoRecord.ID),
		"F2 condition 1: a parent link on a session that was never launched as a helper is not followed (no lifecycle record at the first step)")
	forgedScheduled, err := sessions.NewSession(session.SessionTypeTask, "", testDefaultAgentID)
	require.NoError(t, err)
	require.NoError(t, sessions.SetMeta(forgedScheduled.ID, session.MetaPatch{ParentSessionID: &parent}))
	require.NoError(t, lifecycle.Persist(&session.LifecycleRecord{
		SessionID: forgedScheduled.ID, Generation: 1, State: session.LifecycleRunning,
		Origin: &session.Origin{Kind: session.OriginKindScheduled}, AgentID: testDefaultAgentID,
		OwnerScopeKind: session.OwnerScopeHuman,
	}))
	require.Empty(t, al.initiatorPersonChat(forgedScheduled.ID),
		"F2 condition 1: a parent link on a scheduled-origin record is not followed either — a scheduled session is nobody's person chat")
}
