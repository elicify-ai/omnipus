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
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
	_ "time/tzdata" // embed IANA zone data so the A7 America/Los_Angeles lookup never depends on the host (R4: no skip)

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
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
	// Round 3 (CA ruling 17:50Z): the live title is `Routine: renewal-burn-sweep`;
	// the line shows the routine's plain name, so only the known `Routine: `
	// prefix is stripped (no new field).
	const liveTitle = "Routine: renewal-burn-sweep"
	tk := createTaskWithGoal(t, al, &task.Task{
		Title: liveTitle, Prompt: "Write report.md summarising the three supplier quotes.",
		Action: task.ActionLLM, AgentID: "native-agent", Priority: 3, WorkspaceID: "default",
		Status:   task.StatusNext,
		Criteria: []task.AcceptanceCriterion{proseCriterion("", "report.md lists all three supplier quotes")},
	}, "no credentials appear in report.md")

	final := runTaskUntilTerminal(t, al, tk.ID, 1)
	rec := waitForGoalState(t, tk.ID, generated.GoalStateExhausted)
	store := al.GetSessionStore()
	waitForGoalOutcomeEntry(t, store, final.SessionID)
	e := requireOneGoalOutcome(t, store, final.SessionID, rec.GoalID)

	stored, gerr := al.taskStore.Get(rec.OwnerID)
	if gerr != nil || stored.Title != liveTitle {
		t.Fatalf("BLOCKED: the task record the run already has gives title %q (%v), want %q", stored.Title, gerr, liveTitle)
	}
	want := fmt.Sprintf("Routine %q stopped: Blocked: %s", strings.TrimPrefix(stored.Title, "Routine: "), reason)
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

// A4 guard (round 3, Opus check): only the BLOCKED wording changes. A genuine
// fatal error must still be introduced as an error, so a fix that drops
// "reported an error" for every fatal message fails here. GREEN today by design;
// it protects the fix from over-reaching.
func TestHonest2181_A4_GenuineFatalErrorIsStillIntroducedAsAnError(t *testing.T) {
	var msg generated.SessionMessage
	if err := msg.FromSessionMessageError(generated.SessionMessageError{
		Fatal: true, Text: "The provider rejected the request (HTTP 400).", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("BLOCKED: build fixture message: %v", err)
	}
	got := deliverySummary(msg)
	if !strings.Contains(got, "reported an error") || !strings.Contains(got, "The provider rejected the request") {
		t.Errorf("a genuine fatal error lost its error introduction or its text: %q", got)
	}
}

// a6WrapperRe is the fixed lead-in the stored task result puts before the
// run's reason when the task will be tried again.
var a6WrapperRe = regexp.MustCompile(`^The previous run of this task failed \(attempt \d+ of \d+\): `)

// a6FailedRun drives ONE failed worker turn on a task with the lifecycle store
// wired, and returns the loop, the task, the run's session id and a reader over
// everything logged at DEBUG and above.
func a6FailedRun(t *testing.T, maxAttempts *int, terr error) (*AgentLoop, *task.Task, string, *session.LifecycleStore, func() string) {
	t.Helper()
	isolateSensitiveValueReplacer(t)
	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	t.Cleanup(tools.SetTaskGoalEndedHook(al.recordTaskGoalOutcome))
	ls := session.NewLifecycleStore(filepath.Join(t.TempDir(), "session_lifecycle"))
	ensureOrdinaryGoalRuntimeForTest(t, al)
	al.SetSessionMessagingStores(al.GetMessageInboxStore(), ls)
	al.taskExecutor.SetLifecycleStore(ls)
	readLog := captureLogFile(t, logger.DEBUG) // DEBUG: a lowered log level must not hide the bug
	tk := newRunLoopTask(t, al, maxAttempts)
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
	return al, tk, sid, ls, readLog
}

func a6ProviderErr(status int) error {
	return fmt.Errorf("LLM call failed after retries: %w", &common.ProviderError{Status: status, Body: "x", BodyPreview: "x"})
}

// A6 (round 3 correction): the second lifecycle transition seen on a failed
// run is `state:"stopped"` from task_executor_judge.go::supersedeTaskSession,
// called when the run restarts (attempt n of m, n < m), NOT from
// finalizeTaskLifecycle. The final attempt takes the other path
// (finalizeTaskLifecycle / task_failed); both cases are run here. The CA ruling
// is a plain code fix: do not move an already-terminal session again.
//
// The check does not depend on the log level: the log is captured at DEBUG, so
// a fix that merely logs the "immutable" error at a lower level still fails.
// Round 4 (CA ruling 17:59Z): no new seam. The cover is the stored record plus
// the DEBUG log. The stored-record check (state failed, reason execution_error)
// cannot go red on a restored second call, because the store REFUSES that
// write and the record stays as it was; the DEBUG-log check is the one that
// goes red. A fix that swallows the refusal with no log at all is an accepted
// gap, covered by the checker's diff read. Mutant for the checker: put the
// second transition call back; the DEBUG-log check must go red.
func TestHonest2181_A6_FailedRunDoesNotTransitionATerminalLifecycle(t *testing.T) {
	one := 1
	for _, tc := range []struct {
		name        string
		maxAttempts *int
	}{
		{"restart_path_attempt_1_of_3_supersedeTaskSession", nil},
		{"final_attempt_path_finalizeTaskLifecycle", &one},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, sid, ls, readLog := a6FailedRun(t, tc.maxAttempts, a6ProviderErr(404))
			rec, lerr := ls.Load(sid)
			if lerr != nil || rec.State != session.LifecycleFailed || rec.FailedReason != "execution_error" {
				t.Fatalf("BLOCKED: the run's lifecycle record is not failed/execution_error (%v, %+v)", lerr, rec)
			}
			log := readLog()
			for _, bad := range []string{"terminal record is immutable", "dual-store transition failed"} {
				if strings.Contains(log, bad) {
					t.Errorf("a failed run moved an already-terminal lifecycle record again (log carries %q):\n%s", bad, log)
				}
			}
		})
	}
}

// A6 (task_run_loop.go finishRunTurn, "execution error: "+plain): the typed
// code the turn error classified to is dropped; the stored reason carries only
// the plain sentence, which is shared by several codes. CA ruling: no new
// field; the reason text itself starts with the code. Round 3 (Opus check):
// the fixed wrapper `The previous run of this task failed (attempt n of m): `
// is stripped and the REMAINDER must start with `<code>: `; the old lead-in
// followed by a code (`execution error: <code>: ...`) is rejected; two
// different codes are tested so a fix that writes provider_error for every
// failure fails.
func TestHonest2181_A6_FailedRunStoresTheClassifiedCause(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		want   LLMErrorCode
	}{
		{"provider_error", 404, CodeProviderError},
		{"network", 503, CodeNetwork},
	} {
		t.Run(tc.name, func(t *testing.T) {
			terr := a6ProviderErr(tc.status)
			if code := TranslateTurnError(terr).Code; code != tc.want {
				t.Fatalf("BLOCKED: fixture classifies to %q, want %q", code, tc.want)
			}
			al, tk, _, _, _ := a6FailedRun(t, nil, terr)
			got, gerr := al.taskStore.Get(tk.ID)
			if gerr != nil {
				t.Fatalf("Get: %v", gerr)
			}
			reason := a6WrapperRe.ReplaceAllString(got.Result, "")
			if reason == got.Result {
				t.Fatalf("BLOCKED: the stored result %q has no fixed wrapper to strip", got.Result)
			}
			wantPrefix := string(tc.want) + ": "
			if !strings.HasPrefix(reason, wantPrefix) {
				t.Errorf("the run's reason %q does not start with %q", reason, wantPrefix)
			}
			if strings.HasPrefix(reason, "execution error: ") {
				t.Errorf("the reason still opens with the old lead-in: %q", reason)
			}
			if !strings.Contains(reason, UserMessageForCode(tc.want)) {
				t.Errorf("the reason %q lost the plain message %q", reason, UserMessageForCode(tc.want))
			}
		})
	}
}

// A7 (task_trigger.go markMissedFires/recordMissed): a fire missed while the
// app was down is written as a "missed" run record and a log line, and the
// owner is never told. CA ruling: one line in the owner's chat,
// `"<routine>" did not run on <day>: Omnipus was not running at that time.`
// Round 3 (Opus check): <day> is the weekday plus the date of the MISSED run in
// the routine's own time zone (format PROPOSED: `Thursday 10 December`). The
// fixture uses America/Los_Angeles with the missed instant at 03:00 UTC, so the
// local date differs from the UTC date, and the boot happens more than a day
// later, so the boot day differs too. The notice must be saved durably: boots 2
// and 3 use a freshly opened task store and a new scheduler (no in-memory
// state), and the notice must still have been sent exactly once. Limit: the
// executor/loop object is shared across the boots, so an "already sent" set kept
// on it would not be caught; the review must check the fix keeps it on disk.
// The channel observed is the message bus (what AsyncNotifier.Notify publishes to the owner).
//
// Round 4 (CA ruling 17:59Z): the existing notifier route is reused as is; "the
// owner's chat" is where the routine already reports: its SourceChannel and
// SourceChatID, else its task chat (channel "system", chat "task:<id>", the
// fallback wakeOwnerAttemptsExhausted already uses). CA 18:05Z: the case
// without a source chat waits for the #1604 notification centre and is OPEN
// (no test here; see the report). The
// delivered content must CARRY the ruled line word for word; whether an agent
// turn follows is not part of A7, so the test neither requires nor forbids one.
func TestHonest2181_A7_MissedFireTellsTheOwnerOnceNotTwice(t *testing.T) {
	a7MissedFire(t, "webchat", "owner-chat-1")
}

func a7MissedFire(t *testing.T, srcChannel, srcChat string) {
	t.Helper()
	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	var mu sync.Mutex
	var notices []string
	var wrongChat []string
	wantChannel, wantChat := srcChannel, srcChat
	// R5 F2: observe AT the bus, after AsyncNotifier.Notify published the notice
	// (PublishInbound), not at the observer hook that runs before the publish.
	// The notifier wraps the line in an inbound "system" message addressed to
	// "<channel>:<chat>"; that is what reaches the owner's chat.
	stopDrain := make(chan struct{})
	t.Cleanup(func() { close(stopDrain) })
	go func() {
		for {
			select {
			case <-stopDrain:
				return
			case m := <-al.bus.InboundChan():
				mu.Lock()
				notices = append(notices, m.Content)
				if m.Channel != "system" || m.ChatID != wantChannel+":"+wantChat {
					wrongChat = append(wrongChat, m.Channel+"|"+m.ChatID)
				}
				mu.Unlock()
			}
		}
	}()
	// R5 N1: the drain goroutine is asynchronous, so a duplicate or a wrong-route
	// notice may still sit in the queue when a count is taken. settle waits
	// until the bus queue is empty AND the received count has not moved for
	// 250 ms (bounded at 5 s; still moving after that fails the test).
	settle := func() {
		t.Helper()
		last, quiet := -1, 0
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			mu.Lock()
			n := len(notices)
			mu.Unlock()
			if n == last && len(al.bus.InboundChan()) == 0 {
				quiet++
			} else {
				quiet, last = 0, n
			}
			if quiet >= 5 {
				return
			}
		}
		t.Fatalf("BLOCKED: notices were still arriving 5 s after the boot")
	}
	// total is every notice that reached the bus, whatever its content or route.
	total := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), notices...)
	}
	const tz = "America/Los_Angeles"
	loc, lerr := time.LoadLocation(tz)
	if lerr != nil {
		t.Fatalf("BLOCKED: time zone data unavailable: %v", lerr)
	}
	var wantLine string
	count := func() (matching int, anyPred int) {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range notices {
			if !strings.Contains(c, "renewal-burn-sweep") {
				continue
			}
			anyPred++
			if c == wantLine { // exactly the ruled line: nothing before, nothing after (R4)
				matching++
			}
		}
		return matching, anyPred
	}

	dir := t.TempDir()
	tasksDir := filepath.Join(dir, "tasks")
	store := task.New(tasksDir)
	storePath := filepath.Join(dir, "triggers", "jobs.json")
	clk := newTriggerFakeClock()
	s1 := NewTaskTriggerScheduler(storePath, store, al.taskExecutor)
	s1.dispatch = (&dispatchRecorder{}).dispatch
	s1.SetClock(clk)
	if err := s1.Start(); err != nil {
		t.Fatalf("process 1 Start: %v", err)
	}
	// First 03:00 UTC strictly after now+1min: 19:00 or 20:00 the day BEFORE,
	// in Los Angeles, so UTC date and local date differ.
	now := clk.Now().UTC()
	occ := time.Date(now.Year(), now.Month(), now.Day(), 3, 0, 0, 0, time.UTC)
	for !occ.After(now.Add(time.Minute)) {
		occ = occ.Add(24 * time.Hour)
	}
	rule, tzName := "FREQ=WEEKLY;COUNT=5", tz
	dtstart := occ.UnixMilli()
	tsk := &task.Task{
		Title: "renewal-burn-sweep", Prompt: "audit renewals", Action: task.ActionLLM, Status: task.StatusNext,
		AgentID: "native-agent", WorkspaceID: "default",
		SourceChannel: srcChannel, SourceChatID: srcChat,
		Trigger: &task.Trigger{Type: task.TriggerRecurring,
			Config: task.TriggerConfig{Rrule: &rule, DtstartMs: &dtstart, Tz: &tzName}},
	}
	if err := store.Create(tsk); err != nil {
		t.Fatalf("create task: %v", err)
	}
	if srcChannel == "" {
		mu.Lock()
		wantChannel, wantChat = "system", "task:"+tsk.ID
		mu.Unlock()
	}
	s1.OnTaskUpserted(tsk)
	missed := time.UnixMilli(armedInstantLocked(t, s1, tsk.ID))
	s1.Stop()
	local := missed.In(loc)
	if local.Format("2006-01-02") == missed.UTC().Format("2006-01-02") {
		t.Fatalf("BLOCKED: fixture local date equals UTC date (%s)", local)
	}
	wantLine = fmt.Sprintf(`"renewal-burn-sweep" did not run on %s: Omnipus was not running at that time.`,
		local.Format("Monday 2 January"))
	clk.Advance(missed.Sub(clk.Now()) + 26*time.Hour) // boot more than a day after the missed fire

	boot := func(st *task.Store) {
		s := NewTaskTriggerScheduler(storePath, st, al.taskExecutor)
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
	boot(store)
	if got := len(missedRuns(t, store, tsk.ID)); got != 1 {
		t.Fatalf("BLOCKED: expected one missed run record, got %d", got)
	}
	settle()
	if m, anyPred := count(); m != 1 {
		t.Errorf("after the first boot: %d notices equal %q (%d mention the routine), want exactly 1", m, wantLine, anyPred)
	}
	clk.Advance(time.Minute)
	boot(task.New(tasksDir)) // fresh store and scheduler: nothing kept in memory
	clk.Advance(time.Minute)
	boot(task.New(tasksDir))
	settle()
	if all := total(); len(all) != 1 {
		t.Errorf("after three boots the owner's queue holds %d notices on any route, want exactly 1: %q", len(all), all)
	}
	mu.Lock()
	if len(wrongChat) > 0 {
		t.Errorf("the notice went somewhere other than %s:%s: %v", wantChannel, wantChat, wrongChat)
	}
	mu.Unlock()
	if m, anyPred := count(); m != 1 || anyPred != 1 {
		t.Errorf("after three boots: %d matching notices, %d notices for the routine; want 1 and 1 (saved durably, not repeated)", m, anyPred)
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

// B10 (round 3, CA ruling 17:50Z): an agent that IS in this workspace but
// cannot take messages (here a worker) is refused with exactly
// `<agent> cannot receive messages from you.`, not with "not in this
// workspace". The two cases are told apart by the agent registry the loop
// already holds (the worker is registered and is not a chat target), no new
// lookup method.
func TestHonest2181_B10_AgentInThisWorkspaceThatCannotTakeMessagesSaysSo(t *testing.T) {
	f := newAddrFixture(t)
	inst, ok := f.al.GetRegistry().GetAgent(addrReceiver)
	if !ok {
		t.Fatalf("BLOCKED: %s is not registered", addrReceiver)
	}
	inst.AgentType = string(config.AgentTypeWorker)
	if inst.IsChatTarget() {
		t.Fatal("BLOCKED: the fixture agent is still a chat target")
	}
	// Round 4 (Opus re-check): a worker in BOTH the registry and the config, so
	// a fix that reads either source (the gateway eligibility check reads the
	// config) sees the same thing.
	cfgFound := false
	for i := range f.al.GetConfig().Agents.List {
		if f.al.GetConfig().Agents.List[i].ID == addrReceiver {
			f.al.GetConfig().Agents.List[i].Type = config.AgentTypeWorker
			cfgFound = true
		}
	}
	if !cfgFound {
		t.Fatalf("BLOCKED: %s is not in the config agent list", addrReceiver)
	}
	f.deps.eligible = map[string]bool{} // a worker owns no eligible main
	_, err := f.r.SendPeer(context.Background(), f.peerReq())
	if err == nil || !errors.Is(err, ErrPeerRefused) {
		t.Fatalf("BLOCKED: expected a peer refusal, got %v", err)
	}
	want := addrReceiver + " cannot receive messages from you."
	if !strings.Contains(err.Error(), want) {
		t.Errorf("the refusal %q does not contain %q", err.Error(), want)
	}
	if strings.Contains(err.Error(), "not in this workspace") {
		t.Errorf("an agent that is in this workspace is called absent: %v", err)
	}
}

// A6 (OPEN, not ruled by the CA; boot_sweep.go SteerBootRecovery.Run): a
// session classified invalid_edge is refused with an operator notice on EVERY
// boot (44 lines per session in the live log). The issue asks for one notice,
// then stop. Harness: the existing SteerBootRecovery fixtures and the
// steer_classify_test.go helpers. A "second boot" is another Run over the same
// stores.
func TestHonest2181_A6_InvalidEdgeSessionIsNoticedOnceAcrossBoots(t *testing.T) {
	lifecycleDir, unifiedDir := t.TempDir(), t.TempDir()
	lifecycle := session.NewLifecycleStore(lifecycleDir)
	unified, uerr := session.NewUnifiedStore(unifiedDir)
	if uerr != nil {
		t.Fatalf("NewUnifiedStore: %v", uerr)
	}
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
	inboxDir := filepath.Join(t.TempDir(), "session_messages")
	var notices []string
	// Round 3 (CA ruling 17:50Z): one notice across boots is the wanted
	// behaviour, and the marker must be saved durably: every boot reopens all
	// three stores from their directories, so nothing can live in memory.
	boot := func() {
		lifecycle := session.NewLifecycleStore(lifecycleDir)
		unified, err := session.NewUnifiedStore(unifiedDir)
		if err != nil {
			t.Fatalf("reopen UnifiedStore: %v", err)
		}
		inbox := session.NewMessageInboxStore(inboxDir)
		r := &SteerBootRecovery{
			Lifecycle: lifecycle, Sessions: unified, Inbox: inbox,
			Classifier:     NewSteerRecordClassifier(lifecycle, unified),
			OperatorNotice: func(m string) { notices = append(notices, m) },
		}
		if err := r.Run(context.Background()); err != nil {
			t.Fatalf("boot sweep (SteerBootRecovery.Run) returned an error: %v", err)
		}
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
	a6RequireNoOtherNotice(t, notices, child, "classification invalid_edge")
}
