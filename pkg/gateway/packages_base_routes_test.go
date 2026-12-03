package gateway

// BASE-T20 — routes guarded; stub cut check (spec-base.md BASE-19, BASE-21,
// scenario BASE-S-21). Oracles: BASE-19 (new frozen routes registered with
// B1's guards from the interface commit; unbuilt handlers answer 501
// not_built; the cut check fails while any does) and BASE-21 (B1's route
// guards, the "never resent" rule and body limits on every new route;
// negative auth tests per route).
//
// BASE-S-21 pins the interface-commit state itself: 501 with a session, 401
// without. This file asserts both sides: the guards are permanent; the stub
// check is red while a handler still answers 501 (that red IS S-21's first
// line, and its absence at the cut is the BASE DONE gate).

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// baseNewRoutes are the frozen new operations of Part 2.3.
var baseNewRoutes = []struct {
	name string
	call func(t *testing.T, api *restAPI) packageHTTP
}{
	{"getPackageCatalog", func(t *testing.T, api *restAPI) packageHTTP {
		return callCatalog(t, api)
	}},
	// r3 I15: the preview read is REPLACED by the replan write —
	// replanPackageImport, POST /packages/import/{staging_id}/preview with a
	// PackageImportPlanRequest body {mode, decisions}. The GET form is gone.
	{"replanPackageImport", func(t *testing.T, api *restAPI) packageHTTP {
		raw := baseGWV3WithKinds(t, []string{"b2-source-00"}, []string{"Base Agent"}, nil)
		staging := baseStagedUpload(t, api, raw)
		req := packageAuthRequest(t, http.MethodPost, "/api/v1/packages/import/"+staging+"/preview",
			strings.NewReader(`{"mode":"new","decisions":[]}`))
		req.Header.Set("Content-Type", "application/json")
		return serveRegisteredPackage(t, api, req)
	}},
}

func TestBaseRoutesGuarded(t *testing.T) {
	for _, route := range baseNewRoutes {
		t.Run(route.name+" without sign-in is 401", func(t *testing.T) {
			api := packageAPI(t)
			mux := packageRouteMux(t, api)
			// no Authorization header at all
			var req *http.Request
			if route.name == "getPackageCatalog" {
				req = httptest.NewRequest(http.MethodGet, "/api/v1/packages/catalog", nil)
			} else {
				// r3 I15: the replan is a POST with a body.
				req = httptest.NewRequest(http.MethodPost, "/api/v1/packages/import/stg-x/preview",
					strings.NewReader(`{"mode":"new","decisions":[]}`))
				req.Header.Set("Content-Type", "application/json")
			}
			req = req.WithContext(packageCtx(t))
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			require.Equal(t, http.StatusUnauthorized, w.Code,
				"%s must answer 401 without sign-in (BASE-21 negative auth per route); body=%s",
				route.name, w.Body.String())
		})

		t.Run(route.name+" under developer bypass is 503", func(t *testing.T) {
			// The landed b1PlanProbe bypass branch: no env token, bypass on,
			// the sentinel bearer reaches RequireNotBypass.
			api := packageAPI(t)
			mux := packageRouteMux(t, api)
			t.Setenv("OMNIPUS_BEARER_TOKEN", "")
			cfg := api.agentLoop.GetConfig()
			cfg.Gateway.DevModeBypass = true
			var req *http.Request
			if route.name == "getPackageCatalog" {
				req = httptest.NewRequest(http.MethodGet, "/api/v1/packages/catalog", nil)
			} else {
				// r3 I15: the replan is a POST with a body.
				req = httptest.NewRequest(http.MethodPost, "/api/v1/packages/import/stg-x/preview",
					strings.NewReader(`{"mode":"new","decisions":[]}`))
				req.Header.Set("Content-Type", "application/json")
			}
			req.Header.Set("Authorization", "Bearer dev-mode-bypass-sentinel")
			req = req.WithContext(putConfigSnapshot(packageCtx(t), cfg))
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			require.Equal(t, http.StatusServiceUnavailable, w.Code,
				"%s must refuse while developer bypass is on (BASE-21); body=%s", route.name, w.Body.String())
		})

		t.Run(route.name+" refuses the wrong method with 405 on its own path", func(t *testing.T) {
			api := packageAPI(t)
			mux := packageRouteMux(t, api)
			// Probe the route's OWN path with the wrong method: DELETE is
			// wrong for the catalog; GET is wrong for the replan (r3 I15:
			// the preview read is a POST now — the landed GET form must 405).
			method, path := http.MethodDelete, "/api/v1/packages/catalog"
			if route.name != "getPackageCatalog" {
				method, path = http.MethodGet, "/api/v1/packages/import/stg-x/preview"
			}
			req := packageAuthRequest(t, method, path, nil)
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			require.Equal(t, http.StatusMethodNotAllowed, w.Code,
				"BASE-21: %s must carry B1's method guard on %s %s; body=%s", route.name, method, path, w.Body.String())
		})
	}
}

// TestBaseNoStubAtCut — BASE-19: no new frozen route may answer 501
// not_built. The spec runs it at the cut with OMNIPUS_CUT_CHECK=1; the
// assertion runs on every run so the red state is never hidden behind an
// env var. While BE1's interface stubs are in, this test is RED (which is
// exactly BASE-S-21's first line); at BASE DONE it must be green.
func TestBaseNoStubAtCut(t *testing.T) {
	cutCheck := os.Getenv("OMNIPUS_CUT_CHECK")
	resetBaseGWKinds(t)
	api := packageAPI(t)
	usePackageSeams(t)
	for _, route := range baseNewRoutes {
		t.Run(route.name, func(t *testing.T) {
			got := route.call(t, api)
			var doc map[string]any
			_ = json.Unmarshal(got.Body, &doc)
			code, _ := doc["code"].(string)
			require.NotEqual(t, "not_built", code,
				"BASE-19: %s still answers not_built (cut check %q) — no stub may remain at the cut; body=%s",
				route.name, cutCheck, got.Body)
			require.NotEqual(t, http.StatusNotImplemented, got.Code,
				"BASE-19: %s still answers 501; body=%s", route.name, got.Body)
		})
	}
}

// TestBaseNewRoutesAreRegistered proves the routes exist at all: a 404 on
// the registered mux for a malformed-but-present path would mean the route
// is missing (the Definition-of-Done reachability rule).
func TestBaseNewRoutesAreRegistered(t *testing.T) {
	api := packageAPI(t)
	mux := packageRouteMux(t, api)
	req := packageAuthRequest(t, http.MethodGet, "/api/v1/packages/catalog", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	require.NotEqual(t, http.StatusNotFound, w.Code,
		"the catalog route must be registered (BASE-19); got %d body=%s", w.Code, strings.TrimSpace(w.Body.String()))
}
