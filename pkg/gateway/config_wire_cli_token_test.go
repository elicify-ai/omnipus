// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// config_wire_cli_token_test.go — FR-100 and the docs promise that stored
// hashes are never served: GET /api/v1/config carries no hash value anywhere,
// for the machine CLI entry (gateway.cli_token) and the per-user token set
// (gateway.users[].tokens[]) alike. The spec's read row is "The configuration
// read never shows sign-ins" (docs/internal/specs/signed-in-browsers-spec.md
// line 734): no `hash` key under any user, and no string matching a bcrypt
// hash anywhere in the response. The inspection is the checker F5 recursive
// walk (reused from browser_sessions_storage_test.go::laneCBcryptLeaks): a
// hash may nest at any depth, and an anchored whole-document match can never
// see one.
//
// The served machine entry is the harness fixture's own (laneCCliTokenID /
// laneCCliToken, a real bcrypt hash) — GET /config serves the typed fixture
// config, so the row needs no hand-written config.json entry.
//
// Expected on HEAD: the per-user half passes (rest_config.go::
// stripUserHashesForWire removes the stored hashes under gateway.users), and
// the whole-response walk FAILS at $.gateway.cli_token.hash —
// redactSensitiveFields matches no keyword in "hash" and
// wireExcludedConfigFields lists only top-level keys, so the nested machine
// entry crosses the wire with its stored hash.
package gateway

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGetConfig_NoHashInCLIEntryOrUserTokens(t *testing.T) {
	home := t.TempDir()
	cfg := laneCFixtureConfigWithBearer(home) // one stored bearer token with its hash

	laneCWriteConfig(t, home, cfg)
	srv := laneCStartGatewayOnDiskConfig(t, cfg, home)
	res := laneCBearerGet(t, srv, laneCFixtureBearerRaw(900), "/api/v1/config")
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusOK, "GET /config")
	served := laneCDecode(t, res)

	// Premise: the machine CLI entry is served at all — otherwise the walk
	// below would be vacuous. The row is pinned to the entry being present,
	// not to its absence.
	servedGw, ok := served["gateway"].(map[string]any)
	require.True(t, ok, "the gateway block is served")
	servedCLI, present := servedGw["cli_token"].(map[string]any)
	require.True(t, present,
		"premise: the machine CLI entry is served, so the walk below is not vacuous")
	require.Equal(t, laneCCliTokenID, servedCLI["id"],
		"premise: the served machine entry is the harness fixture's own")

	// Per-user half (FR-100): no stored hash under any user, including the
	// token set — the stripUserHashesForWire half of the read policy.
	servedUsers, _ := servedGw["users"].([]any)
	require.NotEmpty(t, servedUsers, "the fixture account is served")
	for _, u := range servedUsers {
		um, _ := u.(map[string]any)
		for _, banned := range []string{"sessions", "session_token_hash", "token_hash", "password_hash", "hash"} {
			_, present := um[banned]
			require.False(t, present,
				"FR-100: GET /config must not serve %q under any user; got %v", banned, um[banned])
		}
		if tokens, ok := um["tokens"].([]any); ok {
			for _, tok := range tokens {
				tm, _ := tok.(map[string]any)
				_, present := tm["hash"]
				require.False(t, present,
					"FR-100: GET /config must not serve the token set's stored hash; got %v", tm["hash"])
			}
		}
	}

	// Whole-response half (FR-100): the recursive walk must find no
	// bcrypt-shaped value anywhere in the response — the machine CLI entry's
	// stored hash included.
	found := laneCBcryptLeaks(served, "$")
	require.Empty(t, found,
		"FR-100: GET /config must serve no hash value anywhere (the docs promise, for the machine CLI entry and the per-user token set alike); found: %v", found)

	// Instrument control (test-side only): the exact served shape with a
	// stored hash at gateway.cli_token.hash must be caught by the very walk
	// above — a control-less scanner cannot tell "clean" from "blind".
	control := map[string]any{
		"gateway": map[string]any{
			"cli_token": map[string]any{"id": laneCCliTokenID, "hash": mustBcrypt(t, "laneC-cli-control-plain")},
		},
	}
	caught := laneCBcryptLeaks(control, "$")
	require.Contains(t, caught, "$.gateway.cli_token.hash",
		"the instrument control: a stored hash in the machine CLI entry must be caught at its path")
}
