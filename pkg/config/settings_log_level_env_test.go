// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Oracle: docs/settings.md, current limitations (part 51d / security finding 4):
// a nonempty OMNIPUS_LOG_LEVEL outranks the saved value; an empty variable does
// not count. Exercise the real loader alongside the predicate so an always-false
// predicate or a loader that erases the saved value cannot pass the empty case.
func TestSettingsLogLevelEnvEmptyIsNotOverride(t *testing.T) {
	for _, tc := range []struct {
		name      string
		present   bool
		value     string
		wantLock  bool
		wantLevel string
	}{
		{name: "unset_keeps_saved_level", wantLevel: "error"},
		{name: "present_empty_is_not_override", present: true, wantLevel: "error"},
		{name: "nonempty_override_positive_control", present: true, value: "debug", wantLock: true, wantLevel: "debug"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OMNIPUS_HOME", t.TempDir())
			t.Setenv(EnvLogLevel, tc.value)
			if !tc.present {
				require.NoError(t, os.Unsetenv(EnvLogLevel)) // t.Setenv restores the original environment.
			}
			value, present := os.LookupEnv(EnvLogLevel)
			require.Equal(t, tc.present, present, "instrument: distinguish unset from present-empty")
			require.Equal(t, tc.value, value, "instrument: exact environment value")

			path := filepath.Join(t.TempDir(), "config.json")
			require.NoError(t, os.WriteFile(path, []byte(`{"version":1,"gateway":{"log_level":"error"}}`), 0o600))
			cfg, err := LoadConfig(path)
			require.NoError(t, err, "real config load must succeed")
			require.Equal(t, tc.wantLock, LogLevelEnvLocked(), "part 51d: only a nonempty environment value locks the setting")
			require.Equal(t, tc.wantLevel, cfg.Gateway.LogLevel, "part 51d: empty must preserve the saved error level; debug control must override it")
			t.Logf("present=%t value=%q locked=%t effective=%q", present, value, tc.wantLock, cfg.Gateway.LogLevel)
		})
	}
}
