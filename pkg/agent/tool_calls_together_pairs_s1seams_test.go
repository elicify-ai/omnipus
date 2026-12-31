//go:build s1seams

package agent

// B11 (#2486): create_image provider bodies can overlap; names, usage and
// media settle in reply order. Both providers and the existing worker-ready
// observation distinguish a returned body from a settled call.

import (
	"image/color"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func togetherBuiltinPairsCreateImage(t *testing.T) {
	togetherPictureReplyOrder(t, false)
}

func TestToolCallsTogether_PictureFirstFailureKeepsSecond2486(t *testing.T) {
	togetherPictureReplyOrder(t, true)
}

func togetherPictureReplyOrder(t *testing.T, failFirst bool) {
	const (
		callA   = "pair-img-a"
		callB   = "pair-img-b"
		promptA = "together pair image alpha 2486"
		promptB = "together pair image beta 2486"
		nameA   = "together-pair-image-a-2486.png"
		nameB   = "together-pair-image-b-2486.png"
	)
	picA := imagefixture.Picture(t, color.NRGBA{R: 210, G: 40, A: 255})
	picB := imagefixture.Picture(t, color.NRGBA{B: 210, G: 90, A: 255})
	entered := make(chan string, 4)
	allowA, allowB := make(chan struct{}), make(chan struct{})
	var onceA, onceB sync.Once
	releaseA := func() { onceA.Do(func() { close(allowA) }) }
	releaseB := func() { onceB.Do(func() { close(allowB) }) }
	releaseBoth := func() { releaseA(); releaseB() }
	server := loopImageProvider(t, func(req imagefixture.Request) imagefixture.Reply {
		prompt, _ := req.Fields["prompt"].(string)
		select {
		case entered <- prompt:
		default: // Requests records every arrival, including unexpected retries.
		}
		switch prompt {
		case promptA:
			<-allowA
			if failFirst {
				return imagefixture.Reply{Status: http.StatusInternalServerError, Body: []byte(`{"error":{"message":"fixture first picture failed"}}`)}
			}
			return loopImageReply(picA)
		case promptB:
			<-allowB
			return loopImageReply(picB)
		default:
			return imagefixture.Reply{Status: http.StatusBadRequest}
		}
	})
	// Cleanup runs in reverse order. Release even on a fatal overlap assertion,
	// before the turn join and before the fixture closes its HTTP server.
	t.Cleanup(releaseBoth)
	defer releaseBoth()
	f := newLoopImageFixture(t,
		loopImageStep(loopImageCall(callA, promptA, nameA), loopImageCall(callB, promptB, nameB)),
		loopImageTerminal())
	ready := make(chan int, 2)
	f.loop.onToolReplyBodyReady = func(pos int) { ready <- pos }
	sid, done := f.start(t, loopImageChat)

	// HTTP arrival order is unrelated to A/B's positions in the model reply.
	firstArrival := togetherAwaitPictureRequest(t, entered, togetherSettleWait)
	secondArrival := togetherAwaitPictureRequest(t, entered, togetherOverlapWait)
	require.ElementsMatch(t, []string{promptA, promptB}, []string{firstArrival, secondArrival})
	togetherAssertPictureRequests(t, server, promptA, promptB)
	require.Equal(t, []string{callA, callB}, f.started(sid), "the two requests have reply-ordered start receipts")

	releaseB()
	select {
	case pos := <-ready:
		require.Equal(t, 1, pos, "reply slot B's real body returns while slot A is held")
	case <-time.After(togetherSettleWait):
		t.Fatal("reply slot B's real create_image body did not return while slot A was held")
	}
	f.assertDisk(t, nameA, nil)
	f.assertDisk(t, nameB, nil)
	assert.Empty(t, f.mediaFor(t, sid), "a returned body cannot hand media over before settlement")
	f.assertCount(t, sid, 0)
	assert.Empty(t, togetherPictureEnds(f, sid), "the held reply-first slot fences both public ends")

	releaseA()
	require.NoError(t, loopImageAwait(t, done, "turn completed after both image bodies were released"))
	assert.Equal(t, []string{callA, callB}, togetherPictureEnds(f, sid), "both ends publish once in reply order")
	saved, err := readTogetherToolCalls(f.store, sid)
	require.NoError(t, err)
	assert.Equal(t, []string{callA, callB}, togetherCallIDs(saved), "the two saved outcomes retain reply order")
	requests := f.provider.Requests()
	require.Len(t, requests, 2, "one scripted tool-call request followed by one request carrying both outcomes")
	var modelIDs []string
	for _, msg := range requests[1] {
		if msg.Role == "tool" {
			modelIDs = append(modelIDs, msg.ToolCallID)
		}
	}
	assert.Equal(t, []string{callA, callB}, modelIDs, "the next model request receives one outcome per call in reply order")
	togetherAssertPictureRequests(t, server, promptA, promptB)
	msgs := f.mediaFor(t, sid)
	if failFirst {
		f.assertDisk(t, nameA, nil)
		assertLoopImageFailure(t, f, sid, callA, "other",
			"OpenRouter answered with an error. The picture may have been charged, so I didn't try again.", loopImageMayCharge)
		require.Len(t, msgs, 1, "only the successful answer-second picture is handed over")
		f.assertHandedOver(t, msgs[0], callB, nameB, picB)
		f.assertCount(t, sid, 1)
	} else {
		togetherAssertSettledPicture(t, f, sid, callA, nameA, nameB, picA)
		require.Len(t, msgs, 2, "one handover per image, in reply order")
		f.assertHandedOver(t, msgs[0], callA, nameA, picA)
		f.assertHandedOver(t, msgs[1], callB, nameB, picB)
		f.assertCount(t, sid, 2)
	}
	togetherAssertSettledPicture(t, f, sid, callB, nameB, nameA, picB)
}

func togetherAwaitPictureRequest(t *testing.T, entered <-chan string, wait time.Duration) string {
	t.Helper()
	select {
	case prompt := <-entered:
		return prompt
	case <-time.After(wait):
		t.Fatal("expected both create_image bodies open at once in the actual HTTP provider; neither response gate was released")
		return ""
	}
}

func togetherAssertPictureRequests(t *testing.T, server *imagefixture.Server, prompts ...string) {
	t.Helper()
	requests := server.Requests()
	require.Len(t, requests, len(prompts), "exact request count, with no resend")
	got := make([]string, 0, len(requests))
	for _, req := range requests {
		assert.Equal(t, http.MethodPost, req.Method)
		assert.Equal(t, "/api/v1/images", req.Path)
		assert.Equal(t, imagefixture.Model, req.Fields["model"])
		prompt, ok := req.Fields["prompt"].(string)
		require.True(t, ok)
		got = append(got, prompt)
	}
	assert.ElementsMatch(t, prompts, got)
}

func togetherPictureEnds(f *loopImageFixture, sid string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var ids []string
	for _, end := range f.ends {
		if end.SessionID == sid {
			ids = append(ids, string(end.ToolCallID))
		}
	}
	return ids
}

func togetherAssertSettledPicture(t *testing.T, f *loopImageFixture, sid, id, name, siblingName string, picture []byte) {
	t.Helper()
	f.assertDisk(t, name, picture)
	saved := f.savedCall(t, sid, id)
	assert.Equal(t, "success", saved.Status)
	live := f.liveEnd(t, sid, id)
	require.False(t, live.IsError, "call %s must end without error; result: %s", id, live.Result)
	assert.False(t, live.Cancelled)
	savedText, ok := saved.Result["text"].(string)
	require.True(t, ok, "saved result text for %s", id)
	for _, text := range []string{live.Result, savedText, loopImageModelText(t, f, id)} {
		result := loopImageResult(t, text)
		assert.Equal(t, "images/"+name, result.Path, "call %s must return its own picture path", id)
		assert.NotContains(t, result.Path, siblingName)
	}
}
