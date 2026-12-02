// failure_class_dataset_test.go — T-10 and T-11 for landing 2 (spec
// a97d2d388 §14.1, §19 rows T-10/T-11; DS-NET; FR-063; SC-007).
//
// T-10 (DS-NET): one pure function in pkg/providers maps a failed,
// DISPATCHED provider attempt to (failure_class, reason) — network|api|
// unknown per the §14.1 table — independent of providers.ClassifyError,
// and nothing in retry, cooldown or failover reads its result (FR-063).
// The function does not exist yet, so the probe below is the RED gate:
// it fails BLOCKED naming §14.1 and the DS-NET table it must satisfy.
// The dsNetTable behind the probe is the spec-derived oracle the landed
// function is asserted against (CHECK mutates against these rows).
//
// T-11 (FR-063, SC-007 "retry/fallback outcomes 100% equal to
// pre-change"): the baseline half runs today — the real FallbackChain's
// outcomes for an api-shaped and a network-shaped failure are pinned as
// the pre-change characterization baseline (labelled as such); the
// class-flip axis (flip only the failure class, outcomes must stay
// equal, cancellation and partial output included) needs the T-10
// function, so it sits behind the probe and is written with it.
package providers

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// dsNetTable is DS-NET verbatim (spec a97d2d388): input observation →
// expected class/reason. Rows 19–24 are "not observed" (no class, no
// log, no incident); row 25 is the stated adapter-encode limit
// (unknown/unknown, WARN, no incident).
var dsNetTable = []struct{ row, input, class, reason string }{
	{"1", "dial tcp: lookup api.example.invalid: no such host", "network", "dns_failure"},
	{"2", "dial tcp 127.0.0.1:9: connect: connection refused", "network", "connection_refused"},
	{"3", "connect: network is unreachable", "network", "network_unreachable"},
	{"4", "tls: handshake failure", "network", "tls_failure"},
	{"5", "net/http: timeout awaiting response headers", "network", "timed_out"},
	{"6", "read: connection reset by peer (before headers)", "network", "connection_dropped"},
	{"7", "200 then unexpected EOF mid-stream (D72)", "network", "connection_dropped"},
	{"8", "200 then 300 s silence (provider_stalled) (D72)", "network", "timed_out"},
	{"9", "HTTP 408", "api", "http_status"},
	{"10", "HTTP 429 rate limit exceeded", "api", "http_status (code rate_limited)"},
	{"11", "HTTP 402 Insufficient balance", "api", "http_status (quota_billing)"},
	{"12", "HTTP 500 empty body", "api", "http_status (provider_says absent)"},
	{"13", `HTTP 503 {"error":{"message":"overloaded"}}`, "api", `http_status (provider_says "overloaded")`},
	{"14", "HTTP 529", "api", "http_status"},
	{"15", `200 + stream error event {"type":"error","error":{"message":"Overloaded"}}`, "api", "http_status"},
	{"16", "HTTP 400 context_length_exceeded", "api", "http_status (chat-only, no incident — D71)"},
	{"17", "200 with a body that is not the expected response", "api", "invalid_response"},
	{"18", "a dispatched request failing with an error matching no row", "unknown", "unknown"},
	{"25", "adapter fails to encode the request after the call started", "unknown", "unknown (WARN, no incident — §14.2 stated limit)"},
}

func TestFailureClassDataset(t *testing.T) {
	// Probe: the §14.1 pure function does not exist in pkg/providers
	// today (landing 1 has only ClassifyError, the retry/failover
	// classifier the spec explicitly says this function is independent
	// of). Scan the package sources the way the generated-type probe in
	// pkg/api/generated does.
	entries, err := os.ReadDir(".")
	require.NoError(t, err, "SETUP: read the pkg/providers sources")
	found := false
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(e.Name())
		require.NoError(t, err, "SETUP: read %s", e.Name())
		if strings.Contains(string(src), "FailureClass") || strings.Contains(string(src), "failure_class") ||
			strings.Contains(string(src), "ClassifyFailure") {
			found = true
		}
	}
	if !found {
		t.Fatalf("BLOCKED: the §14.1 failure-class function is not implemented — required by notifications-spec §14.1 (D72; DS-NET %d rows). One pure function in pkg/providers maps a failed DISPATCHED attempt to (failure_class, reason), independent of ClassifyError (FR-063); rows 19–24 of the table are never observed at all", len(dsNetTable)+6)
	}

	// Behind the probe (runs once the function lands): every DS-NET row.
	for _, r := range dsNetTable {
		class, reason := classifyFailureClassForTest(r.input)
		assert.Equal(t, r.class, class, "DS-NET row %s (%s): class", r.row, r.input)
		assert.Equal(t, r.reason, reason, "DS-NET row %s (%s): reason", r.row, r.input)
	}
}

// classifyFailureClassForTest is the seam the landed §14.1 function must
// plug: it is declared so this file compiles today and is only reachable
// behind the probe above (which fails first). It currently panics —
// unreachable while the probe blocks.
func classifyFailureClassForTest(input string) (class, reason string) {
	panic("BLOCKED: the §14.1 failure-class seam is not implemented — TestFailureClassDataset's probe gates this call")
}

// TestRetryDecisionsUnchangedByClass pins FR-063's baseline (SC-007):
// the real FallbackChain's outcome shape for an api-shaped failure and a
// network-shaped failure, recorded NOW as the pre-change
// characterization baseline. When the T-10 class function lands, this
// dataset must produce byte-identical outcomes — the flip axis (same
// chain, only the class differs, cancellation and partial output
// included) is written with the function behind T-10's probe.
func TestRetryDecisionsUnchangedByClass(t *testing.T) {
	// characterization test — pins pre-change behaviour as the FR-063
	// baseline; it is not itself the verification of FR-063 (the flip
	// axis behind the probe is).
	drive := func(t *testing.T, primaryErr error) *FallbackResult {
		t.Helper()
		p := &classDatasetScripted{primaryErr: primaryErr}
		chain := NewFallbackChain(NewCooldownTracker())
		res, err := chain.Execute(context.Background(),
			[]FallbackCandidate{{Provider: "p1", Model: "primary-m"}, {Provider: "p1", Model: "final-x"}},
			func(ctx context.Context, provider, model string) (*LLMResponse, error) {
				return p.Chat(ctx, nil, nil, model, nil)
			})
		require.NoError(t, err, "chain answers on the final candidate")
		return res
	}

	apiShape := drive(t, &common.ProviderError{Status: 500, Body: ""})
	networkShape := drive(t, errors.New("dial tcp 127.0.0.1:9: connect: connection refused"))

	// Both shapes fail over at once on this dataset (a bare 500 and a
	// refused connection each classify as an immediate failover in the
	// raw chain — today's ClassifyError decisions, pinned exactly as the
	// FR-063 baseline). Equal decisions across an api-shaped and a
	// network-shaped failure is the pre-change state the flip axis must
	// preserve: once only the failure class differs, these stay equal.
	for name, res := range map[string]*FallbackResult{"api_500": apiShape, "network_refused": networkShape} {
		assert.Equal(t, "final-x", res.Model, "%s: the chain answers on the final candidate", name)
		assert.Equal(t, "final-x", res.Response.Content, "%s: the answer is the final candidate's", name)
		require.Len(t, res.Attempts, 1, "%s: the failed primary is abandoned at once (pre-change decision)", name)
		assert.Error(t, res.Attempts[0].Error, "%s: the primary's failure is recorded", name)
		assert.Equal(t, 0, res.Retries, "%s: no in-place retry on the answering candidate", name)
	}

	// The class-flip axis (FR-063 proper) needs the T-10 function:
	// probe for it and stop BLOCKED when absent, so the axis cannot be
	// silently counted as covered.
	probe := false
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(e.Name())
		require.NoError(t, err)
		if strings.Contains(string(src), "FailureClass") || strings.Contains(string(src), "ClassifyFailure") {
			probe = true
		}
	}
	if !probe {
		t.Fatalf("BLOCKED: FR-063's class-flip axis cannot be driven — the §14.1 failure-class function (T-10) does not exist yet. The characterization baseline above is pinned; the flip axis (same dataset, only failure_class flipped, outcomes equal incl. cancellation and partial output) is asserted here once the function lands")
	}
}

// classDatasetScripted answers on "final-x" and fails every other model
// with the given error.
type classDatasetScripted struct{ primaryErr error }

func (p *classDatasetScripted) Chat(_ context.Context, _ []Message, _ []ToolDefinition, model string, _ map[string]any) (*LLMResponse, error) {
	if model != "final-x" {
		return nil, p.primaryErr
	}
	return &LLMResponse{Content: "final-x", FinishReason: "stop"}, nil
}

func (p *classDatasetScripted) GetDefaultModel() string { return "primary-m" }
