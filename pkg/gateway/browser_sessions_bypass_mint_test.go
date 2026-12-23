// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_bypass_mint_test.go — tests for #1096: the
// gateway.dev_mode_bypass cookie path (spec FR-092; the signed-in-browsers
// spec's credentials × endpoints table and mint rows):
//
//	TestBrowserSessions_BypassLiveCookieMintsAndRefusal — with
//	dev_mode_bypass=true, the four oracle items:
//
//	(1) a request with NO Authorization header but the session cookie of a
//	    LIVE browser sign-in can mint a preview token: 201 — the same
//	    preview-mint route the e2e "preview-headed" test uses
//	    (POST /api/v1/library/preview-token, the API's only success status).
//	    The minted preview URL then serves the granted bytes: 200, the body
//	    carries the document (FR-092 positive control — a link that never
//	    worked would make the post-end refusal meaningless).
//	(2) bypass with a still-live cookie: the three sign-in list endpoints
//	    answer 403 person_session_required (spec :926 credentials × endpoints
//	    table, "dev bypass on" row: 403 person_session_required ×3). The 403
//	    body carries error + code only — no identity — because the person
//	    gate refuses before any identity resolution.
//	(3) after that sign-in is ended, the same cookie is refused: the mint
//	    answers 401 with the mint handler's fixed refusal text (spec :283,
//	    C-1 item 6 / FR-095: a preview mint that authenticates after the end
//	    checks the published set again under the grant store's lock and is
//	    refused if the id is ended); and the SAME minted URL now answers the
//	    unknown-token refusal — 404, none of the granted bytes (spec :527: a
//	    link minted by an ended sign-in gets the same refusal an unknown
//	    preview token gets today; FR-092).
//	(4) bypass with NO Authorization header and NO session cookie — the
//	    request still carries the CSRF pair a browser page carries: 401
//	    "preview tokens can only be minted by an authenticated session"
//	    (the mint handler's fixed refusal text).
//
// Oracles come from the spec and the release behaviour,
// never from the new code. The env is the real HTTP surface: production
// route registration (registerAdditionalEndpoints) under the boot's CSRF
// middleware, the real browser_sessions.json store loaded from the seeded
// file, and a real workspace record + Library document on disk. The ONLY
// fixture override is cfg.Gateway.DevModeBypass=true.
//
// The ended state in (3) is reached through the production store path
// (Store.Do + Tx.End, CauseSignOut) — the same call HandleLogout makes —
// because under bypass the HTTP ending routes are 403 person_session_required
// BY SPEC (the :926 row this same test asserts in (2)); the store call is
// fixture mechanics, never the oracle.
package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/gateway/browsersession"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/onboarding"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const (
	// laneCBypassMintWS is the fixture workspace the mint opens. validateEntityID
	// refuses separators and dot segments; a plain lowercase-dash id is safe.
	laneCBypassMintWS = "lanec-bypass-ws"
	// laneCBypassMintDoc is the workspace-relative Library document the mint
	// grants a file-scope preview of (the existing browser-sessions preview
	// test's document shape).
	laneCBypassMintDoc = "doc.html"
	// laneCBypassMintBody is that document's bytes; only their existence
	// matters (the mint's StatFile read check).
	laneCBypassMintBody = "<html><body>lanec bypass mint document bytes</body></html>"
)

// laneCBypassMintGateway is laneCStartGatewayCfg with the api handle kept, so
// the test can reach the production sign-in store for (3)'s ended state, and
// with gateway.dev_mode_bypass=true — this file's mode under test. Everything
// else mirrors laneCStartGatewayCfg exactly: fresh auth limiters (#598), the
// config written to disk, the production registration, the boot's CSRF
// middleware wiring (gateway_boot.go, CSRF double-submit).
func laneCBypassMintGateway(t *testing.T, home string) (*restAPI, *httptest.Server) {
	t.Helper()
	cfg := laneCFixtureConfig(home)
	cfg.Gateway.DevModeBypass = true
	laneCFreshAuthLimiters(t)
	laneCWriteConfig(t, home, cfg)
	msgBus := bus.NewMessageBus()
	al := mustAgentLoop(t, cfg, msgBus, &restMockProvider{})
	api := &restAPI{
		agentLoop:     al,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(home),
		homePath:      home,
		taskStore:     task.New(home + "/tasks"),
	}
	mux := http.NewServeMux()
	api.registerAdditionalEndpoints(&testMuxRegistrar{mux: mux})
	mux.Handle("/api/v1/config", api.withAuth(withRateLimit(configLimiter, api.HandleConfig)))
	csrfMW := middleware.CSRFMiddleware(
		middleware.WithDefaultExempts(),
		middleware.WithExemptPaths(activeAuthMode(api).csrfExemptPaths...),
		middleware.WithClientIPFunc(api.clientIPWithLiveFallback),
	)
	srv := httptest.NewServer(csrfMW(mux))
	t.Cleanup(srv.Close)
	return api, srv
}

// laneCBypassMintFixture writes the workspace record (workspace.Exists checks
// workspaces/<id>.json) and the Library document the mint's StatFile check
// opens, exactly where the existing browser-sessions preview test writes its
// document (workspace.SafeWorkDir).
func laneCBypassMintFixture(t *testing.T, home string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(home, "workspaces"), 0o700),
		"the workspaces record directory must exist before the record is written")
	require.NoError(t, os.WriteFile(filepath.Join(home, "workspaces", laneCBypassMintWS+".json"), []byte("{}"), 0o600),
		"the fixture workspace record must exist (workspace.Exists)")
	workDir, err := workspace.SafeWorkDir(home, laneCBypassMintWS)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(workDir, 0o700),
		"the work tree must exist before the document is written")
	require.NoError(t, os.WriteFile(filepath.Join(workDir, laneCBypassMintDoc), []byte(laneCBypassMintBody), 0o600))
}

// laneCBypassMintBodyWire is the mint request body the route takes:
// workspace-relative file path, file scope — the existing browser-sessions
// preview test's Library mint body, on the route the e2e "preview-headed"
// test uses.
func laneCBypassMintBodyWire() map[string]any {
	return map[string]any{
		"workspace_id": laneCBypassMintWS,
		"path":         laneCBypassMintDoc,
		"scope":        "file",
	}
}

// laneCBypassMintGetURL GETs the minted preview URL with the server's own
// client: preview links are token-only URLs — no cookies, no Authorization.
func laneCBypassMintGetURL(t *testing.T, srv *httptest.Server, path string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	require.NoError(t, err)
	res, err := srv.Client().Do(req)
	require.NoError(t, err)
	return res
}

// TestBrowserSessions_BypassLiveCookieMintsAndRefusal — the four
// oracle items above, on the real HTTP surface.
func TestBrowserSessions_BypassLiveCookieMintsAndRefusal(t *testing.T) {
	home := t.TempDir()
	laneCBypassMintFixture(t, home)
	// One LIVE browser sign-in seeded into browser_sessions.json before the
	// gateway starts; the store loads the file at registration.
	_, entry := laneCSeedStoreUser(t, home, laneCUsername)

	api, srv := laneCBypassMintGateway(t, home)
	b := laneCBrowserFromEntry(t, srv, entry)

	// (1) bypass + LIVE cookie, no Authorization header: 201; then the minted
	// preview URL serves the granted bytes (the FR-092 positive control).
	res := b.do(http.MethodPost, "/api/v1/library/preview-token", laneCBypassMintBodyWire(), true)
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusCreated,
		"a LIVE browser sign-in's cookie must mint a preview token under dev_mode_bypass "+
			"(#1096 FR-092: the same preview-mint route the e2e preview-headed test uses)")
	minted := laneCDecode(t, res)
	require.NotEmpty(t, minted["token"], "the 201 mint must return a token (the grant the url points at)")
	mintedURL, _ := minted["url"].(string)
	require.NotEmpty(t, mintedURL, "the 201 mint must return the preview url (the mint's response shape)")
	resServed := laneCBypassMintGetURL(t, srv, mintedURL)
	defer resServed.Body.Close()
	laneCRequireStatus(t, resServed, http.StatusOK,
		"the minted preview URL must serve the granted bytes while the sign-in is live (FR-092 positive control)")
	require.Contains(t, laneCReadBody(t, resServed), laneCBypassMintBody,
		"the served body must carry the granted document bytes")

	// (2) bypass + STILL-LIVE cookie: the three sign-in list endpoints still
	// 403 person_session_required (spec :926, "dev bypass on" row). The 403
	// body carries error + code only — no identity — because the person gate
	// refuses before any identity resolution; there is no bypass identity to
	// assert on the wire.
	rows := []struct {
		method, path, what string
	}{
		{http.MethodGet, "/api/v1/auth/browser-sessions", "list"},
		{http.MethodDelete, "/api/v1/auth/browser-sessions/" + entry.ID, "end one"},
		{http.MethodPost, "/api/v1/auth/browser-sessions/sign-out-others", "sign out the others"},
	}
	for _, row := range rows {
		resList := b.do(row.method, row.path, nil, true)
		laneCRequireStatus(t, resList, http.StatusForbidden,
			"the "+row.what+" route must stay behind the person gate under bypass "+
				"(spec :926: dev bypass on → 403 person_session_required)")
		got := laneCDecode(t, resList)
		require.Equal(t, "person_session_required", got["code"],
			"the "+row.what+" refusal must carry the person_session_required code (spec :926)")
		resList.Body.Close()
	}

	// (3) the sign-in is ended, then the SAME cookie must be refused. Fixture
	// mechanics through the production store path (Store.Do + Tx.End,
	// CauseSignOut — the call HandleLogout makes): under bypass the HTTP
	// ending routes are 403 by spec, which (2) asserts.
	store := api.signInStore()
	require.NotNil(t, store, "the sign-in store must be live after registration")
	var endErr error
	require.NoError(t, store.Do("sign-out", "logout", func(tx *browsersession.Tx) error {
		_, endErr = tx.End(laneCUsername, []string{entry.ID}, browsersession.CauseSignOut)
		return nil
	}), "the fixture end must persist through the store")
	require.NoError(t, endErr, "ending the fixture sign-in must succeed")

	res2 := b.do(http.MethodPost, "/api/v1/library/preview-token", laneCBypassMintBodyWire(), true)
	defer res2.Body.Close()
	laneCRequireStatus(t, res2, http.StatusUnauthorized,
		"an ENDED sign-in's cookie must not mint a preview token under bypass "+
			"(spec :283, C-1 item 6 / FR-095: a mint authenticating after the end is refused)")
	refused := laneCDecode(t, res2)
	require.Equal(t, "preview tokens can only be minted by an authenticated session", refused["error"],
		"the ended sign-in's refusal must be the mint handler's fixed refusal text")

	// The SAME minted URL after the end: the unknown-token refusal — 404,
	// none of the granted bytes (spec :527; FR-092: a fresh request with a
	// revoked grant must be refused as an unknown grant is refused today —
	// the refusal status the existing browser-sessions preview test pins).
	resRevoked := laneCBypassMintGetURL(t, srv, mintedURL)
	defer resRevoked.Body.Close()
	laneCRequireStatus(t, resRevoked, http.StatusNotFound,
		"the minted preview URL must answer the unknown-token refusal after the sign-in ends (spec :527)")
	require.NotContains(t, laneCReadBody(t, resRevoked), laneCBypassMintBody,
		"the refusal must not carry the granted document bytes")

	// (4) bypass with NO Authorization header and NO session cookie: 401 with
	// the mint handler's fixed refusal text. The request carries the CSRF pair the
	// same way (1) does (cookie + matching X-CSRF-Token header) so it passes
	// the CSRF gate and reaches the mint handler — the refusal must come from
	// the mint, never from CSRFMiddleware. No jar: the CSRF cookie is the
	// ONLY cookie attached, never a session cookie.
	body, err := json.Marshal(laneCBypassMintBodyWire())
	require.NoError(t, err)
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/library/preview-token", bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Csrf-Token", laneCFixtureCSRF)
	req.AddCookie(&http.Cookie{Name: laneCCSRFCookie, Value: laneCFixtureCSRF})
	res3, err := (&http.Client{}).Do(req)
	require.NoError(t, err)
	defer res3.Body.Close()
	laneCRequireStatus(t, res3, http.StatusUnauthorized,
		"bypass with no session credential (CSRF pair present) must answer the mint's fixed 401 refusal")
	refusedNone := laneCDecode(t, res3)
	require.Equal(t, "preview tokens can only be minted by an authenticated session", refusedNone["error"],
		"the no-credential refusal must carry the mint handler's exact message")
}
