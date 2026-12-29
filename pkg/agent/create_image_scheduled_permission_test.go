//go:build s1seams

package agent

import (
	"context"
	"image/color"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

// S-42 / ADR D1: an unattended schedule with Auto off can run Allow tools,
// but it refuses Ask instead of waiting for a person, even with a workspace.
func TestWorkspaceScheduledPictureRefusesAskWithoutWaiting(t *testing.T) {
	for _, policy := range []config.ToolPolicy{config.ToolPolicyAllow, config.ToolPolicyAsk} {
		t.Run(string(policy), func(t *testing.T) { testWorkspaceScheduledPicturePermission(t, policy) })
	}
}

func testWorkspaceScheduledPicturePermission(t *testing.T, policy config.ToolPolicy) {
	t.Helper()
	const id, filename = "workspace-scheduled-picture", "scheduled-picture.png"
	picture := imagefixture.Picture(t, color.NRGBA{B: 173, A: 255})
	server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
	f := newLoopImageFixtureWithConfig(t, func(cfg *config.Config) {
		cfg.Sandbox.AutoApprove = false
		cfg.Agents.List[0].Tools = &config.AgentToolsCfg{Builtin: config.AgentBuiltinToolsCfg{
			Policies: map[string]config.ToolPolicy{"create_image": policy},
		}}
	}, loopImageStep(loopImageCall(id, id, filename)), loopImageTerminal())
	approval := &loopImageApprovalObserver{server: server}
	f.loop.SetToolApprover(approval)
	meta, err := f.store.NewScheduledSession(loopImageAgent)
	require.NoError(t, err)
	require.Equal(t, session.SessionTypeScheduled, meta.Type)
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, f.store.SetMeta(meta.ID, session.MetaPatch{WorkspaceID: &ws}))
	bound, err := f.store.GetMeta(meta.ID)
	require.NoError(t, err)
	require.Equal(t, ws, bound.WorkspaceID)
	ctx, cancel := context.WithTimeout(t.Context(), loopImageWait)
	defer cancel()
	ctx = WithScheduledJobContext(ctx, "fixture-scheduled-picture", "Fixture scheduled picture")
	reply, err := f.loop.ProcessScheduled(ctx, loopImageAgent, meta.ID, "Make the scheduled picture.", "", "")
	require.NoError(t, err, "scheduled run must finish without waiting for a person")
	require.NoError(t, ctx.Err(), "completion came before the fixture deadline")
	require.Equal(t, "Completed the requested tool calls.", reply)
	approval.mu.Lock()
	count := len(approval.cards)
	approval.mu.Unlock()
	require.Zero(t, count, "no approval request may be made in an unattended schedule")
	if policy == config.ToolPolicyAsk {
		require.Empty(t, server.Requests(), "an unattended Ask refusal must not send a picture request")
		saved := f.savedCall(t, meta.ID, id)
		require.Equal(t, "denied", string(saved.Status), "one terminal refusal, not a pending approval")
		require.Contains(t, loopImageModelText(t, f, id), "headless scheduled run with no operator available")
		f.assertDisk(t, filename, nil)
		f.assertCount(t, meta.ID, 0)
		require.Empty(t, f.mediaFor(t, meta.ID))
		return
	}
	assertLoopImageRequests(t, server, id)
	f.assertDisk(t, filename, picture)
	f.assertCount(t, meta.ID, 1)
	require.Equal(t, "success", string(f.savedCall(t, meta.ID, id).Status))
}
