package gateway

import (
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHardCutOfReservedStartNeverInvokesToolLiveOrOnReload(t *testing.T) {
	home, cfg := historyD16Config(t)
	everyToolFull(cfg, historyD16ToolName)
	cfg.Sandbox.ToolPolicies[historyD16ToolName] = "allow"
	provider := &historyD16Provider{replies: []historyD16Reply{{calls: []providers.ToolCall{
		historyD16RequestedCall(historyD16CancelledID, "completed"),
	}}}}
	h := newHistoryD16Harness(t, home, cfg, provider, true)
	tool := newHistoryD16Tool(false) // harmless: records an invocation and returns a string
	h.loop.RegisterTool(tool)
	inst, ok := h.loop.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{historyD16ToolName: "allow"}})
	sid, tab := h.session(), h.connect()
	h.attach(tab, sid)

	reserved, release := make(chan struct{}), make(chan struct{})
	var turn string
	var holdOnce, releaseOnce sync.Once
	unhold := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unhold)
	h.loop.SetEventSyncTap(func(event agent.Event) {
		if start, ok := event.Payload.(agent.ToolExecStartPayload); ok && start.SessionID == sid &&
			string(start.ToolCallID) == historyD16CancelledID {
			holdOnce.Do(func() {
				turn = event.Meta.TurnID
				close(reserved)
				<-release
			})
		}
		h.handler.hubSyncTap(event)
	})
	h.send(tab, sid, "hard-cut-reserved-start", "Run the harmless ordinary call.")
	historyD16Await(t, reserved, "the reserved start entered the held announcement")
	require.NotEmpty(t, turn, "the reserved start belongs to a real turn")
	require.Empty(t, tool.invocations(), "the ordinary tool has not entered before its announcement")

	var cutTurns []string
	var cutErr error
	cutJoined := make(chan struct{})
	t.Cleanup(func() {
		unhold()
		historyD16Await(t, cutJoined, "join the accepted cut before closing the session")
	})
	go func() {
		defer close(cutJoined)
		cutTurns, cutErr = h.loop.InterruptSessionHard(sid, agent.ScopeSelfOnly, "hard cut")
	}()
	historyD16Await(t, cutJoined, "hard cut accepted while the reserved start was still held")
	require.NoError(t, cutErr)
	require.Equal(t, []string{turn}, cutTurns, "the cut accepted this reserved call's turn before release")
	unhold()

	done, live := h.turnDone(tab)
	require.Equal(t, sid, done.SessionId)
	require.Equal(t, &turn, done.TurnId)
	require.NoError(t, tab.WriteJSON(generated.PingFrame{Type: "ping"}))
	live = append(live, h.readUntil(tab, func(raw []byte) bool { return historyD16Type(t, raw) == "pong" })...)
	assertHardCutSocketLifecycle(t, sid, live, false)
	historyD16CanonicalCalls(t, h.store, sid, []historyD16CallWant{{historyD16CancelledID, "completed", "cancelled", turn}})
	beforeReload := tool.invocations()
	assert.Empty(t, beforeReload, "a hard cut before the start announcement finishes must invoke the tool zero times")
	assertHardCutSocketLifecycle(t, sid, h.attach(h.connect(), sid), true)
	require.Equal(t, beforeReload, tool.invocations(), "reloading the cancelled receipt must not execute it")
	require.Equal(t, 1, provider.count(), "a cut reserved call must not resume the chat model")
}
