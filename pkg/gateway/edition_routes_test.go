// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

func TestRegisterEditionRoutes_NilPanicsAndCallsAppendInOrder(t *testing.T) {
	setEditionRoutesForTest(t)
	assert.Panics(t, func() { RegisterEditionRoutes(nil) })

	first := routesOf(ProviderRoute{Path: "/api/v1/edition-test/first", Handler: okHandler})
	second := routesOf(ProviderRoute{Path: "/api/v1/edition-test/second", Handler: okHandler})
	RegisterEditionRoutes(first)
	RegisterEditionRoutes(second)
	require.Len(t, editionRouteBuilders, 2)

	api := newAuthModeTestAPI(t)
	mux := newFakeEditionMux()
	api.registerEditionRoutes(mux)
	assert.Equal(t, []string{"/api/v1/edition-test/first", "/api/v1/edition-test/second"}, mux.order)
}

// With nothing registered (this repository), the route table is unchanged.
func TestRegisterEditionRoutes_NoneRegisteredLeavesTheRouteTableUnchanged(t *testing.T) {
	setEditionRoutesForTest(t)
	api := newAuthModeTestAPI(t)
	mux := newFakeEditionMux("/api/v1/state", "/api/v1/sessions/")
	api.registerEditionRoutes(mux)
	assert.Len(t, mux.handlers, 2)
}

// Each route's wrap applies as for a sign-in provider route, and an unknown
// wrap value fails closed.
func TestRegisterEditionRoutes_AppliesEachWrap(t *testing.T) {
	api := newAuthModeTestAPI(t)
	t.Setenv("OMNIPUS_BEARER_TOKEN", editionRoutesTestBearer)
	setEditionRoutesForTest(t, routesOf(
		ProviderRoute{Path: "/api/v1/edition-test/session", Handler: okHandler, Wrap: ProviderRouteRequireSession},
		ProviderRoute{Path: "/api/v1/edition-test/optional", Handler: okHandler, Wrap: ProviderRouteOptionalAuth},
		ProviderRoute{Path: "/api/v1/edition-test/bare", Handler: okHandler, Wrap: ProviderRouteBare},
		ProviderRoute{Path: "/api/v1/edition-test/unknown", Handler: okHandler, Wrap: ProviderRouteWrap(99)},
	))
	mux := newFakeEditionMux()
	api.registerEditionRoutes(mux)

	assert.Equal(t, http.StatusUnauthorized, mux.serve(t, "/api/v1/edition-test/session", false))
	assert.Equal(t, http.StatusOK, mux.serve(t, "/api/v1/edition-test/session", true))
	assert.Equal(t, http.StatusOK, mux.serve(t, "/api/v1/edition-test/optional", false))
	assert.Equal(t, http.StatusOK, mux.serve(t, "/api/v1/edition-test/bare", false))
	assert.Equal(t, http.StatusUnauthorized, mux.serve(t, "/api/v1/edition-test/unknown", false),
		"an unknown wrap value must fail closed")
	assert.Equal(t, http.StatusOK, mux.serve(t, "/api/v1/edition-test/unknown", true))
}

// A route that could shadow or weaken the engine's own is refused at boot.
func TestRegisterEditionRoutes_RefusesUnsafeRoutes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		engine []string
		routes []ProviderRoute
	}{
		{"outside /api/v1/", nil, []ProviderRoute{{Path: "/edition-test", Handler: okHandler}}},
		{"/api/v1 without its slash", nil, []ProviderRoute{{Path: "/api/v1", Handler: okHandler}}},
		{"the /api/v1/ subtree itself", nil, []ProviderRoute{{Path: "/api/v1/", Handler: okHandler}}},
		{"no handler", nil, []ProviderRoute{{Path: "/api/v1/edition-test/x"}}},
		{"CSRF-exempt", nil, []ProviderRoute{{Path: "/api/v1/edition-test/x", Handler: okHandler, CSRFExempt: true}}},
		{"an engine path", []string{"/api/v1/state"}, []ProviderRoute{{Path: "/api/v1/state", Handler: okHandler}}},
		{"a path under an engine prefix", []string{"/api/v1/sessions/"},
			[]ProviderRoute{{Path: "/api/v1/sessions/abc", Handler: okHandler}}},
		{"the same path twice", nil, []ProviderRoute{
			{Path: "/api/v1/edition-test/x", Handler: okHandler},
			{Path: "/api/v1/edition-test/x", Handler: okHandler},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setEditionRoutesForTest(t, routesOf(tc.routes...))
			api := newAuthModeTestAPI(t)
			mux := newFakeEditionMux(tc.engine...)
			assert.Panics(t, func() { api.registerEditionRoutes(mux) })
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
