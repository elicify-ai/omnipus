//go:build s1seams

package gateway

import (
	"context"
	"encoding/json"
	"image/color"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestCreateImageStopWithAQueuedHandoverKeepsLiveAndReloadInAgreement(t *testing.T) {
	for _, tc := range []struct {
		name      string
		stopFirst bool
	}{
		{name: "handover started before Stop"},
		{name: "Stop accepted before handover", stopFirst: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			picture := imagefixture.Picture(t, color.NRGBA{B: 176, A: 255})
			secondRequested := make(chan struct{})
			markSecondRequested := sync.OnceFunc(func() { close(secondRequested) })
			peer := imagefixture.NewServer(t, func(req imagefixture.Request) imagefixture.Reply {
				if req.Fields["prompt"] == imageHistorySavedCall {
					markSecondRequested()
				}
				return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, `{}`)}
			})
			imagefixture.WithAddress(t, func(_, _ string) string { return peer.URL })
			f := imageHistoryFixture(t)
			ag, ok := f.loop.GetRegistry().GetAgent("picture-history-agent")
			require.True(t, ok)
			model, ok := ag.Provider.(*imageHistoryModel)
			require.True(t, ok, "the turn uses the scripted chat model")
			events := f.loop.SubscribeEvents(256)
			defer f.loop.UnsubscribeEvents(events.ID)
			ctx, cancel := context.WithTimeout(context.Background(), imageHistoryWait)
			defer cancel()

			outgoing := &queuedPictureChannel{
				webchatChannel: f.h.webchatCh,
				queue:          make(chan bus.OutboundMediaMessage, 1), blocked: make(chan bus.OutboundMediaMessage, 1),
			}
			outgoing.queue <- bus.OutboundMediaMessage{} // Occupy the slot until Stop has been accepted.
			manager := f.loop.GetChannelManager()
			manager.UnregisterChannel("webchat")
			manager.RegisterChannel("webchat", outgoing)

			beforeHandover, releaseHandover := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(releaseHandover) })
			defer release()
			if tc.stopFirst {
				var once sync.Once
				f.loop.SetSteerAudienceDeps(nil, imageHandoverObserver(func(b steer.Boundary, sid string, audience steer.Audience) {
					if b != steer.BoundaryMedia || sid != f.sid || audience != steer.AudienceUser {
						return
					}
					once.Do(func() { close(beforeHandover) })
					select {
					case <-releaseHandover:
					case <-ctx.Done():
					}
				}), nil)
			}
			const chat, reopened = "queued-picture-live", "queued-picture-reload"
			view := f.newConn(chat)
			f.h.handleAttachSession(ctx, chat, f.sid, nil, view)
			require.GreaterOrEqual(t, indexOfType(pagingDrain(t, view), "session_snapshot"), 0)
			turn := startImageReviewTurn(t, ctx, f, chat)
			if tc.stopFirst {
				imageHistoryAwait(t, beforeHandover, "picture at the handover boundary")
				require.Zero(t, outgoing.attempts.Load(), "handover has not started yet")
			} else {
				msg := imageHistoryAwait(t, outgoing.blocked, "finished picture blocked by the full outgoing queue")
				require.Equal(t, f.sid, msg.SessionID)
				require.Equal(t, imageHistoryShownCall, msg.ToolCallID)
				require.Len(t, msg.Parts, 1)
				require.Equal(t, imageHistoryShownCall+".png", msg.Parts[0].Filename)
				require.Equal(t, cap(outgoing.queue), len(outgoing.queue), "the outgoing queue is still full")
			}
			work, err := workspace.SafeWorkDir(config.OmnipusHomeDir(), testHarnessWorkspaceMembershipID)
			require.NoError(t, err)
			assertImageSocketFile(t, work, imageHistoryShownCall+".png", picture)
			imageHistoryAwait(t, secondRequested, "second picture request at the provider before Stop")
			before := pagingDrain(t, view)
			require.Empty(t, queuedPictureMedia(t, before, f.sid), "no picture reached the live tab while the queue was held")

			out, err := f.loop.RequestCancel(ctx, agent.CancelScope{SessionID: f.sid, TurnOnly: true},
				agent.CancelCanceller{UserID: "fixture-person", Channel: "webchat"}, agent.CancelHooks{})
			require.NoError(t, err)
			require.True(t, out.Fired, "Stop was accepted before the outgoing queue was released")
			<-outgoing.queue
			release()
			require.NoError(t, imageHistoryAwait(t, turn, "stopped picture turn completed"))

			require.EqualValues(t, 1, model.calls.Load(), "no follow-up chat model request after Stop")
			assertBothQueuedPicturesStarted(t, events.C, f.sid)
			assertImageHistoryRequests(t, peer.Requests(), imageHistoryShownCall, imageHistorySavedCall)
			assertImageSocketFile(t, work, imageHistorySavedCall+".png", picture)
			require.Equal(t, map[string]int{imagefixture.Model: 2}, imageReviewUsage(t, f))

			live := queuedPictureMedia(t, pagingDrain(t, view), f.sid)
			reopen := f.newConn(reopened)
			f.h.handleAttachSession(ctx, reopened, f.sid, nil, reopen)
			frames := pagingDrain(t, reopen)
			require.GreaterOrEqual(t, indexOfType(frames, "session_snapshot"), 0, "reload reads a new snapshot")
			require.Equal(t, live, queuedPictureMedia(t, frames, f.sid), "live and reloaded chat show the same picture or neither")
			if tc.stopFirst {
				require.Zero(t, outgoing.attempts.Load(), "Stop prevents a new handover")
				require.Empty(t, live, "a picture whose handover did not start must remain hidden")
			}
		})
	}
}

type queuedPictureChannel struct {
	*webchatChannel
	queue    chan bus.OutboundMediaMessage
	blocked  chan bus.OutboundMediaMessage
	attempts atomic.Int32
}

func (q *queuedPictureChannel) SendMedia(ctx context.Context, msg bus.OutboundMediaMessage) error {
	attempt := q.attempts.Add(1)
	select {
	case q.queue <- msg:
	default:
		if attempt == 1 {
			q.blocked <- msg
		}
		select {
		case q.queue <- msg:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return q.webchatChannel.SendMedia(ctx, <-q.queue)
}

func assertBothQueuedPicturesStarted(t *testing.T, events <-chan agent.Event, sid string) {
	t.Helper()
	require.Less(t, len(events), cap(events), "the tool-event observer did not fill")
	var starts []string
	for len(events) > 0 {
		event := <-events
		if event.Kind != agent.EventKindToolExecStart {
			continue
		}
		p, ok := event.Payload.(agent.ToolExecStartPayload)
		require.True(t, ok)
		if p.SessionID == sid {
			starts = append(starts, string(p.ToolCallID))
		}
	}
	require.ElementsMatch(t, []string{imageHistoryShownCall, imageHistorySavedCall}, starts, "both picture steps started exactly once and no other tool step started")
}

type queuedPictureIdentity struct {
	callID, filename, contentType, url string
}

func queuedPictureMedia(t *testing.T, frames []wireFrame, sid string) []queuedPictureIdentity {
	t.Helper()
	var pictures []queuedPictureIdentity
	for _, frame := range frames {
		if frame.Type != "media" {
			continue
		}
		var m generated.MediaFrame
		require.NoError(t, json.Unmarshal(frame.raw, &m))
		require.Equal(t, sid, m.SessionId)
		require.NotNil(t, m.ToolCallId)
		require.NotEqual(t, imageHistorySavedCall, *m.ToolCallId, "the second picture must not appear in the live or reloaded tab")
		require.Equal(t, imageHistoryShownCall, *m.ToolCallId)
		require.Len(t, m.Parts, 1)
		p := m.Parts[0]
		require.Equal(t, imageHistoryShownCall+".png", p.Filename)
		require.Equal(t, "image/png", p.ContentType)
		require.NotEmpty(t, p.Url)
		pictures = append(pictures, queuedPictureIdentity{*m.ToolCallId, p.Filename, p.ContentType, p.Url})
	}
	require.LessOrEqual(t, len(pictures), 1, "at most the already-started picture can be shown")
	return pictures
}
