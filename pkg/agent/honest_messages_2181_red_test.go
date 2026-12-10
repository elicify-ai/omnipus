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
// leaves in the owner's chat quotes the WHOLE routine prompt with %q. The issue
// asks for the task title and a one-line reason instead.
func TestHonest2181_A4_BlockedOutcomeLineQuotesTitleNotWholePrompt(t *testing.T) {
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

	if rec.Prompt == "" {
		t.Fatal("BLOCKED: fixture goal has no prompt to look for")
	}
	if strings.Contains(e.Content, rec.Prompt) {
		t.Errorf("the outcome line quotes the whole goal prompt %q: %q", rec.Prompt, e.Content)
	}
	if !strings.Contains(e.Content, tk.Title) {
		t.Errorf("the outcome line does not name the task title %q: %q", tk.Title, e.Content)
	}
	if !strings.Contains(e.Content, reason) {
		t.Errorf("the outcome line lost the one-line reason %q: %q", reason, e.Content)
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
// sentence. PROPOSED: the stored reason names the classified code. The issue
// asks for a stored code AND redacted cause on the run record; the run record
// has no field for it today (see report: missing seam).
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
	if !strings.Contains(got.Result, string(code)) {
		t.Errorf("the failed run's stored reason %q does not name the classified code %q", got.Result, code)
	}
}

// A7 (task_trigger.go markMissedFires/recordMissed): a fire missed while the
// app was down is written as a "missed" run record and a log line, and the
// owner is never told. PROPOSED wording: the notice names the routine and says
// it was not replayed. The channel observed here is the existing owner-wake
// observer (asyncNotifier); the Chief Architect may move the channel.
func TestHonest2181_A7_MissedFireTellsTheOwnerOnceNotTwice(t *testing.T) {
	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	var mu sync.Mutex
	var notices []string
	al.asyncNotifier.registerObserver(func(ev AsyncNotifyEvent) {
		mu.Lock()
		notices = append(notices, ev.Content)
		mu.Unlock()
	})
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, c := range notices {
			if strings.Contains(c, "renewal-burn-sweep") && strings.Contains(strings.ToLower(c), "not replayed") {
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
		t.Errorf("owner notices after the first boot = %d, want exactly 1 naming the routine and saying it was not replayed", n)
	}
	clk.Advance(time.Minute)
	boot()
	if n := count(); n > 1 {
		t.Errorf("owner notices after the second boot = %d, want still 1", n)
	}
}

// B10 (address_router.go checkPeerAdmission): a send to a pair that is not an
// eligible main says only "ws-1/<agent> is not an eligible main (...)". When
// the agent is a member of ANOTHER workspace the refusal must name that
// workspace. Seam note: AddressDeps only offers PairEligible(ws, agent), so the
// router cannot look the agent up elsewhere; the minimal seam is a lookup such
// as WorkspacesOfAgent(agentID) ([]string, error) on AddressDeps.
func TestHonest2181_B10_RefusalNamesTheWorkspaceTheAgentLivesIn(t *testing.T) {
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
	if !strings.Contains(err.Error(), elsewhere) {
		t.Errorf("the refusal does not name the workspace %q the agent lives in: %v", elsewhere, err)
	}
}
