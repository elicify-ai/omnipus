package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/stretchr/testify/require"
)

const (
	laneB2ImageModelPath   = "/api/v1/providers/image-model"
	laneB2ImageModelsPath  = "/api/v1/providers/image-models"
	laneB2ImageProviderKey = "agents.defaults.image_creation_model.provider"
	laneB2ImageModelKey    = "agents.defaults.image_creation_model.model"
	laneB2ImageAuditEvent  = "provider.image_model.changed"
	laneB2OpenRouterRef    = "B2_IMAGES_OPENROUTER_REF"
	laneB2MiniMaxRef       = "B2_IMAGES_MINIMAX_REF"
	laneB2Bearer           = "b2-image-fixture-bearer"
	laneB2Source           = "192.0.2.231"
)

type laneB2ImageRegistrar struct {
	mux   *http.ServeMux
	exact map[string]bool
}

func (r *laneB2ImageRegistrar) RegisterHTTPHandler(path string, handler http.Handler) {
	r.exact[path] = true
	r.mux.Handle(path, handler)
}

type laneB2ImageRESTFixture struct {
	api     *restAPI
	reg     *laneB2ImageRegistrar
	audit   string
	reloads atomic.Int32
}

func newLaneB2ImageREST(t *testing.T, rows []*config.ModelConfig, refs ...string) *laneB2ImageRESTFixture {
	t.Helper()
	api, home, auditDir := newDefaultModelAPI(t, config.DefaultModel{}, rows, &restMockProvider{})
	t.Setenv("OMNIPUS_BEARER_TOKEN", laneB2Bearer)
	api.credStore = newUnlockedStore(t, home)
	t.Cleanup(api.credStore.Close)
	for _, ref := range refs {
		t.Setenv(ref, "")
		require.NoError(t, api.credStore.Set(ref, "fixture-only-key-"+ref))
	}
	reg := &laneB2ImageRegistrar{mux: http.NewServeMux(), exact: make(map[string]bool)}
	api.registerAdditionalEndpoints(reg)
	// The /config entry lives outside registerAdditionalEndpoints; use its
	// production wrapper and handler.
	reg.RegisterHTTPHandler("/api/v1/config", api.withAuth(api.HandleConfig))
	f := &laneB2ImageRESTFixture{api: api, reg: reg, audit: auditDir}
	api.agentLoop.SetReloadFunc(func() error { f.reloads.Add(1); return nil })
	return f
}

func laneB2ImageProvider(id, model, ref string) *config.ModelConfig {
	return &config.ModelConfig{Name: id + "-picture-fixture", Provider: id, Model: model, APIKeyRef: ref}
}

func (f *laneB2ImageRESTFixture) requireRoute(t *testing.T, path string) {
	t.Helper()
	if !f.reg.exact[path] {
		t.Fatalf("BLOCKED: exact route %s not implemented — required by #2310 T-04/T-08; a prefix fallback is not the route", path)
	}
}

func (f *laneB2ImageRESTFixture) do(method, path, body string, authenticated, bypass bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = laneB2Source + ":23456"
	if authenticated {
		req.Header.Set("Authorization", "Bearer "+laneB2Bearer)
	}
	snapshot := f.api.agentLoop.GetConfig()
	if bypass {
		// The bypass guard only reads this bit. Give it a fresh request
		// snapshot rather than copying the live config (which owns a mutex).
		snapshot = &config.Config{Gateway: config.GatewayConfig{DevModeBypass: true}}
	}
	w := httptest.NewRecorder()
	f.reg.mux.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), ctxkey.ConfigContextKey{}, snapshot)))
	return w
}

func (f *laneB2ImageRESTFixture) request(method, path, body string) *httptest.ResponseRecorder {
	return f.do(method, path, body, true, false)
}

func laneB2ImagePutBody(t *testing.T, provider, model string) string {
	t.Helper()
	raw, err := json.Marshal(gen.ImageModelUpdateRequest{Provider: provider, Model: model})
	require.NoError(t, err)
	return string(raw)
}

func laneB2ImageError(t *testing.T, w *httptest.ResponseRecorder, status int) gen.ErrorResponse {
	t.Helper()
	require.Equal(t, status, w.Code, w.Body.String())
	var e gen.ErrorResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &e))
	return e
}

func laneB2ImageExpectModel(t *testing.T, w *httptest.ResponseRecorder, provider, model, state, reason string) {
	t.Helper()
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got gen.ImageModel
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	want := gen.ImageModel{Provider: provider, Model: model, State: gen.ImageModelState(state)}
	if reason != "" {
		value := gen.ImageModelReason(reason)
		want.Reason = &value
	}
	require.Equal(t, want, got)
}

func (f *laneB2ImageRESTFixture) raw(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(f.api.configPath())
	require.NoError(t, err)
	return b
}

func (f *laneB2ImageRESTFixture) expectDisk(t *testing.T, provider, model string) {
	t.Helper()
	var disk map[string]any
	require.NoError(t, json.Unmarshal(f.raw(t), &disk))
	agents, _ := disk["agents"].(map[string]any)
	defaults, _ := agents["defaults"].(map[string]any)
	if provider == "" {
		require.NotContains(t, defaults, "image_creation_model", "clearing removes the durable key")
	} else {
		require.Equal(t, map[string]any{"provider": provider, "model": model}, defaults["image_creation_model"])
	}
}

func (f *laneB2ImageRESTFixture) expectAudit(t *testing.T, want ...[]string) {
	t.Helper()
	got := readAuditEntries(t, f.audit, laneB2ImageAuditEvent)
	require.Len(t, got, len(want), "only durable pair changes at the dedicated route emit this event")
	for i, p := range want {
		d, ok := got[i]["details"].(map[string]any)
		require.True(t, ok, "audit details for event %d", i)
		require.Equal(t, map[string]any{"old_provider": p[0], "old_model": p[1], "new_provider": p[2], "new_model": p[3], "source_ip": laneB2Source}, d)
	}
}

func laneB2ExpectNoRewrite(t *testing.T, path string, before os.FileInfo) {
	t.Helper()
	after, err := os.Stat(path)
	require.NoError(t, err)
	require.True(t, os.SameFile(before, after), "a no-op must not replace the config file")
	require.Equal(t, before.ModTime(), after.ModTime(), "a no-op must not edit the config file in place")
}

// T-04 / S-27: actual registrations, both auth gates, durable and live
// results, harmless no-ops including signed-out, and one audit per real change.
func TestLaneB22310RegisteredImageModelSaveReadRemoveWithoutReload(t *testing.T) {
	const model = "typed/example-image"
	f := newLaneB2ImageREST(t, []*config.ModelConfig{laneB2ImageProvider("openrouter", "chat-route", laneB2OpenRouterRef)}, laneB2OpenRouterRef)
	f.requireRoute(t, laneB2ImageModelPath)
	f.requireRoute(t, laneB2ImageModelsPath)
	require.Equal(t, "no image model", laneB2ImageError(t, f.request(http.MethodGet, laneB2ImageModelPath, ""), 404).Error)
	putBody := laneB2ImagePutBody(t, " openrouter ", " "+model+" ")
	get := func() *httptest.ResponseRecorder { return f.request(http.MethodGet, laneB2ImageModelPath, "") }
	put := func() *httptest.ResponseRecorder { return f.request(http.MethodPut, laneB2ImageModelPath, putBody) }
	remove := func() *httptest.ResponseRecorder { return f.request(http.MethodDelete, laneB2ImageModelPath, "") }
	laneB2ImageExpectModel(t, put(), "openrouter", model, "ready", "")
	f.expectDisk(t, "openrouter", model)
	fromDisk, err := config.LoadConfig(f.api.configPath())
	require.NoError(t, err)
	require.Equal(t, &config.ImageCreationModel{Provider: "openrouter", Model: model}, fromDisk.Agents.Defaults.ImageCreationModel)
	laneB2ImageExpectModel(t, get(), "openrouter", model, "ready", "")
	first := []string{"", "", "openrouter", model}
	f.expectAudit(t, first)
	before := f.raw(t)
	info, err := os.Stat(f.api.configPath())
	require.NoError(t, err)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, laneB2ImageModelPath, ""}, {http.MethodPut, laneB2ImageModelPath, putBody},
		{http.MethodDelete, laneB2ImageModelPath, ""}, {http.MethodGet, laneB2ImageModelsPath, ""},
	} {
		require.Equal(t, http.StatusUnauthorized, f.do(tc.method, tc.path, tc.body, false, false).Code, "%s %s without sign-in", tc.method, tc.path)
		require.Equal(t, http.StatusServiceUnavailable, f.do(tc.method, tc.path, tc.body, false, true).Code, "%s %s under dev bypass", tc.method, tc.path)
	}
	for _, path := range []string{laneB2ImageModelPath, laneB2ImageModelsPath} {
		require.Equal(t, "method not allowed", laneB2ImageError(t, f.request(http.MethodPost, path, "{}"), 405).Error)
	}
	for _, tc := range []struct{ body, field, message string }{
		{`{}`, "provider", "provider is required"},
		{`{"provider":"openrouter"}`, "model", "model is required"},
	} {
		e := laneB2ImageError(t, f.request(http.MethodPut, laneB2ImageModelPath, tc.body), http.StatusBadRequest)
		require.Equal(t, new(tc.field), e.Field, tc.body)
		require.Equal(t, tc.message, e.Error, tc.body)
	}
	for _, body := range []string{`{"provider":"openrouter","model":7}`, `{"provider":"openrouter","model":"typed/example-image","state":"ready"}`, `{"provider":`} {
		e := laneB2ImageError(t, f.request(http.MethodPut, laneB2ImageModelPath, body), 400)
		require.True(t, strings.HasPrefix(e.Error, "request body does not match ImageModelUpdateRequest:"), e.Error)
		require.Nil(t, e.Field)
	}
	laneB2ImageExpectModel(t, put(), "openrouter", model, "ready", "")
	require.NoError(t, f.api.credStore.Delete(laneB2OpenRouterRef))
	laneB2ImageExpectModel(t, get(), "openrouter", model, "unavailable", "not_connected")
	laneB2ImageExpectModel(t, put(), "openrouter", model, "unavailable", "not_connected")
	require.Equal(t, before, f.raw(t))
	laneB2ExpectNoRewrite(t, f.api.configPath(), info)
	f.expectAudit(t, first)
	w := remove()
	require.Equal(t, 204, w.Code, w.Body.String())
	require.Empty(t, w.Body.String())
	f.expectDisk(t, "", "")
	require.Equal(t, "no image model", laneB2ImageError(t, get(), 404).Error)
	afterDelete := f.raw(t)
	info, err = os.Stat(f.api.configPath())
	require.NoError(t, err)
	w = remove()
	require.Equal(t, 204, w.Code, w.Body.String())
	require.Empty(t, w.Body.String())
	require.Equal(t, afterDelete, f.raw(t))
	laneB2ExpectNoRewrite(t, f.api.configPath(), info)
	f.expectAudit(t, first, []string{"openrouter", model, "", ""})
	require.Zero(t, f.reloads.Load(), "image settings must not kick off the service reload")
}

func (f *laneB2ImageRESTFixture) expectPending(t *testing.T, want map[string][]any) {
	t.Helper()
	w := f.request(http.MethodGet, "/api/v1/config/pending-restart", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var rows []gen.PendingRestartEntry
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &rows))
	got := map[string][]any{}
	for _, row := range rows {
		if row.Key != laneB2ImageProviderKey && row.Key != laneB2ImageModelKey {
			continue
		}
		require.NotContains(t, got, row.Key)
		got[row.Key] = []any{string(row.Reason), row.AppliedValue, row.PersistedValue}
	}
	require.Equal(t, want, got, "exact pending image keys, reason, and live versus saved values")
}

func laneB2RequireSavedNotRefreshed(t *testing.T, w *httptest.ResponseRecorder, keys []any) {
	t.Helper()
	e := laneB2ImageError(t, w, http.StatusInternalServerError)
	require.NotNil(t, e.Code)
	require.Equal(t, "saved_not_refreshed", *e.Code)
	require.Equal(t, "the change was saved, but it is not in use yet; save again or restart the gateway to apply it", e.Error)
	require.NotNil(t, e.Details)
	got, ok := (*e.Details)["keys"].([]any)
	require.True(t, ok, "details.keys is an array, not text or null")
	require.ElementsMatch(t, keys, got, "only the changed keys are named")
}

func blockImageModelRosterRefresh(t *testing.T, api *restAPI) func() {
	t.Helper()
	roster := filepath.Join(api.homePath, "entities", "agents")
	backup := filepath.Join(t.TempDir(), "agents")
	require.DirExists(t, roster)
	require.NoError(t, os.Rename(roster, backup))
	require.NoError(t, os.WriteFile(roster, []byte("not a directory"), 0o600))
	_, err := os.ReadDir(roster)
	require.Error(t, err, "the refresh must be unable to list the roster, not just skip a bad record")
	require.NotErrorIs(t, err, os.ErrNotExist, "the roster is inaccessible, not absent")
	return sync.OnceFunc(func() {
		t.Helper()
		require.NoError(t, os.Rename(roster, filepath.Join(filepath.Dir(backup), "blocked-roster")))
		require.NoError(t, os.Rename(backup, roster))
	})
}

// T-04: force a real late refresh failure, without
// sabotaging provider eligibility or the disk write. Retrying while the fault
// persists reports the same keys; after repair the exact same request applies
// the durable pair without a second change event. Neither verb reloads.
func TestLaneB22310ImageModelApplyFailureRetriesSameSavedPairWithoutSecondAudit(t *testing.T) {
	const old, next = "typed/previous", "typed/next"
	for _, tc := range []struct {
		name, method, provider, model string
		keys                          []any
		pending                       map[string][]any
	}{
		{"put_one_changed_key", http.MethodPut, "openrouter", next, []any{laneB2ImageModelKey},
			map[string][]any{laneB2ImageModelKey: {"apply_failed", old, next}}},
		{"put_both_changed_keys", http.MethodPut, "minimax-coding-plan", next, []any{laneB2ImageProviderKey, laneB2ImageModelKey},
			map[string][]any{laneB2ImageProviderKey: {"apply_failed", "openrouter", "minimax-coding-plan"}, laneB2ImageModelKey: {"apply_failed", old, next}}},
		{"delete", http.MethodDelete, "", "", []any{laneB2ImageProviderKey, laneB2ImageModelKey},
			map[string][]any{laneB2ImageProviderKey: {"apply_failed", "openrouter", nil}, laneB2ImageModelKey: {"apply_failed", old, nil}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLaneB2ImageREST(t, []*config.ModelConfig{laneB2ImageProvider("openrouter", "chat-route", laneB2OpenRouterRef), laneB2ImageProvider("minimax-coding-plan", "MiniMax-M3", laneB2MiniMaxRef)}, laneB2OpenRouterRef, laneB2MiniMaxRef)
			f.requireRoute(t, laneB2ImageModelPath)
			get := func() *httptest.ResponseRecorder { return f.request(http.MethodGet, laneB2ImageModelPath, "") }
			initial := laneB2ImagePutBody(t, "openrouter", old)
			laneB2ImageExpectModel(t, f.request(http.MethodPut, laneB2ImageModelPath, initial), "openrouter", old, "ready", "")
			f.expectPending(t, map[string][]any{})
			first := []string{"", "", "openrouter", old}
			changed := []string{"openrouter", old, tc.provider, tc.model}
			f.expectAudit(t, first)
			restoreRoster := blockImageModelRosterRefresh(t, f.api)
			defer restoreRoster()
			body := ""
			if tc.method == http.MethodPut {
				body = laneB2ImagePutBody(t, tc.provider, tc.model)
			}
			request := func() *httptest.ResponseRecorder { return f.request(tc.method, laneB2ImageModelPath, body) }
			laneB2RequireSavedNotRefreshed(t, request(), tc.keys)
			f.expectDisk(t, tc.provider, tc.model)
			laneB2ImageExpectModel(t, get(), "openrouter", old, "ready", "")
			f.expectAudit(t, first, changed)
			// Pending-restart cannot read the settings diff while the roster is blocked.
			restoreRoster()
			f.expectPending(t, tc.pending)

			restoreRetryRoster := blockImageModelRosterRefresh(t, f.api)
			defer restoreRetryRoster()
			laneB2RequireSavedNotRefreshed(t, request(), tc.keys)
			f.expectAudit(t, first, changed)
			restoreRetryRoster()
			f.expectPending(t, tc.pending)
			w := request()
			if tc.method == http.MethodPut {
				laneB2ImageExpectModel(t, w, tc.provider, tc.model, "ready", "")
				laneB2ImageExpectModel(t, get(), tc.provider, tc.model, "ready", "")
			} else {
				require.Equal(t, 204, w.Code, w.Body.String())
				require.Empty(t, w.Body.String())
				require.Equal(t, "no image model", laneB2ImageError(t, get(), 404).Error)
			}
			f.expectDisk(t, tc.provider, tc.model)
			f.expectPending(t, map[string][]any{})
			f.expectAudit(t, first, changed)
			require.Zero(t, f.reloads.Load(), "failed apply and both retries must never request reload")
		})
	}
}

func TestLaneB22310ImageModelFailedPersistenceKeepsLiveAndDurablePair(t *testing.T) {
	f := newLaneB2ImageREST(t, []*config.ModelConfig{laneB2ImageProvider("openrouter", "chat-route", laneB2OpenRouterRef)}, laneB2OpenRouterRef)
	f.requireRoute(t, laneB2ImageModelPath)
	const old = "typed/before-write-failure"
	laneB2ImageExpectModel(t, f.request(http.MethodPut, laneB2ImageModelPath, laneB2ImagePutBody(t, "openrouter", old)), "openrouter", old, "ready", "")
	before := f.raw(t)
	path := f.api.configPath()
	preserved := filepath.Join(f.api.homePath, "b2-config-preserved.json")
	require.NoError(t, os.Rename(path, preserved))
	// No missing-path save should silently create a fresh config. Keep the
	// original bytes for comparison and restore them after these requests.
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		body := ""
		if method == http.MethodPut {
			body = laneB2ImagePutBody(t, "openrouter", "typed/not-written")
		}
		e := laneB2ImageError(t, f.request(method, laneB2ImageModelPath, body), http.StatusInternalServerError)
		require.Equal(t, gen.ErrorResponse{
			Error: "could not persist image model: server storage or configuration failed. " +
				"Check disk space and permissions, then retry. Details are in the server log.",
		}, e, "%s must report a storage failure, not a saved change", method)
		_, err := os.Stat(path)
		require.ErrorIs(t, err, os.ErrNotExist)
	}
	require.NoError(t, os.Rename(preserved, path))
	require.Equal(t, before, f.raw(t))
	laneB2ImageExpectModel(t, f.request(http.MethodGet, laneB2ImageModelPath, ""), "openrouter", old, "ready", "")
	f.expectPending(t, map[string][]any{})
	f.expectAudit(t, []string{"", "", "openrouter", old})
	require.Zero(t, f.reloads.Load())
}
