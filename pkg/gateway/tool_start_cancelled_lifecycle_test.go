package gateway

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// A tool that returns when cancelled must finish its live lifecycle; the
// queued call never gets a lifecycle. A tool that ignores cancellation is a
// separate history case and need not produce live done at this boundary.
func TestCancelledTool_LifecycleFramesAfterCooperativeStop(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode historyD16CancelMode
	}{
		{"Stop", historyD16CancelMode{}},
		{"Stop all", historyD16CancelMode{tree: true}},
		{"Stop during another tab bind", historyD16CancelMode{overlap: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, cfg := historyD16Config(t)
			everyToolFull(cfg, historyD16ToolName)
			cfg.Sandbox.ToolPolicies[historyD16ToolName] = "allow"
			provider := &historyD16Provider{replies: []historyD16Reply{{content: "The tools are queued.", calls: []providers.ToolCall{
				historyD16RequestedCall(historyD16CompletedID, "completed"),
				historyD16RequestedCall(historyD16CancelledID, "blocked"),
				historyD16RequestedCall(historyD16QueuedID, "queued"),
			}}}}
			h := newHistoryD16Harness(t, home, cfg, provider, true)
			tool := newHistoryD16Tool(false)
			h.loop.RegisterTool(tool)
			inst, ok := h.loop.GetRegistry().GetAgent("mia")
			require.True(t, ok)
			inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{historyD16ToolName: "allow"}})
			t.Cleanup(func() { h.cancel(); tool.unblock() })
			sid := h.session()
			peer := h.connect()
			h.attach(peer, sid)
			h.send(peer, sid, "cooperative-stop", "Finish one fixture call, then start the next.")
			historyD16Await(t, tool.started, "the second call entered real execution")
			started := h.event(func(event agent.Event) bool {
				payload, valid := event.Payload.(agent.ToolExecStartPayload)
				return event.Kind == agent.EventKindToolExecStart && valid && payload.SessionID == sid && string(payload.ToolCallID) == historyD16CancelledID
			})
			require.NotEmpty(t, started.Meta.TurnID)
			stop := func() { historyD16NativeStop(t, h, tool, sid, started.Meta.TurnID, tc.mode) }
			if tc.mode.overlap {
				bound := false
				setAttachHook(t, func(attached string) {
					if attached == sid {
						bound = true
						stop()
					}
				})
				other := &wsConn{sendCh: make(chan []byte, 1024), doneCh: make(chan struct{})}
				h.handler.mu.Lock()
				h.handler.sessions["stop-lifecycle-tab"] = other
				h.handler.mu.Unlock()
				h.handler.handleAttachSession(t.Context(), "stop-lifecycle-tab", sid, nil, other)
				require.True(t, bound, "the Stop happened while another tab bound")
			} else {
				stop()
			}
			assertToolLifecycleFrames(t, sid, stopBodyParityReadToDone(t, h, peer), historyD16CompletedID, historyD16CancelledID)
			require.Equal(t, []string{"completed", "blocked"}, tool.invocations(), "the queued call never executed")
		})
	}
}
