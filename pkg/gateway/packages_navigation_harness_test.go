package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// The observer is outside the real registered mux, inside every production
// middleware. It observes admission without replacing any package handler.
// Calls are synchronous; these process-wide package fixtures never run parallel.
type packageNavigationFixture struct {
	chain        http.Handler
	owner, other string
	entries      int
}

func newPackageNavigationFixture(t *testing.T) *packageNavigationFixture {
	t.Helper()
	api := packageAPI(t)
	usePackageSeams(t)
	b1SeedMainWriter(t, api, specSourceID, "Writer")
	// Only the external disk-capacity edge is fixed; the real export engine,
	// plan store, filesystem, audit and session authentication remain active.
	t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) { return 1 << 40, nil }))
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	// FR-100 seeding (spec line 287, P3-B ruling 1): each sign-in lives in
	// browser_sessions.json under the api's home; each cookie is
	// "<id>.<secret>" (FR-077).
	owner := bindingSession(t, api, "navigation-owner")
	other := bindingSession(t, api, "navigation-other")
	require.NotEqual(t, owner, other, "other session belongs to a different person, not a second cookie of the owner")
	// Checker F9: the distinct-person premise is OBSERVED — each cookie is
	// resolved to the account it authenticates as (the store's own
	// Authenticate, FR-092) and the accounts must differ; the different-cookie
	// guard stays.
	ownerUser := laneCCookieAccount(t, api, owner)
	otherUser := laneCCookieAccount(t, api, other)
	require.Equal(t, "navigation-owner", ownerUser, "fixture: the owner cookie authenticates as navigation-owner")
	require.Equal(t, "navigation-other", otherUser, "fixture: the other cookie authenticates as navigation-other")
	require.NotEqual(t, ownerUser, otherUser,
		"fixture: two different people — a seeding error that gave both cookies to one account must fail here")
	cfg := api.agentLoop.GetConfig()
	cfg.Gateway.DevModeBypass = false
	cfg.Gateway.Users = []config.UserConfig{{Username: "navigation-owner"}, {Username: "navigation-other"}}

	f := &packageNavigationFixture{owner: owner, other: other}
	mux := packageRouteMux(t, api) // registerAdditionalEndpoints -> registerPackageRoutes
	observed := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.entries++
		mux.ServeHTTP(w, r)
	})
	// gateway_boot.go::prepareListener installs these six real middleware in
	// inner-first order; channels.Manager.WrapHTTPHandler stacks outermost-last.
	// Include the reload-deadline layer too, not just the older preview helper.
	// Only CSRF's audit-only mismatch reporter is omitted from this assembly;
	// all enforcement middleware and their route-exemption options are real.
	inner := reloadWaitWriteDeadlineMiddleware(api.configSnapshotMiddleware(observed))
	csrf := middleware.CSRFMiddleware(
		middleware.WithDefaultExempts(),
		middleware.WithExemptPaths(activeAuthMode(api).csrfExemptPaths...),
		middleware.WithClientIPFunc(api.clientIPWithLiveFallback),
	)(inner)
	f.chain = api.previewHostDispatchMW(middleware.NavigationGuard()(api.plantedCookieGuard()(csrf)))
	return f
}

func (f *packageNavigationFixture) call(t *testing.T, method, path, cookie, dest string, body []byte) (packageHTTP, int) {
	t.Helper()
	r := httptest.NewRequest(method, path, bytes.NewReader(body)).WithContext(packageCtx(t))
	r.Header.Set("Content-Type", "application/json")
	if dest != "" {
		r.Header.Set("Sec-Fetch-Dest", dest)
	}
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: cookie})
	}
	// Valid CSRF is deliberate: an inner CSRF refusal must never impersonate a
	// NavigationGuard refusal on the non-GET rows or on their instrument controls.
	r.AddCookie(&http.Cookie{Name: middleware.CSRFCookieNameHTTP, Value: "navigation-csrf"})
	r.Header.Set(middleware.CSRFHeaderName, "navigation-csrf")
	before := f.entries
	w := newPackageDeadlineRecorder()
	f.chain.ServeHTTP(w, r)
	return packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()}, f.entries - before
}

func (f *packageNavigationFixture) createPlan(t *testing.T, cookie string) gen.PackageExportPlan {
	t.Helper()
	selection := gen.PackageExportPlanRequest{Scope: "agents", AgentIds: []string{specSourceID}}
	raw, err := json.Marshal(selection)
	require.NoError(t, err)
	got, reached := f.call(t, http.MethodPost, "/api/v1/packages/export/plan", cookie, "", raw)
	require.Equal(t, http.StatusCreated, got.Code, "prerequisite: real authenticated plan creation, body=%s", got.Body)
	require.Equal(t, 1, reached, "the admission observer must see real plan creation")
	var plan gen.PackageExportPlan
	require.NoError(t, json.Unmarshal(got.Body, &plan))
	return plan
}

func packageNavigationFilePath(plan gen.PackageExportPlan) string {
	return "/api/v1/packages/export/plan/" + plan.PlanId.String() + "/file"
}

func requirePackageNavigationRefusal(t *testing.T, got packageHTTP, reached int) {
	t.Helper()
	require.Equal(t, http.StatusForbidden, got.Code, "CA215: document request must be refused by NavigationGuard; body=%s", got.Body)
	er := decodePackageErr(t, got.Body)
	require.Equal(t, "navigation to this gateway address is not allowed", er.Error, "a later auth/CSRF/route refusal is not NavigationGuard enforcement")
	require.Equal(t, 0, reached, "FR-010: the guarded request must never enter the registered API mux")
}
