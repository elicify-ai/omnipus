package agent

// Review round 5 at the agent's real provider call site, with the real
// Anthropic adapter as the primary:
//
//   - cr/sfh R5-1, pta B1: a typed refusal inside an Anthropic stream
//     (`event: error`, error.error_type refusal / content_policy_violation,
//     neutral wording) stops the turn — on the first request and on the
//     effort-free resend — with no fallback and the content-policy message.
//   - cr/sfh/pta R5-2: an HTTP 400 that only names an overflow code inside an
//     identifier is an ordinary rejection: the configured fallback answers
//     and the conversation is not shortened.
//
// Oracle: https://openrouter.ai/docs/api-reference/errors (Anthropic
// Messages: error.error_type on the SSE error event) and the review rows,
// written before the change. Only the HTTP edge is scripted.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	anthropicprovider "github.com/elicify-ai/omnipus/pkg/providers/anthropic"
	"github.com/elicify-ai/omnipus/pkg/providers/effortdialect"
)

const anthropicTurnMessageStart = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":\"claude-x\",\"stop_reason\":null,\"usage\":{\"input_tokens\":9,\"output_tokens\":0}}}\n\n"

// anthropicReply is one scripted answer: an HTTP error (status, body) or,
// with sse set, a 200 Anthropic event stream.
type anthropicReply struct {
	status int
	body   string
	sse    string
}

type anthropicEndpoint struct {
	mu      sync.Mutex
	replies []anthropicReply
	bodies  []map[string]any
}

func newAnthropicEndpoint(t *testing.T, replies ...anthropicReply) (*anthropicEndpoint, string) {
	t.Helper()
	e := &anthropicEndpoint{replies: replies}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		e.mu.Lock()
		i := len(e.bodies)
		e.bodies = append(e.bodies, body)
		e.mu.Unlock()
		reply := anthropicReply{sse: anthropicTurnMessageStart}
		if i < len(e.replies) {
			reply = e.replies[i]
		}
		if reply.sse != "" {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(reply.sse))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(reply.status)
		_, _ = w.Write([]byte(reply.body))
	}))
	t.Cleanup(srv.Close)
	return e, srv.URL
}

func (e *anthropicEndpoint) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.bodies)
}

// newAnthropicPrimaryFixture binds the turn to an Anthropic-protocol primary
// and an OpenAI-compatible fallback, both scripted.
func newAnthropicPrimaryFixture(t *testing.T, primaryURL, fallbackURL, effort string) *routing1340ReviewFixture {
	t.Helper()
	cfg := &config.Config{}
	cfg.Providers = append(cfg.Providers,
		&config.ModelConfig{Provider: "anthropic", Model: "claude-x", APIBase: primaryURL},
		&config.ModelConfig{Provider: "openrouter", Model: "fallback-m", APIBase: fallbackURL})
	candidates := []providers.FallbackCandidate{{Provider: "anthropic", Model: "claude-x"}, {Provider: "openrouter", Model: "fallback-m"}}
	a := &AgentInstance{ID: "anthropic-refusal-agent", Model: "claude-x", Candidates: candidates}
	a.storeProviderPoolBuild(buildProviderPool(cfg, candidates, a.ID))
	f := newRouting1340ReviewFixture(t, cfg, a)
	f.selectProvider(t)
	if effort != "" {
		if f.rt.llmOpts == nil {
			f.rt.llmOpts = map[string]any{}
		}
		f.rt.llmOpts[effortdialect.EffortOptionKey] = effort
	}
	f.rt.ts.al = f.al
	streamFormatRulingTurn(t, f)
	return f
}

func typedRefusalEvent(errorType string) string {
	return anthropicTurnMessageStart + "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"invalid_request_error\",\"message\":\"The request was declined.\",\"error_type\":\"" + errorType + "\"}}\n\n"
}

func TestRefusalRule_AnthropicStreamRefusalStopsTheTurn(t *testing.T) {
	const effortRejected = `{"type":"error","error":{"type":"invalid_request_error","message":"output_config.effort: Extra inputs are not permitted"}}`
	for _, tc := range []struct {
		name        string
		effort      string
		replies     []anthropicReply
		wantPrimary int
	}{
		{"refusal on the first request", "", []anthropicReply{{sse: typedRefusalEvent("refusal")}}, 1},
		{"content_policy_violation on the first request", "", []anthropicReply{{sse: typedRefusalEvent("content_policy_violation")}}, 1},
		{"refusal on the effort-free resend", "high", []anthropicReply{{status: http.StatusBadRequest, body: effortRejected}, {sse: typedRefusalEvent("refusal")}}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			primary, primaryURL := newAnthropicEndpoint(t, tc.replies...)
			fallback, fallbackURL := newScriptedEndpoint(t)
			f := newAnthropicPrimaryFixture(t, primaryURL, fallbackURL, tc.effort)

			resp, err := f.rt.callProviderOnce(f.rf.callMessages, nil)

			require.Equal(t, tc.wantPrimary, primary.count(), "the primary's requests (premise for the resend row: the effort resend ran)")
			require.Error(t, err, "the refusal stops the turn")
			require.Nil(t, resp)
			require.Empty(t, fallback.snapshot(), "a refusal is never routed to the fallback")
			require.Empty(t, formatRulingFallbackEvents(f), "no fallback line")
			fe := providers.ClassifyError(err, "anthropic", "claude-x")
			require.NotNil(t, fe, "err = %v", err)
			require.Equal(t, providers.FailoverFormat, fe.Reason)
			require.False(t, fe.IsRetriable())
			require.Equal(t, CodeContentPolicy, TranslateTurnError(err).Code, "the user reads the content-policy message")
		})
	}
}

func TestRefusalRule_HTTPOverflowIdentifierFallsBack(t *testing.T) {
	primary, primaryURL := newScriptedEndpoint(t, scriptedReply{status: http.StatusBadRequest,
		body: `{"error":{"type":"invalid_request_error","message":"Invalid schema for function lookup_context_length_exceeded"}}`})
	fallback, fallbackURL := newScriptedEndpoint(t)
	f := newRejectionFixture(t, primaryURL, fallbackURL, "fallback-m", "")
	f.rt.ts.al = f.al
	before := len(f.rf.callMessages)

	f.rr.callLLMWithRetries()

	require.NoError(t, f.rf.err)
	require.NotNil(t, f.rf.response)
	require.Equal(t, "ok", f.rf.response.Content, "the configured fallback answers an ordinary rejection")
	require.Len(t, primary.snapshot(), 1)
	require.Len(t, fallback.snapshot(), 1)
	require.Len(t, f.rf.callMessages, before, "the conversation was not shortened")
	require.False(t, f.rt.ts.mediaRetryDone.Load())
}

// Review round 6 (sfh FINAL-1): a context overflow carried only in
// error.error_type on an Anthropic stream (neutral message) is a context
// overflow at the call site — first request and effort-free resend — and the
// turn's own recovery shortens the conversation and answers.
const typedOverflowEvent = anthropicTurnMessageStart + "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"invalid_request_error\",\"message\":\"The request was rejected.\",\"error_type\":\"context_length_exceeded\"}}\n\n"

func TestRefusalRule_AnthropicStreamTypedOverflowStopsTheChain(t *testing.T) {
	const effortRejected = `{"type":"error","error":{"type":"invalid_request_error","message":"output_config.effort: Extra inputs are not permitted"}}`
	for _, tc := range []struct {
		name        string
		effort      string
		replies     []anthropicReply
		wantPrimary int
	}{
		{"overflow on the first request", "", []anthropicReply{{sse: typedOverflowEvent}}, 1},
		{"overflow on the effort-free resend", "high", []anthropicReply{{status: http.StatusBadRequest, body: effortRejected}, {sse: typedOverflowEvent}}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			primary, primaryURL := newAnthropicEndpoint(t, tc.replies...)
			fallback, fallbackURL := newScriptedEndpoint(t)
			f := newAnthropicPrimaryFixture(t, primaryURL, fallbackURL, tc.effort)

			resp, err := f.rt.callProviderOnce(f.rf.callMessages, nil)

			require.Equal(t, tc.wantPrimary, primary.count(), "the primary's requests (premise for the resend row: the effort resend ran)")
			require.Error(t, err)
			require.Nil(t, resp)
			require.Empty(t, fallback.snapshot(), "an overflow is never routed to the fallback")
			fe := providers.ClassifyError(err, "anthropic", "claude-x")
			require.NotNil(t, fe, "err = %v", err)
			require.Equal(t, providers.FailoverContextOverflow, fe.Reason)
			require.False(t, fe.IsRetriable())
			require.Equal(t, CodeContextTooLong, TranslateTurnError(err).Code)
		})
	}
}

// The turn-level recovery: the real Anthropic adapter's typed-overflow error
// on the first attempt, older plain history the turn may shed, and an answer
// on the shortened retry (the plain-history relief fixture).
func TestRefusalRule_AnthropicStreamTypedOverflowGetsRelief(t *testing.T) {
	_, url := newAnthropicEndpoint(t, anthropicReply{sse: typedOverflowEvent})
	_, rejection := anthropicprovider.NewProviderWithBaseURL("test-token", url).ChatStream(context.Background(),
		[]providers.Message{{Role: "user", Content: "hi"}}, nil, "claude-x", map[string]any{"max_tokens": 256}, nil, nil)
	require.Error(t, rejection, "premise: the real adapter reports the stream error")

	const answer = "Recovered from overflow"
	p := plainHistoryRejectOnce(rejection, answer)
	al, agent, _ := newPlainHistoryLoop(t, p)
	key := "agent:" + agent.ID + ":anthropic-typed-overflow"
	seedPlainHistory(t, agent, key, append(plainHistoryExchange(1), plainHistoryExchange(2)...))

	response, routed, err := al.processMessageAsPrimaryForTest(context.Background(), bus.InboundMessage{
		Channel: "test", ChatID: "anthropic-typed-overflow", Sender: bus.SenderInfo{CanonicalID: "user1"}, SessionKey: key, Content: "Trigger message",
	})
	require.Same(t, agent, routed)
	require.NoError(t, err, "the overflow is relieved by shortening the conversation")
	require.Equal(t, answer, response)
	assertPlainHistoryShrink(t, p.recorded(), "USER-SOURCE-1-END", "ASSISTANT-SOURCE-1-END")
}
