//go:build s1seams

package agent

import (
	"context"
	"image/color"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestToolCallsTogether_DeadlineCancelsLatePictureWithoutChatMedia(t *testing.T) {
	const callID = "deadline-picture"
	watchdog := deadlineCaseWatchdog(t)
	picture := imagefixture.Picture(t, color.NRGBA{B: 200, A: 255})
	held := newLoopImageGate()
	defer held.unblock()
	images := loopImageProvider(t, func(_ imagefixture.Request) imagefixture.Reply {
		// The provider cannot reply until the test releases it, even if the
		// turn has already cancelled the connection.
		held.wait(context.Background())
		return loopImageReply(picture)
	})
	search := newDeadlineSearchServer(t, func(query string) string {
		if query == deadlineBirch {
			return deadlineBirchReply
		}
		return ""
	})
	f := newLoopImageFixtureWithConfig(t, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies["search_web"] = "allow"
		offerToolLevels(cfg, "search_web")
	}, loopImageStep(loopImageCall(callID, callID, "deadline-picture.png"), deadlineCaseSearchCall(deadlineBirch)))
	installDeadlineCaseSearch(t, f.tool, search.URL)
	ready := make(chan int, 2)
	f.loop.onToolReplyBodyReady = func(pos int) { ready <- pos }

	meta, err := f.store.NewSession(session.SessionTypeChat, loopImageChat, loopImageAgent)
	require.NoError(t, err)
	sid, ws := meta.ID, testHarnessWorkspaceMembershipID
	require.NoError(t, f.store.SetMeta(sid, session.MetaPatch{WorkspaceID: &ws}))
	turnCtx, cancel := context.WithTimeout(watchdog, 15*time.Second)
	defer cancel()
	done := startDeadlineCaseTurn(t, turnCtx, func(ctx context.Context) error {
		_, err := f.loop.ProcessScheduled(ctx, loopImageAgent, sid, "Make the picture and run the independent search.", loopImageChat, sid)
		return err
	})
	awaitDeadlineCase(t, turnCtx, held.arrived, "picture request at the provider before the deadline")
	require.Equal(t, 1, awaitDeadlineCase(t, turnCtx, ready, "search sibling finished while picture was still held"))
	require.NoError(t, turnCtx.Err(), "the picture had not replied before the deadline")
	assert.ErrorIs(t, awaitDeadlineCase(t, watchdog, done, "turn to end without the picture answer"), context.DeadlineExceeded)
	require.ErrorIs(t, turnCtx.Err(), context.DeadlineExceeded)
	held.unblock()
	require.Equal(t, 0, awaitDeadlineCase(t, watchdog, ready, "late picture worker to return"))

	assertLoopImageRequests(t, images, callID)
	assert.Equal(t, []string{callID, deadlineBirch}, f.started(sid), "one start per call in reply order")
	assert.True(t, f.liveEnd(t, sid, callID).Cancelled, "the one live picture end is cancelled")
	saved := f.savedCall(t, sid, callID)
	assert.Equal(t, "cancelled", saved.Status, "the picture remains cancelled in the saved chat")
	assert.NotContains(t, saved.Result, "media", "the late picture cannot become replayable chat media")
	assert.Empty(t, f.mediaFor(t, sid), "the late picture was not handed to the chat")
	assert.Equal(t, []deadlineCaseOutcome{{callID, "cancelled"}, {deadlineBirch, "success"}},
		deadlineCaseSavedOutcomes(deadlineCaseReadCalls(t, f.store, sid)), "both calls have terminal statuses, in reply order")
}
