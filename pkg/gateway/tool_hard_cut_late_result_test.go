package gateway

import (
	"encoding/json"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

func TestHardCutLateOrdinaryToolSuccessStaysCancelledLiveAndOnReplay(t *testing.T) {
	home, cfg := historyD16Config(t)
	everyToolFull(cfg, historyD16ToolName)
	cfg.Sandbox.ToolPolicies[historyD16ToolName] = "allow"
	provider := &historyD16Provider{replies: []historyD16Reply{{calls: []providers.ToolCall{
		historyD16RequestedCall(historyD16CancelledID, "blocked"),
	}}}}
	h := newHistoryD16Harness(t, home, cfg, provider, true)
	tool := newHistoryD16Tool(true) // the real external tool boundary returns success after release
	h.loop.RegisterTool(tool)
	inst, ok := h.loop.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{historyD16ToolName: "allow"}})
	t.Cleanup(func() { h.cancel(); tool.unblock() })
	sid, tab := h.session(), h.connect()
	h.attach(tab, sid)
	h.send(tab, sid, "hard-cut-late-result", "Start the ordinary fixture call.")
	historyD16Await(t, tool.started, "the ordinary tool is really executing before the cut")
	started := h.event(func(event agent.Event) bool {
		p, ok := event.Payload.(agent.ToolExecStartPayload)
		return ok && p.SessionID == sid && string(p.ToolCallID) == historyD16CancelledID
	})
	require.NotEmpty(t, started.Meta.TurnID)
	// The harness verifies a durable cancellation before letting the tool
	// return success; it joins the turn and the hard-cancel record afterward.
	historyD16NativeStop(t, h, tool, sid, started.Meta.TurnID, historyD16CancelMode{late: true})
	require.NoError(t, tab.WriteJSON(generated.PingFrame{Type: "ping"}))
	live := h.readUntil(tab, func(raw []byte) bool { return historyD16Type(t, raw) == "pong" })
	assertHardCutSocketLifecycle(t, sid, live, false)
	historyD16CanonicalCalls(t, h.store, sid, []historyD16CallWant{{historyD16CancelledID, "blocked", "cancelled", started.Meta.TurnID}})
	replay := h.attach(h.connect(), sid)
	assertHardCutSocketLifecycle(t, sid, replay, true)
	require.Equal(t, []string{"blocked"}, tool.invocations())
	require.Equal(t, 1, provider.count(), "a late success must not resume the chat model")
}

func assertHardCutSocketLifecycle(t *testing.T, sid string, frames [][]byte, replay bool) {
	t.Helper()
	var got []string
	for _, raw := range frames {
		switch historyD16Type(t, raw) {
		case "tool_call_start":
			var frame generated.ToolCallStartFrame
			require.NoError(t, json.Unmarshal(raw, &frame))
			if frame.CallId != historyD16CancelledID {
				continue
			}
			require.Equal(t, sid, frame.SessionId)
			require.Equal(t, historyD16ToolName, frame.Tool)
			require.Equal(t, replay, frame.HistoryOrigin != nil)
			got = append(got, "start")
		case "tool_call_result":
			var frame generated.ToolCallResultFrame
			require.NoError(t, json.Unmarshal(raw, &frame))
			if frame.CallId != historyD16CancelledID {
				continue
			}
			require.Equal(t, sid, frame.SessionId)
			require.Equal(t, historyD16ToolName, frame.Tool)
			require.Equal(t, replay, frame.HistoryOrigin != nil)
			require.Nil(t, frame.Result, "no output from the late tool success was admitted")
			got = append(got, frame.Status)
		}
	}
	require.Equal(t, []string{"start", "cancelled"}, got, "exactly one start followed by exactly one cancelled result (replay=%t)", replay)
}
