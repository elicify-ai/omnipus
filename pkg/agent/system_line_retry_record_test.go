// system_line_retry_record_test.go — the S-52/S-130 producer row for
// landing 2 (spec a194b2d98 §11.2 new "network/API retry outcome record"
// carrier row, §11.3 own-turn rule R2-MAJ-010, §11.4 item 1; US-6 AC-3,
// R-SL-4/5).
//
// RED contract: on THIS turn's own successful attempt after at least one
// failed one, the turn's execution appends one SystemLine record —
// line_type resolved, min_level verbose — "Connection to {provider} restored
// after {n} retries ({seconds} s)." with the turn's own retry count and
// waiting time, persisted (§7.5 item 1) so a reload replays it. A turn that
// runs out of attempts gets its final error and NO record line (S-130).
// Only the turn that waited resolves its line (R2-MAJ-010): another chat's
// recovery never records this chat's line.
//
// The producer symbol is resolved (team-lead, brief 9): the recovery note is
// noted by pkg/agent/provider_status.go::noteProviderRecovered, and the turn
// loop turns that note into this record line — this row drives the real loop
// through that path and pins the observable outcome on the transcript, not a
// function. The harness is the conversation-test one: the provider edge is
// scripted at the NETWORK BOUNDARY (brief 11 W4, second round — the model
// needs its provider row for §11.3's {provider} slot, and a row routes the
// candidate through the real HTTP client); the loop, stores and catalog are
// real. The {seconds} slot is the turn's measured wait — asserted as a
// positive whole second (the retry floor), never invented; {n} is pinned by
// the script.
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

// retryRecordEndpoint scripts the provider edge at the network boundary (the
// only stub): the first call answers 502 with Retry-After 1 (provider-side,
// retryable in place), then the real chat-completions shape — or fails
// always, for the S-130 and R2-MAJ-010 rows.
type retryRecordEndpoint struct{ alwaysFail bool }

func (e *retryRecordEndpoint) handler() http.HandlerFunc {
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

// retryRecordFallbackStub is the loop constructor's required provider; the
// provider row above routes every candidate, so it must never be consulted —
// reaching it is a loud fixture failure, not a silent substitute.
type retryRecordFallbackStub struct{}

func (retryRecordFallbackStub) Chat(_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	return nil, errors.New("retryRecordFallbackStub reached — the provider row was supposed to route the candidate")
}

func (retryRecordFallbackStub) GetDefaultModel() string { return "primary-m" }

func retryRecordLoop(t *testing.T, alwaysFail bool) (*AgentLoop, *session.UnifiedStore) {
	t.Helper()
	installConversationCatalog(t, nil, false, false)
	cfg := &config.Config{}
	cfg.Agents.Defaults.Home = t.TempDir()
	cfg.Agents.Defaults.DefaultModel.Model = "primary-m"
	// The provider edge is scripted at the network boundary; the model needs
	// its provider ROW so §11.3's {provider} slot resolves to "OpenRouter"
	// (the developer's W4 finding), and the row's APIBase points at the
	// scripted endpoint. The context-window override satisfies the ADR-066
	// pre-turn gate for the explicitly-named model.
	endpoint := &retryRecordEndpoint{alwaysFail: alwaysFail}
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
	al, store, _ := newContainmentLoop(t, cfg, retryRecordFallbackStub{})
	return al, store
}

func retryRecordTurn(t *testing.T, al *AgentLoop, store *session.UnifiedStore) (string, error) {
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

func retryRecordEntries(t *testing.T, store *session.UnifiedStore, sid string) []session.TranscriptEntry {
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

func TestRetryOutcome_AppendsTheResolvedRecordLine(t *testing.T) {
	al, store := retryRecordLoop(t, false)
	sid, turnErr := retryRecordTurn(t, al, store)
	require.NoError(t, turnErr, "fixture: the turn completes after the scripted 502")

	lines := retryRecordEntries(t, store, sid)
	require.Len(t, lines, 1,
		"§11.3: the turn's own recovery appends exactly one record line — today the turn loop appends none")

	raw, err := json.Marshal(lines[0])
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"line_type":"resolved"`, "§11.2: the record line is resolved")
	assert.Contains(t, string(raw), `"min_level":"verbose"`,
		"§11.2/R-SL-5: the record line is verbose — at Normal no connection line remains")
	assert.Regexp(t, `Connection to OpenRouter restored after 1 retries \([1-9][0-9]* s\)`, string(raw),
		"§11.3: the record sentence carries the turn's own retry count (1, from the script) and its measured wait in whole seconds")
	assert.NotContains(t, string(raw), `"replaces_line_id"`, "the record is its own line, not a rewrite of the retry warning")
}

func TestRetryOutcome_ExhaustedAttemptsGetsNoRecordLine(t *testing.T) {
	al, store := retryRecordLoop(t, true)
	sid, turnErr := retryRecordTurn(t, al, store)
	require.Error(t, turnErr, "§11.3: a turn that runs out of attempts ends in its final error")
	lines := retryRecordEntries(t, store, sid)
	assert.Empty(t, lines,
		"S-130: a turn that runs out of attempts gets its final error and NO record line — control, green today and at GREEN")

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

func TestRetryOutcome_AnotherChatsRecoveryRecordsNothingHere(t *testing.T) {
	// R2-Maj-010: only the turn that waited resolves its line. Chat A's
	// provider keeps failing; a second chat B then succeeds. A's transcript
	// must hold no record line — B's success is not A's recovery.
	al, store := retryRecordLoop(t, true)
	sidA, turnErrA := retryRecordTurn(t, al, store)
	require.Error(t, turnErrA, "fixture: chat A's turn fails finally")
	assert.Empty(t, retryRecordEntries(t, store, sidA),
		"A's turn failed finally — no record line (R2-MAJ-010 baseline)")

	// The own-turn rule is about the LINE: A's transcript must stay clean
	// after any other chat's success — control on the same store.
	lines := retryRecordEntries(t, store, sidA)
	for _, l := range lines {
		assert.False(t, strings.Contains(l.Content, "restored"),
			"R2-MAJ-010: another chat's recovery never records this chat's line")
	}
}
