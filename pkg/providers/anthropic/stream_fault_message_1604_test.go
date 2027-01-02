package anthropicprovider

// A fault inside a streamed reply quotes only what the provider's own error
// event says, and its kind comes from the event's type alone, not from words
// that happen to be in the address the provider is configured with (#1604;
// docs/internal/specs/notifications-spec.md §13.3 and §13.8 row A3). A reply
// that breaks off after usage arrived is typed the same way: the lost
// connection's own text is not the provider's words.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamFaultWithoutAMessage_QuotesNothingAndIsKindedByType(t *testing.T) {
	for _, row := range []struct {
		errType string
		want    common.StreamErrorKind
	}{
		{"overloaded_error", common.StreamErrorTransient},
		{"api_error", common.StreamErrorTransient},
		{"strange_fault", common.StreamErrorOther},
	} {
		t.Run(row.errType, func(t *testing.T) {
			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte(evMessageStart + "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"" + row.errType + "\"}}\n\n"))
			}))
			t.Cleanup(srv.Close)
			u, err := url.Parse(srv.URL)
			require.NoError(t, err)
			u.User = url.UserPassword("rowuser", "rowpass-1604")
			u.Path = "/billing-proxy/rate_limit"
			p := NewProviderWithBaseURL("test-token", u.String())

			_, err = p.ChatStream(context.Background(), []Message{{Role: "user", Content: "hi"}},
				nil, "claude-sonnet-4-6", map[string]any{"max_tokens": 256}, nil, nil)

			require.Error(t, err)
			require.Positive(t, requests.Load(), "SETUP: the configured address was called")
			var streamErr *common.StreamProviderError
			require.ErrorAs(t, err, &streamErr)
			assert.Equal(t, row.errType, streamErr.Code)
			assert.Empty(t, streamErr.Message, "the event has no message, so there is nothing to quote")
			assert.Equal(t, row.want, streamErr.Kind(), "the kind comes from the type alone")
		})
	}
}

func TestStreamBrokenAfterUsage_QuotesNothingAndIsNotReadAsABillingFault(t *testing.T) {
	broken := errors.New("read tcp 127.0.0.1:52100->billing-gateway.example:443: connection reset by peer")
	msg := &anthropic.Message{}
	msg.Usage.InputTokens = 9

	err := failedStreamUsage(broken, msg, nil)

	assert.ErrorIs(t, err, broken, "the cause stays on the chain")
	var streamErr *common.StreamProviderError
	require.ErrorAs(t, err, &streamErr)
	require.NotNil(t, streamErr.Usage, "SETUP: the usage that had arrived is kept")
	assert.Empty(t, streamErr.Message, "the connection's own text is not the provider's words")
	assert.Equal(t, common.StreamErrorTransient, streamErr.Kind(), "a broken reply can be retried")
}
