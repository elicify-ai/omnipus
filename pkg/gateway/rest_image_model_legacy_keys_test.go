package gateway

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

func TestImageModelSettingsSavePreservesRetiredKeysInAnOldFile(t *testing.T) {
	const provider, model = "openrouter", "typed/new-picture"
	f := newLaneB2ImageREST(t, []*config.ModelConfig{laneB2ImageProvider(provider, "chat-route", laneB2OpenRouterRef)}, laneB2OpenRouterRef)
	f.requireRoute(t, laneB2ImageModelPath)
	path := f.api.configPath()
	legacy := map[string]any{
		"image_model":           "old-model",
		"image_model_fallbacks": []any{"old-two", "old-three"},
	}
	_, err := config.UpdateConfigFile(path, func(doc map[string]any) error {
		defaults := ensureMap(doc, "agents", "defaults")
		for key, value := range legacy {
			defaults[key] = value
		}
		return nil
	})
	require.NoError(t, err)
	loaded, err := config.LoadConfig(path)
	require.NoError(t, err, "both retired keys can be read from an upgraded file")
	require.Nil(t, loaded.Agents.Defaults.ImageCreationModel, "neither key chooses the active image model")
	f.api.agentLoop.SwapConfig(loaded)
	f.expectDisk(t, "", "")

	body := laneB2ImagePutBody(t, provider, model)
	laneB2ImageExpectModel(t, f.request(http.MethodPut, laneB2ImageModelPath, body), provider, model, "ready", "")
	f.expectDisk(t, provider, model)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(f.raw(t), &doc))
	defaults := ensureMap(doc, "agents", "defaults")
	for key, value := range legacy {
		require.Equal(t, value, defaults[key], "saving the new pair leaves %s unchanged", key)
	}
	reopened, err := config.LoadConfig(path)
	require.NoError(t, err)
	require.Equal(t, &config.ImageCreationModel{Provider: provider, Model: model}, reopened.Agents.Defaults.ImageCreationModel)
}
