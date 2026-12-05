//go:build goolm && stdjson

package gateway

// Read-back helpers shared by kept tests of the Skills & Tools redesign (#1963).
//
// They used to be defined inside test files that went away with the built
// start-up upgrade path (founder decision Q39 A, 2026-11-30, the greenfield
// rule: no install has an old-shape file any more, so nothing converts it).
// The bodies are unchanged and so are the names; only the file moved, so the
// kept callers read as before:
//
//	uwLogFile, uwPermissions        the log file of a home, GET /security/permissions
//	uwReadCredentials               a read-back of stored credential values
//	uwEnvCredName, uwHeaderCredName the credential names the REST writers of an
//	                                MCP server use (config_commit_point_mcp_red_test.go)
//	storedGlobalSkillPolicy         one global per-skill value stored in config.json
//	                                (with waitingReadJSON and waitingChild, which it needs)
//
// Nothing here computes an expected product value; each helper only reads.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/credentials"

	"github.com/stretchr/testify/require"
)

const (
	// The credential names the REST writers of an MCP server use for it.
	uwEnvCredName    = "mcp_" + nsServer + "_API_KEY"
	uwHeaderCredName = "mcp_" + nsServer + "_header_Authorization"
)

func uwLogFile(home string) string { return filepath.Join(home, "logs", "gateway.log") }

// uwPermissions reads GET /security/permissions through the real handler.
func uwPermissions(t *testing.T, api *restAPI) gen.PermissionSettings {
	t.Helper()
	w := nsGet(api)
	require.Equal(t, http.StatusOK, w.Code, "GET /security/permissions: %s", w.Body.String())
	var got gen.PermissionSettings
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got), "body %s", w.Body.String())
	return got
}

// uwReadCredentials reads credential values from the store. Store.Get decrypts
// from credentials.json on every call (the store keeps only its key in memory),
// so a read-back sees what is on disk, not a cached copy.
func uwReadCredentials(t *testing.T, store *credentials.Store, names ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, name := range names {
		value, err := store.Get(name)
		require.NoError(t, err, "read-back: credential %s", name)
		out[name] = value
	}
	return out
}

func waitingReadJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "read %s", path)
	var object map[string]any
	require.NoError(t, json.Unmarshal(raw, &object), "parse %s", path)
	return object
}

func waitingChild(t *testing.T, parent map[string]any, key string) map[string]any {
	t.Helper()
	child, ok := parent[key].(map[string]any)
	require.True(t, ok, "%s must be an object, got %#v", key, parent[key])
	return child
}

// storedGlobalSkillPolicy reads the global per-skill value stored in config.json
// at sandbox.skill_policies[key], and whether the key is stored at all.
func storedGlobalSkillPolicy(t *testing.T, configPath, key string) (string, bool) {
	t.Helper()
	sandbox := waitingChild(t, waitingReadJSON(t, configPath), "sandbox")
	policies, _ := sandbox["skill_policies"].(map[string]any)
	value, ok := policies[key].(string)
	return value, ok
}
