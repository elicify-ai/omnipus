package systools_test

// S-01: Chief Architect 2026-11-29 option A. A tool cannot report Saved
// for a level overridden by the environment. Real tool + disk persistence.
import (
	"context"
	"encoding/json"
	"os"
	"testing"

	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSettingsSweepS01SetConfigRefusesEnvironmentLogLevel(t *testing.T) {
	for _, key := range []string{"gateway.log_level", "gateway"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv("OMNIPUS_LOG_LEVEL", "info")
			deps, path := newTestDepsWithRealSave(t)
			cfg := deps.GetCfg()
			cfg.Gateway.LogLevel = "info"
			require.NoError(t, cfgfile.Save(path, cfg))
			before, err := os.ReadFile(path)
			require.NoError(t, err)
			liveBefore, err := json.Marshal(deps.GetCfg())
			require.NoError(t, err)
			var value any = "debug"
			if key == "gateway" {
				raw, marshalErr := json.Marshal(cfg.Gateway)
				require.NoError(t, marshalErr)
				var parent map[string]any
				require.NoError(t, json.Unmarshal(raw, &parent))
				parent["log_level"] = "warn"
				parent["port"] = float64(8081)
				value = parent
			}
			result := systools.NewConfigSetTool(deps).Execute(context.Background(), map[string]any{"key": key, "value": value})
			assert.True(t, result.IsError, "S-01: set_config must refuse the env-controlled change, not report success: %s", result.ForLLM)
			assert.Contains(t, result.ForLLM, "OMNIPUS_LOG_LEVEL", "S-01: a refusal must name the overriding variable")
			after, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, before, after, "S-01: no write, even for gateway parent/sibling mutation")
			liveAfter, err := json.Marshal(deps.GetCfg())
			require.NoError(t, err)
			assert.Equal(t, liveBefore, liveAfter, "S-01: no live mutation on refusal")
		})
	}
}
