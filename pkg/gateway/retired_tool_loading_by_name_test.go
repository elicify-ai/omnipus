// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// C-22 row 3 by name. Chief Architect ruling 2026-12-02 (decisions/
// 2026-12-02-ca-1963-retired-keys-and-skills-field.md §1), superseding the
// earlier by-value-only ruling N83 for the three retired tool-loading keys:
// once the fields left pkg/config there is no stored value to compare, so a
// body that NAMES a retired key is refused by name whatever its value —
// including the key's own old stored value (spec line 505). A body that only
// drops a stored retired value without naming it is accepted.
func TestUpdateConfig_RetiredToolLoadingKeys_ByNameOnly(t *testing.T) {
	seed := func(t *testing.T, api *restAPI, tools map[string]any) {
		t.Helper()
		path := filepath.Join(api.homePath, "config.json")
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		var stored map[string]any
		require.NoError(t, json.Unmarshal(raw, &stored))
		stored["tools"] = tools
		out, err := json.Marshal(stored)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, out, 0o600))
	}
	storedTools := map[string]any{
		"manifest": map[string]any{"compressed": false, "preview_all_lazy": true},
		"mcp": map[string]any{"servers": map[string]any{
			"github": map[string]any{"enabled": false, "command": "gh-mcp", "deferred": true},
		}},
	}

	t.Run("dropping stored retired values without naming them is accepted", func(t *testing.T) {
		api := newTestRestAPIWithHome(t)
		seed(t, api, storedTools)
		w := rtlPut(api, `{"tools":{"manifest":{},"mcp":{"servers":{"github":{"enabled":false,"command":"gh-mcp"}}}}}`)
		require.Equal(t, http.StatusOK, w.Code, rtlShort(w.Body.String()))

		stored := readConfigOnDisk(t, api)
		tools, ok := stored["tools"].(map[string]any)
		require.True(t, ok, "stored tools must remain an object")
		if rawManifest, present := tools["manifest"]; present {
			manifest, isObject := rawManifest.(map[string]any)
			require.True(t, isObject, "stored manifest, if present, must be an object")
			require.NotContains(t, manifest, "compressed")
			require.NotContains(t, manifest, "preview_all_lazy")
		}
		mcp, ok := tools["mcp"].(map[string]any)
		require.True(t, ok, "stored MCP settings must remain an object")
		servers, ok := mcp["servers"].(map[string]any)
		require.True(t, ok, "stored MCP servers must remain an object")
		github, ok := servers["github"].(map[string]any)
		require.True(t, ok, "the save must keep the configured github server")
		require.Equal(t, false, github["enabled"])
		require.Equal(t, "gh-mcp", github["command"])
		require.NotContains(t, github, "deferred")
	})

	t.Run("a round trip that names the stored values unchanged is refused by name", func(t *testing.T) {
		// Re-aimed per the 2026-12-02 ruling: the old stored value is not an
		// exemption — naming the key is the refusal trigger (spec line 505),
		// even when everything else in the body is wanted.
		api := newTestRestAPIWithHome(t)
		seed(t, api, storedTools)
		before := readConfigOnDisk(t, api)
		msg := rtlRefusalMessage(t, rtlPut(api, `{"tools":{"manifest":{"compressed":false,"preview_all_lazy":true},`+
			`"mcp":{"servers":{"github":{"enabled":false,"command":"gh-mcp","deferred":true}}},`+
			`"read_file":{"max_read_file_size":4096}}}`), "round trip naming the stored values")
		require.Equal(t, rtlRefusalText, msg)
		require.Equal(t, before, readConfigOnDisk(t, api), "a refused round trip stores nothing")
	})

	for _, tc := range []struct{ name, body string }{
		{"naming compressed with another value", `{"tools":{"manifest":{"compressed":true}}}`},
		{"naming preview_all_lazy with another value, case-folded", `{"Tools":{"MANIFEST":{"Preview_All_Lazy":false}}}`},
		{"naming a stored server's deferred with another value",
			`{"tools":{"mcp":{"servers":{"github":{"enabled":false,"command":"gh-mcp","deferred":false}}}}}`},
	} {
		t.Run(tc.name+" is refused and stores nothing", func(t *testing.T) {
			api := newTestRestAPIWithHome(t)
			seed(t, api, storedTools)
			before := readConfigOnDisk(t, api)
			msg := rtlRefusalMessage(t, rtlPut(api, tc.body), tc.name)
			require.Equal(t, rtlRefusalText, msg)
			require.Equal(t, before, readConfigOnDisk(t, api))
		})
	}
}
