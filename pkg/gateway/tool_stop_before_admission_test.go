//go:build s1seams

package gateway

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/testseam"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestStopBeforeToolStartAdmissionIsAbsentLiveAndReloaded(t *testing.T) {
	const first, waiting = "tool-start-control", "tool-start-waiting"
	home, cfg := historyD16Config(t)
	everyToolFull(cfg, historyD16ToolName)
	cfg.Sandbox.ToolPolicies[historyD16ToolName] = "allow"
	provider := &historyD16Provider{replies: []historyD16Reply{{calls: []providers.ToolCall{
		historyD16RequestedCall(first, "completed"), historyD16RequestedCall(waiting, "queued"),
	}}}}
	h := newHistoryD16Harness(t, home, cfg, provider, true)
	tool := newHistoryD16Tool(false)
	h.loop.RegisterTool(tool)
	inst, ok := h.loop.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{historyD16ToolName: "allow"}})
	sid := h.session()
	peer := h.connect()
	h.attach(peer, sid)

	atStart, release := make(chan struct{}), make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(testseam.SetBeforeToolStart(func(id string) {
		if id == waiting {
			enterOnce.Do(func() { close(atStart) })
			<-release
		}
	}))
	t.Cleanup(unblock)
	h.send(peer, sid, "stop-before-tool-start", "Run both fixture calls.")
	historyD16Await(t, atStart, "the second ordinary call is waiting at start admission")
	require.Equal(t, []string{"completed"}, tool.invocations(), "the first call actually executed")
	out, err := h.loop.RequestCancel(context.Background(), agent.CancelScope{SessionID: sid, TurnOnly: true},
		agent.CancelCanceller{UserID: "fixture-person", Channel: "webchat"}, agent.CancelHooks{})
	require.NoError(t, err)
	require.True(t, out.Fired, "Stop wins before the second call is released into admission")
	unblock()
	assertToolLifecycleFrames(t, sid, stopBodyParityReadToDone(t, h, peer), first)
	require.Equal(t, []string{"completed"}, tool.invocations(), "the waiting call never executed")

	h.shutdown()
	reader := newHistoryD16Harness(t, home, cfg, &historyD16Provider{}, false)
	assertToolLifecycleFrames(t, sid, reader.attach(reader.connect(), sid), first)
}
