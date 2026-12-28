package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

// #2310 row 5: these are normal browser-session requests to the local
// test mux, with neither a bearer header nor a development-mode bypass.
func TestA2ImageModelCookieMutationsRequireCSRFAndPreserveSetting(t *testing.T) {
	level := logger.GetLevel()
	t.Cleanup(func() { logger.SetLevel(level) })
	f := newS1CredRouteFixture(t)
	t.Cleanup(f.api.credStore.Close)
	f.api.agentLoop.SetReloadFunc(func() error { return nil })
	const ref = "IMAGE_CSRF_FIXTURE_KEY"
	require.NoError(t, f.api.credStore.Set(ref, "fixture-only-value"))
	path := f.api.configPath()
	readDisk := func(t *testing.T) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		require.NoError(t, err)
		return b
	}
	var disk map[string]any
	require.NoError(t, json.Unmarshal(readDisk(t), &disk))
	disk["providers"] = []any{laneB2ImageProvider("openrouter", "chat", ref)}
	seed, err := json.Marshal(disk)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, seed, 0o600))
	var signIn *http.Cookie
	for _, cookie := range f.cookies {
		if cookie.Name == middleware.SessionCookieName {
			signIn = cookie
			break
		}
	}
	require.NotNil(t, signIn, "login must issue a real person-session cookie")
	csrf := f.csrfCookie(t)
	request := func(method, body string, withCSRF bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, laneB2ImageModelPath, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(signIn)
		if withCSRF {
			r.AddCookie(csrf)
			r.Header.Set(middleware.CSRFHeaderName, csrf.Value)
		}
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		return w
	}

	const initial, next = "openai/gpt-image-2.6-flare", "google/gemini-nano-banana-3"
	initialBody := laneB2ImagePutBody(t, "openrouter", initial)
	nextBody := laneB2ImagePutBody(t, "openrouter", next)
	laneB2ImageExpectModel(t, request(http.MethodPut, initialBody, true), "openrouter", initial, "ready", "")
	laneB2ImageExpectModel(t, request(http.MethodGet, "", false), "openrouter", initial, "ready", "")
	before := readDisk(t)
	for _, tc := range []struct{ method, body string }{
		{http.MethodPut, nextBody},
		{http.MethodDelete, ""},
	} {
		t.Run(tc.method, func(t *testing.T) {
			blocked := laneB2ImageError(t, request(tc.method, tc.body, false), http.StatusForbidden)
			require.Equal(t, "csrf cookie missing", blocked.Error, "the failure is the CSRF gate, not a bad login")
			require.True(t, string(before) == string(readDisk(t)), "the rejected method must not rewrite the saved configuration")
			laneB2ImageExpectModel(t, request(http.MethodGet, "", false), "openrouter", initial, "ready", "")
		})
	}
	laneB2ImageExpectModel(t, request(http.MethodPut, nextBody, true), "openrouter", next, "ready", "")
	laneB2ImageExpectModel(t, request(http.MethodGet, "", false), "openrouter", next, "ready", "")
	require.Equal(t, http.StatusNoContent, request(http.MethodDelete, "", true).Code)
	require.Equal(t, "no image model", laneB2ImageError(t, request(http.MethodGet, "", false), http.StatusNotFound).Error)
}
