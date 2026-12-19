package gateway

// Settings #1519 S-round oracles: CA 2026-11-29 option A (S-01),
// settings-redesign-spec.md::FR-038 (S-04), and sweep minimum S-14.
// Real handlers/filesystem/syscall. No implementation mutants or restarter mocks.
import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	sandboxpkg "github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSettingsSweepS01LogLevelEnvironmentGET(t *testing.T) {
	for _, locked := range []bool{true, false} {
		name := "unset"
		if locked {
			name = "set"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("OMNIPUS_LOG_LEVEL", "info")
			if !locked {
				require.NoError(t, os.Unsetenv("OMNIPUS_LOG_LEVEL"))
			}
			api := newTestRestAPIWithHome(t)
			api.agentLoop.GetConfig().Gateway.LogLevel = "info"
			w := httptest.NewRecorder()
			api.HandleConfig(w, httptest.NewRequest(http.MethodGet, "/api/v1/config", nil))
			require.Equal(t, http.StatusOK, w.Code)
			var body map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			gateway, ok := body["gateway"].(map[string]any)
			require.True(t, ok, "instrument: existing gateway config is readable")
			assert.Equal(t, "info", gateway["log_level"], "existing effective level is retained")
			flag, exists := gateway["log_level_env_override"]
			if !exists {
				t.Fatal("BLOCKED: gateway.log_level_env_override not implemented — required by CA 2026-11-29 option A / S-01")
			}
			assert.Equal(t, locked, flag, "S-01: read-only boolean names whether the process environment overrides log level")
		})
	}
}

func TestSettingsSweepS01LogLevelEnvironmentPUT(t *testing.T) {
	for _, level := range []string{"debug", "warn"} {
		t.Run(level, func(t *testing.T) {
			t.Setenv("OMNIPUS_LOG_LEVEL", "info")
			api := newTestRestAPIWithHome(t)
			api.agentLoop.GetConfig().Gateway.LogLevel = "info"
			writeConfig(t, api.configPath(), map[string]any{
				"gateway": map[string]any{"host": "127.0.0.1", "port": 8080, "log_level": "info"},
			})
			before, err := os.ReadFile(api.configPath())
			require.NoError(t, err)
			liveBefore, err := json.Marshal(api.agentLoop.GetConfig())
			require.NoError(t, err)
			// A benign sibling must not be partially persisted on refusal.
			payload := `{"gateway":{"log_level":"` + level + `","port":8081}}`
			w := httptest.NewRecorder()
			req := withAdminCtx(httptest.NewRequest(http.MethodPut, "/api/v1/config", strings.NewReader(payload)))
			req.Header.Set("Content-Type", "application/json")
			api.HandleConfig(w, req)
			assert.True(t, w.Code >= 400 && w.Code < 500, "S-01: env-controlled change must be 4xx, got %d: %s", w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), "OMNIPUS_LOG_LEVEL", "S-01: refusal must tell the caller why it cannot apply")
			after, err := os.ReadFile(api.configPath())
			require.NoError(t, err)
			assert.Equal(t, before, after, "S-01: refused batch writes nothing, including sibling port")
			liveAfter, err := json.Marshal(api.agentLoop.GetConfig())
			require.NoError(t, err)
			assert.Equal(t, liveBefore, liveAfter, "S-01: refusal changes no live config")
		})
	}
}

func TestSettingsSweepS04RuntimeDefaultsClearPending(t *testing.T) {
	for _, key := range []string{"workspace_path_guard", "mode"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv("OMNIPUS_AGENTS_DEFAULTS_RESTRICT_TO_WORKSPACE", "")
			clean := map[string]any{"gateway": map[string]any{"host": "127.0.0.1", "port": 8080}}
			api := newPendingRestartAPI(t, clean, clean)
			// Fresh boot has no stored key; these are independent runtime facts for
			// the S-04 scenario (guard default true; capable enforcing boot).
			require.Nil(t, api.appliedConfig.Sandbox.WorkspacePathGuard)
			require.Equal(t, config.SandboxMode(""), api.appliedConfig.Sandbox.Mode)
			api.appliedConfig.Agents.Defaults.RestrictToWorkspace = true
			api.agentLoop.GetConfig().Agents.Defaults.RestrictToWorkspace = true
			api.sandboxResult = &SandboxApplyResult{ApplyState: sandboxpkg.ApplyState{Mode: sandboxpkg.ModeEnforce}}
			var running any = true
			var opposite any = false
			if key == "mode" {
				running = "enforce"
				opposite = "off"
			}
			writeConfig(t, api.configPath(), map[string]any{"gateway": clean["gateway"], "sandbox": map[string]any{key: opposite}})
			first := callPendingRestart(t, api)
			require.Equal(t, 200, first.Code, first.Body.String())
			found := false
			for _, entry := range decodeDiffs(t, first.Body.Bytes()) {
				if entry.Key == "sandbox."+key {
					found = true
					assert.Equal(t, running, entry.AppliedValue, "S-04: known running default must not become null/unknown")
					assert.Equal(t, opposite, entry.PersistedValue)
				}
			}
			require.True(t, found, "instrument: the genuine opposite value is pending")
			body, err := json.Marshal(map[string]any{key: running})
			require.NoError(t, err)
			saved := sandboxConfigPUT(t, api, string(body))
			require.Equal(t, 200, saved.Code, saved.Body.String())
			after := callPendingRestart(t, api)
			require.Equal(t, 200, after.Code, after.Body.String())
			for _, entry := range decodeDiffs(t, after.Body.Bytes()) {
				assert.NotEqual(t, "sandbox."+key, entry.Key, "S-04/FR-038: save-back to the known runtime value clears this key")
			}
		})
	}
}

// S-08 / fix-round-sweep: when no mode was stored and the boot is known to
// enforce, the editable read must not invent a saved Off intent.
func TestSettingsSweepS08UnstoredModeReadsRunningDefault(t *testing.T) {
	clean := map[string]any{"gateway": map[string]any{"host": "127.0.0.1", "port": 8080}}
	api := newPendingRestartAPI(t, clean, clean)
	require.Equal(t, config.SandboxMode(""), api.agentLoop.GetConfig().Sandbox.Mode, "instrument: no stored mode")
	api.sandboxResult = &SandboxApplyResult{ApplyState: sandboxpkg.ApplyState{Mode: sandboxpkg.ModeEnforce}}
	before, err := os.ReadFile(api.configPath())
	require.NoError(t, err)
	w := httptest.NewRecorder()
	api.HandleSandboxConfig(w, httptest.NewRequest(http.MethodGet, "/api/v1/security/sandbox-config", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Equal(t, "enforce", body["applied_mode"], "instrument: the boot is known to enforce")
	assert.Equal(t, "enforce", body["mode"], "S-08: no stored intent means the running/default mode, not a false Off choice")
	after, err := os.ReadFile(api.configPath())
	require.NoError(t, err)
	assert.Equal(t, before, after, "S-08: a read must not persist an invented intent")
}

// TestSettingsSweepS14ExecFailureIsErrorAndNonzero retains the original S-14
// negative case. Since the parameterless restart fix (part 51d), it proves
// missing-thread failure reporting, NOT a missing-file exec failure: this child
// never boots the gateway or parks its restart thread, and exe is logging only.
// The real Linux boot/restart/image-identity proof lives in tests/e2e.
func TestSettingsSweepS14ExecFailureIsErrorAndNonzero(t *testing.T) {
	const childKey = "OMNIPUS_R51_EXEC_FAILURE_CHILD"
	if os.Getenv(childKey) == "1" {
		require.False(t, restartThreadReady(), "instrument: child never parked a restart thread")
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})))
		reExecProcess(os.Getenv("OMNIPUS_R51_MISSING_EXE"))
		t.Fatal("S-14: missing-thread restart failure returned without terminating nonzero")
	}
	// The absent pathname is retained as a diagnostic argument, not an exec
	// target. Only the owned child exits; neither UAT lane is involved.
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	_, err := os.Stat(missing)
	require.True(t, errors.Is(err, os.ErrNotExist))
	cmd := exec.Command(os.Args[0], "-test.run=^TestSettingsSweepS14ExecFailureIsErrorAndNonzero$")
	cmd.Env = append(os.Environ(), childKey+"=1", "OMNIPUS_R51_MISSING_EXE="+missing)
	raw, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit, "S-14: failed restart must not silently return success: %s", raw)
	assert.NotZero(t, exit.ExitCode(), "S-14: missing restart thread exits nonzero")
	var errorRecords []map[string]any
	for _, line := range bytes.Split(raw, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var record map[string]any
		require.NoError(t, json.Unmarshal(line, &record), "structured child log: %s", line)
		if record["level"] == "ERROR" {
			errorRecords = append(errorRecords, record)
		}
	}
	require.Len(t, errorRecords, 1, "S-14: exec failure must be logged at Error, not swallowed; logs=%s", raw)
	assert.Equal(t, missing, errorRecords[0]["executable"])
	message, ok := errorRecords[0]["msg"].(string)
	require.True(t, ok, "S-14: failure has a readable log message")
	assert.Regexp(t, `(?i)(exec|restart).*(fail|error)|(fail|error).*(exec|restart)`, message, "S-14: identify the failed restart/exec without prescribing the implementation's wording")
	assert.NotEmpty(t, errorRecords[0]["error"], "S-14: include the real failure cause")
	assert.Contains(t, errorRecords[0]["error"], "restart thread", "part 51d: identify the actual missing-thread failure, not the diagnostic pathname")
	t.Logf("S-14 missing-thread child exit=%d; Error record=%s", exit.ExitCode(), raw)
}
