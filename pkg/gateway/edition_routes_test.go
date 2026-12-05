// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// editionRoutesTestBearer is the bearer value the signed-in requests below
// send; withAuth accepts it while OMNIPUS_BEARER_TOKEN holds the same value.
const editionRoutesTestBearer = "editionroutesbearer"

// setEditionRoutesForTest replaces the registered edition route builders for
// the rest of the test.
func setEditionRoutesForTest(t *testing.T, builders ...func(Host) []ProviderRoute) {
	t.Helper()
	saved := editionRouteBuilders
	editionRouteBuilders = builders
	t.Cleanup(func() { editionRouteBuilders = saved })
}

// fakeEditionMux records registrations, in order, and matches a path the way
// the gateway's mux does: an exact pattern first, then the longest subtree
// prefix.
type fakeEditionMux struct {
	handlers map[string]http.Handler
	order    []string
}

func newFakeEditionMux(engine ...string) *fakeEditionMux {
	m := &fakeEditionMux{handlers: map[string]http.Handler{}}
	for _, p := range engine {
		m.handlers[p] = http.NotFoundHandler()
	}
	return m
}

func (m *fakeEditionMux) RegisterHTTPHandler(pattern string, handler http.Handler) {
	m.handlers[pattern] = handler
	m.order = append(m.order, pattern)
}

func (m *fakeEditionMux) match(path string) http.Handler {
	if h, ok := m.handlers[path]; ok {
		return h
	}
	var best string
	for p := range m.handlers {
		if strings.HasSuffix(p, "/") && strings.HasPrefix(path, p) && len(p) > len(best) {
			best = p
		}
	}
	if best == "" {
		return nil
	}
	return m.handlers[best]
}

func (m *fakeEditionMux) ServesHTTPPath(path string) bool { return m.match(path) != nil }

func (m *fakeEditionMux) HasPatternUnder(prefix string) bool {
	for p := range m.handlers {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

func (m *fakeEditionMux) serve(t *testing.T, path string, signedIn bool) int {
	t.Helper()
	h := m.match(path)
	require.NotNil(t, h, "%s is not registered", path)
	r := httptest.NewRequest(http.MethodGet, path, nil)
	if signedIn {
		r.Header.Set("Authorization", "Bearer "+editionRoutesTestBearer)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

func okHandler(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }

func routesOf(routes ...ProviderRoute) func(Host) []ProviderRoute {
	return func(Host) []ProviderRoute { return routes }
}

// sessionRoute is a valid edition route: below /api/v1/, with a handler,
// behind the session check.
func sessionRoute(path string) ProviderRoute {
	return ProviderRoute{Path: path, Handler: okHandler, Wrap: ProviderRouteRequireSession}
}

func TestRegisterEditionRoutes_NilPanicsAndCallsAppendInOrder(t *testing.T) {
	setEditionRoutesForTest(t)
	assert.Panics(t, func() { RegisterEditionRoutes(nil) })

	RegisterEditionRoutes(routesOf(sessionRoute("/api/v1/edition-test/first")))
	RegisterEditionRoutes(routesOf(sessionRoute("/api/v1/edition-test/second")))
	require.Len(t, editionRouteBuilders, 2)

	api := newAuthModeTestAPI(t)
	mux := newFakeEditionMux()
	require.NoError(t, api.registerEditionRoutes(mux))
	assert.Equal(t, []string{"/api/v1/edition-test/first", "/api/v1/edition-test/second"}, mux.order)
}

// With nothing registered (this repository), the route table is unchanged.
func TestRegisterEditionRoutes_NoneRegisteredLeavesTheRouteTableUnchanged(t *testing.T) {
	setEditionRoutesForTest(t)
	api := newAuthModeTestAPI(t)
	mux := newFakeEditionMux("/api/v1/state", "/api/v1/sessions/")
	require.NoError(t, api.registerEditionRoutes(mux))
	assert.Len(t, mux.handlers, 2)
}

// The two wraps an edition route may use apply as for a sign-in provider
// route: RequireSession refuses a caller that isn't authenticated, Bare lets
// every caller through. A subtree pattern with nothing registered under it is
// accepted too.
func TestRegisterEditionRoutes_AcceptsRequireSessionAndBare(t *testing.T) {
	api := newAuthModeTestAPI(t)
	t.Setenv("OMNIPUS_BEARER_TOKEN", editionRoutesTestBearer)
	setEditionRoutesForTest(t, routesOf(
		ProviderRoute{Path: "/api/v1/edition-test/session", Handler: okHandler, Wrap: ProviderRouteRequireSession},
		ProviderRoute{Path: "/api/v1/edition-test/bare", Handler: okHandler, Wrap: ProviderRouteBare},
		ProviderRoute{Path: "/api/v1/edition-subtree/", Handler: okHandler, Wrap: ProviderRouteRequireSession},
	))
	mux := newFakeEditionMux("/api/v1/auth/login")
	require.NoError(t, api.registerEditionRoutes(mux))

	assert.Equal(t, http.StatusUnauthorized, mux.serve(t, "/api/v1/edition-test/session", false))
	assert.Equal(t, http.StatusOK, mux.serve(t, "/api/v1/edition-test/session", true))
	assert.Equal(t, http.StatusOK, mux.serve(t, "/api/v1/edition-test/bare", false))
	assert.Equal(t, http.StatusUnauthorized, mux.serve(t, "/api/v1/edition-subtree/anything", false))
}

// A route that could shadow or weaken the engine's own, or that would be
// open by default, is refused, and the error names the reason.
func TestRegisterEditionRoutes_RefusesUnsafeRoutes(t *testing.T) {
	route := func(mutate func(*ProviderRoute)) []ProviderRoute {
		rt := sessionRoute("/api/v1/edition-test/x")
		mutate(&rt)
		return []ProviderRoute{rt}
	}
	for _, tc := range []struct {
		name   string
		engine []string
		routes []ProviderRoute
		reason string
	}{
		{"an unset Wrap", nil, route(func(rt *ProviderRoute) { rt.Wrap = ProviderRoute{}.Wrap }), "must set Wrap"},
		{"an explicit OptionalAuth Wrap", nil, route(func(rt *ProviderRoute) { rt.Wrap = ProviderRouteOptionalAuth }), "must set Wrap"},
		{"an unknown Wrap", nil, route(func(rt *ProviderRoute) { rt.Wrap = ProviderRouteWrap(99) }), "must set Wrap"},
		{"a subtree over engine routes", []string{"/api/v1/auth/login", "/api/v1/auth/validate"},
			[]ProviderRoute{sessionRoute("/api/v1/auth/")}, "is a subtree over routes already registered under it"},
		{"outside /api/v1/", nil, []ProviderRoute{sessionRoute("/edition-test")}, "is not below /api/v1/"},
		{"/api/v1 without its slash", nil, []ProviderRoute{sessionRoute("/api/v1")}, "is not below /api/v1/"},
		{"the /api/v1/ subtree itself", nil, []ProviderRoute{sessionRoute("/api/v1/")}, "is not below /api/v1/"},
		{"no handler", nil, route(func(rt *ProviderRoute) { rt.Handler = nil }), "has no handler"},
		{"CSRF-exempt", nil, route(func(rt *ProviderRoute) { rt.CSRFExempt = true }), "CSRF-exempt"},
		{"an engine path", []string{"/api/v1/state"}, []ProviderRoute{sessionRoute("/api/v1/state")}, "is already served"},
		{"a path under an engine prefix", []string{"/api/v1/sessions/"},
			[]ProviderRoute{sessionRoute("/api/v1/sessions/abc")}, "is already served"},
		{"the same path twice", nil,
			[]ProviderRoute{sessionRoute("/api/v1/edition-test/x"), sessionRoute("/api/v1/edition-test/x")}, "is already served"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setEditionRoutesForTest(t, routesOf(tc.routes...))
			api := newAuthModeTestAPI(t)
			mux := newFakeEditionMux(tc.engine...)
			err := api.registerEditionRoutes(mux)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.reason)
			assert.Len(t, mux.order, len(tc.routes)-1, "the refused route is not registered")
		})
	}
}

type wrapProbeProvider struct{ routes []ProviderRoute }

func (wrapProbeProvider) Name() string                  { return "wrap probe" }
func (p wrapProbeProvider) Routes(Host) []ProviderRoute { return p.routes }

// A sign-in provider's route maps ProviderRouteRequireSession, and any
// undeclared value, to the engine's session check.
func TestPlatformAuthMode_RequireSessionAndUnknownWrapFailClosed(t *testing.T) {
	api := newAuthModeTestAPI(t)
	setSignInProviderForTest(t, wrapProbeProvider{routes: []ProviderRoute{
		{Path: "/api/v1/auth/required", Handler: okHandler, Wrap: ProviderRouteRequireSession},
		{Path: "/api/v1/auth/unknown", Handler: okHandler, Wrap: ProviderRouteWrap(42)},
	}})
	mode := platformAuthMode(api)
	require.Len(t, mode.authRoutes, 2)
	for _, rt := range mode.authRoutes {
		assert.Equal(t, authWrapAuth, rt.wrap, rt.path)
	}
}

// A real boot refuses an edition route on a path an engine route already
// holds, and fails with the reason. /api/v1/state is registered by
// registerAdditionalEndpoints, so this also pins that edition routes register
// after it: registered earlier, the edition route would be silently replaced
// and the boot would succeed.
func TestRealBoot_RefusesAnEditionRouteOnAnEngineRoute(t *testing.T) {
	setEditionRoutesForTest(t, routesOf(sessionRoute("/api/v1/state")))
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	cfg := seededBootConfig(t)
	cfg.Agents.Defaults.Home = filepath.Join(home, "agents")
	cfg.Gateway.Host = "127.0.0.1"
	cfg.Gateway.Port = 0
	al := mustAgentLoop(t, cfg, bus.NewMessageBus(), &restMockProvider{})
	credStore := credentials.NewStore(filepath.Join(home, "credentials.json"))
	require.NoError(t, credStore.UnlockWithKey(bytes.Repeat([]byte{0x2b}, 32)))

	rs, err := setupAndStartServices(
		context.Background(), cfg, credentials.SecretBundle{}, al, bus.NewMessageBus(), home,
		credStore, &SandboxApplyResult{}, tools.NewBuiltinRegistry(), tools.NewMCPRegistry(), false,
	)
	if rs != nil {
		stopAndCleanupServices(rs, 5*time.Second, false)
	}
	require.Error(t, err, "boot must fail on the refused edition route")
	assert.Nil(t, rs, "a failed boot returns no running services")
	assert.Contains(t, err.Error(), `registering edition routes: edition route "/api/v1/state" is already served`)
}

// A real boot registers edition routes behind their wrap, on the gateway's
// own listener. The boot does not panic, so no engine route already serves
// the path when edition routes register, including under a fresh
// /api/v1/<segment>/ an edition would use. Without the registration, the
// signed-in request would reach the /api/ catch-all's 404.
func TestRealBoot_RegistersEditionRoutesBehindTheirWrap(t *testing.T) {
	const path = "/api/v1/connectors/edition-test"
	setEditionRoutesForTest(t, routesOf(ProviderRoute{
		Path:    path,
		Handler: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) },
		Wrap:    ProviderRouteRequireSession,
	}))
	h := wu15NewHarness(t)

	status, body := h.rawHTTP(http.MethodGet, path, nil)
	assert.Equal(t, http.StatusTeapot, status, "signed in: %s", body)

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, h.baseURL+path, nil)
	require.NoError(t, err)
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "signed out")
}
