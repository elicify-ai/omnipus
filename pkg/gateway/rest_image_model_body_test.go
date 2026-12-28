package gateway

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

func TestImageModelSettingsRejectASecondJSONValue(t *testing.T) {
	const provider, old, next = "openrouter", "typed/current-picture-model", "typed/next-picture-model"
	f := newLaneB2ImageREST(t, []*config.ModelConfig{laneB2ImageProvider(provider, "chat-route", laneB2OpenRouterRef)}, laneB2OpenRouterRef)
	f.requireRoute(t, laneB2ImageModelPath)
	put := func(model string) string { return laneB2ImagePutBody(t, provider, model) }
	laneB2ImageExpectModel(t, f.request(http.MethodPut, laneB2ImageModelPath, put(next)+"\n\t "), provider, next, "ready", "")
	f.expectDisk(t, provider, next)
	require.Equal(t, &config.ImageCreationModel{Provider: provider, Model: next}, f.api.agentLoop.GetConfig().Agents.Defaults.ImageCreationModel,
		"the same pair is accepted with only trailing whitespace")
	laneB2ImageExpectModel(t, f.request(http.MethodPut, laneB2ImageModelPath, put(old)), provider, old, "ready", "")
	before := f.raw(t)

	w := f.request(http.MethodPut, laneB2ImageModelPath, put(next)+"\nnull")
	assert.Equal(t, http.StatusBadRequest, w.Code, "one complete settings object followed by null is not a settings request")
	assert.Equal(t, before, f.raw(t), "rejection leaves the stored configuration unchanged")
	assert.Equal(t, &config.ImageCreationModel{Provider: provider, Model: old}, f.api.agentLoop.GetConfig().Agents.Defaults.ImageCreationModel,
		"rejection leaves the running image model unchanged")
}
