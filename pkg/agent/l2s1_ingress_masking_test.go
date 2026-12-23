// l2s1_ingress_masking_test.go — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-1604-landing2-spec.md §3.1 (§15.1
// "masking at the point where the provider's answer comes in, and of the
// whole response before the message is picked out (D81)"); main spec §15.1
// M1–M6, §13.3, DS-SEC rows; D82 documented limit; FR-070; T-12, T-13, T-51;
// G8).
//
// The masker is landing 1's scrubDetailText — the spec extends it to every
// provider-derived surface and, decisive for the split-value rows, masks the
// WHOLE provider response before any selection (D81): a registered value the
// provider split across a line break must be caught whole, because both
// halves reach the masker together (M2). The stateless rows below drive the
// masker directly with the value registered through the M1/M2 seam; the
// real-path rows drive a real failing turn over a scripted provider edge and
// assert every surface the producers reach (live error event, persisted
// transcript, log, wire LLMError).
//
// RED rows on this base: the M2 splits (DS-SEC rows 8 and 15) — a registered
// value split across a line break reaches the masker as two halves and no
// whitespace-run matching exists yet, so a fragment stays visible; and the
// whole-response order (D81) is not implemented at the ingress (G8).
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
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// l2s1MaskingContractRows are the DS-SEC stateless rows (main spec §15.1):
// input, and the secret substring that must not survive (the surrounding text
// may — the row is about the secret). Row 13 (the D82 documented limit) and
// row 14 (the failure-path control) are asserted separately below.
func TestL2S1MaskingContract(t *testing.T) {
	// A registered credential value: no known prefix, 25 mixed characters
	// (also M6-shaped, so M1's registration is what catches it — pinning
	// that M6 alone would too is the row-11 run assert).
	registered := "Qw7zR4mKp9Xw2NbVc5TjH3dYq"
	restore := logger.SetSensitiveMaskValues([]string{registered})
	t.Cleanup(restore)

	rows := []struct{ name, input, secret, why string }{
		{"row1_sk-proj", "Incorrect API key provided: sk-proj-abcdEFGH1234", "sk-proj-abcdEFGH1234", "M4/M5"},
		{"row2_sk-or", "Incorrect API key provided: sk-or-v1-0123456789abcdef", "sk-or-v1-0123456789abcdef", "M4/M5"},
		{"row3_registered", "your key is " + registered + " please rotate", registered, "M1"},
		{"row4_bearer_jwt", "Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abc123", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abc123", "M3/M4"},
		{"row5_short_prefix", "key sk-ab rejected", "sk-ab", "M5 (prefix-anchored, short)"},
		{"row6_ellipsis", "Incorrect API key provided: sk-…wxyz", "sk-…wxyz", "M5"},
		{"row7_stars", "key sk-****abcd invalid", "sk-****abcd", "M5"},
		{"row9_api_key_json", `{"api_key":"AbC123xyz","model":"m"}`, "AbC123xyz", "M3"},
		{"row10_query", "https://api.example.invalid/v1/x?token=Zx81Lk2Pq9", "Zx81Lk2Pq9", "M3"},
		{"row11_hex32", "ref 9f8e7d6c5b4a39281706f5e4d3c2b1a0", "9f8e7d6c5b4a39281706f5e4d3c2b1a0", "M6"},
		{"row12_ghp", "token ghp_AbcdefGhijKlmnoPqrstUvwxYz0123456789", "ghp_AbcdefGhijKlmnoPqrstUvwxYz0123456789", "M5"},
	}
	for _, r := range rows {
		got := scrubDetailText(r.input)
		assert.NotContains(t, got, r.secret, "%s (%s): the secret must not survive", r.name, r.why)
	}
	assert.Contains(t, scrubDetailText("your key is "+registered+" please rotate"), "[redacted]",
		"M1: the registered value is replaced by [redacted]")

	// DS-SEC row 8 / DS-EXTRACT row 17 — the M2 RED: a registered value split
	// by a line break must be caught (M2 matches any whitespace run between
	// the value's characters, because the whole response is masked before any
	// selection — D81). No 4+-character fragment may survive, and [redacted]
	// must appear.
	splitValue := "AbC123xyz987Qwe"
	restore2 := logger.SetSensitiveMaskValues([]string{splitValue})
	t.Cleanup(restore2)
	got := scrubDetailText("upstream rejected key AbC123x\nyz987Qwe for this account")
	for i := 0; i+4 <= len(splitValue); i++ {
		assert.NotContains(t, got, splitValue[i:i+4],
			"M2 (DS-SEC 8/15, D81): no fragment of the split value may survive — fragment %q", splitValue[i:i+4])
	}
	assert.Contains(t, got, "[redacted]", "M2: the split value is replaced when the halves reach the masker together")

	// Row 13 — the documented limit (D82): output EQUALS input, pinned so any
	// change to the accepted limit is visible.
	short := "…a1b2c3"
	assert.Equal(t, short, scrubDetailText(short),
		"D82 documented limit: a short fragment with no known prefix is NOT masked — output equals input")

	// Row 14 — the failure-path control: the masker must never panic on
	// adversarial input; the no-quote disposition (text dropped) is the
	// downstream contract, not the masker's own.
	assert.NotPanics(t, func() { scrubDetailText("\x00\xff \r\n\x1b[") },
		"DS-SEC row 14 control: the masker survives adversarial input")
}

// l2s1SplitValue is DS-SEC row 15: registered, no known prefix, fewer than 24
// characters, split as "AbC123x" at the end of line 1 and "yz987Qwe" at the
// start of line 2.
const l2s1SplitValue = "AbC123xyz987Qwe"

// l2s1SplitValueProvider fails with the DS-EXTRACT row 17 text/plain body.
type l2s1SplitValueProvider struct{}

func (p *l2s1SplitValueProvider) Chat(_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	return nil, &common.ProviderError{
		Status: 502,
		Body:   "upstream rejected key AbC123x\nyz987Qwe for this account",
	}
}

func (p *l2s1SplitValueProvider) GetDefaultModel() string { return "primary-m" }

// l2s1AssertNoValueFragment asserts the DS-SEC row 15 outcome over one
// surface: no 4+-character fragment of the value, [redacted] present.
func l2s1AssertNoValueFragment(t *testing.T, surface, text string) {
	t.Helper()
	for i := 0; i+4 <= len(l2s1SplitValue); i++ {
		assert.NotContains(t, text, l2s1SplitValue[i:i+4],
			"D81 (DS-SEC 15): %s carries a fragment %q of the split registered value", surface, l2s1SplitValue[i:i+4])
	}
}

func TestL2S1SplitRegisteredValueMaskedThroughRealPath(t *testing.T) {
	installConversationCatalog(t, nil, false, false)
	cfg := &config.Config{}
	cfg.Agents.Defaults.Home = t.TempDir()
	cfg.Agents.Defaults.DefaultModel.Model = "primary-m"
	// M1: the value is registered the production way — on the config, as
	// boot does for stored credential values. Every republish (construction,
	// config swap, agent-env binding) publishes the config's own registered
	// list, so the value stays in the set.
	cfg.RegisterSensitiveValues([]string{l2s1SplitValue})
	al, store, _ := newContainmentLoop(t, cfg, &l2s1SplitValueProvider{})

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

	// Surface 1: the live error event the turn emitted — the payload the SPA
	// renders. The row-17 body reached the capture on this real failure, so
	// its JSON must carry no fragment and must carry the masked replacement.
	require.NotEmpty(t, errorEventJSONs, "instrument check: the turn emitted an error event")
	for _, raw := range errorEventJSONs {
		l2s1AssertNoValueFragment(t, "live error event", raw)
	}
	assert.Contains(t, strings.Join(errorEventJSONs, "\n"), "[redacted]",
		"D81: the masked body reaches the live error surface as [redacted]")

	// Surface 2: the whole persisted transcript (the replay surface). The
	// fragment window applies unconditionally; the [redacted]-appears assert
	// activates once §7.4 persists the provider's words.
	entries, err := store.ReadTranscript(meta.ID)
	require.NoError(t, err)
	require.NotEmpty(t, entries, "the turn persisted its transcript")
	persisted, err := json.Marshal(entries)
	require.NoError(t, err)
	l2s1AssertNoValueFragment(t, "persisted transcript", string(persisted))

	// Surface 3: the log line (the operator surface).
	l2s1AssertNoValueFragment(t, "log", logs())

	// Surface 4: the wire LLMError builder on this body — the Detail the wire
	// main line and technical-details surfaces render.
	wire := WireLLMError(ErrorPayload{ProviderError: &ProviderError{
		Status: 502, Body: "upstream rejected key AbC123x\nyz987Qwe for this account",
	}})
	wireJSON, err := json.Marshal(wire)
	require.NoError(t, err)
	l2s1AssertNoValueFragment(t, "wire LLMError", string(wireJSON))
	assert.Contains(t, string(wireJSON), "[redacted]",
		"D81: the wire Detail carries [redacted], not the halves")
}
