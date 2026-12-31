//go:build s1seams

package agent

import (
	"context"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

func TestHardCutDuringMessengerFeedbackNeverInvokesTool(t *testing.T) {
	const controlID, callID, channel = "feedback-control", "feedback-hard-cut", "telegram"
	f := newLoopImageFixtureWithConfig(t, func(c *config.Config) {
		c.Agents.Defaults.ToolFeedback.Enabled = true
		c.Sandbox.ToolPolicies[uat6cAskTool] = "allow"
		offerToolLevels(c, uat6cAskTool)
	}, loopImageStep(loopFixtureCall(controlID, uat6cAskTool, map[string]any{"command": "control operation"})), loopImageTerminal(),
		loopImageStep(loopFixtureCall(callID, uat6cAskTool, map[string]any{"command": "operation held at feedback"})), loopImageTerminal())
	releaseTool := make(chan struct{})
	close(releaseTool)
	tool := &uat6cParkedTool{entered: make(chan map[string]any, 2), release: releaseTool}
	f.tool.Tools.Register(tool)
	f.tool.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{uat6cAskTool: "allow"}})

	controlSID, control := f.start(t, channel)
	require.NoError(t, loopImageAwait(t, control, "ordinary messenger control completed"))
	feedback := loopImageAwait(t, f.bus.OutboundChan(), "normal start sent an actual tool feedback line")
	require.Equal(t, channel, feedback.Channel)
	require.Equal(t, controlSID, feedback.ChatID)
	require.Contains(t, feedback.Content, "[tool] `"+uat6cAskTool+"`")
	require.EqualValues(t, 1, tool.calls.Load(), "the fixture counts a real tool invocation")

	held := newLoopImageGate()
	defer held.unblock()
	f.loop.SetSteerAudienceDeps(nil, hardCutMessengerFeedback{ctx: t.Context(), held: held}, nil)
	sid, turn := f.start(t, channel)
	loopImageAwait(t, held.arrived, "the started call reached the messenger feedback decision")
	require.Equal(t, []string{callID}, f.started(sid), "the actual tool start was already shown")
	require.Equal(t, "running", f.savedCall(t, sid, callID).Status, "the started receipt was saved before feedback")
	require.EqualValues(t, 1, tool.calls.Load(), "only the control entered before the hard cut")

	cut, err := f.loop.InterruptSessionHard(sid, ScopeSelfOnly, "hard cut")
	require.NoError(t, err)
	require.Len(t, cut, 1, "hard cut accepted the held messenger turn before feedback resumed")
	waitHardCutLiveEnd(t, f, sid, callID)
	require.True(t, f.liveEnd(t, sid, callID).Cancelled, "the tool end was already shown while feedback was held")
	held.unblock()
	require.NoError(t, loopImageAwait(t, turn, "hard-cut messenger turn completed"))
	require.Equal(t, []string{callID}, f.started(sid), "no duplicate live start")
	end := f.liveEnd(t, sid, callID)
	require.True(t, end.Cancelled)
	require.True(t, end.IsError)
	require.Equal(t, "cancelled", f.savedCall(t, sid, callID).Status, "one saved cancelled call, never a later success")
	require.EqualValues(t, 1, tool.calls.Load(), "after a hard cut held at messenger feedback, the cancelled tool must be invoked zero times")
}

// waitHardCutLiveEnd waits at most 3 s for the live end of the held call while
// the messenger feedback is still held.
func waitHardCutLiveEnd(t *testing.T, f *loopImageFixture, sid, callID string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		f.mu.Lock()
		ended := false
		for _, item := range f.ends {
			if item.SessionID == sid && string(item.ToolCallID) == callID {
				ended = true
				break
			}
		}
		f.mu.Unlock()
		if ended {
			return
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("the held call %s showed no live end within 3s while messenger feedback was held", callID)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type hardCutMessengerFeedback struct {
	ctx  context.Context
	held *loopImageGate
}

func (o hardCutMessengerFeedback) Observe(boundary steer.Boundary, _ string, audience steer.Audience) {
	if boundary == steer.BoundarySyncToolText && audience == steer.AudienceUser {
		o.held.wait(o.ctx)
	}
}
