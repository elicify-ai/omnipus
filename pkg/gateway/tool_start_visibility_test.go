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
	const refusal = "Not run: tool execution was denied by policy."
	assertOneToolRefusal(t, sid, id, historyD16ToolName, refusal, "live", live, true)

	h.shutdown()
	reader := newHistoryD16Harness(t, home, cfg, &historyD16Provider{}, false)
	flattened := reader.attach(reader.connect(), sid)
	assertOneToolRefusal(t, sid, id, historyD16ToolName, refusal, "reloaded", flattened, false)
	assertRefusalSnapshotIdle(t, sid, flattened)
	assertSavedToolRefused(t, reader, sid, id, historyD16ToolName)
}

func assertSavedToolRefused(t *testing.T, h *historyD16Harness, sid, id, tool string) {
	t.Helper()
	entries, err := h.store.ReadTranscript(sid)
	require.NoError(t, err)
	var states []string
	for _, entry := range entries {
		for _, call := range entry.ToolCalls {
			if string(call.ID) == id {
				assert.Equal(t, tool, call.Tool)
				states = append(states, call.Status)
			}
		}
	}
	assert.Equal(t, []string{"denied"}, states, "the saved call has exactly one terminal refusal, never pending or running")
}

func assertOneToolRefusal(t *testing.T, sid, id, tool, sentence, carrier string, frames [][]byte, live bool) {
	t.Helper()
	var matching []generated.ToolCallResultFrame
	starts := 0
	for _, raw := range frames {
		switch historyD16Type(t, raw) {
		case string(generated.WsFrameTypeToolCallStart):
			var start generated.ToolCallStartFrame
			require.NoError(t, json.Unmarshal(raw, &start))
			if start.CallId == id {
				starts++
			}
		case string(generated.WsFrameTypeToolCallResult):
			var result generated.ToolCallResultFrame
			require.NoError(t, json.Unmarshal(raw, &result))
			if result.CallId == id {
				matching = append(matching, result)
			}
		}
	}
	// A replay start rebuilds the saved call with its result; only live starts signal execution.
	if live {
		assert.Zero(t, starts, "%s must not announce execution of the refused call", carrier)
	}
	if !assert.Len(t, matching, 1, "%s carries exactly one visible refusal", carrier) {
		return
	}
	frame := matching[0]
	assert.Equal(t, sid, frame.SessionId, carrier)
	assert.Equal(t, tool, frame.Tool, carrier)
	assert.Equal(t, "error", frame.Status, carrier)
	var text any
	switch result := frame.Result.(type) {
	case string:
		text = result
	case map[string]any:
		text = result["text"]
	}
	if frame.Error != nil {
		assert.Equal(t, sentence, *frame.Error, "%s failure reason", carrier)
		if text == nil {
			text = *frame.Error
		}
	}
	assert.Equal(t, sentence, text, "%s refusal text", carrier)
}

func assertRefusalSnapshotIdle(t *testing.T, sid string, frames [][]byte) {
	t.Helper()
	stateSeen := false
	for _, raw := range frames {
		switch historyD16Type(t, raw) {
		case string(generated.WsFrameTypeSessionState):
			var f generated.SessionStateFrame
			require.NoError(t, json.Unmarshal(raw, &f))
			if f.SessionId != nil && *f.SessionId == sid {
				stateSeen = true
				assert.Nil(t, f.ActiveTurn, "snapshot must not restore the turn as running")
				assert.Empty(t, f.PendingApprovals, "snapshot must not restore an approval as pending")
			}
		case string(generated.WsFrameTypeToolApprovalRequired):
			assert.Fail(t, "settled snapshot replayed an approval request")
		}
	}
	assert.True(t, stateSeen, "a scoped snapshot state must have been observed")
}
