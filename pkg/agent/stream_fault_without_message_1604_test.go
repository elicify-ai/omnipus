package agent

// stream_fault_without_message_1604_test.go — a provider can end a streamed
// reply with an error event that names a server fault and carries no message
// of its own. The chat line then quotes nothing and shows the fixed no-quote
// sentence. The address the provider is configured with, including a name and
// password written into it, is in no chat line, no retry line and not in the
// saved chat. The technical detail of the error line follows its own masking
// rules (§15.1) and is not checked here. The same event with a message still
// quotes that message. An event of a type the classifier does not know is read
// by its type alone: words that happen to be in the address (here "billing")
// decide nothing.
//
// Spec: docs/internal/specs/notifications-spec.md §13.2 (the API rows:
// retrying, retrying_no_quote, final, final_no_quote and the two no-host
// forms; {host} is the host name only, never the port and never the name or
// password an address carries), §13.3 (the provider's words), §13.8 row A3
// (a named server fault such as overloaded_error or api_error is
// provider_error and can be retried).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// Made-up values written into the configured provider address.
const (
	streamFaultUser     = "rowuser"
	streamFaultPassword = "rowpass-1604"
)

// streamFaultEndpoint speaks the Anthropic Messages protocol and ends every
// reply with an error event of errType. An empty message is left out of the
// event altogether. It returns the address to configure (with the made-up name
// and password in it, under path), that address's host:port and the request
// count.
func streamFaultEndpoint(t *testing.T, errType, message, path string) (address, hostPort string, requests *atomic.Int32) {
	t.Helper()
	fault := map[string]any{"type": errType}
	if message != "" {
		fault["message"] = message
	}
	event, err := json.Marshal(map[string]any{"type": "error", "error": fault})
	require.NoError(t, err)
	requests = &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":\"primary-m\",\"stop_reason\":null,\"usage\":{\"input_tokens\":9,\"output_tokens\":0}}}\n\nevent: error\ndata: %s\n\n", event)
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	require.NoError(t, err)
	u.User = url.UserPassword(streamFaultUser, streamFaultPassword)
	u.Path = path
	return u.String(), u.Host, requests
}

// streamFaultLoop is an agent loop whose agent uses an Anthropic-protocol
// provider built from configuration, with a streamer attached so the reply is
// streamed, and with the waits between retries skipped.
func streamFaultLoop(t *testing.T, address string) (*AgentLoop, *session.UnifiedStore) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	var entity config.AgentConfig
	raw, err := json.Marshal(map[string]any{"id": testDefaultAgentID, "provider": "anthropic", "model": "primary-m"})
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &entity))
	window := 128000
	entity.ContextWindowOverride = &window
	cfg := &config.Config{}
	cfg.Agents.Defaults.Home = filepath.Join(home, "workspace")
	cfg.Agents.List = []config.AgentConfig{entity}
	cfg.Sandbox.ToolPolicies = config.DefaultToolPolicyCeiling()
	cfg.Providers = []*config.ModelConfig{{Provider: "anthropic", Model: "primary-m", APIBase: address}}
	al, store, _ := newContainmentLoop(t, cfg, &effortScriptedProvider{content: "UNEXPECTED-FALLBACK", finish: "stop"})
	al.fallback = al.fallback.WithRetryWait(func(ctx context.Context, _ time.Duration) error { return ctx.Err() })
	al.bus.SetStreamDelegate(&msgIDStreamDelegate{streamer: &producerAgentIDMockStreamer{}})
	return al, store
}

func TestStreamFault_LineQuotesOnlyWhatTheProviderSaidAndNeverTheAddress(t *testing.T) {
	const words = "The model is overloaded for now"
	// The final sentence with the provider's host, or without it when the host
	// is not known to the line (§13.2, the final and no-host forms).
	quoting := func(says string) []string {
		return []string{
			`Anthropic (127.0.0.1) answered with an error: "` + says + `". Fix: retry in a moment; if it repeats, switch model.`,
			`Anthropic answered with an error: "` + says + `". Fix: retry in a moment; if it repeats, switch model.`,
		}
	}
	noQuote := []string{
		"Anthropic (127.0.0.1) answered with an error. Fix: retry in a moment; if it repeats, switch model.",
		"Anthropic answered with an error. Fix: retry in a moment; if it repeats, switch model.",
	}
	// wantRetry is empty for the unknown type: it is not a named server fault,
	// so it is not retryable. Only the line changed for it, not whether the
	// call is retried (notifications spec §5).
	for _, row := range []struct {
		name      string
		errType   string
		message   string
		path      string
		wantFinal []string
		wantRetry string
	}{
		{"overloaded, no message", "overloaded_error", "", "", noQuote, "Anthropic answered with an error."},
		{"server error, no message", "api_error", "", "", noQuote, "Anthropic answered with an error."},
		{"overloaded, with a message", "overloaded_error", words, "", quoting(words), `Anthropic answered with an error: "` + words + `".`},
		{"server error, with a message", "api_error", words, "", quoting(words), `Anthropic answered with an error: "` + words + `".`},
		{"unknown type, no message, billing in the address", "strange_fault", "", "/billing-proxy", noQuote, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			address, hostPort, requests := streamFaultEndpoint(t, row.errType, row.message, row.path)
			al, store := streamFaultLoop(t, address)
			var mu sync.Mutex
			var events []Event
			al.SetEventSyncTap(func(e Event) {
				mu.Lock()
				events = append(events, e)
				mu.Unlock()
			})
			t.Cleanup(func() { al.SetEventSyncTap(nil) })

			reply, _, _ := al.processMessageAsPrimaryForTest(context.Background(), containmentTurn("say hello"))

			require.Positive(t, requests.Load(), "SETUP: the provider was built from the configured address")
			require.NotEqual(t, "UNEXPECTED-FALLBACK", reply, "SETUP: the configured provider answered the turn")
			mu.Lock()
			var lines []ErrorPayload
			var retries []LLMRetryPayload
			for _, e := range events {
				switch p := e.Payload.(type) {
				case ErrorPayload:
					if e.Kind == EventKindError {
						lines = append(lines, p)
					}
				case LLMRetryPayload:
					retries = append(retries, p)
				}
			}
			mu.Unlock()
			require.Len(t, lines, 1, "the failed turn shows one error line")
			wire := WireLLMError(lines[0])
			detail := ""
			if wire.Detail != nil {
				detail = *wire.Detail
			}
			t.Logf("final line %q code %q detail %q", wire.Message, wire.Code, detail)
			assert.Equal(t, "provider_error", wire.Code)
			if row.wantRetry != "" {
				assert.True(t, wire.Retryable, "a server fault can be retried")
				require.NotEmpty(t, retries, "SETUP: a server fault is retried, and the retry lines are checked too")
			} else {
				assert.False(t, wire.Retryable, "an event type that is not known is not retryable")
			}
			assert.Contains(t, row.wantFinal, wire.Message, "the final line")
			if row.message == "" {
				assert.Nil(t, wire.ProviderSays, "the provider said nothing, so nothing is quoted")
			} else if assert.NotNil(t, wire.ProviderSays, "the provider's message is kept") {
				assert.Equal(t, row.message, *wire.ProviderSays)
			}
			for i, retry := range retries {
				if row.wantRetry != "" {
					assert.Equal(t, row.wantRetry, retry.FrameText(), "retry line %d", i)
				}
			}

			entries, err := store.ReadTranscript(containmentSessionID)
			require.NoError(t, err)
			var saved []session.TranscriptEntry
			for _, entry := range entries {
				if entry.ErrorCode != "" {
					saved = append(saved, entry)
				}
			}
			require.Len(t, saved, 1, "the error line is saved once")
			assert.Equal(t, "provider_error", saved[0].ErrorCode, "saved code")
			assert.Equal(t, wire.Message, saved[0].Content, "a reload shows the same line")

			// The line without its technical detail (see the note above).
			line := wire
			line.Detail = nil
			shown := map[string]any{
				"the error line":        line,
				"the replayed error":    lines[0].ErrorNotice,
				"the replayed notice":   lines[0].ChatNotice,
				"the reply of the turn": reply,
				"the saved chat":        entries,
			}
			for i, retry := range retries {
				shown[fmt.Sprintf("retry line %d", i)] = retry.FrameText()
			}
			for name, value := range shown {
				rendered, err := json.Marshal(value)
				require.NoError(t, err, name)
				for _, part := range []string{address, hostPort, streamFaultUser, streamFaultPassword} {
					assert.NotContains(t, string(rendered), part, "%s shows part of the configured address", name)
				}
			}
		})
	}
}
