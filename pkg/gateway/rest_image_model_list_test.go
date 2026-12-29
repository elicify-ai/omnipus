package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/stretchr/testify/require"
)

const (
	laneB2ListChatGPT = `{"provider":"openai-chatgpt","name":"ChatGPT","list_failed":false,"models":[{"id":"gpt-image-2","name":"ChatGPT images","can_change":true}]}`
	laneB2ListMiniMax = `{"provider":"minimax-coding-plan","name":"MiniMax Token Plan (minimax.io)","list_failed":false,"models":[{"id":"MiniMax-H3-Image","name":"MiniMax-H3-Image","can_change":true}]}`
)

func laneB2ImageModelListJSON(routerList string, failed bool, fixed ...string) string {
	openRouter := `{"provider":"openrouter","name":"OpenRouter","list_failed":false,"models":` + routerList + `}`
	if failed {
		openRouter = strings.Replace(openRouter, `"list_failed":false`, `"list_failed":true`, 1)
	}
	return `{"groups":[` + strings.Join(append([]string{openRouter}, fixed...), ",") + `]}`
}

// FR-08 / T-08: managed connections must be measured and available.
// Compare the whole registered response for the configured fixture rows,
// including ordering, false/absent flags, and [] rather than null. The fixture
// is not an inventory of everything the product can offer.
func TestLaneB22310RegisteredImageModelsShowExactlyTheEligibleGroups(t *testing.T) {
	const proxy = "http://proxy-for-image-list.example.invalid:3128"
	router := laneB2ImageProvider("openrouter", "chat-route", laneB2OpenRouterRef)
	router.Proxy = proxy
	f := newLaneB2ImageREST(t, []*config.ModelConfig{
		laneB2ImageProvider("minimax-coding-plan", "MiniMax-M3", laneB2MiniMaxRef),
		{Provider: "openai-chatgpt", Model: "gpt-5.4", AuthMethod: config.AuthMethodSignIn}, router,
	}, laneB2OpenRouterRef, laneB2MiniMaxRef)
	require.NoError(t, f.api.credStore.Set(credentials.OAuthEntryName("openai"), `{"access_token":"image-list-fixture-only"}`))
	var asked []string
	f.api.imageModels = providers.NewImageModels(func(_ context.Context, gotProxy string) ([]images.Model, error) {
		asked = append(asked, gotProxy)
		switch len(asked) {
		case 1:
			return []images.Model{
				{ID: "fixture/unclear", Name: "Unknown capability"},
				{ID: "recraft/recraft-v2", Name: "Recraft: Recraft V2", CanChange: new(false)},
			}, nil
		case 2:
			return nil, errors.New("fixture image list failed")
		default:
			return []images.Model{}, nil
		}
	})
	f.requireRoute(t, laneB2ImageModelsPath)
	for _, tc := range []struct {
		method string
		status int
		bypass bool
	}{
		{http.MethodGet, http.StatusUnauthorized, false},
		{http.MethodGet, http.StatusServiceUnavailable, true},
		{http.MethodPost, http.StatusMethodNotAllowed, false},
	} {
		w := f.do(tc.method, laneB2ImageModelsPath, "", tc.method == http.MethodPost, tc.bypass)
		require.Equal(t, tc.status, w.Code, w.Body.String())
		require.Empty(t, asked, "refusal must precede any OpenRouter ask")
	}

	const createOnly, unknown = "recraft/recraft-v2", "fixture/unclear"
	caps := f.api.imageModels
	require.Nil(t, caps.CanChange("openrouter", createOnly))
	fetch := func(want string) gen.ImageModelList {
		t.Helper()
		w := f.request(http.MethodGet, laneB2ImageModelsPath, "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.JSONEq(t, want, w.Body.String())
		var got gen.ImageModelList
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		return got
	}
	fetch(laneB2ImageModelListJSON(`[{"id":"fixture/unclear","name":"Unknown capability"},{"id":"recraft/recraft-v2","name":"Recraft: Recraft V2","can_change":false}]`, false, laneB2ListChatGPT, laneB2ListMiniMax))
	require.Equal(t, []string{proxy}, asked)
	require.Equal(t, new(false), caps.CanChange("openrouter", createOnly))
	require.Nil(t, caps.CanChange("openrouter", unknown))
	require.Nil(t, caps.CanChange("openrouter", "fixture/not-listed"))
	require.Equal(t, new(true), caps.CanChange("minimax-coding-plan", "MiniMax-H3-Image"))
	require.Nil(t, caps.CanChange("minimax-coding-plan", "fixture/not-listed"))

	sink := filepath.Join(t.TempDir(), "image-model-list.log")
	level := logger.GetLevel()
	logger.SetLevel(logger.INFO)
	t.Cleanup(func() { logger.SetLevel(level) })
	require.NoError(t, logger.EnableFileLogging(sink))
	t.Cleanup(logger.DisableFileLogging)
	logger.WarnCF("providers", "image fixture log capture control", nil)
	fetch(laneB2ImageModelListJSON(`[]`, true, laneB2ListChatGPT, laneB2ListMiniMax))
	require.Equal(t, []string{proxy, proxy}, asked)
	require.Nil(t, caps.CanChange("openrouter", createOnly), "real list failure removes stale capability")
	// S-29: the list is advisory. A typed id remains saveable, with no
	// second load. This does not check the browser label.
	const typed = "typed/while-list-unavailable"
	w := f.request(http.MethodPut, laneB2ImageModelPath, laneB2ImagePutBody(t, "openrouter", typed))
	laneB2ImageExpectModel(t, w, "openrouter", typed, "ready", "")
	f.expectDisk(t, "openrouter", typed)
	require.Nil(t, caps.CanChange("openrouter", typed))
	require.Equal(t, []string{proxy, proxy}, asked, "typing an id must not trigger another load")

	fetch(laneB2ImageModelListJSON(`[]`, false, laneB2ListChatGPT, laneB2ListMiniMax))
	require.Equal(t, []string{proxy, proxy, proxy}, asked)
	data, err := os.ReadFile(sink)
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(data), "image fixture log capture control"))
	require.Equal(t, 1, strings.Count(string(data), "fixture image list failed"), "only the real loading error is logged, once")

	require.NoError(t, f.api.credStore.Delete(laneB2OpenRouterRef))
	fetch(`{"groups":[` + laneB2ListChatGPT + `,` + laneB2ListMiniMax + `]}`)
	require.Equal(t, []string{proxy, proxy, proxy}, asked, "signed-out OpenRouter must not load")
}

func TestLaneB22310ImageModelListDoesNotAskOpenRouterWhenAwayOrUnselected(t *testing.T) {
	for _, test := range []string{"only fixed provider", "unknown filter", "own address", "not configured"} {
		t.Run(test, func(t *testing.T) {
			router := laneB2ImageProvider("openrouter", "chat", laneB2OpenRouterRef)
			rows := []*config.ModelConfig{laneB2ImageProvider("minimax-coding-plan", "MiniMax-M3", laneB2MiniMaxRef)}
			if test != "not configured" {
				rows = append(rows, router)
			}
			filter := ""
			want := `{"groups":[` + laneB2ListMiniMax + `]}`
			switch test {
			case "own address":
				router.APIBase, router.Protocol = "https://own-router.example.invalid/v1", "openai-compatible"
			case "only fixed provider":
				filter = "minimax-coding-plan"
			case "unknown filter":
				filter, want = "unknown", `{"groups":[]}`
			}
			f := newLaneB2ImageREST(t, rows, laneB2OpenRouterRef, laneB2MiniMaxRef)
			asked := 0
			f.api.imageModels = providers.NewImageModels(func(context.Context, string) ([]images.Model, error) {
				asked++
				return []images.Model{{ID: "fixture/router-positive-control", Name: "Would have loaded"}}, nil
			})
			list := f.api.imageModels.List(t.Context(), f.api.agentLoop.GetConfig(), f.api.credStore, filter)
			raw, err := json.Marshal(list)
			require.NoError(t, err)
			require.JSONEq(t, want, string(raw))
			require.Zero(t, asked, test)
		})
	}
}
