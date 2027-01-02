package providers

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

func Test1604ClassifyFailureClosedConnection(t *testing.T) {
	source := &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 42000}
	target := &net.TCPAddr{IP: net.IPv4(192, 0, 2, 2), Port: 443}
	tcpError := func(op string, err error) *net.OpError {
		return &net.OpError{Op: op, Net: "tcp", Source: source, Addr: target, Err: err}
	}
	// net/http reports a body-copy failure as readfrom wrapping the failed
	// socket write. The inner operation, not the outer "readfrom", is the clue.
	writeClosed := fmt.Errorf("failed to send request: %w", &url.Error{
		Op: "Post", URL: "https://provider.invalid/chat/completions",
		Err: tcpError("readfrom", tcpError("write", net.ErrClosed)),
	})
	// A closed response-body read can be local; without cancellation or a
	// typed stall, it is not evidence that the remote provider dropped us.
	readClosed := fmt.Errorf("read response body: %w", tcpError("read", net.ErrClosed))

	// Notifications spec §14.1: a drop before headers is network / dropped,
	// but deadline and stall are timeouts, and other failures are unknown.
	cases := []struct {
		name   string
		err    error
		class  FailureClass
		reason string
	}{
		{"write_wrapped", writeClosed, FailureClassNetwork, FailureReasonConnectionDropped},
		{"write_flattened", errors.New(writeClosed.Error()), FailureClassNetwork, FailureReasonConnectionDropped},
		{"deadline_with_write", errors.Join(writeClosed, context.DeadlineExceeded), FailureClassNetwork, FailureReasonTimedOut},
		{"stall_with_write", errors.Join(writeClosed, common.NewStallError(time.Minute)), FailureClassNetwork, FailureReasonTimedOut},
		{"read_wrapped", readClosed, FailureClassUnknown, FailureReasonUnknown},
		{"read_flattened", errors.New(readClosed.Error()), FailureClassUnknown, FailureReasonUnknown},
		{"response_body_closed", errors.New("http: response body closed"), FailureClassUnknown, FailureReasonUnknown},
		{"unrelated_text", errors.New("unexpected provider fixture result"), FailureClassUnknown, FailureReasonUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			class, reason, ok := ClassifyFailure(tc.err)
			if !ok || class != tc.class || reason != tc.reason {
				t.Fatalf("ClassifyFailure(%q) = %s/%s, observed=%t; want %s/%s, observed=true", tc.err, class, reason, ok, tc.class, tc.reason)
			}
		})
	}

	t.Run("canceled_with_write_is_not_observed", func(t *testing.T) {
		class, reason, ok := ClassifyFailure(errors.Join(writeClosed, context.Canceled))
		if ok {
			t.Fatalf("canceled request was observed as %s/%s; want observed=false", class, reason)
		}
	})
}
