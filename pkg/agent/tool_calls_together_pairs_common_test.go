package agent

// B11 (#2486): the common-gate result-only cases and the same-target guards.
//
// Expected values come from docs/internal/specs/2486-tool-calls-together.md:
// the tool table (T / K / O), "Files and notes", B11 and its common-gate
// result-only list, plus the reading of a cold properties index in the
// knowledge_find case. The gate sits in the body of a test-only unlisted tool
// (ordered), so the two result-only calls behind it are admitted together
// after one release; their results are checked without claiming overlap.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/providers"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/vaultprops"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const (
	togetherCommonGatePath = "common"
	togetherCommonGateCall = "common-gate-2486"
)

// togetherCommonGateTool is a test-only tool that is not in the built-in
// table, so it is ordered (O). It holds the turn inside its own body until
// the test releases it; the two result-only calls sent after it are then
// admitted together from that one release.
type togetherCommonGateTool struct {
	tools.BaseTool
	gate *togetherGate
}

func (t *togetherCommonGateTool) Name() string { return "together_common_gate" }

func (t *togetherCommonGateTool) Description() string {
	return "test-only common gate tool for #2486 together tests"
}

func (t *togetherCommonGateTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}

func (t *togetherCommonGateTool) Scope() tools.ToolScope { return tools.ScopeGeneral }

func (t *togetherCommonGateTool) Execute(ctx context.Context, _ map[string]any) *tools.ToolResult {
	togetherHoldInGate(t.gate, ctx, togetherCommonGatePath)
	return tools.NewToolResult("common gate released")
}

// togetherCommonStart builds a loop with the gate tool registered and the
// scripted answer: the gate call first, then calls, then a final text. The
// setup callback runs after the loop exists and before the turn starts.
func togetherCommonStart(
	t *testing.T,
	setup func(al *AgentLoop, home string),
	allow []string,
	calls ...providers.ToolCall,
) (*AgentLoop, string, *testutil.ScenarioProvider, *togetherGate) {
	t.Helper()
	provider := testutil.NewScenario()
	al, home := togetherHomeLoop(t, provider)
	gate := newTogetherGate(togetherCommonGatePath)
	t.Cleanup(gate.releaseAll)
	al.RegisterTool(&togetherCommonGateTool{gate: gate})
	if setup != nil {
		setup(al, home)
	}
	step := append([]providers.ToolCall{
		autoToolCall(togetherCommonGateCall, "together_common_gate", `{}`),
	}, calls...)
	provider.WithToolCalls(step).WithText("done-together-2486")
	allowToolsForAllAgents(t, al, append([]string{"together_common_gate"}, allow...)...)
	return al, home, provider, gate
}

// togetherPlainStart builds a loop whose tool calls come from setup (so a
// seeded version token or id can be placed into the calls) and marks every
// allowed tool offered.
func togetherPlainStart(
	t *testing.T,
	setup func(al *AgentLoop, home string) []providers.ToolCall,
	allow []string,
) (*AgentLoop, string, *testutil.ScenarioProvider) {
	t.Helper()
	provider := testutil.NewScenario()
	al, home := togetherHomeLoop(t, provider)
	var calls []providers.ToolCall
	if setup != nil {
		calls = setup(al, home)
	}
	provider.WithToolCalls(calls).WithText("done-together-2486")
	allowToolsForAllAgents(t, al, allow...)
	return al, home, provider
}

// togetherRequireEnd requires one end event for id and checks its error flag.
func togetherRequireEnd(t *testing.T, events []togetherEvent, id string, wantError bool) togetherEvent {
	t.Helper()
	ev, ok := togetherEndEvent(events, id)
	require.True(t, ok, "call %s must end exactly once; events: %s", id, togetherEventsString(events))
	if wantError {
		assert.True(t, ev.isError, "call %s must end as an error; result: %s", id, ev.result)
	} else {
		assert.False(t, ev.isError, "call %s must succeed; result: %s", id, ev.result)
	}
	return ev
}

// togetherRunPlainTurn starts one workspace turn, waits for it to finish, and
// returns the recorded start/end events.
func togetherRunPlainTurn(t *testing.T, al *AgentLoop, expected string) []togetherEvent {
	t.Helper()
	events := newTogetherEventLog(t, al, nil)
	turn := startTogetherTurnInWorkspace(t, al, nil)
	togetherWaitTurnFinished(t, turn, expected)
	return events.snapshot()
}

// togetherRunCommonGate waits for the common gate body, releases it once,
// waits for the turn to finish, and returns the two target result texts.
func togetherRunCommonGate(
	t *testing.T, al *AgentLoop, provider *testutil.ScenarioProvider, gate *togetherGate,
	callA, callB, expected string,
) (string, string) {
	t.Helper()
	events := newTogetherEventLog(t, al, nil)
	turn := startTogetherTurnInWorkspace(t, al, nil)
	togetherWaitOverlap(t, gate, []string{togetherCommonGatePath}, expected+" (common gate)")
	gate.releaseOne(togetherCommonGatePath)
	togetherWaitTurnFinished(t, turn, expected)
	snap := events.snapshot()
	for _, id := range []string{togetherCommonGateCall, callA, callB} {
		assert.Equal(t, 1, togetherToolResultCount(t, provider, id),
			"call %s must get exactly one result; the one gate release admits both calls once", id)
		togetherRequireEnd(t, snap, id, false)
	}
	return toolResultText(t, provider, callA), toolResultText(t, provider, callB)
}

// togetherSeedNote creates one note directly in the collection and returns its
// version token.
func togetherSeedNote(t *testing.T, col *knowledge.Collection, relPath, title, body string) string {
	t.Helper()
	res, err := knowledge.CreateNote(knowledge.OSLinkFS(), col, knowledge.CreateNoteRequest{
		RelPath: relPath,
		Title:   title,
		Body:    []byte(body),
		Now:     time.Now(),
		Actor:   knowledge.AuthorActor{AgentID: "mia", WorkspaceID: testHarnessWorkspaceMembershipID},
	})
	require.NoError(t, err, "SETUP: create note %s", relPath)
	return res.Version
}

// ---------------------------------------------------------------------------
// Common-gate result-only cases
// ---------------------------------------------------------------------------

func togetherPairCommonRunDoctor(t *testing.T) {
	al, _, provider, gate := togetherCommonStart(t, func(al *AgentLoop, home string) {
		credPath := filepath.Join(home, "credentials.json")
		require.NoError(t, os.WriteFile(credPath, []byte("{}"), 0o644), "SETUP: write a world-readable credentials file")
		require.NoError(t, os.Chmod(credPath, 0o644), "SETUP: keep credentials.json world-readable regardless of umask")
		require.NoError(t, os.MkdirAll(filepath.Join(home, "system"), 0o700), "SETUP: create the system dir")
		al.RegisterTool(tools.NewAgentListTool(func() []tools.AgentInfo {
			return []tools.AgentInfo{{ID: "agent-alpha-2486", Name: "Alpha Agent 2486", Type: "Main"}}
		}))
		al.RegisterTool(systools.NewDoctorRunTool(&systools.Deps{
			Home:       home,
			ConfigPath: filepath.Join(home, "config.json"),
		}))
	}, []string{"run_doctor", "list_agents"},
		autoToolCall("doctor-a", "run_doctor", `{}`),
		autoToolCall("agents-b", "list_agents", `{}`),
	)

	gotDoctor, gotAgents := togetherRunCommonGate(t, al, provider, gate,
		"doctor-a", "agents-b", "run_doctor and list_agents")
	assert.Contains(t, gotDoctor, "checks_failed_pct")
	var report struct {
		Issues []struct {
			Message string `json:"message"`
		} `json:"issues"`
	}
	require.NoError(t, json.Unmarshal([]byte(gotDoctor), &report), "run_doctor returns JSON, got: %s", gotDoctor)
	found := false
	for _, issue := range report.Issues {
		if issue.Message == "credentials.json is world/group-readable (permissions too open)" {
			found = true
		}
	}
	assert.True(t, found, "run_doctor must report the open credentials file; got: %s", gotDoctor)
	assert.Contains(t, gotAgents, "agent-alpha-2486")
	assert.Contains(t, gotAgents, "Alpha Agent 2486")
}

func togetherPairCommonGrep(t *testing.T) {
	al, _, provider, gate := togetherCommonStart(t, nil, []string{"grep"},
		autoToolCall("common-grep-a", "grep", `{"pattern":"needle-grep-alpha-2486"}`),
		autoToolCall("common-grep-b", "grep", `{"pattern":"needle-grep-beta-2486"}`),
	)
	dir := togetherTurnWorkDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "grep-alpha-2486.txt"),
		[]byte("needle-grep-alpha-2486\n"), 0o600), "SETUP: write the alpha grep file")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "grep-beta-2486.txt"),
		[]byte("needle-grep-beta-2486\n"), 0o600), "SETUP: write the beta grep file")

	gotA, gotB := togetherRunCommonGate(t, al, provider, gate, "common-grep-a", "common-grep-b", "grep")
	assert.Contains(t, gotA, "grep-alpha-2486.txt")
	assert.Contains(t, gotA, "needle-grep-alpha-2486")
	assert.Contains(t, gotA, "1 match(es)")
	assert.NotContains(t, gotA, "grep-beta-2486.txt")
	assert.NotContains(t, gotA, "needle-grep-beta-2486")
	assert.Contains(t, gotB, "grep-beta-2486.txt")
	assert.Contains(t, gotB, "needle-grep-beta-2486")
	assert.Contains(t, gotB, "1 match(es)")
	assert.NotContains(t, gotB, "grep-alpha-2486.txt")
	assert.NotContains(t, gotB, "needle-grep-alpha-2486")
}

func togetherPairCommonReadFile(t *testing.T) {
	al, _, provider, gate := togetherCommonStart(t, nil, []string{"read_file"},
		autoToolCall("common-read-a", "read_file", `{"path":"pair-read-alpha-2486.txt"}`),
		autoToolCall("common-read-b", "read_file", `{"path":"pair-read-beta-2486.txt"}`),
	)
	dir := togetherTurnWorkDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pair-read-alpha-2486.txt"),
		[]byte("READ-ALPHA-2486\n"), 0o600), "SETUP: write the alpha read file")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pair-read-beta-2486.txt"),
		[]byte("READ-BETA-2486\n"), 0o600), "SETUP: write the beta read file")

	gotA, gotB := togetherRunCommonGate(t, al, provider, gate, "common-read-a", "common-read-b", "read_file")
	assert.Contains(t, gotA, "[file: pair-read-alpha-2486.txt")
	assert.Contains(t, gotA, "READ-ALPHA-2486")
	assert.NotContains(t, gotA, "pair-read-beta-2486.txt")
	assert.NotContains(t, gotA, "READ-BETA-2486")
	assert.Contains(t, gotB, "[file: pair-read-beta-2486.txt")
	assert.Contains(t, gotB, "READ-BETA-2486")
	assert.NotContains(t, gotB, "pair-read-alpha-2486.txt")
	assert.NotContains(t, gotB, "READ-ALPHA-2486")
}

func togetherPairCommonListDirectory(t *testing.T) {
	al, _, provider, gate := togetherCommonStart(t, nil, []string{"list_directory"},
		autoToolCall("common-list-a", "list_directory", `{"path":"pair-dir-alpha-2486"}`),
		autoToolCall("common-list-b", "list_directory", `{"path":"pair-dir-beta-2486"}`),
	)
	dir := togetherTurnWorkDir(t)
	for _, side := range []string{"alpha", "beta"} {
		folder := filepath.Join(dir, "pair-dir-"+side+"-2486")
		require.NoError(t, os.MkdirAll(folder, 0o700), "SETUP: create %s directory", side)
		require.NoError(t, os.WriteFile(filepath.Join(folder, "child-"+side+"-2486.txt"),
			[]byte("child\n"), 0o600), "SETUP: write the %s child file", side)
	}

	gotA, gotB := togetherRunCommonGate(t, al, provider, gate, "common-list-a", "common-list-b", "list_directory")
	assert.Contains(t, gotA, "FILE: child-alpha-2486.txt")
	assert.NotContains(t, gotA, "child-beta-2486.txt")
	assert.Contains(t, gotB, "FILE: child-beta-2486.txt")
	assert.NotContains(t, gotB, "child-alpha-2486.txt")
}

func togetherPairCommonLibraryList(t *testing.T) {
	al, _, provider, gate := togetherCommonStart(t, nil, []string{"library_list"},
		autoToolCall("common-liblist-a", "library_list", `{"path":"libdir-alpha-2486"}`),
		autoToolCall("common-liblist-b", "library_list", `{"path":"libdir-beta-2486"}`),
	)
	dir := togetherTurnWorkDir(t)
	for _, side := range []string{"alpha", "beta"} {
		folder := filepath.Join(dir, ".library", "libdir-"+side+"-2486")
		require.NoError(t, os.MkdirAll(folder, 0o700), "SETUP: create the %s library folder", side)
		require.NoError(t, os.WriteFile(filepath.Join(folder, side+"-lib-child-2486.txt"),
			[]byte("x\n"), 0o600), "SETUP: write the %s library file", side)
	}

	gotA, gotB := togetherRunCommonGate(t, al, provider, gate, "common-liblist-a", "common-liblist-b", "library_list")
	assert.Contains(t, gotA, "FILE: alpha-lib-child-2486.txt")
	assert.NotContains(t, gotA, "beta-lib-child-2486.txt")
	assert.Contains(t, gotB, "FILE: beta-lib-child-2486.txt")
	assert.NotContains(t, gotB, "alpha-lib-child-2486.txt")
}

func togetherPairCommonLibraryRead(t *testing.T) {
	al, _, provider, gate := togetherCommonStart(t, nil, []string{"library_read"},
		autoToolCall("common-libread-a", "library_read", `{"path":"lib-read-alpha-2486.txt"}`),
		autoToolCall("common-libread-b", "library_read", `{"path":"lib-read-beta-2486.txt"}`),
	)
	dir := togetherTurnWorkDir(t)
	lib := filepath.Join(dir, ".library")
	require.NoError(t, os.MkdirAll(lib, 0o700), "SETUP: create the library folder")
	require.NoError(t, os.WriteFile(filepath.Join(lib, "lib-read-alpha-2486.txt"),
		[]byte("LIB-READ-ALPHA-2486\n"), 0o600), "SETUP: write the alpha library file")
	require.NoError(t, os.WriteFile(filepath.Join(lib, "lib-read-beta-2486.txt"),
		[]byte("LIB-READ-BETA-2486\n"), 0o600), "SETUP: write the beta library file")

	gotA, gotB := togetherRunCommonGate(t, al, provider, gate, "common-libread-a", "common-libread-b", "library_read")
	assert.Contains(t, gotA, "lib-read-alpha-2486.txt")
	assert.Contains(t, gotA, "LIB-READ-ALPHA-2486")
	assert.NotContains(t, gotA, "lib-read-beta-2486.txt")
	assert.NotContains(t, gotA, "LIB-READ-BETA-2486")
	assert.Contains(t, gotB, "lib-read-beta-2486.txt")
	assert.Contains(t, gotB, "LIB-READ-BETA-2486")
	assert.NotContains(t, gotB, "lib-read-alpha-2486.txt")
	assert.NotContains(t, gotB, "LIB-READ-ALPHA-2486")
}

func togetherPairCommonListMounts(t *testing.T) {
	al, _, provider, gate := togetherCommonStart(t, func(al *AgentLoop, home string) {
		al.RegisterTool(tools.NewAgentListTool(func() []tools.AgentInfo {
			return []tools.AgentInfo{{ID: "agent-alpha-2486", Name: "Alpha Agent 2486", Type: "Main"}}
		}))
		al.RegisterTool(tools.NewListMountsTool(home))
	}, []string{"list_mounts", "list_agents"},
		autoToolCall("common-mounts-a", "list_mounts", `{}`),
		autoToolCall("common-agents-b", "list_agents", `{}`),
	)

	gotMounts, gotAgents := togetherRunCommonGate(t, al, provider, gate,
		"common-mounts-a", "common-agents-b", "list_mounts and list_agents")
	assert.Contains(t, gotMounts, `"workspace_id":"test-harness-default"`)
	assert.Contains(t, gotMounts, `"mounts":[]`)
	assert.Contains(t, gotAgents, "agent-alpha-2486")
	assert.Contains(t, gotAgents, "Alpha Agent 2486")
}

func togetherPairCommonListTasks(t *testing.T) {
	al, _, provider, gate := togetherCommonStart(t, func(al *AgentLoop, home string) {
		ts := task.New(filepath.Join(home, "tasks"))
		for _, tk := range []*task.Task{
			{ID: "gate-task-alpha-2486", Title: "Gate Task Alpha 2486", Action: task.ActionLLM, Status: task.StatusNext, WorkspaceID: testHarnessWorkspaceMembershipID, AgentID: "mia"},
			{ID: "gate-task-beta-2486", Title: "Gate Task Beta 2486", Action: task.ActionLLM, Status: task.StatusDone, WorkspaceID: testHarnessWorkspaceMembershipID, AgentID: "mia"},
		} {
			require.NoError(t, ts.CreateByAgent(tk, "mia"), "SETUP: create task %s", tk.ID)
		}
		al.RegisterTool(tools.NewTaskListTool(ts))
	}, []string{"list_tasks"},
		autoToolCall("common-tasks-a", "list_tasks", `{"role":"assignee","status":"next"}`),
		autoToolCall("common-tasks-b", "list_tasks", `{"role":"assignee","status":"done"}`),
	)

	gotA, gotB := togetherRunCommonGate(t, al, provider, gate, "common-tasks-a", "common-tasks-b", "list_tasks")
	assert.Contains(t, gotA, "gate-task-alpha-2486")
	assert.Contains(t, gotA, "Gate Task Alpha 2486")
	assert.NotContains(t, gotA, "gate-task-beta-2486")
	assert.NotContains(t, gotA, "Gate Task Beta 2486")
	assert.Contains(t, gotB, "gate-task-beta-2486")
	assert.Contains(t, gotB, "Gate Task Beta 2486")
	assert.NotContains(t, gotB, "gate-task-alpha-2486")
	assert.NotContains(t, gotB, "Gate Task Alpha 2486")
}

func togetherPairCommonGetPlan(t *testing.T) {
	al, _, provider, gate := togetherCommonStart(t, func(al *AgentLoop, home string) {
		ps := plan.New(filepath.Join(home, "plans"))
		ts := task.New(filepath.Join(home, "tasks"))
		for _, p := range []*plan.Plan{
			{ID: "gate-plan-alpha-2486", Title: "Gate Plan Alpha 2486", Objective: "alpha objective", WorkspaceID: testHarnessWorkspaceMembershipID, OwnerAgentID: "mia", CreatedByKind: plan.CreatedByKindAgent},
			{ID: "gate-plan-beta-2486", Title: "Gate Plan Beta 2486", Objective: "beta objective", WorkspaceID: testHarnessWorkspaceMembershipID, OwnerAgentID: "mia", CreatedByKind: plan.CreatedByKindAgent},
		} {
			require.NoError(t, ps.Create(p), "SETUP: create plan %s", p.ID)
		}
		al.RegisterTool(tools.NewPlanGetTool(ps, ts))
	}, []string{"get_plan"},
		autoToolCall("common-plan-a", "get_plan", `{"plan_id":"gate-plan-alpha-2486","fields":["title"]}`),
		autoToolCall("common-plan-b", "get_plan", `{"plan_id":"gate-plan-beta-2486","fields":["title"]}`),
	)

	gotA, gotB := togetherRunCommonGate(t, al, provider, gate, "common-plan-a", "common-plan-b", "get_plan")
	assert.Contains(t, gotA, "Gate Plan Alpha 2486")
	assert.NotContains(t, gotA, "Gate Plan Beta 2486")
	assert.Contains(t, gotB, "Gate Plan Beta 2486")
	assert.NotContains(t, gotB, "Gate Plan Alpha 2486")
}

func togetherPairCommonListWorkspaces(t *testing.T) {
	al, _, provider, gate := togetherCommonStart(t, func(al *AgentLoop, home string) {
		now := time.Now().UTC().Format(time.RFC3339)
		for _, w := range []workspace.Workspace{
			{ID: "pair-ws-alpha-2486", Name: "Pairs Alpha Workspace 2486", Status: "active", CoreTeam: []string{"mia"}, CreatedAt: now, UpdatedAt: now},
			{ID: "pair-ws-beta-2486", Name: "Pairs Beta Workspace 2486", Status: "archived", CoreTeam: []string{"mia"}, CreatedAt: now, UpdatedAt: now},
		} {
			require.NoError(t, workspace.SaveRecord(home, w), "SETUP: save workspace %s", w.ID)
		}
		al.RegisterTool(systools.NewWorkspaceListTool(&systools.Deps{Home: home}))
	}, []string{"list_workspaces"},
		autoToolCall("common-wslist-a", "list_workspaces", `{"status":"active"}`),
		autoToolCall("common-wslist-b", "list_workspaces", `{"status":"archived"}`),
	)

	gotA, gotB := togetherRunCommonGate(t, al, provider, gate, "common-wslist-a", "common-wslist-b", "list_workspaces")
	assert.Contains(t, gotA, "Pairs Alpha Workspace 2486")
	assert.NotContains(t, gotA, "Pairs Beta Workspace 2486")
	assert.Contains(t, gotB, "Pairs Beta Workspace 2486")
	assert.NotContains(t, gotB, "Pairs Alpha Workspace 2486")
}

func togetherPairCommonGetWorkspace(t *testing.T) {
	al, _, provider, gate := togetherCommonStart(t, func(al *AgentLoop, home string) {
		now := time.Now().UTC().Format(time.RFC3339)
		for _, w := range []workspace.Workspace{
			{ID: "pair-ws-alpha-2486", Name: "Pairs Alpha Workspace 2486", Status: "active", CoreTeam: []string{"mia"}, CreatedAt: now, UpdatedAt: now},
			{ID: "pair-ws-beta-2486", Name: "Pairs Beta Workspace 2486", Status: "active", CoreTeam: []string{"mia"}, CreatedAt: now, UpdatedAt: now},
		} {
			require.NoError(t, workspace.SaveRecord(home, w), "SETUP: save workspace %s", w.ID)
		}
		al.RegisterTool(systools.NewWorkspaceGetTool(&systools.Deps{Home: home}))
	}, []string{"get_workspace"},
		autoToolCall("common-wsget-a", "get_workspace", `{"id":"pair-ws-alpha-2486"}`),
		autoToolCall("common-wsget-b", "get_workspace", `{"id":"pair-ws-beta-2486"}`),
	)

	gotA, gotB := togetherRunCommonGate(t, al, provider, gate, "common-wsget-a", "common-wsget-b", "get_workspace")
	assert.Contains(t, gotA, "pair-ws-alpha-2486")
	assert.Contains(t, gotA, "Pairs Alpha Workspace 2486")
	assert.NotContains(t, gotA, "pair-ws-beta-2486")
	assert.NotContains(t, gotA, "Pairs Beta Workspace 2486")
	assert.Contains(t, gotB, "pair-ws-beta-2486")
	assert.Contains(t, gotB, "Pairs Beta Workspace 2486")
	assert.NotContains(t, gotB, "pair-ws-alpha-2486")
	assert.NotContains(t, gotB, "Pairs Alpha Workspace 2486")
}

func togetherPairCommonKnowledgeFind(t *testing.T) {
	al, _, provider, gate := togetherCommonStart(t, func(al *AgentLoop, home string) {
		togetherKnowledgeBase(t, home)
		editTool := knowledge.NewEditTool(knowledge.AuthoringDeps{
			Home:  home,
			Audit: knowledge.NewAuthorAuditLogger(nil),
			Now:   time.Now,
		})
		seedCtx := tools.WithWorkspaceID(tools.WithAgentID(context.Background(), "mia"), testHarnessWorkspaceMembershipID)
		for _, n := range []struct{ path, title, body string }{
			{"notes/gate-find-alpha-2486.md", "Gate Find Alpha 2486", "togethergatefindalpha2486 alpha gate note"},
			{"notes/gate-find-beta-2486.md", "Gate Find Beta 2486", "togethergatefindbeta2486 beta gate note"},
		} {
			res := editTool.Execute(seedCtx, map[string]any{
				"op": "create", "collection": "TogetherKB", "path": n.path,
				"title": n.title, "body": n.body,
			})
			require.False(t, res.IsError, "SETUP: seed note %s: %s", n.path, res.ForLLM)
		}
		al.RegisterTool(vaultprops.NewFindTool(home))
	}, []string{"knowledge_find"},
		autoToolCall("common-find-a", "knowledge_find", `{"words":"togethergatefindalpha2486"}`),
		autoToolCall("common-find-b", "knowledge_find", `{"words":"togethergatefindbeta2486"}`),
	)

	gotA, gotB := togetherRunCommonGate(t, al, provider, gate, "common-find-a", "common-find-b", "knowledge_find")
	assert.Contains(t, gotA, "notes/gate-find-alpha-2486.md")
	assert.NotContains(t, gotA, "notes/gate-find-beta-2486.md")
	assert.Contains(t, gotB, "notes/gate-find-beta-2486.md")
	assert.NotContains(t, gotB, "notes/gate-find-alpha-2486.md")
}

func togetherPairCommonKnowledgeRead(t *testing.T) {
	var col *knowledge.Collection
	al, _, provider, gate := togetherCommonStart(t, func(al *AgentLoop, home string) {
		var err error
		col, err = knowledge.CreateInWorkspace(home, testHarnessWorkspaceMembershipID, "together-read-kb",
			knowledge.Marker{DisplayName: "TogetherReadKB"})
		require.NoError(t, err, "SETUP: create the test knowledge base")
		require.NoError(t, os.MkdirAll(filepath.Join(col.Root(), "notes"), 0o700), "SETUP: create the notes folder")
		require.NoError(t, os.WriteFile(filepath.Join(col.Root(), "notes", "read-alpha-2486.md"),
			[]byte("# Read Alpha\n\nKNOWLEDGE-READ-ALPHA-2486\n"), 0o600), "SETUP: write the alpha note")
		require.NoError(t, os.WriteFile(filepath.Join(col.Root(), "notes", "read-beta-2486.md"),
			[]byte("# Read Beta\n\nKNOWLEDGE-READ-BETA-2486\n"), 0o600), "SETUP: write the beta note")
		al.RegisterTool(knowledge.NewReadTool(knowledge.ToolDeps{Home: home}))
	}, []string{"knowledge_read"},
		autoToolCall("common-kread-a", "knowledge_read", `{"collection":"TogetherReadKB","path":"notes/read-alpha-2486.md"}`),
		autoToolCall("common-kread-b", "knowledge_read", `{"collection":"TogetherReadKB","path":"notes/read-beta-2486.md"}`),
	)

	gotA, gotB := togetherRunCommonGate(t, al, provider, gate, "common-kread-a", "common-kread-b", "knowledge_read")
	assert.Contains(t, gotA, "notes/read-alpha-2486.md — version")
	assert.Contains(t, gotA, "KNOWLEDGE-READ-ALPHA-2486")
	assert.NotContains(t, gotA, "notes/read-beta-2486.md")
	assert.NotContains(t, gotA, "KNOWLEDGE-READ-BETA-2486")
	assert.Contains(t, gotB, "notes/read-beta-2486.md — version")
	assert.Contains(t, gotB, "KNOWLEDGE-READ-BETA-2486")
	assert.NotContains(t, gotB, "notes/read-alpha-2486.md")
	assert.NotContains(t, gotB, "KNOWLEDGE-READ-ALPHA-2486")
}

func togetherPairCommonWriteFile(t *testing.T) {
	al, _, provider, gate := togetherCommonStart(t, nil, []string{"write_file"},
		autoToolCall("common-write-a", "write_file", `{"path":"pair-write-alpha-2486.txt","content":"WRITE-ALPHA-2486\n","overwrite":true}`),
		autoToolCall("common-write-b", "write_file", `{"path":"pair-write-beta-2486.txt","content":"WRITE-BETA-2486\n","overwrite":true}`),
	)
	dir := togetherTurnWorkDir(t)

	gotA, gotB := togetherRunCommonGate(t, al, provider, gate, "common-write-a", "common-write-b", "write_file")
	assert.Contains(t, gotA, "File written: pair-write-alpha-2486.txt")
	assert.NotContains(t, gotA, "pair-write-beta-2486.txt")
	assert.Contains(t, gotB, "File written: pair-write-beta-2486.txt")
	assert.NotContains(t, gotB, "pair-write-alpha-2486.txt")
	alpha, err := os.ReadFile(filepath.Join(dir, "pair-write-alpha-2486.txt"))
	require.NoError(t, err, "read the alpha written file")
	assert.Equal(t, "WRITE-ALPHA-2486\n", string(alpha))
	beta, err := os.ReadFile(filepath.Join(dir, "pair-write-beta-2486.txt"))
	require.NoError(t, err, "read the beta written file")
	assert.Equal(t, "WRITE-BETA-2486\n", string(beta))
}

func togetherPairCommonEditFile(t *testing.T) {
	al, _, provider, gate := togetherCommonStart(t, nil, []string{"edit_file"},
		autoToolCall("common-edit-a", "edit_file", `{"path":"pair-edit-alpha-2486.txt","old_text":"alpha-old-2486","new_text":"alpha-new-2486"}`),
		autoToolCall("common-edit-b", "edit_file", `{"path":"pair-edit-beta-2486.txt","old_text":"beta-old-2486","new_text":"beta-new-2486"}`),
	)
	dir := togetherTurnWorkDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pair-edit-alpha-2486.txt"),
		[]byte("alpha-old-2486\n"), 0o600), "SETUP: write the alpha edit file")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pair-edit-beta-2486.txt"),
		[]byte("beta-old-2486\n"), 0o600), "SETUP: write the beta edit file")

	gotA, gotB := togetherRunCommonGate(t, al, provider, gate, "common-edit-a", "common-edit-b", "edit_file")
	assert.Contains(t, gotA, "File edited: pair-edit-alpha-2486.txt")
	assert.NotContains(t, gotA, "pair-edit-beta-2486.txt")
	assert.Contains(t, gotB, "File edited: pair-edit-beta-2486.txt")
	assert.NotContains(t, gotB, "pair-edit-alpha-2486.txt")
	alpha, err := os.ReadFile(filepath.Join(dir, "pair-edit-alpha-2486.txt"))
	require.NoError(t, err, "read the alpha edited file")
	assert.Equal(t, "alpha-new-2486\n", string(alpha))
	beta, err := os.ReadFile(filepath.Join(dir, "pair-edit-beta-2486.txt"))
	require.NoError(t, err, "read the beta edited file")
	assert.Equal(t, "beta-new-2486\n", string(beta))
}

func togetherPairCommonAppendFile(t *testing.T) {
	al, _, provider, gate := togetherCommonStart(t, nil, []string{"append_file"},
		autoToolCall("common-append-a", "append_file", `{"path":"pair-append-alpha-2486.txt","content":"alpha-tail-2486\n"}`),
		autoToolCall("common-append-b", "append_file", `{"path":"pair-append-beta-2486.txt","content":"beta-tail-2486\n"}`),
	)
	dir := togetherTurnWorkDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pair-append-alpha-2486.txt"),
		[]byte("base-alpha-2486\n"), 0o600), "SETUP: write the alpha append file")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pair-append-beta-2486.txt"),
		[]byte("base-beta-2486\n"), 0o600), "SETUP: write the beta append file")

	gotA, gotB := togetherRunCommonGate(t, al, provider, gate, "common-append-a", "common-append-b", "append_file")
	assert.Contains(t, gotA, "Appended to pair-append-alpha-2486.txt")
	assert.NotContains(t, gotA, "pair-append-beta-2486.txt")
	assert.Contains(t, gotB, "Appended to pair-append-beta-2486.txt")
	assert.NotContains(t, gotB, "pair-append-alpha-2486.txt")
	alpha, err := os.ReadFile(filepath.Join(dir, "pair-append-alpha-2486.txt"))
	require.NoError(t, err, "read the alpha appended file")
	assert.Equal(t, "base-alpha-2486\nalpha-tail-2486\n", string(alpha))
	beta, err := os.ReadFile(filepath.Join(dir, "pair-append-beta-2486.txt"))
	require.NoError(t, err, "read the beta appended file")
	assert.Equal(t, "base-beta-2486\nbeta-tail-2486\n", string(beta))
}

func togetherPairCommonGetGoalTask(t *testing.T) {
	al, _, provider, gate := togetherCommonStart(t, func(al *AgentLoop, home string) {
		ts := task.New(filepath.Join(home, "tasks"))
		for _, tk := range []*task.Task{
			{ID: "gate-goal-task-alpha-2486", Title: "Gate Goal Task Alpha 2486", Action: task.ActionLLM, Status: task.StatusNext, WorkspaceID: testHarnessWorkspaceMembershipID, AgentID: "mia"},
			{ID: "gate-goal-task-beta-2486", Title: "Gate Goal Task Beta 2486", Action: task.ActionLLM, Status: task.StatusNext, WorkspaceID: testHarnessWorkspaceMembershipID, AgentID: "mia"},
		} {
			require.NoError(t, ts.CreateByAgent(tk, "mia"), "SETUP: create task %s", tk.ID)
		}
		al.RegisterTool(tools.NewGoalGetTool(ts))
	}, []string{"get_goal"},
		autoToolCall("common-goal-a", "get_goal", `{"task_id":"gate-goal-task-alpha-2486","fields":["prompt"]}`),
		autoToolCall("common-goal-b", "get_goal", `{"task_id":"gate-goal-task-beta-2486","fields":["prompt"]}`),
	)

	gotA, gotB := togetherRunCommonGate(t, al, provider, gate, "common-goal-a", "common-goal-b", "get_goal")
	assert.Contains(t, gotA, "gate-goal-task-alpha-2486")
	assert.Contains(t, gotA, "has no goal.")
	assert.NotContains(t, gotA, "gate-goal-task-beta-2486")
	assert.Contains(t, gotB, "gate-goal-task-beta-2486")
	assert.Contains(t, gotB, "has no goal.")
	assert.NotContains(t, gotB, "gate-goal-task-alpha-2486")
}

// ---------------------------------------------------------------------------
// Cold properties index: two knowledge_find calls in one answer
// ---------------------------------------------------------------------------

func togetherPairColdIndexKnowledgeFind(t *testing.T) {
	const (
		gateCall  = "cold-gate-2486"
		callAlpha = "cold-find-alpha-2486"
		callBeta  = "cold-find-beta-2486"
		callAgain = "cold-find-alpha-again-2486"
	)
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{
			autoToolCall(gateCall, "together_common_gate", `{}`),
			autoToolCall(callAlpha, "knowledge_find", `{"words":"togethercoldalpha2486"}`),
			autoToolCall(callBeta, "knowledge_find", `{"words":"togethercoldbeta2486"}`),
		}).
		WithToolCalls([]providers.ToolCall{
			autoToolCall(callAgain, "knowledge_find", `{"words":"togethercoldalpha2486"}`),
		}).
		WithText("done-together-2486")
	al, home := togetherHomeLoop(t, provider)
	gate := newTogetherGate(togetherCommonGatePath)
	t.Cleanup(gate.releaseAll)
	al.RegisterTool(&togetherCommonGateTool{gate: gate})

	col, err := knowledge.CreateInWorkspace(home, testHarnessWorkspaceMembershipID, "together-cold-kb",
		knowledge.Marker{DisplayName: "TogetherColdKB"})
	require.NoError(t, err, "SETUP: create the cold-index knowledge base")
	require.NoError(t, os.MkdirAll(filepath.Join(col.Root(), "notes"), 0o700), "SETUP: create the notes folder")
	require.NoError(t, os.WriteFile(filepath.Join(col.Root(), "notes", "cold-alpha-2486.md"),
		[]byte("# Cold Alpha 2486\n\ntogethercoldalpha2486 alpha cold body\n"), 0o600), "SETUP: write alpha note")
	require.NoError(t, os.WriteFile(filepath.Join(col.Root(), "notes", "cold-beta-2486.md"),
		[]byte("# Cold Beta 2486\n\ntogethercoldbeta2486 beta cold body\n"), 0o600), "SETUP: write beta note")

	ix, err := knowledge.OpenIndex(home, col.Root())
	require.NoError(t, err, "SETUP: open the text index")
	_, err = knowledge.SyncTracked(context.Background(), ix, knowledge.SharedProgressTracker(col.Root()), knowledge.SyncOptions{})
	require.NoError(t, err, "SETUP: build the text index")
	require.NoError(t, ix.Close(), "SETUP: close the text index")

	propsPath, err := knowledge.PropertiesIndexPath(home, col.Root())
	require.NoError(t, err, "SETUP: resolve the properties index path")
	_, statErr := os.Stat(propsPath)
	require.True(t, errors.Is(statErr, os.ErrNotExist),
		"SETUP: the properties index must not exist yet, stat error: %v", statErr)

	al.RegisterTool(vaultprops.NewFindTool(home))
	allowToolsForAllAgents(t, al, "together_common_gate", "knowledge_find")

	events := newTogetherEventLog(t, al, nil)
	turn := startTogetherTurnInWorkspace(t, al, nil)
	togetherWaitOverlap(t, gate, []string{togetherCommonGatePath}, "cold-index knowledge_find common gate")
	gate.releaseOne(togetherCommonGatePath)
	togetherWaitTurnFinished(t, turn, "cold-index knowledge_find")

	gotA := toolResultText(t, provider, callAlpha)
	gotB := toolResultText(t, provider, callBeta)
	gotAgain := toolResultText(t, provider, callAgain)
	snap := events.snapshot()
	for _, id := range []string{gateCall, callAlpha, callBeta, callAgain} {
		togetherRequireEnd(t, snap, id, false)
	}
	for _, got := range []string{gotA, gotAgain} {
		assert.Contains(t, got, "COMPLETE: yes", "the cold-index alpha search must return a complete answer; got: %s", got)
		assert.Contains(t, got, "notes/cold-alpha-2486.md", "the search must return its own note; got: %s", got)
		assert.NotContains(t, got, "notes/cold-beta-2486.md", "the search must not return its sibling's note; got: %s", got)
		assert.NotContains(t, got, "REFUSED", "the search must not be refused; got: %s", got)
	}
	assert.Contains(t, gotB, "COMPLETE: yes", "the cold-index beta search must return a complete answer; got: %s", gotB)
	assert.Contains(t, gotB, "notes/cold-beta-2486.md", "the search must return its own note; got: %s", gotB)
	assert.NotContains(t, gotB, "notes/cold-alpha-2486.md", "the search must not return its sibling's note; got: %s", gotB)
	assert.NotContains(t, gotB, "REFUSED", "the search must not be refused; got: %s", gotB)
	_, err = os.Stat(propsPath)
	require.NoError(t, err, "the properties index must exist after the cold-index searches")
}

// ---------------------------------------------------------------------------
// Same-target guards
// ---------------------------------------------------------------------------

func togetherPairCommonWriteFileOverwriteOff(t *testing.T) {
	al, _, provider := togetherPlainStart(t, func(*AgentLoop, string) []providers.ToolCall {
		return []providers.ToolCall{
			autoToolCall("ow-off-a", "write_file", `{"path":"pair-overwrite-off-2486.txt","content":"alpha-first-2486\n","overwrite":false}`),
			autoToolCall("ow-off-b", "write_file", `{"path":"pair-overwrite-off-2486.txt","content":"beta-second-2486\n","overwrite":false}`),
		}
	}, []string{"write_file"})
	dir := togetherTurnWorkDir(t)

	events := togetherRunPlainTurn(t, al, "write_file overwrite off on one new path")
	assert.Equal(t, 1, togetherToolResultCount(t, provider, "ow-off-a"))
	assert.Equal(t, 1, togetherToolResultCount(t, provider, "ow-off-b"))
	gotA := toolResultText(t, provider, "ow-off-a")
	gotB := toolResultText(t, provider, "ow-off-b")
	assert.Contains(t, gotA, "File written: pair-overwrite-off-2486.txt",
		"the first call in reply order must write the new file; got: %s", gotA)
	assert.Contains(t, gotB, "file: pair-overwrite-off-2486.txt already exists. Set overwrite=true to replace.",
		"the second call on the same new path without overwrite must be refused; got: %s", gotB)
	togetherRequireEnd(t, events, "ow-off-a", false)
	togetherRequireEnd(t, events, "ow-off-b", true)
	assertTogetherSerialEvents(t, events, []string{"ow-off-a", "ow-off-b"})
	got, err := os.ReadFile(filepath.Join(dir, "pair-overwrite-off-2486.txt"))
	require.NoError(t, err, "read the overwrite-off file")
	assert.Equal(t, "alpha-first-2486\n", string(got), "exactly one call succeeds and the first writer's bytes stay on disk")
}

func togetherPairCommonWriteFileOverwriteOn(t *testing.T) {
	al, _, provider := togetherPlainStart(t, func(*AgentLoop, string) []providers.ToolCall {
		return []providers.ToolCall{
			autoToolCall("ow-on-a", "write_file", `{"path":"pair-overwrite-on-2486.txt","content":"alpha-first-2486\n","overwrite":true}`),
			autoToolCall("ow-on-b", "write_file", `{"path":"pair-overwrite-on-2486.txt","content":"beta-second-2486\n","overwrite":true}`),
		}
	}, []string{"write_file"})
	dir := togetherTurnWorkDir(t)

	events := togetherRunPlainTurn(t, al, "write_file overwrite true on one path")
	gotA := toolResultText(t, provider, "ow-on-a")
	gotB := toolResultText(t, provider, "ow-on-b")
	assert.Contains(t, gotA, "File written: pair-overwrite-on-2486.txt")
	assert.Contains(t, gotB, "File written: pair-overwrite-on-2486.txt")
	togetherRequireEnd(t, events, "ow-on-a", false)
	togetherRequireEnd(t, events, "ow-on-b", false)
	assertTogetherSerialEvents(t, events, []string{"ow-on-a", "ow-on-b"})
	got, err := os.ReadFile(filepath.Join(dir, "pair-overwrite-on-2486.txt"))
	require.NoError(t, err, "read the overwrite-on file")
	assert.Equal(t, "beta-second-2486\n", string(got), "same-path writes run in reply order, so the later write wins")
}

func togetherPairCommonEditFileSameTarget(t *testing.T) {
	al, _, provider := togetherPlainStart(t, func(*AgentLoop, string) []providers.ToolCall {
		dir := togetherTurnWorkDir(t)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "pair-same-edit-2486.txt"),
			[]byte("alpha-start-2486\nbeta-start-2486\n"), 0o600), "SETUP: write the same-target edit file")
		return []providers.ToolCall{
			autoToolCall("same-edit-a", "edit_file", `{"path":"pair-same-edit-2486.txt","old_text":"alpha-start-2486","new_text":"ALPHA-DONE-2486"}`),
			autoToolCall("same-edit-b", "edit_file", `{"path":"pair-same-edit-2486.txt","old_text":"beta-start-2486","new_text":"BETA-DONE-2486"}`),
		}
	}, []string{"edit_file"})
	dir := togetherTurnWorkDir(t)

	events := togetherRunPlainTurn(t, al, "edit_file on one target")
	gotA := toolResultText(t, provider, "same-edit-a")
	gotB := toolResultText(t, provider, "same-edit-b")
	assert.Contains(t, gotA, "File edited: pair-same-edit-2486.txt")
	assert.Contains(t, gotB, "File edited: pair-same-edit-2486.txt")
	togetherRequireEnd(t, events, "same-edit-a", false)
	togetherRequireEnd(t, events, "same-edit-b", false)
	assertTogetherSerialEvents(t, events, []string{"same-edit-a", "same-edit-b"})
	got, err := os.ReadFile(filepath.Join(dir, "pair-same-edit-2486.txt"))
	require.NoError(t, err, "read the same-target edited file")
	assert.Equal(t, "ALPHA-DONE-2486\nBETA-DONE-2486\n", string(got),
		"both same-target edits must survive in reply order")
}

func togetherPairCommonAppendFileSameTarget(t *testing.T) {
	al, _, provider := togetherPlainStart(t, func(*AgentLoop, string) []providers.ToolCall {
		dir := togetherTurnWorkDir(t)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "pair-same-append-2486.txt"),
			[]byte("base-2486\n"), 0o600), "SETUP: write the same-target append file")
		return []providers.ToolCall{
			autoToolCall("same-append-a", "append_file", `{"path":"pair-same-append-2486.txt","content":"one-2486\n"}`),
			autoToolCall("same-append-b", "append_file", `{"path":"pair-same-append-2486.txt","content":"two-2486\n"}`),
		}
	}, []string{"append_file"})
	dir := togetherTurnWorkDir(t)

	events := togetherRunPlainTurn(t, al, "append_file on one target")
	gotA := toolResultText(t, provider, "same-append-a")
	gotB := toolResultText(t, provider, "same-append-b")
	assert.Contains(t, gotA, "Appended to pair-same-append-2486.txt")
	assert.Contains(t, gotB, "Appended to pair-same-append-2486.txt")
	togetherRequireEnd(t, events, "same-append-a", false)
	togetherRequireEnd(t, events, "same-append-b", false)
	assertTogetherSerialEvents(t, events, []string{"same-append-a", "same-append-b"})
	got, err := os.ReadFile(filepath.Join(dir, "pair-same-append-2486.txt"))
	require.NoError(t, err, "read the same-target appended file")
	assert.Equal(t, "base-2486\none-2486\ntwo-2486\n", string(got),
		"both same-target appends must survive in reply order")
}

func togetherPairCommonKnowledgeEditSameAppend(t *testing.T) {
	const (
		collection = "TogetherKB"
		notePath   = "notes/same-append-2486.md"
	)
	var col *knowledge.Collection
	al, _, provider := togetherPlainStart(t, func(_ *AgentLoop, home string) []providers.ToolCall {
		var err error
		col, err = knowledge.CreateInWorkspace(home, testHarnessWorkspaceMembershipID, "together-kb",
			knowledge.Marker{DisplayName: collection})
		require.NoError(t, err, "SETUP: create the test knowledge base")
		version := togetherSeedNote(t, col, notePath, "Same Append 2486", "# Same Append 2486\n\nstart-2486\n")
		return []providers.ToolCall{
			autoToolCall("same-kappend-a", "knowledge_edit", fmt.Sprintf(
				`{"op":"append_section","collection":%q,"path":%q,"expect_version":%q,"heading":"Alpha Same Section 2486","body":"alpha-added-2486"}`,
				collection, notePath, version)),
			autoToolCall("same-kappend-b", "knowledge_edit", fmt.Sprintf(
				`{"op":"append_section","collection":%q,"path":%q,"expect_version":%q,"heading":"Beta Same Section 2486","body":"beta-added-2486"}`,
				collection, notePath, version)),
		}
	}, []string{"knowledge_edit"})

	events := togetherRunPlainTurn(t, al, "knowledge_edit append_section on one note")
	gotA := toolResultText(t, provider, "same-kappend-a")
	gotB := toolResultText(t, provider, "same-kappend-b")
	assert.Contains(t, gotA, `APPEND_SECTION "Alpha Same Section 2486"`,
		"the first note edit must apply; got: %s", gotA)
	assert.Contains(t, gotB, "changed since you read it",
		"the second edit on the same note with the stale version must be refused; got: %s", gotB)
	assert.NotContains(t, gotB, "APPEND_SECTION",
		"the refused second edit must not report an applied section; got: %s", gotB)
	togetherRequireEnd(t, events, "same-kappend-a", false)
	togetherRequireEnd(t, events, "same-kappend-b", true)
	assertTogetherSerialEvents(t, events, []string{"same-kappend-a", "same-kappend-b"})
	disk, err := os.ReadFile(filepath.Join(col.Root(), "notes", "same-append-2486.md"))
	require.NoError(t, err, "read the same-append note")
	assert.Contains(t, string(disk), "alpha-added-2486")
	assert.NotContains(t, string(disk), "beta-added-2486",
		"the refused second edit must not change the note")
}

func togetherPairCommonKnowledgeEditSameReplace(t *testing.T) {
	const (
		collection = "TogetherKB"
		notePath   = "notes/same-replace-2486.md"
	)
	var col *knowledge.Collection
	al, _, provider := togetherPlainStart(t, func(_ *AgentLoop, home string) []providers.ToolCall {
		var err error
		col, err = knowledge.CreateInWorkspace(home, testHarnessWorkspaceMembershipID, "together-kb",
			knowledge.Marker{DisplayName: collection})
		require.NoError(t, err, "SETUP: create the test knowledge base")
		version := togetherSeedNote(t, col, notePath, "Same Replace 2486", "# Same Replace 2486\n\nsame-old-2486\n")
		return []providers.ToolCall{
			autoToolCall("same-kreplace-a", "knowledge_edit", fmt.Sprintf(
				`{"op":"replace_body","collection":%q,"path":%q,"expect_version":%q,"anchor":"same-old-2486","body":"alpha-replaced-2486"}`,
				collection, notePath, version)),
			autoToolCall("same-kreplace-b", "knowledge_edit", fmt.Sprintf(
				`{"op":"replace_body","collection":%q,"path":%q,"expect_version":%q,"anchor":"same-old-2486","body":"beta-replaced-2486"}`,
				collection, notePath, version)),
		}
	}, []string{"knowledge_edit"})

	events := togetherRunPlainTurn(t, al, "knowledge_edit replace_body on one note")
	gotA := toolResultText(t, provider, "same-kreplace-a")
	gotB := toolResultText(t, provider, "same-kreplace-b")
	assert.Contains(t, gotA, "REPLACE_BODY (changed)", "the first replace must apply; got: %s", gotA)
	assert.Contains(t, gotB, "changed since you read it",
		"the second replace on the same note with the stale version must be refused; got: %s", gotB)
	assert.NotContains(t, gotB, "REPLACE_BODY", "the refused second replace must not report an applied change; got: %s", gotB)
	togetherRequireEnd(t, events, "same-kreplace-a", false)
	togetherRequireEnd(t, events, "same-kreplace-b", true)
	assertTogetherSerialEvents(t, events, []string{"same-kreplace-a", "same-kreplace-b"})
	disk, err := os.ReadFile(filepath.Join(col.Root(), "notes", "same-replace-2486.md"))
	require.NoError(t, err, "read the same-replace note")
	assert.Contains(t, string(disk), "alpha-replaced-2486")
	assert.NotContains(t, string(disk), "same-old-2486")
	assert.NotContains(t, string(disk), "beta-replaced-2486",
		"the refused second replace must not change the note")
}

func togetherPairCommonKnowledgeEditCreateOrder(t *testing.T) {
	const collection = "TogetherKB"
	var col *knowledge.Collection
	al, _, provider := togetherPlainStart(t, func(_ *AgentLoop, home string) []providers.ToolCall {
		var err error
		col, err = knowledge.CreateInWorkspace(home, testHarnessWorkspaceMembershipID, "together-kb",
			knowledge.Marker{DisplayName: collection})
		require.NoError(t, err, "SETUP: create the test knowledge base")
		return []providers.ToolCall{
			autoToolCall("same-kcreate-a", "knowledge_edit", fmt.Sprintf(
				`{"op":"create","collection":%q,"path":"notes/order-create-alpha-2486.md","title":"Order Create Alpha 2486","body":"order-create-alpha-2486"}`,
				collection)),
			autoToolCall("same-kcreate-b", "knowledge_edit", fmt.Sprintf(
				`{"op":"create","collection":%q,"path":"notes/order-create-beta-2486.md","title":"Order Create Beta 2486","body":"order-create-beta-2486"}`,
				collection)),
		}
	}, []string{"knowledge_edit"})

	events := togetherRunPlainTurn(t, al, "knowledge_edit create pair")
	gotA := toolResultText(t, provider, "same-kcreate-a")
	gotB := toolResultText(t, provider, "same-kcreate-b")
	assert.Contains(t, gotA, "notes/order-create-alpha-2486.md — version")
	assert.Contains(t, gotA, "CREATED")
	assert.Contains(t, gotB, "notes/order-create-beta-2486.md — version")
	assert.Contains(t, gotB, "CREATED")
	togetherRequireEnd(t, events, "same-kcreate-a", false)
	togetherRequireEnd(t, events, "same-kcreate-b", false)
	assertTogetherSerialEvents(t, events, []string{"same-kcreate-a", "same-kcreate-b"})
	alpha, err := os.ReadFile(filepath.Join(col.Root(), "notes", "order-create-alpha-2486.md"))
	require.NoError(t, err, "read the created alpha note")
	assert.True(t, strings.Contains(string(alpha), "order-create-alpha-2486"))
	beta, err := os.ReadFile(filepath.Join(col.Root(), "notes", "order-create-beta-2486.md"))
	require.NoError(t, err, "read the created beta note")
	assert.Contains(t, string(beta), "order-create-beta-2486")
}
