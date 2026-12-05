package systools_test

// Settings #1519 lane B — test-author closures for the CHECK round S rows on
// the set_config tool side (RS-S01-ACCEPT tool half, RS-S01-NAME shared-text
// half, RS-S01-SECTION). These close test GAPS over production code already
// in the release; a red run against the release is NOT the expected result.
//
// Oracles: CA 2026-11-29 option A / S-01 — the refusal is for a write that
// CHANGES gateway.log_level while OMNIPUS_LOG_LEVEL is set; the shared
// sentence (config.LogLevelEnvRefusal) names the variable; a refusal of a
// same-level section write by the older guard must not blame the variable.
import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSettingsRoundSS01Accept_ToolStoresUnrelatedKeyUnderEnvironment closes
// the tool half of RS-S01-ACCEPT: with OMNIPUS_LOG_LEVEL set, set_config on
// an unrelated key is stored — an agent can still save settings.
func TestSettingsRoundSS01Accept_ToolStoresUnrelatedKeyUnderEnvironment(t *testing.T) {
	t.Setenv("OMNIPUS_LOG_LEVEL", "info")
	deps, path := newTestDepsWithRealSave(t)
	cfg := deps.GetCfg()
	cfg.Gateway.LogLevel = "info"
	require.NoError(t, config.SaveConfig(path, cfg))

	result := systools.NewConfigSetTool(deps).Execute(context.Background(), map[string]any{"key": "gateway.port", "value": float64(8081)})
	require.False(t, result.IsError, "S-01: an unrelated key under the variable is stored, not refused: %s", result.ForLLM)

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	var saved struct {
		Gateway struct {
			Port     float64 `json:"port"`
			LogLevel string  `json:"log_level"`
		} `json:"gateway"`
	}
	require.NoError(t, json.Unmarshal(after, &saved))
	assert.Equal(t, float64(8081), saved.Gateway.Port, "S-01: the port is stored")
	assert.Equal(t, "info", saved.Gateway.LogLevel, "S-01: the level is untouched")
	assert.Equal(t, 8081, deps.GetCfg().Gateway.Port, "S-01: the live config takes the port")
}

// sharedLogLevelEnvRefusal pins the shared refusal sentence as a literal,
// per the CA addendum 2026-12-04 22:00Z (coordination commit 2134c78,
// decisions/2026-11-29-ca-1519-log-level-env-override.md): tests must not
// read the sentence from the production constant config.LogLevelEnvRefusal —
// an expectation read from the constant passes by construction and cannot
// fail when the wording breaks (CHECK mutant O01 left both name rows green).
const sharedLogLevelEnvRefusal = "The log level is set by the OMNIPUS_LOG_LEVEL environment variable, which outranks the saved setting, so nothing was saved. To change the log level, change or remove OMNIPUS_LOG_LEVEL and restart Omnipus."

// TestSettingsRoundSS01Name_ToolResultCarriesTheSharedSentence closes the
// shared-text half of RS-S01-NAME: the part of the tool result that carries
// the shared text must itself name OMNIPUS_LOG_LEVEL (the tool adds its own
// hint beside the text; the hint is not the shared text).
func TestSettingsRoundSS01Name_ToolResultCarriesTheSharedSentence(t *testing.T) {
	t.Setenv("OMNIPUS_LOG_LEVEL", "info")
	assert.Contains(t, config.LogLevelEnvRefusal, "OMNIPUS_LOG_LEVEL",
		"S-01: the shared refusal sentence itself must name the overriding variable")

	deps, path := newTestDepsWithRealSave(t)
	cfg := deps.GetCfg()
	cfg.Gateway.LogLevel = "info"
	require.NoError(t, config.SaveConfig(path, cfg))

	result := systools.NewConfigSetTool(deps).Execute(context.Background(), map[string]any{"key": "gateway.log_level", "value": "debug"})
	require.True(t, result.IsError, "S-01: a changed level under the variable is refused")
	assert.Contains(t, result.ForLLM, sharedLogLevelEnvRefusal,
		"S-01: the shared sentence appears verbatim in the result, not only a hint that names the variable")
	assert.Contains(t, result.ForLLM, "OMNIPUS_LOG_LEVEL")
}

// TestSettingsRoundSS01Section_SameLevelRefusalDoesNotNameTheVariable
// closes RS-S01-SECTION: a whole-gateway section write whose log_level
// EQUALS the current one is refused by the older guard anyway; that refusal
// must not name OMNIPUS_LOG_LEVEL — nothing was done to the level.
func TestSettingsRoundSS01Section_SameLevelRefusalDoesNotNameTheVariable(t *testing.T) {
	t.Setenv("OMNIPUS_LOG_LEVEL", "info")
	deps, path := newTestDepsWithRealSave(t)
	cfg := deps.GetCfg()
	cfg.Gateway.LogLevel = "info"
	require.NoError(t, config.SaveConfig(path, cfg))
	before, err := os.ReadFile(path)
	require.NoError(t, err)

	raw, err := json.Marshal(cfg.Gateway)
	require.NoError(t, err)
	var section map[string]any
	require.NoError(t, json.Unmarshal(raw, &section))
	section["log_level"] = "info" // the same level the gateway already runs

	result := systools.NewConfigSetTool(deps).Execute(context.Background(), map[string]any{"key": "gateway", "value": section})
	require.True(t, result.IsError, "the older section guard still refuses the write: %s", result.ForLLM)
	assert.NotContains(t, result.ForLLM, "OMNIPUS_LOG_LEVEL",
		"S-01: a refusal of a same-level section write must not blame the env variable")

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, before, after, "S-01: the refused write stores nothing")
}
