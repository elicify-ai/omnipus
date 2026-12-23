// failure_class_dataset_test.go — T-10 and T-11 for the notifications #1604
// second half (spec docs/internal/specs/notifications-1604-landing2-spec.md
// §3.1 tests T-10/T-11; main spec §14.1, §19.1 T-10/T-11; DS-NET; FR-063;
// SC-007 22/22).
//
// T-10 (DS-NET): the pure §14.1 classifier pkg/providers::ClassifyFailure
// maps a failed, DISPATCHED provider attempt to (failure_class, reason) —
// network | api | unknown per the DS-NET table — independent of
// providers.ClassifyError, and nothing in retry, cooldown or failover reads
// its result (FR-063).
//
// WIRING: every DS-NET row drives the REAL ClassifyFailure with a real error
// value (the spec's "Input (attempt outcome)" column turned into the error
// the adapter would actually produce), and the expected class/reason derive
// from the DS-NET table verbatim. On the pre-step-1 tree this file does not
// compile — the missing symbols (ClassifyFailure, FailureClass and its
// values) are the red, loudly; from the step-1 tree it compiles and runs
// every row.
//
// Rows 19–24 of DS-NET are "not observed": those outcomes never produce a
// dispatched-attempt error, so there is no input the classifier could
// receive — they are pinned as comments here (19, 21–24) plus the
// machine-checkable half of row 20 (cancellation classifies to ok=false).
//
// s1seams gate: this file drives pkg/providers::ClassifyFailure, the §14.1
// classifier the second half adds — it does not exist on the pre-change
// tree, so the s1seams build's compile error naming ClassifyFailure is the
// red; the default build of the package stays clean for its own tests.
//go:build s1seams

package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// dsNetTable is DS-NET verbatim (notifications spec §20.1): the attempt
// outcome as a real error value → expected class/reason. The expected values
// are the spec's "Expected class / reason" column (parentheticals there are
// prose about the row, not part of the reason value).
var dsNetTable = []struct {
	row  string
	why  string
	err  error
	want FailureClass
	reas string
}{
	{"1", "network, DNS", errors.New("dial tcp: lookup api.example.invalid: no such host"), FailureClassNetwork, "dns_failure"},
	{"2", "network", errors.New("dial tcp 127.0.0.1:9: connect: connection refused"), FailureClassNetwork, "connection_refused"},
	{"3", "network, local", errors.New("connect: network is unreachable"), FailureClassNetwork, "network_unreachable"},
	{"4", "network, TLS", errors.New("tls: handshake failure"), FailureClassNetwork, "tls_failure"},
	{"5", "timeout before response", errors.New("net/http: timeout awaiting response headers"), FailureClassNetwork, "timed_out"},
	{"6", "network, reset before headers", errors.New("read: connection reset by peer"), FailureClassNetwork, "connection_dropped"},
	{"7", "D72: 200 then mid-stream EOF", fmt.Errorf("read stream body after 200: %w", io.ErrUnexpectedEOF), FailureClassNetwork, "connection_dropped"},
	{"8", "D72: 200 then 300 s silence", fmt.Errorf("stream monitor: %w", common.ErrStreamStalled), FailureClassNetwork, "timed_out"},
	{"9", "API 4xx timeout", &common.ProviderError{Status: 408}, FailureClassAPI, "http_status"},
	{"10", "API rate limit", &common.ProviderError{Status: 429, Body: "rate limit exceeded"}, FailureClassAPI, "http_status"},
	{"11", "API quota/billing", &common.ProviderError{Status: 402, Body: "Insufficient balance"}, FailureClassAPI, "http_status"},
	{"12", "API, empty body", &common.ProviderError{Status: 500}, FailureClassAPI, "http_status"},
	{"13", "API with provider words", &common.ProviderError{Status: 503, Body: `{"error":{"message":"overloaded"}}`}, FailureClassAPI, "http_status"},
	{"14", "API, non-standard status", &common.ProviderError{Status: 529}, FailureClassAPI, "http_status"},
	{"15", "API in-stream error event", &common.StreamProviderError{Code: "provider_error", Message: "Overloaded"}, FailureClassAPI, "http_status"},
	{"16", "request-specific API (D71: chat-only, no incident)", &common.ProviderError{Status: 400, Body: "context_length_exceeded"}, FailureClassAPI, "http_status"},
	{"17", "parse failure on a 200", fmt.Errorf("parse response body: %w", &json.SyntaxError{Offset: 1}), FailureClassAPI, "invalid_response"},
	{"18", "error matching no row", errors.New("the attempt failed in a way no row of the table names"), FailureClassUnknown, "unknown"},
	{"25", "§14.2 stated limit: encode failure after the call started, before any byte", errors.New("provider adapter failed to encode the request: unsupported field"), FailureClassUnknown, "unknown"},
	// DS-NET row 26: the server closed the connection cleanly (FIN) before
	// the response headers — net/http surfaces it as
	// "failed to read from server: EOF" wrapping io.EOF. Spec §14.1: a
	// connection dropped before response headers is network /
	// connection_dropped.
	{"26", "FIN before response headers: net/http wraps io.EOF", fmt.Errorf("net/http: failed to read from server: %w", io.EOF), FailureClassNetwork, "connection_dropped"},
	// DS-NET row 27: the same drop seen through the TEXT fallback — no
	// inspectable wrap survives the layers, only the message ("…: eof").
	// Spec §14.1 again: dropped before headers.
	{"27", "text fallback: the message carries ': eof' with nothing to unwrap", errors.New("post https://api.example.invalid/v1/chat/completions: failed to read from server: eof"), FailureClassNetwork, "connection_dropped"},
}

func TestFailureClassDataset(t *testing.T) {
	for _, r := range dsNetTable {
		class, reason, ok := ClassifyFailure(r.err)
		require.True(t, ok, "DS-NET row %s (%s): a dispatched attempt's failure is observed", r.row, r.why)
		assert.Equal(t, r.want, class, "DS-NET row %s (%s): class", r.row, r.why)
		assert.Equal(t, r.reas, reason, "DS-NET row %s (%s): reason", r.row, r.why)
	}

	// DS-NET row 20's machine-checkable half: context cancellation by Stop
	// during the attempt is NOT a failure — the classifier never observes it
	// (ok=false, so no caller can log or incident it).
	class, reason, ok := ClassifyFailure(context.Canceled)
	assert.False(t, ok, "DS-NET row 20: cancellation by Stop is not observed")
	assert.Empty(t, class, "row 20: no class for a cancellation")
	assert.Empty(t, reason, "row 20: no reason for a cancellation")
	class, reason, ok = ClassifyFailure(fmt.Errorf("dispatch aborted: %w", context.Canceled))
	assert.False(t, ok, "row 20: a wrapped cancellation is still not observed")
	assert.Empty(t, class)
	assert.Empty(t, reason)

	// And nil (no error) is likewise never an observation.
	_, _, ok = ClassifyFailure(nil)
	assert.False(t, ok, "nil is not a failure observation")

	// Rows 19, 21–24 ("not observed") have NO classifier input at all: the
	// own rate limiter denies before dispatch (19), the candidate is skipped
	// by cooldown (21), the route build fails before dispatch (22), the
	// inspection-image attachment fails before the provider call starts
	// (23), and the context-window check refuses before the provider call
	// (24). Each is a pre-dispatch outcome — an error never reaches
	// ClassifyFailure, which is exactly why DS-NET marks them "not
	// observed". They are the T-29 producer-scope rows, not classification
	// rows.
}

// TestRetryDecisionsUnchangedByClass pins FR-063 (SC-007): the FallbackChain
// reads nothing from the §14.1 class. The flip axis drives the SAME chain
// dataset with failure shapes whose CLASSES differ (api vs network, plus the
// two partial-output shapes: an in-stream provider error and a stalled
// stream) — the recorded decisions must be identical across all of them,
// while ClassifyFailure demonstrably assigns different classes to the same
// inputs. Cancellation rides along as the never-observed control.
func TestRetryDecisionsUnchangedByClass(t *testing.T) {
	api500 := &common.ProviderError{Status: 500, Body: ""}
	refused := errors.New("dial tcp 127.0.0.1:9: connect: connection refused")
	streamErr := &common.StreamProviderError{Code: "provider_error", Message: "Overloaded"}
	stalled := fmt.Errorf("stream monitor: %w", common.ErrStreamStalled)

	// The classes genuinely differ across these shapes — if the chain
	// decided differently on any of them, FR-063 would be violated.
	classes := map[string]FailureClass{}
	for name, err := range map[string]error{"api_500": api500, "network_refused": refused, "stream_error": streamErr, "stalled": stalled} {
		class, _, ok := ClassifyFailure(err)
		require.True(t, ok, "%s: the shape is an observed failure", name)
		classes[name] = class
	}
	assert.Equal(t, FailureClassAPI, classes["api_500"], "fixture: the 500 classifies api")
	assert.Equal(t, FailureClassNetwork, classes["network_refused"], "fixture: the refusal classifies network")
	assert.Equal(t, FailureClassAPI, classes["stream_error"], "fixture: the in-stream error classifies api (partial output)")
	assert.Equal(t, FailureClassNetwork, classes["stalled"], "fixture: the stall classifies network (partial output, D72)")
	require.NotEqual(t, classes["api_500"], classes["network_refused"],
		"flip axis premise: the driven shapes really carry different classes")

	// The flip: same chain, same dataset, only the failure class differs —
	// identical decisions, byte for byte.
	drive := func(t *testing.T, primaryErr error) string {
		t.Helper()
		p := &failureClassScripted{primaryErr: primaryErr}
		chain := NewFallbackChain(NewCooldownTracker())
		res, err := chain.Execute(context.Background(),
			[]FallbackCandidate{{Provider: "p1", Model: "primary-m"}, {Provider: "p1", Model: "final-x"}},
			func(ctx context.Context, provider, model string) (*LLMResponse, error) {
				return p.Chat(ctx, nil, nil, model, nil)
			})
		require.NoError(t, err, "chain answers on the final candidate")
		require.NotEmpty(t, res.Attempts, "chain records the failed attempt")
		primaryFailed := res.Attempts[0].Error != nil
		return fmt.Sprintf("model=%s content=%s attempts=%d primaryFailed=%t retries=%d",
			res.Model, res.Response.Content, len(res.Attempts), primaryFailed, res.Retries)
	}
	decision := drive(t, api500)
	for name, shape := range map[string]error{
		"network_refused": refused, "stream_error": streamErr, "stalled": stalled,
	} {
		assert.Equal(t, decision, drive(t, shape),
			"FR-063: the %s shape flips only the failure class — the chain's decision must stay identical", name)
	}

	// Cancellation is never a class the chain could read (row 20): the
	// classifier refuses it, so a cancelled attempt cannot enter any
	// class-driven decision path.
	_, _, ok := ClassifyFailure(context.Canceled)
	assert.False(t, ok, "FR-063/row 20: a cancelled attempt carries no class at all")
}

// failureClassScripted answers on "final-x" and fails every other model
// with the given error.
type failureClassScripted struct{ primaryErr error }

func (p *failureClassScripted) Chat(_ context.Context, _ []Message, _ []ToolDefinition, model string, _ map[string]any) (*LLMResponse, error) {
	if model != "final-x" {
		return nil, p.primaryErr
	}
	return &LLMResponse{Content: "final-x", FinishReason: "stop"}, nil
}

func (p *failureClassScripted) GetDefaultModel() string { return "primary-m" }
