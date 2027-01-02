//go:build s1seams

package gateway

import (
	"context"
	"encoding/json"
	"image/color"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestCreateImageReloadPreservesLiveAndReopenedPictureMetadata(t *testing.T) {
	picture := imagefixture.Picture(t, color.NRGBA{G: 155, A: 255})
	release, flushed, exited := make(chan struct{}), make(chan error, 1), make(chan bool, 1)
	var once sync.Once
	finishReply := func() { once.Do(func() { close(release) }) }
	defer finishReply()
	peer := imagefixture.NewServer(t, func(req imagefixture.Request) imagefixture.Reply {
		reply := imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, `{}`)}
		if req.Fields["prompt"] == imageHistorySavedCall {
			reply.Release, reply.Flushed, reply.Exited = release, flushed, exited
		}
		return reply
	})
	imagefixture.WithAddress(t, func(_, _ string) string { return peer.URL })
	f := imageHistoryFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), imageHistoryWait)
	defer cancel()
	const chat = "picture-reload-view"
	view := f.newConn(chat)
	f.h.handleAttachSession(ctx, chat, f.sid, nil, view)
	require.GreaterOrEqual(t, indexOfType(pagingDrain(t, view), "session_snapshot"), 0)
	turn := startImageReviewTurn(t, ctx, f, chat)
	require.NoError(t, imageHistoryAwait(t, flushed, "second provider reply held one byte short"))
	assertImageHistoryMedia(t, f.sid, awaitImageHistoryMedia(t, ctx, view), imageHistoryShownCall)
	require.Equal(t, map[string]int{imagefixture.Model: 1}, imageReviewUsage(t, f))

	old := f.loop.GetMediaStore()
	live := &services{MediaStore: old}
	reload := &restartServicesState{al: f.loop, cfg: f.loop.GetConfig(), runningServices: live}
	reload.replaceMediaStore()
	fresh, ok := live.MediaStore.(*media.FileMediaStore)
	require.True(t, ok, "reload installed a file media store")
	t.Cleanup(fresh.Stop)
	require.NotSame(t, old, fresh)
	require.Same(t, fresh, f.loop.GetMediaStore())

	finishReply()
	require.False(t, imageHistoryAwait(t, exited, "complete second provider reply"))
	require.NoError(t, imageHistoryAwait(t, turn, "picture turn completion after reload"))
	assertImageHistoryRequests(t, peer.Requests(), imageHistoryShownCall, imageHistorySavedCall)
	assertImageReviewFiles(t, picture)
	require.Equal(t, map[string]int{imagefixture.Model: 2}, imageReviewUsage(t, f), "reload did not lose or duplicate the second count")
	assertImageReloadMedia(t, f.sid, pagingDrain(t, view), imageHistorySavedCall)

	const reopenedChat = "picture-reload-reopen"
	reopened := f.newConn(reopenedChat)
	f.h.handleAttachSession(ctx, reopenedChat, f.sid, nil, reopened)
	frames := pagingDrain(t, reopened)
	require.GreaterOrEqual(t, indexOfType(frames, "session_snapshot"), 0)
	assertImageReloadMedia(t, f.sid, frames, imageHistoryShownCall, imageHistorySavedCall)
}

func TestCreateImageReloadWithStopKeepsSecondPictureOutOfChat(t *testing.T) {
	picture := imagefixture.Picture(t, color.NRGBA{G: 155, A: 255})
	release, flushed, exited := make(chan struct{}), make(chan error, 1), make(chan bool, 1)
	var once sync.Once
	finishReply := func() { once.Do(func() { close(release) }) }
	defer finishReply()
	peer := imagefixture.NewServer(t, func(req imagefixture.Request) imagefixture.Reply {
		reply := imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, `{}`)}
		if req.Fields["prompt"] == imageHistorySavedCall {
			reply.Release, reply.Flushed, reply.Exited = release, flushed, exited
		}
		return reply
	})
	imagefixture.WithAddress(t, func(_, _ string) string { return peer.URL })
	f := imageHistoryFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), imageHistoryWait)
	defer cancel()
	const chat = "picture-reload-view"
	view := f.newConn(chat)
	f.h.handleAttachSession(ctx, chat, f.sid, nil, view)
	require.GreaterOrEqual(t, indexOfType(pagingDrain(t, view), "session_snapshot"), 0)
	turn := startImageReviewTurn(t, ctx, f, chat)
	require.NoError(t, imageHistoryAwait(t, flushed, "second provider reply held one byte short"))
	assertImageReloadMedia(t, f.sid, awaitImageHistoryMedia(t, ctx, view), imageHistoryShownCall)
	require.Equal(t, map[string]int{imagefixture.Model: 1}, imageReviewUsage(t, f))

	old := f.loop.GetMediaStore()
	live := &services{MediaStore: old}
	reload := &restartServicesState{al: f.loop, cfg: f.loop.GetConfig(), runningServices: live}
	reload.replaceMediaStore()
	fresh, ok := live.MediaStore.(*media.FileMediaStore)
	require.True(t, ok, "reload installed a file media store")
	t.Cleanup(fresh.Stop)
	require.NotSame(t, old, fresh)
	require.Same(t, fresh, f.loop.GetMediaStore())

	out, err := f.loop.RequestCancel(ctx, agent.CancelScope{SessionID: f.sid, TurnOnly: true},
		agent.CancelCanceller{UserID: "fixture-person", Channel: "webchat"}, agent.CancelHooks{})
	require.NoError(t, err)
	require.True(t, out.Fired, "Stop was accepted after reload while the second reply was held")
	finishReply()
	require.False(t, imageHistoryAwait(t, exited, "complete second provider reply"))
	require.NoError(t, imageHistoryAwait(t, turn, "picture turn completion after reload"))
	assertImageHistoryRequests(t, peer.Requests(), imageHistoryShownCall, imageHistorySavedCall)
	assertImageReviewFiles(t, picture)
	require.Equal(t, map[string]int{imagefixture.Model: 2}, imageReviewUsage(t, f), "reload did not lose or duplicate the second count")
	assertImageReloadMedia(t, f.sid, pagingDrain(t, view)) // The second picture stays out of the live tab.

	const reopenedChat = "picture-reload-reopen"
	reopened := f.newConn(reopenedChat)
	f.h.handleAttachSession(ctx, reopenedChat, f.sid, nil, reopened)
	frames := pagingDrain(t, reopened)
	require.GreaterOrEqual(t, indexOfType(frames, "session_snapshot"), 0)
	assertImageReloadMedia(t, f.sid, frames, imageHistoryShownCall) // The second picture stays out of reopened chat.
}

func assertImageReloadMedia(t *testing.T, sid string, frames []wireFrame, ids ...string) {
	t.Helper()
	var seen []string
	for _, frame := range frames {
		if frame.Type != "media" {
			continue
		}
		var m generated.MediaFrame
		require.NoError(t, json.Unmarshal(frame.raw, &m))
		require.Equal(t, sid, m.SessionId)
		require.NotNil(t, m.ToolCallId)
		id := *m.ToolCallId
		seen = append(seen, id)
		require.Len(t, m.Parts, 1)
		require.Equal(t, "image", m.Parts[0].Type)
		require.Equal(t, id+".png", m.Parts[0].Filename)
		require.Equal(t, "image/png", m.Parts[0].ContentType)
	}
	require.Equal(t, ids, seen, "one fully described media frame per completed call")
}
