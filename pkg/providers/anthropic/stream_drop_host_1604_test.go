package anthropicprovider

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// #1604: after a partial Anthropic reply, preserve the transport cause and
// endpoint host for a provider-side drop, but do not attribute a caller stop
// to the endpoint.
func TestAnthropicStreamDropKeepsHostAndCause1604(t *testing.T) {
	t.Run("short_stream_keeps_host_and_cause", func(t *testing.T) {
		checkAnthropicStreamExit1604(t, false)
	})
	t.Run("caller_cancel_does_not_acquire_host", func(t *testing.T) {
		checkAnthropicStreamExit1604(t, true)
	})
}

func checkAnthropicStreamExit1604(t *testing.T, callerCancels bool) {
	t.Helper()
	const events = evMessageStart + evBlockStart + evTextDelta
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if !callerCancels {
			// #1604: leave one announced byte unread, not a clean SSE end.
			w.Header().Set("Content-Length", strconv.Itoa(len(events)+1))
		}
		if _, err := io.WriteString(w, events); err != nil {
			t.Errorf("#1604: send partial Anthropic stream: %v", err)
			return
		}
		if callerCancels {
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Errorf("#1604: flush partial Anthropic stream: %v", err)
				return
			}
			<-r.Context().Done()
		}
	}))
	t.Cleanup(server.Close)
	endpoint, err := url.Parse(server.URL)
	require.NoError(t, err, "read the expected host from the test listener")
	p := NewProviderWithBaseURL("test-token", server.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var chunks []string
	_, err = p.ChatStream(ctx, []Message{{Role: "user", Content: "Hello"}}, nil, "claude-sonnet-4-6", nil, func(chunk string) {
		chunks = append(chunks, chunk)
		if callerCancels {
			cancel()
		}
	}, nil)
	require.Equal(t, []string{"I will now run the command:"}, chunks, "the failure must follow real partial content")
	if callerCancels {
		require.ErrorIs(t, err, context.Canceled, "preserve caller cancellation")
		assert.Empty(t, common.FailureHost(err), "caller cancellation carries no host")
	} else {
		require.ErrorIs(t, err, io.ErrUnexpectedEOF, "keep the cause from a short body")
		assert.Equal(t, endpoint.Hostname(), common.FailureHost(err), "the native Anthropic path retains the host without its port")
	}
}
