package gateway

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

type documentOfferWord struct {
	answer     *generated.BrowserWebRTCAnswerFrame
	superseded bool
}

// One observer owns both kinds of evidence. Waiting for the answer may also
// consume the newest picture notice, and waiting for the picture may see an
// illegal second answer or reason for a previously completed offer.
type documentOfferExchange struct {
	words   map[int]documentOfferWord
	want    browser.CaptureFrameState
	picture *generated.BrowserVideoHealthFrame
}

func newDocumentOfferExchange(offerID int) *documentOfferExchange {
	return &documentOfferExchange{words: map[int]documentOfferWord{offerID: {}}}
}

func (w *documentOfferExchange) watchPicture(confirmed browser.CaptureFrameState) {
	if w.want.CaptureID != confirmed.CaptureID || w.want.Generation != confirmed.Generation || w.want.Timestamp != confirmed.Timestamp {
		w.picture = nil
	}
	w.want = confirmed
}

func (w *documentOfferExchange) recordWord(t *testing.T, id *int, word documentOfferWord) {
	t.Helper()
	require.NotNil(t, id, "a terminal message must address its offer")
	prior, expected := w.words[*id]
	require.True(t, expected, "terminal message for offer %d, which was not sent in this exchange", *id)
	require.True(t, prior.answer == nil && !prior.superseded, "offer %d got more than one terminal message", *id)
	w.words[*id] = word
}

func (w *documentOfferExchange) observe(t *testing.T, raw []byte) {
	t.Helper()
	var frameType struct {
		Type string `json:"type"`
	}
	require.NoError(t, json.Unmarshal(raw, &frameType))
	switch frameType.Type {
	case string(generated.WsFrameTypeBrowserWebrtcAnswer):
		var answer generated.BrowserWebRTCAnswerFrame
		require.NoError(t, json.Unmarshal(raw, &answer))
		w.recordWord(t, answer.OfferId, documentOfferWord{answer: &answer})
		if answer.CaptureGeneration != nil && *answer.CaptureGeneration < int(w.want.Generation) {
			t.Logf("video wire ordering: offer=%d answer_picture=%d newest_picture=%d newest_notice_before_answer=%t", *answer.OfferId, *answer.CaptureGeneration, w.want.Generation, w.picture != nil)
		}
	case string(generated.WsFrameTypeBrowserWebrtcState):
		var state generated.BrowserWebRTCStateFrame
		require.NoError(t, json.Unmarshal(raw, &state))
		if state.Reason != nil {
			require.Equal(t, "offer_superseded", *state.Reason, "only explicit supersession can trigger a replacement offer")
			w.recordWord(t, state.OfferId, documentOfferWord{superseded: true})
		}
	case string(generated.WsFrameTypeBrowserVideoHealth):
		var health generated.BrowserVideoHealthFrame
		require.NoError(t, json.Unmarshal(raw, &health))
		if health.CaptureGeneration != nil && *health.CaptureGeneration == int(w.want.Generation) && health.RtpTimestamp != nil {
			require.Equal(t, strPtr(w.want.CaptureID), health.CaptureId)
			require.Equal(t, int(w.want.Timestamp), *health.RtpTimestamp)
			w.picture = &health
		}
	}
}

func (w *documentOfferExchange) read(t *testing.T, frames <-chan []byte, deadline <-chan time.Time, missing string) []byte {
	t.Helper()
	select {
	case raw, ok := <-frames:
		require.True(t, ok, "viewer disconnected: %s", missing)
		w.observe(t, raw)
		return raw
	case <-deadline:
		t.Fatal(missing)
		return nil
	}
}

func (w *documentOfferExchange) waitWord(t *testing.T, f documentVideoOfferFixture, offerID int) documentOfferWord {
	t.Helper()
	deadline := time.After(offerDocumentWait)
	missing := fmt.Sprintf("offer %d received neither an answer nor offer_superseded", offerID)
	for {
		if word := w.words[offerID]; word.answer != nil || word.superseded {
			return word
		}
		w.read(t, f.frames, deadline, missing)
	}
}

func (w *documentOfferExchange) requireAnswerOrRetry(t *testing.T, f documentVideoOfferFixture, newest browser.CaptureFrameState, offerID int) generated.BrowserWebRTCAnswerFrame {
	t.Helper()
	word := w.waitWord(t, f, offerID)
	t.Logf("video first offer terminal: offer=%d superseded=%t", offerID, word.superseded)
	if word.superseded {
		retryID := offerID + 1
		w.words[retryID] = documentOfferWord{}
		f.sendOffer(t, retryID)
		word = w.waitWord(t, f, retryID)
		require.NotNil(t, word.answer, "replacement offer %d was again superseded without another page change", retryID)
	}
	a := *word.answer
	require.NotEmpty(t, a.Sdp)
	require.Equal(t, strPtr(newest.CaptureID), a.CaptureId, "the answer must belong to this capture")
	require.NotNil(t, a.CaptureGeneration)
	require.Positive(t, *a.CaptureGeneration)
	require.LessOrEqual(t, *a.CaptureGeneration, int(newest.Generation), "an answer cannot announce an unseen future picture")
	return a
}

// After the newest health frame, provoke a response on the same critical
// writer queue. Keep checking both offer numbers up through that response;
// don't return after the first terminal and silently ignore queued duplicates.
func (w *documentOfferExchange) checkThroughWriterFence(t *testing.T, f documentVideoOfferFixture) {
	t.Helper()
	const probe = "omnipus-recovery-writer-probe"
	require.NoError(t, f.viewer.WriteMessage(websocket.TextMessage, []byte(`{"type":"`+probe+`"}`)))
	deadline := time.After(offerDocumentWait)
	for {
		raw := w.read(t, f.frames, deadline, "viewer did not receive the writer fence after picture confirmation")
		var reply generated.ErrorFrame
		require.NoError(t, json.Unmarshal(raw, &reply))
		if reply.Type == "error" && strings.Contains(reply.Message, probe) {
			break
		}
	}
	for id, word := range w.words {
		require.True(t, (word.answer != nil) != word.superseded, "offer %d must receive exactly one terminal message", id)
	}
}
