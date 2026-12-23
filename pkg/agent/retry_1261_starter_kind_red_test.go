package agent

// Epic #1979 lane B3, issue #1261 (retry and plan gaps), spec test order
// rows 19-20 and dataset D7 (retry starter kind, authority and attendance
// oracles); requirements FR-022 and FR-034 under the rule "a retry keeps the
// starter kind of the run it retries; a person's retry is a person start".
//
// ORACLES (spec only, never the code): dataset D7 fixes, per gap, the
// concrete fixture (starter, initiator, saved allowance, permission edge,
// reachable person) and TWO independent outcomes:
//   (a) the authority result — which action is permitted or refused;
//   (b) the attendance result — whether an approval is asked, and where,
//       or that it is refused at once (B4 rule: ask only when a person can
//       be reached; no reachable person means refused at once, case (c)).
//
//   Gap 1 (D7 row 1): a failed plan member retried keeps the failed run's
//     OWN saved allowance — strictly tighter than the plan's current
//     allowance — and cannot recover the plan's larger allowance; an
//     approval-needing command asks in the plan's carried root person chat.
//   Gap 2 (D7 row 2): a plan step reassigned by agent A to assignee B is
//     refused AT PICKUP when the A->B edge was revoked before it — B never
//     starts; no ask is raised anywhere (authority refuses first).
//   Gap 3 (D7 row 3): the ensuing automatic retry of a failed self-created
//     task starts with the stored self exemption intact — the SAME task id
//     is picked up and starts, not marked unable-to-start, and no new task
//     stands in for the retry; with no reachable person the retried run is
//     unattended (an approval-needing command is refused at once, case (c)).
//   Gap 4 (D7 row 4): the ensuing AUTOMATIC retry of a person-started task
//     records the person start and proceeds on the carried person authority,
//     independent of the creating agent's revoked edge; it keeps the person
//     run's starter kind, and an approval-needing command asks in the run's
//     OWN chat.
//
// Every test drives the real seams the spec names: the failed-run-to-retry
// transition (TaskExecutor.consumeTaskAttempt, the sole AttemptCount writer,
// with retryAuthority inside it), the real automatic redispatch the run loop
// itself performs (task_executor_run's ExecuteTask call, driven here by the
// same entry point and, for gaps 3-4, by the run loop live through a
// first-turn provider failure), the real member-dispatch chokepoint
// (executeTaskPlanInitiated / the executeTaskPlanVerified bypass
// dispatchReadyMembers uses for a person-approved plan), the real record
// producer (mintTaskLifecycleRecordFor), the real reassignment tool seam
// (update_task → applyReassignment), and the real attendance routers
// (taskRootAttendance / planMemberAttendance).

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// retry1261Timeout bounds every wait in this file. No test below may end by
// timing out silently: a timeout is a failure with its last observed state.
const retry1261Timeout = 30 * time.Second

// retry1261RetryWindow is how long the gap-4 fixture waits for the ensuing
// automatic retry to appear before the oracle judges the state. A retry that
// starts at all starts within moments of the failed run (the immediate
// redispatch the run loop performs); the window exists so the oracle's
// verdict is about absence of the retry, never about a poll racing the
// dispatch.
const retry1261RetryWindow = 8 * time.Second

// retry1261FailOnceProvider fails the FIRST turn and answers normally after
// it, so the run loop's own failure path (failedRunStep → consumeTaskAttempt
// → the automatic redispatch) executes live while the fixture still settles.
type retry1261FailOnceProvider struct {
	mu     sync.Mutex
	failed bool
}

func (p *retry1261FailOnceProvider) Chat(
	ctx context.Context,
	messages []providers.Message,
	toolDefs []providers.ToolDefinition,
	model string,
	opts map[string]any,
) (*providers.LLMResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.failed {
		p.failed = true
		return nil, errors.New("fixture: the provider fails the first turn")
	}
	return &providers.LLMResponse{Content: "fixture work done", ToolCalls: []providers.ToolCall{}}, nil
}

func (p *retry1261FailOnceProvider) GetDefaultModel() string { return "fixture-model" }

// retry1261Loop builds the run-task policy harness with a caller-chosen
// provider, the same wiring newRunTaskPolicyLoopAt installs (durable
// lifecycle store, session launcher, genuine boot epoch).
func retry1261Loop(
	t *testing.T, edges []graphEdge, provider providers.LLMProvider,
) (*AgentLoop, *AgentInstance) {
	t.Helper()
	return retry1261LoopAt(t, seedWorkspaceGraph(t, testWS, true, edges), provider)
}

func retry1261LoopAt(
	t *testing.T, home string, provider providers.LLMProvider,
) (*AgentLoop, *AgentInstance) {
	t.Helper()
	t.Setenv(config.EnvHome, home)
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home: filepath.Join(home, "agents"), DefaultModel: config.DefaultModel{Model: "test-model"}},
			List: []config.AgentConfig{
				{ID: rtCaller, Name: "Caller", Type: config.AgentTypeCustom, Home: filepath.Join(home, "agents", rtCaller)},
				{ID: rtAssignee, Name: "Assignee", Type: config.AgentTypeCustom, Home: filepath.Join(home, "agents", rtAssignee)},
				{ID: rtThird, Name: "Third", Type: config.AgentTypeCustom, Home: filepath.Join(home, "agents", rtThird)},
			},
		},
	}
	cfg.Sandbox.ToolPolicies = map[string]string{"goal_claim": "allow"}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
	t.Cleanup(func() { al.Close() })
	lifecycle := session.NewLifecycleStore(filepath.Join(home, "session_lifecycle"))
	al.SetSessionMessagingStores(session.NewMessageInboxStore(filepath.Join(home, "session_messages")), lifecycle)
	al.taskExecutor.SetLifecycleStore(lifecycle)
	mintGenuineBootEpochForLoop(t, al)
	al.taskExecutor.SetSessionLauncher(NewSteerLauncher(al))
	inst, ok := al.GetRegistry().GetAgent(rtCaller)
	require.True(t, ok, "fixture: the caller agent must be registered")
	return al, inst
}

// retry1261Task creates a runnable task and fails the test on a store error.
func retry1261Task(t *testing.T, al *AgentLoop, tk *task.Task) {
	t.Helper()
	tk.Prompt = "do the fixture work"
	tk.Action = task.ActionLLM
	tk.WorkspaceID = testWS
	if tk.Status == "" {
		tk.Status = task.StatusNext
	}
	require.NoError(t, GetTaskStore(al).Create(tk))
}

// retry1261WaitSettled waits until taskID reaches a terminal status and
// returns the settled record. A run whose outcome never settles fails the
// test with the last observed state, never a silent timeout.
func retry1261WaitSettled(t *testing.T, al *AgentLoop, taskID string) *task.Task {
	t.Helper()
	deadline := time.Now().Add(retry1261Timeout)
	for {
		tk, err := GetTaskStore(al).Get(taskID)
		require.NoError(t, err)
		if task.IsTerminal(tk.Status) {
			return tk
		}
		if time.Now().After(deadline) {
			t.Fatalf("task %q never settled (status %q, session %q)", taskID, tk.Status, tk.SessionID)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// retry1261SetInProgress moves a `next` task into the in_progress state a
// failed run occupies when consumeTaskAttempt takes it (the CAS status),
// exactly as attempts_vs_rounds_test.go establishes that state.
func retry1261SetInProgress(t *testing.T, al *AgentLoop, taskID string) *task.Task {
	t.Helper()
	inProg := task.StatusInProgress
	_, err := GetTaskStore(al).Update(taskID, task.Patch{Status: &inProg})
	require.NoError(t, err)
	tk, err := GetTaskStore(al).Get(taskID)
	require.NoError(t, err)
	return tk
}

// retry1261PersonChat creates a plain chat session: a session a person reads
// (no task binding, no lifecycle record) — the fixture the attendance
// routers accept as an approval destination.
func retry1261PersonChat(t *testing.T, al *AgentLoop) *session.UnifiedMeta {
	t.Helper()
	chat, err := al.GetSessionStore().NewSession(session.SessionTypeChat, "", rtCaller)
	require.NoError(t, err)
	return chat
}

// retry1261Runs lists the task's run records.
func retry1261Runs(t *testing.T, al *AgentLoop, taskID string) []task.TaskRun {
	t.Helper()
	runs, err := GetTaskStore(al).ListRuns(taskID)
	require.NoError(t, err)
	return runs
}

// retry1261WaitRunRecord waits until a task run record exists for sessionID
// (the run loop writes it as the run starts) and returns it.
func retry1261WaitRunRecord(t *testing.T, al *AgentLoop, taskID, sessionID string) task.TaskRun {
	t.Helper()
	deadline := time.Now().Add(retry1261Timeout)
	for {
		if run, ok := taskRunForSession(GetTaskStore(al), taskID, sessionID); ok {
			return run
		}
		if time.Now().After(deadline) {
			t.Fatalf("no task run record appeared for task %q session %q", taskID, sessionID)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestRetry1261_MemberRetryKeepsDelegationBudget pins D7 row 1 (spec test
// order row 19): driving the actual member-retry pickup, the retry proceeds
// on the failed run's OWN saved allowance — strictly tighter than the plan's
// current allowance — so the counter did not reset and cannot recover the
// plan's larger allowance. The attendance half (a control for the routing,
// which the delegation-control package already shipped) asserts the ask's
// destination is the plan's carried root person chat.
func TestRetry1261_MemberRetryKeepsDelegationBudget(t *testing.T) {
	ctx := context.Background()
	al, _ := newRunTaskPolicyLoop(t, []graphEdge{edge(rtCaller, rtAssignee, nil, nil)})
	al.GetConfig().Performance.MaxDelegationDepth = 3 // the plan's current allowance: 3
	ps := plan.New(filepath.Join(t.TempDir(), "plans"))
	al.taskExecutor.SetPlanStore(ps)

	chat := retry1261PersonChat(t, al)
	p := &plan.Plan{
		ID: "p-retry1261-member", Title: "member retry budget", WorkspaceID: testWS,
		OwnerAgentID: rtCaller, State: plan.StateRunning,
		// The plan's stored initiator carries no inherited budget, so a fresh
		// member dispatch authorizes the plan's full allowance (2 remaining).
		InitiatedBy:     &task.Initiator{AgentID: rtCaller, Depth: 0},
		OriginSessionID: chat.ID, // the plan's carried root person chat (D7 row 1 fixture)
	}
	mustCreatePlan(t, ps, p)

	m := &task.Task{
		Title: "member whose retry must keep its own budget", PlanID: p.ID, AgentID: rtAssignee,
	}
	retry1261Task(t, al, m)

	// The failed run's record, minted by the real producer with the D7 row-1
	// fixture's saved allowance: strictly tighter than the plan's current
	// allowance (1 remaining against the plan's 3). The tightness is the
	// discriminating fixture, not a label.
	// The failed run's record, minted by the real producer with the D7 row-1
	// fixture's saved allowance: strictly tighter than the plan's current
	// allowance (1 remaining against the plan's 3). The tightness is the
	// discriminating fixture, not a label.
	meta, err := al.GetSessionStore().NewSession(session.SessionTypeTask, "", rtAssignee)
	require.NoError(t, err)
	title, wsID := m.Title, testWS
	require.NoError(t, al.GetSessionStore().SetMeta(meta.ID, session.MetaPatch{
		Title: &title, TaskID: &m.ID, WorkspaceID: &wsID,
	}), "fixture: bind the failed run's session to the task")
	require.NoError(t, al.taskExecutor.mintTaskLifecycleRecordFor(meta.ID, m, &session.InitiatedBy{
		AgentID: rtCaller, Depth: 1,
		Authorization: session.Authorization{Mode: session.AuthorizationModeTask, RemainingDepth: 1},
	}), "fixture: mint the failed member run's record with its own tighter saved allowance")
	firstSession := meta.ID

	// The failed-run-to-retry transition, through the sole AttemptCount
	// writer, on the state a failed run occupies.
	fresh := retry1261SetInProgress(t, al, m.ID)
	redispatched := al.taskExecutor.consumeTaskAttempt(ctx, fresh, firstSession, "the member run failed", nil)
	require.Equal(t, m.ID, redispatched,
		"D7 row 1: the retry must drive the SAME failed task, not a replacement")

	// The real redispatch — the entry point the run loop calls.
	require.NoError(t, al.taskExecutor.ExecuteTask(ctx, redispatched, nil),
		"D7 row 1: the member retry pickup must proceed")
	retried, err := GetTaskStore(al).Get(m.ID)
	require.NoError(t, err)
	require.NotEqual(t, meta.ID, retried.SessionID, "the retry runs in a fresh run session")
	rec2, err := al.GetSessionLifecycleStore().Load(retried.SessionID)
	require.NoError(t, err)
	require.NotNil(t, rec2.InitiatedBy, "the retried member run records its initiator")

	// AUTHORITY ORACLE (D7 row 1): the retry ran on the failed run's tighter
	// saved allowance — the counter did not reset and cannot recover the
	// plan's larger allowance (2).
	require.Equal(t, 1, rec2.InitiatedBy.Authorization.RemainingDepth,
		"D7 row 1 / FR-034 gap 1: the retry must proceed on the failed run's own tighter allowance (1 remaining), not reset to the plan's allowance (2 remaining)")

	// ATTENDANCE ORACLE (D7 row 1, control half — the routing is the
	// delegation-control package's and unchanged): an approval-needing
	// command under this member run asks in the plan's carried root person
	// chat.
	att := al.planMemberAttendance(retried.SessionID, p.ID)
	require.False(t, att.Unattended, "D7 row 1: the plan's member run must have a reachable approval chat")
	require.Equal(t, chat.ID, att.ApprovalSessionID,
		"D7 row 1: the ask's destination is the plan's carried root person chat")
}

// TestRetry1261_ReassignmentAuthorityAndAttendance pins D7 row 2 (spec test
// order row 20, gap 2): distinct reassigner A reassigns a plan step to
// assignee B through the real reassignment tool seam; the A->B edge that
// authorized the reassignment is revoked before pickup. At pickup, B's
// dispatch must be refused at the initiator→assignee check — B never starts —
// and no ask is raised anywhere, because the authority refusal comes first.
func TestRetry1261_ReassignmentAuthorityAndAttendance(t *testing.T) {
	ctx := context.Background()
	home := seedWorkspaceGraph(t, testWS, true, []graphEdge{edge(rtCaller, rtAssignee, nil, nil)})
	al, caller := retry1261LoopAt(t, home, &retry1261FailOnceProvider{})
	ps := plan.New(filepath.Join(t.TempDir(), "plans"))
	al.taskExecutor.SetPlanStore(ps)

	chat := retry1261PersonChat(t, al)
	p := &plan.Plan{
		ID: "p-retry1261-reassign", Title: "reassigned step", WorkspaceID: testWS,
		OwnerAgentID: rtCaller, State: plan.StateRunning,
		InitiatedBy:     nil, // a person approved the plan (D7 row 2 fixture)
		OriginSessionID: chat.ID,
	}
	mustCreatePlan(t, ps, p)

	// The step sits with reassigner A, who may hand it to B while the A->B
	// edge exists (applyReassignment records A as the run's initiator).
	m := &task.Task{Title: "reassigned plan step", PlanID: p.ID, AgentID: rtCaller}
	retry1261Task(t, al, m)

	// The tool reads its caller from the tool context (the same identity the
	// ownership gate verifies), as list_jobs_reload_test.go's direct tool
	// calls do.
	res := caller.Tools.Execute(tools.WithAgentID(ctx, rtCaller), "update_task",
		map[string]any{"task_id": m.ID, "agent_id": rtAssignee})
	require.NotNil(t, res, "fixture: the reassignment tool must answer")
	require.False(t, res.IsError, "fixture: the reassignment must pass the delegation gate while the edge exists: %s", res.ForLLM)
	after, err := GetTaskStore(al).Get(m.ID)
	require.NoError(t, err)
	// Control: applyReassignment recorded the reassigner as the run's
	// initiator — the authority the pickup must re-check (D7 row 2 fixture).
	require.NotNil(t, after.Initiator, "fixture: the reassignment must record an initiator")
	require.Equal(t, rtCaller, after.Initiator.AgentID,
		"fixture: the recorded initiator must be the reassigner")

	// The A->B edge is revoked before pickup (D7 row 2 fixture).
	rewriteWorkspaceGraph(t, home, testWS, true, nil)

	// The pickup: the documented bypass dispatchReadyMembers uses for a
	// person-approved plan (initiator nil → executeTaskPlanVerified).
	pickupErr := al.taskExecutor.executeTaskPlanVerified(ctx, m.ID)

	// AUTHORITY ORACLE (D7 row 2): B's dispatch is refused at the
	// initiator→assignee check — B never starts; the refusal is at dispatch,
	// not a later tool-command refusal after a start.
	require.Error(t, pickupErr,
		"D7 row 2 / FR-034 gap 2: the pickup must refuse B's dispatch after the reassigner's edge was revoked")
	require.Contains(t, pickupErr.Error(), "delegation policy",
		"D7 row 2: the refusal must come from the delegation policy check")
	afterPickup, err := GetTaskStore(al).Get(m.ID)
	require.NoError(t, err)
	require.Empty(t, afterPickup.SessionID,
		"D7 row 2: B never starts — no run session may exist for the refused dispatch")

	// ATTENDANCE ORACLE (D7 row 2): no ask is raised anywhere, because the
	// authority refusal comes first — no run exists that could ask.
	require.Empty(t, retry1261Runs(t, al, m.ID),
		"D7 row 2: no approval card can exist — authority refused before any run started")
}

// TestRetry1261_SelfTaskRetryKeepsExemption pins D7 row 3 (spec test order
// row 20, gap 3): a self-created task started automatically under its stored
// exemption (no self-delegation edge exists) fails; the ensuing automatic
// retry must drive the SAME failed task and START with the exemption intact —
// not be refused as unable-to-start — and no new task may stand in for the
// retry. As its own case: with no reachable person, the retried run is
// unattended, so an approval-needing command under it is refused at once
// (B4 rule (c)).
func TestRetry1261_SelfTaskRetryKeepsExemption(t *testing.T) {
	ctx := context.Background()
	// No edges at all: there is no self-edge to fall back on. The stored
	// exemption is the only authority, at the first automatic start AND at
	// the retry.
	al, _ := retry1261Loop(t, nil, &retry1261FailOnceProvider{})

	m := &task.Task{
		Title: "self-created task retried after failure", AgentID: rtAssignee,
		Initiator: &task.Initiator{AgentID: rtAssignee, Depth: 0}, // self-created, stored initiator = self
	}
	retry1261Task(t, al, m)

	// First start: the automatic path applies the stored exemption (today's
	// behaviour, and the control that shows the exemption exists at all).
	require.NoError(t, al.taskExecutor.ExecuteTask(ctx, m.ID, nil),
		"fixture: the stored self exemption must carry the first automatic start")
	first := retry1261WaitSettled(t, al, m.ID)
	firstSession := first.SessionID
	require.NotEmpty(t, firstSession, "fixture: the first run must leave its session on the task")
	rec1, err := al.GetSessionLifecycleStore().Load(firstSession)
	require.NoError(t, err)
	require.NotNil(t, rec1.InitiatedBy, "fixture: the exempted automatic start records its initiator")

	// The first run failed on the provider (the fixture); the run loop's own
	// transition consumed attempt 1 and carried the run's authority forward.
	require.Equal(t, 1, first.AttemptCount, "fixture: the failed run consumed its attempt")

	// AUTHORITY ORACLE (D7 row 3): the ensuing automatic retry starts the
	// SAME failed task with the exemption intact — the second run exists and
	// completes (the fixture provider answers it), instead of the task being
	// refused as unable-to-start.
	runs := retry1261Runs(t, al, m.ID)
	require.GreaterOrEqual(t, len(runs), 2,
		"D7 row 3 / FR-034 gap 3: the retry of the failed self-created task must START with the stored exemption intact; only %d run(s) exist", len(runs))
	final := retry1261WaitSettled(t, al, m.ID)
	require.NotContains(t, final.Result, "delegation policy",
		"D7 row 3: the retry must not be refused by the delegation policy")

	// No new task stands in for the retry (D7 row 3 authority oracle): the
	// task store still holds exactly this one task.
	all, listErr := GetTaskStore(al).List(task.Filter{})
	require.NoError(t, listErr)
	require.Len(t, all, 1, "D7 row 3: no new subtask may stand in for the retry of the same failed task")

	// ATTENDANCE ORACLE (D7 row 3, its own case, B4 rule (c)): no reachable
	// person — the retried run is unattended, so an approval-needing command
	// under it is refused at once rather than queued as an ask.
	retrySession := final.SessionID
	require.NotEqual(t, firstSession, retrySession, "the retry runs in a fresh run session")
	rec2, err := al.GetSessionLifecycleStore().Load(retrySession)
	require.NoError(t, err)
	att := al.taskRootAttendance(retrySession, m.ID, rec2)
	require.True(t, att.Unattended,
		"D7 row 3: a retried self-created task with no reachable person must be unattended (approval-needing commands refused at once)")
}

// TestRetry1261_PersonStartedRetryIsPersonStart pins D7 row 4 (spec test
// order row 20, gap 4): a person starts an agent-created task; that run
// fails; the ensuing AUTOMATIC retry records the person start and proceeds on
// the carried person authority — independent of the creating agent's edge,
// revoked since the start — and it is the automatic retry of the same task,
// not a manual re-run. An approval-needing command asks in the run's OWN
// chat.
func TestRetry1261_PersonStartedRetryIsPersonStart(t *testing.T) {
	ctx := context.Background()
	// The creating agent's rtCaller→rtAssignee edge is revoked before the
	// run: the person's start must not need it (a person's start is not
	// delegation), and the fixture's point is that the automatic retry's
	// authority no longer rests on that edge either.
	home := seedWorkspaceGraph(t, testWS, true, nil)
	al, _ := retry1261LoopAt(t, home, &retry1261FailOnceProvider{})

	// Agent-created: the stored initiator names the creating agent.
	m := &task.Task{
		Title: "person-started task retried automatically", AgentID: rtAssignee,
		Initiator: &task.Initiator{AgentID: rtCaller, Depth: 0},
	}
	retry1261Task(t, al, m)

	// The person starts it — a person's start needs no edge (control).
	startedSession, startErr := al.taskExecutor.StartTaskNow(ctx, m.ID)
	require.NoError(t, startErr, "fixture: a person's start must not be gated by the delegation graph")
	require.NotEmpty(t, startedSession)
	rec1, err := al.GetSessionLifecycleStore().Load(startedSession)
	require.NoError(t, err)
	// Instrument: a person start records no agent initiator — the carrier the
	// automatic retry must keep reading as a person start.
	require.Nil(t, rec1.InitiatedBy, "fixture: a person's start records no agent initiator")

	// The run fails on the provider (the fixture). What the current code does
	// with the failed-run outcome is not the fixture's business — the oracle
	// below only asks whether the ensuing AUTOMATIC retry started. Give it a
	// bounded window; an implementation that starts the retry ends the wait
	// early, so the verdict is never a poll racing the dispatch. (Today's
	// release drops the failed-run outcome outright — the task is requeued to
	// next and the run record is never closed — so the window runs out with
	// one run.)
	deadline := time.Now().Add(retry1261RetryWindow)
	for {
		if len(retry1261Runs(t, al, m.ID)) >= 2 {
			break
		}
		tk, err := GetTaskStore(al).Get(m.ID)
		require.NoError(t, err)
		if task.IsTerminal(tk.Status) {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	// AUTHORITY ORACLE (D7 row 4): the ensuing AUTOMATIC retry proceeds on
	// the carried person authority — a second run starts despite the revoked
	// creator edge. The retried run completes (the fixture provider answers
	// it) and records the person start.
	runs := retry1261Runs(t, al, m.ID)
	require.GreaterOrEqual(t, len(runs), 2,
		"D7 row 4 / FR-034 gap 4: the automatic retry of the person-started task must PROCEED on the carried person authority despite the revoked creator edge; only %d run(s) exist within %v", len(runs), retry1261RetryWindow)

	// The retried run settles the task (the fixture provider answers it).
	final := retry1261WaitSettled(t, al, m.ID)
	require.NotContains(t, final.Result, "delegation policy",
		"D7 row 4: the automatic retry must not be refused by the delegation policy")

	// D8 A: the retry records the PERSON start — no agent initiator — and
	// keeps the person run's starter kind (a manual run), because a person's
	// retry is a person start.
	retrySession := final.SessionID
	require.NotEqual(t, startedSession, retrySession, "the retry runs in a fresh run session")
	rec2, err := al.GetSessionLifecycleStore().Load(retrySession)
	require.NoError(t, err)
	require.Nil(t, rec2.InitiatedBy,
		"D7 row 4: the automatic retry of a person-started task must record a person start (no agent initiator)")
	run := retry1261WaitRunRecord(t, al, m.ID, retrySession)
	require.Equal(t, task.RunKindManual, run.Kind,
		"D8 A / FR-022: the retry keeps the starter kind of the run it retries (a person's retry is a person start)")

	// ATTENDANCE ORACLE (D7 row 4): an approval-needing command asks in the
	// run's OWN chat; assert the destination.
	att := al.taskRootAttendance(retrySession, m.ID, rec2)
	require.False(t, att.Unattended, "D7 row 4: the retried person-started run must be attended")
	require.Equal(t, retrySession, att.ApprovalSessionID,
		"D7 row 4: the ask's destination is the run's own chat")
}
