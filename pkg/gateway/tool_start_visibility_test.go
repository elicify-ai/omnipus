package gateway

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Check the complete set of tool frames and order within each call, without
// imposing an ordering between different calls in the same model response.
func assertToolLifecycleFrames(t *testing.T, sid string, frames [][]byte, ids ...string) {
	t.Helper()
	const start = string(generated.WsFrameTypeToolCallStart)
	const result = string(generated.WsFrameTypeToolCallResult)
	got := make(map[string][]string)
	for _, raw := range frames {
		switch historyD16Type(t, raw) {
		case start:
			var f generated.ToolCallStartFrame
			require.NoError(t, json.Unmarshal(raw, &f))
			assert.Equal(t, sid, f.SessionId)
			got[f.CallId] = append(got[f.CallId], start)
		case result:
			var f generated.ToolCallResultFrame
			require.NoError(t, json.Unmarshal(raw, &f))
			assert.Equal(t, sid, f.SessionId)
			got[f.CallId] = append(got[f.CallId], result)
		}
	}
	want := make(map[string][]string, len(ids))
	for _, id := range ids {
		want[id] = []string{start, result}
	}
	assert.Equal(t, want, got, "exactly one start followed by one result for each visible tool call")
}

type revokeAtApproval func(agent.PolicyApprovalReq)

func (revoke revokeAtApproval) RequestApproval(_ context.Context, req agent.PolicyApprovalReq) (bool, string, bool) {
	revoke(req)
	return true, "", false // the person approves this call, without a standing grant
}

func TestLastPermissionRecheckRefusalIsVisibleOnceLiveAndReloaded(t *testing.T) {
	const id = "revoked-before-dispatch"
	home, cfg := historyD16Config(t)
	everyToolFull(cfg, historyD16ToolName)
	cfg.Sandbox.AutoApprove = false
	cfg.Sandbox.ToolPolicies[historyD16ToolName] = "ask"
	provider := &historyD16Provider{replies: []historyD16Reply{
		{calls: []providers.ToolCall{historyD16RequestedCall(id, "completed")}},
		{content: "The turn continued after the tool decision.", usage: providers.UsageInfo{PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3}},
	}}
	h := newHistoryD16Harness(t, home, cfg, provider, true)
	tool := newHistoryD16Tool(false)
	h.loop.RegisterTool(tool)
	inst, ok := h.loop.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{historyD16ToolName: "ask"}})
	sid := h.session()
	var mu sync.Mutex
	var requests []agent.PolicyApprovalReq
	h.loop.SetToolApprover(revokeAtApproval(func(req agent.PolicyApprovalReq) {
		inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{historyD16ToolName: "deny"}})
		mu.Lock()
		requests = append(requests, req)
		mu.Unlock()
	}))
	peer := h.connect()
	h.attach(peer, sid)
	h.send(peer, sid, "permission-recheck-request", "Run the fixture tool once.")
	_, live := h.turnDone(peer)
	mu.Lock()
	observed := append([]agent.PolicyApprovalReq(nil), requests...)
	mu.Unlock()
	require.Len(t, observed, 1, "the call passed the earlier policy check and reached approval before the revoke")
	req := observed[0]
	require.Equal(t, id, req.ToolCallID)
	require.Equal(t, sid, req.SessionID)
	require.Equal(t, historyD16ToolName, req.ToolName)
	assert.Empty(t, tool.invocations(), "the last check refuses before execution")
	assertOneLastPolicyRefusal(t, sid, id, live, "live")

	h.shutdown()
	reader := newHistoryD16Harness(t, home, cfg, &historyD16Provider{}, false)
	assertOneLastPolicyRefusal(t, sid, id, reader.attach(reader.connect(), sid), "reloaded")
}

func assertOneLastPolicyRefusal(t *testing.T, sid, id string, frames [][]byte, carrier string) {
	t.Helper()
	var matching []generated.ToolCallResultFrame
	for _, raw := range frames {
		if historyD16Type(t, raw) != string(generated.WsFrameTypeToolCallResult) {
			continue
		}
		var f generated.ToolCallResultFrame
		require.NoError(t, json.Unmarshal(raw, &f))
		if f.CallId == id {
			matching = append(matching, f)
		}
	}
	if !assert.Len(t, matching, 1, "%s carries exactly one visible refusal", carrier) {
		return
	}
	frame := matching[0]
	assert.Equal(t, sid, frame.SessionId, carrier)
	assert.Equal(t, historyD16ToolName, frame.Tool, carrier)
	assert.Equal(t, "error", frame.Status, carrier)
	// The refusal may travel in result or in the failure-reason field.
	body, err := json.Marshal([]any{frame.Result, frame.Error})
	require.NoError(t, err)
	assert.Contains(t, string(body), "Tool execution denied by policy.", carrier)
}
