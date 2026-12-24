package gateway

// CA F2/F3 acceptance: a plan belongs to a signed-in user, not to a browser
// session token. All calls use real cookie authentication and registered routes.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/browsersession"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// bindingSession mints one fresh sign-in for username, APPENDS it to the
// account's sign-ins in browser_sessions.json under the api's home, and
// returns its plaintext cookie value "<id>.<secret>" (FR-077). FR-100
// seeding (spec line 287, P3-B ruling 1); the account keeps every one of its
// sign-ins (FR-078: up to ten browsers per account) — a second sign-in joins
// the set, it does not replace one.
func bindingSession(t *testing.T, api *restAPI, username string) string {
	t.Helper()
	e := laneCMintEntry(laneCNewStoreID(t), time.Now().UTC().Add(-time.Hour), "Chrome on macOS", "desktop")
	laneCAppendStoreEntries(t, api.homePath, username, []laneCSignInEntry{e})
	return laneCCookieValue(e)
}

// laneCCookieAccount resolves which account a sign-in cookie authenticates as,
// through the sign-in store's own Authenticate — the product's resolution path
// (FR-092), not the seeding's intent (checker F9: a seeding error that gave
// two cookies to one account must fail the distinct-person guard, not pass
// on cookie inequality alone). The check reads a THROWAWAY store over the
// same home on purpose: a fixture that forced the gateway hub's one-time
// load would break consumers that append further sign-ins to the store file
// after the fixture (spec line 248: the store reads the file once at start),
// which this addendum proved against TestPackagesPlanBindingNewSessionOfSameUserSharesPlan.
func laneCCookieAccount(t *testing.T, api *restAPI, cookie string) string {
	t.Helper()
	probe := browsersession.New(api.homePath, browsersession.Hooks{})
	entry, res := probe.Authenticate(cookie)
	require.Equal(t, browsersession.AuthOK, res,
		"fixture: the seeded cookie must authenticate against the sign-in store")
	require.NotNil(t, entry, "fixture: the seeded cookie resolves to a sign-in entry")
	return entry.User
}

func bindingCall(t *testing.T, chain http.Handler, cookie, method, path, body string) packageHTTP {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(packageCtx(t))
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: cookie})
	r.AddCookie(&http.Cookie{Name: "csrf", Value: "binding-csrf"})
	r.Header.Set("X-Csrf-Token", "binding-csrf")
	w := newPackageDeadlineRecorder()
	chain.ServeHTTP(w, r)
	return packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()}
}

func bindingFixture(t *testing.T) (*restAPI, http.Handler, string, string) {
	t.Helper()
	api := packageAPI(t)
	usePackageSeams(t)
	b1SeedMainWriter(t, api, specSourceID, "Writer")
	t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) { return 1 << 40, nil }))
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	aCookie := bindingSession(t, api, "binding-owner")
	bCookie := bindingSession(t, api, "binding-other")
	require.NotEqual(t, aCookie, bCookie,
		"different people, not a second cookie for the same person: two independent sign-ins")
	// Checker F9: the distinct-person premise is OBSERVED — each cookie is
	// resolved to the account it authenticates as (the store's own
	// Authenticate, FR-092) and the accounts must differ; the different-cookie
	// guard stays.
	aUser := laneCCookieAccount(t, api, aCookie)
	bUser := laneCCookieAccount(t, api, bCookie)
	require.Equal(t, "binding-owner", aUser, "fixture: the owner cookie authenticates as binding-owner")
	require.Equal(t, "binding-other", bUser, "fixture: the other cookie authenticates as binding-other")
	require.NotEqual(t, aUser, bUser,
		"fixture: two different people — a seeding error that gave both cookies to one account must fail here")
	cfg := api.agentLoop.GetConfig()
	cfg.Gateway.DevModeBypass = false
	cfg.Gateway.Users = []config.UserConfig{{Username: "binding-owner"}, {Username: "binding-other"}}
	return api, buildProductionMiddlewareChain(api, packageRouteMux(t, api)), aCookie, bCookie
}

func bindingCreate(t *testing.T, chain http.Handler, cookie string) (gen.PackageExportPlan, packageHTTP) {
	t.Helper()
	body := `{"scope":"agents","agent_ids":["` + specSourceID + `"]}`
	got := bindingCall(t, chain, cookie, http.MethodPost, "/api/v1/packages/export/plan", body)
	require.Equal(t, http.StatusCreated, got.Code, "fixture: signed-in user creates a real review; body=%s", got.Body)
	var p gen.PackageExportPlan
	require.NoError(t, json.Unmarshal(got.Body, &p))
	return p, got
}

func TestPackagesPlanReadForeignUserMatchesUnknownAndOwnerGetsPlan(t *testing.T) {
	_, chain, owner, other := bindingFixture(t)
	plan, created := bindingCreate(t, chain, owner)
	// Authentication control: the other person can create their OWN plan.
	bindingCreate(t, chain, other)
	path := "/api/v1/packages/export/plan/" + plan.PlanId.String()
	own := bindingCall(t, chain, owner, http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, own.Code, "the creating user retains access")
	require.JSONEq(t, string(created.Body), string(own.Body), "owner reads the same plan")
	const unknownID = "483920a8-6074-47e1-a59f-59b82e7997c0"
	require.NotEqual(t, unknownID, plan.PlanId.String())
	unknown := bindingCall(t, chain, other, http.MethodGet, "/api/v1/packages/export/plan/"+unknownID, "")
	requirePackageStatus(t, unknown, http.StatusNotFound, "plan_not_found")
	foreign := bindingCall(t, chain, other, http.MethodGet, path, "")
	assert.Equal(t, http.StatusNotFound, foreign.Code, "CA F2: a foreign user's held plan is indistinguishable from an unknown ID")
	assert.Equal(t, unknown.Body, foreign.Body, "CA F2: exactly the same response bytes, with no plan or owner details")
	if foreign.Code == http.StatusNotFound {
		requirePackageStatus(t, foreign, http.StatusNotFound, "plan_not_found")
	}
	ownAfter := bindingCall(t, chain, owner, http.MethodGet, path, "")
	assert.Equal(t, http.StatusOK, ownAfter.Code, "a foreign read attempt does not consume the owner's plan")
	assert.JSONEq(t, string(created.Body), string(ownAfter.Body))
}

func TestPackagesPlanBindingDifferentUserCannotExportOrDownload(t *testing.T) {
	_, chain, owner, other := bindingFixture(t)
	plan, _ := bindingCreate(t, chain, owner)
	otherPlan, _ := bindingCreate(t, chain, other)
	// Only these two plans were created. This valid UUID belongs to neither;
	// CA 07:16Z / ruling 136 requires identical foreign and unknown refusals.
	const unknownID = "53af89ed-c061-4bd0-8d3c-7da19ca7c5e1"
	require.NotEqual(t, unknownID, plan.PlanId.String())
	require.NotEqual(t, unknownID, otherPlan.PlanId.String())
	selection := `{"scope":"agents","agent_ids":["` + specSourceID + `"]}`
	postBody := planIDBody(t, selection, plan.PlanId.String())
	unknownPost := planIDBody(t, selection, unknownID)
	for _, tc := range []struct {
		name, method, path, body, unknownPath, unknownBody string
	}{
		{"post_export", http.MethodPost, "/api/v1/packages/export", postBody, "/api/v1/packages/export", unknownPost},
		{"download", http.MethodGet, "/api/v1/packages/export/plan/" + plan.PlanId.String() + "/file", "", "/api/v1/packages/export/plan/" + unknownID + "/file", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			unknown := bindingCall(t, chain, other, tc.method, tc.unknownPath, tc.unknownBody)
			planIDRequireStale(t, unknown) // ruling 136: unknown is exactly 409 plan_stale
			t.Logf("unknown plan response: status=%d body=%s", unknown.Code, unknown.Body)
			got := bindingCall(t, chain, other, tc.method, tc.path, tc.body)
			planIDRequireStale(t, got) // exact 409 plan_stale, never bytes
			assert.Equal(t, unknown.Code, got.Code, "foreign and unknown plans have identical status")
			assert.Equal(t, unknown.Body, got.Body, "foreign and unknown plans have identical response bytes")
			control := bindingCall(t, chain, owner, tc.method, tc.path, tc.body)
			planIDRequireDownload(t, control, plan.FileName)
			manifest, files := decodePackageBytes(t, control.Body)
			require.Equal(t, map[string]any{"agent": float64(1)}, manifest["counts"])
			require.Equal(t, d1Body(2000), files[agentSoulPath(specSourceID)])
		})
	}
}

func TestPackagesPlanBindingNewSessionOfSameUserSharesPlan(t *testing.T) {
	api, chain, first, _ := bindingFixture(t)
	// FR-078 (P3-B ruling 1): the account holds many sign-ins — the existing
	// plan must remain usable by the same username with an independently
	// minted second sign-in. The sign-in store reads browser_sessions.json
	// once at start (spec line 248: "Once, at gateway start. The file is not
	// watched; a hand edit while the gateway runs is not seen until the next
	// start"), so the second sign-in is seeded here, before the first
	// authenticated request loads the store — appending after it would be the
	// unseen hand edit the spec excludes.
	second := bindingSession(t, api, "binding-owner")
	plan, _ := bindingCreate(t, chain, first)
	selection := `{"scope":"agents","agent_ids":["` + specSourceID + `"]}`
	body := planIDBody(t, selection, plan.PlanId.String())
	firstExport := bindingCall(t, chain, first, http.MethodPost, "/api/v1/packages/export", body)
	planIDRequireDownload(t, firstExport, plan.FileName)

	require.NotEqual(t, first, second, "two independently minted sessions")
	cfg := api.agentLoop.GetConfig()
	require.Equal(t, "binding-owner", cfg.Gateway.Users[0].Username)
	require.Len(t, laneCSessionIDs(t, api.homePath, "binding-owner"), 2,
		"the second sign-in joined the store instead of replacing the first (FR-078)")
	bindingCreate(t, chain, second) // second session independently authenticates
	for _, tc := range []struct {
		name, method, path, body string
	}{
		{"post_export", http.MethodPost, "/api/v1/packages/export", body},
		{"download", http.MethodGet, "/api/v1/packages/export/plan/" + plan.PlanId.String() + "/file", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := bindingCall(t, chain, second, tc.method, tc.path, tc.body)
			planIDRequireDownload(t, got, plan.FileName)
			manifest, files := decodePackageBytes(t, got.Body)
			require.Equal(t, map[string]any{"agent": float64(1)}, manifest["counts"])
			require.Equal(t, d1Body(2000), files[agentSoulPath(specSourceID)])
		})
	}
}
