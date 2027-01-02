package providers

import (
	"errors"
	"fmt"
	"testing"
)

func Test1604ClassifyErrorPortIsNotHTTP429(t *testing.T) {
	checkReason := func(t *testing.T, msg string, want FailoverReason) {
		t.Helper()
		got := ClassifyError(errors.New(msg), "fixture-provider", "fixture-model")
		if got == nil {
			t.Fatalf("ClassifyError(%q) returned nil; want retry reason %q", msg, want)
		}
		if got.Reason != want {
			t.Fatalf("ClassifyError(%q) retry reason = %q; want %q", msg, got.Reason, want)
		}
	}

	// Notifications spec §14.1 and DS-NET distinguish a socket reset from an
	// HTTP 429. TestClassifyError_ConnectionDropPatterns pins the retry
	// reason for the reset to FailoverTimeout, independent of the ports.
	t.Run("reset", func(t *testing.T) {
		for _, endpoint := range []string{"source", "destination"} {
			t.Run(endpoint, func(t *testing.T) {
				for _, port := range []int{50000, 42951, 14290, 34290, 33429} {
					t.Run(fmt.Sprintf("port_%d", port), func(t *testing.T) {
						source, destination := port, 443
						if endpoint == "destination" {
							source, destination = destination, source
						}
						msg := fmt.Sprintf("read tcp 127.0.0.1:%d->127.0.0.1:%d: read: connection reset by peer", source, destination)
						checkReason(t, msg, FailoverTimeout)
					})
				}
			})
		}
	})

	t.Run("http_429", func(t *testing.T) {
		for _, tc := range []struct{ name, msg string }{
			{"bare", "429"},
			{"http_spaced", "HTTP 429"},
			{"status_colon", "status: 429"},
			{"status_spaced", "status 429"},
			{"status_with_words", "status 429 too many requests"},
			{"error_colon", "error 429:"},
			{"code_equals", "code=429"},
			{"parenthesized", "(429)"},
			{"error_underscore", "error_429"},
			{"http_compact", "HTTP429"},
		} {
			t.Run(tc.name, func(t *testing.T) { checkReason(t, tc.msg, FailoverRateLimit) })
		}
	})
	t.Run("rate_limit_without_digits", func(t *testing.T) {
		checkReason(t, "too many requests", FailoverRateLimit)
	})
}
