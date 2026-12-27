package providers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

func TestBE2ClassifyFailure_Table(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		class  FailureClass
		reason string
	}{
		{"dns", &net.DNSError{Err: "no such host", Name: "x"}, FailureClassNetwork, FailureReasonDNS},
		{"refused", fmt.Errorf("dial: %w", syscall.ECONNREFUSED), FailureClassNetwork, FailureReasonConnectionRefused},
		{"unreachable", fmt.Errorf("dial: %w", syscall.ENETUNREACH), FailureClassNetwork, FailureReasonNetworkUnreachable},
		{"tls text", errors.New("tls: handshake failure"), FailureClassNetwork, FailureReasonTLS},
		{"timeout", context.DeadlineExceeded, FailureClassNetwork, FailureReasonTimedOut},
		{"reset", fmt.Errorf("read: %w", syscall.ECONNRESET), FailureClassNetwork, FailureReasonConnectionDropped},
		// A server that closes before it answers, as the HTTP client reports it:
		// a *url.Error around io.EOF.
		{"eof", &url.Error{Op: "Post", URL: "http://provider.invalid/v1", Err: io.EOF}, FailureClassNetwork, FailureReasonConnectionDropped},
		{"stall", common.ErrStreamStalled, FailureClassNetwork, FailureReasonTimedOut},
		{"429", &common.ProviderError{Status: 429}, FailureClassAPI, FailureReasonHTTPStatus},
		{"529", &common.ProviderError{Status: 529}, FailureClassAPI, FailureReasonHTTPStatus},
		{"stream event", &common.StreamProviderError{Code: "server_error", Message: "x"}, FailureClassAPI, FailureReasonHTTPStatus},
		{"other", errors.New("something odd"), FailureClassUnknown, FailureReasonUnknown},
	}
	for _, c := range cases {
		class, reason, ok := ClassifyFailure(c.err)
		assert.True(t, ok, c.name)
		assert.Equal(t, c.class, class, c.name)
		assert.Equal(t, c.reason, reason, c.name)
	}
	_, _, ok := ClassifyFailure(context.Canceled)
	assert.False(t, ok, "§14.1: a cancellation is not observed")
	_, _, ok = ClassifyFailure(nil)
	assert.False(t, ok)
}

func TestBE2FailureReasonWords(t *testing.T) {
	assert.Equal(t, "connection refused", FailureReasonWords(FailureReasonConnectionRefused))
	assert.Equal(t, "its address could not be found", FailureReasonWords(FailureReasonDNS))
	for _, r := range []string{FailureReasonHTTPStatus, FailureReasonInvalidResponse, FailureReasonUnknown, ""} {
		assert.Empty(t, FailureReasonWords(r), "§13.2: %q never fills {reason}", r)
	}
}

type lazyWrapError struct{ inner error }

func (w lazyWrapError) Error() string { return "wrapped: " + w.inner.Error() }
func (w lazyWrapError) Unwrap() error { return w.inner }

func TestBE2MaskProviderErrorText_WholeBodyBeforeSelection(t *testing.T) {
	restore := logger.SetSensitiveMaskValues([]string{"sk-live-ABCDEFGHIJ123456"})
	defer restore()
	pe := &common.ProviderError{Status: 401, Body: `{"error":"bad key sk-live-ABCDE` + "\n" + `FGHIJ123456"}`, BodyPreview: "sk-live-ABCDEFGHIJ123456"}
	spe := &common.StreamProviderError{Code: "x", Message: "token sk-live-ABCDEFGHIJ123456"}
	// errors.Join formats lazily, like the fallback chain's own error types;
	// a fmt.Errorf wrapper fixes its text when it is built, which is why the
	// masking runs where the answer comes in, before any wrapping.
	err := errors.Join(pe, lazyWrapError{spe})
	MaskProviderErrorText(err)
	assert.NotContains(t, pe.Body, "ABCDE", "§15.1 M2/D81: a value split by a line break is masked")
	assert.NotContains(t, pe.BodyPreview, "ABCDE")
	assert.NotContains(t, spe.Message, "ABCDE")
	assert.Contains(t, pe.Body, logger.MaskReplacement)
	assert.NotContains(t, err.Error(), "ABCDE", "a wrapper that formats later shows the masked text")
}
