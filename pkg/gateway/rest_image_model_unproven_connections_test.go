package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// FR-08 / S-44. This fixture uses one
// connected provider with no image offer and one eligible control. Its
// assertions are independent of any other providers added to the offer table.
func TestLaneB22310UnprovenImageConnectionIsMissingAndRefused(t *testing.T) {
	const provider, model = "anthropic", "anthropic-fixture-model"
	const chosen, ref = "fixture/known-image", "B2_IMAGES_UNPROVEN_KEY_FIXTURE"
	var requests atomic.Int32
	edge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(edge.Close)
	probe, err := edge.Client().Get(edge.URL)
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, probe.StatusCode)
	require.NoError(t, probe.Body.Close())
	require.EqualValues(t, 1, requests.Load(), "instrument: requests to the configured endpoint are observable")
	row := laneB2ImageProvider(provider, model, ref)
	row.APIBase, row.Protocol = edge.URL, string(catalog.ProtocolOllama)
	f := newLaneB2ImageREST(t, []*config.ModelConfig{row,
		laneB2ImageProvider("openrouter", "router-chat-fixture", laneB2OpenRouterRef),
	}, ref, laneB2OpenRouterRef)
	// Use the local catalogue protocol so the measured loopback endpoint is
	// the original address, not an override that would itself cause refusal.
	document := fmt.Sprintf(`{"schema_version":"2.0.0","version":"v2026.12.28","updated_at":"2026-12-28T00:00:00Z","source":"models.dev@0123456789abcdef0123456789abcdef01234567","default_resize_limits":{"long_edge_px":7680,"max_bytes":10485760},"providers":[{"id":"anthropic","name":"Anthropic","company":"Anthropic","api":%q,"protocol":%q,"tier":"standard","env":["ANTHROPIC_API_KEY"],"auth_methods":["api_key"],"models":[]}]}`, edge.URL, row.Protocol)
	localCatalog, err := catalog.NewCatalog([]byte(document))
	require.NoError(t, err)
	installProbeCatalog(t, localCatalog)
	require.Equal(t, images.ProviderFacts{Configured: true, Connected: true},
		providers.ImageProviderFacts(f.api.agentLoop.GetConfig(), f.api.credStore, provider),
		"fixture must be connected and use its original address")
	f.requireRoute(t, laneB2ImageModelsPath)
	f.requireRoute(t, laneB2ImageModelPath)
	loads := 0
	f.api.imageModels = providers.NewImageModels(func(context.Context, string) ([]images.Model, error) {
		loads++
		return []images.Model{{ID: chosen, Name: "Image fixture"}}, nil
	})

	t.Run("absent despite having a key", func(t *testing.T) {
		w := f.request(http.MethodGet, laneB2ImageModelsPath, "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.JSONEq(t, laneB2ImageModelListJSON(`[{"id":"fixture/known-image","name":"Image fixture"}]`, false), w.Body.String())
		require.Equal(t, 1, loads)
		require.EqualValues(t, 1, requests.Load(), "no provider request beyond the instrument's control")
	})

	first := f.request(http.MethodPut, laneB2ImageModelPath, laneB2ImagePutBody(t, "openrouter", chosen))
	laneB2ImageExpectModel(t, first, "openrouter", chosen, "ready", "")
	f.expectDisk(t, "openrouter", chosen)
	before := f.raw(t)
	beforeLoad := loads
	const refusal = "provider cannot make pictures"
	t.Run("PUT refuses without saving", func(t *testing.T) {
		w := f.request(http.MethodPut, laneB2ImageModelPath, laneB2ImagePutBody(t, provider, model))
		e := laneB2ImageError(t, w, http.StatusBadRequest)
		require.Equal(t, new("provider"), e.Field)
		require.Equal(t, refusal, e.Error)
		require.Equal(t, before, f.raw(t))
		laneB2ImageExpectModel(t, f.request(http.MethodGet, laneB2ImageModelPath, ""), "openrouter", chosen, "ready", "")
		require.EqualValues(t, 1, requests.Load())
	})
	t.Run("set_config refuses without saving", func(t *testing.T) {
		set := laneB2RegisteredImageTool(t, f.wireTools(), "set_config")
		args := laneB2SetConfigArgs(laneB2ImagePairKey, map[string]any{"provider": provider, "model": model})
		laneB2ExpectImageToolRefusal(t, set.Execute(t.Context(), args), refusal)
		require.Equal(t, before, f.raw(t))
		laneB2ImageExpectModel(t, f.request(http.MethodGet, laneB2ImageModelPath, ""), "openrouter", chosen, "ready", "")
		require.EqualValues(t, 1, requests.Load())
	})
	require.Equal(t, beforeLoad, loads, "neither writer must reload the models list")
	f.expectAudit(t, []string{"", "", "openrouter", chosen})
	t.Run("tool refuses a hand-edited choice", func(t *testing.T) {
		laneB2ExpectNoImageForManuallyWrittenPair(t, f, provider, model)
		require.EqualValues(t, 1, requests.Load(), "no provider request beyond the instrument's control")
	})
}

func laneB2ExpectNoImageForManuallyWrittenPair(t *testing.T, f *laneB2ImageRESTFixture, provider, model string) {
	t.Helper()
	// Bypass both public writers: actually put the pair in config.json, then
	// load it normally and pass its contents to the real tool. The product
	// registration of those dependencies is not exercised here.
	var document map[string]any
	require.NoError(t, json.Unmarshal(f.raw(t), &document))
	agents, ok := document["agents"].(map[string]any)
	require.True(t, ok)
	defaults, ok := agents["defaults"].(map[string]any)
	require.True(t, ok)
	defaults["image_creation_model"] = map[string]any{"provider": provider, "model": model}
	file, err := json.Marshal(document)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.api.configPath(), file, 0o600))
	saved, err := config.LoadConfig(f.api.configPath())
	require.NoError(t, err)
	require.Equal(t, &config.ImageCreationModel{Provider: provider, Model: model}, saved.Agents.Defaults.ImageCreationModel)
	require.Equal(t, images.ProviderFacts{Configured: true, Connected: true}, providers.ImageProviderFacts(saved, f.api.credStore, provider))
	before := f.raw(t)
	var callerBuilds, records int
	dir := t.TempDir()
	image := tools.NewCreateImageTool(tools.CreateImageDeps{
		AgentHome: dir,
		Setting:   func() *config.ImageCreationModel { return saved.Agents.Defaults.ImageCreationModel },
		Facts:     func(id string) images.ProviderFacts { return providers.ImageProviderFacts(saved, f.api.credStore, id) },
		Caller: func(string, func() error) (images.Caller, error) {
			callerBuilds++
			return nil, errors.New("fixture: a refused connection must never reach caller construction")
		},
		Record: func(context.Context, tools.ImageCall) error { records++; return nil },
	})
	result := image.Execute(tools.WithTurnWorkspaceDir(t.Context(), dir), map[string]any{"prompt": "Draw a red boat"})
	require.Zero(t, callerBuilds, "must refuse before reaching the paid edge")
	require.Zero(t, records)
	require.True(t, result.IsError)
	require.Nil(t, result.CreatedPicture)
	var failure gen.ImageFailed
	require.NoError(t, json.Unmarshal([]byte(result.ForLLM), &failure))
	require.Equal(t, "image_failed", failure.Error)
	require.Equal(t, "create_image", failure.Tool)
	require.Equal(t, "not_set_up", failure.Kind)
	require.Equal(t, "No picture was requested. Tell the user what to do. Settings, Providers, Image model.", failure.Message)
	reason := strings.ToLower(failure.Reason)
	require.Contains(t, reason, provider, "the refusal names the actual unsupported connection")
	require.Contains(t, reason, "cannot make pictures", "S-44: explain unsupported picture capability")
	require.Equal(t, before, f.raw(t), "refusing a hand-edited pair must not rewrite the file")
}
