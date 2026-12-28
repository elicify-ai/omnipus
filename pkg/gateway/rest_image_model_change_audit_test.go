package gateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	imageAuditPerson = "picture-settings-user"
	imageAuditSource = "192.0.2.233"
)

func imageAuditRequest(method, path, body string, cfg *config.Config) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = imageAuditSource + ":23456"
	r.Header.Set("Content-Type", "application/json")
	ctx := context.WithValue(r.Context(), ctxkey.ConfigContextKey{}, cfg)
	return r.WithContext(context.WithValue(ctx, UserContextKey{}, &config.UserConfig{Username: imageAuditPerson}))
}

func assertImageAuditPair(t *testing.T, entry map[string]any, before, after [2]string, agentID, chatID string) {
	t.Helper()
	require.Equal(t, "allow", entry["decision"])
	wantDetails := map[string]any{
		"old_provider": before[0], "old_model": before[1], "new_provider": after[0], "new_model": after[1],
	}
	if agentID == "" {
		require.Equal(t, imageAuditPerson, entry["user"])
		require.NotContains(t, entry, "agent_id")
		require.NotContains(t, entry, "session_id")
		wantDetails["source_ip"] = imageAuditSource
	} else {
		require.Equal(t, agentID, entry["agent_id"])
		require.Equal(t, chatID, entry["session_id"])
		require.NotContains(t, entry, "user")
	}
	require.Equal(t, wantDetails, entry["details"])
}

func TestImageModelWritesAuditOnlyChangedPairsWithTheOrigin(t *testing.T) {
	const configPath = "/api/v1/config"
	const agentID = "mia"
	a := [2]string{"openrouter", "typed/picture-a"}
	b := [2]string{"minimax-coding-plan", "typed/picture-b"}
	c := [2]string{"openrouter", "typed/picture-c"}
	f := newLaneB2ImageREST(t, []*config.ModelConfig{
		laneB2ImageProvider(a[0], "router-chat", laneB2OpenRouterRef),
		laneB2ImageProvider(b[0], "MiniMax-M3", laneB2MiniMaxRef),
	}, laneB2OpenRouterRef, laneB2MiniMaxRef)
	f.requireRoute(t, laneB2ImageModelPath)
	f.requireRoute(t, configPath)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	_, err := config.UpdateConfigFile(f.api.configPath(), func(doc map[string]any) error {
		ensureMap(doc, "gateway")["users"] = []config.UserConfig{{Username: imageAuditPerson, PasswordHash: "x"}}
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, f.api.refreshConfigAndRewireServices(f.api.configPath()))
	signIn, _ := laneCSeedStoreUser(t, f.api.homePath, imageAuditPerson)
	put := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
		r.RemoteAddr = imageAuditSource + ":23456"
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: signIn})
		r.AddCookie(&http.Cookie{Name: middleware.CSRFCookieNameHTTP, Value: laneCFixtureCSRF})
		r.Header.Set(middleware.CSRFHeaderName, laneCFixtureCSRF)
		r = r.WithContext(context.WithValue(r.Context(), ctxkey.ConfigContextKey{}, f.api.agentLoop.GetConfig()))
		w := httptest.NewRecorder()
		f.reg.mux.ServeHTTP(w, r)
		return w
	}
	pair := func(x [2]string) map[string]any { return map[string]any{"provider": x[0], "model": x[1]} }
	configBody := func(x [2]string) string {
		return laneB2ConfigBody(t, map[string]any{"image_creation_model": pair(x)})
	}
	audits := func() []map[string]any { return readAuditEntries(t, f.audit, laneB2ImageAuditEvent) }
	bad := [2]string{"anthropic", "typed/not-a-picture-provider"}
	require.Empty(t, audits())

	// The dedicated settings writer establishes the first pair.
	bodyA := laneB2ImagePutBody(t, a[0], a[1])
	laneB2ImageExpectModel(t, put(laneB2ImageModelPath, bodyA), a[0], a[1], "ready", "")
	settings := audits()
	require.Len(t, settings, 1)
	assertImageAuditPair(t, settings[0], [2]string{}, a, "", "")
	laneB2ImageExpectModel(t, put(laneB2ImageModelPath, bodyA), a[0], a[1], "ready", "")
	require.Equal(t, settings, audits(), "same Settings pair")
	laneB2ImageError(t, put(laneB2ImageModelPath, laneB2ImagePutBody(t, bad[0], bad[1])), http.StatusBadRequest)
	require.Equal(t, settings, audits(), "refused Settings pair")
	f.expectDisk(t, a[0], a[1])

	// A general settings write changes both fields, once.
	w := put(configPath, configBody(b))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	f.expectDisk(t, b[0], b[1])
	general := audits()
	require.Len(t, general, 2)
	require.Equal(t, settings, general[:1])
	assertImageAuditPair(t, general[1], a, b, "", "")
	w = put(configPath, configBody(b))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, general, audits(), "same general Settings pair")
	laneB2ImageError(t, put(configPath, configBody(bad)), http.StatusBadRequest)
	require.Equal(t, general, audits(), "refused general Settings pair")
	w = put(configPath, `{"gateway":{"port":8083}}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, 8083, f.api.agentLoop.GetConfig().Gateway.Port)
	require.Equal(t, general, audits(), "body that did not touch the pair")
	f.expectDisk(t, b[0], b[1])

	// Use the tool wired by the real gateway registry, with an existing chat.
	set := laneB2RegisteredImageTool(t, f.wireTools(), "set_config")
	chat, err := f.api.agentLoop.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", agentID)
	require.NoError(t, err)
	ctx := tools.WithAgentID(tools.WithToolContext(t.Context(), "webchat", "picture-routing-chat"), agentID)
	ctx = tools.WithTranscriptSessionID(ctx, chat.ID)
	setPair := func(x [2]string) *tools.ToolResult {
		return set.Execute(ctx, laneB2SetConfigArgs(laneB2ImagePairKey, pair(x)))
	}
	applied := setPair(c)
	require.False(t, applied.IsError, applied.ForLLM)
	f.expectDisk(t, c[0], c[1])
	agent := audits()
	require.Len(t, agent, 3)
	require.Equal(t, general, agent[:2])
	assertImageAuditPair(t, agent[2], b, c, agentID, chat.ID)
	same := setPair(c)
	require.False(t, same.IsError, same.ForLLM)
	require.Equal(t, agent, audits(), "same pair from the agent")
	refused := setPair(bad)
	require.True(t, refused.IsError, refused.ForLLM)
	require.Equal(t, agent, audits(), "refused pair from the agent")
	f.expectDisk(t, c[0], c[1])
}

func TestRemovingAProviderAuditsOnlyTheImagePairItClears(t *testing.T) {
	api, home, auditDir := newProviderDeleteAPI(t, laneB2ImageProviderDeleteConfig())
	t.Cleanup(api.credStore.Close)
	require.NoError(t, api.credStore.Set("openrouter_API_KEY", "fixture-only-router-key"))
	require.NoError(t, api.credStore.Set(laneB2MiniMaxRef, "fixture-only-minimax-key"))
	audits := func() []map[string]any { return readAuditEntries(t, auditDir, laneB2ImageAuditEvent) }
	remove := func(provider string) *httptest.ResponseRecorder {
		r := imageAuditRequest(http.MethodDelete, "/api/v1/providers/"+provider, "", api.agentLoop.GetConfig())
		w := httptest.NewRecorder()
		api.HandleProviders(w, isolateRateLimit(t, r))
		return w
	}
	laneB2RequireDeletePair(t, api, home, true)
	other := remove("minimax-coding-plan")
	require.Equal(t, http.StatusOK, other.Code, other.Body.String())
	laneB2RequireDeletePair(t, api, home, true)
	require.Empty(t, audits(), "removing a different provider does not change the pair")

	previous := testHookProviderDeleteConfigWrite
	t.Cleanup(func() { testHookProviderDeleteConfigWrite = previous })
	testHookProviderDeleteConfigWrite = func() error { return errors.New("fixture: provider config write did not start") }
	refused := remove("openrouter")
	require.Equal(t, http.StatusInternalServerError, refused.Code, refused.Body.String())
	laneB2RequireDeletePair(t, api, home, true)
	require.Empty(t, audits(), "a refused removal leaves no image change event")

	testHookProviderDeleteConfigWrite = previous
	removed := remove("openrouter")
	require.Equal(t, http.StatusOK, removed.Code, removed.Body.String())
	laneB2RequireDeletePair(t, api, home, false)
	require.NotContains(t, diskProviderIDs(t, home), "openrouter")
	events := audits()
	require.Len(t, events, 1)
	assertImageAuditPair(t, events[0], [2]string{"openrouter", laneB2DeletePictureID}, [2]string{}, "", "")
	missing := remove("openrouter")
	require.Equal(t, http.StatusNotFound, missing.Code, missing.Body.String())
	require.Equal(t, events, audits(), "repeated removal cannot re-audit the cleared pair")
}
