// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// RED test for #2051 named-9 row 3's companion condition (CA addendum 5 Dec,
// decisions/2026-12-03-ca-1963-retired-keys.md at coordination b5e0de9):
// "GET /config does not serve the section while the file still holds it."
//
// Oracles, none taken from the code:
//   - CA addendum 5 Dec (b5e0de9): dropping the retired section from the
//     IN-MEMORY config at load fits ruling A and founder Q39 A, on the
//     condition that the start path never writes that in-memory config back
//     to config.json (otherwise the drop becomes a removal at start).
//   - CA 2026-12-02 §1 (decisions/2026-12-02-ca-1963-retired-keys-and-skills-
//     field.md), kept at its 21:15Z note: a config.json holding
//     tools.manifest.compressed LOADS and GET /config OMITS it; if GET
//     returns it, the drop happens at load, in memory.
//   - Spec line 230 (the sentence the CA cited as line 505), founder Q39 A:
//     a stored retired key "has no effect and is not removed by any start";
//     no load warning exists.
//
// So every subtest arms BOTH halves: it goes red if GET /config serves the
// section (the in-memory drop must cover the file's spelling), and red if
// config.json changed byte for byte across the start or the GET (the drop
// must never become a file removal). Table-driven over the four spellings an
// old install may hold: "tools", "Tools", "TOOLS", and "tools"+"TOOLS"
// together. The harness shape is the one
// TestUpdateConfig_OldInstanceHoldingRetiredKey_RoundTrips already uses (the
// real load, then the real API over it); the expectations here are the
// addendum's, not that test's.
func TestGetConfig_RetiredToolLoadingSectionNotServed_FileUntouched(t *testing.T) {
	manifestSection := `{"manifest":{"compressed":false}}`
	cases := []struct {
		name      string
		spelling  string
		toolsSeed string
	}{
		{"lower-case tools", "tools", `"tools":` + manifestSection},
		{"Tools case variant", "Tools", `"Tools":` + manifestSection},
		{"TOOLS case variant", "TOOLS", `"TOOLS":` + manifestSection},
		{"tools and TOOLS both", "tools", `"tools":` + manifestSection + `,"TOOLS":` + manifestSection},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			path := filepath.Join(tmpDir, "config.json")
			minimal := `{"version":1,"agents":{"defaults":{},"list":[]},"providers":[],` +
				tc.toolsSeed + `}`
			before := []byte(minimal)
			require.NoError(t, os.WriteFile(path, before, 0o600))

			// The start: the gateway's load of this file — the same load the
			// binary's boot performs on config.json.
			loaded, loadErr := config.LoadConfig(path)
			require.NoError(t, loadErr, "the old instance's file must load: %s", tc.name)

			// Half 2, bracket 1: the start itself must not remove the section
			// from the file. CA 2d29d4e: the oracle is the retired keys, not
			// the whole file — the starting levels the self-heal persists are
			// existing behaviour outside #2051.
			afterLoad, readErr := os.ReadFile(path)
			require.NoError(t, readErr)
			requireRetiredSectionHeld(t, afterLoad, tc.spelling,
				"after the start")

			// The API serves that loaded config, with its home at the same dir.
			msgBus := bus.NewMessageBus()
			t.Cleanup(msgBus.Close)
			al := mustAgentLoop(t, loaded, msgBus, &restMockProvider{})
			t.Cleanup(al.Close)
			api := &restAPI{agentLoop: al, homePath: tmpDir}

			// Half 1: GET /config must not serve the section — no "manifest"
			// anywhere in the body (the served config carries no legitimate
			// manifest field: the only manifest the wire can name is the
			// retired section the file held).
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodGet, "/api/v1/config", nil)
			api.HandleConfig(w, r)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			body := w.Body.String()
			require.NotContains(t, body, "manifest",
				"GET /config must not serve the retired tools.manifest.compressed section while config.json still holds it (CA addendum 5 Dec, b5e0de9; CA 2026-12-02 §1 with its 21:15Z note: the section is dropped on load, in memory, in every spelling the file uses) — spelling under test: %s; body: %s",
				tc.name, rtlShort(body))

			// Half 2, bracket 2: the file STILL holds the retired keys after
			// the start AND the GET (CA 2d29d4e).
			afterGet, readErr := os.ReadFile(path)
			require.NoError(t, readErr)
			requireRetiredSectionHeld(t, afterGet, tc.spelling,
				"after the start and the GET")
		})
	}
}

// requireRetiredSectionHeld is the file half per CA 2d29d4e: the retired keys
// must still be present with their exact original value — it goes red if the
// section or key is lost, or if the stored value changes, at either bracket.
func requireRetiredSectionHeld(t *testing.T, raw []byte, spelling, when string) {
	t.Helper()
	var doc map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &doc), "%s: config.json must stay parseable JSON", when)
	sectionRaw, ok := doc[spelling]
	require.True(t, ok, "%s: config.json must still hold the retired section under %q — founder Q39 A (spec line 228/230: a stored one is not removed by any start) per CA 2d29d4e; the in-memory drop must never become a file removal", when, spelling)
	var section map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(sectionRaw, &section), "%s: the %q section must stay a JSON object", when, spelling)
	manifestRaw, ok := section["manifest"]
	require.True(t, ok, "%s: the %q section must still hold its manifest key — CA 2d29d4e", when, spelling)
	var manifest map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(manifestRaw, &manifest), "%s: the %q manifest must stay a JSON object", when, spelling)
	compressedRaw, ok := manifest["compressed"]
	require.True(t, ok, "%s: tools.%s.manifest.compressed must still be present — CA 2d29d4e: present with its exact original value", when, spelling)
	require.Equal(t, "false", string(compressedRaw), "%s: tools.%s.manifest.compressed must keep its exact original value false — CA 2d29d4e", when, spelling)
}
