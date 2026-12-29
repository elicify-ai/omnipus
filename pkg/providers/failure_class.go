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

	"github.com/elicify-ai/omnipus/pkg/logger"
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
		if spe.UsageOnly {
			if networkFailureReason(err) != "" {
				return "", "", false // the connection failed, the provider did not answer
			}
			// The reply arrived, but part of it could not be read.
			return FailureClassAPI, FailureReasonInvalidResponse, true
		}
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
	case isClosedWhileSending(err):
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
	case strings.Contains(msg, "write tcp") && strings.Contains(msg, "use of closed network connection"):
		return FailureReasonConnectionDropped // see isClosedWhileSending
	}
	return ""
}

// isClosedWhileSending reports a provider that closed the connection while
// the request was still being written: net/http notices the close first and
// the write then fails with net.ErrClosed. The same error on a read means our
// own side closed the body (common.IsBodyClosedStreamError), so it is not one.
func isClosedWhileSending(err error) bool {
	var op *net.OpError
	for errors.As(err, &op) {
		if op.Op == "write" {
			return errors.Is(op.Err, net.ErrClosed)
		}
		err = op.Err
	}
	return false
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

// failureReasonWords are the fixed {reason} words of the network reasons
// (notifications spec §13.2, "{reason} words"). http_status,
// invalid_response and unknown never fill {reason}.
var failureReasonWords = map[string]string{
	FailureReasonDNS:                "its address could not be found",
	FailureReasonConnectionRefused:  "connection refused",
	FailureReasonNetworkUnreachable: "the network is unreachable",
	FailureReasonTLS:                "the secure connection failed",
	FailureReasonTimedOut:           "it did not answer in time",
	FailureReasonConnectionDropped:  "the connection dropped",
}

// FailureReasonWords returns the §13.2 {reason} words of a failure reason,
// or "" for a reason that never fills {reason}. The chat sentences and the
// centre titles (§13.6) both read them here, so the two never differ.
func FailureReasonWords(reason string) string {
	return failureReasonWords[reason]
}

// maxErrorTreeDepth bounds MaskProviderErrorText's walk; real error chains
// are a few layers deep.
const maxErrorTreeDepth = 64

// MaskProviderErrorText masks, in place, the provider's own text in every
// provider error reachable from err: a ProviderError's Body and BodyPreview
// and a StreamProviderError's Message (notifications spec §15.1, D81). The
// whole text is masked before anything picks a message out of it, logs it
// or forwards it; the error values belong to one attempt, so every later
// reader, and every wrapper that formats them later, sees the masked text.
// A wrapper built before the call keeps its old text (fmt.Errorf fixes its
// text when it is built), so call it where the provider's answer comes in,
// before any wrapping or other reader. A text that cannot be masked is
// dropped (logger.MaskIngressText).
func MaskProviderErrorText(err error) {
	walkErrorTree(err, 0, func(e error) {
		switch v := e.(type) { //nolint:errorlint // walkErrorTree visits every wrapped layer itself, so each node is matched by its own type
		case *common.ProviderError:
			if v != nil {
				v.Body = logger.MaskIngressText("provider error body", v.Body)
				v.BodyPreview = logger.MaskIngressText("provider error body preview", v.BodyPreview)
			}
		case *common.StreamProviderError:
			if v != nil {
				v.Message = logger.MaskIngressText("provider stream error message", v.Message)
			}
		}
	})
}

// walkErrorTree calls visit for err and for every error reachable from it
// through Unwrap() error and Unwrap() []error.
func walkErrorTree(err error, depth int, visit func(error)) {
	if err == nil || depth > maxErrorTreeDepth {
		return
	}
	visit(err)
	switch u := err.(type) { //nolint:errorlint // this is the unwrapping step itself: it reads the Unwrap methods of one layer
	case interface{ Unwrap() []error }:
		for _, inner := range u.Unwrap() {
			walkErrorTree(inner, depth+1, visit)
		}
	case interface{ Unwrap() error }:
		walkErrorTree(u.Unwrap(), depth+1, visit)
	}
}
