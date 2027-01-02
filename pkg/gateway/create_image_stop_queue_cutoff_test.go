//go:build s1seams

package gateway

import (
	"context"
	"image/color"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestCreateImageStopWithAFullQueueAgreesLiveAndOnReload(t *testing.T) {
	for _, tc := range []struct {
		name       string
		holdToHard bool
	}{
		{name: "queue freed in grace shows the picture"},
		{name: "queue held to hard Stop does not show the picture", holdToHard: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			picture := imagefixture.Picture(t, color.NRGBA{B: 176, A: 255})
			secondRequested := make(chan struct{})
			markSecondRequested := sync.OnceFunc(func() { close(secondRequested) })
			peer := imagefixture.NewServer(t, func(req imagefixture.Request) imagefixture.Reply {
				if !tc.holdToHard && req.Fields["prompt"] == imageHistorySavedCall {
					markSecondRequested()
				}
				return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, `{}`)}
			})
			imagefixture.WithAddress(t, func(_, _ string) string { return peer.URL })
			synctest.Test(t, func(t *testing.T) {
				f := imageHistoryFixture(t)
				ctx, cancel := context.WithTimeout(context.Background(), imageHistoryWait)
				defer cancel()
				outgoing := &queuedPictureChannel{
					webchatChannel: f.h.webchatCh,
					queue:          make(chan bus.OutboundMediaMessage, 1),
					blocked:        make(chan bus.OutboundMediaMessage, 1),
				}
				outgoing.queue <- bus.OutboundMediaMessage{}
				manager := f.loop.GetChannelManager()
				manager.UnregisterChannel("webchat")
				manager.RegisterChannel("webchat", outgoing)

				const chat, reopened = "picture-queue-live", "picture-queue-reopen"
				view := f.newConn(chat)
				f.h.handleAttachSession(ctx, chat, f.sid, nil, view)
				require.GreaterOrEqual(t, indexOfType(pagingDrain(t, view), "session_snapshot"), 0)
				turn := startImageReviewTurn(t, ctx, f, chat)
				msg := imageHistoryAwait(t, outgoing.blocked, "saved picture waiting for a full outgoing queue")
				require.Equal(t, f.sid, msg.SessionID)
				require.Equal(t, imageHistoryShownCall, msg.ToolCallID)
				require.Len(t, msg.Parts, 1)
				require.Equal(t, imageHistoryShownCall+".png", msg.Parts[0].Filename)
				work, err := workspace.SafeWorkDir(config.OmnipusHomeDir(), testHarnessWorkspaceMembershipID)
				require.NoError(t, err)
				assertImageSocketFile(t, work, imageHistoryShownCall+".png", picture)
				if !tc.holdToHard {
					imageHistoryAwait(t, secondRequested, "second picture request at the provider before Stop")
				}
				require.Empty(t, queuedPictureMedia(t, pagingDrain(t, view), f.sid), "no picture while the queue is full")
				synctest.Wait()
				require.Len(t, peer.Requests(), 2, "both pictures were requested before Stop")

				stages := make(chan string, 3)
				out, err := f.loop.RequestCancel(ctx, agent.CancelScope{SessionID: f.sid, TurnOnly: true},
					agent.CancelCanceller{UserID: "fixture-person", Channel: "webchat"}, agent.CancelHooks{
						SendStageFrame: func(_ string, stage string) { stages <- stage },
					})
				require.NoError(t, err)
				require.True(t, out.Fired, "Stop was accepted while the picture waited for a slot")
				require.Equal(t, "graceful", imageHistoryAwait(t, stages, "graceful Stop"))
				if tc.holdToHard {
					require.Equal(t, "hard", imageHistoryAwait(t, stages, "hard Stop while the queue is full"))
					// Let any cancelled send return before the slot becomes available.
					synctest.Wait()
				} else {
					require.Empty(t, stages, "the queue is released before hard Stop")
				}
				require.Len(t, outgoing.queue, cap(outgoing.queue), "the slot stayed occupied until release")
				<-outgoing.queue
				turnErr := imageHistoryAwait(t, turn, "picture turn completion")
				if tc.holdToHard {
					require.ErrorIs(t, turnErr, agent.ErrTurnCanceled, "hard Stop ends the turn as cancelled")
					require.ErrorIs(t, turnErr, context.Canceled)
					require.EqualError(t, turnErr, "turn canceled: context canceled", "no additional turn failure")
				} else {
					require.NoError(t, turnErr)
				}
				if tc.holdToHard {
					require.Len(t, peer.Requests(), 2, "Stop allows no further picture request")
				} else {
					assertImageHistoryRequests(t, peer.Requests(), imageHistoryShownCall, imageHistorySavedCall)
				}

				live := queuedPictureMedia(t, pagingDrain(t, view), f.sid)
				reopen := f.newConn(reopened)
				f.h.handleAttachSession(ctx, reopened, f.sid, nil, reopen)
				frames := pagingDrain(t, reopen)
				require.GreaterOrEqual(t, indexOfType(frames, "session_snapshot"), 0, "reload reads a new snapshot")
				reloaded := queuedPictureMedia(t, frames, f.sid)
				if tc.holdToHard {
					assert.Empty(t, live, "a picture queued through hard Stop is absent live")
					assert.Empty(t, reloaded, "a picture queued through hard Stop is absent after reload")
					assertImageSocketFile(t, work, imageHistorySavedCall+".png", picture)
					assertQueuedPictureSavedAsStopped(t, f)
				} else {
					require.Len(t, live, 1, "the picture reaches the live chat during grace")
					require.Equal(t, live, reloaded, "reload shows the same picture once")
				}
			})
		})
	}
}

func assertQueuedPictureSavedAsStopped(t *testing.T, f *attachFixture) {
	t.Helper()
	rows, err := f.store.ReadTranscript(f.sid)
	require.NoError(t, err)
	var calls []session.ToolCall
	for _, row := range rows {
		for _, call := range row.ToolCalls {
			if string(call.ID) == imageHistoryShownCall {
				calls = append(calls, call)
			}
		}
	}
	require.Len(t, calls, 1, "the saved chat records one terminal result for the queued call")
	assert.Equal(t, "cancelled", calls[0].Status, "the queued call is saved as stopped")
	assert.NotContains(t, calls[0].Result, "media", "the stopped call has no replayable picture")
}
