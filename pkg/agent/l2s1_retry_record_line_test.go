// l2s1_retry_record_line_test.go — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-1604-landing2-spec.md §3.1, FR-L2-4;
// main spec §11.2 new "network/API retry outcome record" carrier row, §11.3
// own-turn rule (R2-MAJ-010), §11.4 item 1; S-52, S-130; FR-033, FR-036).
//
// On THIS turn's own successful attempt after at least one failed one, the
// turn's execution appends one SystemLine record — line_type resolved,
// min_level verbose — "Connection to {provider} restored after {n} retries
// ({seconds} s)." with the turn's own retry count and waiting time, persisted
// so a reload replays it. The producer is
// pkg/agent/provider_status.go::noteProviderRecovered (FR-L2-4), which today
// publishes only the recovered status note and writes no chat line — and the
// incident tracker must never write chat lines either.
//
// The provider edge is scripted at the network boundary (the only stub); the
// loop, stores and catalog are real; the observable outcome is pinned on the
// transcript, not a function. {seconds} is the turn's measured wait —
// asserted as a positive whole second (the retry floor), never invented;
// {n} is pinned by the script.
//
// RED on this base: the retry succeeds on release, but no system_line entry
// is appended — the transcript subtype does not exist yet (§7.5).
package agent

import (
	"context"
	"encoding/json"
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

// l2s1RecordEndpoint scripts the provider edge at the network boundary: the
// first call answers 502 with Retry-After 1 (provider-side, retryable in
// place), then the real chat-completions shape — or fails always, for the
// S-130 and R2-MAJ-010 control rows.
type l2s1RecordEndpoint struct{ alwaysFail bool }

func (e *l2s1RecordEndpoint) handler() http.HandlerFunc {
	calls := 0
	return func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		if e.alwaysFail || calls == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":{"message":"bad gateway"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"answered by primary-m"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`))
	}
}

// l2s1RecordFallbackStub is the loop constructor's required provider; the
// provider row above routes every candidate, so reaching it is a loud fixture
// failure, not a silent substitute.
type l2s1RecordFallbackStub struct{}

func (l2s1RecordFallbackStub) Chat(_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	return nil, errors.New("l2s1RecordFallbackStub reached — the provider row was supposed to route the candidate")
}

func (l2s1RecordFallbackStub) GetDefaultModel() string { return "primary-m" }

func l2s1RecordLoop(t *testing.T, alwaysFail bool) (*AgentLoop, *session.UnifiedStore) {
	t.Helper()
	installConversationCatalog(t, nil, false, false)
	cfg := &config.Config{}
	cfg.Agents.Defaults.Home = t.TempDir()
	cfg.Agents.Defaults.DefaultModel.Model = "primary-m"
	// The provider edge is scripted at the network boundary; the model needs
	// its provider ROW so §11.3's {provider} slot resolves to the display
	// name, and the row's APIBase points at the scripted endpoint. The
	// context-window override satisfies the pre-turn context gate for the
	// explicitly-named model.
	endpoint := &l2s1RecordEndpoint{alwaysFail: alwaysFail}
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
	al, store, _ := newContainmentLoop(t, cfg, l2s1RecordFallbackStub{})
	return al, store
}

func l2s1RecordTurn(t *testing.T, al *AgentLoop, store *session.UnifiedStore) (string, error) {
	t.Helper()
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", testDefaultAgentID)
	require.NoError(t, err)
	sid := meta.ID
	_, _, turnErr := al.processMessageAsPrimaryForTest(context.Background(), bus.InboundMessage{
		Channel: "webchat", ChatID: sid, Content: "hello",
		SessionID: sid, SessionKey: "agent:" + testDefaultAgentID + ":session:" + sid,
	})
	return sid, turnErr
}

func l2s1RecordEntries(t *testing.T, store *session.UnifiedStore, sid string) []session.TranscriptEntry {
	t.Helper()
	entries, err := store.ReadTranscript(sid)
	require.NoError(t, err)
	var lines []session.TranscriptEntry
	for _, e := range entries {
		if e.Type == session.EntryTypeSystem && e.SystemSubtype == "system_line" {
			lines = append(lines, e)
		}
	}
	return lines
}

func TestL2S1RetryOutcome_AppendsTheResolvedRecordLine(t *testing.T) {
	al, store := l2s1RecordLoop(t, false)
	sid, turnErr := l2s1RecordTurn(t, al, store)
	require.NoError(t, turnErr, "fixture: the turn completes after the scripted 502")

	lines := l2s1RecordEntries(t, store, sid)
	require.Len(t, lines, 1,
		"§11.3/FR-L2-4: the turn's own recovery appends exactly one record line — today noteProviderRecovered publishes only the recovered status note and the turn loop appends none")

	raw, err := json.Marshal(lines[0])
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"line_type":"resolved"`, "§11.2: the record line is resolved")
	assert.Contains(t, string(raw), `"min_level":"verbose"`,
		"§11.2/R-SL-5/FR-L2-4: the record line is verbose — at Normal no connection line remains")
	assert.Regexp(t, `Connection to OpenRouter restored after 1 retries \([1-9][0-9]* s\)`, string(raw),
		"§11.3: the record sentence carries the turn's own retry count (1, from the script) and its measured wait in whole seconds")
	assert.NotContains(t, string(raw), `"replaces_line_id"`, "the record is its own line, not a rewrite of the retry warning")
}

func TestL2S1RetryOutcome_ExhaustedAttemptsGetsNoRecordLine(t *testing.T) {
	al, store := l2s1RecordLoop(t, true)
	sid, turnErr := l2s1RecordTurn(t, al, store)
	require.Error(t, turnErr, "§11.3: a turn that runs out of attempts ends in its final error")
	lines := l2s1RecordEntries(t, store, sid)
	assert.Empty(t, lines,
		"S-130/§11.3: a turn that runs out of attempts gets its final error and NO record line — control, green today and at GREEN")

	entries, err := store.ReadTranscript(sid)
	require.NoError(t, err)
	var errorEntry bool
	for _, e := range entries {
		if e.Type == session.EntryTypeSystem && e.Status == "error" {
			errorEntry = true
		}
	}
	assert.True(t, errorEntry, "control: the exhausted turn still records its terminal error entry (instrument check)")
}

func TestL2S1RetryOutcome_AnotherChatsRecoveryRecordsNothingHere(t *testing.T) {
	// R2-MAJ-010: only the turn that waited resolves its line. Chat A's
	// provider keeps failing; a provider-wide recovery must never record a
	// line in A's chat — A's transcript stays clean.
	al, store := l2s1RecordLoop(t, true)
	sidA, turnErrA := l2s1RecordTurn(t, al, store)
	require.Error(t, turnErrA, "fixture: chat A's turn fails finally")
	assert.Empty(t, l2s1RecordEntries(t, store, sidA),
		"A's turn failed finally — no record line (R2-MAJ-010 baseline)")

	for _, l := range l2s1RecordEntries(t, store, sidA) {
		assert.False(t, strings.Contains(l.Content, "restored"),
			"R2-MAJ-010/FR-L2-4: another chat's recovery never records this chat's line")
	}
}
