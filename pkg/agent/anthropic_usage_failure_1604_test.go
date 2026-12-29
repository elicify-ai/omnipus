//go:build goolm && stdjson

package agent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/providers"
	anthropicprovider "github.com/elicify-ai/omnipus/pkg/providers/anthropic"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const (
	anthropic1604ID            = "anthropic"
	anthropic1604Model         = "claude-sonnet-4-6"
	anthropic1604InputTokens   = 9 // the input_tokens value in message_start below
	anthropic1604Partial       = "A partial answer."
	anthropic1604ProviderWords = "The service is temporarily overloaded"
	// Use a short real silence limit; the final notice expresses positive
	// silence in whole minutes, rounded up.
	anthropic1604Silence = 400 * time.Millisecond
	anthropic1604Opening = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1604\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":\"" + anthropic1604Model + "\",\"stop_reason\":null,\"usage\":{\"input_tokens\":9,\"output_tokens\":0}}}\n\n" +
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"" + anthropic1604Partial + "\"}}\n\n"
)

type anthropic1604End int

const (
	anthropic1604ShortBody anthropic1604End = iota
	anthropic1604APIError
	anthropic1604InvalidBlock
	anthropic1604Stall
)

// #1604 and notifications spec §13.2/§14.1: usage in message_start does not
// mean the provider sent an error. A real error event still quotes its author.
func TestAnthropicStreamUsageFailure1604(t *testing.T) {
	t.Run("short_body_names_network_cause_and_keeps_usage", func(t *testing.T) {
		turn := runAnthropic1604Turn(t, anthropic1604ShortBody)
		require.ErrorIs(t, turn.err, io.ErrUnexpectedEOF, "a short HTTP body, not a clean SSE end")
		for i, a := range turn.attempts {
			assert.Equal(t, "network", a.Class, "incident class for dropped connection on attempt %d", i+1)
			assert.Equal(t, "connection_dropped", a.Reason, "incident reason for short body on attempt %d", i+1)
			assert.Empty(t, a.ProviderSays, "no provider error message was sent on attempt %d", i+1)
		}
		savedNotice := turn.assertNotice(t, "network", "I couldn't reach Anthropic ("+turn.host+"): the connection dropped. Fix: check your network or proxy.")
		assert.Equal(t, "network", savedNotice.ErrorFailureClass, "saved failure class for a connection drop")
		assert.Equal(t, turn.host, savedNotice.ErrorHost, "saved host fact is the endpoint hostname without its port")

		type usage struct{ total, prompt, completion int }
		var saved []usage
		for _, entry := range turn.entries {
			if entry.ProviderID == anthropic1604ID && entry.Model == anthropic1604Model {
				saved = append(saved, usage{entry.Tokens, entry.PromptTokens, entry.CompletionTokens})
			}
		}
		want := make([]usage, anthropic1604Requests)
		for i := range want {
			want[i] = usage{anthropic1604InputTokens, anthropic1604InputTokens, 0}
		}
		assert.Equal(t, want, saved, "each failed call records its opening usage once, with no reported output tokens")
	})
	t.Run("error_event_quotes_provider_as_api_answer", func(t *testing.T) {
		turn := runAnthropic1604Turn(t, anthropic1604APIError)
		for i, a := range turn.attempts {
			assert.Equal(t, "api", a.Class, "real SSE error event is a provider answer on attempt %d", i+1)
			assert.Equal(t, anthropic1604ProviderWords, a.ProviderSays, "incident quotes provider on attempt %d", i+1)
		}
		savedNotice := turn.assertNotice(t, "provider_error", `Anthropic (`+turn.host+`) answered with an error: "`+anthropic1604ProviderWords+`". Fix: retry in a moment; if it repeats, switch model.`)
		assert.Equal(t, "api", savedNotice.ErrorFailureClass, "saved failure class for a real SSE error event")
		assert.Equal(t, turn.host, savedNotice.ErrorHost, "saved host for a real SSE error event")
	})
	t.Run("invalid_block_is_api_without_a_provider_quote", func(t *testing.T) {
		turn := runAnthropic1604Turn(t, anthropic1604InvalidBlock)
		require.ErrorContains(t, turn.err, "claude streaming accumulate", "invalid block must reach the native stream accumulator")
		for i, a := range turn.attempts {
			assert.Equal(t, "api", a.Class, "incident class for an unreadable 200 reply on attempt %d", i+1)
			assert.Equal(t, "invalid_response", a.Reason, "incident reason for an unreadable 200 reply on attempt %d", i+1)
			assert.Empty(t, a.ProviderSays, "no provider error message on attempt %d", i+1)
		}
		savedNotice := turn.assertNotice(t, "provider_error", "Anthropic ("+turn.host+") answered with an error. Fix: retry in a moment; if it repeats, switch model.")
		assert.Equal(t, "api", savedNotice.ErrorFailureClass, "saved failure class for an unreadable 200 reply")
		// Notifications spec §13.8 W12 gives Retry for an unparseable 200 reply.
		wantRetryable := true
		assert.Equal(t, &wantRetryable, turn.live[0].Retryable, "live unreadable 200 reply is retryable")
		assert.True(t, savedNotice.ErrorRetryable, "saved unreadable 200 reply is retryable")
	})
	t.Run("silence_has_its_own_final_line_and_timeout_reason", func(t *testing.T) {
		turn := runAnthropic1604Turn(t, anthropic1604Stall)
		require.ErrorIs(t, turn.err, common.ErrStreamStalled, "the provider silence watch, not the turn deadline, ended the call")
		for i, a := range turn.attempts {
			assert.Equal(t, "network", a.Class, "incident class for silent stream on attempt %d", i+1)
			assert.Equal(t, "timed_out", a.Reason, "incident reason for silent stream on attempt %d", i+1)
		}
		savedNotice := turn.assertNotice(t, "provider_stalled", "Anthropic ("+turn.host+") stopped sending data for 1 min, so I ended the call. Fix: retry; if it happens again, switch model.")
		assert.Equal(t, "network", savedNotice.ErrorFailureClass, "saved failure class for a silent stream")
		assert.Equal(t, turn.host, savedNotice.ErrorHost, "saved host for a silent stream")
	})
}

type anthropic1604Turn struct {
	host     string
	err      error
	attempts []notifications.ProviderAttempt
	live     []ErrorPayload
	entries  []session.TranscriptEntry
}

func (turn anthropic1604Turn) assertNotice(t *testing.T, code, sentence string) session.TranscriptEntry {
	t.Helper()
	require.Len(t, turn.live, 1, "exactly one live terminal error")
	assert.Equal(t, code, turn.live[0].Code, "live code")
	assert.Equal(t, sentence, turn.live[0].Message, "exact live sentence")
	assert.Equal(t, sentence, WireLLMError(turn.live[0]).Message, "exact sentence in the live wire projection")
	var saved []session.TranscriptEntry
	for _, e := range turn.entries {
		if e.ErrorCode != "" {
			saved = append(saved, e)
		}
	}
	require.Len(t, saved, 1, "exactly one terminal error in transcript history")
	assert.Equal(t, code, saved[0].ErrorCode, "saved code")
	assert.Equal(t, sentence, saved[0].Content, "exact saved sentence")
	return saved[0]
}

// Keep the fixture's existing outer recovery path. The lead's #1604 brief
// pins one initial request plus two retries, not a new retry policy.
const anthropic1604Requests = 3

type anthropic1604Delta struct {
	request int32
	text    string
}

type anthropic1604WebStream struct {
	*restartCutStream1604
	requests *atomic.Int32
	deltaMu  sync.Mutex
	deltas   []anthropic1604Delta
}

func (s *anthropic1604WebStream) GetStreamer(ctx context.Context, channel, chatID, sessionID string) (bus.Streamer, bool) {
	if _, ok := s.restartCutStream1604.GetStreamer(ctx, channel, chatID, sessionID); !ok {
		return nil, false
	}
	return s, true
}

func (s *anthropic1604WebStream) Update(ctx context.Context, delta string) error {
	s.deltaMu.Lock()
	s.deltas = append(s.deltas, anthropic1604Delta{request: s.requests.Load(), text: delta})
	s.deltaMu.Unlock()
	return s.restartCutStream1604.Update(ctx, delta)
}

func (s *anthropic1604WebStream) assertDeltas(t *testing.T) {
	t.Helper()
	n := s.requests.Load()
	require.Equal(t, int32(anthropic1604Requests), n, "one initial Messages request and two retries at the HTTP server")
	want := make([]anthropic1604Delta, n)
	for i := range n {
		want[i] = anthropic1604Delta{request: i + 1, text: anthropic1604Partial}
	}
	s.deltaMu.Lock()
	defer s.deltaMu.Unlock()
	assert.Equal(t, want, s.deltas, "exactly one text delta from each of the server's requests, in order")
}

func runAnthropic1604Turn(t *testing.T, end anthropic1604End) anthropic1604Turn {
	t.Helper()
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		writeAnthropic1604Stream(t, end, w, r)
	}))
	t.Cleanup(srv.Close)
	ep, err := url.Parse(srv.URL)
	require.NoError(t, err, "parse test server address for the expected hostname")
	p := anthropicprovider.NewProviderWithBaseURL("fixture-token", srv.URL)
	if end == anthropic1604Stall {
		p.WithStreamStallTimeout(anthropic1604Silence)
	}
	al, msgBus := newChatTargetAskUserLoop(t, p)
	inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok, "fixture chat agent must exist")
	inst.Model = anthropic1604Model
	inst.Candidates = []providers.FallbackCandidate{{Provider: anthropic1604ID, Model: anthropic1604Model}}
	inst.StoreProviderPool(map[string]providers.LLMProvider{anthropic1604ID: p})

	store := al.GetSessionStore()
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", inst.ID)
	require.NoError(t, err, "create real chat transcript")
	stream := &anthropic1604WebStream{
		restartCutStream1604: &restartCutStream1604{store: store, sessionID: meta.ID, chatID: meta.ID},
		requests:             &requests,
	}
	msgBus.SetStreamDelegate(stream)
	collector := &test1857ErrorEvents{}
	al.SetEventSyncTap(collector.tap)
	t.Cleanup(func() { al.SetEventSyncTap(nil) })
	var mu sync.Mutex
	var attempts []notifications.ProviderAttempt
	al.SetIncidentFeed(func(a notifications.ProviderAttempt) {
		mu.Lock()
		defer mu.Unlock()
		attempts = append(attempts, a)
	}, nil)

	// Bound setup/cleanup separately from the stream-silence deadline.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, runErr := al.runAgentLoop(ctx, inst, processOptions{
		SessionKey: "anthropic-usage-1604-" + meta.ID, Channel: "webchat", ChatID: meta.ID,
		UserMessage: "Tell me a story.", DefaultResponse: defaultResponse,
		TranscriptSessionID: meta.ID, TranscriptStore: store,
	})
	require.Error(t, runErr, "the native stream must fail the turn")
	stream.assertDeltas(t)
	mu.Lock()
	defer mu.Unlock()
	require.Len(t, attempts, anthropic1604Requests, "one failure observation per HTTP request")
	for i, a := range attempts {
		assert.False(t, a.OK, "attempt %d did not finish normally", i+1)
		assert.Equal(t, anthropic1604ID, a.ProviderID, "attribute attempt %d to the native provider", i+1)
	}
	return anthropic1604Turn{
		host: ep.Hostname(), err: runErr, attempts: append([]notifications.ProviderAttempt(nil), attempts...),
		live: collector.errorPayloads(), entries: readTranscriptEntries(t, store, meta.ID),
	}
}

func writeAnthropic1604Stream(t *testing.T, end anthropic1604End, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	assert.Equal(t, http.MethodPost, r.Method, "native Anthropic uses POST")
	assert.Equal(t, "/v1/messages", r.URL.Path, "hit the native Messages endpoint")
	w.Header().Set("Content-Type", "text/event-stream")
	body := anthropic1604Opening
	switch end {
	case anthropic1604ShortBody:
		// Advertise one byte more than is sent; HTTP itself is truncated.
		w.Header().Set("Content-Length", strconv.Itoa(len(body)+1))
	case anthropic1604APIError:
		body += "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"" + anthropic1604ProviderWords + "\"}}\n\n"
	case anthropic1604InvalidBlock:
		// Only block zero was opened. Block one cannot accept a delta.
		body += "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"text_delta\",\"text\":\"invalid block\"}}\n\n"
	}
	if _, err := io.WriteString(w, body); err != nil {
		t.Errorf("write Anthropic fixture: %v", err)
		return
	}
	if end == anthropic1604Stall {
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush opening before stalling: %v", err)
			return
		}
		<-r.Context().Done()
	}
}
