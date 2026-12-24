package gateway

// packages_apply_auth_test.go: security review condition 1
// (/workspace/logs/1094/security/password-removal-review.md, ACCEPT WITH
// CONDITIONS) after the password was removed from the package routes (founder
// Q2 A, /workspace/omnipus-coordination/decisions/2026-12-04-founder-nine-topics-and-export-q1-q2.md):
// sign-in and the cross-site (CSRF) check still guard the apply route, and
// other routes keep their password check. The Undo rows join when the Undo
// route is built (step 3).
//
// Oracle: a call with no credentials and no CSRF pair is 403 "csrf cookie
// missing" (the CSRF gate runs first); an unauthenticated call that passes
// the CSRF gate, or a wrong bearer token, is 401; a browser
// session whose CSRF cookie and header differ is 403 "csrf token mismatch";
// each refusal leaves the staging ready and creates no agent; a signed-in,
// same-site call without any password header is 200; the God Mode switch
// still answers 403 without the password consent header.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

func TestPackageApplyUndo_AuthAndCSRFUnchanged(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	// The sign-in lives in the browser sign-in store (FR-100, spec line 287,
	// P3-B ruling 1); the cookie is "<id>.<secret>" (FR-077). The old
	// single-slot session_token_hash seeding is removed (spec line 289).
	plaintext, _ := laneCSeedStoreUser(t, api.homePath, "apply-auth-user")
	cfg := api.agentLoop.GetConfig()
	cfg.Gateway.Users = []config.UserConfig{{
		Username:  "apply-auth-user",
		TokenHash: hashBearer(t, packageTestBearer),
	}}
	chain := buildProductionMiddlewareChain(api, packageRouteMux(t, api))
	ws := createWorkspaceViaAPI(t, api, "Research", "notes")
	id := b1StageReady(t, api)
	path := "/api/v1/packages/import/" + id + "/apply"
	body := applyBody("new", ws)
	agentsBefore := len(api.agentLoop.GetConfig().Agents.List)
	send := func(t *testing.T, hdr map[string]string) packageHTTP {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(packageCtx(t))
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		w := newPackageDeadlineRecorder()
		chain.ServeHTTP(w, req)
		return packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()}
	}
	session := "omnipus-session=" + plaintext
	refusals := []struct {
		name   string
		hdr    map[string]string
		status int
		body   string // a lower-case fragment of the refusal body
	}{
		// The CSRF gate runs before sign-in for a browser-style request: with no
		// credentials and no CSRF pair it is refused first.
		{"no sign-in, no CSRF pair", nil, http.StatusForbidden, "csrf cookie missing"},
		{"no sign-in, CSRF pair present", map[string]string{"Cookie": "csrf=tok-a", "X-CSRF-Token": "tok-a"},
			http.StatusUnauthorized, ""},
		{"wrong bearer token", map[string]string{"Authorization": "Bearer not-the-token"}, http.StatusUnauthorized, ""},
		{"cross-site: CSRF cookie and header differ",
			map[string]string{"Cookie": session + "; csrf=tok-a", "X-CSRF-Token": "tok-b"},
			http.StatusForbidden, "csrf token mismatch"},
	}
	for _, tc := range refusals {
		t.Run("apply refused: "+tc.name, func(t *testing.T) {
			got := send(t, tc.hdr)
			require.Equal(t, tc.status, got.Code, "body=%s", got.Body)
			require.Contains(t, strings.ToLower(string(got.Body)), tc.body)
			st, err := api.packageRegistry().State(id)
			require.NoError(t, err)
			require.Equal(t, omnpkg.StagingReady, st, "the refusal happens before the handler: the staging is still ready")
			require.Len(t, api.agentLoop.GetConfig().Agents.List, agentsBefore, "no agent was created")
		})
	}

	t.Run("apply allowed: signed in, same site, no password header", func(t *testing.T) {
		got := send(t, map[string]string{"Cookie": session + "; csrf=tok-a", "X-CSRF-Token": "tok-a"})
		require.Equal(t, http.StatusOK, got.Code, "no X-Reauth-Token is needed any more; body=%s", got.Body)
		require.Len(t, decodeResult(t, got.Body).Created, 1)
	})

	t.Run("other routes keep their password check: God Mode", func(t *testing.T) {
		if !sandbox.GodModeAvailable {
			t.Skip("requires GodModeAvailable=true (default build)")
		}
		gm := newTestRestAPIWithHome(t)
		gm.allowGodMode = true
		r := httptest.NewRequest(http.MethodPost, "/api/v1/gateway/god-mode", strings.NewReader(`{"enabled":true}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		gm.HandleGodMode(w, withReAuthAdminNoToken(r))
		require.Equal(t, http.StatusForbidden, w.Code, "God Mode without the password consent is refused; body=%s", w.Body.String())
		require.False(t, gm.agentLoop.GetConfig().Sandbox.GodMode, "nothing changed")
	})
}
