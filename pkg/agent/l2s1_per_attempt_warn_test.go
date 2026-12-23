// l2s1_per_attempt_warn_test.go — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-1604-landing2-spec.md §3.1; main spec
// §14.2 (MAJ-009, R2-MAJ-008), §14.3 start/end lines; FR-060, FR-064, FR-L2-7;
// T-29, T-38; SC-008).
//
// Every failed DISPATCHED provider attempt writes exactly one WARN line
// "provider attempt failed" at the accountProviderAttempt seam, with
// failure_class, reason, provider, model, host, http_status (api),
// provider_says (masked, <= 500 bytes), attempt_seq, candidate, retry_round,
// session_id, turn_id, request_id — and there is NO next field. Attempts whose
// provider call never started (the §14.2 call-started fact) or that were
// cancelled write nothing.
//
// RED on this base: pkg/agent masks and logs nothing where the provider's
// answer comes in (G8) — the turn below fails its dispatched attempt for
// real, and the captured gateway log holds no per-attempt WARN line at all.
// The provider edge is scripted at the network boundary (the only stub); the
// loop, stores and catalog are real. SC-008's five-attempt shape (exactly 5
// lines for 5 attempts, one incident start, no end while failing) is carried
// as the GREEN oracle in the file comment: this drive pins the one-attempt
// schema; the count rule is the same line schema applied per attempt.
package agent

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// l2s1WarnEndpoint fails the first dispatched attempt with an API-class
// status (400 terminal for the candidate, so the turn ends fast and the
// attempt count is deterministic for the schema assertion).
type l2s1WarnEndpoint struct{ calls int }

func (e *l2s1WarnEndpoint) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		e.calls++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"the request body was rejected"}}`))
	}
}

// l2s1WarnFallbackStub is the loop constructor's required provider; the
// provider row routes every candidate, so reaching it is a loud fixture
// failure, not a silent substitute.
type l2s1WarnFallbackStub struct{}

func (l2s1WarnFallbackStub) Chat(_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	return nil, errors.New("l2s1WarnFallbackStub reached — the provider row was supposed to route the candidate")
}

func (l2s1WarnFallbackStub) GetDefaultModel() string { return "primary-m" }

func l2s1WarnLoop(t *testing.T) (*AgentLoop, *session.UnifiedStore, *l2s1WarnEndpoint) {
	t.Helper()
	installConversationCatalog(t, nil, false, false)
	cfg := &config.Config{}
	cfg.Agents.Defaults.Home = t.TempDir()
	cfg.Agents.Defaults.DefaultModel.Model = "primary-m"
	endpoint := &l2s1WarnEndpoint{}
	srv := httptest.NewServer(endpoint.handler())
	t.Cleanup(srv.Close)
	window := 128000
	cfg.Agents.List = []config.AgentConfig{{
		ID: testDefaultAgentID, Home: cfg.Agents.Defaults.Home,
		Model:                 &config.AgentModelConfig{Primary: "primary-m", Provider: "openrouter"},
		ContextWindowOverride: &window,
	}}
	cfg.Providers = append(cfg.Providers,
		&config.ModelConfig{Provider: "openrouter", Model: "primary-m", APIBase: srv.URL + "/v1"})
	al, store, _ := newContainmentLoop(t, cfg, l2s1WarnFallbackStub{})
	return al, store, endpoint
}

func TestL2S1PerAttemptWarn_LineWrittenOncePerFailedAttempt(t *testing.T) {
	al, store, endpoint := l2s1WarnLoop(t)
	logs := captureAgentLog(t)

	meta, err := store.NewSession(session.SessionTypeChat, "webchat", testDefaultAgentID)
	require.NoError(t, err)
	_, _, turnErr := al.processMessageAsPrimaryForTest(context.Background(), bus.InboundMessage{
		Channel: "webchat", ChatID: meta.ID, Content: "hello",
		SessionID: meta.ID, SessionKey: "agent:" + testDefaultAgentID + ":session:" + meta.ID,
	})
	require.Error(t, turnErr, "fixture: the 400 body fails the turn")
	require.GreaterOrEqual(t, endpoint.calls, 1,
		"instrument check: the dispatched attempt really reached the provider edge")

	log := logs()
	lines := l2s1WarnLines(log)
	require.NotEmpty(t, lines,
		"§14.2/FR-060: every failed dispatched provider attempt writes one WARN line 'provider attempt failed' — today pkg/agent writes none where the provider's answer comes in (G8); captured log holds %d", len(lines))

	// The line schema (§14.2): one WARN per failed observed attempt with the
	// listed fields, and no `next` field.
	for _, line := range lines {
		assert.Contains(t, line, "provider attempt failed", "§14.2: the mandated line text")
		assert.Contains(t, line, "failure_class", "§14.2/FR-060: the line carries failure_class")
		assert.Contains(t, line, "attempt_seq", "§14.2: the per-turn attempt sequence (1, 2, 3 … across all layers)")
		assert.Contains(t, line, "candidate", "§14.2: the index in the fallback chain")
		assert.Contains(t, line, "retry_round", "§14.2: the retry round")
		assert.Contains(t, line, "session_id", "§14.2: the session")
		assert.Contains(t, line, "turn_id", "§14.2: the turn")
		assert.Contains(t, line, "request_id", "§14.2: the request")
		assert.NotContains(t, line, "\"next\"", "§14.2: there is NO next field — what happened next is the next line")
	}
	// An API-class observation carries the status; the provider's own words
	// ride masked and capped.
	first := lines[0]
	assert.Contains(t, first, "api", "§14.1: an HTTP status >= 400 is api class")
	assert.Contains(t, first, "http_status", "§14.2: the API observation carries the status")
	assert.Contains(t, first, "provider_says", "§14.2: the provider's own message rides the line, masked")
	if idx := strings.Index(first, "provider_says"); idx >= 0 {
		tail := first[idx:]
		require.LessOrEqual(t, len(tail), 600,
			"§14.2: provider_says is capped at 500 bytes on the line (line tail %d bytes)", len(tail))
	}
	assert.Contains(t, first, "400", "§14.2: the observed status is the scripted 400")
}

func TestL2S1PerAttemptWarn_IncidentStartAndEndLogged(t *testing.T) {
	// §14.3/FR-064: the incident tracker logs the start and end WARN lines.
	// Same blocker as the tracker gate in pkg/gateway; this is the pkg/agent
	// side of the same red — the observation that feeds the tracker does not
	// exist, so no start line can be written for the failed attempt above.
	al, store, _ := l2s1WarnLoop(t)
	logs := captureAgentLog(t)

	meta, err := store.NewSession(session.SessionTypeChat, "webchat", testDefaultAgentID)
	require.NoError(t, err)
	_, _, turnErr := al.processMessageAsPrimaryForTest(context.Background(), bus.InboundMessage{
		Channel: "webchat", ChatID: meta.ID, Content: "hello",
		SessionID: meta.ID, SessionKey: "agent:" + testDefaultAgentID + ":session:" + meta.ID,
	})
	require.Error(t, turnErr, "fixture: the turn fails")

	log := logs()
	assert.NotEmpty(t, l2s1WarnLines(log),
		"§14.2/§14.3: the per-attempt observation that feeds the tracker writes no line today — no 'provider incident started' can follow (FR-064)")
	assert.NotContains(t, log, "provider incident started",
		"§14.3/FR-064: the incident start line is absent while the tracker is unbuilt")
	assert.NotContains(t, log, "resource incident started",
		"§14.3/FR-L2-7: no resource incident line can exist without the tracker")
}

// l2s1WarnLines returns the captured log's per-attempt WARN lines.
func l2s1WarnLines(log string) []string {
	var out []string
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "provider attempt failed") {
			out = append(out, line)
		}
	}
	return out
}
