// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Epic #2181 (delegation control), test 13 of the spec's test plan
// (docs/internal/specs/delegation-control-2181-spec.md §11): the FIRST
// failing test for B4 — every agent-created plan or task from a chat
// carries the person-chat origin, also several helper levels down (US-4
// AS-3, FR-020).
//
// The rows are the spec §11 test-13 table, kept verbatim; each carries its
// release expectation on f3b441f5:
//
//	13.1  web chat X; the main agent calls create_plan
//	      → plan SourceChannel=webchat, SourceChatID=X          (✅ pass expected)
//	13.2  web chat X; the main agent calls create_task
//	      → task OriginSessionID = X's session; SourceChatID
//	        stays empty (kept exclusion)                        (✅ pass expected)
//	13.3  channel chat T; the main agent calls create_task
//	      → task carries T (SourceChatID) and OriginSessionID
//	        = that chat's session                               (✅ pass expected)
//	13.4  web chat X; main agent delegates to helper B; B calls
//	        create_plan and create_task
//	      → both name X (the person chat), not B's session      (❓ likely fail)
//	13.5  web chat X; A → B → C; C calls create_plan and create_task
//	      → both name X                                         (❓ likely fail)
//	13.6  scheduled task run (no person); its helper calls
//	        create_task; also a scheduled agent calls create_plan
//	      → no person chat origin (CA-B4-4: case (c))           (❓ to observe)
//
// If 13.4 or 13.5 fail, the fix is the Chief Architect's carry-forward: at
// create_plan / create_task, copy the creating run's root person chat into
// the new record; approval routing never walks the session chain
// (CA-B4-1).
//
// PLAN (elicify-test-writing step 1)
//
//   - Behaviour under test: the chat-origin fields the create_plan /
//     create_task tools write into the STORED records, for chat-rooted
//     turns and for delegated helper turns at depth 1 and 2.
//   - Specification source (the only oracle — never the implementation):
//     spec §11 test-13 table (quoted above), FR-020, CA-B4-1/CA-B4-4.
//     Expected values: the field names and values in the table rows.
//   - Unit boundary: REAL — a real AgentLoop per row, the real create_plan
//     and create_task tools as the loop wires them, and for the helper
//     rows REAL delegated helper turns (dispatched through the real
//     SteerLauncher, driven by a scripted per-agent model provider), so
//     the tool context is exactly what a helper's turn carries. Fakes only
//     at the model-provider edge. The assertions read the STORED plan and
//     task records (plan.Store / task.Store) — never a mock, never the
//     tool result.
//   - Known gap: the spec does not fix the plan's origin FIELD NAMES for a
//     helper-created plan beyond "name X" — the rows assert the existing
//     chat-origin fields (SourceChannel/SourceChatID for plans,
//     OriginSessionID/SourceChatID for tasks) carry the person chat.

package agent

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

const (
	co2181Workspace = "ws-2181-chat-origin"
	co2181B         = "co2181-helper-b"
	co2181C         = "co2181-helper-c"
	co2181WebChatID = "chat-2181-x"
	co2181TGChatID  = "chat-2181-t"
)

type co2181Fixture struct {
	al    *AgentLoop
	tasks *task.Store
	plans *plan.Store
}

// newChatOrigin2181Loop boots the genuine harness for one row: real stores,
// genuine boot epoch, real SteerLauncher, shipped tool policies, and the
// full delegation graph among the row's agents (every ordered pair, self
// edges included, so helper turns may delegate and assign freely).
func newChatOrigin2181Loop(t *testing.T, loopProvider providers.LLMProvider, agents ...string) *co2181Fixture {
	t.Helper()
	t.Setenv("OMNIPUS_MAX_PARALLEL_AGENTS", "")
	// Ruling 235 (T-R1): healthy memory pin, restored by t.Cleanup.
	restoreMem := config.SetMemoryProviderForTest(
		func() (bool, bool) { return false, true },
		func() (uint64, bool) { return 1 << 30, true },
	)
	t.Cleanup(restoreMem)

	all := append([]string{testDefaultAgentID}, agents...)
	edges := make([]graphEdge, 0, len(all)*len(all))
	for _, from := range all {
		for _, to := range all {
			edges = append(edges, edge(from, to, []string{"task", "direct"}, nil))
		}
	}
	home := seedWorkspaceGraph(t, co2181Workspace, true, edges)
	// create_task resolves its workspace against filepath.Dir(AgentHomeBasePath())
	// (loop_wire.go SetHome) — one level ABOVE the seeded OMNIPUS_HOME — so the
	// same workspace record is mirrored there, or a bound workspace_id is
	// treated as nonexistent and the default lookup fails.
	writeGraphFiles(t, filepath.Dir(home), co2181Workspace, true, edges)

	cfg := &config.Config{
		Performance: config.PerformanceConfig{MaxParallelAgents: 8},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home: home, DefaultModel: config.DefaultModel{Model: "test-model"},
				MaxTokens: 4096, MaxToolIterations: 10,
			},
		},
		Sandbox: config.OmnipusSandboxConfig{ToolPolicies: config.DefaultConfig().Sandbox.ToolPolicies},
	}
	for _, id := range all {
		cfg.Agents.List = append(cfg.Agents.List, config.AgentConfig{ID: id, Home: home})
	}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), loopProvider)
	t.Cleanup(al.Close)
	installTestSessionLauncher(t, al)
	al.SetSteerSessionLauncher(NewSteerLauncher(al))
	wireSteerCompletionDeps(t, al)

	plans := plan.New(filepath.Join(home, "plans"))
	al.SetPlanStore(plans)

	return &co2181Fixture{al: al, tasks: GetTaskStore(al), plans: plans}
}

// co2181SetAgentScript swaps one agent's model provider for a scripted
// scenario — the helper's real turn then consumes the script.
func co2181SetAgentScript(t *testing.T, f *co2181Fixture, agentID string, sc *testutil.ScenarioProvider) {
	t.Helper()
	inst, ok := f.al.GetRegistry().GetAgent(agentID)
	require.True(t, ok, "SETUP: agent %s not registered", agentID)
	inst.Provider = sc
}

// co2181Tool fetches a wired builtin tool of the main agent.
func co2181Tool(t *testing.T, f *co2181Fixture, name string) tools.Tool {
	t.Helper()
	inst, ok := f.al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok, "SETUP: agent %s not registered", testDefaultAgentID)
	tool, ok := inst.Tools.Get(name)
	require.True(t, ok, "SETUP: tool %s is not registered on %s", name, testDefaultAgentID)
	return tool
}

// co2181Launch drives the real delegate tool's run action from a chat
// session's turn context — the person chat delegating a helper.
func co2181Launch(t *testing.T, f *co2181Fixture, fromSession, agentID, task string) {
	t.Helper()
	ctx := tools.WithTranscriptSessionID(context.Background(), fromSession)
	ctx = tools.WithAgentID(ctx, testDefaultAgentID)
	ctx = tools.WithToolCallID(ctx, "co2181-launch-"+agentID)
	res := delegateToolFor(t, f.al).Execute(ctx, map[string]any{
		"action": "run", "agent_id": agentID, "task": task, "label": "co2181",
	})
	require.NotNil(t, res)
	require.False(t, res.IsError, "SETUP: delegate run refused: %s", res.ForLLM)
}

// co2181FindPlanByTitle waits for a stored plan with the exact title.
func co2181FindPlanByTitle(t *testing.T, f *co2181Fixture, title string) *plan.Plan {
	t.Helper()
	var found *plan.Plan
	require.Eventually(t, func() bool {
		list, err := f.plans.List(plan.Filter{WorkspaceID: co2181Workspace})
		if err != nil {
			return false
		}
		for i := range list {
			if list[i].Title == title {
				found = &list[i]
				return true
			}
		}
		return false
	}, 20*time.Second, 20*time.Millisecond, "no stored plan titled %q appeared", title)
	return found
}

// co2181FindTaskByTitle waits for a stored task with the exact title.
func co2181FindTaskByTitle(t *testing.T, f *co2181Fixture, title string) *task.Task {
	t.Helper()
	var found *task.Task
	require.Eventually(t, func() bool {
		list, err := f.tasks.List(task.Filter{WorkspaceID: co2181Workspace})
		if err != nil {
			return false
		}
		for i := range list {
			if list[i].Title == title {
				found = &list[i]
				return true
			}
		}
		return false
	}, 20*time.Second, 20*time.Millisecond, "no stored task titled %q appeared", title)
	return found
}

// co2181PlanArgs / co2181TaskArgs: the minimal tool arguments the harness's
// wiring accepts (owner validated against the live config; one prose DoD /
// criteria set; assignee resolved through the seeded delegation graph).
func co2181PlanArgs(owner, title string) map[string]any {
	return map[string]any{
		"workspace_id":   co2181Workspace,
		"title":          title,
		"owner_agent_id": owner,
		"rationale":      "single-member plan: the origin fields are the unit under test, no decomposition",
		"dod": []any{map[string]any{
			"kind": "prose", "judgment": "boolean", "text": "the work is done",
		}},
	}
}

func co2181TaskArgs(assignee, title string) map[string]any {
	return map[string]any{
		"workspace_id": co2181Workspace,
		"title":        title,
		"prompt":       "do the assigned work",
		"agent_id":     assignee,
		// Release create_task requires both (pkg/tools/task.go::Execute's
		// criteria and dod gates) — SETUP args, not the oracle.
		"criteria": []any{map[string]any{"kind": "prose", "text": "the assigned work is done"}},
		"dod":      []any{map[string]any{"kind": "prose", "text": "the task record shows the assigned work done"}},
	}
}

func TestChatOrigin_AgentCreatedPlanAndTask_CarryPersonChat_AtDepth(t *testing.T) {
	// ---- Row 13.1 — web chat X; the main agent calls create_plan.
	// Release expectation: ✅ pass (code read).
	t.Run("row 13.1 web chat main agent create_plan carries X", func(t *testing.T) {
		f := newChatOrigin2181Loop(t, testutil.NewScenario().WithText("unused"))
		xSession := newTestSteeringSession(t, f.al, co2181Workspace)

		ctx := tools.WithToolContext(context.Background(), "webchat", co2181WebChatID)
		ctx = tools.WithTranscriptSessionID(ctx, xSession)
		ctx = tools.WithAgentID(ctx, testDefaultAgentID)
		ctx = tools.WithWorkspaceID(ctx, co2181Workspace)
		ctx = tools.WithToolCallID(ctx, "co2181-13-1")
		res := co2181Tool(t, f, "create_plan").Execute(ctx, co2181PlanArgs(testDefaultAgentID, "CO-2181 r13.1 plan"))
		require.NotNil(t, res)
		require.False(t, res.IsError, "SETUP: create_plan refused: %s", res.ForLLM)

		p := co2181FindPlanByTitle(t, f, "CO-2181 r13.1 plan")
		require.Equal(t, "webchat", p.SourceChannel,
			"row 13.1: plan.SourceChannel = %q, want webchat (spec §11 row 13.1)", p.SourceChannel)
		require.Equal(t, co2181WebChatID, p.SourceChatID,
			"row 13.1: plan.SourceChatID = %q, want the person chat %q (spec §11 row 13.1)",
			p.SourceChatID, co2181WebChatID)
	})

	// ---- Row 13.2 — web chat X; the main agent calls create_task.
	// Release expectation: ✅ pass (code read) — OriginSessionID = X's
	// session; SourceChatID stays EMPTY (kept exclusion).
	t.Run("row 13.2 web chat main agent create_task carries X session", func(t *testing.T) {
		f := newChatOrigin2181Loop(t, testutil.NewScenario().WithText("unused"))
		xSession := newTestSteeringSession(t, f.al, co2181Workspace)

		ctx := tools.WithToolContext(context.Background(), "webchat", co2181WebChatID)
		ctx = tools.WithTranscriptSessionID(ctx, xSession)
		ctx = tools.WithAgentID(ctx, testDefaultAgentID)
		ctx = tools.WithWorkspaceID(ctx, co2181Workspace)
		ctx = tools.WithToolCallID(ctx, "co2181-13-2")
		res := co2181Tool(t, f, "create_task").Execute(ctx, co2181TaskArgs(testDefaultAgentID, "CO-2181 r13.2 task"))
		require.NotNil(t, res)
		require.False(t, res.IsError, "SETUP: create_task refused: %s", res.ForLLM)

		tk := co2181FindTaskByTitle(t, f, "CO-2181 r13.2 task")
		require.Equal(t, xSession, tk.OriginSessionID,
			"row 13.2: task.OriginSessionID = %q, want the person chat's session %q (spec §11 row 13.2)",
			tk.OriginSessionID, xSession)
		require.Empty(t, tk.SourceChatID,
			"row 13.2: task.SourceChatID = %q, want EMPTY — the web-chat exclusion is kept (spec §11 row 13.2)",
			tk.SourceChatID)
	})

	// ---- Row 13.3 — channel chat T; the main agent calls create_task.
	// Release expectation: ✅ pass (code read).
	t.Run("row 13.3 channel chat main agent create_task carries T", func(t *testing.T) {
		f := newChatOrigin2181Loop(t, testutil.NewScenario().WithText("unused"))
		tSession := newTestSteeringSession(t, f.al, co2181Workspace)

		ctx := tools.WithToolContext(context.Background(), "telegram", co2181TGChatID)
		ctx = tools.WithTranscriptSessionID(ctx, tSession)
		ctx = tools.WithAgentID(ctx, testDefaultAgentID)
		ctx = tools.WithWorkspaceID(ctx, co2181Workspace)
		ctx = tools.WithToolCallID(ctx, "co2181-13-3")
		res := co2181Tool(t, f, "create_task").Execute(ctx, co2181TaskArgs(testDefaultAgentID, "CO-2181 r13.3 task"))
		require.NotNil(t, res)
		require.False(t, res.IsError, "SETUP: create_task refused: %s", res.ForLLM)

		tk := co2181FindTaskByTitle(t, f, "CO-2181 r13.3 task")
		require.Equal(t, co2181TGChatID, tk.SourceChatID,
			"row 13.3: task.SourceChatID = %q, want the channel chat %q (spec §11 row 13.3)",
			tk.SourceChatID, co2181TGChatID)
		require.Equal(t, tSession, tk.OriginSessionID,
			"row 13.3: task.OriginSessionID = %q, want the channel chat's session %q (spec §11 row 13.3)",
			tk.OriginSessionID, tSession)
	})

	// ---- Row 13.4 — web chat X; main agent delegates to helper B; B calls
	// create_plan and create_task. Release expectation: ❓ likely fail —
	// B's turn has its own session and stream address.
	t.Run("row 13.4 helper B of web chat X carries X, not B", func(t *testing.T) {
		f := newChatOrigin2181Loop(t, testutil.NewScenario().WithText("unused"), co2181B)
		xSession := newTestSteeringSession(t, f.al, co2181Workspace)

		co2181SetAgentScript(t, f, co2181B, testutil.NewScenario().
			WithToolCall("create_plan", `{"workspace_id":"`+co2181Workspace+`","title":"CO-2181 r13.4 plan","owner_agent_id":"`+testDefaultAgentID+`","rationale":"single-member plan for the origin row","dod":[{"kind":"prose","text":"the work is done"}]}`).
			WithToolCall("create_task", `{"workspace_id":"`+co2181Workspace+`","title":"CO-2181 r13.4 task","prompt":"do the assigned work","agent_id":"`+testDefaultAgentID+`","criteria":[{"kind":"prose","text":"the assigned work is done"}],"dod":[{"kind":"prose","text":"the task record shows the assigned work done"}]}`).
			WithText("records written"))
		co2181Launch(t, f, xSession, co2181B, "write a plan and a task")

		p := co2181FindPlanByTitle(t, f, "CO-2181 r13.4 plan")
		require.Equal(t, "webchat", p.SourceChannel,
			"row 13.4: helper B's plan.SourceChannel = %q, want webchat — FR-020: an agent-created "+
				"plan carries the person chat it came from, at any helper depth", p.SourceChannel)
		// REAIM-b4-3 (16 Dec, CA ruling 09:30Z): the person chat as
		// production STORES it — the (channel, chat id) pair; for a web chat
		// ("webchat", <session id>). The setup never feeds "chat-2181-x" to
		// production in this row (X is built by newTestSteeringSession, the
		// launch goes through the real delegate path), so the stored pair's
		// chat id is xSession. Meaning unchanged: the plan names X, not B.
		require.Equal(t, xSession, p.SourceChatID,
			"row 13.4: helper B's plan.SourceChatID = %q, want the person chat %q — the helper's own "+
				"session/stream address must never replace the person chat (spec §11 row 13.4)",
			p.SourceChatID, xSession)

		tk := co2181FindTaskByTitle(t, f, "CO-2181 r13.4 task")
		require.Equal(t, xSession, tk.OriginSessionID,
			"row 13.4: helper B's task.OriginSessionID = %q, want the person chat's session %q — "+
				"CA-B4-1: the record carries the ROOT person chat at creation; approval routing never "+
				"walks the chain", tk.OriginSessionID, xSession)
	})

	// ---- Row 13.5 — web chat X; A → B → C (two helper levels); C calls
	// create_plan and create_task. Release expectation: ❓ likely fail.
	t.Run("row 13.5 helper C at depth 2 carries X", func(t *testing.T) {
		f := newChatOrigin2181Loop(t, testutil.NewScenario().WithText("unused"), co2181B, co2181C)
		xSession := newTestSteeringSession(t, f.al, co2181Workspace)

		co2181SetAgentScript(t, f, co2181C, testutil.NewScenario().
			WithToolCall("create_plan", `{"workspace_id":"`+co2181Workspace+`","title":"CO-2181 r13.5 plan","owner_agent_id":"`+testDefaultAgentID+`","rationale":"single-member plan for the origin row","dod":[{"kind":"prose","text":"the work is done"}]}`).
			WithToolCall("create_task", `{"workspace_id":"`+co2181Workspace+`","title":"CO-2181 r13.5 task","prompt":"do the assigned work","agent_id":"`+testDefaultAgentID+`","criteria":[{"kind":"prose","text":"the assigned work is done"}],"dod":[{"kind":"prose","text":"the task record shows the assigned work done"}]}`).
			WithText("records written"))
		co2181SetAgentScript(t, f, co2181B, testutil.NewScenario().
			WithToolCall("delegate", `{"agent_id":"`+co2181C+`","task":"write a plan and a task"}`).
			WithText("delegated further"))
		co2181Launch(t, f, xSession, co2181B, "delegate the work one level down")

		p := co2181FindPlanByTitle(t, f, "CO-2181 r13.5 plan")
		// REAIM-b4-3: same stored-pair re-aim as row 13.4 — the expectation
		// is X's session id (the stored pair ("webchat", xSession)), meaning
		// unchanged: depth 2 must not lose the origin.
		require.Equal(t, xSession, p.SourceChatID,
			"row 13.5: depth-2 helper C's plan.SourceChatID = %q, want the person chat %q — FR-020: "+
				"several levels down must not lose the origin", p.SourceChatID, xSession)
		tk := co2181FindTaskByTitle(t, f, "CO-2181 r13.5 task")
		require.Equal(t, xSession, tk.OriginSessionID,
			"row 13.5: depth-2 helper C's task.OriginSessionID = %q, want the person chat's session %q",
			tk.OriginSessionID, xSession)
	})

	// ---- Row 13.6 — scheduled task run (no person); its helper calls
	// create_task; also a scheduled agent calls create_plan.
	// Release expectation: ❓ to observe — CA-B4-4: no person chat origin →
	// case (c); the records must not name ANY person chat.
	t.Run("row 13.6 scheduled run records no person chat origin", func(t *testing.T) {
		f := newChatOrigin2181Loop(t, testutil.NewScenario().
			WithToolCall("delegate", `{"agent_id":"`+co2181B+`","task":"help the routine"}`).
			WithText("delegated"), co2181B)
		co2181SetAgentScript(t, f, co2181B, testutil.NewScenario().
			WithToolCall("create_task", `{"workspace_id":"`+co2181Workspace+`","title":"CO-2181 r13.6 task","prompt":"do the assigned work","agent_id":"`+testDefaultAgentID+`","criteria":[{"kind":"prose","text":"the assigned work is done"}],"dod":[{"kind":"prose","text":"the task record shows the assigned work done"}]}`).
			WithText("records written"))

		te := GetTaskExecutor(f.al)
		require.NotNil(t, te)
		root := &task.Task{
			Title: "CO-2181 r13.6 root", Prompt: "run the routine", Description: "scheduled row",
			AgentID: testDefaultAgentID, Action: task.ActionLLM, Priority: 3,
			WorkspaceID: co2181Workspace, Status: task.StatusNext,
		}
		require.NoError(t, f.tasks.Create(root))
		require.NoError(t, te.ExecuteTask(context.Background(), root.ID, nil))

		tk := co2181FindTaskByTitle(t, f, "CO-2181 r13.6 task")
		require.Empty(t, tk.OriginSessionID,
			"row 13.6: the helper's task.OriginSessionID = %q, want EMPTY — a scheduled run has no "+
				"person chat origin (CA-B4-4: case (c)); a non-empty value would route approvals to a "+
				"chat nobody is watching", tk.OriginSessionID)

		// The scheduled agent's own create_plan: also no person chat origin.
		f2 := newChatOrigin2181Loop(t, testutil.NewScenario().
			WithToolCall("create_plan", `{"workspace_id":"`+co2181Workspace+`","title":"CO-2181 r13.6 plan","owner_agent_id":"`+testDefaultAgentID+`","rationale":"single-member plan for the origin row","dod":[{"kind":"prose","text":"the work is done"}]}`).
			WithText("plan written"))
		te2 := GetTaskExecutor(f2.al)
		require.NotNil(t, te2)
		root2 := &task.Task{
			Title: "CO-2181 r13.6 root b", Prompt: "plan the routine", Description: "scheduled row",
			AgentID: testDefaultAgentID, Action: task.ActionLLM, Priority: 3,
			WorkspaceID: co2181Workspace, Status: task.StatusNext,
		}
		require.NoError(t, f2.tasks.Create(root2))
		require.NoError(t, te2.ExecuteTask(context.Background(), root2.ID, nil))

		p := co2181FindPlanByTitle(t, f2, "CO-2181 r13.6 plan")
		require.NotEqual(t, "webchat", p.SourceChannel,
			"row 13.6: the scheduled agent's plan.SourceChannel = %q — a scheduled run must not name "+
				"a person chat (CA-B4-4)", p.SourceChannel)
		require.NotEqual(t, "telegram", p.SourceChannel,
			"row 13.6: the scheduled agent's plan.SourceChannel = %q — a scheduled run must not name "+
				"a person chat (CA-B4-4)", p.SourceChannel)
		require.Empty(t, p.SourceChatID,
			"row 13.6: the scheduled agent's plan.SourceChatID = %q, want empty — no person chat origin",
			p.SourceChatID)
	})
}
