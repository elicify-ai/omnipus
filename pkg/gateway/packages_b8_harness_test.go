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
	"github.com/stretchr/testify/require"
)

const b8LiveAgentID = "81818181-8181-4181-8181-818181818181"

// not-wire-format: local fixture bookkeeping. All HTTP carriers below use gen.
type b8GatewayFixture struct {
	api          *restAPI
	chain        http.Handler
	first, other string
	id, ws       string
}

// newB8GatewayFixture uses real cookie sign-in for two DIFFERENT people.
// Upload, replan and apply use registered production routes. Only reload is
// replaced at the external activation edge; no planner/store/undo is mocked.
func newB8GatewayFixture(t *testing.T, target bool) *b8GatewayFixture {
	t.Helper()
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	f := &b8GatewayFixture{api: packageAPI(t)}
	f.ws = createWorkspaceViaAPI(t, f.api, "B8 destination", "")
	if target {
		seedListedAgent(t, f.api, config.AgentConfig{ID: b8LiveAgentID, Name: " writer ", Type: "custom", Description: "local description"})
	}
	// FR-100 seeding (spec line 287, P3-B ruling 1): each sign-in lives in
	// browser_sessions.json under the api's home; each cookie is
	// "<id>.<secret>" (FR-077).
	first := bindingSession(t, f.api, "b8-first-person")
	other := bindingSession(t, f.api, "b8-other-person")
	require.NotEqual(t, first, other)
	// Checker F9: the distinct-person premise is OBSERVED, not assumed — each
	// cookie is resolved to the account it authenticates as through the store's
	// own Authenticate (the product's resolution path, FR-092), and the two
	// accounts must differ; the different-cookie guard stays.
	firstUser := laneCCookieAccount(t, f.api, first)
	otherUser := laneCCookieAccount(t, f.api, other)
	require.Equal(t, "b8-first-person", firstUser, "fixture: the first cookie authenticates as b8-first-person")
	require.Equal(t, "b8-other-person", otherUser, "fixture: the other cookie authenticates as b8-other-person")
	require.NotEqual(t, firstUser, otherUser,
		"fixture: two different people — a seeding error that gave both cookies to one account must fail here")
	f.first, f.other = first, other
	cfg := f.api.agentLoop.GetConfig()
	cfg.Gateway.DevModeBypass = false
	cfg.Gateway.Users = []config.UserConfig{{Username: "b8-first-person"}, {Username: "b8-other-person"}}
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	f.chain = buildProductionMiddlewareChain(f.api, packageRouteMux(t, f.api))
	got := b8SessionCall(t, f.chain, first, http.MethodPost, "/api/v1/packages/import", "application/octet-stream", validMainPackage(t))
	require.Equal(t, http.StatusCreated, got.Code, "fixture: real signed-in upload; body=%s", got.Body)
	var p gen.PackageImportPreview
	require.NoError(t, json.Unmarshal(got.Body, &p))
	require.NotEmpty(t, p.StagingId)
	f.id = p.StagingId
	return f
}

func b8SessionCall(t *testing.T, chain http.Handler, cookie, method, path, contentType string, body []byte) packageHTTP {
	t.Helper()
	r := httptest.NewRequest(method, path, bytes.NewReader(body)).WithContext(packageCtx(t))
	r.Header.Set("Content-Type", contentType)
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: cookie})
	}
	// Always valid CSRF, including unauthenticated controls: 401 must be
	// reached behind CSRF, not confused with an earlier 403.
	r.AddCookie(&http.Cookie{Name: "csrf", Value: "b8-csrf"})
	r.Header.Set("X-Csrf-Token", "b8-csrf")
	w := newPackageDeadlineRecorder()
	chain.ServeHTTP(w, r)
	return packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()}
}

func b8JSON(t *testing.T, value any) []byte {
	t.Helper()
	b, err := json.Marshal(value)
	require.NoError(t, err)
	return b
}

func b8Replan(t *testing.T, f *b8GatewayFixture, cookie, mode string, decisions []gen.PackageImportDecision) packageHTTP {
	t.Helper()
	r := gen.PackageImportPlanRequest{Mode: gen.PackageImportPlanRequestMode(mode)}
	if decisions != nil {
		r.Decisions = &decisions
	}
	return b8SessionCall(t, f.chain, cookie, http.MethodPost, "/api/v1/packages/import/"+f.id+"/preview", "application/json", b8JSON(t, r))
}

func b8Apply(t *testing.T, f *b8GatewayFixture, cookie, mode string, digest *string, decisions []gen.PackageImportDecision) packageHTTP {
	t.Helper()
	r := gen.PackageImportApplyRequest{Mode: gen.PackageImportApplyRequestMode(mode), WorkspaceId: &f.ws, PlanDigest: digest}
	if decisions != nil {
		r.Decisions = &decisions
	}
	return b8SessionCall(t, f.chain, cookie, http.MethodPost, "/api/v1/packages/import/"+f.id+"/apply", "application/json", b8JSON(t, r))
}

func b8AgentRow(t *testing.T, got packageHTTP) (gen.PackageImportPreview, gen.PackageItemRow) {
	t.Helper()
	require.Equal(t, http.StatusOK, got.Code, "B8 replan must execute, not 501; body=%s", got.Body)
	var p gen.PackageImportPreview
	require.NoError(t, json.Unmarshal(got.Body, &p))
	require.NotNil(t, p.Items)
	var rows []gen.PackageItemRow
	for _, row := range *p.Items {
		if row.Ref == "agent:"+specSourceID {
			rows = append(rows, row)
		}
	}
	require.Len(t, rows, 1, "exactly the bundled agent, not a row learned from output")
	return p, rows[0]
}
