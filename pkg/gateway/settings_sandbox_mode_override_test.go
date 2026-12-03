// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	sandboxpkg "github.com/elicify-ai/omnipus/pkg/sandbox"
)

// TestSettingsSandboxStartOptionSaveDoesNotRequireRestart traces to Chief
// Architect Q-FLAG1, coordination commit 4eca544, ruling C / rejection of B:
// the same CLI option survives restart, so a different saved mode is editable
// but cannot become a pending change. The no-option twin proves this instrument
// still detects a genuine mode change; it cannot pass by always answering false.
func TestSettingsSandboxStartOptionSaveDoesNotRequireRestart(t *testing.T) {
	t.Setenv("OMNIPUS_SANDBOX_MODE", "")
	t.Setenv("OMNIPUS_AGENTS_DEFAULTS_RESTRICT_TO_WORKSPACE", "")
	for _, tc := range []struct {
		name        string
		cliMode     string
		wantRestart bool
	}{
		{name: "cli_override_no_restart", cliMode: "enforce", wantRestart: false},
		{name: "no_cli_real_restart_positive_control", cliMode: "", wantRestart: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clean := map[string]any{
				"gateway": map[string]any{"host": "127.0.0.1", "port": 8080},
				"sandbox": map[string]any{"mode": "enforce"},
			}
			api := newPendingRestartAPI(t, clean, clean)
			api.sandboxResult = &SandboxApplyResult{
				CLIMode:    tc.cliMode,
				Mode:       sandboxpkg.ModeEnforce,
				ApplyState: sandboxpkg.ApplyState{Mode: sandboxpkg.ModeEnforce},
			}
			before := callPendingRestart(t, api)
			require.Equal(t, http.StatusOK, before.Code, before.Body.String())
			require.Equal(t, []gen.PendingRestartEntry{}, decodeDiffs(t, before.Body.Bytes()),
				"instrument: no pre-existing unrelated pending changes")

			written := sandboxConfigPUT(t, api, `{"mode":"off"}`)
			require.Equal(t, http.StatusOK, written.Code, written.Body.String())
			var reply gen.SandboxConfig
			require.NoError(t, json.Unmarshal(written.Body.Bytes(), &reply))
			require.NotNil(t, reply.Saved, "successful PUT must explicitly answer saved")
			assert.True(t, *reply.Saved, "Q-FLAG1: the startup option does not lock the saved mode")
			require.NotNil(t, reply.RequiresRestart, "PUT must explicitly answer requires_restart, including false")
			assert.Equal(t, tc.wantRestart, *reply.RequiresRestart,
				"Q-FLAG1: CLI override cannot be applied away by restarting with the same option")
			require.NotNil(t, reply.Mode)
			assert.Equal(t, gen.SandboxConfigModeOff, *reply.Mode, "PUT reply must keep the newly saved mode visible")
			require.NotNil(t, reply.AppliedMode)
			assert.Equal(t, "enforce", *reply.AppliedMode, "saving does not change this process's applied mode")

			// Read actual persisted bytes, not the response or a loader that might
			// reapply an override: a dropped write must never look like no pending.
			raw, err := os.ReadFile(api.configPath())
			require.NoError(t, err)
			var disk config.Config
			require.NoError(t, json.Unmarshal(raw, &disk))
			assert.Equal(t, config.SandboxMode("off"), disk.Sandbox.Mode, "Q-FLAG1: Off is really saved for a later start without the option")
			assert.Equal(t, config.SandboxMode("enforce"), api.appliedConfig.Sandbox.Mode, "instrument: boot snapshot stays immutable")

			after := callPendingRestart(t, api)
			require.Equal(t, http.StatusOK, after.Code, after.Body.String())
			wantPending := []gen.PendingRestartEntry{}
			if tc.wantRestart {
				wantPending = append(wantPending, gen.PendingRestartEntry{
					Key: "sandbox.mode", AppliedValue: "enforce", PersistedValue: "off",
					Reason: gen.PendingRestartEntryReasonRestartRequired,
				})
			}
			assert.Equal(t, wantPending, decodeDiffs(t, after.Body.Bytes()),
				"Q-FLAG1: actual pending GET is empty under CLI; without CLI exactly the saved mode waits")
			t.Logf("Q-FLAG1: CLI=%q saved=off applied=enforce requires_restart=%v pending=%s",
				tc.cliMode, *reply.RequiresRestart, after.Body.String())
		})
	}
}
