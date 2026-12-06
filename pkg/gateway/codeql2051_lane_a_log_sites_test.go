//go:build goolm && stdjson

package gateway

// #2051 lane A log-site rows (spec sections 2 and 3). Every row's oracle is the spec's
// per-site behaviour: the captured record keeps today's message and keys, and
// no attribute value contains a raw "\n" or "\r". The faults are injected at
// the existing fileutil write seams with error text chosen by the test — the
// same values a real config-write or credential-write failure could carry —
// never by touching production code.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/stretchr/testify/require"
)

// codeQL2051Fault builds the injected failure every row drives through the
// real write seam. It carries a credential-reference-shaped name and both raw
// line-break characters, so the pre-fix sites log them raw and the fixed
// sites must escape them.
func codeQL2051Fault() error {
	return errors.New("codeql2051 write fault: ref cfg.Voice.ElevenLabsAPIKeyRef=ELEVENLABS_KEY_2051\nsecond\rgoes here")
}

func codeQL2051SortedKeys(attrs map[string]string) []string {
	keys := make([]string, 0, len(attrs))
	for key := range attrs {
		keys = append(keys, key)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

// codeQL2051RequireEscapedRecord asserts the spec's per-site oracle on the one
// record named by message: exact key set and no raw "\n"/"\r" anywhere in the
// record.
func codeQL2051RequireEscapedRecord(t *testing.T, logs *redactionLogCapture, message string, keys []string) redactionLogRecord {
	t.Helper()
	record := codeQL1618SingleRecord(t, logs, message)
	require.Equal(t, keys, codeQL2051SortedKeys(record.attrs),
		"%s: the site must keep today's message and keys", message)
	require.NotContains(t, record.message, "\n")
	require.NotContains(t, record.message, "\r")
	for key, value := range record.attrs {
		require.NotContains(t, key, "\n")
		require.NotContains(t, key, "\r")
		require.NotContains(t, value, "\n",
			"%s: attribute %q must not carry a raw line break", message, key)
		require.NotContains(t, value, "\r",
			"%s: attribute %q must not carry a raw carriage return", message, key)
	}
	return record
}

// TestCodeQL2051_PermissionWriteLogCarriesReasonNotError is the lane A row for
// the permission-settings writer: its failure log replaces
// "error", err with "reason", configWriteFailureKind(err) — the fixed phrase,
// never any part of the cause text, never a credential reference name, never
// a raw line break; message and the 500 response stay unchanged.
func TestCodeQL2051_PermissionWriteLogCarriesReasonNotError(t *testing.T) {
	api, configPath := codeQL2051LoopAPI(t)
	hook := cpWatch(t, configPath, filepath.Join(api.homePath, "credentials.json"))
	hook.FailNextConfigWrite(codeQL2051Fault(), nil)

	logs := captureRedactionSlog(t)
	response := httptest.NewRecorder()
	api.HandlePermissionSettings(response, codeQL2051WithUser(httptest.NewRequest(http.MethodPatch,
		"/api/v1/security/permissions", strings.NewReader(`{"skill_trust":"deny"}`))))

	require.Equal(t, http.StatusInternalServerError, response.Code,
		"the refusal and 500 responses after the log line stay unchanged")
	require.Contains(t, response.Body.String(), permNotSaved,
		"the 500 body text stays unchanged")

	record := codeQL2051RequireEscapedRecord(t, logs, "rest: write permission settings", []string{"reason"})
	require.Equal(t, "config write failed (cause text not logged: it can name a credential reference)",
		record.attrs["reason"],
		"spec: the reason field carries configWriteFailureKind's fixed phrase for a plain write error")
	require.NotContains(t, record.attrs["reason"], "ELEVENLABS_KEY_2051",
		"spec: no part of the cause text may appear in the record")
	swept := logs.text()
	require.NotContains(t, swept, "ELEVENLABS_KEY_2051",
		"spec: the credential reference name must appear nowhere in anything logged")
	require.NotContains(t, swept, "codeql2051 write fault",
		"spec: no part of the cause text may appear in anything logged")
	require.NotContains(t, swept, "\n", "spec: no raw line break may appear in anything logged")
	require.NotContains(t, swept, "\r", "spec: no raw carriage return may appear in anything logged")
}

// TestCodeQL2051_AddMCPServerStoreEnvCredentialLogEscaped is lane A row
// spec (rest_mcp.go addMCPServer, "store env credential"): a failing
// credential-store write logs server, env_key and the escaped error.
func TestCodeQL2051_AddMCPServerStoreEnvCredentialLogEscaped(t *testing.T) {
	api, configPath := codeQL2051LoopAPI(t)
	hook := cpWatch(t, configPath, filepath.Join(api.homePath, "credentials.json"))
	hook.FailCredentialWrites(func(int, bool) error { return codeQL2051Fault() })

	logs := captureRedactionSlog(t)
	body := strings.NewReader(`{"name":"srv-2051","transport":"stdio","command":"npx","env":{"FIXTURE_VAR_2051":"fixture-value"}}`)
	response := httptest.NewRecorder()
	api.addMCPServer(response, httptest.NewRequest(http.MethodPost, "/api/v1/mcp-servers", body))

	require.Equal(t, http.StatusInternalServerError, response.Code,
		"the store-env-credential failure branch keeps its response")
	codeQL2051RequireEscapedRecord(t, logs, "rest: add mcp server: store env credential",
		[]string{"env_key", "error", "server"})
	require.NotContains(t, logs.text(), "\n", "no raw line break anywhere in the capture")
	require.NotContains(t, logs.text(), "\r", "no raw carriage return anywhere in the capture")
}

// TestCodeQL2051_AddMCPServerConfigSaveLogEscaped is lane A row spec
// (rest_mcp.go addMCPServer, "rest: add mcp server"): a failing config write
// logs the escaped error with today's message and keys.
func TestCodeQL2051_AddMCPServerConfigSaveLogEscaped(t *testing.T) {
	api, configPath := codeQL2051LoopAPI(t)
	hook := cpWatch(t, configPath, filepath.Join(api.homePath, "credentials.json"))
	hook.FailNextConfigWrite(codeQL2051Fault(), nil)

	logs := captureRedactionSlog(t)
	body := strings.NewReader(`{"name":"srv-2051","transport":"stdio","command":"npx"}`)
	response := httptest.NewRecorder()
	api.addMCPServer(response, httptest.NewRequest(http.MethodPost, "/api/v1/mcp-servers", body))

	codeQL2051RequireEscapedRecord(t, logs, "rest: add mcp server", []string{"error"})
	require.NotContains(t, logs.text(), "\n")
	require.NotContains(t, logs.text(), "\r")
}

// TestCodeQL2051_AddMCPServerReconcileFailedLogEscaped is lane A row spec
// (rest_mcp.go addMCPServer, "live reconcile failed"): cancellation after the
// config commit makes the real reconcile return its request-context error.
// An ordinary command-start failure is recorded per server and does NOT make
// ReconcileMCP itself return an error. This guard row pins message and keys;
// it does not claim an arbitrary-text escaping RED proof.
func TestCodeQL2051_AddMCPServerReconcileFailedLogEscaped(t *testing.T) {
	api, configPath := codeQL2051LoopAPI(t)
	ctx := codeQL2051CancelAfterConfigWrite(t, configPath)

	logs := captureRedactionSlog(t)
	body := strings.NewReader(`{"name":"srv-2051-reconcile","transport":"stdio","command":"/nonexistent-binary-2051"}`)
	response := httptest.NewRecorder()
	api.addMCPServer(response, httptest.NewRequest(http.MethodPost, "/api/v1/mcp-servers", body).WithContext(ctx))
	require.ErrorIs(t, ctx.Err(), context.Canceled, "fixture: request canceled after its real config write")

	record := codeQL2051RequireEscapedRecord(t, logs, "rest: add mcp server: live reconcile failed",
		[]string{"error", "server"})
	require.Equal(t, "srv-2051-reconcile", record.attrs["server"],
		"the diagnostic content must survive the escaping")
}

// TestCodeQL2051_DeleteMCPServerLogEscaped is lane A row spec (rest_mcp.go
// deleteMCPServer): a failing config write during a delete logs id and the
// escaped error.
func TestCodeQL2051_DeleteMCPServerLogEscaped(t *testing.T) {
	api, configPath := codeQL2051LoopAPIWithMCPServer(t, "srv-del-2051", "npx")
	hook := cpWatch(t, configPath, filepath.Join(api.homePath, "credentials.json"))
	hook.FailNextConfigWrite(codeQL2051Fault(), nil)

	logs := captureRedactionSlog(t)
	response := httptest.NewRecorder()
	api.deleteMCPServer(response, httptest.NewRequest(http.MethodDelete,
		"/api/v1/mcp-servers/srv-del-2051", nil), "srv-del-2051")

	codeQL2051RequireEscapedRecord(t, logs, "rest: delete mcp server", []string{"error", "id"})
	require.NotContains(t, logs.text(), "\n")
	require.NotContains(t, logs.text(), "\r")
}

// TestCodeQL2051_PatchMCPServerReconcileFailedLogEscaped is lane A row spec
// (rest_mcp.go patchMCPServer, "live reconcile failed").
func TestCodeQL2051_PatchMCPServerReconcileFailedLogEscaped(t *testing.T) {
	api, configPath := codeQL2051LoopAPIWithMCPServer(t, "srv-patch-2051", "npx")
	ctx := codeQL2051CancelAfterConfigWrite(t, configPath)

	logs := captureRedactionSlog(t)
	body := strings.NewReader(`{"command":"/nonexistent-binary-2051"}`)
	response := httptest.NewRecorder()
	api.patchMCPServer(response, httptest.NewRequest(http.MethodPatch,
		"/api/v1/mcp-servers/srv-patch-2051", body).WithContext(ctx), "srv-patch-2051")
	require.ErrorIs(t, ctx.Err(), context.Canceled, "fixture: request canceled after its real config write")

	codeQL2051RequireEscapedRecord(t, logs, "rest: patch mcp server: live reconcile failed",
		[]string{"error", "server"})
}

// TestCodeQL2051_ConfigSavedButErrorFollowedLogEscaped is lane A row spec
// (rest_config.go commitConfigUpdate, "rest: config.json was saved, but an
// error followed the save"): an error after the rename logs path and the
// escaped error, and the write stands.
func TestCodeQL2051_ConfigSavedButErrorFollowedLogEscaped(t *testing.T) {
	api, configPath := codeQL2051LoopAPI(t)
	fired := cpFailAfterRename(t, configPath, codeQL2051Fault())

	logs := captureRedactionSlog(t)
	body := strings.NewReader(`{"gateway":{"log_level":"debug"}}`)
	response := httptest.NewRecorder()
	api.updateConfig(response, codeQL2051WithUser(httptest.NewRequest(http.MethodPut,
		"/api/v1/config", body)))

	require.True(t, fired.Load(), "fixture: the after-rename fault must fire")
	codeQL2051RequireEscapedRecord(t, logs, "rest: config.json was saved, but an error followed the save",
		[]string{"error", "path"})
	require.NotContains(t, logs.text(), "\n")
	require.NotContains(t, logs.text(), "\r")
}

// TestCodeQL2051_SaveConfigLogEscaped is lane A row spec (rest_config.go, the
// PUT /api/v1/config writer): a failing config write logs the escaped error.
func TestCodeQL2051_SaveConfigLogEscaped(t *testing.T) {
	api, configPath := codeQL2051LoopAPI(t)
	hook := cpWatch(t, configPath, filepath.Join(api.homePath, "credentials.json"))
	hook.FailNextConfigWrite(codeQL2051Fault(), nil)

	logs := captureRedactionSlog(t)
	body := strings.NewReader(`{"gateway":{"log_level":"debug"}}`)
	response := httptest.NewRecorder()
	api.updateConfig(response, codeQL2051WithUser(httptest.NewRequest(http.MethodPut,
		"/api/v1/config", body)))

	codeQL2051RequireEscapedRecord(t, logs, "rest: save config", []string{"error"})
	require.NotContains(t, logs.text(), "\n")
	require.NotContains(t, logs.text(), "\r")
}

// TestCodeQL2051_TokenRotationSaveLogEscaped is lane A row spec
// (rest_config.go rotateGatewayToken): a failing config write logs the
// escaped error.
func TestCodeQL2051_TokenRotationSaveLogEscaped(t *testing.T) {
	api, configPath := codeQL2051LoopAPI(t)
	hook := cpWatch(t, configPath, filepath.Join(api.homePath, "credentials.json"))
	hook.FailNextConfigWrite(codeQL2051Fault(), nil)

	logs := captureRedactionSlog(t)
	response := httptest.NewRecorder()
	api.rotateGatewayToken(response, codeQL2051WithUser(httptest.NewRequest(http.MethodPost,
		"/api/v1/config/gateway/rotate-token", nil)))

	codeQL2051RequireEscapedRecord(t, logs, "rest: save config for token rotation", []string{"error"})
	require.NotContains(t, logs.text(), "\n")
	require.NotContains(t, logs.text(), "\r")
}

// codeQL2051CancelAfterConfigWrite injects a request cancellation at the
// existing atomic-write edge, after the actual config rename has succeeded.
func codeQL2051CancelAfterConfigWrite(t *testing.T, configPath string) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	restore := fileutil.SetAfterRenameFaultForTest(func(path string) error {
		if filepath.Clean(path) == filepath.Clean(configPath) {
			cancel()
		}
		return nil
	})
	t.Cleanup(restore)
	return ctx
}

// codeQL2051LoopAPIWithMCPServer is the loop fixture with one MCP server
// seeded into config.json (tools.mcp.servers), for the delete and patch rows.
func codeQL2051LoopAPIWithMCPServer(t *testing.T, name, command string) (*restAPI, string) {
	t.Helper()
	api, configPath := codeQL2051LoopAPI(t)
	raw, err := os.ReadFile(configPath)
	require.NoError(t, err)
	seed := `{"version":1,"tools":{"mcp":{"servers":{"` + name + `":{"enabled":true,"command":"` + command + `"}}}}}`
	merged := codeQL2051MergeConfigJSON(t, raw, seed)
	require.NoError(t, os.WriteFile(configPath, merged, 0o600))
	return api, configPath
}

// codeQL2051MergeConfigJSON merges the seeded tools.mcp.servers entry into the
// fixture config bytes with encoding/json round-trips.
func codeQL2051MergeConfigJSON(t *testing.T, raw []byte, seed string) []byte {
	t.Helper()
	var base map[string]any
	require.NoError(t, json.Unmarshal(raw, &base), "fixture: parse the fixture config")
	var seeded map[string]any
	require.NoError(t, json.Unmarshal([]byte(seed), &seeded), "fixture: parse the seed")
	toolsMap, _ := base["tools"].(map[string]any)
	if toolsMap == nil {
		toolsMap = map[string]any{}
		base["tools"] = toolsMap
	}
	mcp, _ := toolsMap["mcp"].(map[string]any)
	if mcp == nil {
		mcp = map[string]any{}
		toolsMap["mcp"] = mcp
	}
	servers, _ := mcp["servers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
		mcp["servers"] = servers
	}
	seedTools, ok := seeded["tools"].(map[string]any)
	require.True(t, ok, "fixture: seed.tools must be a JSON object")
	seedMCP, ok := seedTools["mcp"].(map[string]any)
	require.True(t, ok, "fixture: seed.tools.mcp must be a JSON object")
	seedServers, ok := seedMCP["servers"].(map[string]any)
	require.True(t, ok, "fixture: seed.tools.mcp.servers must be a JSON object")
	for name, entry := range seedServers {
		servers[name] = entry
	}
	out, err := json.Marshal(base)
	require.NoError(t, err)
	return out
}
