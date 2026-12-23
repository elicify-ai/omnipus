// l2s1_failure_class_dataset_test.go — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-1604-landing2-spec.md §3.1; main spec
// §14.1 table (D72), §14.2 "Not observed"; FR-061, FR-063; T-10, T-11;
// DS-NET; SC-007).
//
// T-10 (DS-NET): one pure function in pkg/providers maps a failed,
// DISPATCHED provider attempt to (failure_class, reason), independent of
// providers.ClassifyError — which returns nil for several inputs and drives
// retry/fallback — and nothing in retry, cooldown or failover reads its
// result (FR-061, FR-063).
//
// The classifier is not implemented on this base. The gate below fails
// naming §14.1; the DS-NET table behind it is carried as data (real error
// values → the spec's expected class/reason) and is CHECK's mutation surface
// once the function lands — its executable form is completed by this same
// author in the test-fix round, calling the real function. New class/reason
// values are string literals, so this file compiles today.
//
// Gate string: "failure_class" in a non-test source of pkg/providers or
// pkg/agent — §14.2's mandated field, which only the step-1 observation and
// the §7.4 shapes carry. (The class/reason WORDS alone cannot gate: the
// contract enum already lists several reason strings.)
package providers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

func l2s1FailureClassLanded(t *testing.T) bool {
	t.Helper()
	for _, dir := range []string{"..", "../agent"} {
		entries, err := os.ReadDir(dir)
		require.NoError(t, err, "SETUP: read %s", dir)
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			src, err := os.ReadFile(filepath.Join(dir, e.Name()))
			require.NoError(t, err, "SETUP: read %s/%s", dir, e.Name())
			if strings.Contains(string(src), "failure_class") {
				return true
			}
		}
	}
	return false
}

// l2s1DsNetTable is DS-NET (main spec §14.1): the attempt outcome as a real
// error value → the expected class/reason. The expected values are the spec's
// table, never the code. DS-NET rows for outcomes that never reach the
// classifier (§14.1 "Not observed": a candidate skipped by cooldown, a route
// error before dispatch, the own limiter, attachment/preview preparation,
// request-build refusals, context cancellation) have no classifier input and
// are pinned as §14.2's call-started exclusions, not rows here.
var l2s1DsNetTable = []struct {
	row  string
	why  string
	err  error
	want string
	reas string
}{
	{"1", "network, DNS", errors.New("dial tcp: lookup api.example.invalid: no such host"), "network", "dns_failure"},
	{"2", "network", errors.New("dial tcp 127.0.0.1:9: connect: connection refused"), "network", "connection_refused"},
	{"3", "network, local", errors.New("connect: network is unreachable"), "network", "network_unreachable"},
	{"4", "network, TLS", errors.New("tls: handshake failure"), "network", "tls_failure"},
	{"5", "timeout before response", errors.New("net/http: timeout awaiting response headers"), "network", "timed_out"},
	{"6", "network, reset before headers", errors.New("read: connection reset by peer"), "network", "connection_dropped"},
	{"7", "200 then mid-stream EOF", fmt.Errorf("read stream body after 200: %w", io.ErrUnexpectedEOF), "network", "connection_dropped"},
	{"8", "200 then long silence", fmt.Errorf("stream monitor: %w", common.ErrStreamStalled), "network", "timed_out"},
	{"9", "API 4xx timeout", &common.ProviderError{Status: 408}, "api", "http_status"},
	{"10", "API rate limit", &common.ProviderError{Status: 429, Body: "rate limit exceeded"}, "api", "http_status"},
	{"11", "API quota/billing", &common.ProviderError{Status: 402, Body: "Insufficient balance"}, "api", "http_status"},
	{"12", "API, empty body", &common.ProviderError{Status: 500}, "api", "http_status"},
	{"13", "API with provider words", &common.ProviderError{Status: 503, Body: `{"error":{"message":"overloaded"}}`}, "api", "http_status"},
	{"14", "API, non-standard status", &common.ProviderError{Status: 529}, "api", "http_status"},
	{"15", "API in-stream error event", &common.StreamProviderError{Code: "provider_error", Message: "Overloaded"}, "api", "http_status"},
	{"16", "request-specific API (chat-only, no incident)", &common.ProviderError{Status: 400, Body: "context_length_exceeded"}, "api", "http_status"},
	{"17", "parse failure on a 200", fmt.Errorf("parse response body: %w", &json.SyntaxError{Offset: 1}), "api", "invalid_response"},
	{"18", "error matching no row", errors.New("the attempt failed in a way no row of the table names"), "unknown", "unknown"},
	{"19", "encode failure after the call started, before any byte (stated limit)", errors.New("provider adapter failed to encode the request: unsupported field"), "unknown", "unknown"},
	{"20", "FIN before response headers (net/http wraps io.EOF)", fmt.Errorf("net/http: failed to read from server: %w", io.EOF), "network", "connection_dropped"},
	{"21", "text fallback: the message carries ': eof' with nothing to unwrap", errors.New("post https://api.example.invalid/v1/chat/completions: failed to read from server: eof"), "network", "connection_dropped"},
}

func TestL2S1FailureClass_Dataset(t *testing.T) {
	if l2s1FailureClassLanded(t) {
		// Behind the gate: every DS-NET row drives the REAL classifier with a
		// real error value and asserts the spec's class/reason verbatim.
		// Completed by this same author in the test-fix round (the function
		// symbol is the implementation's choice; the spec pins only "one pure
		// function in pkg/providers").
		t.Log("§14.1: the classifier landed; the executable rows run in the test-fix round")
		return
	}
	t.Fatalf("BLOCKED: the §14.1 failure-class classifier is not implemented — required by notifications-spec §14.1 (D72; FR-061; T-10/T-11; DS-NET %d rows). "+
		"It owes: one pure function in pkg/providers mapping a failed DISPATCHED provider attempt to (failure_class, reason) per the table — "+
		"DNS/connection-refused/unreachable/TLS/pre-header timeout/reset to network with their reason words; post-200 drops and silence stalls to network/connection_dropped or timed_out; "+
		"any HTTP status >= 400 and in-stream error events to api/http_status; an unparseable 200 body to api/invalid_response; anything else unknown/unknown — "+
		"independent of providers.ClassifyError, with nothing in retry, cooldown or failover reading its result (FR-061, FR-063)", len(l2s1DsNetTable))
}

func TestL2S1FailureClass_RetryClassifierExistsToday(t *testing.T) {
	// Instrument premise (FR-063's baseline): the retry classifier this
	// landing must NOT disturb exists today and drives retry/fallback.
	// Pinned so the gate above cannot be opened by repurposing it. The
	// classifier's full input mapping is the existing provider suite's
	// business and CI's authority, not this pack's oracle; FR-063 requires
	// only that its behaviour stays identical when the independent
	// §14.1 classifier lands. It stays green before and after.
	require.NotNil(t, ClassifyError(&common.ProviderError{Status: 429, Body: "rate limit exceeded"}, "openrouter", "primary-m"),
		"instrument: providers.ClassifyError classifies a 429 today (FR-063's untouched baseline)")
}
