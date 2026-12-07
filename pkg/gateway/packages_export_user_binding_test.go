package gateway

// CA F2/F3 acceptance: a plan belongs to a signed-in user, not to a browser
// session token. All calls use real cookie authentication and registered routes.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func bindingSession(t *testing.T, username string) (string, config.UserConfig) {
	t.Helper()
	plain, hash, err := middleware.MintSessionToken()
	require.NoError(t, err)
	return plain, config.UserConfig{Username: username, SessionTokenHash: config.BcryptHash(hash)}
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
	aCookie, a := bindingSession(t, "binding-owner")
	bCookie, b := bindingSession(t, "binding-other")
	require.NotEqual(t, a.Username, b.Username, "different people, not a second cookie for the same person")
	require.NotEqual(t, aCookie, bCookie)
	cfg := api.agentLoop.GetConfig()
	cfg.Gateway.DevModeBypass = false
	cfg.Gateway.Users = []config.UserConfig{a, b}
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
	plan, _ := bindingCreate(t, chain, first)
	selection := `{"scope":"agents","agent_ids":["` + specSourceID + `"]}`
	body := planIDBody(t, selection, plan.PlanId.String())
	firstExport := bindingCall(t, chain, first, http.MethodPost, "/api/v1/packages/export", body)
	planIDRequireDownload(t, firstExport, plan.FileName)

	// The product stores ONE session-token hash per user. Model a subsequent
	// sign-in by replacing that hash, not by inventing duplicate user records or
	// an unsupported simultaneous-session store. The existing plan must remain
	// usable by the same username with an independently minted second token.
	second, user := bindingSession(t, "binding-owner")
	require.NotEqual(t, first, second, "two independently minted sessions")
	cfg := api.agentLoop.GetConfig()
	require.Equal(t, user.Username, cfg.Gateway.Users[0].Username)
	cfg.Gateway.Users[0].SessionTokenHash = user.SessionTokenHash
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
