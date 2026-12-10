// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// honest_messages_2181_red_test.go holds RED tests for epic #2181, family
// "honest messages": A4, A6, A7, B10. Each test fails TODAY for the reason
// named in its comment and must pass once the item is fixed. No production
// code was changed to write them (R2). Wording the issue does not fix is
// marked PROPOSED and awaits the Chief Architect.
package agent

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// A4 (goal_outcome.go taskGoalOutcomeInput): the outcome line a blocked task
// leaves in the owner's chat quotes the WHOLE routine prompt with %q. CA ruling
// (round 2): the line is exactly `Routine "<title>" stopped: Blocked: <reason>`,
// no word "error". The title comes from the task record the run already has
// (rec.OwnerID -> task store), not from a goal.Goal field.
func TestHonest2181_A4_BlockedOutcomeLineIsRoutineTitleStoppedBlockedReason(t *testing.T) {
	const reason = "the report is saved; the judge window cannot show the earlier calls"
	worker := newClaimingWorker(turnClaimBlocked(reason))
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	t.Cleanup(tools.SetTaskGoalEndedHook(al.recordTaskGoalOutcome))
	judgeInst.Provider = &b6ScriptedJudge{metFromCall: 1, reason: "unused"}
	tk := newRunLoopTask(t, al, nil)

	final := runTaskUntilTerminal(t, al, tk.ID, 1)
	rec := waitForGoalState(t, tk.ID, generated.GoalStateExhausted)
	store := al.GetSessionStore()
	waitForGoalOutcomeEntry(t, store, final.SessionID)
	e := requireOneGoalOutcome(t, store, final.SessionID, rec.GoalID)

	stored, gerr := al.taskStore.Get(rec.OwnerID)
	if gerr != nil || stored.Title == "" {
		t.Fatalf("BLOCKED: the task record the run already has gives no title (%v)", gerr)
	}
	want := fmt.Sprintf("Routine %q stopped: Blocked: %s", stored.Title, reason)
	if e.Content != want {
		t.Errorf("outcome line = %q, want exactly %q", e.Content, want)
	}
	if strings.Contains(strings.ToLower(e.Content), "error") {
		t.Errorf("the outcome line says error: %q", e.Content)
	}
}

// A4 (steer_audience.go deliverySummary): a fatal message whose text is a
// "Blocked: ..." task reason reaches the owner as "A delegated session reported
// an error: Blocked: ...". PROPOSED: a blocked claim is not an error and must
// not be introduced as one.
func TestHonest2181_A4_BlockedReasonIsNotIntroducedAsAnError(t *testing.T) {
	var msg generated.SessionMessage
	if err := msg.FromSessionMessageError(generated.SessionMessageError{
		Fatal: true, Text: "Blocked: the report is saved; the check could not see the earlier calls",
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("BLOCKED: build fixture message: %v", err)
	}
	got := deliverySummary(msg)
	if !strings.Contains(got, "Blocked: the report is saved") {
		t.Fatalf("BLOCKED: the summary lost the reason: %q", got)
	}
	if strings.Contains(strings.ToLower(got), "reported an error") {
		t.Errorf("a blocked claim is introduced as an error: %q", got)
	}
}

// A6 (task_executor.go transitionTaskLifecycle, called from task_run_loop.go
// finishRunTurn and again from finalizeTaskLifecycle): a failed run moves its
// session to terminal "failed" and then tries to move it again, so the gateway
// log carries "terminal record is immutable" for every failed run. The issue:
// "do not call a lifecycle transition on a session that is already terminal".
func TestHonest2181_A6_FailedRunDoesNotTransitionATerminalLifecycle(t *testing.T) {
	isolateSensitiveValueReplacer(t)
	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	t.Cleanup(tools.SetTaskGoalEndedHook(al.recordTaskGoalOutcome))
	ls := session.NewLifecycleStore(filepath.Join(t.TempDir(), "session_lifecycle"))
	ensureOrdinaryGoalRuntimeForTest(t, al)
	al.SetSessionMessagingStores(al.GetMessageInboxStore(), ls)
	al.taskExecutor.SetLifecycleStore(ls)
	readLog := captureLogFile(t, logger.WARN)
	tk := newRunLoopTask(t, al, nil)

	terr := fmt.Errorf("LLM call failed after retries: %w", &common.ProviderError{Status: 404, Body: "x", BodyPreview: "x"})
	claimed, err := al.taskStore.ClaimForRun(tk.ID, time.Now())
	if err != nil {
		t.Fatalf("ClaimForRun: %v", err)
	}
	sid, serr := al.taskExecutor.createTaskSessionSync(claimed)
	if serr != nil || sid == "" {
		t.Fatalf("createTaskSessionSync: %q %v", sid, serr)
	}
	al.taskExecutor.executeTaskRun(context.Background(), claimed, sid, "", nil,
		func(string) (string, error) { return "", terr })

	rec, lerr := ls.Load(sid)
	if lerr != nil || rec.State != session.LifecycleFailed {
		t.Fatalf("BLOCKED: the run's lifecycle record is not failed (%v, %+v)", lerr, rec)
	}
	if log := readLog(); strings.Contains(log, "terminal record is immutable") {
		t.Errorf("a failed run transitioned an already-terminal lifecycle record:\n%s", log)
	}
}

// A6 (task_run_loop.go finishRunTurn, "execution error: "+plain): the provider
// code the turn error classified to (here provider_error) is dropped; the task
// result, which the run record repeats, carries only the shared "can't tell why"
// sentence. CA wording: the reason text starts with the code.
func TestHonest2181_A6_FailedRunStoresTheClassifiedCause(t *testing.T) {
	isolateSensitiveValueReplacer(t)
	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	t.Cleanup(tools.SetTaskGoalEndedHook(al.recordTaskGoalOutcome))
	tk := newRunLoopTask(t, al, nil)
	terr := fmt.Errorf("LLM call failed after retries: %w", &common.ProviderError{Status: 404, Body: "x", BodyPreview: "x"})
	code := TranslateTurnError(terr).Code
	if code != CodeProviderError {
		t.Fatalf("BLOCKED: fixture classifies to %q, want %q", code, CodeProviderError)
	}
	claimed, err := al.taskStore.ClaimForRun(tk.ID, time.Now())
	if err != nil {
		t.Fatalf("ClaimForRun: %v", err)
	}
	sid, _ := al.taskExecutor.createTaskSessionSync(claimed)
	al.taskExecutor.executeTaskRun(context.Background(), claimed, sid, "", nil,
		func(string) (string, error) { return "", terr })
	got, gerr := al.taskStore.Get(tk.ID)
	if gerr != nil {
		t.Fatalf("Get: %v", gerr)
	}
	// CA ruling (round 2): no new cause-code field on the task run; the run
	// record carries no typed code today, so the reason text itself starts with
	// the code: "provider_error: <plain message>". The stored result wraps the
	// reason ("The previous run ... failed (attempt n of m): <reason>"), so the
	// check is that the code, a colon and the plain message appear together,
	// and that the old "execution error: " lead-in no longer precedes them.
	wantReason := string(code) + ": " + UserMessageForCode(code)
	if !strings.Contains(got.Result, wantReason) {
		t.Errorf("the failed run's stored reason %q does not contain %q", got.Result, wantReason)
	}
	if strings.Contains(got.Result, "execution error: "+UserMessageForCode(code)) {
		t.Errorf("the stored reason still starts with the old lead-in instead of the code: %q", got.Result)
	}
}

// A7 (task_trigger.go markMissedFires/recordMissed): a fire missed while the
// app was down is written as a "missed" run record and a log line, and the
// owner is never told. CA ruling (round 2): one line in the owner's chat,
// `"<routine>" did not run on <day>: Omnipus was not running at that time.`
// The <day> format is not fixed by the ruling; the test requires the weekday
// name of the missed instant inside it. The channel observed is the existing
// owner-wake observer (asyncNotifier).
func TestHonest2181_A7_MissedFireTellsTheOwnerOnceNotTwice(t *testing.T) {
	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	var mu sync.Mutex
	var notices []string
	al.asyncNotifier.registerObserver(func(ev AsyncNotifyEvent) {
		mu.Lock()
		notices = append(notices, ev.Content)
		mu.Unlock()
	})
	var missedDay string // weekday name of the missed instant, set below
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, c := range notices {
			if strings.HasPrefix(c, `"renewal-burn-sweep" did not run on `) &&
				strings.HasSuffix(c, ": Omnipus was not running at that time.") &&
				!strings.Contains(c, "\n") && strings.Contains(c, missedDay) {
				n++
			}
		}
		return n
	}

	dir := t.TempDir()
	store := al.taskStore
	storePath := filepath.Join(dir, "triggers", "jobs.json")
	clk := newTriggerFakeClock()
	s1 := NewTaskTriggerScheduler(storePath, store, al.taskExecutor)
	s1.dispatch = (&dispatchRecorder{}).dispatch
	s1.SetClock(clk)
	if err := s1.Start(); err != nil {
		t.Fatalf("process 1 Start: %v", err)
	}
	rule, tz := "FREQ=WEEKLY;COUNT=5", "UTC"
	dtstart := clk.Now().Add(time.Minute).UnixMilli()
	tsk := &task.Task{
		Title: "renewal-burn-sweep", Prompt: "audit renewals", Action: task.ActionLLM, Status: task.StatusNext,
		AgentID: "native-agent", WorkspaceID: "default",
		Trigger: &task.Trigger{Type: task.TriggerRecurring,
			Config: task.TriggerConfig{Rrule: &rule, DtstartMs: &dtstart, Tz: &tz}},
	}
	if err := store.Create(tsk); err != nil {
		t.Fatalf("create task: %v", err)
	}
	s1.OnTaskUpserted(tsk)
	mu.Lock()
	missedDay = time.UnixMilli(armedInstantLocked(t, s1, tsk.ID)).UTC().Weekday().String()
	mu.Unlock()
	s1.Stop()
	clk.Advance(2 * time.Minute) // the Monday passes while the app is down

	boot := func() {
		s := NewTaskTriggerScheduler(storePath, store, al.taskExecutor)
		s.dispatch = (&dispatchRecorder{}).dispatch
		s.SetClock(clk)
		if err := s.StartAfterPhysicalBoot(); err != nil {
			t.Fatalf("StartAfterPhysicalBoot: %v", err)
		}
		if err := s.Reconcile(); err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
		s.Stop()
	}
	boot()
	if got := len(missedRuns(t, store, tsk.ID)); got != 1 {
		t.Fatalf("BLOCKED: expected one missed run record, got %d", got)
	}
	if n := count(); n != 1 {
		t.Errorf("owner notices after the first boot = %d, want exactly 1 one-line notice (routine, day, 'Omnipus was not running at that time.')", n)
	}
	clk.Advance(time.Minute)
	boot()
	if n := count(); n > 1 {
		t.Errorf("owner notices after the second boot = %d, want still 1", n)
	}
}

// B10 (address_router.go checkPeerAdmission): CA ruling (round 2, a
// CA-driven correction of the author's own earlier assertion, NOT a weakening):
// the refusal must NOT name the other workspace. It must say exactly
// `<agent> is not in this workspace. Use list_agents to see who you can
// message.` No new lookup method. The round-1 test asserted the refusal
// contained "ws-2"; that is wrong under the ruling and is replaced here, with
// a negative assertion added.
func TestHonest2181_B10_RefusalSaysNotInThisWorkspaceAndPointsToListAgents(t *testing.T) {
	f := newAddrFixture(t)
	const elsewhere = "ws-2"
	f.deps.eligible = map[string]bool{elsewhere + "/" + addrReceiver: true}
	_, err := f.r.SendPeer(context.Background(), f.peerReq()) // addressed to ws-1/<receiver>
	if err == nil {
		t.Fatal("BLOCKED: the send was admitted")
	}
	if !errors.Is(err, ErrPeerRefused) {
		t.Fatalf("BLOCKED: not a peer refusal: %v", err)
	}
	want := addrReceiver + " is not in this workspace. Use list_agents to see who you can message."
	if !strings.Contains(err.Error(), want) {
		t.Errorf("the refusal %q does not contain %q", err.Error(), want)
	}
	if strings.Contains(err.Error(), elsewhere) {
		t.Errorf("the refusal names the other workspace %q: %v", elsewhere, err)
	}
}

// A6 (OPEN, not ruled by the CA; boot_sweep.go SteerBootRecovery.Run): a
// session classified invalid_edge is refused with an operator notice on EVERY
// boot (44 lines per session in the live log). The issue asks for one notice,
// then stop. Harness: the existing SteerBootRecovery fixtures and the
// steer_classify_test.go helpers. A "second boot" is another Run over the same
// stores.
func TestHonest2181_A6_InvalidEdgeSessionIsNoticedOnceAcrossBoots(t *testing.T) {
	lifecycle, unified := newTestClassifierStores(t)
	steerer := newMetaSession(t, unified, session.SessionTypeChat, "")
	imposter := newMetaSession(t, unified, session.SessionTypeChat, "")
	child := newMetaSession(t, unified, session.SessionTypeDelegate, imposter)
	if err := lifecycle.Persist(&session.LifecycleRecord{
		SessionID: child, State: session.LifecycleFailed, FailedReason: "execution_error", Generation: 1,
		OwnerScopeKind: session.OwnerScopeParentSession, OwnerScopeID: steerer,
		WorkspaceID: "ws-1", AgentID: "worker",
		Origin:    &session.Origin{Kind: session.OriginKindDelegate, CallID: "call-1"},
		SteeredBy: &session.SteeredBy{SteeringSessionID: steerer, RootSessionID: steerer},
	}); err != nil {
		t.Fatalf("Persist: %v", err)
	}
	inbox := session.NewMessageInboxStore(filepath.Join(t.TempDir(), "session_messages"))
	var notices []string
	boot := func() {
		r := &SteerBootRecovery{
			Lifecycle: lifecycle, Sessions: unified, Inbox: inbox,
			Classifier:     NewSteerRecordClassifier(lifecycle, unified),
			OperatorNotice: func(m string) { notices = append(notices, m) },
		}
		_ = r.Run(context.Background())
	}
	refused := func() int {
		n := 0
		for _, m := range notices {
			if strings.Contains(m, child) && strings.Contains(m, "classification invalid_edge") {
				n++
			}
		}
		return n
	}
	boot()
	if got := refused(); got != 1 {
		t.Fatalf("BLOCKED: first boot gave %d invalid_edge notices, want 1 (notices: %v)", got, notices)
	}
	boot()
	boot()
	if got := refused(); got != 1 {
		t.Errorf("invalid_edge notices after three boots = %d, want 1 (one notice, then stop)", got)
	}
}
