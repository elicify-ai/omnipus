package gateway

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
)

func TestImageModelListReturnsAllSixConnectedProvidersInPickerOrder(t *testing.T) {
	const openaiRef, googleRef, minimaxRef = "IMAGES_DIRECT_OPENAI_FIXTURE", "IMAGES_DIRECT_GOOGLE_FIXTURE", "IMAGES_DIRECT_MINIMAX_FIXTURE"
	// Use a different stored order from the picker order in the connection table.
	f := newLaneB2ImageREST(t, []*config.ModelConfig{
		laneB2ImageProvider("google", "gemini-nano-banana-3", googleRef),
		laneB2ImageProvider("minimax", "MiniMax-H3-Image", minimaxRef),
		laneB2ImageProvider("openai", "gpt-image-2.6-flare", openaiRef),
		laneB2ImageProvider("minimax-coding-plan", "MiniMax-M3", laneB2MiniMaxRef),
		{Provider: "openai-chatgpt", Model: "gpt-5.4", AuthMethod: config.AuthMethodSignIn},
		laneB2ImageProvider("openrouter", "chat-route", laneB2OpenRouterRef),
	}, laneB2OpenRouterRef, laneB2MiniMaxRef, openaiRef, googleRef, minimaxRef)
	require.NoError(t, f.api.credStore.Set(credentials.OAuthEntryName("openai"), `{"access_token":"image-list-fixture-only"}`))
	loads := 0
	f.api.imageModels = providers.NewImageModels(func(context.Context, string) ([]images.Model, error) {
		loads++
		if loads > 1 {
			return nil, errors.New("fixture live list unavailable")
		}
		return []images.Model{
			{ID: "fixture/create-only", Name: "A create-only model", CanChange: new(false)},
			{ID: "fixture/unknown", Name: "An unknown capability model"},
		}, nil
	})
	f.requireRoute(t, laneB2ImageModelsPath)
	// Connection names and order: spec "Connection names and limits".
	// Fixed choices: docs/providers-and-models.md, "Image model".
	fixed := []string{
		laneB2ListChatGPT,
		laneB2ListMiniMax,
		`{"provider":"openai","name":"OpenAI","list_failed":false,"models":[
			{"id":"gpt-image-2.6-flare","name":"gpt-image-2.6-flare","can_change":true},
			{"id":"gpt-image-2.6-sunburst","name":"gpt-image-2.6-sunburst","can_change":true},
			{"id":"gpt-image-2.5-flare","name":"gpt-image-2.5-flare","can_change":true},
			{"id":"gpt-image-2.5-sunburst","name":"gpt-image-2.5-sunburst","can_change":true}]}`,
		`{"provider":"google","name":"Google","list_failed":false,"models":[
			{"id":"gemini-nano-banana-3","name":"Nano Banana 3","can_change":true},
			{"id":"gemini-nano-banana-2.1","name":"Nano Banana 2.1","can_change":true},
			{"id":"gemini-3.1-flash-lite-image","name":"Nano Banana 2 Lite","can_change":true},
			{"id":"gemini-3-pro-image","name":"Nano Banana Pro","can_change":true}]}`,
		`{"provider":"minimax","name":"MiniMax (minimax.io)","list_failed":false,"models":[
			{"id":"MiniMax-H3-Image","name":"MiniMax-H3-Image","can_change":true}]}`,
	}
	const dynamic = `[{"id":"fixture/create-only","name":"A create-only model","can_change":false},{"id":"fixture/unknown","name":"An unknown capability model"}]`
	w := f.request(http.MethodGet, laneB2ImageModelsPath, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.JSONEq(t, laneB2ImageModelListJSON(dynamic, false, fixed...), w.Body.String())

	w = f.request(http.MethodGet, laneB2ImageModelsPath, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.JSONEq(t, laneB2ImageModelListJSON(`[]`, true, fixed...), w.Body.String(), "failure of the live list must not affect any fixed group")
	require.Equal(t, 2, loads)

	require.NoError(t, f.api.credStore.Delete(googleRef))
	w = f.request(http.MethodGet, laneB2ImageModelsPath, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	withoutGoogle := []string{fixed[0], fixed[1], fixed[2], fixed[4]}
	require.JSONEq(t, laneB2ImageModelListJSON(`[]`, true, withoutGoogle...), w.Body.String(), "the Google row is offered only when connected")
	require.Equal(t, 3, loads, "the eligible live group is refreshed on each list request")
}
