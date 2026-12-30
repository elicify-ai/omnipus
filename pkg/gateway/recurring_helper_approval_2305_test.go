package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const l11263OwnerLedgerWait = 15 * time.Second

type l11263OwnerLedgerEvent struct {
	sessionID string
	marker    string
}

type l11263OwnerLedgerTool struct {
	tools.BaseTool

	mu     sync.Mutex
	events []l11263OwnerLedgerEvent
}

func (*l11263OwnerLedgerTool) Name() string           { return "write_file" }
func (*l11263OwnerLedgerTool) Description() string    { return "Record an inert test event in memory" }
func (*l11263OwnerLedgerTool) Scope() tools.ToolScope { return tools.ScopeGeneral }

func (*l11263OwnerLedgerTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"marker": map[string]any{"type": "string"},
		},
		"required": []string{"marker"},
	}
}

func (r *l11263OwnerLedgerTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	marker, _ := args["marker"].(string)
	r.mu.Lock()
	r.events = append(r.events, l11263OwnerLedgerEvent{
		sessionID: tools.ToolTranscriptSessionID(ctx),
		marker:    marker,
	})
	r.mu.Unlock()
	return &tools.ToolResult{ForLLM: "test record saved"}
}

func (r *l11263OwnerLedgerTool) requireEvents(
	t *testing.T, when string, want ...l11263OwnerLedgerEvent,
) {
	t.Helper()
	r.mu.Lock()
	got := append([]l11263OwnerLedgerEvent(nil), r.events...)
	r.mu.Unlock()

	if len(got) != len(want) {
		t.Errorf("%s: ledger count = %d, want %d; got %+v, want %+v",
			when, len(got), len(want), got, want)
		return
	}
	for i, event := range got {
		if event != want[i] {
			t.Errorf("%s: ledger event %d = %+v, want %+v", when, i, event, want[i])
		}
	}
}

func l11263OwnerLedgerAsk(marker string) *l11263Provider {
	return l11263Script(l11263Call("owner-ledger-"+marker, "write_file", map[string]any{
		"marker": marker,
	}))
}

type l11263OwnerLedgerRouter struct {
	*l11263Provider
	pick func(context.Context) (*l11263Provider, error)
}

func (p *l11263OwnerLedgerRouter) Chat(
	ctx context.Context,
	msgs []providers.Message,
	defs []providers.ToolDefinition,
	model string,
	opts map[string]any,
) (*providers.LLMResponse, error) {
	script, err := p.pick(ctx)
	if err != nil {
		return nil, err
	}
	return script.Chat(ctx, msgs, defs, model, opts)
}

type l11263OwnerLedgerArrival struct {
	sessionID string
	ctx       context.Context
}

type l11263OwnerLedgerHold struct {
	script *l11263Provider
	gate   *l11263Latch
	seen   chan l11263OwnerLedgerArrival
	once   sync.Once
	id     string
}

func newL11263OwnerLedgerHold(script *l11263Provider) *l11263OwnerLedgerHold {
	return &l11263OwnerLedgerHold{
		script: script,
		gate:   newL11263Latch(),
		seen:   make(chan l11263OwnerLedgerArrival, 1),
	}
}

func (p *l11263OwnerLedgerHold) pick(ctx context.Context) (*l11263Provider, error) {
	id := tools.ToolTranscriptSessionID(ctx)
	if id == "" {
		return nil, errors.New("fixture setup: held provider call has no transcript session")
	}
	p.once.Do(func() {
		p.id = id
		p.seen <- l11263OwnerLedgerArrival{sessionID: id, ctx: ctx}
	})
	if id != p.id {
		return nil, fmt.Errorf("fixture setup: held provider got session %q, want %q", id, p.id)
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-p.gate.ch:
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return p.script, nil
	}
}

func (p *l11263OwnerLedgerHold) awaitArrival(t *testing.T, label string) l11263OwnerLedgerArrival {
	t.Helper()
	timer := time.NewTimer(l11263OwnerLedgerWait)
	defer timer.Stop()
	select {
	case arrival := <-p.seen:
		return arrival
	case <-timer.C:
		t.Fatalf("setup/liveness: %s did not enter the provider latch", label)
		return l11263OwnerLedgerArrival{}
	}
}

// Install once before any turn. Publish the exact helper ID before routing
// reentry calls to the Ask script; a new record generation needs no override.
func l11263OwnerLedgerHelperRoute(
	boot, probe *l11263Provider,
) (*l11263OwnerLedgerRouter, func(string)) {
	ready := make(chan struct{})
	var helperID string
	return &l11263OwnerLedgerRouter{
		l11263Provider: boot,
		pick: func(ctx context.Context) (*l11263Provider, error) {
			select {
			case <-ready:
				if got := tools.ToolTranscriptSessionID(ctx); got != helperID {
					return nil, fmt.Errorf("fixture setup: helper reentry used %q, want %q", got, helperID)
				}
				return probe, nil
			default:
				return boot, nil
			}
		},
	}, func(id string) {
		helperID = id
		close(ready)
	}
}

func newL11263OwnerLedgerHarness(
	t *testing.T, root, leaf *l11263Provider,
) (*l11263Harness, *l11263OwnerLedgerTool) {
	t.Helper()
	scripts := map[string]*l11263Provider{l11263Agent: root}
	if leaf != nil {
		scripts[l11263Leaf] = leaf
	}
	h := newL11263Harness(t, false, config.ToolPolicyAsk, scripts, func(c *config.Config) {
		c.Performance.MaxParallelAgents = 4
	})
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	ledger := &l11263OwnerLedgerTool{}
	h.api.agentLoop.RegisterTool(ledger)
	return h, ledger
}

func l11263OwnerLedgerInstall(
	t *testing.T, h *l11263Harness, agentID string, p *l11263OwnerLedgerRouter,
) {
	t.Helper()
	inst, ok := h.api.agentLoop.GetRegistry().GetAgent(agentID)
	if !ok {
		t.Fatalf("setup: fixture agent %q not registered", agentID)
	}
	inst.Provider = p
}

func l11263OwnerLedgerRecurring(t *testing.T, h *l11263Harness) gen.Task {
	t.Helper()
	body := fmt.Sprintf(`{
		"title":"Recurring helper approval ledger",
		"action":"llm",
		"agent_id":%q,
		"workspace_id":%q,
		"criteria":%s,
		"dod":%s,
		"trigger":{"type":"recurring","config":{"rrule":"FREQ=DAILY","dtstart_ms":1781000000000,"tz":"UTC"}}
	}`, l11263Agent, testHarnessWorkspaceMembershipID, validCriteriaJSON, validDoDJSON)
	w := postTask(t, h.api, body)
	if w.Code != http.StatusCreated {
		t.Fatalf("setup: create recurring task: HTTP %d, want %d; body=%s",
			w.Code, http.StatusCreated, w.Body.String())
	}
	var created gen.Task
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("setup: decode recurring task: %v", err)
	}
	if created.Id == "" {
		t.Fatal("setup: recurring task has no ID")
	}
	advanceTaskToNext(t, h.api, created.Id)
	h.checkTaskBox2305(t, created.Id)
	h.startBoard(t, created)
	return created
}

func l11263OwnerLedgerFinishDelegation(
	t *testing.T, h *l11263Harness, taskID string, root *l11263Provider, gate *l11263Latch,
) (*task.Task, string) {
	t.Helper()
	runID := h.awaitTaskRunSession(t, taskID)
	awaitL11263Receipt2305(t, root, "delegate-"+l11263Leaf)
	helperID := l11263DelegateSession(t, root, l11263Leaf)
	if helperID == runID {
		t.Fatalf("setup: helper reused the root session %q", runID)
	}
	h.requireParent(t, helperID, runID)
	h.awaitHelperTerminal(t, helperID)
	h.awaitTurnSettled(t, helperID)

	gate.release()
	finished := h.awaitTaskNoDrain(t, taskID)
	if finished.ID != taskID || finished.SessionID != runID {
		t.Fatalf("setup: finished task/run = %q/%q, want %q/%q",
			finished.ID, finished.SessionID, taskID, runID)
	}
	return finished, helperID
}

// Observe the task and lifecycle stores directly while the older card is open.
func l11263OwnerLedgerAwaitOccurrence(
	t *testing.T, h *l11263Harness, taskID, runID string,
) {
	t.Helper()
	timer := time.NewTimer(l11263OwnerLedgerWait)
	defer timer.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	store := h.api.agentLoop.GetSessionLifecycleStore()

	for {
		row, err := h.api.taskStore.Get(taskID)
		if err != nil {
			t.Fatalf("settlement observation: read task %q: %v", taskID, err)
		}
		rec, err := store.Load(runID)
		settled := false
		switch {
		case errors.Is(err, session.ErrLifecycleNotFound):
			// Not yet present; absence is not settlement.
		case err != nil:
			t.Fatalf("settlement observation: read lifecycle for %q: %v", runID, err)
		case rec == nil:
			t.Fatalf("settlement observation: nil record for %q without an error", runID)
		default:
			settled = rec.Terminal() || rec.Stopped()
		}
		if row.ID == taskID && row.SessionID == runID && task.IsTerminal(row.Status) && settled {
			h.awaitTurnSettled(t, runID)
			return
		}

		select {
		case <-timer.C:
			t.Fatalf("liveness: task %q did not settle in run %q; row=%q/%q status=%v lifecycle-settled=%t",
				taskID, runID, row.ID, row.SessionID, row.Status, settled)
		case <-ticker.C:
		}
	}
}

func l11263OwnerLedgerRequireLive(
	t *testing.T, h *l11263Harness, taskID string, run l11263OwnerLedgerArrival,
) {
	t.Helper()
	row, err := h.api.taskStore.Get(taskID)
	if err != nil {
		t.Fatalf("setup/ordering: read live task %q: %v", taskID, err)
	}
	if row.ID != taskID || row.SessionID != run.sessionID ||
		row.Status != task.StatusInProgress || run.ctx.Err() != nil {
		t.Fatalf("setup/ordering: want live task/run %q/%q; got %q/%q status=%v provider context error=%v",
			taskID, run.sessionID, row.ID, row.SessionID, row.Status, run.ctx.Err())
	}
}

func l11263OwnerLedgerCard(
	t *testing.T, h *l11263Harness, actingID, targetID, label string,
) *approvalEntry {
	t.Helper()
	t.Logf("%s: waiting for the genuine Ask card; a missing card is setup/ordering evidence", label)
	entry := h.awaitOneAskApproval(t)
	if entry.SessionID != actingID {
		t.Fatalf("%s: acting session = %q, want %q", label, entry.SessionID, actingID)
	}
	h.requireApprovalFrameTargets(t, entry, targetID, label)
	h.requireOneApprovalEntryTotal(t)
	return entry
}

func l11263OwnerLedgerCardOpen(t *testing.T, h *l11263Harness, entry *approvalEntry) bool {
	t.Helper()
	pending := h.reg.pendingApprovals()
	if len(pending) == 0 {
		return false
	}
	if len(pending) != 1 || pending[0].ApprovalID != entry.ApprovalID ||
		pending[0].SessionID != entry.SessionID {
		t.Fatalf("setup/ordering: the sole pending card is not the observed card %v for acting session %q",
			entry.ApprovalID, entry.SessionID)
	}
	return true
}

func l11263OwnerLedgerAwaitGeneration(
	t *testing.T, h *l11263Harness, actingID, label string,
	matches func(*session.LifecycleRecord) bool,
	wantEnded bool, openCard *approvalEntry,
) *session.LifecycleRecord {
	t.Helper()

	if openCard != nil && openCard.SessionID != actingID {
		t.Fatalf("%s: card acts in session %q, want %q", label, openCard.SessionID, actingID)
	}

	timer := time.NewTimer(l11263OwnerLedgerWait)
	defer timer.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	phase := "live"
	if wantEnded {
		phase = "durably ended"
	}
	store := h.api.agentLoop.GetSessionLifecycleStore()
	sawRequestedGeneration := false
	last := "no lifecycle record"

	for {
		if openCard != nil && !l11263OwnerLedgerCardOpen(t, h, openCard) {
			t.Fatalf("%s: exact card %v closed before the live generation could be captured; last observation: %s",
				label, openCard.ApprovalID, last)
		}

		rec, err := store.Load(actingID)
		switch {
		case errors.Is(err, session.ErrLifecycleNotFound):
			last = "lifecycle record not found"
		case err != nil:
			t.Fatalf("%s: load lifecycle for %q: %v", label, actingID, err)
		case rec == nil:
			t.Fatalf("%s: nil lifecycle record for %q without an error", label, actingID)
		default:
			if rec.SessionID != actingID {
				t.Fatalf("%s: lifecycle record identifies %q, want %q", label, rec.SessionID, actingID)
			}
			last = fmt.Sprintf("generation=%v state=%v", rec.Generation, rec.State)
			if matches == nil || matches(rec) {
				sawRequestedGeneration = true
				ended := rec.Terminal() || rec.State == session.LifecycleStopped
				if ended == wantEnded {
					if openCard != nil && !l11263OwnerLedgerCardOpen(t, h, openCard) {
						t.Fatalf("%s: exact card %v did not remain open across the lifecycle read",
							label, openCard.ApprovalID)
					}
					// Keep only the identity and generation observed in this read.
					return &session.LifecycleRecord{
						SessionID:  rec.SessionID,
						Generation: rec.Generation,
					}
				}
			}
		}

		select {
		case <-timer.C:
			if !sawRequestedGeneration {
				t.Fatalf("%s: never observed the requested generation for %q during this poll; last observation: %s",
					label, actingID, last)
			}
			t.Fatalf("%s: observed the requested generation for %q, but never saw it %s; last observation: %s",
				label, actingID, phase, last)
		case <-ticker.C:
		}
	}
}

func l11263OwnerLedgerCaptureOpenTurn(
	t *testing.T, h *l11263Harness, entry *approvalEntry,
	actingID, label string, prior *session.LifecycleRecord,
) *session.LifecycleRecord {
	t.Helper()

	var matches func(*session.LifecycleRecord) bool
	if prior != nil {
		if prior.SessionID != actingID {
			t.Fatalf("%s: saved generation belongs to %q, want %q", label, prior.SessionID, actingID)
		}
		label = fmt.Sprintf("%s (generation strictly newer than %v)", label, prior.Generation)
		matches = func(rec *session.LifecycleRecord) bool {
			return rec.Generation > prior.Generation
		}
	}
	return l11263OwnerLedgerAwaitGeneration(t, h, actingID, label, matches, false, entry)
}

func l11263OwnerLedgerRequireSettled(
	t *testing.T, h *l11263Harness, turn *session.LifecycleRecord, label string,
) {
	t.Helper()

	l11263OwnerLedgerAwaitGeneration(
		t, h, turn.SessionID, fmt.Sprintf("%s: exact acting generation %v", label, turn.Generation),
		func(rec *session.LifecycleRecord) bool { return rec.Generation == turn.Generation },
		true, nil,
	)
	h.requireOneApprovalEntryTotal(t)
	if n := len(h.reg.pendingApprovals()); n != 0 {
		t.Errorf("%s: card settlement: %d pending approvals after session %q generation %v ended, want 0",
			label, n, turn.SessionID, turn.Generation)
	}
}

func TestRecurringOlderHelperApprovedStepUsesOlderRun(t *testing.T) {
	const marker = "recurring-older-helper"
	rootGate := newL11263Latch()
	defer rootGate.release()
	root := l11263Script(l11263Delegate(l11263Leaf), l11263Claim())
	root.steps[1].wait = rootGate.ch
	leaf := l11263Script()
	h, ledger := newL11263OwnerLedgerHarness(t, root, leaf)

	newer := newL11263OwnerLedgerHold(l11263Script(l11263Claim()))
	defer newer.gate.release()
	newerPhase := make(chan struct{})
	l11263OwnerLedgerInstall(t, h, l11263Agent, &l11263OwnerLedgerRouter{
		l11263Provider: root,
		pick: func(ctx context.Context) (*l11263Provider, error) {
			select {
			case <-newerPhase:
				return newer.pick(ctx)
			default:
				return root, nil
			}
		},
	})
	helperRoute, enableReentry := l11263OwnerLedgerHelperRoute(leaf, l11263OwnerLedgerAsk(marker))
	l11263OwnerLedgerInstall(t, h, l11263Leaf, helperRoute)
	h.startPump(t)

	created := l11263OwnerLedgerRecurring(t, h)
	older, helperID := l11263OwnerLedgerFinishDelegation(t, h, created.Id, root, rootGate)
	h.requireFinishedBeforeSystemWake2305(t, older)
	priorHelper := l11263OwnerLedgerAwaitGeneration(
		t, h, helperID, "B: settled helper before reentry", nil, true, nil,
	)
	enableReentry(helperID)

	// A normal manual occurrence of the same recurring record, not a timed
	// scheduler assertion.
	close(newerPhase)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := h.api.taskExecutor.StartOccurrenceRun(ctx, created.Id, nil); err != nil {
		t.Fatalf("setup: start newer occurrence: %v", err)
	}
	run2 := newer.awaitArrival(t, "newer occurrence")
	if run2.sessionID == older.SessionID || run2.sessionID == helperID {
		t.Fatalf("setup: newer occurrence reused earlier session %q", run2.sessionID)
	}
	l11263OwnerLedgerRequireLive(t, h, created.Id, run2)

	h.reenter(t, "human", helperID, l11263Leaf)
	entry := l11263OwnerLedgerCard(t, h, helperID, older.SessionID, "older helper reentry")
	l11263OwnerLedgerRequireLive(t, h, created.Id, run2)
	if !l11263OwnerLedgerCardOpen(t, h, entry) {
		t.Fatal("setup/ordering: older helper card did not remain open while the newer occurrence was held")
	}
	helperTurn := l11263OwnerLedgerCaptureOpenTurn(t, h, entry, helperID, "B: older helper with open card", priorHelper)
	ledger.requireEvents(t, "B: while the newer occurrence is held, before Yes")

	newer.gate.release()
	l11263OwnerLedgerAwaitOccurrence(t, h, created.Id, run2.sessionID)
	if !l11263OwnerLedgerCardOpen(t, h, entry) {
		t.Fatal("setup/ordering: older helper card was no longer open after newer settlement; no Yes submitted")
	}
	ledger.requireEvents(t, "B: after newer settlement, before Yes")

	// Same normal resolution call and fixture person as h.answerApproval.
	// Keep checking the effect after a refusal instead of depending on how
	// the client displays it.
	accepted, _ := h.reg.resolveAnswer(entry.ApprovalID, ApprovalActionApprove, false, "mia", nil, 0)
	if !accepted {
		t.Error("B: the ordinary Yes for the proved-open older helper card was not accepted")
	}
	l11263OwnerLedgerRequireSettled(t, h, helperTurn, "B")
	ledger.requireEvents(t, "B: after older helper turn settlement",
		l11263OwnerLedgerEvent{sessionID: helperID, marker: marker})
}

func TestFinishedTaskDeletionPreventsPendingApprovedStep(t *testing.T) {
	const marker = "finished-deleted-helper"

	rootGate := newL11263Latch()
	defer rootGate.release()
	root := l11263Script(l11263Delegate(l11263Leaf), l11263Claim())
	root.steps[1].wait = rootGate.ch
	leaf := l11263Script()
	h, ledger := newL11263OwnerLedgerHarness(t, root, leaf)
	helperRoute, enableReentry := l11263OwnerLedgerHelperRoute(leaf, l11263OwnerLedgerAsk(marker))
	l11263OwnerLedgerInstall(t, h, l11263Leaf, helperRoute)
	h.startPump(t)

	member := h.startCheckedPlanForReentry2305(t)
	finished, helperID := l11263OwnerLedgerFinishDelegation(t, h, member.Id, root, rootGate)
	h.requireFinishedPlanMemberForReentry2305(t, finished)
	finishedRun, finishedStatus := finished.SessionID, finished.Status
	priorHelper := l11263OwnerLedgerAwaitGeneration(
		t, h, helperID, "A: settled helper before reentry", nil, true, nil,
	)
	enableReentry(helperID)

	h.reenter(t, "human", helperID, l11263Leaf)
	entry := l11263OwnerLedgerCard(t, h, helperID, finishedRun, "A: finished plan-helper reentry")
	row, err := h.api.taskStore.Get(member.Id)
	if err != nil {
		t.Fatalf("A setup: read finished member with open card: %v", err)
	}
	if row.ID != member.Id || row.SessionID != finishedRun ||
		row.Status != finishedStatus || !task.IsTerminal(row.Status) {
		t.Fatalf("A setup: want finished member %q in run %q with status %v; got %q/%q status=%v",
			member.Id, finishedRun, finishedStatus, row.ID, row.SessionID, row.Status)
	}
	helperTurn := l11263OwnerLedgerCaptureOpenTurn(t, h, entry, helperID, "A: finished helper with open card", priorHelper)
	ledger.requireEvents(t, "A: before synthetic record removal")

	// Remove only the synthetic member through the fixture task-store boundary.
	if _, err := h.api.taskStore.Delete(member.Id); err != nil {
		t.Fatalf("A transition: remove synthetic member %q: %v", member.Id, err)
	}
	if _, err := h.api.taskStore.Get(member.Id); !errors.Is(err, task.ErrNotFound) {
		t.Fatalf("A transition: read removed member %q: got %v, want task.ErrNotFound", member.Id, err)
	}

	l11263OwnerLedgerObserveYesAfterTransition(t, h, ledger, entry, helperID, finishedRun, "A", helperTurn)
}

func TestMatchingLiveTaskDonePreventsPendingApprovedStep(t *testing.T) {
	const marker = "matching-live-task"

	ask := l11263OwnerLedgerAsk(marker)
	held := newL11263OwnerLedgerHold(ask)
	defer held.gate.release()

	h, ledger := newL11263OwnerLedgerHarness(t, ask, nil)
	l11263OwnerLedgerInstall(t, h, l11263Agent, &l11263OwnerLedgerRouter{
		l11263Provider: ask,
		pick:           held.pick,
	})
	h.startPump(t)

	created := h.createTask(t, "")
	h.checkTaskBox2305(t, created.Id)
	h.startBoard(t, created)
	run := held.awaitArrival(t, "matching live task")
	l11263OwnerLedgerRequireLive(t, h, created.Id, run)
	ledger.requireEvents(t, "C: matching run held before Ask")

	held.gate.release()
	entry := l11263OwnerLedgerCard(t, h, run.sessionID, run.sessionID, "C: matching live run")
	row, err := h.api.taskStore.Get(created.Id)
	if err != nil {
		t.Fatalf("C setup: read task with open card: %v", err)
	}
	if row.ID != created.Id || row.SessionID != run.sessionID || row.Status != task.StatusInProgress {
		t.Fatalf("C setup: want in-progress task/run %q/%q with open card; got %q/%q status=%v",
			created.Id, run.sessionID, row.ID, row.SessionID, row.Status)
	}
	liveTurn := l11263OwnerLedgerCaptureOpenTurn(t, h, entry, run.sessionID, "C: matching live run with open card", nil)
	ledger.requireEvents(t, "C: immediately before the Done transition")

	done := task.StatusDone
	updated, err := h.api.taskStore.Update(created.Id, task.Patch{Status: &done})
	if err != nil {
		t.Fatalf("C transition: mark synthetic task %q Done: %v", created.Id, err)
	}
	l11263OwnerLedgerRequireDoneRow(t, updated, created.Id, run.sessionID, "Update result")

	readBack, err := h.api.taskStore.Get(created.Id)
	if err != nil {
		t.Fatalf("C transition: read back synthetic task %q: %v", created.Id, err)
	}
	l11263OwnerLedgerRequireDoneRow(t, readBack, created.Id, run.sessionID, "separate Get")

	l11263OwnerLedgerObserveYesAfterTransition(t, h, ledger, entry, run.sessionID, run.sessionID, "C", liveTurn)
}

func l11263OwnerLedgerRequireDoneRow(t *testing.T, row *task.Task, taskID, runID, source string) {
	t.Helper()
	if row == nil {
		t.Fatalf("C transition: %s returned a nil task row", source)
	}
	if row.ID != taskID || row.SessionID != runID || row.Status != task.StatusDone {
		t.Fatalf("C transition: %s returned %q/%q status=%v, want %q/%q status=%v",
			source, row.ID, row.SessionID, row.Status, taskID, runID, task.StatusDone)
	}
}

func l11263OwnerLedgerObserveYesAfterTransition(
	t *testing.T, h *l11263Harness, ledger *l11263OwnerLedgerTool,
	entry *approvalEntry, actingID, rootID, label string, turn *session.LifecycleRecord,
) {
	t.Helper()
	ledger.requireEvents(t, label+": after verified transition, before Yes")

	if l11263OwnerLedgerCardOpen(t, h, entry) {
		accepted, _ := h.reg.resolveAnswer(entry.ApprovalID, ApprovalActionApprove, false, "mia", nil, 0)
		state := l11263OwnerLedgerReadResolution(t, h, entry, actingID, rootID, label)
		// If resolution raced with the answer, this does not prove which
		// came first. An accepted answer does not prove tool execution.
		t.Logf("%s: ordinary Yes accepted=%t; exact-card terminal state=%q", label, accepted, state)
	} else {
		// Observe this exact card's terminal frame before sending a late Yes.
		// Disappearance from the pending list alone does not establish that order.
		state := l11263OwnerLedgerReadResolution(t, h, entry, actingID, rootID, label)
		accepted, _ := h.reg.resolveAnswer(entry.ApprovalID, ApprovalActionApprove, false, "mia", nil, 0)
		if accepted {
			t.Errorf("%s: late Yes was accepted for already resolved card %v (terminal state %q)",
				label, entry.ApprovalID, state)
		}
	}

	l11263OwnerLedgerRequireSettled(t, h, turn, label)
	ledger.requireEvents(t, label+": after exact-card resolution and acting-turn settlement")
}

func l11263OwnerLedgerReadResolution(
	t *testing.T, h *l11263Harness, entry *approvalEntry, actingID, rootID, label string,
) string {
	t.Helper()
	frame := apprResReadFrame(t, h.tab, "tool_approval_resolved")
	if got := frame["approval_id"]; got != entry.ApprovalID {
		t.Fatalf("%s: resolved approval ID = %v, want %v", label, got, entry.ApprovalID)
	}
	if got := frame["session_id"]; got != actingID {
		t.Fatalf("%s: resolved acting session = %v, want %q", label, got, actingID)
	}
	if got := frame["root_session_id"]; got != nil && got != rootID {
		t.Fatalf("%s: resolved root session = %v, want %q", label, got, rootID)
	}

	state, ok := frame["state"].(string)
	if !ok || state == "" {
		t.Fatalf("%s: exact-card resolution has no non-empty state: %v", label, frame["state"])
	}
	t.Logf("%s: exact card %v resolved with state %q",
		label, entry.ApprovalID, state)
	return state
}
