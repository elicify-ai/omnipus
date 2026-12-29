package gateway

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
)

func TestProviderRemovalIgnoresRetiredImageSettings(t *testing.T) {
	for _, name := range []string{"old settings only", "new pair alongside old settings"} {
		t.Run(name, func(t *testing.T) {
			cfg := laneB2ImageProviderDeleteConfig()
			cfg.Version = config.CurrentVersion
			var want []gen.ProviderDependent
			if name == "old settings only" {
				cfg.Agents.Defaults.ImageCreationModel = nil
			} else {
				want = []gen.ProviderDependent{{Id: "agents.defaults.image_creation_model", Name: "Image model", Role: "image"}}
			}
			api, home, _ := newProviderDeleteAPI(t, cfg)
			t.Cleanup(api.credStore.Close)
			require.NoError(t, api.credStore.Set("openrouter_API_KEY", "fixture-only-router-key"))
			legacy := map[string]any{
				"image_model":           "openrouter/auto",
				"image_model_fallbacks": []any{"openrouter/auto", "anthropic/claude-sonnet-4.6"},
			}
			_, err := config.UpdateConfigFile(api.configPath(), func(doc map[string]any) error {
				defaults := ensureMap(doc, "agents", "defaults")
				for key, value := range legacy {
					defaults[key] = value
				}
				return nil
			})
			require.NoError(t, err)
			loaded, err := config.LoadConfig(api.configPath())
			require.NoError(t, err, "an upgraded config can still be loaded")
			require.Equal(t, cfg.Agents.Defaults.ImageCreationModel, loaded.Agents.Defaults.ImageCreationModel)
			api.agentLoop.SwapConfig(loaded)
			imageDeps := func(all []gen.ProviderDependent) []gen.ProviderDependent {
				var rows []gen.ProviderDependent
				for _, item := range all {
					if item.Role == "image" {
						rows = append(rows, item)
					}
				}
				return rows
			}
			assert.Equal(t, want, imageDeps(computeProviderDependents(loaded, "openrouter")))
			w := doProviderDelete(t, api, "openrouter", "", nil, true)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			var removal gen.ProviderDeleteResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &removal))
			require.True(t, removal.Deleted)
			assert.Equal(t, want, imageDeps(removal.Dependents), "only the new pair can appear in removal dependencies")
			require.NotContains(t, diskProviderIDs(t, home), "openrouter")
			defaults := ensureMap(diskConfig(t, home), "agents", "defaults")
			for key, wantValue := range legacy {
				assert.Equal(t, wantValue, defaults[key], "removal must leave %s unchanged", key)
			}
			assert.NotContains(t, defaults, "image_creation_model")
			reopened, err := config.LoadConfig(api.configPath())
			require.NoError(t, err, "the config remains loadable after removing a provider named only by retired settings")
			assert.Nil(t, reopened.Agents.Defaults.ImageCreationModel)
		})
	}
}
