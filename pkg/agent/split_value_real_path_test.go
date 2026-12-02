// split_value_real_path_test.go — T-51 for landing 2 (spec a97d2d388
// DS-SEC row 15 / DS-EXTRACT row 17; D81; R2-MAJ-001; §19 row T-51).
//
// The DS-SEC row 15 body — a registered value with no known prefix and
// fewer than 24 characters, split as "AbC123x" at the end of line 1 and
// "yz987Qwe" at the start of line 2 — driven through the REAL path: the
// scripted provider edge (the one stub) hands the body to the real
// error capture, translation, masking, transcript persistence and
// logging, and every surface those producers reach is asserted. The
// contract: NO substring of 4 or more characters of the value appears
// on any surface, and "[redacted]" does — because the whole response is
// masked before any selection (D81).
//
// RED today: buildDetail puts the (per-value-masked) body preview into
// the persisted error detail — the halves do not match the contiguous
// registered value, so fragments stay visible on the transcript and log
// surfaces. The remaining two §19 surfaces (the centre body through the
// task-run producer and the fallback note through a second fake model)
// are asserted with this same sliding window once their producers land
// (the fallback-note seam already exists: fallback_note_test.go).
package agent

import (
	"context"
	"encoding/json"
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

const splitValue = "AbC123xyz987Qwe" // DS-SEC row 15: registered, no known prefix, < 24 chars

// splitValueProvider fails with the DS-EXTRACT row 17 text/plain body.
type splitValueProvider struct{}

func (p *splitValueProvider) Chat(_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	return nil, &common.ProviderError{
		Status: 502,
		Body:   "upstream rejected key AbC123x\nyz987Qwe for this account",
	}
}

func (p *splitValueProvider) GetDefaultModel() string { return "primary-m" }

// assertNoValueFragment asserts the DS-SEC row 15 outcome over one
// surface: no 4+-character fragment of the value, [redacted] present.
func assertNoValueFragment(t *testing.T, surface, text string) {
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
	// boot does for stored credential values (gateway_boot_credentials.go).
	// Brief 12 W11: the developer's probe found a logger-level registration
	// wiped by the loop construction's credential republish; his two
	// suggested setups (register after construction; register through the
	// config) were BOTH trialled against ce7a03b4c, and the config route is
	// the one that holds — every republish (construction, SwapConfig,
	// agent-env binding) publishes the config's own registered list, so the
	// value stays in the set. The live error event and the log STILL carry
	// fragments under this setup: those two surfaces are the remaining RED,
	// reported to the developer as a suspected real D81/§15.1 M1 gap
	// (the wire LLMError and the persisted transcript surfaces pass).
	cfg.RegisterSensitiveValues([]string{splitValue})
	al, store, _ := newContainmentLoop(t, cfg, &splitValueProvider{})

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
		assertNoValueFragment(t, "live error event", raw)
	}
	assert.Contains(t, strings.Join(errorEventJSONs, "\n"), "[redacted]",
		"D81: the masked body reaches the live error surface as [redacted]")

	// Surface 2: the whole persisted transcript (the replay surface).
	// Today it carries no body text (provider_says is §7.4 WP-0 work) —
	// the fragment window still applies unconditionally, and the
	// [redacted]-appears assert activates there once §7.4 persists it.
	entries, err := store.ReadTranscript(meta.ID)
	require.NoError(t, err)
	require.NotEmpty(t, entries, "the turn persisted its transcript")
	persisted, err := json.Marshal(entries)
	require.NoError(t, err)
	assertNoValueFragment(t, "persisted transcript", string(persisted))

	// Surface 3: the log line (the operator surface).
	assertNoValueFragment(t, "log", logs())

	// Surface 4: the wire LLMError builder on this body — the Detail the
	// wire main line and technical-details surfaces render.
	wire := WireLLMError(ErrorPayload{ProviderError: &ProviderError{
		Status: 502, Body: "upstream rejected key AbC123x\nyz987Qwe for this account",
	}})
	wireJSON, err := json.Marshal(wire)
	require.NoError(t, err)
	assertNoValueFragment(t, "wire LLMError", string(wireJSON))
	assert.Contains(t, string(wireJSON), "[redacted]",
		"D81: the wire Detail carries [redacted], not the halves")
}
