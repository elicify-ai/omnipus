package providers

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"syscall"

	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// FailureClass is the §14.1 class of a failed, dispatched provider attempt
// (notifications spec D72): network, api or unknown. It is an observation
// for logging, incidents and chat wording only: nothing in retry, cooldown
// or failover reads it (FR-063); those keep using ClassifyError.
type FailureClass string

// Failure classes (notifications spec §14.1).
const (
	FailureClassNetwork FailureClass = "network"
	FailureClassAPI     FailureClass = "api"
	FailureClassUnknown FailureClass = "unknown"
)

// Failure reasons (notifications spec §14.1; the FailureReason contract).
const (
	FailureReasonDNS                = "dns_failure"
	FailureReasonConnectionRefused  = "connection_refused"
	FailureReasonNetworkUnreachable = "network_unreachable"
	FailureReasonTLS                = "tls_failure"
	FailureReasonTimedOut           = "timed_out"
	FailureReasonConnectionDropped  = "connection_dropped"
	FailureReasonHTTPStatus         = "http_status"
	FailureReasonInvalidResponse    = "invalid_response"
	FailureReasonUnknown            = "unknown"
)

// ClassifyFailure maps the error of a failed, dispatched provider attempt to
// its §14.1 (failure_class, reason). It is pure: it reads only err. ok is
// false for an error the observation never records — nil and context
// cancellation (Stop, shutdown). A failure the table does not name is
// (unknown, unknown).
func ClassifyFailure(err error) (class FailureClass, reason string, ok bool) {
	if err == nil || errors.Is(err, context.Canceled) {
		return "", "", false
	}
	if c, r, hit := classifyAPIFailure(err); hit {
		return c, r, true
	}
	if r := networkFailureReason(err); r != "" {
		return FailureClassNetwork, r, true
	}
	return FailureClassUnknown, FailureReasonUnknown, true
}

// classifyAPIFailure covers the provider-answered rows: an HTTP status of
// 400 or more, a provider error event inside a 200 stream, and a 200 whose
// body is not the expected response.
func classifyAPIFailure(err error) (FailureClass, string, bool) {
	var pe *common.ProviderError
	if errors.As(err, &pe) && pe.Status >= 400 {
		return FailureClassAPI, FailureReasonHTTPStatus, true
	}
	var spe *common.StreamProviderError
	if errors.As(err, &spe) {
		if errors.Is(err, common.ErrEmptyStream) {
			return FailureClassAPI, FailureReasonInvalidResponse, true
		}
		return FailureClassAPI, FailureReasonHTTPStatus, true
	}
	var syntaxErr *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &syntaxErr) || errors.As(err, &typeErr) {
		return FailureClassAPI, FailureReasonInvalidResponse, true
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "failed to parse json response") || strings.Contains(msg, "failed to decode response") {
		return FailureClassAPI, FailureReasonInvalidResponse, true
	}
	return "", "", false
}

// networkFailureReason returns the network reason of err, or "" when err is
// not a network failure. A stall after a 200 is timed_out and a drop after a
// 200 is connection_dropped (D72), so both stream cases land here too.
func networkFailureReason(err error) string {
	if errors.Is(err, common.ErrStreamStalled) {
		return FailureReasonTimedOut
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) && !dnsErr.IsTimeout {
		return FailureReasonDNS
	}
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return FailureReasonConnectionRefused
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		return FailureReasonNetworkUnreachable
	case isTLSFailure(err):
		return FailureReasonTLS
	case errors.Is(err, context.DeadlineExceeded), isNetTimeout(err):
		return FailureReasonTimedOut
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE):
		return FailureReasonConnectionDropped
	case errors.Is(err, io.EOF):
		// §14.1: a connection the server closed (FIN) before the response
		// headers, or during a 200 stream, is a dropped connection like a
		// reset one; net/http reports it as io.EOF ("failed to read from
		// server: EOF"). A failed attempt never carries a clean end of
		// stream: that is a success, never classified.
		return FailureReasonConnectionDropped
	}
	return networkReasonFromText(strings.ToLower(err.Error()))
}

// networkReasonFromText reads the standard library's error wording, for
// errors that reached here flattened into text (adapters often wrap with %v).
func networkReasonFromText(msg string) string {
	switch {
	case strings.Contains(msg, "no such host"):
		return FailureReasonDNS
	case strings.Contains(msg, "connection refused"):
		return FailureReasonConnectionRefused
	case strings.Contains(msg, "network is unreachable"), strings.Contains(msg, "no route to host"):
		return FailureReasonNetworkUnreachable
	case strings.Contains(msg, "tls:"), strings.Contains(msg, "x509:"):
		return FailureReasonTLS
	case strings.Contains(msg, "i/o timeout"), strings.Contains(msg, "timeout awaiting response headers"),
		strings.Contains(msg, "client.timeout exceeded"), strings.Contains(msg, "deadline exceeded"):
		return FailureReasonTimedOut
	case strings.Contains(msg, "connection reset by peer"), strings.Contains(msg, "broken pipe"),
		strings.Contains(msg, "unexpected eof"), strings.Contains(msg, "goaway"), strings.Contains(msg, "stream error:"),
		msg == "eof", strings.HasSuffix(msg, ": eof"):
		return FailureReasonConnectionDropped
	}
	return ""
}

func isTLSFailure(err error) bool {
	var recordErr tls.RecordHeaderError
	var certErr *tls.CertificateVerificationError
	var unknownAuth x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var invalidErr x509.CertificateInvalidError
	return errors.As(err, &recordErr) || errors.As(err, &certErr) || errors.As(err, &unknownAuth) ||
		errors.As(err, &hostErr) || errors.As(err, &invalidErr)
}

func isNetTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
