package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// T-06 (S-31, FR-06, ADR D3): only the old inputs vary across loads. The
// whole effective config must match the clean file, and the loader must still
// honor the neighboring live environment setting.
func TestImage2310LoadIgnoresRetiredImageSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv(EnvHome, home)
	const oldEnv = "OMNIPUS_AGENTS_DEFAULTS_IMAGE_MODEL"
	t.Setenv(oldEnv, "")
	t.Setenv(MaxToolIterationsEnvVar, "")
	t.Setenv("OMNIPUS_AGENTS_DEFAULTS_MAX_TOKENS", "6144")
	load := func(t *testing.T, fields string) []byte {
		t.Helper()
		path := filepath.Join(t.TempDir(), "config.json")
		body := fmt.Sprintf(`{"version":1,"agents":{"defaults":{"max_tokens":4096,"max_tool_iterations":7%s}}}`, fields)
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		cfg, err := LoadConfig(path)
		require.NoError(t, err, "S-31: the old settings must not prevent startup")
		require.Equal(t, 6144, cfg.Agents.Defaults.MaxTokens, "control: the live variable must still override the saved value")
		require.Equal(t, 7, cfg.Agents.Defaults.MaxToolIterations, "control: the unrelated saved value must survive the real loader")
		raw, err := json.Marshal(cfg)
		require.NoError(t, err)
		return raw
	}
	baseline := load(t, "")
	for _, tc := range []struct{ name, fields, env string }{
		{"old variable alone", "", "old-env-model"},
		{"old file alone", `,"image_model":"old-model","image_model_fallbacks":["old-two"]`, ""},
		{"text with old variable", `,"image_model":"old-model","image_model_fallbacks":"old-two"`, "old-env-model"},
		{"list with old variable", `,"image_model":["old-model"],"image_model_fallbacks":["old-two"]`, "old-env-model"},
		{"old file and old variable", `,"image_model":"old-model","image_model_fallbacks":["old-two"]`, "old-env-model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(oldEnv, tc.env)
			got := load(t, tc.fields)
			// Check the whole snapshot without dumping configuration values to the test log.
			assert.True(t, bytes.Equal(baseline, got), "FR-06: the retired inputs changed the effective config")
			var view map[string]any
			require.NoError(t, json.Unmarshal(got, &view))
			agents, ok := view["agents"].(map[string]any)
			require.True(t, ok)
			defaults, ok := agents["defaults"].(map[string]any)
			require.True(t, ok)
			for _, key := range []string{"image_model", "image_model_fallbacks"} {
				_, present := defaults[key]
				assert.False(t, present, "FR-06: effective defaults still expose retired key %q", key)
			}
		})
	}
}
