package systools

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// local-models-in-chat-spec.md row 9 (FR-8): use the real persisted agent and
// public get_agent result, not a second invocation of the model resolver.
func TestLocalModelChain_GetAgentOffersExplicitLocalModel(t *testing.T) {
	const id = "local-chain-test"
	const provider = "ollama"
	const model = "installed-but-unlisted"

	for _, tc := range []struct {
		name, pin string
		offered   bool
	}{
		{name: "explicit_local_pair", pin: provider, offered: true},
		{name: "bare_model_keeps_previous_report", offered: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			cfg := config.DefaultConfig()
			cfg.Providers = []*config.ModelConfig{{Provider: provider, Protocol: "ollama", APIBase: "http://127.0.0.1:11434/v1",
				Model: "other-configured-model", Models: []string{"other-configured-model"}}}
			// With the same local provider as agent default, the bare-model
			// report still must not give an unlisted model the explicit-pair exception.
			cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Provider: provider, Model: "other-configured-model"}
			_, err := agentstore.New(home).CreateState(id, &config.AgentConfig{
				ID: id, Name: "Local chain test", Type: config.AgentTypeCustom,
				Model: &config.AgentModelConfig{Provider: tc.pin, Primary: model},
			}, "Fixture soul")
			require.NoError(t, err)
			out := fix1GetChain(t, &Deps{Home: home, GetCfg: func() *config.Config { return cfg }}, id)
			rows, ok := out["model_chain"].([]any)
			require.True(t, ok, "get_agent includes the effective chain")
			require.Len(t, rows, 1, "there is only a primary model")
			primary, ok := rows[0].(map[string]any)
			require.True(t, ok, "primary chain entry is an object")
			assert.Equal(t, "primary", primary["position"])
			assert.Equal(t, provider, primary["provider"])
			assert.Equal(t, model, primary["model"])
			assert.Equal(t, true, primary["provider_configured"])
			assert.Equal(t, tc.offered, primary["model_offered"])
			if tc.offered {
				assert.NotContains(t, primary, "warning", "get_agent must not label a usable local model as unavailable")
			} else {
				assert.Equal(t, `primary model "installed-but-unlisted" is not offered by provider "ollama"`, primary["warning"],
					"without a provider pin, preserve the unlisted-model warning")
			}
		})
	}
}
