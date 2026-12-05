// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

// qa-lead (Team B) test author, #2051 row 3 m6. Closes the mutation gap that
// let the Sonnet checker's M6 mutant of dropToolLoadingKeysFromUnknownFields
// (decode error swallowed, return nil) survive: no test made that decode fail
// (row3-check-sonnet-CHECK-REPORT.md, mutant M6).
//
// Oracle: "repo rule", not spec — there is no spec line for this behaviour.
// The repo rule "never swallow errors" (root CLAUDE.md, Reporting Results;
// silent-failure reviewer rules) implies exactly what is pinned here: when a
// case-variant tools section stored in cfg.UnknownFields cannot be decoded,
// the function returns an error, the error names the key, and nothing is
// dropped from cfg. Expected bytes are never read off the implementation:
// preserved entries are compared to copies captured before the call, and the
// control's stripped bytes follow from the documented strip contract
// (retired_tool_loading_keys.go; Chief Architect ruling 2026-12-03 A, spec
// lines 206/228 as cited there).
//
// Deferred to CHECK (test-integrity-audit, separate instance): mutation-kill
// proof — apply M6 (swallow the decode error) and confirm this test dies.

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDropToolLoadingKeys_InvalidCaseVariantSectionReturnsError(t *testing.T) {
	// A second, unrelated unknown field: a decode failure on one key must not
	// disturb it. "legacy_theme" is itself no known Config field, so the shape
	// matches what detectUnknownConfigFields would have stored.
	const otherKey = "legacy_theme"
	otherRaw := json.RawMessage(`{"accent":"#ff0000"}`)

	t.Run("title-case Tools section that cannot decode returns an error naming the key and keeps every entry", func(t *testing.T) {
		cfg := &Config{UnknownFields: map[string]json.RawMessage{
			"Tools":  json.RawMessage(`{bad`),
			otherKey: otherRaw,
		}}
		toolsBefore := append(json.RawMessage(nil), cfg.UnknownFields["Tools"]...)
		otherBefore := append(json.RawMessage(nil), cfg.UnknownFields[otherKey]...)

		err := dropToolLoadingKeysFromUnknownFields(cfg)

		require.Error(t, err, "an undecodable case-variant tools section must surface a decode error, never swallow it")
		require.Contains(t, err.Error(), `"Tools"`, "the decode error must name the offending top-level key")

		require.Len(t, cfg.UnknownFields, 2, "the failed decode must drop no entry from cfg.UnknownFields")
		require.True(t, bytes.Equal(toolsBefore, cfg.UnknownFields["Tools"]),
			"the undecodable Tools entry must stay byte-for-byte, got %q", cfg.UnknownFields["Tools"])
		require.True(t, bytes.Equal(otherBefore, cfg.UnknownFields[otherKey]),
			"an unrelated unknown field must stay byte-for-byte, got %q", cfg.UnknownFields[otherKey])
	})

	t.Run("lower-case tools section that cannot decode returns an error naming the key and keeps every entry", func(t *testing.T) {
		cfg := &Config{UnknownFields: map[string]json.RawMessage{
			"tools":  json.RawMessage(`{bad`),
			otherKey: otherRaw,
		}}
		toolsBefore := append(json.RawMessage(nil), cfg.UnknownFields["tools"]...)
		otherBefore := append(json.RawMessage(nil), cfg.UnknownFields[otherKey]...)

		err := dropToolLoadingKeysFromUnknownFields(cfg)

		require.Error(t, err, "an undecodable tools section must surface a decode error, never swallow it")
		require.Contains(t, err.Error(), `"tools"`, "the decode error must name the offending top-level key")

		require.Len(t, cfg.UnknownFields, 2, "the failed decode must drop no entry from cfg.UnknownFields")
		require.True(t, bytes.Equal(toolsBefore, cfg.UnknownFields["tools"]),
			"the undecodable tools entry must stay byte-for-byte, got %q", cfg.UnknownFields["tools"])
		require.True(t, bytes.Equal(otherBefore, cfg.UnknownFields[otherKey]),
			"an unrelated unknown field must stay byte-for-byte, got %q", cfg.UnknownFields[otherKey])
	})

	t.Run("control: a valid case-variant Tools section with a retired key strips without error", func(t *testing.T) {
		// Control so the harness can tell the decode-error path from the
		// success path. Expected bytes follow the documented strip contract:
		// manifest.compressed is retired, a manifest object left empty is
		// removed, the kept section is re-encoded.
		cfg := &Config{UnknownFields: map[string]json.RawMessage{
			"Tools": json.RawMessage(`{"manifest":{"compressed":true},"enabled":true}`),
		}}

		err := dropToolLoadingKeysFromUnknownFields(cfg)

		require.NoError(t, err, "a decodable Tools section must not error")
		require.Equal(t, json.RawMessage(`{"enabled":true}`), cfg.UnknownFields["Tools"],
			"the retired key must be dropped and the kept section re-encoded without it")
	})
}
