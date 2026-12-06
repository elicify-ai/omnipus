// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// sandbox_mode_effective.go — the running and after-restart values of the two
// restart-gated sandbox keys whose stored form can be absent (Settings
// redesign #1519, S-04 and S-08).
//
// sandbox.mode and sandbox.workspace_path_guard may be missing from
// config.json while the gateway runs a known value: the mode comes from
// --sandbox or the fresh-install default (resolveMode), the shell workspace
// limit from its default or OMNIPUS_AGENTS_DEFAULTS_RESTRICT_TO_WORKSPACE
// (applyWorkspacePathGuard). Comparing the raw stored values listed such a
// key with running value null, which saving the value back could never
// clear (FR-038), and showed a fresh install's mode as "off".

import (
	"encoding/json"
	"log/slog"
	"os"
	"reflect"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// sandboxModeAfterRestart is the mode a restart would run with cfg saved: a
// restart re-execs with the same command line, so the --sandbox flag still
// outranks the saved mode, and an empty saved mode resolves as at boot.
// ok is false when the process start is unknown (no apply result) or the
// saved mode does not parse; callers then keep the raw value.
func (a *restAPI) sandboxModeAfterRestart(cfg *config.Config) (string, bool) {
	if a.sandboxResult == nil || cfg == nil {
		return "", false
	}
	touched := cfg.Sandbox.Mode != "" || len(cfg.Sandbox.AllowedPaths) > 0
	mode, _, err := resolveMode(a.sandboxResult.CLIMode, string(cfg.Sandbox.Mode), touched, os.Getenv)
	if err != nil {
		return "", false
	}
	return string(mode), true
}

// runningSandboxMode is the mode this process runs, the same value the
// sandbox-config reply shows as applied_mode (ApplyState.Mode; the top-level
// Mode is set alongside it and is the fallback). ok is false when it is
// unknown.
func (a *restAPI) runningSandboxMode() (string, bool) {
	if a.sandboxResult == nil {
		return "", false
	}
	if mode := a.sandboxResult.ApplyState.Mode; mode != "" {
		return string(mode), true
	}
	if mode := a.sandboxResult.Mode; mode != "" {
		return string(mode), true
	}
	return "", false
}

// effectiveRestartGatedValues replaces the raw stored (pv) and running (av)
// values of the two sandbox keys with what a restart would run and what runs
// now, so a key absent from config.json reports a known running value and a
// value saved back to it leaves the pending list (FR-038). Every other key is
// returned unchanged, except the keys typedEmptyValueReaders lists.
func (a *restAPI) effectiveRestartGatedValues(key config.ConfigKey, persisted *config.Config, pv, av any) (any, any) {
	if read, ok := typedEmptyValueReaders[key]; ok {
		// F55 (Settings #1519): these fields are omitempty, so their empty
		// value (false, an empty list, an empty text) is missing from the
		// JSON form and read back as null, which the banner can only show as
		// "unknown". Each side is read from its typed config instead; a side
		// whose config is missing keeps its raw value (really unknown).
		if persisted != nil {
			pv = read(persisted)
		}
		if a.appliedConfig != nil {
			av = read(a.appliedConfig)
		}
		return pv, av
	}
	switch key {
	case config.SandboxModeKey:
		after, okAfter := a.sandboxModeAfterRestart(persisted)
		running, okRunning := a.runningSandboxMode()
		if okAfter && okRunning {
			return after, running
		}
	case config.SandboxWorkspacePathGuard:
		// Both configs went through the loader's applyWorkspacePathGuard, so
		// Agents.Defaults.RestrictToWorkspace is the resolved value
		// (environment > saved > default true) on each side.
		if persisted != nil && a.appliedConfig != nil {
			return persisted.Agents.Defaults.RestrictToWorkspace, a.appliedConfig.Agents.Defaults.RestrictToWorkspace
		}
	}
	return pv, av
}

// typedEmptyValueReaders reads the restart-gated keys whose config field is
// omitempty straight from the typed config, so the pending-restart answer
// carries false, [] or "" instead of null for an empty value (F55). Lists are
// never nil, so they encode as [] and not null.
var typedEmptyValueReaders = map[config.ConfigKey]func(*config.Config) any{
	config.ToolsExecEnableProxy: func(c *config.Config) any { return c.Tools.Exec.EnableProxy },
	config.SandboxAllowedPaths: func(c *config.Config) any {
		return append([]string{}, c.Sandbox.AllowedPaths...)
	},
	config.GatewayPublicURL:               func(c *config.Config) any { return c.Gateway.PublicURL },
	config.SecurityPlatformAuthIssuer:     func(c *config.Config) any { return c.Security.PlatformAuth.Issuer },
	config.SecurityPlatformAuthClientID:   func(c *config.Config) any { return c.Security.PlatformAuth.ClientID },
	config.SecurityPlatformAuthInstanceID: func(c *config.Config) any { return c.Security.PlatformAuth.InstanceID },
	config.SecurityPlatformAuthKeys: func(c *config.Config) any {
		return append([]config.PlatformAuthKey{}, c.Security.PlatformAuth.Keys...)
	},
}

// shownSandboxMode is the mode the Settings screen shows as saved. With no
// mode stored it is the mode a restart would run (S-08: "A fresh install
// does not claim the sandbox is off"), so the screen shows the mode the
// gateway runs and no restart note; a stored mode is shown as stored.
func (a *restAPI) shownSandboxMode(cfg *config.Config) string {
	if cfg != nil && cfg.Sandbox.Mode == "" {
		if mode, ok := a.sandboxModeAfterRestart(cfg); ok {
			return mode
		}
	}
	return cfg.Sandbox.ResolvedMode()
}

// restartStillPending reports whether any of keys, as saved now, still
// differs from what the running gateway applied, compared the same way as
// GET /config/pending-restart (S-15 F8: a value saved back to the running one
// needs no restart, so the save reply must not claim one). When the saved or
// the running config cannot be read it answers true: a needed restart is
// never hidden.
func (a *restAPI) restartStillPending(keys ...config.ConfigKey) bool {
	if len(keys) == 0 {
		return false
	}
	if a.appliedConfig == nil {
		return true
	}
	persistedCfg, err := config.LoadConfig(a.configPath())
	if err != nil {
		logsafeError("sandbox config: could not read the saved config to check for a pending restart", "error", err)
		return true
	}
	persistedCfg.Tools.ApplyWarmupTimeoutDefault()
	persisted, perr := configAsMap(persistedCfg)
	applied, aerr := configAsMap(a.appliedConfig)
	if perr != nil || aerr != nil {
		slog.Error("sandbox config: could not compare the saved and running config", "saved_error", perr, "running_error", aerr)
		return true
	}
	for _, key := range keys {
		pv, av := a.effectiveRestartGatedValues(key, persistedCfg, getAtPath(persisted, string(key)), getAtPath(applied, string(key)))
		if !reflect.DeepEqual(pv, av) {
			return true
		}
	}
	return false
}

// configAsMap is cfg as its JSON object, the form getAtPath reads.
func configAsMap(cfg *config.Config) (map[string]any, error) {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return m, nil
}
