//go:build s1seams

package agent

import (
	"image/color"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
	"github.com/stretchr/testify/require"
)

func TestHardCutBlockedToolPublicationDoesNotHoldAnotherChatsPicture(t *testing.T) {
	const firstID = "held-ordinary-call"
	const pictureID, prompt, filename = "independent-picture", "Draw a small orange kite.", "independent.png"
	picture := imagefixture.Picture(t, color.NRGBA{R: 220, G: 100, A: 255})
	server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
	f := newLoopImageFixtureWithConfig(t, func(c *config.Config) {
		c.Sandbox.ToolPolicies[uat6cAskTool] = "allow"
		offerToolLevels(c, uat6cAskTool)
	}, loopImageStep(loopFixtureCall(firstID, uat6cAskTool, map[string]any{"command": "ordinary fixture"})),
		loopImageStep(loopImageCall(pictureID, prompt, filename)), loopImageTerminal(), loopImageTerminal())
	releaseTool := make(chan struct{})
	close(releaseTool)
	ordinary := &uat6cParkedTool{entered: make(chan map[string]any, 1), release: releaseTool}
	f.tool.Tools.Register(ordinary)
	f.tool.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{uat6cAskTool: "allow", "create_image": "allow"}})

	publication := newLoopImageGate()
	defer publication.unblock()
	f.loop.SetEventSyncTap(func(event Event) {
		if start, ok := event.Payload.(ToolExecStartPayload); ok && string(start.ToolCallID) == firstID {
			// Only the first chat's local delivery is held. The same loop
			// still delivers the second chat's events to the real observer.
			publication.wait(t.Context())
		}
		f.capture(event)
	})
	firstSID, firstDone := f.start(t, loopImageChat)
	loopImageAwait(t, publication.arrived, "first chat reached the held publication")
	require.Zero(t, ordinary.calls.Load(), "the first tool is still held at publication")

	pictureSID, pictureDone := f.start(t, loopImageChat)
	require.NotEqual(t, firstSID, pictureSID)
	require.NoError(t, loopImageAwait(t, pictureDone, "independent picture chat completed while the first chat was held"))
	assertLoopImageRequests(t, server, prompt)
	f.assertDisk(t, filename, picture)
	require.Equal(t, []string{pictureID}, f.started(pictureSID))
	require.False(t, f.liveEnd(t, pictureSID, pictureID).IsError)
	require.Equal(t, "success", f.savedCall(t, pictureSID, pictureID).Status)
	require.Zero(t, ordinary.calls.Load(), "the fixture did not release first-chat publication to make the second chat pass")

	publication.unblock()
	require.NoError(t, loopImageAwait(t, firstDone, "first chat completed after the held publication was released"))
	require.EqualValues(t, 1, ordinary.calls.Load())
}
