package gateway

// Settings #1519 lane B — test-author closures for the CHECK round S rows
// that name the Go side (RS-F8-SERVER, RS-S04-CLI, RS-S01-ACCEPT REST half,
// RS-S01-NAME shared-text half). These close test GAPS: the production fixes
// are already in the release, so a red run against the release is NOT the
// expected result here; each test is reported with the run it got.
//
// Oracles: FR-036/FR-038 (a value saved back to the running one asks for no
// restart; a filesystem-model change does), S-04 (the --sandbox flag still
// outranks the saved mode after a restart), CA 2026-11-29 option A / S-01
// (only a CHANGED gateway.log_level is refused while OMNIPUS_LOG_LEVEL is
// set, and the refusal's shared sentence names the variable). Never the
// implementation.
import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	sandboxpkg "github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rsF8FreshConfig is a stored config whose sandbox mode is off; the
// filesystem model is left unset so it reads through the loader's default.
func rsF8FreshConfig() map[string]any {
	return map[string]any{
		"version": float64(config.CurrentVersion),
		"gateway": map[string]any{"host": "127.0.0.1", "port": float64(8080)},
		"sandbox": map[string]any{"mode": "off"},
	}
}

func rsDecodePUTReply(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	require.Equal(t, http.StatusOK, w.Code, "body: %s", w.Body.String())
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	return resp
}

// TestSettingsRoundSF8SandboxPUTReply_SaveBackNeedsNoRestart closes the
// server half of F8 (RS-F8-SERVER fault g-f8-reply-revert): saving a gated
// value BACK to the one the gateway already runs must answer
// requires_restart=false on the PUT reply — any other client of the route is
// told to restart for nothing otherwise.
func TestSettingsRoundSF8SandboxPUTReply_SaveBackNeedsNoRestart(t *testing.T) {
	t.Setenv("OMNIPUS_AGENTS_DEFAULTS_RESTRICT_TO_WORKSPACE", "")
	cfg := rsF8FreshConfig()
	api := newPendingRestartAPI(t, cfg, cfg)

	// Instrument: the same harness lists a genuine gated change, so an empty
	// diff below means equal configs, not a broken reader.
	writeConfig(t, api.configPath(), func() map[string]any {
		changed := rsF8FreshConfig()
		changed["sandbox"] = map[string]any{"mode": "enforce"}
		return changed
	}())
	listed := callPendingRestart(t, api)
	require.Equal(t, http.StatusOK, listed.Code)
	require.NotNil(t, findEntry(decodeDiffs(t, listed.Body.Bytes()), string(config.SandboxModeKey)),
		"instrument: a changed sandbox.mode is listed")
	writeConfig(t, api.configPath(), cfg)

	w := sandboxConfigPUT(t, api, `{"mode":"off"}`)
	resp := rsDecodePUTReply(t, w)
	assert.Equal(t, false, resp["requires_restart"],
		"FR-038/F8: a save-back to the running value must not ask for a restart; reply: %v", resp["requires_restart"])
}

// TestSettingsRoundSF8SandboxPUTReply_FilesystemModelChangeNeedsRestart
// closes RS-F8-SERVER fault g-f8-fsmodel-dropped: a filesystem-model change
// is restart-gated (FR-036) and the PUT reply must say so — the screen's
// first layer hides the restart window when the reply says otherwise.
func TestSettingsRoundSF8SandboxPUTReply_FilesystemModelChangeNeedsRestart(t *testing.T) {
	t.Setenv("OMNIPUS_AGENTS_DEFAULTS_RESTRICT_TO_WORKSPACE", "")
	cfg := rsF8FreshConfig()
	api := newPendingRestartAPI(t, cfg, cfg)

	w := sandboxConfigPUT(t, api, `{"filesystem_model":"confined"}`)
	resp := rsDecodePUTReply(t, w)
	assert.Equal(t, true, resp["requires_restart"],
		"FR-036: a filesystem-model change needs a restart and the reply must say so; reply: %v", resp["requires_restart"])
}

// TestSettingsRoundSRestartStillPending_UnreadableSavedConfigAnswersPending
// closes RS-F8-SERVER fault g-f8-loaderr-hides at the function the reply
// path uses: when the saved config cannot be read after a write,
// restartStillPending answers true — a needed restart is never hidden (its
// own contract, sandbox_mode_effective.go).
func TestSettingsRoundSRestartStillPending_UnreadableSavedConfigAnswersPending(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	api.appliedConfig = bootSnapshot(t, writeConfigReturnPath(t, rsF8FreshConfig()))
	// The handler reads the SAVED config from its own config path; the same
	// bytes must be there, or the instrument below compares unequal files.
	writeConfig(t, api.configPath(), rsF8FreshConfig())

	// Instrument: a readable, equal saved config is not pending.
	require.False(t, api.restartStillPending(config.GatewayPort),
		"instrument: equal readable configs must not be pending")

	require.NoError(t, os.Remove(api.configPath()))
	require.NoError(t, os.Mkdir(api.configPath(), 0o700), "replace config.json with a directory so the read fails")
	assert.True(t, api.restartStillPending(config.GatewayPort),
		"an unreadable saved config must answer restart pending — the opposite answer hides a needed restart")
}

// writeConfigReturnPath writes m and returns the path (small local helper so
// the boot snapshot above reads exactly what was written).
func writeConfigReturnPath(t *testing.T, m map[string]any) string {
	t.Helper()
	path := t.TempDir() + "/config.json"
	writeConfig(t, path, m)
	return path
}

// TestSettingsRoundSS04CLIFlagOutranksSavedMode closes RS-S04-CLI: the
// gateway runs with --sandbox=enforce while the saved mode is off; a
// restart re-runs the same command line, so the flag still wins and the
// saved mode waits for nothing — no pending entry, and a PUT reply that
// saves the stored value back offers no restart. The twin subtest without a
// flag proves the same harness still sees a genuine pending mode.
func TestSettingsRoundSS04CLIFlagOutranksSavedMode(t *testing.T) {
	t.Setenv("OMNIPUS_AGENTS_DEFAULTS_RESTRICT_TO_WORKSPACE", "")
	t.Setenv("OMNIPUS_SANDBOX_MODE", "")
	clean := rsF8FreshConfig()
	storedOff := rsF8FreshConfig()

	t.Run("the flag outranks the saved mode: nothing waits, no restart offered", func(t *testing.T) {
		api := newPendingRestartAPI(t, clean, storedOff)
		api.sandboxResult = &SandboxApplyResult{
			ApplyState: sandboxpkg.ApplyState{Mode: sandboxpkg.ModeEnforce},
			CLIMode:    "enforce",
		}

		w := callPendingRestart(t, api)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Nil(t, findEntry(decodeDiffs(t, w.Body.Bytes()), string(config.SandboxModeKey)),
			"S-04: the --sandbox flag still outranks the saved mode after a restart, so sandbox.mode must not be listed")

		put := sandboxConfigPUT(t, api, `{"mode":"off"}`)
		resp := rsDecodePUTReply(t, put)
		assert.Equal(t, false, resp["requires_restart"],
			"S-04: saving the stored mode under a flag boot offers no restart that would change nothing")
	})

	t.Run("without the flag the saved mode genuinely waits (instrument)", func(t *testing.T) {
		api := newPendingRestartAPI(t, clean, storedOff)
		api.sandboxResult = &SandboxApplyResult{ApplyState: sandboxpkg.ApplyState{Mode: sandboxpkg.ModeEnforce}}

		w := callPendingRestart(t, api)
		require.Equal(t, http.StatusOK, w.Code)
		entry := findEntry(decodeDiffs(t, w.Body.Bytes()), string(config.SandboxModeKey))
		require.NotNil(t, entry, "instrument: without a flag, saved off vs running enforce is pending")
		assert.Equal(t, "off", entry.PersistedValue)
		assert.Equal(t, "enforce", entry.AppliedValue)

		put := sandboxConfigPUT(t, api, `{"mode":"off"}`)
		resp := rsDecodePUTReply(t, put)
		assert.Equal(t, true, resp["requires_restart"],
			"instrument: a saved mode that still differs from the running one asks for the restart")
	})
}

// TestSettingsRoundSS01Accept_PUTWithoutLogLevelUnderEnvironmentIsStored
// closes the REST half of RS-S01-ACCEPT: while OMNIPUS_LOG_LEVEL is set, a
// write that does NOT change gateway.log_level must be accepted and stored —
// the refusal is only for a CHANGED level (CA 2026-11-29 option A).
func TestSettingsRoundSS01Accept_PUTWithoutLogLevelUnderEnvironmentIsStored(t *testing.T) {
	t.Setenv("OMNIPUS_LOG_LEVEL", "info")
	api := newTestRestAPIWithHome(t)
	api.agentLoop.GetConfig().Gateway.LogLevel = "info"
	writeConfig(t, api.configPath(), map[string]any{
		"gateway": map[string]any{"host": "127.0.0.1", "port": 8080, "log_level": "info"},
	})

	payload := `{"gateway":{"port":8081}}`
	w := httptest.NewRecorder()
	req := withAdminCtx(httptest.NewRequest(http.MethodPut, "/api/v1/config", strings.NewReader(payload)))
	req.Header.Set("Content-Type", "application/json")
	api.HandleConfig(w, req)
	require.Equal(t, http.StatusOK, w.Code,
		"S-01: a write that leaves the env-controlled level alone must be accepted, got %d: %s", w.Code, w.Body.String())

	after, err := os.ReadFile(api.configPath())
	require.NoError(t, err)
	var saved struct {
		Gateway struct {
			Port     int    `json:"port"`
			LogLevel string `json:"log_level"`
		} `json:"gateway"`
	}
	require.NoError(t, json.Unmarshal(after, &saved))
	assert.Equal(t, 8081, saved.Gateway.Port, "S-01: the unrelated change is stored")
	assert.Equal(t, "info", saved.Gateway.LogLevel, "S-01: the level is untouched")
	assert.Equal(t, 8081, api.agentLoop.GetConfig().Gateway.Port, "S-01: the live config takes the port")
}

// sharedLogLevelEnvRefusal pins the shared refusal sentence as a literal,
// per the CA addendum 2026-12-04 22:00Z (coordination commit 2134c78,
// decisions/2026-11-29-ca-1519-log-level-env-override.md): tests must not
// read the sentence from the production constant config.LogLevelEnvRefusal —
// an expectation read from the constant passes by construction and cannot
// fail when the wording breaks (CHECK mutant O01 left both name rows green).
const sharedLogLevelEnvRefusal = "The log level is set by the OMNIPUS_LOG_LEVEL environment variable, which outranks the saved setting, so nothing was saved. To change the log level, change or remove OMNIPUS_LOG_LEVEL and restart Omnipus."

// TestSettingsRoundSS01Name_RefusalBodyCarriesTheSharedSentence closes the
// shared-text half of RS-S01-NAME: the REST refusal body IS the shared
// sentence (config.LogLevelEnvRefusal), so the sentence itself must name
// OMNIPUS_LOG_LEVEL — the screen and the agent read "one text".
func TestSettingsRoundSS01Name_RefusalBodyCarriesTheSharedSentence(t *testing.T) {
	t.Setenv("OMNIPUS_LOG_LEVEL", "info")
	assert.Contains(t, config.LogLevelEnvRefusal, "OMNIPUS_LOG_LEVEL",
		"S-01: the shared refusal sentence itself must name the overriding variable")

	api := newTestRestAPIWithHome(t)
	api.agentLoop.GetConfig().Gateway.LogLevel = "info"
	writeConfig(t, api.configPath(), map[string]any{
		"gateway": map[string]any{"host": "127.0.0.1", "port": 8080, "log_level": "info"},
	})

	payload := `{"gateway":{"log_level":"debug","port":8080}}`
	w := httptest.NewRecorder()
	req := withAdminCtx(httptest.NewRequest(http.MethodPut, "/api/v1/config", strings.NewReader(payload)))
	req.Header.Set("Content-Type", "application/json")
	api.HandleConfig(w, req)
	require.True(t, w.Code >= 400 && w.Code < 500, "the changed level must be refused, got %d: %s", w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), sharedLogLevelEnvRefusal,
		"S-01: the body carries the shared sentence, not a paraphrase")
	assert.Contains(t, w.Body.String(), "OMNIPUS_LOG_LEVEL",
		"S-01: the body names the overriding variable")
}

// TestSettingsRoundSS01ReadOnlyEnvOverrideFlagIsNeverStored closes the RS-LOW
// S-01 item: gateway.log_level_env_override is a read-only derived flag (it
// is true while OMNIPUS_LOG_LEVEL overrides the file, rest_config.go). A PUT
// that carries it — true or false, the values a GET round trip can echo —
// must never reach config.json: the loader ignores the stray key, and the
// next GET overwrites the reply value, so a stored flag would lie in wait.
func TestSettingsRoundSS01ReadOnlyEnvOverrideFlagIsNeverStored(t *testing.T) {
	t.Setenv("OMNIPUS_LOG_LEVEL", "info")
	api := newTestRestAPIWithHome(t)
	api.agentLoop.GetConfig().Gateway.LogLevel = "info"
	writeConfig(t, api.configPath(), map[string]any{
		"gateway": map[string]any{"host": "127.0.0.1", "port": 8080, "log_level": "info"},
	})

	// Instrument: the flag is real and known — the GET reply carries it as
	// derived, so a PUT round trip cannot claim ignorance of the key.
	get := httptest.NewRecorder()
	api.HandleConfig(get, withAdminCtx(httptest.NewRequest(http.MethodGet, "/api/v1/config", nil)))
	require.Equal(t, http.StatusOK, get.Code)
	var readBack struct {
		Gateway struct {
			LogLevelEnvOverride *bool `json:"log_level_env_override"`
		} `json:"gateway"`
	}
	require.NoError(t, json.Unmarshal(get.Body.Bytes(), &readBack))
	require.NotNil(t, readBack.Gateway.LogLevelEnvOverride,
		"instrument: the GET reply derives the flag, so the key is known to the API")
	require.True(t, *readBack.Gateway.LogLevelEnvOverride,
		"instrument: with OMNIPUS_LOG_LEVEL set the derived flag reads true")

	for _, flagValue := range []string{"true", "false"} {
		payload := `{"gateway":{"log_level_env_override":` + flagValue + `,"port":8080}}`
		w := httptest.NewRecorder()
		req := withAdminCtx(httptest.NewRequest(http.MethodPut, "/api/v1/config", strings.NewReader(payload)))
		req.Header.Set("Content-Type", "application/json")
		api.HandleConfig(w, req)
		require.Equal(t, http.StatusOK, w.Code, "PUT with the read-only flag %s is accepted: %s", flagValue, w.Body.String())

		after, err := os.ReadFile(api.configPath())
		require.NoError(t, err)
		var stored map[string]any
		require.NoError(t, json.Unmarshal(after, &stored))
		gateway, _ := stored["gateway"].(map[string]any)
		require.NotNil(t, gateway, "the gateway section is stored")
		assert.NotContains(t, gateway, "log_level_env_override",
			"S-01: the read-only derived flag (sent as %s) must never be stored in config.json", flagValue)
	}
}
