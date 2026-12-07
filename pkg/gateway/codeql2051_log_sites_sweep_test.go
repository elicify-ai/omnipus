//go:build goolm && stdjson

package gateway

// #2051 section 2 log-line rows owned by the developer (backend-lead) —
// per-site tests for the sites a real drive can reach at the existing test
// seams. Oracle per row (spec section 2): the captured record keeps today's
// message and keys, and no attribute value contains a raw "\n" or "\r".
// Rows this suite does NOT drive are listed in the test author's report with
// the seam each one needs (none of them is silently omitted here).

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"golang.org/x/crypto/bcrypt"

	"github.com/stretchr/testify/require"
)

// codeQL2051FailConfigWrites arms a rule-based fault on one path through the
// ONE fileutil write seam: every write of that path fails with the injected
// error, however many times the flow writes it.
func codeQL2051FailConfigWrites(t *testing.T, path string) {
	t.Helper()
	restore := fileutil.SetWriteFaultForTest(func(p string, _ []byte) error {
		if filepath.Clean(p) == filepath.Clean(path) {
			return codeQL2051Fault()
		}
		return nil
	})
	t.Cleanup(restore)
}

func codeQL2051RequireNoRawBreaks(t *testing.T, logs *redactionLogCapture) {
	t.Helper()
	require.NotContains(t, logs.text(), "\n", "no raw line break anywhere in the capture")
	require.NotContains(t, logs.text(), "\r", "no raw carriage return anywhere in the capture")
}

// TestCodeQL2051_AuditLogSaveLogEscaped is row spec (rest_audit_log.go:74).
func TestCodeQL2051_AuditLogSaveLogEscaped(t *testing.T) {
	api, configPath := codeQL2051LoopAPI(t)
	codeQL2051FailConfigWrites(t, configPath)

	logs := captureRedactionSlog(t)
	response := httptest.NewRecorder()
	api.HandleSandboxAuditLog(response, codeQL2051WithUser(httptest.NewRequest(http.MethodPut,
		"/api/v1/security/audit-log", strings.NewReader(`{"enabled":true}`))))

	codeQL2051RequireEscapedRecord(t, logs, "rest: update sandbox audit_log", []string{"error"})
	codeQL2051RequireNoRawBreaks(t, logs)
}

// TestCodeQL2051_SessionScopeSaveLogEscaped is row spec (rest_session_scope.go:99).
func TestCodeQL2051_SessionScopeSaveLogEscaped(t *testing.T) {
	api, configPath := codeQL2051LoopAPI(t)
	codeQL2051FailConfigWrites(t, configPath)

	logs := captureRedactionSlog(t)
	response := httptest.NewRecorder()
	api.putSessionScope(response, codeQL2051WithUser(httptest.NewRequest(http.MethodPut,
		"/api/v1/security/session-scope", strings.NewReader(`{"dm_scope":"per-channel-peer"}`))))

	codeQL2051RequireEscapedRecord(t, logs, "rest: update session dm_scope", []string{"error"})
	codeQL2051RequireNoRawBreaks(t, logs)
}

// TestCodeQL2051_MemorySettingsSaveLogEscaped is row spec
// (rest_memory_settings.go:181).
func TestCodeQL2051_MemorySettingsSaveLogEscaped(t *testing.T) {
	api, configPath := codeQL2051LoopAPI(t)
	codeQL2051FailConfigWrites(t, configPath)

	logs := captureRedactionSlog(t)
	response := httptest.NewRecorder()
	api.putMemorySettings(response, codeQL2051WithUser(httptest.NewRequest(http.MethodPut,
		"/api/v1/settings/memory", strings.NewReader(`{"idle_timeout_minutes":45}`))))

	codeQL2051RequireEscapedRecord(t, logs, "rest: PUT /settings/memory: failed", []string{"error"})
	codeQL2051RequireNoRawBreaks(t, logs)
}

// TestCodeQL2051_GodModeSaveLogEscaped is row spec (rest_god_mode.go:190).
func TestCodeQL2051_GodModeSaveLogEscaped(t *testing.T) {
	api, configPath := codeQL2051LoopAPI(t)
	codeQL2051FailConfigWrites(t, configPath)

	logs := captureRedactionSlog(t)
	response := httptest.NewRecorder()
	api.HandleGodMode(response, withReAuthAdmin(t, api, httptest.NewRequest(http.MethodPost,
		"/api/v1/gateway/god-mode", strings.NewReader(`{"enabled":true}`))))

	codeQL2051RequireEscapedRecord(t, logs, "rest: update god_mode config", []string{"error"})
	codeQL2051RequireNoRawBreaks(t, logs)
}

// TestCodeQL2051_LoginFailureLogEscaped is row spec (rest_auth.go:855): a
// real user row, correct password, and a config write that fails after the
// credentials check — the failure log carries the escaped error.
func TestCodeQL2051_LoginFailureLogEscaped(t *testing.T) {
	api, configPath := codeQL2051LoopAPI(t)

	hash, err := bcrypt.GenerateFromPassword([]byte("correct-horse-2051"), bcrypt.MinCost)
	require.NoError(t, err, "fixture: hash the fixture password")
	userRow := map[string]any{
		"username":      "codeql2051-user",
		"password_hash": string(hash),
	}
	raw, err := os.ReadFile(configPath)
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	gw, _ := doc["gateway"].(map[string]any)
	if gw == nil {
		gw = map[string]any{}
		doc["gateway"] = gw
	}
	gw["users"] = []any{userRow}
	saved, err := json.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(configPath, saved, 0o600))

	codeQL2051FailConfigWrites(t, configPath)

	logs := captureRedactionSlog(t)
	response := httptest.NewRecorder()
	api.HandleLogin(response, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
		strings.NewReader(`{"username":"codeql2051-user","password":"correct-horse-2051"}`)))

	require.Equal(t, http.StatusInternalServerError, response.Code,
		"the login write-failure branch keeps today's 500")
	codeQL2051RequireEscapedRecord(t, logs, "auth: login failed", []string{"error"})
	codeQL2051RequireNoRawBreaks(t, logs)
}

// TestCodeQL2051_ProgramsValidationLogEscaped is row spec (rest_programs.go:298,
// writeProgramValidation): a non-validation program failure logs the escaped
// error and answers 500.
func TestCodeQL2051_ProgramsValidationLogEscaped(t *testing.T) {
	logs := captureRedactionSlog(t)
	response := httptest.NewRecorder()
	writeProgramValidation(response, codeQL2051Fault())

	require.Equal(t, http.StatusInternalServerError, response.Code)
	require.JSONEq(t, `{"error":"internal server error"}`, response.Body.String(),
		"the 500 body stays unchanged; only the log record is in scope")
	codeQL2051RequireEscapedRecord(t, logs, "rest: programs", []string{"error"})
	codeQL2051RequireNoRawBreaks(t, logs)
}

// TestCodeQL2051_BedrockRegionPersistLogEscaped is row spec
// (rest_providers_bedrock_region.go:157): a failing config write while
// persisting the inference-profiles cache logs provider and the escaped error.
func TestCodeQL2051_BedrockRegionPersistLogEscaped(t *testing.T) {
	api, configPath := codeQL2051LoopAPI(t)
	// The cache writer mutates an existing provider row; without it the
	// operation is a no-op and cannot exercise a failed write.
	var fixture map[string]any
	require.NoError(t, json.Unmarshal(codeQL2051ConfigBytes(t, configPath), &fixture))
	fixture["providers"] = []any{map[string]any{"provider": "bedrock-2051"}}
	raw, err := json.Marshal(fixture)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(configPath, raw, 0o600))
	codeQL2051FailConfigWrites(t, configPath)

	logs := captureRedactionSlog(t)
	api.persistBedrockInferenceProfiles("bedrock-2051", map[string]string{"us-east-1": "profile-2051"})

	codeQL2051RequireEscapedRecord(t, logs, "rest: could not persist the bedrock inference profiles cache",
		[]string{"error", "provider"})
	codeQL2051RequireNoRawBreaks(t, logs)
}

// TestCodeQL2051_IntegrationSaveLogEscaped is row spec
// (rest_integrations_save.go:34): a failing config write during an
// integration save logs provider and the escaped error.
func TestCodeQL2051_IntegrationSaveLogEscaped(t *testing.T) {
	api, configPath := codeQL2051LoopAPI(t)
	codeQL2051FailConfigWrites(t, configPath)

	logs := captureRedactionSlog(t)
	response := httptest.NewRecorder()
	def := integrationDef{id: "search-2051", kind: "search", displayName: "Search 2051"}
	ok := api.persistIntegrationProviderUpdate(response, def, "", integrationRoleWrite{setActive: true})

	require.False(t, ok, "a failed config write must report not-saved")
	codeQL2051RequireEscapedRecord(t, logs, "integrations: config update failed",
		[]string{"error", "provider"})
	codeQL2051RequireNoRawBreaks(t, logs)
}

// TestCodeQL2051_BootRosterSeedWarningsEscaped covers rows spec and spec
// (boot_agent_roster.go:95 and :104): failing config writes while persisting
// the seeded_skill_grants and seeded_tool_policy_updates markers log both
// warnings with the escaped error.
func TestCodeQL2051_BootRosterSeedWarningsEscaped(t *testing.T) {
	home := t.TempDir()
	configPath := filepath.Join(home, "config.json")
	codeQL2051WriteConfigJSON(t, home)
	codeQL2051FailConfigWrites(t, configPath)

	cfg := config.DefaultConfig()
	cfg.SeededSkillGrants = []string{"codeql2051-grant-marker"}
	cfg.SeededToolPolicyUpdates = []string{"codeql2051-policy-marker"}

	logs := captureRedactionSlog(t)
	err := seedAndPersistAgentRoster(cfg, home, configPath)
	require.NoError(t, err,
		"the seed persist failures are warned about, not fatal to the roster seeding")

	codeQL2051RequireEscapedRecord(t, logs,
		"gateway: could not persist seeded_skill_grants to config.json; the additive skills migration will be re-checked on the next boot",
		[]string{"error"})
	codeQL2051RequireEscapedRecord(t, logs,
		"gateway: could not persist seeded_tool_policy_updates to config.json; the one-time seeded tool-policy updates will run again on the next boot, which would move a goal_claim deny set on the Worker since this boot back to allow",
		[]string{"error"})
	codeQL2051RequireNoRawBreaks(t, logs)
}

// TestCodeQL2051_SkillHealFailureLogEscaped is row spec (skills_boot.go:313):
// a config.json the self-heal cannot read logs the fixed message with the
// error. The read error text carries no test-chosen characters, so this row
// pins message and keys and the no-raw-break clause (a guard row: the
// escaping itself is pinned by the logsafe helper suite).
func TestCodeQL2051_SkillHealFailureLogEscaped(t *testing.T) {
	home := t.TempDir()
	configPath := filepath.Join(home, "config.json")
	require.NoError(t, os.WriteFile(configPath, []byte("{not json at all"), 0o600))

	logs := captureRedactionSlog(t)
	healSkillPolicyMaps(nil, "", configPath)

	codeQL2051RequireEscapedRecord(t, logs,
		"gateway: skill permission self-heal did not finish; it runs again at the next start",
		[]string{"error"})
	codeQL2051RequireNoRawBreaks(t, logs)
}

// TestCodeQL2051_SandboxPendingRestartReadLogEscaped is row spec
// (sandbox_mode_effective.go:114): an unreadable saved config logs the fixed
// message with the read error. Guard row, same reasoning as the skill-heal row.
func TestCodeQL2051_SandboxPendingRestartReadLogEscaped(t *testing.T) {
	api, _ := codeQL2051BareAPI(t)
	// Replace config.json with a directory: every read of the saved config fails.
	require.NoError(t, os.Remove(filepath.Join(api.homePath, "config.json")))
	require.NoError(t, os.Mkdir(filepath.Join(api.homePath, "config.json"), 0o700))
	t.Cleanup(func() { _ = os.Remove(filepath.Join(api.homePath, "config.json")) })

	api.appliedConfig = config.DefaultConfig()
	logs := captureRedactionSlog(t)
	require.True(t, api.restartStillPending(config.SandboxModeKey),
		"an unreadable saved config must keep restart pending")

	codeQL2051RequireEscapedRecord(t, logs,
		"sandbox config: could not read the saved config to check for a pending restart",
		[]string{"error"})
	codeQL2051RequireNoRawBreaks(t, logs)
}
