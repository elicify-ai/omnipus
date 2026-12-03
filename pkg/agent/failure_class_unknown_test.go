// failure_class_unknown_test.go — §7.4's failure_class omission rule
// (brief-14 addition, team-lead: the R2-F1 defect round).
//
// Oracle (frozen spec a97d2d388, notifications spec):
//   - §7.4 (LLMError.yaml row): "New optional `failure_class` enum
//     `network` · `api` (absent for non-provider codes and for `unknown`
//     class)." So an unclassified provider failure — one that
//     providers.ClassifyFailure maps to FailureClassUnknown — must carry NO
//     failure_class on the wire LLMError.
//   - Replay/persistence row + Persistence item 5: the replay payloads carry
//     the same failure_class, and the persisted transcript error entry
//     stores it — so the persisted entry omits it for the unknown class too
//     (the gateway replay already refuses to publish an empty class; the
//     entry is the source).
//   - §14.2 logging row: every dispatched failed attempt writes exactly one
//     WARN "provider attempt failed" with `failure_class` ∈ {network, api,
//     unknown} — the LOG keeps the unknown class; only the LLMError/persist
//     surfaces omit it.
//
// The unmatched failure is a real *common.ProviderError with no HTTP status
// (Status 0) and a message carrying no network or parse wording, so
// ClassifyFailure falls through to (unknown, unknown, true) — the exact
// class the defect leaked. The turn is driven through the real loop (the
// per-attempt harness shape), so the WARN, the emitted ErrorPayload and the
// persisted entry are all the real production artifacts.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// unmatchedProvider fails every call with a provider error no classifier
// recognizes: no HTTP status (the provider never answered with one) and a
// message with no network/DNS/TLS/reset/parse wording — ClassifyFailure's
// fall-through is (unknown, unknown, true). Unknown-class failures are not
// part of the #1280 retry plan (RetryCauseOf ""), so the turn ends on the
// first attempt and the fixture stays fast.
type unmatchedProvider struct{ calls int }

func (p *unmatchedProvider) Chat(_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.calls++
	// Bare boundary shape, Status 0 (no HTTP answer), body with no
	// network/DNS/TLS/reset/parse wording — ClassifyFailure's fall-through
	// is (unknown, unknown, true). Same seam as the sibling per-attempt
	// harness's scripted 502, minus the status that would classify api.
	return nil, &common.ProviderError{
		Body: `the provider failed in a way no classifier recognizes (0x51)`,
	}
}

func (p *unmatchedProvider) GetDefaultModel() string { return "primary-m" }

func TestUnclassifiedProviderFailure_CarriesNoFailureClassOnWireAndTranscript_S74(t *testing.T) {
	installConversationCatalog(t, nil, false, false)
	cfg := &config.Config{}
	cfg.Agents.Defaults.Home = t.TempDir()
	cfg.Agents.Defaults.DefaultModel.Model = "primary-m"
	prov := &unmatchedProvider{}
	al, store, _ := newContainmentLoop(t, cfg, prov)

	// Capture the turn's real error payload (what the hub forwards) and the
	// log stream (the §14.2 WARN).
	var wirePayload *ErrorPayload
	al.SetEventSyncTap(func(event Event) {
		if event.Kind != EventKindError {
			return
		}
		if p, ok := event.Payload.(ErrorPayload); ok && p.Stage == "llm" {
			wirePayload = &p
		}
	})
	logs := captureAgentLog(t)

	meta, err := store.NewSession(session.SessionTypeChat, "webchat", testDefaultAgentID)
	require.NoError(t, err)
	sid := meta.ID
	_, _, turnErr := al.processMessageAsPrimaryForTest(context.Background(), bus.InboundMessage{
		Channel: "webchat", ChatID: sid, Content: "hello",
		SessionID: sid, SessionKey: "agent:" + testDefaultAgentID + ":session:" + sid,
	})
	require.Error(t, turnErr, "fixture: the unmatched provider failure fails the turn")
	require.GreaterOrEqual(t, prov.calls, 1, "fixture: the provider was called")
	require.NotNil(t, wirePayload, "fixture: the turn emitted its llm-stage error payload")

	t.Run("wire LLMError omits failure_class for the unknown class", func(t *testing.T) {
		wire := WireLLMError(*wirePayload)
		require.Nil(t, wire.FailureClass,
			"§7.4: failure_class is absent for the unknown class — the unclassified failure must not put %q on the wire (it leaked as the R2-F1 defect)",
			"unknown")

		// Positive controls (spec §7.4's enum half): a classified failure
		// keeps the field with an enum value, and a non-provider payload
		// stays absent — the omission rule must not have become deletion.
		api := WireLLMError(ErrorPayload{
			Stage: "provider", Code: "provider_auth_failed",
			ProviderError: &ProviderError{Status: 401, Provider: "openrouter", Model: "primary-m"},
		})
		require.NotNil(t, api.FailureClass, "§7.4: a provider-answered failure keeps failure_class on the wire")
		require.Equal(t, "api", *api.FailureClass, "§7.4: the enum value for an HTTP-answered failure is api")
		none := WireLLMError(ErrorPayload{Stage: "provider", Code: "needs_provider"})
		require.Nil(t, none.FailureClass, "§7.4: a non-provider code carries no failure_class")
	})

	t.Run("persisted error entry omits failure_class for the unknown class", func(t *testing.T) {
		entries, err := store.ReadTranscript(sid)
		require.NoError(t, err)
		var entry *session.TranscriptEntry
		for i := range entries {
			e := entries[i]
			if e.Type == session.EntryTypeSystem && e.Status == "error" {
				entry = &entries[i]
				break
			}
		}
		require.NotNil(t, entry, "fixture: the turn persisted its error entry")
		require.NotEmpty(t, entry.ErrorCode, "fixture: the entry carries its verdict code")
		assert.Empty(t, entry.FailureClass,
			"§7.4 persistence: the transcript error entry stores failure_class only for the network|api enum — the unknown class leaks nowhere (R2-F1)")
	})

	t.Run("the transcript write engine persists no failure_class for an unmatched provider error", func(t *testing.T) {
		// The write ENGINE is where a forwarded ProviderError is
		// re-classified for persistence (ADR-051 §RD5 choke point): today its
		// TranslateLLMError stamps the unknown class into the entry. Real
		// engine, real store — the TestTranscript_KeepsAssembledSentence_C13
		// turnState shape.
		estore, err := session.NewUnifiedStore(t.TempDir() + "/sessions")
		require.NoError(t, err)
		t.Cleanup(func() { _ = estore.Close() })
		emeta, err := estore.NewSession(session.SessionTypeChat, "web", "main")
		require.NoError(t, err)
		ets := &turnState{
			turnID:              "turn-fc-engine",
			agentID:             "main",
			transcriptSessionID: emeta.ID,
			transcriptStore:     estore,
		}
		ets.writeErrorTranscript(EventKindError.String(), "provider",
			"the provider failed in a way no classifier recognizes (0x51)",
			"", &ProviderError{
				Status: 0,
				Body:   `the provider failed in a way no classifier recognizes (0x51)`,
				// providerErrorCause reads the wrapped call error — a Status-0
				// ProviderError with no Err never reaches the classifier.
				Err: errors.New("provider machinery gave up without a classifiable answer (0x51)"),
			})

		entries, err := estore.ReadTranscript(emeta.ID)
		require.NoError(t, err)
		var entry *session.TranscriptEntry
		for i := range entries {
			e := entries[i]
			if e.Type == session.EntryTypeSystem && e.Status == "error" {
				entry = &entries[i]
				break
			}
		}
		require.NotNil(t, entry, "fixture: the engine persisted the error entry")
		assert.Empty(t, entry.FailureClass,
			"§7.4 persistence: the engine must not stamp the unknown class into the persisted entry — got %q (R2-F1)", entry.FailureClass)
	})

	t.Run("the §14.2 per-attempt WARN still logs failure_class=unknown", func(t *testing.T) {
		captured := logs()
		var warnLines []string
		for _, line := range strings.Split(captured, "\n") {
			if strings.Contains(line, "provider attempt failed") {
				warnLines = append(warnLines, line)
			}
		}
		require.NotEmpty(t, warnLines,
			"§14.2: every failed dispatched attempt writes one WARN 'provider attempt failed' — log:\n%s", captured)
		found := false
		for _, line := range warnLines {
			// The file log writes JSON fields ("failure_class":"unknown"),
			// the console logfmt (failure_class=unknown) — accept either
			// encoding of the same field.
			if strings.Contains(line, `"failure_class":"unknown"`) || strings.Contains(line, "failure_class=unknown") {
				found = true
			}
		}
		assert.True(t, found,
			"§14.2: the WARN's enum keeps unknown (%s) — the log names the class even though the LLMError omits it — log:\n%s", warnLines, captured)
	})
}

// TestUnclassifiedProviderFailure_TranscriptRoundTripStaysClassFree_S74 —
// the §7.4 persistence row: the replay path reads the transcript entry back
// through its JSON form, so an entry whose class is omitted must not carry
// a failure_class key at all (an empty or literal-unknown key would reach
// the replay build).
func TestUnclassifiedProviderFailure_TranscriptRoundTripStaysClassFree_S74(t *testing.T) {
	entry := session.TranscriptEntry{
		Type: session.EntryTypeSystem, Status: "error",
		ErrorCode: "provider_error", FailureClass: "",
	}
	b, err := json.Marshal(entry)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "failure_class",
		"§7.4 persistence: an entry with no failure_class must not carry the key through the transcript JSON at all")
}
