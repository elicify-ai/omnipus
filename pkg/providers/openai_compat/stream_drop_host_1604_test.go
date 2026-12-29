package openai_compat_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/providers/openai_compat"
)

const (
	streamPartial1604      = "A partial answer"
	streamPartialEvent1604 = "data: {\"choices\":[{\"delta\":{\"content\":\"" + streamPartial1604 + "\"}}]}\n\n"
	streamWait1604         = 10 * time.Second
)

// #1604 and notifications spec §14.1: a drop after a 200 is a network
// failure. The endpoint host is metadata, not part of the transport error text.
func TestStreamDropKeepsOnlyEndpointHostname1604(t *testing.T) {
	for _, tc := range []struct {
		name            string
		withCredentials bool
	}{
		{name: "incomplete_chunked_response"},
		{name: "address_with_credentials", withCredentials: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := writeTruncatedChunkedStream1604(w, r); err != nil {
					t.Errorf("#1604: serve a truncated chunked stream: %v", err)
				}
			}))
			t.Cleanup(server.Close)
			endpoint, err := url.Parse(server.URL)
			require.NoError(t, err, "parse the loopback address")
			if tc.withCredentials {
				endpoint.User = url.UserPassword("fixture-user", "fixture-password")
			}
			p := streamProvider1604(t, endpoint.String())
			ctx, cancel := context.WithTimeout(t.Context(), streamWait1604)
			defer cancel()
			var chunks []string
			_, err = streamChat1604(ctx, p, func(chunk string) { chunks = append(chunks, chunk) })
			require.Equal(t, []string{streamPartial1604}, chunks, "the 200 must start streaming before the connection drops")
			require.ErrorIs(t, err, io.ErrUnexpectedEOF, "a chunked response ended without its terminating chunk")
			class, reason, classified := providers.ClassifyFailure(err)
			assert.True(t, classified, "a provider-side drop is a classified failure")
			assert.Equal(t, providers.FailureClassNetwork, class, "failure class")
			assert.Equal(t, "connection_dropped", reason, "notifications spec §14.1 failure reason")
			assert.Equal(t, endpoint.Hostname(), common.FailureHost(err), "#1604: failure metadata must carry the host name alone")
			assert.NotContains(t, err.Error(), endpoint.Hostname(), "raw error must not contain the address")
			if tc.withCredentials {
				assert.NotContains(t, err.Error(), "fixture-user", "raw error must not contain URL user info")
				assert.NotContains(t, err.Error(), "fixture-password", "raw error must not contain URL credentials")
			}
		})
	}
}

// #1604: cancel only after consuming an actual chunk; the server does not drop the response.
func TestStreamCallerCancelKeepsContextErrorWithoutHost1604(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if _, err := io.WriteString(w, streamPartialEvent1604); err != nil {
			t.Errorf("#1604: send partial stream: %v", err)
			return
		}
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("#1604: flush partial stream: %v", err)
			return
		}
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	p := streamProvider1604(t, server.URL)
	wait, cancelWait := context.WithTimeout(t.Context(), streamWait1604)
	defer cancelWait()
	ctx, cancel := context.WithCancel(wait)
	defer cancel()
	var chunks []string
	_, err := streamChat1604(ctx, p, func(chunk string) {
		chunks = append(chunks, chunk)
		cancel()
	})
	require.Equal(t, []string{streamPartial1604}, chunks, "caller cancellation must follow the first chunk")
	assert.ErrorIs(t, err, context.Canceled, "caller cancellation remains recognizable")
	assert.Empty(t, common.FailureHost(err), "caller cancellation carries no provider host")
}

// #1604: adding a carrying wrapper must preserve the provider's typed error event.
func TestStreamErrorEventKeepsProviderErrorType1604(t *testing.T) {
	const event = "data: {\"error\":{\"code\":\"server_error\",\"message\":\"Provider could not finish\"},\"choices\":[{\"delta\":{},\"finish_reason\":\"error\"}]}\n\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if _, err := io.WriteString(w, streamPartialEvent1604+event+"data: [DONE]\n\n"); err != nil {
			t.Errorf("#1604: send provider-error stream: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	p := streamProvider1604(t, server.URL)
	ctx, cancel := context.WithTimeout(t.Context(), streamWait1604)
	defer cancel()
	var chunks []string
	_, err := streamChat1604(ctx, p, func(chunk string) { chunks = append(chunks, chunk) })
	require.Equal(t, []string{streamPartial1604}, chunks, "the provider error event follows a partial reply")
	var streamErr *common.StreamProviderError
	require.ErrorAs(t, err, &streamErr, "the provider event must retain its typed error")
	assert.Equal(t, "server_error", streamErr.Code, "provider error code")
	assert.Equal(t, "Provider could not finish", streamErr.Message, "provider error message")
}

// #1604: a caller's deadline is not evidence that the endpoint failed.
func TestEndpointHostLeavesCallerDeadlineUnchanged1604(t *testing.T) {
	for _, row := range []struct {
		name string
		err  error
	}{
		{"plain", context.DeadlineExceeded},
		{"wrapped", fmt.Errorf("request stopped: %w", context.DeadlineExceeded)},
	} {
		t.Run(row.name, func(t *testing.T) {
			got := common.WithEndpointHost(row.err, "https://provider.example:8443/v1")
			// #1604: compare the exact values, not just membership of the error chain.
			assert.True(t, reflect.ValueOf(row.err).Equal(reflect.ValueOf(got)),
				"the identical deadline error must be returned, got %T", got)
			assert.Empty(t, common.FailureHost(got), "the caller's deadline must not acquire endpoint metadata")
		})
	}
}

// #1604: a streaming request can receive a plain JSON response; a body
// that breaks off after the 200 must also carry its endpoint's host.
func TestStreamPlainJSONDropKeepsEndpointHost1604(t *testing.T) {
	const fragment = `{"choices":[{"message":{"content":"partial`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(fragment)+1))
		if _, err := io.WriteString(w, fragment); err != nil {
			t.Errorf("#1604: write the partial JSON response: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	endpoint, err := url.Parse(server.URL)
	require.NoError(t, err, "parse the expected endpoint host")
	p := streamProvider1604(t, server.URL)
	ctx, cancel := context.WithTimeout(t.Context(), streamWait1604)
	defer cancel()
	_, err = streamChat1604(ctx, p, nil)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF, "a 200 with a short JSON body must be a transport error")
	assert.Equal(t, endpoint.Hostname(), common.FailureHost(err), "the plain JSON path retains the host without its port")
}

func streamProvider1604(t *testing.T, endpoint string) *openai_compat.Provider {
	t.Helper()
	p, err := openai_compat.NewProvider("fixture-key", endpoint, "")
	require.NoError(t, err, "construct the streaming adapter")
	return p
}

func streamChat1604(ctx context.Context, p *openai_compat.Provider, onChunk func(string)) (*openai_compat.LLMResponse, error) {
	return p.ChatStream(ctx, []openai_compat.Message{{Role: "user", Content: "Hello"}}, nil, "test-model", nil, onChunk, nil)
}

func writeTruncatedChunkedStream1604(w http.ResponseWriter, r *http.Request) (err error) {
	if _, readErr := io.Copy(io.Discard, r.Body); readErr != nil {
		return readErr
	}
	conn, wire, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := conn.Close(); err == nil {
			err = closeErr
		}
	}()
	// #1604: send the first chunk but omit the zero-length chunk required to end the body.
	if _, err := fmt.Fprintf(wire, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n%x\r\n%s\r\n", len(streamPartialEvent1604), streamPartialEvent1604); err != nil {
		return err
	}
	return wire.Flush()
}
