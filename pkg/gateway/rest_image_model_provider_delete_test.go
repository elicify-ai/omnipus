package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/stretchr/testify/require"
)

const laneB2DeletePictureID = "typed/keep-unless-owner-is-deleted"

func laneB2ImageProviderDeleteConfig() *config.Config {
	cfg := providerDeleteBaseConfig(config.DefaultModel{Provider: "anthropic", Model: "claude-sonnet-4.6"},
		[]*config.ModelConfig{deleteTestOpenrouterRow(), deleteTestAnthropicRow(), laneB2ImageProvider("minimax-coding-plan", "MiniMax-M3", laneB2MiniMaxRef)})
	cfg.Agents.Defaults.ImageCreationModel = &config.ImageCreationModel{Provider: "openrouter", Model: laneB2DeletePictureID}
	return cfg
}

// T-07 / S-29: check the real advisory response independently of the
// delete's clearing assertion, so a missing dialog warning can't mask a stale pair.
func TestLaneB22310ProviderListNamesTheImageModelDependent(t *testing.T) {
	api, _, _ := newProviderDeleteAPI(t, laneB2ImageProviderDeleteConfig())
	require.NoError(t, api.credStore.Set("openrouter_API_KEY", "fixture-only-router-key"))
	r := httptest.NewRequest(http.MethodGet, "/api/v1/providers", nil)
	ctx := context.WithValue(r.Context(), ctxkey.ConfigContextKey{}, api.agentLoop.GetConfig())
	ctx = context.WithValue(ctx, UserContextKey{}, &config.UserConfig{Username: "admin"})
	w := httptest.NewRecorder()
	api.HandleProviders(w, r.WithContext(ctx))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var rows []gen.Provider
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &rows))
	seen := map[string][]gen.ProviderDependent{}
	for _, row := range rows {
		picks := []gen.ProviderDependent{}
		for _, dependent := range row.Dependents {
			if dependent.Role == "image" || dependent.Id == laneB2ImagePairKey {
				picks = append(picks, dependent)
			}
		}
		seen[row.Id] = picks
	}
	require.Equal(t, map[string][]gen.ProviderDependent{
		"openrouter": {{Id: laneB2ImagePairKey, Name: "Image model", Role: "image"}},
		"anthropic":  {}, "minimax-coding-plan": {},
	}, seen)
}

func laneB2RequireDeletePair(t *testing.T, api *restAPI, home string, exists bool) {
	t.Helper()
	agents, ok := diskConfig(t, home)["agents"].(map[string]any)
	require.True(t, ok, "config.json must hold an agents object")
	defaults, ok := agents["defaults"].(map[string]any)
	require.True(t, ok, "config.json must hold an agents.defaults object")
	live := api.agentLoop.GetConfig().Agents.Defaults.ImageCreationModel
	if exists {
		require.Equal(t, map[string]any{"provider": "openrouter", "model": laneB2DeletePictureID}, defaults["image_creation_model"])
		require.Equal(t, &config.ImageCreationModel{Provider: "openrouter", Model: laneB2DeletePictureID}, live)
	} else {
		require.NotContains(t, defaults, "image_creation_model", "the provider and its image pair disappear from the same config write")
		require.Nil(t, live, "a removed provider's image model must not remain in active configuration")
	}
}

func TestLaneB22310ProviderDeleteOnlyClearsTheMatchingPairInItsConfigWrite(t *testing.T) {
	api, home, auditDir := newProviderDeleteAPI(t, laneB2ImageProviderDeleteConfig())
	require.NoError(t, api.credStore.Set("openrouter_API_KEY", "fixture-only-router-key"))
	require.NoError(t, api.credStore.Set(laneB2MiniMaxRef, "fixture-only-minimax-key"))
	laneB2RequireDeletePair(t, api, home, true)

	other := doProviderDelete(t, api, "minimax-coding-plan", "", nil, true)
	require.Equal(t, http.StatusOK, other.Code, other.Body.String())
	require.Equal(t, true, deleteRespBody(t, other)["deleted"])
	require.NotContains(t, diskProviderIDs(t, home), "minimax-coding-plan")
	laneB2RequireDeletePair(t, api, home, true)
	expectImageWriterAudit(t, auditDir)

	// Existing write-boundary seam: it fires before step 2 can change the
	// file. Both the provider and the matching image pair must survive.
	before := diskConfig(t, home)
	previousHook := testHookProviderDeleteConfigWrite
	t.Cleanup(func() { testHookProviderDeleteConfigWrite = previousHook })
	testHookProviderDeleteConfigWrite = func() error { return errors.New("fixture: provider config write could not start") }
	refused := doProviderDelete(t, api, "openrouter", "", nil, true)
	require.Equal(t, http.StatusInternalServerError, refused.Code, refused.Body.String())
	require.Equal(t, false, deleteRespBody(t, refused)["deleted"])
	require.Equal(t, before, diskConfig(t, home), "a failed delete must not clear the pair in a separate write")
	laneB2RequireDeletePair(t, api, home, true)
	require.Equal(t, 1, countAuditEvents(t, auditDir, "provider.deleted"))
	expectImageWriterAudit(t, auditDir)

	testHookProviderDeleteConfigWrite = previousHook
	removed := doProviderDelete(t, api, "openrouter", "", nil, true)
	require.Equal(t, http.StatusOK, removed.Code, removed.Body.String())
	require.Equal(t, true, deleteRespBody(t, removed)["deleted"])
	require.Equal(t, []string{"anthropic"}, diskProviderIDs(t, home))
	laneB2RequireDeletePair(t, api, home, false)
	require.Equal(t, 2, countAuditEvents(t, auditDir, "provider.deleted"))
	expectImageWriterAudit(t, auditDir,
		imageWriterAudit{[2]string{"openrouter", laneB2DeletePictureID}, [2]string{}, testClientIP(t)},
	)
}
