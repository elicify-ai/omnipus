// split_value_real_path_test.go — T-51 for the notifications #1604 second
// half (spec docs/internal/specs/notifications-1604-landing2-spec.md §3.1
// test T-51, traceability row "Masking"; main spec DS-SEC row 15 /
// DS-EXTRACT row 17; D81; §19.1 T-51).
//
// The DS-SEC row 15 body — a registered value with no known prefix and
// fewer than 24 characters, split as "AbC123x" at the end of line 1 and
// "yz987Qwe" at the start of line 2 — driven through the REAL path: a fake
// provider HTTP server (the one stub) returns the text/plain body, and the
// real provider client, error capture, translation, masking, transcript
// persistence and logging run unchanged. Every surface those producers reach
// is asserted. The contract: NO substring of 4 or more characters of the
// value appears on any surface, and "[redacted]" does — because the whole
// response is masked before any selection (D81).
//
// RED on the pre-step-1 tree: the masking at the point where the provider's
// answer comes in does not exist (main spec §4 G8), so fragments of the
// value stay visible, and the backup-model note does not quote the first
// model at all. The sixth surface, the centre entry of a failing task run, is
// pkg/gateway::TestRegisteredSplitLine_MaskedThroughRealProducer_Row15.
package agent

import (
	"context"
	"encoding/json"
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

const splitValue = "AbC123xyz987Qwe" // DS-SEC row 15: registered, no known prefix, < 24 chars

// splitValueClient is the real provider client against a fake server: the
// model "backup-m" answers, every other model fails with the DS-EXTRACT row
// 17 text/plain body.
func splitValueClient(t *testing.T) providers.LLMProvider {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("SETUP: decode provider request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if request.Model == "backup-m" {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"backup answer\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("upstream rejected key AbC123x\nyz987Qwe for this account"))
	}))
	t.Cleanup(server.Close)
	provider, err := providers.NewHTTPProviderWithMaxTokensFieldAndRequestTimeout("k", server.URL, "", "", 0, nil)
	require.NoError(t, err, "SETUP: real provider client")
	return &issue1664StreamingChatProvider{HTTPProvider: provider}
}

// assertNoSplitValueFragment asserts the DS-SEC row 15 outcome over one
// surface: no 4+-character fragment of the value, [redacted] present.
func assertNoSplitValueFragment(t *testing.T, surface, text string) {
	t.Helper()
	for i := 0; i+4 <= len(splitValue); i++ {
		assert.NotContains(t, text, splitValue[i:i+4],
			"D81 (DS-SEC 15): %s carries a fragment %q of the split registered value", surface, splitValue[i:i+4])
	}
}

func TestSplitRegisteredValueMaskedThroughRealPath(t *testing.T) {
	installConversationCatalog(t, nil, false, false)
	cfg := &config.Config{}
	cfg.Agents.Defaults.Home = t.TempDir()
	cfg.Agents.Defaults.DefaultModel.Model = "primary-m"
	// M1: the value is registered the production way — on the config, as
	// boot does for stored credential values. Every republish
	// (construction, SwapConfig, agent-env binding) publishes the config's
	// own registered list, so a logger-level registration alone would be
	// wiped; the config route holds.
	cfg.RegisterSensitiveValues([]string{splitValue})
	al, store, _ := newContainmentLoop(t, cfg, splitValueClient(t))

	var errorEventJSONs []string
	al.SetEventSyncTap(func(event Event) {
		if event.Kind == EventKindError {
			raw, err := json.Marshal(event.Payload)
			if err == nil {
				errorEventJSONs = append(errorEventJSONs, string(raw))
			}
		}
	})

	logs := captureAgentLog(t)
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", testDefaultAgentID)
	require.NoError(t, err)
	_, _, turnErr := al.processMessageAsPrimaryForTest(context.Background(), bus.InboundMessage{
		Channel: "webchat", ChatID: meta.ID, Content: "hello",
		SessionID: meta.ID, SessionKey: "agent:" + testDefaultAgentID + ":session:" + meta.ID,
	})
	require.Error(t, turnErr, "the row-17 body fails the turn")

	// Surface 1: the live error event the turn emitted — the payload the
	// SPA renders. The row-17 body reached the capture on this real
	// failure, so its JSON must carry no fragment and must carry the
	// masked replacement.
	require.NotEmpty(t, errorEventJSONs, "instrument check: the turn emitted an error event")
	for _, raw := range errorEventJSONs {
		assertNoSplitValueFragment(t, "live error event", raw)
	}
	assert.Contains(t, strings.Join(errorEventJSONs, "\n"), "[redacted]",
		"D81: the masked body reaches the live error surface as [redacted]")

	// Surface 2: the whole persisted transcript (the replay surface).
	// Before §7.4 lands, provider_says is not persisted — the fragment
	// window still applies unconditionally, and the [redacted]-appears
	// assert activates there once §7.4 persists it.
	entries, err := store.ReadTranscript(meta.ID)
	require.NoError(t, err)
	require.NotEmpty(t, entries, "the turn persisted its transcript")
	persisted, err := json.Marshal(entries)
	require.NoError(t, err)
	assertNoSplitValueFragment(t, "persisted transcript", string(persisted))

	// Surface 3: the log line (the operator surface).
	assertNoSplitValueFragment(t, "log", logs())

	// Surface 4: the wire LLMError builder on this body — the Detail the
	// wire main line and technical-details surfaces render.
	wire := WireLLMError(ErrorPayload{ProviderError: &ProviderError{
		Status: 502, Body: "upstream rejected key AbC123x\nyz987Qwe for this account",
	}})
	wireJSON, err := json.Marshal(wire)
	require.NoError(t, err)
	assertNoSplitValueFragment(t, "wire LLMError", string(wireJSON))
	assert.Contains(t, string(wireJSON), "[redacted]",
		"D81: the wire Detail carries [redacted], not the halves")
}

// T-51, backup-note surface: the same body on a first model that a second
// model answers for. The saved note quotes the first model, masked, and the
// live note carries no fragment either (main spec §11.4 item 5, DS-SEC row 15).
func TestSplitRegisteredValueMaskedInFallbackNote(t *testing.T) {
	provider := splitValueClient(t)
	al, inst, store, sid := newTruncationTestHarness(t, provider, 4, 0)
	al.GetConfig().RegisterSensitiveValues([]string{splitValue})
	t.Cleanup(func() { al.GetConfig().RegisterSensitiveValues(nil) })
	inst.Model = "primary-m"
	inst.Candidates = []providers.FallbackCandidate{{Provider: "p", Model: "primary-m"}, {Provider: "p", Model: "backup-m"}}
	inst.StoreProviderPool(map[string]providers.LLMProvider{"p": provider})

	var liveNotes []string
	al.SetEventSyncTap(func(event Event) {
		if event.Kind == EventKindProviderFallback {
			if raw, err := json.Marshal(event.Payload); err == nil {
				liveNotes = append(liveNotes, string(raw))
			}
		}
	})

	answer, err := al.ProcessScheduled(context.Background(), inst.ID, sid, "hello", "webchat", sid)
	require.NoError(t, err, "SETUP: the backup model answers")
	require.Equal(t, "backup answer", answer)

	notes := fbNoteEntries(t, store, sid)
	require.Len(t, notes, 1, "instrument check: the reply the backup model answered saved its note")
	saved, err := json.Marshal(notes[0])
	require.NoError(t, err)
	assertNoSplitValueFragment(t, "saved backup note", string(saved))
	assert.Contains(t, notes[0].Content, "[redacted]",
		"§11.4: the note quotes the first model's words, masked (D81)")
	require.NotEmpty(t, liveNotes, "instrument check: the live note event was emitted")
	for _, raw := range liveNotes {
		assertNoSplitValueFragment(t, "live backup note", raw)
	}
}
