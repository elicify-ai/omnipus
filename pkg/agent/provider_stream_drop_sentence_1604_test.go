package agent

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/providers/openai_compat"
)

// #1604 and notifications spec §13.2: a final connection drop after a 200
// uses the known-host line, not the generic line for an unknown host.
func TestProviderStreamDropFinalSentenceNamesKnownHost1604(t *testing.T) {
	const partial = "A partial answer"
	const event = "data: {\"choices\":[{\"delta\":{\"content\":\"" + partial + "\"}}]}\n\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		// #1604: promise more body bytes than the provider actually sends.
		w.Header().Set("Content-Length", strconv.Itoa(len(event)+1))
		if _, err := io.WriteString(w, event); err != nil {
			t.Errorf("#1604: write the partial reply: %v", err)
		}
	}))
	t.Cleanup(server.Close)

	const providerID, model = "openai", "test-model"
	p, err := openai_compat.NewProvider("fixture-key", server.URL, "", openai_compat.WithProviderID(providerID))
	require.NoError(t, err, "construct the streaming adapter")
	ctx, cancel := context.WithTimeout(t.Context(), busWaitBudget)
	defer cancel()
	var chunks []string
	_, err = p.ChatStream(ctx, []providers.Message{{Role: "user", Content: "Hello"}}, nil, model, nil,
		func(chunk string) { chunks = append(chunks, chunk) }, nil)
	require.Equal(t, []string{partial}, chunks, "the failure must occur after content is streamed")
	require.ErrorIs(t, err, io.ErrUnexpectedEOF, "the 200 response body ended early")
	failure := providers.ClassifyError(err, providerID, model)
	require.NotNil(t, failure, "the production attempt classifier must preserve the failure")

	got := TranslateTurnError(failure)
	host, _, err := net.SplitHostPort(server.Listener.Addr().String())
	require.NoError(t, err, "read the host from the test listener, not the result")
	want := "I couldn't reach OpenAI (" + host + "): the connection dropped. Fix: check your network or proxy."
	assert.Equal(t, CodeNetwork, got.Code, "final error is a network failure")
	assert.Equal(t, want, got.Message, "#1604: final copy for a dropped connection with a known provider host")
}

// #1604 and notifications spec §13.2: an actual TCP reset can put both
// socket addresses in the cause. The final chat sentence names only the host.
func TestProviderStreamTCPResetFinalSentenceNamesOnlyHost1604(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), busWaitBudget)
	defer cancel()
	const partial = "A partial answer"
	const event = "data: {\"choices\":[{\"delta\":{\"content\":\"" + partial + "\"}}]}\n\n"
	consumed := make(chan struct{})
	resetDone := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resetDone <- resetAfterStreamChunk1604(ctx, w, r, event, consumed)
	}))
	t.Cleanup(server.Close)
	host, _, err := net.SplitHostPort(server.Listener.Addr().String())
	require.NoError(t, err, "read the expected host from the listener")
	const providerID, model = "openai", "test-model"
	p, err := openai_compat.NewProvider("fixture-key", server.URL, "", openai_compat.WithProviderID(providerID))
	require.NoError(t, err, "construct the streaming adapter")
	var chunks []string
	_, err = p.ChatStream(ctx, []providers.Message{{Role: "user", Content: "Hello"}}, nil, model, nil, func(chunk string) {
		chunks = append(chunks, chunk)
		if len(chunks) == 1 {
			close(consumed)
		}
	}, nil)
	select {
	case resetErr := <-resetDone:
		require.NoError(t, resetErr, "server completed an abortive TCP close after the first chunk")
	case <-ctx.Done():
		t.Fatalf("#1604: did not observe the server issue a TCP reset: %v", ctx.Err())
	}
	require.Equal(t, []string{partial}, chunks, "the reset happened mid-reply")
	var tcpErr *net.OpError
	require.ErrorAs(t, err, &tcpErr, "transport read failed; a graceful/truncated EOF alone is not a TCP reset")
	require.Equal(t, "read", tcpErr.Op, "the failure occurred while reading the reply")
	assert.Equal(t, host, common.FailureHost(err), "only the server host is carried as metadata")
	class, reason, classified := providers.ClassifyFailure(err)
	require.True(t, classified, "a dispatched reset is a classified failure")
	assert.Equal(t, providers.FailureClassNetwork, class, "failure class")
	assert.Equal(t, "connection_dropped", reason, "notifications spec §14.1 failure reason")
	failure := providers.ClassifyError(err, providerID, model)
	require.NotNil(t, failure, "the production attempt classifier must preserve the reset")
	got := TranslateTurnError(failure)
	want := "I couldn't reach OpenAI (" + host + "): the connection dropped. Fix: check your network or proxy."
	assert.Equal(t, CodeNetwork, got.Code, "final error is a network failure")
	assert.Equal(t, want, got.Message, "the final sentence names the host alone, not either socket address or port")
}

func resetAfterStreamChunk1604(ctx context.Context, w http.ResponseWriter, r *http.Request, event string, consumed <-chan struct{}) (fixtureErr error) {
	if _, err := io.Copy(io.Discard, r.Body); err != nil {
		return err
	}
	conn, wire, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := conn.Close(); fixtureErr == nil {
			fixtureErr = closeErr
		}
	}()
	tcp, ok := conn.(*net.TCPConn)
	if !ok {
		return fmt.Errorf("expected a TCP connection, got %T", conn)
	}
	if _, err := fmt.Fprintf(wire, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n%x\r\n%s\r\n", len(event), event); err != nil {
		return err
	}
	if err := wire.Flush(); err != nil {
		return err
	}
	select {
	case <-consumed:
		// #1604: zero linger makes Close abort the socket with a TCP reset.
		return tcp.SetLinger(0)
	case <-ctx.Done():
		return ctx.Err()
	}
}
