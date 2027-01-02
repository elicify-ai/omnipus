package agent

// Review round 4 at the agent's real failure path (callLLMWithRetries →
// handleAttemptFailure): a recognised content-policy refusal is never turned
// into another outcome. cr R4-1: a refusal whose text also names an image
// must not become the synthetic "I can't view images" answer; pta R4-3: a
// refusal with PDF wording (including a 413) spends no PDF recovery, while a
// streamed context overflow still gets exactly one. pta R4-4: policy-looking
// 402/429/5xx keep the message the user has always read for them.
//
// Oracle: the review rows and the provider error shapes (OpenAI/OpenRouter
// {"error":{"code","message"}}), written before the change. Only the HTTP
// edge is scripted.

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

const tinyPNG = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

func imageTurnFixture(t *testing.T, primaryURL, fallbackURL string) *routing1340ReviewFixture {
	t.Helper()
	f := newRejectionFixture(t, primaryURL, fallbackURL, "fallback-m", "")
	f.rt.ts.al = f.al
	msgs := []providers.Message{{Role: "user", Content: "what is in this picture?", Media: []string{tinyPNG}}}
	f.rf.callMessages = msgs
	f.ri.messages = msgs
	return f
}

func TestRefusalRule_PolicyRefusalWithImageWordingIsNotSynthesized(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"policy code", `{"error":{"code":"content_policy_violation","message":"This model does not support image input of this kind."}}`},
		{"decision prose", `{"error":{"type":"invalid_request_error","message":"Image not supported: request blocked by content filter."}}`},
	} {
		for _, withFallback := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/fallback=%t", tc.name, withFallback), func(t *testing.T) {
				primary, primaryURL := newScriptedEndpoint(t, scriptedReply{status: http.StatusBadRequest, body: tc.body})
				fallbackURL := ""
				var fallback *scriptedEndpoint
				if withFallback {
					fallback, fallbackURL = newScriptedEndpoint(t)
				}
				f := imageTurnFixture(t, primaryURL, fallbackURL)

				f.rr.callLLMWithRetries()

				require.Len(t, primary.snapshot(), 1, "a refusal is asked once")
				if fallback != nil {
					require.Empty(t, fallback.snapshot(), "a refusal is never routed to the fallback")
				}
				require.Error(t, f.rf.err, "the refusal survives")
				require.Nil(t, f.rf.response, "no synthetic answer")
				assert.Equal(t, CodeContentPolicy, TranslateTurnError(f.rf.err).Code)
				assert.False(t, f.rt.ts.imageRetryDone.Load(), "the image synthesis did not run")
			})
		}
	}
}

// Control: an ordinary image rejection on the only candidate still gets the
// friendly synthesis, so the absence above is not a dead path.
func TestRefusalRule_OrdinaryImageRejectionStillSynthesized(t *testing.T) {
	_, primaryURL := newScriptedEndpoint(t, scriptedReply{status: http.StatusBadRequest,
		body: `{"error":{"type":"invalid_request_error","message":"This model does not support image input."}}`})
	f := imageTurnFixture(t, primaryURL, "")

	f.rr.callLLMWithRetries()

	require.NoError(t, f.rf.err)
	require.NotNil(t, f.rf.response)
	assert.Contains(t, f.rf.response.Content, "I can't view images")
	assert.True(t, f.rt.ts.imageRetryDone.Load())
}

// pta R4-3: a recognised refusal with PDF or media wording spends no PDF
// recovery — HTTP 400, HTTP 413 and a streamed refusal.
func TestPDFRecovery_PolicyWithPDFWordingNeverRecovers(t *testing.T) {
	for _, tc := range []struct {
		name          string
		status        int
		code, message string
	}{
		{"400 policy code, PDF wording", 400, "content_policy_violation", "PDF input is unsupported"},
		{"413 policy code, PDF wording", 413, "content_policy_violation", "PDF document too large"},
		{"413 decision prose", 413, "request_too_large", "PDF upload blocked by content filter"},
		{"stream decision prose, PDF wording", 200, "400", "PDF input blocked by content filter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			peer := pdfFix5NewStreamPeer(t, tc.status, tc.code, tc.message)
			f, data := pdfFix5StreamingFlow(t, peer, false)
			f.rr.callLLMWithRetries()
			bodies := peer.requests()
			require.NotEmpty(t, bodies)
			require.Equal(t, [][]byte{data}, pdf1968BodyPDFs(t, bodies[0]), "premise: the native PDF was sent")
			assert.Len(t, bodies, 1, "a refusal never resubmits the PDF as text")
			require.Error(t, f.rf.err)
			assert.Equal(t, CodeContentPolicy, TranslateTurnError(f.rf.err).Code)
			assert.False(t, f.rt.ts.mediaRetryDone.Load(), "no PDF recovery was spent")
			assert.Nil(t, f.rf.response)
		})
	}
}

// pta R4-4: the status exceptions keep the message the user reads.
func TestRefusalRule_StatusExceptionsKeepTheirMessage(t *testing.T) {
	const policyBody = `{"error":{"code":"content_policy_violation","message":"Request blocked by content filter."}}`
	for _, tc := range []struct {
		status int
		want   LLMErrorCode
	}{
		{402, CodeQuotaBilling},
		{429, CodeRateLimited},
		{503, CodeProviderError},
		{403, CodeContentPolicy}, // control: the exception list is exactly 402, 429 and 5xx
	} {
		got := TranslateTurnError(&common.ProviderError{Status: tc.status, Body: policyBody}).Code
		assert.Equal(t, tc.want, got, "status %d", tc.status)
	}
}
