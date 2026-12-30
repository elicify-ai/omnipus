package gateway

// provider_fault_reload_1604_test.go — when a provider answers with a server
// fault (an HTTP 503, or a server error that ends a streamed reply), the final
// chat line quotes the provider's own words and can be retried. The browser
// gets the same line, the same quoted words and the same can-be-retried flag
// live and after the chat is loaded again. The saved chat holds the words masked, the
// model is not sent them in the next turn beyond the line the person sees, and
// error lines saved before these values were stored still load.
//
// Spec: docs/internal/specs/notifications-spec.md §13.2 (API, final), §13.3
// (provider_says, including a stream error event's message), §13.8 row A3 (a
// numeric 408 or 5xx code, or a named server code such as overloaded_error,
// server_error or api_error, is provider_error and can be retried), §11.4
// item 5 and the ReplayErrorPayload row of the wire table (provider_says is
// persisted and replayed), §15.1 (masking). #1604.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const providerFaultWords = "The model is overloaded for now"

const providerFaultAnthropicStart = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":\"primary-m\",\"stop_reason\":null,\"usage\":{\"input_tokens\":9,\"output_tokens\":0}}}\n\n"

const providerFaultAnthropicReply = "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
	"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello again.\"}}\n\n" +
	"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
	"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":3}}\n\n" +
	"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"

// providerFaultFallback is the loop's default provider. The configured one must
// answer every call, so a reply from this one means the setup is wrong.
type providerFaultFallback struct{}

func (providerFaultFallback) Chat(context.Context, []providers.Message, []providers.ToolDefinition, string, map[string]any) (*providers.LLMResponse, error) {
	return &providers.LLMResponse{Content: "UNEXPECTED-FALLBACK", FinishReason: "stop"}, nil
}

func (providerFaultFallback) GetDefaultModel() string { return "fallback-model" }

// providerFaultEndpoint speaks one provider protocol. While failing is set it
// answers every request with the fault: an HTTP answer with that status when a
// status is given, else a streamed reply that ends in an error event. Once
// failing is cleared it gives a short reply (Anthropic protocol only). It keeps
// every request body.
type providerFaultEndpoint struct {
	url     string
	failing atomic.Bool
	mu      sync.Mutex
	bodies  []string
}

func newProviderFaultEndpoint(t *testing.T, protocol string, status int, fault map[string]any) *providerFaultEndpoint {
	t.Helper()
	anthropicEvent, err := json.Marshal(map[string]any{"type": "error", "error": fault})
	require.NoError(t, err)
	openAIChunk, err := json.Marshal(map[string]any{"choices": []any{}, "error": fault})
	require.NoError(t, err)
	errorBody, err := json.Marshal(map[string]any{"error": fault})
	require.NoError(t, err)
	e := &providerFaultEndpoint{}
	e.failing.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		e.mu.Lock()
		e.bodies = append(e.bodies, string(body))
		e.mu.Unlock()
		failing := e.failing.Load()
		if failing && status != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write(errorBody)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		switch {
		case !failing:
			_, _ = io.WriteString(w, providerFaultAnthropicStart+providerFaultAnthropicReply)
		case protocol == "anthropic":
			_, _ = fmt.Fprintf(w, "%sevent: error\ndata: %s\n\n", providerFaultAnthropicStart, anthropicEvent)
		default:
			_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", openAIChunk)
		}
	}))
	t.Cleanup(srv.Close)
	e.url = srv.URL
	return e
}

// requestsFrom returns the request bodies received after the first n.
func (e *providerFaultEndpoint) requestsFrom(n int) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.bodies[n:]...)
}

// providerFaultConfig is a chat configuration with one agent whose provider is
// the endpoint at apiBase.
func providerFaultConfig(t *testing.T, providerID, apiBase string) (string, *config.Config) {
	t.Helper()
	home, cfg := historyD16Config(t)
	var mia config.AgentConfig
	raw, err := json.Marshal(map[string]any{"id": "mia", "name": "Mia", "provider": providerID, "model": "primary-m"})
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &mia))
	mia.Home = cfg.Agents.Defaults.Home
	window := 128000
	mia.ContextWindowOverride = &window
	cfg.Agents.List = []config.AgentConfig{mia}
	cfg.Providers = []*config.ModelConfig{{Provider: providerID, Model: "primary-m", APIBase: apiBase}}
	return home, cfg
}

// providerFaultChat starts the real gateway chat, with the waits between
// retries skipped.
func providerFaultChat(t *testing.T, home string, cfg *config.Config) *historyD16Harness {
	t.Helper()
	h := newHistoryD16Harness(t, home, cfg, providerFaultFallback{}, true)
	h.loop.SetProviderRetryWait(func(ctx context.Context, _ time.Duration) error { return ctx.Err() })
	return h
}

// providerFaultRead reads frames up to and including the first of type until.
func providerFaultRead(t *testing.T, peer *websocket.Conn, until string) [][]byte {
	t.Helper()
	require.NoError(t, peer.SetReadDeadline(time.Now().Add(60*time.Second)))
	frames := make([][]byte, 0, 64)
	for {
		_, raw, err := peer.ReadMessage()
		require.NoError(t, err, "no %s frame arrived", until)
		frames = append(frames, raw)
		if historyD16Type(t, raw) == until {
			return frames
		}
	}
}

// providerFaultLive sends one message and returns the error line the browser
// gets for that turn.
func providerFaultLive(t *testing.T, h *historyD16Harness, peer *websocket.Conn, sid, clientID string) generated.LLMError {
	t.Helper()
	h.send(peer, sid, clientID, "say hello")
	frames := providerFaultRead(t, peer, "done")
	lines := make([]generated.ErrorFrame, 0, 1)
	for _, raw := range frames {
		if historyD16Type(t, raw) != "error" {
			continue
		}
		var frame generated.ErrorFrame
		require.NoError(t, json.Unmarshal(raw, &frame))
		lines = append(lines, frame)
	}
	require.Len(t, lines, 1, "the failed turn shows one error line")
	require.NotNil(t, lines[0].Payload, "the error line carries its details")
	return lines[0].Payload.LlmError
}

// providerFaultReload opens the chat again on a new connection and returns the
// error lines it replays.
func providerFaultReload(t *testing.T, h *historyD16Harness, sid string) []generated.ReplayErrorFrame {
	t.Helper()
	peer := h.connect()
	require.NoError(t, peer.WriteJSON(generated.AttachSessionFrame{Type: "attach_session", SessionId: sid}))
	frames := providerFaultRead(t, peer, "catch_up_complete")
	lines := make([]generated.ReplayErrorFrame, 0, len(frames))
	for _, raw := range frames {
		if historyD16Type(t, raw) != "replay_error" {
			continue
		}
		var frame generated.ReplayErrorFrame
		require.NoError(t, json.Unmarshal(raw, &frame))
		lines = append(lines, frame)
	}
	return lines
}

// providerFaultSaved returns the saved chat file and its error entries.
func providerFaultSaved(t *testing.T, h *historyD16Harness, sid string) (string, []map[string]any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(h.store.BaseDir(), sid, "transcript.jsonl"))
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	entries := make([]map[string]any, 0, len(lines))
	for _, line := range lines {
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry))
		if code, ok := entry["error_code"].(string); ok && code != "" {
			entries = append(entries, entry)
		}
	}
	return string(raw), entries
}

// providerFaultHasValue reports whether some value of node other than the
// line itself ("content") is exactly want. The name of the saved field is not
// fixed by the spec.
func providerFaultHasValue(node any, want string) bool {
	switch v := node.(type) {
	case string:
		return v == want
	case map[string]any:
		for key, child := range v {
			if key != "content" && providerFaultHasValue(child, want) {
				return true
			}
		}
	case []any:
		for _, child := range v {
			if providerFaultHasValue(child, want) {
				return true
			}
		}
	}
	return false
}

// providerFaultWordsOutside reports whether some string of node holds words
// outside the visible line.
func providerFaultWordsOutside(node any, line, words string) bool {
	switch v := node.(type) {
	case string:
		return strings.Contains(strings.ReplaceAll(v, line, ""), words)
	case map[string]any:
		for _, child := range v {
			if providerFaultWordsOutside(child, line, words) {
				return true
			}
		}
	case []any:
		for _, child := range v {
			if providerFaultWordsOutside(child, line, words) {
				return true
			}
		}
	}
	return false
}

func TestProviderFault_SameLineWordsAndRetryableFlagLiveAndAfterAReload(t *testing.T) {
	// The final sentence with the provider's host, or without it (§13.2, the
	// final and final_no_host forms).
	quoting := func(name string) []string {
		return []string{
			name + ` (127.0.0.1) answered with an error: "` + providerFaultWords + `". Fix: retry in a moment; if it repeats, switch model.`,
			name + ` answered with an error: "` + providerFaultWords + `". Fix: retry in a moment; if it repeats, switch model.`,
		}
	}
	for _, row := range []struct {
		name     string
		protocol string
		provider string
		shown    string
		status   int
		fault    map[string]any
	}{
		{"overload in the stream, code 529", "openai-compatible", "openrouter", "OpenRouter", 0, map[string]any{"code": 529, "message": providerFaultWords}},
		{"overload in the stream, overloaded_error", "anthropic", "anthropic", "Anthropic", 0, map[string]any{"type": "overloaded_error", "message": providerFaultWords}},
		{"named server error in the stream, api_error", "anthropic", "anthropic", "Anthropic", 0, map[string]any{"type": "api_error", "message": providerFaultWords}},
		{"named server error in the stream, server_error", "openai-compatible", "openrouter", "OpenRouter", 0, map[string]any{"code": "server_error", "message": providerFaultWords}},
		{"HTTP 503 answer", "openai-compatible", "openrouter", "OpenRouter", http.StatusServiceUnavailable, map[string]any{"message": providerFaultWords}},
	} {
		t.Run(row.name, func(t *testing.T) {
			endpoint := newProviderFaultEndpoint(t, row.protocol, row.status, row.fault)
			base := endpoint.url
			if row.protocol == "openai-compatible" {
				base += "/v1"
			}
			home, cfg := providerFaultConfig(t, row.provider, base)
			h := providerFaultChat(t, home, cfg)
			sid := h.session()
			peer := h.connect()
			h.attach(peer, sid)

			live := providerFaultLive(t, h, peer, sid, "provider-fault-1")
			require.NotEmpty(t, endpoint.requestsFrom(0), "SETUP: the configured provider answered the turn")
			assert.Equal(t, "provider_error", live.Code, "live: code")
			assert.Contains(t, quoting(row.shown), live.Message, "live: the final line")
			if assert.NotNil(t, live.ProviderSays, "live: the provider's words") {
				assert.Equal(t, providerFaultWords, *live.ProviderSays, "live: the provider's words")
			}
			assert.True(t, live.Retryable, "live: a server fault can be retried")

			replayed := providerFaultReload(t, h, sid)
			require.Len(t, replayed, 1, "the reloaded chat shows the error line once")
			require.NotNil(t, replayed[0].Payload, "the reloaded line carries its details")
			again := replayed[0].Payload.LlmError
			assert.Equal(t, live.Code, again.Code, "reload: code")
			assert.Equal(t, live.Message, again.Message, "reload: the same line")
			assert.Equal(t, live.Message, replayed[0].Message, "reload: the same line")
			if assert.NotNil(t, again.ProviderSays, "reload: the provider's words") {
				assert.Equal(t, providerFaultWords, *again.ProviderSays, "reload: the provider's words")
			}
			assert.True(t, again.Retryable, "reload: still can be retried")
		})
	}
}

// The provider's words can repeat a registered credential value. It is shown,
// saved and replayed as [redacted].
func TestProviderFault_SavedWordsAreMaskedAsShownLive(t *testing.T) {
	// Made up, and no shape rule matches it: only its registration hides it.
	const registered = "meadow-copper-ferry"
	const masked = "upstream refused [redacted]"
	for _, row := range []struct {
		name     string
		protocol string
		provider string
		status   int
		fault    map[string]any
	}{
		{"HTTP 503 answer", "openai-compatible", "openrouter", http.StatusServiceUnavailable, map[string]any{"message": "upstream refused " + registered}},
		{"overload in the stream", "anthropic", "anthropic", 0, map[string]any{"type": "overloaded_error", "message": "upstream refused " + registered}},
	} {
		t.Run(row.name, func(t *testing.T) {
			endpoint := newProviderFaultEndpoint(t, row.protocol, row.status, row.fault)
			base := endpoint.url
			if row.protocol == "openai-compatible" {
				base += "/v1"
			}
			home, cfg := providerFaultConfig(t, row.provider, base)
			h := providerFaultChat(t, home, cfg)
			// Registered after start, the way the configuration publishes a value.
			t.Cleanup(logger.SetSensitiveValueReplacer(strings.NewReplacer(registered, "[FILTERED]")))
			t.Cleanup(logger.SetSensitiveMaskValues([]string{registered}))
			sid := h.session()
			peer := h.connect()
			h.attach(peer, sid)

			live := providerFaultLive(t, h, peer, sid, "provider-fault-masked")
			require.NotNil(t, live.ProviderSays, "live: the provider's words")
			assert.Equal(t, masked, *live.ProviderSays, "live: the words, masked")
			raw, saved := providerFaultSaved(t, h, sid)
			require.Len(t, saved, 1, "SETUP: the failure is saved once")
			assert.NotContains(t, raw, registered, "the saved chat never holds the value")
			assert.True(t, providerFaultHasValue(saved[0], masked), "the saved entry keeps the words byte for byte as shown live: %v", saved[0])

			replayed := providerFaultReload(t, h, sid)
			require.Len(t, replayed, 1)
			require.NotNil(t, replayed[0].Payload)
			if again := replayed[0].Payload.LlmError.ProviderSays; assert.NotNil(t, again, "reload: the provider's words") {
				assert.Equal(t, *live.ProviderSays, *again, "reload: the same bytes as live")
			}
			rendered, err := json.Marshal(replayed)
			require.NoError(t, err)
			assert.NotContains(t, string(rendered), registered, "the reloaded chat never shows the value")
		})
	}
}

// The provider's words reach the model only inside the line the person sees:
// the next turn sends them nowhere else, also with the chat read from disk.
func TestProviderFault_TheNextTurnGetsNoMoreThanTheLine(t *testing.T) {
	endpoint := newProviderFaultEndpoint(t, "anthropic", 0, map[string]any{"type": "overloaded_error", "message": providerFaultWords})
	home, cfg := providerFaultConfig(t, "anthropic", endpoint.url)
	first := providerFaultChat(t, home, cfg)
	sid := first.session()
	peer := first.connect()
	first.attach(peer, sid)
	line := providerFaultLive(t, first, peer, sid, "provider-fault-first").Message
	first.shutdown()

	second := providerFaultChat(t, home, cfg)
	before := len(endpoint.requestsFrom(0))
	endpoint.failing.Store(false)
	peer = second.connect()
	second.attach(peer, sid)
	second.send(peer, sid, "provider-fault-second", "and again")
	providerFaultRead(t, peer, "done")

	bodies := endpoint.requestsFrom(before)
	require.NotEmpty(t, bodies, "SETUP: the next turn reached the provider")
	require.Contains(t, strings.Join(bodies, "\n"), "say hello", "SETUP: the provider got the chat so far")
	for i, body := range bodies {
		var request any
		require.NoError(t, json.Unmarshal([]byte(body), &request))
		assert.False(t, providerFaultWordsOutside(request, line, providerFaultWords), "request %d carries the provider's words outside the visible line", i)
	}
}

// Error lines saved by earlier versions still load as they were saved. The
// reloaded line is flagged can-be-retried when the saved entry carries
// error_retryable; an entry without the key is not flagged, whatever its error
// code (a "no" is not written, so it reads the same). Nothing is quoted that was
// not saved.
func TestProviderFault_OlderSavedErrorLinesLoadAsBefore(t *testing.T) {
	endpoint := newProviderFaultEndpoint(t, "anthropic", 0, map[string]any{"type": "api_error"})
	home, cfg := providerFaultConfig(t, "anthropic", endpoint.url)
	h := newHistoryD16Harness(t, home, cfg, providerFaultFallback{}, false)
	sid := h.session()
	// retry is the can-be-retried flag in the saved entry, and the flag the reload
	// carries. The earlier writer saved it with the line (yes for a rate limit);
	// "no" is left out of the file. The last row is a rate limit saved without the key.
	rows := []struct {
		id, code, line string
		retry          bool
	}{
		{"older-rate-limit", "rate_limited", "The model provider is limiting requests.", true},
		{"older-sign-in", "provider_auth_failed", "The model provider refused the sign-in.", false},
		{"older-answer", "provider_error", `Anthropic answered with an error: "boom". Fix: retry in a moment; if it repeats, switch model.`, false},
		{"key-missing", "rate_limited", "The model provider is limiting requests.", false},
	}
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for i, row := range rows {
		require.NoError(t, h.store.AppendTranscript(sid, session.TranscriptEntry{
			ID: row.id, Type: session.EntryTypeSystem, Status: "error", AgentID: "mia",
			Content: row.line, ErrorCode: row.code, ErrorRetryable: row.retry,
			Timestamp: start.Add(time.Duration(i) * time.Second),
		}))
	}
	_, saved := providerFaultSaved(t, h, sid)
	require.Len(t, saved, len(rows), "SETUP: the older lines are saved")
	for i, entry := range saved {
		require.Equal(t, rows[i].id, entry["id"], "SETUP: saved in order")
		if rows[i].retry {
			require.Equal(t, true, entry["error_retryable"], "SETUP: %s is saved with the retry choice", rows[i].id)
		} else {
			require.NotContains(t, entry, "error_retryable", "SETUP: %s is saved without the key", rows[i].id)
		}
	}

	replayed := providerFaultReload(t, h, sid)
	require.Len(t, replayed, len(rows))
	for i, row := range rows {
		frame := replayed[i]
		require.Equal(t, row.id, frame.EntryId, "lines replay in saved order")
		assert.Equal(t, row.line, frame.Message, "%s: the line", row.id)
		require.NotNil(t, frame.Payload, "%s: details", row.id)
		llm := frame.Payload.LlmError
		assert.Equal(t, row.code, llm.Code, "%s: code", row.id)
		assert.Equal(t, row.line, llm.Message, "%s: the line", row.id)
		assert.Equal(t, row.retry, llm.Retryable, "%s: retry choice", row.id)
		assert.Nil(t, llm.ProviderSays, "%s: no words were saved", row.id)
	}
}
