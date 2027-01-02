// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// mcpishTool stands in for an MCP-server tool: a name outside the static
// catalog (so no fresh-install level makes it Full), with a realistically-sized
// schema and description. Real MCP tools are registered through
// ToolRegistry.Register exactly like these (pkg/agent/loop_mcp.go), which is
// why they land in ToProviderDefs.
type mcpishTool struct {
	tools.BaseTool
	n string
}

func (m *mcpishTool) Name() string { return m.n }
func (m *mcpishTool) Description() string {
	return "Query the remote service for records matching a filter expression, " +
		"returning a paginated result set with cursors, totals and per-row metadata."
}

func (m *mcpishTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"filter": map[string]any{"type": "string", "description": "Filter expression to apply."},
			"limit":  map[string]any{"type": "integer", "description": "Maximum rows to return."},
			"cursor": map[string]any{"type": "string", "description": "Opaque pagination cursor."},
			"fields": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		},
		"required": []string{"filter"},
	}
}
func (m *mcpishTool) Scope() tools.ToolScope { return tools.ScopeGeneral }
func (m *mcpishTool) Execute(_ context.Context, _ map[string]any) *tools.ToolResult {
	return &tools.ToolResult{ForLLM: "ok"}
}

// newBudgetTestLoop builds a minimal AgentLoop holding a config whose stored
// tool levels are the given map, so sentToolSurfaceTokens takes its real path.
// A nil map stores nothing: the fresh-install starting levels apply (Dataset
// D7 row 18), under which a name outside the catalog is Hidden.
func newBudgetTestLoop(t *testing.T, levels map[string]string) *AgentLoop {
	t.Helper()
	cfg := &config.Config{}
	cfg.Sandbox.ToolVisibility = levels
	al := &AgentLoop{loadedTools: make(map[string]map[string]bool)}
	al.cfg = cfg
	return al
}

// allowBudgetTools grants explicit "allow" policies for every tool in reg on
// both agent and loop config, because nil policy fails closed to deny (#2501).
func allowBudgetTools(al *AgentLoop, agent *AgentInstance, reg *tools.ToolRegistry) {
	all := reg.GetAll()
	policies := make(map[string]config.ToolPolicy, len(all))
	global := make(map[string]string, len(all))
	for _, tool := range all {
		name := tool.Name()
		policies[name] = config.ToolPolicyAllow
		global[name] = string(config.ToolPolicyAllow)
	}
	al.cfg.Sandbox.ToolPolicies = global
	agent.StoreToolPolicy(&tools.ToolPolicyCfg{
		Policies:       policies,
		GlobalPolicies: policies,
	})
}

func lazyToolName(i int) string { return fmt.Sprintf("mcp_remote_query_%03d", i) }

func registerLazyTools(reg *tools.ToolRegistry, n int) {
	for i := range n {
		reg.Register(&mcpishTool{n: lazyToolName(i)})
	}
}

// levelsForLazyTools stores the given level for each of the first n tools
// registerLazyTools registers.
func levelsForLazyTools(n int, level string) map[string]string {
	levels := make(map[string]string, n)
	for i := range n {
		levels[lazyToolName(i)] = level
	}
	return levels
}

// TestSentToolSurface_LazyToolsAreNotChargedAsFullSchemas is the operator's
// case: connect ~15 MCP servers (200 tools that are not sent) and the history
// budget must stay usable. Before the fix each such tool was charged a full JSON
// schema even though none of them is sent — the over-count exceeded the whole
// context window and drove the history budget negative, so the trimmer bottomed
// out on its FR-003 floor and kept only the last user message, on every turn.
//
// Under the stored levels a tool that is Hidden costs nothing at all: it has no
// definition and no line in the "More tools" block (S-38, C-1, Dataset D2 row 5).
// The fresh-install levels make every MCP server Hidden (Dataset D7 row 18).
func TestSentToolSurface_LazyToolsAreNotChargedAsFullSchemas(t *testing.T) {
	al := newBudgetTestLoop(t, nil)

	reg := tools.NewToolRegistry()
	registerLazyTools(reg, 200)
	agent := &AgentInstance{ID: "budget-agent", Tools: reg, ContextWindow: 128000}
	allowBudgetTools(al, agent, reg)

	got := al.sentToolSurfaceTokens(agent, "", "sess-1")

	// What the old code charged: a full schema for every registered tool.
	naive := estimateToolDefsTokens(reg.ToProviderDefs())

	require.Positive(t, naive, "sanity: the naive count must be non-zero")
	require.Less(t, got, naive/2,
		"200 Hidden tools are NOT sent — they cost no more than a manifest line each, not a full schema. "+
			"charged=%d naive(full-schema-for-all)=%d", got, naive)
	require.Zero(t, got,
		"a Hidden tool has no definition and no line in the More tools block (S-38, C-1), so "+
			"200 of them add nothing to the request; charged=%d", got)

	// The property that actually matters: history still has room.
	const maxTokens = 4096
	budget := agent.ContextWindow - maxTokens - (agent.ContextWindow+19)/20 - got
	require.Positive(t, budget,
		"the history budget must stay positive with 200 Hidden tools connected; "+
			"tool surface charged %d of a %d window", got, agent.ContextWindow)
	require.Greater(t, budget, 50000,
		"with 200 unsent tools the agent should still retain a usable window, got budget=%d", budget)
}

// TestSentToolSurface_ListedToolsCostALineNotASchema pins the middle level the
// old two-state test could not express: a tool stored name_only is NOT sent as a
// definition, but its name is a line in the "More tools" block, so it costs
// something (a Hidden one costs nothing) and still far less than a full schema.
func TestSentToolSurface_ListedToolsCostALineNotASchema(t *testing.T) {
	const n = 200
	reg := tools.NewToolRegistry()
	registerLazyTools(reg, n)
	agent := &AgentInstance{ID: "budget-agent", Tools: reg, ContextWindow: 128000}

	hiddenLoop := newBudgetTestLoop(t, levelsForLazyTools(n, config.VisibilityHidden))
	listedLoop := newBudgetTestLoop(t, levelsForLazyTools(n, config.VisibilityNameOnly))
	allowBudgetTools(hiddenLoop, agent, reg)
	allowBudgetTools(listedLoop, agent, reg)

	hidden := hiddenLoop.sentToolSurfaceTokens(agent, "", "sess-listed")
	listed := listedLoop.sentToolSurfaceTokens(agent, "", "sess-listed")
	naive := estimateToolDefsTokens(reg.ToProviderDefs())

	require.Zero(t, hidden, "control: 200 Hidden tools cost nothing")
	require.Positive(t, listed,
		"200 name_only tools are listed in the More tools block, one line each, so they cost something")
	require.Less(t, listed, naive/2,
		"a listed tool is not sent as a schema: charged=%d naive(full-schema-for-all)=%d", listed, naive)
}

// TestSentToolSurface_LoadedLazyToolIsChargedFully pins the other direction:
// once a tool that is not Full is actually loaded for the session it IS sent, so
// it must be charged its real schema cost. Fixing the over-count must not become
// an under-count.
func TestSentToolSurface_LoadedLazyToolIsChargedFully(t *testing.T) {
	al := newBudgetTestLoop(t, nil)

	reg := tools.NewToolRegistry()
	registerLazyTools(reg, 20)
	agent := &AgentInstance{ID: "budget-agent", Tools: reg, ContextWindow: 128000}
	allowBudgetTools(al, agent, reg)

	before := al.sentToolSurfaceTokens(agent, "", "sess-load")

	// Mark one lazy tool loaded for this session, as ToolSearch would — via
	// the real writer (markToolsLoaded) and the same composite bucket format
	// sentToolSurfaceTokens now reads (manifestBucketKey(agentID,
	// transcriptID, sessionKey)), not a hand-poked raw-sessionKey map entry.
	al.markToolsLoaded(manifestBucketKey(agent.ID, "", "sess-load"), []string{lazyToolName(0)})

	after := al.sentToolSurfaceTokens(agent, "", "sess-load")

	require.Greater(t, after, before,
		"a lazy tool that has been LOADED is sent as a full schema and must be charged for it; "+
			"before=%d after=%d", before, after)
}

// TestSentToolSurface_EveryToolFullChargesEverything: when every tool is stored
// Full (the shape an install whose old "Load tools on demand" switch was off
// converts to, Dataset D7 row 9) every tool really is sent, so the whole
// registry is the correct answer. The fix must not quietly under-charge that
// configuration.
func TestSentToolSurface_EveryToolFullChargesEverything(t *testing.T) {
	const n = 30
	al := newBudgetTestLoop(t, levelsForLazyTools(n, config.VisibilityFull))

	reg := tools.NewToolRegistry()
	registerLazyTools(reg, n)
	agent := &AgentInstance{ID: "budget-agent", Tools: reg, ContextWindow: 128000}
	allowBudgetTools(al, agent, reg)

	got := al.sentToolSurfaceTokens(agent, "", "sess-2")
	want := estimateToolDefsTokens(reg.ToProviderDefs())

	require.Equal(t, want, got,
		"with every tool Full every tool is sent, so the full-registry count is correct")
}
