package gateway

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/stretchr/testify/require"
)

const (
	firstPictureOfferWait   = 5 * time.Second // Fixture rendezvous, not the product deadline.
	firstPictureFirstAnswer = 30 * time.Second
)

func TestWebRTCOfferTracksNewestConfirmedPicture(t *testing.T) {
	t.Run("change_before_search_answers_for_new_picture", func(t *testing.T) {
		f := newHandlerContextFixture(t, false)
		// The offer is admitted before the page changes; its handler has not
		// been scheduled yet, so the address search cannot have begun.
		epoch, data := f.state.beginWebRTCOffer(), f.offer(t, nil)
		want := confirmNextOfferPicture(t, f, 811)
		done := startFirstPictureOffer(t, f, epoch, data)
		awaitFirstPicturePhase(t, done, "offer did not finish after page changed before search")
		requireFirstPictureAnswer(t, f, want)
	})

	t.Run("change_during_search_answers_for_new_picture", func(t *testing.T) {
		f := newHandlerContextFixture(t, false)
		entered, complete := holdFirstPictureSearch(f)
		done := startFirstPictureOffer(t, f, f.state.beginWebRTCOffer(), f.offer(t, nil))
		awaitFirstPicturePhase(t, entered, "SETUP: offer did not enter address search")
		want := confirmNextOfferPicture(t, f, 812)
		complete()
		awaitFirstPicturePhase(t, done, "offer did not finish after search completed")
		requireFirstPictureAnswer(t, f, want)
	})

	t.Run("change_after_search_answers_for_new_picture", func(t *testing.T) {
		f, finished, deliver := newFirstPicturePostSearchFixture(t)
		done := startFirstPictureOffer(t, f, f.state.beginWebRTCOffer(), f.offer(t, nil))
		awaitFirstPicturePhase(t, finished, "SETUP: search did not finish")
		want := confirmNextOfferPicture(t, f, 813)
		deliver()
		awaitFirstPicturePhase(t, done, "offer did not send its prepared answer")
		requireFirstPictureAnswer(t, f, want)
	})

	t.Run("two_changes_during_search_answer_only_for_last_picture", func(t *testing.T) {
		f := newHandlerContextFixture(t, false)
		entered, complete := holdFirstPictureSearch(f)
		done := startFirstPictureOffer(t, f, f.state.beginWebRTCOffer(), f.offer(t, nil))
		awaitFirstPicturePhase(t, entered, "SETUP: offer did not enter address search")
		first := confirmNextOfferPicture(t, f, 814)
		want := confirmNextOfferPicture(t, f, 815)
		require.Greater(t, want.Generation, first.Generation, "SETUP: both changes must advance the picture")
		complete()
		awaitFirstPicturePhase(t, done, "offer did not finish after two changes")
		requireFirstPictureAnswer(t, f, want)
	})

	t.Run("continuous_changes_supersede_offer_within_first_answer_limit", testFirstPictureChurn)

	t.Run("explicit_picture_that_becomes_stale_is_superseded_not_retagged", func(t *testing.T) {
		f := newHandlerContextFixture(t, false)
		old := f.capture.FrameState()
		entered, complete := holdFirstPictureSearch(f)
		done := startFirstPictureOffer(t, f, f.state.beginWebRTCOffer(), f.offer(t, &old))
		awaitFirstPicturePhase(t, entered, "SETUP: offer with the current claim did not enter address search")
		confirmNextOfferPicture(t, f, 816)
		complete()
		awaitFirstPicturePhase(t, done, "explicit stale offer was not refused")
		requireFirstPictureSuperseded(t, f)
	})

	t.Run("does_not_reply_while_new_picture_is_unconfirmed", func(t *testing.T) {
		f, finished, deliver := newFirstPicturePostSearchFixture(t)
		done := startFirstPictureOffer(t, f, f.state.beginWebRTCOffer(), f.offer(t, nil))
		awaitFirstPicturePhase(t, finished, "SETUP: search did not finish before opening an unconfirmed picture")
		old := f.capture.FrameState()
		pending, err := f.capture.BeginFrameTransition(old.TargetID, 0, 0, old.Scale)
		require.NoError(t, err, "SETUP: begin unconfirmed page")
		require.Greater(t, pending.Generation, old.Generation, "SETUP: page did not change")
		require.False(t, pending.Ready, "SETUP: replacement is already confirmed")
		deliver()
		// A bounded quiet window after delivering the SDP catches immediate
		// stale answers and refusals. Positive confirmation then has to end it.
		quiet := time.NewTimer(250 * time.Millisecond)
		defer quiet.Stop()
		select {
		case queued := <-f.conn.sendCh:
			t.Fatalf("offer replied while picture %d was unconfirmed: %s", pending.Generation, queued.data)
		case <-done:
			t.Fatal("offer ended while the new picture was still unconfirmed")
		case <-quiet.C:
		}
		want := confirmNextOfferPicture(t, f, 817)
		awaitFirstPicturePhase(t, done, "offer did not finish after new picture confirmation")
		requireFirstPictureAnswer(t, f, want)
	})
}

func testFirstPictureChurn(t *testing.T) {
	f := newHandlerContextFixture(t, false)
	entered, complete := holdFirstPictureSearch(f)
	start := time.Now()
	done := startFirstPictureOffer(t, f, f.state.beginWebRTCOffer(), f.offer(t, nil))
	awaitFirstPicturePhase(t, entered, "SETUP: offer did not enter address search")
	advance := func(target string) {
		before := f.capture.FrameState()
		pending, err := f.capture.BeginFrameTransition(target, 0, 0, before.Scale)
		require.NoError(t, err, "SETUP: change unconfirmed page")
		require.Greater(t, pending.Generation, before.Generation, "SETUP: page did not change")
		require.False(t, pending.Ready, "SETUP: churn unexpectedly confirmed a picture")
	}
	advance("pending-a")
	advance("pending-b")
	complete()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	// Allow writer/goroutine scheduling at the 30 s boundary, not a new
	// per-picture budget. Never cancel the request to manufacture a refusal.
	const schedulingSlack = 500 * time.Millisecond
	deadline := time.NewTimer(time.Until(start.Add(firstPictureFirstAnswer + schedulingSlack)))
	defer deadline.Stop()
	for next := 0; ; {
		select {
		case <-done:
			require.LessOrEqual(t, time.Since(start), firstPictureFirstAnswer+schedulingSlack, "churn exceeded the first-answer budget")
			requireFirstPictureSuperseded(t, f)
			return
		case <-tick.C:
			advance([]string{"pending-a", "pending-b"}[next])
			next = 1 - next
		case <-deadline.C:
			t.Fatal("no offer_superseded within the first-answer budget during ongoing page changes")
		}
	}
}

func confirmNextOfferPicture(t *testing.T, f handlerContextFixture, width int) browser.CaptureFrameState {
	t.Helper()
	before := f.capture.FrameState()
	// Drive the real capture identity with measured replacement geometry from
	// the browser fixture. Signaling confirmation is measured geometry;
	// committing a boundary also represents a usable picture for these cases.
	const height, scale = 600, 1.0
	f.observeViewport(width, height, scale)
	frame, err := f.capture.BeginFrameTransition(before.TargetID, width, height, scale)
	require.NoError(t, err, "SETUP: measure replacement picture")
	require.Greater(t, frame.Generation, before.Generation, "SETUP: replacement must get a new picture number")
	require.True(t, f.capture.CommitFrameBoundary(frame.Generation, frame.TargetID, 99), "SETUP: could not commit replacement picture")
	return frame
}

func holdFirstPictureSearch(f handlerContextFixture) (<-chan struct{}, func()) {
	f.relay.enter, f.relay.release = make(chan struct{}, 1), make(chan struct{})
	return f.relay.enter, sync.OnceFunc(func() { close(f.relay.release) })
}

// The transport has produced its answer before the gate opens. The handler
// hasn't received it yet, which places this edge after search and before
// selection/enqueue of picture metadata, independent of scheduler timing.
type firstPicturePostSearchRelay struct {
	*handlerContextRelay
	finished chan struct{}
	deliver  chan struct{}
	once     sync.Once
}

func (r *firstPicturePostSearchRelay) HandleViewerOfferHandleRequest(ctx, parent context.Context, epoch uint64, viewer, sdp string) (string, any, error) {
	answer, handle, err := r.handlerContextRelay.HandleViewerOfferHandleRequest(ctx, parent, epoch, viewer, sdp)
	if err != nil {
		return answer, handle, err
	}
	r.once.Do(func() { close(r.finished) })
	select {
	case <-r.deliver:
		return answer, handle, nil
	case <-ctx.Done():
		return "", handle, ctx.Err()
	}
}

func newFirstPicturePostSearchFixture(t *testing.T) (handlerContextFixture, <-chan struct{}, func()) {
	t.Helper()
	f := newHandlerContextFixture(t, false)
	old, geometry := f.capture, f.capture.FrameState()
	key := f.manager.BrowsingKey().String()
	old.SetOnStopped(func() { f.manager.ClearCaptureSession(old); f.handler.captures.removeIfCurrent(key, old) })
	old.Stop()
	r := &firstPicturePostSearchRelay{handlerContextRelay: &handlerContextRelay{}, finished: make(chan struct{}), deliver: make(chan struct{})}
	cs, err := browser.NewCaptureSessionWithDeps(nil, f.agentID, r, fakeEncoderStarter(new(int32), nil), nil)
	require.NoError(t, err, "SETUP: create capture with post-search gate")
	t.Cleanup(cs.Stop)
	_, err = cs.BeginFrameTransition(geometry.TargetID, geometry.Width, geometry.Height, geometry.Scale)
	require.NoError(t, err, "SETUP: set initial picture")
	got, err := f.manager.EnsureCaptureSessionForPanel("panel", func() (*browser.CaptureSession, error) { return cs, nil })
	require.NoError(t, err, "SETUP: install replacement capture")
	require.Same(t, cs, got, "SETUP: panel must use the gated capture")
	f.handler.captures.set(key, cs)
	f.capture, f.relay = cs, r.handlerContextRelay
	return f, r.finished, sync.OnceFunc(func() { close(r.deliver) })
}

func startFirstPictureOffer(t *testing.T, f handlerContextFixture, epoch uint64, data []byte) <-chan struct{} {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.handler.handleWebRTCOffer(f.conn, f.state, "viewer", "user", data, f.cfg, epoch)
	}()
	t.Cleanup(func() {
		f.state.invalidateWebRTCOffer()
		awaitFirstPicturePhase(t, done, "SETUP: canceled offer goroutine did not drain")
	})
	return done
}

func awaitFirstPicturePhase(t *testing.T, phase <-chan struct{}, failure string) {
	t.Helper()
	select {
	case <-phase:
	case <-time.After(firstPictureOfferWait):
		t.Fatal(failure)
	}
}

func requireFirstPictureAnswer(t *testing.T, f handlerContextFixture, want browser.CaptureFrameState) {
	t.Helper()
	answers, failures := firstPictureOfferReplies(t, f)
	require.Empty(t, failures, "offer was refused instead of naming picture %d", want.Generation)
	require.Len(t, answers, 1, "expected exactly one answer for the admitted offer")
	a := answers[0]
	require.Equal(t, payloadInt(7), a.OfferId)
	require.Equal(t, strPtr("chat"), a.SessionId)
	require.Equal(t, strPtr(want.CaptureID), a.CaptureId)
	require.Equal(t, payloadInt(int(want.Generation)), a.CaptureGeneration, "answer did not name the newest confirmed picture")
}

func requireFirstPictureSuperseded(t *testing.T, f handlerContextFixture) {
	t.Helper()
	answers, failures := firstPictureOfferReplies(t, f)
	require.Empty(t, answers, "discarded offer must not publish a video answer")
	require.Len(t, failures, 1, "expected one terminal refusal")
	state := failures[0]
	require.Equal(t, "offer_superseded", *state.Reason)
	require.Equal(t, payloadInt(7), state.OfferId, "refusal must match the admitted offer")
	require.Equal(t, strPtr("chat"), state.SessionId)
	require.True(t, state.Available, "discarded offer must leave video available for another offer")
}

func firstPictureOfferReplies(t *testing.T, f handlerContextFixture) (answers []generated.BrowserWebRTCAnswerFrame, failures []generated.BrowserWebRTCStateFrame) {
	t.Helper()
	// Inspect every critical frame after the handler has finished, including
	// duplicates and supersessions; the writer uses the same admission check.
	for len(f.conn.sendCh) > 0 {
		queued := <-f.conn.sendCh
		var state generated.BrowserWebRTCStateFrame
		require.NoError(t, json.Unmarshal(queued.data, &state), "decode offer reply")
		switch state.Type {
		case string(generated.WsFrameTypeBrowserWebrtcAnswer):
			var answer generated.BrowserWebRTCAnswerFrame
			require.NoError(t, json.Unmarshal(queued.data, &answer), "decode video answer")
			require.True(t, f.conn.canSendFrame(queued), "video answer is not writable: %s", queued.data)
			answers = append(answers, answer)
		case string(generated.WsFrameTypeBrowserWebrtcState):
			if state.Reason != nil {
				require.True(t, f.conn.canSendFrame(queued), "terminal refusal is not writable: %s", queued.data)
				failures = append(failures, state)
			}
		}
	}
	return answers, failures
}
