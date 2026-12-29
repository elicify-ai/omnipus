package agent

// Real network failures for classification rows, made by the HTTP provider
// itself (notifications spec §14.1, network rows): a connection that is
// refused, and a server that takes the request and never answers.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"syscall"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers"
)

// A connection that is refused, and a call that gets no answer, are network
// failures (§14.1: refused is connection_refused, no answer is timed_out). The
// chat line for a call with no answer keeps its own time-out code (§13, row
// A7), so only the failure class is asserted for it.
func TestNetworkFailureClasses_1604(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure func(t *testing.T) error
		reason  string
	}{
		{"connection_refused", refusedConnectionErr, providers.FailureReasonConnectionRefused},
		{"no_answer", noAnswerErr, providers.FailureReasonTimedOut},
	} {
		t.Run(tc.name, func(t *testing.T) {
			class, reason, ok := providers.ClassifyFailure(tc.failure(t))
			if !ok || class != providers.FailureClassNetwork || reason != tc.reason {
				t.Fatalf("classified as (%q, %q, %v), want (%q, %q, true)",
					class, reason, ok, providers.FailureClassNetwork, tc.reason)
			}
		})
	}
}

// failedProviderCall makes one non-streaming call to url and returns its error
// the way the loop hands it on.
func failedProviderCall(t *testing.T, url string, timeoutSeconds int) error {
	t.Helper()
	p, err := providers.NewHTTPProviderWithMaxTokensFieldAndRequestTimeout("fixture-key", url, "", "", timeoutSeconds, nil)
	if err != nil {
		t.Fatalf("BLOCKED: build the provider: %v", err)
	}
	_, err = p.Chat(context.Background(), []providers.Message{{Role: "user", Content: "hello"}}, nil, "test-model", nil)
	if err == nil {
		t.Fatalf("BLOCKED: the call to %s succeeded", url)
	}
	return fmt.Errorf("LLM call failed after retries: %w", err)
}

// refusedConnectionErr is a call to a port nothing listens on.
func refusedConnectionErr(t *testing.T) error {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("BLOCKED: reserve a port: %v", err)
	}
	url := "http://" + listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("BLOCKED: free the port: %v", err)
	}
	failure := failedProviderCall(t, url, 5)
	if !errors.Is(failure, syscall.ECONNREFUSED) {
		t.Fatalf("BLOCKED: the fixture is not a refused connection: %v", failure)
	}
	return failure
}

// noAnswerErr is a call to a server that takes the request and never sends a
// response; the call's own one-second limit ends it.
func noAnswerErr(t *testing.T) error {
	t.Helper()
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })
	failure := failedProviderCall(t, server.URL, 1)
	var netErr net.Error
	if !errors.As(failure, &netErr) || !netErr.Timeout() {
		t.Fatalf("BLOCKED: the fixture is not a timeout: %v", failure)
	}
	return failure
}
