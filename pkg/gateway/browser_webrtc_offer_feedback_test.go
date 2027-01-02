package gateway

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

func TestDiscardedVideoOfferReportsOnlyItsOwnIdentity(t *testing.T) {
	for _, reason := range []string{"newer offer", "picture replaced", "attachment retired"} {
		t.Run(reason, func(t *testing.T) {
			f := newHandlerContextFixture(t, false)
			const liveID, pendingID = 7, 8
			f.handler.handleWebRTCOffer(f.conn, f.state, "viewer", "user", f.offer(t, nil), f.cfg, f.state.beginWebRTCOffer())
			var live generated.BrowserWebRTCAnswerFrame
			require.NoError(t, json.Unmarshal(answerEnvelope(t, f.conn).data, &live))
			require.NotNil(t, live.OfferId)
			require.Equal(t, liveID, *live.OfferId)

			enters, release := make(chan struct{}, 1), make(chan struct{}, 1)
			f.relay.requestMu.Lock()
			f.relay.enter, f.relay.release = enters, release
			f.relay.requestMu.Unlock()
			defer close(release)
			var pending generated.BrowserWebRTCOfferFrame
			require.NoError(t, json.Unmarshal(f.offer(t, nil), &pending))
			id := pendingID
			pending.OfferId = &id
			raw, err := json.Marshal(pending)
			require.NoError(t, err)
			epoch := f.state.beginWebRTCOffer()
			finished := make(chan struct{})
			go func() {
				defer close(finished)
				f.handler.handleWebRTCOffer(f.conn, f.state, "viewer", "user", raw, f.cfg, epoch)
			}()
			select {
			case <-enters:
			case <-time.After(time.Second):
				t.Fatal("replacement offer did not reach relay")
			}
			switch reason {
			case "newer offer":
				f.state.beginWebRTCOffer()
			case "picture replaced":
				require.NotNil(t, live.CaptureGeneration, "SETUP: initial answer did not name its picture")
				newest := confirmNextOfferPicture(t, f, 1024)
				require.Greater(t, newest.Generation, uint64(*live.CaptureGeneration), "SETUP: picture number did not advance")
				release <- struct{}{}
				awaitFirstPicturePhase(t, finished, "offer did not finish after picture replacement")
				answers, failures := firstPictureOfferReplies(t, f)
				require.Empty(t, failures, "an unnumbered offer must follow the confirmed picture")
				require.Len(t, answers, 1, "only the pending offer should be answered")
				require.Equal(t, &id, answers[0].OfferId)
				require.Equal(t, strPtr("chat"), answers[0].SessionId)
				require.Equal(t, &newest.CaptureID, answers[0].CaptureId)
				require.Equal(t, payloadInt(int(newest.Generation)), answers[0].CaptureGeneration)
				return
			case "attachment retired":
				f.state.clearAttachment()
			}
			select {
			case <-finished:
			case <-time.After(time.Second):
				t.Fatal("discarded negotiation did not end")
			}
			var superseded []int
			for len(f.conn.sendCh) > 0 {
				out := <-f.conn.sendCh
				if !f.conn.canSendFrame(out) {
					continue
				}
				var frame generated.BrowserWebRTCStateFrame
				require.NoError(t, json.Unmarshal(out.data, &frame))
				require.NotEqual(t, "browser_webrtc_answer", frame.Type, "discarded offer must not publish an answer")
				if frame.Type != "browser_webrtc_state" || frame.Reason == nil {
					continue
				}
				require.Equal(t, "offer_superseded", *frame.Reason)
				require.True(t, frame.Available)
				require.NotNil(t, frame.SessionId)
				require.Equal(t, "chat", *frame.SessionId)
				require.NotNil(t, frame.OfferId)
				superseded = append(superseded, *frame.OfferId)
			}
			if reason == "attachment retired" {
				require.Empty(t, superseded)
			} else {
				require.Equal(t, []int{pendingID}, superseded, "the already answered offer must not be named")
			}
		})
	}
}
