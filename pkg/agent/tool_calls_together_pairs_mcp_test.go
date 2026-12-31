package agent

// B11 (#2486): connected MCP server tool cases.
//
// Spec tool table: a connected server tool is T only for explicit
// readOnlyHint: true, otherwise O. Each request uses a child of the turn's
// call context, so cancelling one connected request does not cancel its
// sibling, and a shared connection failure (including oversize) yields one
// failure each without a hung turn. Only the server call itself (the manager)
// is replaced; the real MCPTool, policy and turn dispatch stay in place.

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	omcp "github.com/elicify-ai/omnipus/pkg/mcp"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// togetherMCPManager is a fake connected server: it holds each request at
// the gate keyed by the call's own "id" argument, or fails every request
// with failErr.
type togetherMCPManager struct {
	gate    *togetherGate
	failErr error
	calls   atomic.Int32
}

func (m *togetherMCPManager) CallTool(ctx context.Context, _, _ string, arguments map[string]any) (*mcp.CallToolResult, error) {
	id, _ := arguments["id"].(string)
	m.calls.Add(1)
	if m.failErr != nil {
		return nil, m.failErr
	}
	if m.gate != nil {
		m.gate.arrive(id)
		defer m.gate.leave(id)
		m.gate.holdContext(ctx, id)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "MCP-RESULT-" + id}}}, nil
}

func togetherMCPReadTool(manager tools.MCPManager) *tools.MCPTool {
	return tools.NewMCPTool(manager, "srv", &mcp.Tool{
		Name:        "read",
		Description: "read one item",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{"type": "string"},
			},
		},
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	})
}

// togetherAllowMCPReadForAllAgents assigns the srv/read tool to every agent
// and allows it, keeping the MCP server binding the assignment check needs.
func togetherAllowMCPReadForAllAgents(t *testing.T, al *AgentLoop) {
	t.Helper()
	for _, agentID := range al.GetRegistry().ListAgentIDs() {
		inst, ok := al.GetRegistry().GetAgent(agentID)
		if !ok {
			continue
		}
		inst.StoreToolPolicy(&tools.ToolPolicyCfg{
			GlobalPolicies: map[string]config.ToolPolicy{"mcp_srv_read": config.ToolPolicyAllow},
			MCPServers:     []config.AgentMCPServerBinding{{ID: "srv", Tools: []string{"read"}, ToolsSpecified: true}},
		})
	}
	offerToolLevels(al.GetConfig(), "mcp_srv_read")
}

func togetherPairOverlapMCP(t *testing.T) {
	gate := newTogetherGate("alpha-2486", "beta-2486")
	t.Cleanup(gate.releaseAll)
	manager := &togetherMCPManager{gate: gate}
	tool := togetherMCPReadTool(manager)
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("mcp-a", "mcp_srv_read", `{"id":"alpha-2486"}`),
		autoToolCall("mcp-b", "mcp_srv_read", `{"id":"beta-2486"}`),
	}).WithText("done-mcp")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(tool)
	togetherAllowMCPReadForAllAgents(t, al)

	togetherRunGatedPair(t, al, provider, gate, []string{"alpha-2486", "beta-2486"},
		"mcp_srv_read with explicit readOnlyHint: true",
		"mcp-a", "mcp-b",
		"MCP-RESULT-alpha-2486", "MCP-RESULT-beta-2486")
}

func togetherMCPCancelSibling(t *testing.T) {
	gate := newTogetherGate("cancel-alpha-2486", "cancel-beta-2486")
	t.Cleanup(gate.releaseAll)
	manager := &togetherMCPManager{gate: gate}
	tool := togetherMCPReadTool(manager)

	ctxA, cancelA := context.WithCancel(context.Background())
	defer cancelA()
	ctxB := context.Background()

	resACh := make(chan *tools.ToolResult, 1)
	resBCh := make(chan *tools.ToolResult, 1)
	go func() {
		resACh <- tool.Execute(ctxA, map[string]any{"id": "cancel-alpha-2486"})
	}()
	go func() {
		resBCh <- tool.Execute(ctxB, map[string]any{"id": "cancel-beta-2486"})
	}()

	entered, ok := waitTogetherPaths(gate, []string{"cancel-alpha-2486", "cancel-beta-2486"}, togetherOverlapWait)
	if !ok {
		gate.releaseAll()
		cancelA()
		t.Fatalf("expected both connected requests open at the server at the same time; what entered instead: %v", entered)
	}

	cancelA()
	var resA *tools.ToolResult
	select {
	case resA = <-resACh:
	case <-time.After(togetherSettleWait):
		gate.releaseAll()
		t.Fatalf("the cancelled connected request did not return within %s", togetherSettleWait)
	}
	require.NotNil(t, resA)
	assert.True(t, resA.IsError, "the cancelled connected request must return an error result; got: %s", resA.ForLLM)
	assert.Contains(t, resA.ForLLM, "MCP tool execution failed")
	assert.Contains(t, resA.ForLLM, "context canceled")

	select {
	case resB := <-resBCh:
		t.Fatalf("cancelling one connected request must not cancel its sibling; sibling returned early: %+v", resB)
	case <-time.After(togetherAbsenceWindow):
	}

	gate.releaseOne("cancel-beta-2486")
	var resB *tools.ToolResult
	select {
	case resB = <-resBCh:
	case <-time.After(togetherSettleWait):
		t.Fatalf("the sibling connected request did not return within %s of its release", togetherSettleWait)
	}
	require.NotNil(t, resB)
	assert.False(t, resB.IsError, "the sibling connected request must succeed after its release; got: %s", resB.ForLLM)
	assert.Contains(t, resB.ForLLM, "MCP-RESULT-cancel-beta-2486")
}

func togetherMCPSharedOversize(t *testing.T) {
	const (
		callA = "oversize-alpha-2486"
		callB = "oversize-beta-2486"
	)
	manager := &togetherMCPManager{failErr: &omcp.IngestBoundError{Server: "srv", Bound: 1024}}
	tool := togetherMCPReadTool(manager)
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall(callA, "mcp_srv_read", `{"id":"oversize-alpha-2486"}`),
		autoToolCall(callB, "mcp_srv_read", `{"id":"oversize-beta-2486"}`),
	}).WithText("done-mcp-oversize-2486")
	al, _ := togetherHomeLoop(t, provider)
	al.RegisterTool(tool)
	togetherAllowMCPReadForAllAgents(t, al)

	events := newTogetherEventLog(t, al, nil)
	turn := startTogetherTurnInWorkspace(t, al, nil)
	togetherWaitTurnFinished(t, turn, "shared oversize connection failure")
	snap := events.snapshot()

	assert.Equal(t, int32(2), manager.calls.Load(),
		"each affected connected call must reach the server once, not be retried")
	for _, id := range []string{callA, callB} {
		assert.Equal(t, 1, togetherToolResultCount(t, provider, id),
			"call %s must fail exactly once", id)
		togetherRequireEnd(t, snap, id, true)
		got := toolResultText(t, provider, id)
		assert.Contains(t, got, "MCP tool execution failed",
			"call %s must report the connection failure; got: %s", id, got)
		assert.Contains(t, got, "ingest bound of 1024 bytes",
			"call %s must carry the oversize reason; got: %s", id, got)
		assert.Contains(t, got, "ingest_bound_bytes",
			"call %s must carry the oversize code; got: %s", id, got)
	}
	assert.Equal(t, "done-mcp-oversize-2486", strings.TrimSpace(turn.resp),
		"the turn must finish after both failures with no hung turn")
}
