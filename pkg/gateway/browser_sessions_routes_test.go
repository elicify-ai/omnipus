// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_routes_test.go — RED tests for #1096 lane C:
// order 9  TestBrowserSessions_ListEndSignOutOthers (the three routes, D-7
//
//	rows 1–11; failed saves through the FR-099 seam are separate
//	subtests that fail loudly naming the missing seam)
//
// order 11 TestBrowserSessions_PersonOnly (the credential matrix, US-8 AS7)
// order 12 TestBrowserSessions_BearerNeverActsAsBrowser (FR-081)
// order 23 TestBrowserSessions_RouteTable (registered behind withAuth +
//
//	RequirePersonSession in local AND platform mode — FR-080)
//
// RED on release: none of the three routes exists — every row fails with 404
// naming the missing route, except the FR-099 seam rows which fail with the
// BLOCKED fatal. Exact bodies come from spec C-1, never from the code.
package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// C-1 fixed error bodies (exact; spec "Fixed error bodies" table).
const (
	laneCErrNotFound   = `{"error":"no signed-in browser with this id","code":"browser_session_not_found"}`
	laneCErrIsCurrent  = `{"error":"this is the browser you are using; use sign out instead","code":"browser_session_is_current"}`
	laneCErrRequired   = `{"error":"only a signed-in browser can sign out other browsers","code":"browser_session_required"}`
	laneCErrUnsavedEnd = `{"error":"Signed out, but the change could not be saved"}`
)

// laneCRequireExactBody asserts the response body is exactly want — C-1:
// "Fixed error bodies (exact, so tests can compare whole bodies)". The
// comparison is at the JSON-semantic level: the C-1 table pins the members
// and their values, not a serialization key order (JSON objects are
// unordered, and Go's encoder orders object keys alphabetically). Decoding
// both sides and comparing the objects still rejects an extra member, a
// missing member, a wrong value and trailing text alike.
func laneCRequireExactBody(t *testing.T, res *http.Response, want string, what string) {
	t.Helper()
	body := laneCReadBody(t, res)
	var gotObj, wantObj map[string]any
	require.NoError(t, json.Unmarshal([]byte(strings.TrimSpace(body)), &gotObj),
		"%s: the body must be one JSON object, got: %s", what, body)
	require.NoError(t, json.Unmarshal([]byte(want), &wantObj),
		"%s: the C-1 expected body must be valid JSON (test bug)", what)
	require.Equal(t, wantObj, gotObj, "%s: body must be exactly the C-1 fixed body", what)
}

// laneCFixtureTwoLive starts a gateway with two live fixture sign-ins:
// "aaaaaaaaaaaaaaaa" (A) and "bbbbbbbbbbbbbbbb" (B), plus one valid account
// bearer token (the #1595 script credential).
func laneCFixtureTwoLive(t *testing.T) *httptestServerShim {
	t.Helper()
	home := t.TempDir()
	laneCWriteSessionsFile(t, home, laneCUsername, []laneCSignInEntry{
		laneCMintEntry("aaaaaaaaaaaaaaaa", laneCTenEntries()[0].IssuedAt, "Chrome on macOS", "desktop"),
		laneCMintEntry("bbbbbbbbbbbbbbbb", laneCTenEntries()[1].IssuedAt, "Safari on iPadOS", "tablet"),
	})
	srv := laneCStartGatewayCfg(t, laneCFixtureConfigWithBearer(home), home)
	browsers := map[string]*laneCBrowser{
		"aaaaaaaaaaaaaaaa": laneCBrowserFromEntry(t, srv, laneCMintEntry("aaaaaaaaaaaaaaaa", laneCTenEntries()[0].IssuedAt, "Chrome on macOS", "desktop")),
		"bbbbbbbbbbbbbbbb": laneCBrowserFromEntry(t, srv, laneCMintEntry("bbbbbbbbbbbbbbbb", laneCTenEntries()[1].IssuedAt, "Safari on iPadOS", "tablet")),
	}
	return &httptestServerShim{srv: srv, home: home, browsers: browsers, t: t}
}

// TestBrowserSessions_ListEndSignOutOthers — order 9, D-7.
func TestBrowserSessions_ListEndSignOutOthers(t *testing.T) {
	t.Run("D-7 row 1: End another live sign-in → 204, refused next, removed from disk", func(t *testing.T) {
		g := laneCFixtureTwoLive(t)
		a := g.browsers["aaaaaaaaaaaaaaaa"]

		res := a.do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusNoContent,
			"row 1: DELETE of another live sign-in ends it (no /auth/browser-sessions route on release)")

		resB := g.browsers["bbbbbbbbbbbbbbbb"].do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
		defer resB.Body.Close()
		laneCRequireStatus(t, resB, http.StatusUnauthorized, "row 1: the ended sign-in is refused next")

		file := laneCSessionIDs(t, g.home, laneCUsername)
		require.NotContains(t, file, "bbbbbbbbbbbbbbbb", "row 1: the entry is removed from disk")
	})

	t.Run("D-7 row 2: End the caller's own sign-in → 409 browser_session_is_current (exact body)", func(t *testing.T) {
		g := laneCFixtureTwoLive(t)
		a := g.browsers["aaaaaaaaaaaaaaaa"]
		// Row 2 is the COOKIE caller. A cookie caller reaches the handler
		// only with the matching CSRF pair, which the real sign-in flow puts
		// in the browser's jar (cookie) and header (X-CSRF-Token); the SPA
		// always has it after sign-in. laneCBrowserFromEntry seeds exactly
		// that pair — cookie laneCCSRFCookie in the jar, csrf echoed in the
		// header — so the caller here is shape-identical to the SPA's.
		res := a.do(http.MethodDelete, "/api/v1/auth/browser-sessions/aaaaaaaaaaaaaaaa", nil, true)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusConflict, "row 2: the caller's own sign-in answers 409")
		laneCRequireExactBody(t, res, laneCErrIsCurrent, "row 2")
	})

	formRow := func(name, id string) func(*testing.T) {
		return func(t *testing.T) {
			g := laneCFixtureTwoLive(t)
			a := g.browsers["aaaaaaaaaaaaaaaa"]
			// D-7 rows 3–7 are answered by the handler; the CSRF gate sits in
			// front, so a fixture browser without a CSRF cookie would get 403
			// at GREEN. The spec's rows pin the HANDLER body, so this subtest
			// rides a bearer caller where the shape rules are reachable
			// without a CSRF pair (row 8 proves a bearer caller gets the same
			// 404 for an unknown id). On release: 404 (no route).
			_ = a // the cookie caller exists in the fixture; rows 3–7 pin the handler body
			// The {id} route is DELETE-only in the contract; a GET answers
			// 405 before the handler (BE report 5b, D-7 rows 3/6/7).
			res := laneCBearerDo(t, g.srv, laneCFixtureBearerRaw(900), http.MethodDelete,
				"/api/v1/auth/browser-sessions/"+id)
			defer res.Body.Close()
			laneCRequireStatus(t, res, http.StatusNotFound, name+": one fixed 404 body")
			laneCRequireExactBody(t, res, laneCErrNotFound, name)
		}
	}

	t.Run("D-7 row 3: well-formed unknown id → 404 fixed body", formRow("row 3", "cccccccccccccccc"))
	t.Run("D-7 row 6: `abc` (fails the pattern) → 404 fixed body", formRow("row 6", "abc"))
	t.Run("D-7 row 7: 16 chars with `/` encoded → 404 fixed body", formRow("row 7", "dddd%2Fdddddddd1"))

	t.Run("D-7 row 8: bearer caller ends another live sign-in → 204, no CSRF", func(t *testing.T) {
		g := laneCFixtureTwoLive(t)
		req, err := http.NewRequest(http.MethodDelete, g.srv.URL+"/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+laneCFixtureBearerRaw(900))
		resDel, err := g.srv.Client().Do(req)
		require.NoError(t, err)
		defer resDel.Body.Close()
		laneCRequireStatus(t, resDel, http.StatusNoContent,
			"row 8: a bearer caller has no current sign-in to protect and no CSRF to check")
	})

	t.Run("D-7 rows 9–10: cookie caller without/mismatched CSRF → today's 403, sign-in still live", func(t *testing.T) {
		g := laneCFixtureTwoLive(t)
		a := g.browsers["aaaaaaaaaaaaaaaa"]

		res := a.doFull(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, nil)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusForbidden, "row 9: missing X-CSRF-Token is refused by CSRF")

		resWrong := a.doFull(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil,
			map[string]any{"X-CSRF-Token": "not-the-cookie-value"})
		defer resWrong.Body.Close()
		laneCRequireStatus(t, resWrong, http.StatusForbidden, "row 10: mismatched X-CSRF-Token is refused")

		// Every sign-in is still live: B still authenticates.
		resB := g.browsers["bbbbbbbbbbbbbbbb"].do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
		defer resB.Body.Close()
		laneCRequireStatus(t, resB, http.StatusOK, "rows 9–10: the refusal ends no sign-in")
	})

	t.Run("D-7 row 11: cookie + bearer of the same account, no CSRF → 204 for another id, never 409", func(t *testing.T) {
		g := laneCFixtureTwoLive(t)
		// Browser A's cookie plus a valid bearer of the same account, no CSRF.
		a := g.browsers["aaaaaaaaaaaaaaaa"]
		res := a.doFull(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil,
			map[string]any{"Authorization": "Bearer " + laneCFixtureBearerRaw(900)})
		defer res.Body.Close()
		require.NotEqual(t, http.StatusConflict, res.StatusCode,
			"row 11: a bearer-authenticated request never acts as a browser sign-in (no 409 without a current sign-in)")
		laneCRequireStatus(t, res, http.StatusNoContent, "row 11: treated as a bearer request → 204")
	})

	// D-7 rows 12–14 and the sign-out-others failed saves drive the FR-099
	// write-failure seam (browser_sessions_seams_test.go). On release the
	// seam is nil: each row dies at its nil check with t.Fatal("BLOCKED: …")
	// naming the seam and the spec reference — never t.Skip. The full
	// assertion body sits below the check and runs the moment the builder
	// assigns the product seam.
	t.Run("D-7 row 12: End whose save fails → the uncoded 500, refused at once, entry still on disk", func(t *testing.T) {
		if laneCBrowserSessionsWriteFailSeam == nil {
			t.Fatal("BLOCKED: the FR-099 write-failure seam for browser_sessions.json not implemented on release - spec FR-099 (Test seam), D-7 row 12, order 9")
		}
		g := laneCFixtureTwoLive(t)
		a := g.browsers["aaaaaaaaaaaaaaaa"]
		ctrl := laneCArmedWriteFail(t)
		ctrl.setFailing(true) // arming installs the hook with failing=false; the row's save must fail (BE report 5a-2)

		res := a.do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusInternalServerError,
			"row 12: a failed save answers the uncoded 500 (FR-099)")
		laneCRequireExactBody(t, res, laneCErrUnsavedEnd,
			"row 12: body exactly {\"error\":\"Signed out, but the change could not be saved\"}, no code (FR-099)")

		// Refused at once: B's next request answers 401 and B is not listed.
		laneCAssertSignedOut(t, g.browsers["bbbbbbbbbbbbbbbb"], "row 12: B is refused at once (FR-099)")
		require.NotContains(t, laneCListedIDs(t, a), "bbbbbbbbbbbbbbbb", "row 12: B is no longer listed (FR-099)")

		// The entry is still on disk: the write failed.
		require.Contains(t, laneCSessionIDs(t, g.home, laneCUsername), "bbbbbbbbbbbbbbbb",
			"row 12: browser_sessions.json still holds B's entry (the save failed)")
		require.GreaterOrEqual(t, ctrl.Attempts(), 1,
			"row 12: the seam saw the failed write attempt (FR-099 records each attempted write)")
		// One ERROR logged naming the failed save, with no hash and no cookie:
		// the harness has no log sink — recorded as a known gap in the
		// test author's addendum.
	})

	t.Run("D-7 row 13: the same id again while the seam still fails → the one 404 body", func(t *testing.T) {
		if laneCBrowserSessionsWriteFailSeam == nil {
			t.Fatal("BLOCKED: the FR-099 write-failure seam for browser_sessions.json not implemented on release - spec FR-099 (Test seam), D-7 row 13, order 9")
		}
		g := laneCFixtureTwoLive(t)
		a := g.browsers["aaaaaaaaaaaaaaaa"]
		ctrl := laneCArmedWriteFail(t)
		ctrl.setFailing(true) // arming installs the hook with failing=false; both Ends must fail (BE report 5a-2)

		res := a.do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusInternalServerError, "row 13 setup: the first End's save fails (row 12)")

		res2 := a.do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
		defer res2.Body.Close()
		laneCRequireStatus(t, res2, http.StatusNotFound,
			"row 13: B is no longer in the set, so the same End answers 404 (FR-082)")
		laneCRequireExactBody(t, res2, laneCErrNotFound, "row 13: the one fixed 404 body")
		require.Contains(t, laneCSessionIDs(t, g.home, laneCUsername), "bbbbbbbbbbbbbbbb",
			"row 13: no write succeeded, so the file still holds B")
		// The attempt count is restored (CA ruling (b), 21 Dec 2026): the old
		// GreaterOrEqual(2) described the removed retry machinery. Now the
		// failed save keeps the id refused in memory (spec line 1570), so the
		// second End answers the one fixed 404 of FR-082 (spec line 1325)
		// before it reaches the store — exactly one write attempt across
		// both Ends.
		require.Equal(t, 1, ctrl.Attempts(),
			"row 13: exactly one write attempt across both Ends — a second End makes no second write: the failed save keeps the id refused in memory (spec line 1570), so the repeat answers FR-082's one fixed 404 (spec line 1325) before any write")
	})

	t.Run("D-7 row 14: seam cleared + new sign-in → the ended entry is gone from disk; 401 after a restart", func(t *testing.T) {
		if laneCBrowserSessionsWriteFailSeam == nil {
			t.Fatal("BLOCKED: the FR-099 write-failure seam for browser_sessions.json not implemented on release - spec FR-099 (Test seam), D-7 row 14, order 9")
		}
		g := laneCFixtureTwoLive(t)
		a := g.browsers["aaaaaaaaaaaaaaaa"]
		ctrl := laneCArmedWriteFail(t)
		ctrl.setFailing(true) // the setup End must fail (BE report 5a-2); cleared again below

		res := a.do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusInternalServerError, "row 14 setup: the End's save fails (row 12)")
		require.Contains(t, laneCSessionIDs(t, g.home, laneCUsername), "bbbbbbbbbbbbbbbb",
			"row 14 setup: the failed save left B in the file")

		// The seam is cleared and a new browser C signs in: every write starts
		// from the in-memory set, so C's sign-in saves the removal (FR-099:
		// no separate retry).
		ctrl.setFailing(false)
		c := laneCLogin(t, g.srv)
		_ = c
		ids := laneCSessionIDs(t, g.home, laneCUsername)
		require.Len(t, ids, 2, "row 14: the file holds A and C and no longer holds B")
		require.Contains(t, ids, "aaaaaaaaaaaaaaaa", "row 14: A is still in the file")
		require.NotContains(t, ids, "bbbbbbbbbbbbbbbb", "row 14: the next successful write saved the removal")

		// After a gateway restart B's old cookie answers 401.
		srv2 := laneCStartGatewayCfg(t, laneCFixtureConfigWithBearer(g.home), g.home)
		b2 := laneCBrowserFromEntry(t, srv2, laneCMintEntry("bbbbbbbbbbbbbbbb", laneCTenEntries()[1].IssuedAt, "Safari on iPadOS", "tablet"))
		resB := b2.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
		defer resB.Body.Close()
		laneCRequireStatus(t, resB, http.StatusUnauthorized,
			"row 14: after a gateway restart B's old cookie answers 401 (the removal was saved)")
		require.GreaterOrEqual(t, ctrl.Attempts(), 2,
			"row 14: the cleared seam let C's sign-in write succeed")
	})

	t.Run("sign-out-others: 200 {ended: n} ends every other browser", func(t *testing.T) {
		g := laneCFixtureTwoLive(t)
		// Bulk needs the CSRF pair (cookie caller); the SPA always has it from
		// sign-in. Fixture browsers self-seed the pair, but a real login-minted
		// caller keeps the flow identical to the SPA's.
		self := laneCLogin(t, g.srv) // signs in as a third browser WITH a CSRF cookie
		res := self.do(http.MethodPost, "/api/v1/auth/browser-sessions/sign-out-others", nil, true)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusOK, "bulk sign-out answers 200")
		m := laneCDecode(t, res)
		ended, ok := m["ended"].(float64)
		require.True(t, ok, "response must carry ended: %v", m)
		require.InDelta(t, 2, ended, 0, "two other sign-ins were live (A and B) — the C-1 maximum is 9")

		got := laneCListSessions(t, self)
		require.Len(t, got, 1, "only the caller's sign-in remains")
	})

	t.Run("sign-out-others with a failed save → the uncoded 500 (FR-099 seam)", func(t *testing.T) {
		if laneCBrowserSessionsWriteFailSeam == nil {
			t.Fatal("BLOCKED: the FR-099 write-failure seam for browser_sessions.json not implemented on release - spec FR-099, C-1 item 1 (Sign out other browsers with a failed save), order 9")
		}
		g := laneCFixtureTwoLive(t)
		// The caller signs in BEFORE the seam is armed: the login's own
		// sign-in-file write must succeed — the row's 500 is the BULK's
		// failed save, not the caller's sign-in (arming before the login made
		// the login itself answer 500, BE report 5a-2's arming order).
		caller := laneCLogin(t, g.srv)
		ctrl := laneCArmedWriteFail(t)
		ctrl.setFailing(true) // arming installs the hook with failing=false; the bulk's save must fail (BE report 5a-2)

		res := caller.do(http.MethodPost, "/api/v1/auth/browser-sessions/sign-out-others", nil, true)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusInternalServerError,
			"a bulk sign-out whose save failed answers the uncoded 500 (FR-099)")
		laneCRequireExactBody(t, res, laneCErrUnsavedEnd, "the uncoded 500 body, no code (FR-099)")

		// The others (here A and B) are refused at once and are not listed.
		laneCAssertSignedOut(t, g.browsers["aaaaaaaaaaaaaaaa"], "the failed bulk still ends the others in memory (C-1 item 1)")
		laneCAssertSignedOut(t, g.browsers["bbbbbbbbbbbbbbbb"], "the failed bulk still ends the others in memory (C-1 item 1)")
		listed := laneCListedIDs(t, caller)
		require.NotContains(t, listed, "aaaaaaaaaaaaaaaa", "the ended sign-ins are not listed")
		require.NotContains(t, listed, "bbbbbbbbbbbbbbbb", "the ended sign-ins are not listed")
		require.Len(t, listed, 1, "only the caller's own sign-in is still listed")
		require.GreaterOrEqual(t, ctrl.Attempts(), 1, "the bulk attempted a write through the seam")

		// Spec line 808 (checker finding F1): a second sign-out-others
		// "answers 200 `{ended: 0}`" — a bulk that ends nothing (the others
		// are already refused in memory) must not fail on the still-armed
		// seam (C-1 item 1).
		res2 := caller.do(http.MethodPost, "/api/v1/auth/browser-sessions/sign-out-others", nil, true)
		defer res2.Body.Close()
		laneCRequireStatus(t, res2, http.StatusOK,
			"spec line 808: a second sign-out-others answers 200 even while every write still fails")
		m2 := laneCDecode(t, res2)
		ended2, ok2 := m2["ended"].(float64)
		require.True(t, ok2, "spec line 808: the second bulk must carry ended, got %v", m2)
		require.InDelta(t, 0, ended2, 0, "spec line 808: the second bulk answers {ended: 0}")

		// C-1 item 1's promise while the seam stays armed: the ends "stay
		// refused in memory and are saved by the next successful write". The
		// seam is cleared and a successful write (a new sign-in) saves the
		// pending ends — the sign-out-others analog of D-7 row 14.
		ctrl.setFailing(false)
		laneCLogin(t, g.srv)
		ids := laneCSessionIDs(t, g.home, laneCUsername)
		require.NotContains(t, ids, "aaaaaaaaaaaaaaaa",
			"C-1 item 1: the bulk's pending ends are saved by the next successful write — A's entry is gone from disk")
		require.NotContains(t, ids, "bbbbbbbbbbbbbbbb",
			"C-1 item 1: the bulk's pending ends are saved by the next successful write — B's entry is gone from disk")
	})
}

// TestBrowserSessions_PersonOnly — order 11. Each credential row runs against
// all three endpoints; on a refusal no sign-in, grant or socket changed.
// RED: on release the routes do not exist, so every row answers 404.
func TestBrowserSessions_PersonOnly(t *testing.T) {
	type row struct {
		name        string
		setup       func(t *testing.T, g *httptestServerShim) (call func(method, path string) *http.Response)
		wantGET     int
		wantDELETE  int
		wantBulk    int
		wantGETCode string // person_session_required where the spec names it
	}
	rows := []row{
		{
			name: "browser sign-in of the account",
			setup: func(t *testing.T, g *httptestServerShim) func(string, string) *http.Response {
				return func(method, path string) *http.Response {
					return g.browsers["aaaaaaaaaaaaaaaa"].do(method, path, nil, method != http.MethodGet)
				}
			},
			wantGET: http.StatusOK, wantDELETE: http.StatusNoContent, wantBulk: http.StatusOK,
		},
		{
			name: "bearer token from POST /auth/login",
			setup: func(t *testing.T, g *httptestServerShim) func(string, string) *http.Response {
				return func(method, path string) *http.Response {
					// The caller's method, not always GET: the {id} route is
					// DELETE-only in the contract, so the DELETE column sends
					// DELETE (BE report 5b: a GET answered 405 there).
					return laneCBearerDo(t, g.srv, laneCFixtureBearerRaw(900), method, path)
				}
			},
			wantGET: http.StatusOK, wantDELETE: http.StatusNoContent, wantBulk: http.StatusConflict,
		},
		{
			name: "invalid bearer plus a valid cookie",
			setup: func(t *testing.T, g *httptestServerShim) func(string, string) *http.Response {
				return func(method, path string) *http.Response {
					return g.browsers["aaaaaaaaaaaaaaaa"].doFull(method, path, nil,
						map[string]any{"Authorization": "Bearer invalid-bearer-value"})
				}
			},
			wantGET: http.StatusUnauthorized, wantDELETE: http.StatusUnauthorized, wantBulk: http.StatusUnauthorized,
		},
		{
			name: "CLI token",
			setup: func(t *testing.T, g *httptestServerShim) func(string, string) *http.Response {
				return func(method, path string) *http.Response {
					req, err := http.NewRequest(method, g.srv.URL+path, nil)
					require.NoError(t, err)
					req.Header.Set("Authorization", "Bearer "+laneCCliToken)
					res, err := g.srv.Client().Do(req)
					require.NoError(t, err)
					return res
				}
			},
			wantGET: http.StatusForbidden, wantDELETE: http.StatusForbidden, wantBulk: http.StatusForbidden,
			wantGETCode: "person_session_required",
		},
		{
			name: "none",
			setup: func(t *testing.T, g *httptestServerShim) func(string, string) *http.Response {
				// CA ruling 20 Dec 18:09Z (F8 A): the matrix's none row (spec
				// line 928) answers 401 on all three endpoints. The
				// state-changing columns send a VALID CSRF pair — the csrf
				// cookie plus the matching X-CSRF-Token header (spec line
				// 915: "with a valid CSRF pair when it uses a cookie") — with
				// no session cookie and no bearer, so the double-submit gate
				// passes and the missing credential itself answers the 401.
				// GET is a safe method the CSRF gate never touches (csrf.go),
				// so it answers 401 with no credential at all.
				jar, jarErr := cookiejar.New(nil)
				require.NoError(t, jarErr)
				u, uErr := url.Parse(g.srv.URL)
				require.NoError(t, uErr)
				jar.SetCookies(u, []*http.Cookie{
					{Name: laneCCSRFCookie, Value: laneCFixtureCSRF},
				})
				b := &laneCBrowser{t: t, srv: g.srv, client: &http.Client{Jar: jar}, csrf: laneCFixtureCSRF}
				return func(method, path string) *http.Response {
					if method == http.MethodGet {
						return b.raw(method, path, nil) // no credential; GET is never CSRF-gated
					}
					return b.do(method, path, nil, true) // valid CSRF pair, still no credential
				}
			},
			wantGET: http.StatusUnauthorized, wantDELETE: http.StatusUnauthorized, wantBulk: http.StatusUnauthorized,
		},
		{
			name: "control: no credential and no CSRF",
			setup: func(t *testing.T, g *httptestServerShim) func(string, string) *http.Response {
				// Control (CA ruling 20 Dec 18:09Z (F8 A)): a request with no
				// credential AND no CSRF pair pins that the double-submit
				// gate runs FIRST, before authentication — the state-changing
				// columns answer the CSRF 403 before the missing sign-in can
				// answer 401. The missing- and mismatched-CSRF refusals of a
				// signed-in browser are themselves D-7 rows 9–10 (spec line
				// 946) and are covered above; this control is the ordering
				// pin for the matrix's own none row, not a duplicate.
				return func(method, path string) *http.Response {
					req, err := http.NewRequest(method, g.srv.URL+path, nil)
					require.NoError(t, err)
					res, err := g.srv.Client().Do(req)
					require.NoError(t, err)
					return res
				}
			},
			wantGET: http.StatusUnauthorized, wantDELETE: http.StatusForbidden, wantBulk: http.StatusForbidden,
		},
	}
	// The dev-bypass and legacy env-token rows need their own gateways (the
	// bypass flag and the env token are gateway-wide), so they run separately
	// below instead of in the shared-fixture table.

	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			g := laneCFixtureTwoLive(t)
			call := r.setup(t, g)

			resGet := call(http.MethodGet, "/api/v1/auth/browser-sessions")
			defer resGet.Body.Close()
			laneCRequireStatus(t, resGet, r.wantGET, r.name+": GET")
			if r.wantGETCode != "" {
				m := laneCDecode(t, resGet)
				require.Equal(t, r.wantGETCode, m["code"], r.name+": GET code")
			}

			resDel := call(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb")
			defer resDel.Body.Close()
			laneCRequireStatus(t, resDel, r.wantDELETE, r.name+": DELETE X")

			resBulk := call(http.MethodPost, "/api/v1/auth/browser-sessions/sign-out-others")
			defer resBulk.Body.Close()
			laneCRequireStatus(t, resBulk, r.wantBulk, r.name+": sign-out-others")
		})
	}

	t.Run("dev bypass on → 403 person_session_required on all three", func(t *testing.T) {
		home := t.TempDir()
		cfg := laneCFixtureConfig(home)
		cfg.Gateway.DevModeBypass = true
		laneCWriteSessionsFile(t, home, laneCUsername, []laneCSignInEntry{
			laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().UTC(), "Chrome on macOS", "desktop"),
		})
		srv := laneCStartGatewayCfg(t, cfg, home)
		for _, tc := range []struct{ method, path string }{
			{http.MethodGet, "/api/v1/auth/browser-sessions"},
			{http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb"},
			{http.MethodPost, "/api/v1/auth/browser-sessions/sign-out-others"},
		} {
			req, err := http.NewRequest(tc.method, srv.URL+tc.path, nil)
			require.NoError(t, err)
			res, err := srv.Client().Do(req)
			require.NoError(t, err)
			body := laneCReadBody(t, res)
			res.Body.Close()
			require.Equal(t, http.StatusForbidden, res.StatusCode,
				"dev bypass must never read as a person session (%s %s): got %d, body %s",
				tc.method, tc.path, res.StatusCode, body)
		}
	})

	t.Run("legacy OMNIPUS_BEARER_TOKEN with no account → 403 person_session_required on all three", func(t *testing.T) {
		home := t.TempDir()
		cfg := laneCFixtureConfig(home)
		cfg.Gateway.Users = nil    // no account
		cfg.Gateway.CLIToken = nil // and no CLI credential: today's rule rejects an
		// unmatched token outright once ANY account-based auth is configured
		// (auth.go::bearerAccountsConfigured), so the env-token fallback —
		// and this row's 403 — is reachable only with neither set (BE report
		// 5b: the fixture's CLI token made the env token answer 401).
		srv := laneCStartGatewayCfg(t, cfg, home)
		t.Setenv("OMNIPUS_BEARER_TOKEN", "the-real-env-token")
		for _, tc := range []struct{ method, path string }{
			{http.MethodGet, "/api/v1/auth/browser-sessions"},
			{http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb"},
			{http.MethodPost, "/api/v1/auth/browser-sessions/sign-out-others"},
		} {
			req, err := http.NewRequest(tc.method, srv.URL+tc.path, nil)
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer the-real-env-token")
			res, err := srv.Client().Do(req)
			require.NoError(t, err)
			body := laneCReadBody(t, res)
			res.Body.Close()
			require.Equal(t, http.StatusForbidden, res.StatusCode,
				"the legacy env token is not a person session (%s %s): got %d, body %s",
				tc.method, tc.path, res.StatusCode, body)
		}
	})
}

// TestBrowserSessions_BearerNeverActsAsBrowser — order 12, FR-081. A request
// carrying a bearer token never acts as a browser sign-in, even with a valid
// cookie alongside: current is false everywhere, sign-out-others answers 409
// browser_session_required, and a preview grant it mints is keyed by the
// bearer credential (the grant half is order 15's file).
func TestBrowserSessions_BearerNeverActsAsBrowser(t *testing.T) {
	g := laneCFixtureTwoLive(t)

	// GET list with cookie+bearer: no row is marked current.
	a := g.browsers["aaaaaaaaaaaaaaaa"]
	res := a.doFull(http.MethodGet, "/api/v1/auth/browser-sessions", nil,
		map[string]any{"Authorization": "Bearer " + laneCFixtureBearerRaw(900)})
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusOK, "GET with cookie+bearer is a bearer request")
	// The rows come from THIS request's own body: a credential-less probe
	// browser (no jar, no bearer) would send no credentials at all and
	// answer 401 (BE report 5b).
	m := laneCDecode(t, res)
	sessions, ok := m["sessions"].([]any)
	require.True(t, ok, "BrowserSessionList.sessions missing: %v", m)
	require.NotEmpty(t, sessions, "the fixture's two sign-ins must be listed")
	for _, s := range sessions {
		r, _ := s.(map[string]any)
		require.Equal(t, false, r["current"],
			"FR-081: current is always false for a bearer-authenticated request (row %v)", r["id"])
	}
	require.Equal(t, float64(10), m["max_sessions"], "BrowserSessionList.max_sessions must be 10")

	// sign-out-others with cookie+bearer and no CSRF header → 409 fixed body.
	resBulk := a.doFull(http.MethodPost, "/api/v1/auth/browser-sessions/sign-out-others", nil,
		map[string]any{"Authorization": "Bearer " + laneCFixtureBearerRaw(900)})
	defer resBulk.Body.Close()
	laneCRequireStatus(t, resBulk, http.StatusConflict, "FR-081: sign-out-others needs a browser sign-in")
	laneCRequireExactBody(t, resBulk, laneCErrRequired, "sign-out-others 409")
}

// TestBrowserSessions_RouteTable — order 23, FR-080: the three routes are
// registered with withAuth + RequirePersonSession in local AND platform mode.
// RED: on release no route is registered (404), in either mode.
func TestBrowserSessions_RouteTable(t *testing.T) {
	paths := []struct {
		method, path string
	}{
		{http.MethodGet, "/api/v1/auth/browser-sessions"},
		{http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb"},
		{http.MethodPost, "/api/v1/auth/browser-sessions/sign-out-others"},
	}

	t.Run("local mode: registered behind withAuth + RequirePersonSession", func(t *testing.T) {
		g := laneCFixtureTwoLive(t)
		// Registered (not 404): an authenticated caller reaches the handler.
		res := g.browsers["aaaaaaaaaaaaaaaa"].do(http.MethodGet, paths[0].path, nil, false)
		defer res.Body.Close()
		require.NotEqual(t, http.StatusNotFound, res.StatusCode,
			"GET /auth/browser-sessions must be registered in local mode (FR-080)")
		// Behind RequirePersonSession: the CLI token is refused 403, not
		// allowed through withAuth's 200.
		req, err := http.NewRequest(http.MethodGet, g.srv.URL+paths[0].path, nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+laneCCliToken)
		resCLI, err := g.srv.Client().Do(req)
		require.NoError(t, err)
		body := laneCReadBody(t, resCLI)
		resCLI.Body.Close()
		require.Equal(t, http.StatusForbidden, resCLI.StatusCode,
			"the route must carry RequirePersonSession (CLI token → 403): got %d, body %s",
			resCLI.StatusCode, body)
	})

	t.Run("platform mode: registered behind withAuth + RequirePersonSession", func(t *testing.T) {
		withEdition(t, config.EditionHosted)
		g := laneCFixtureTwoLive(t)
		res := g.browsers["aaaaaaaaaaaaaaaa"].do(http.MethodGet, paths[0].path, nil, false)
		defer res.Body.Close()
		require.NotEqual(t, http.StatusNotFound, res.StatusCode,
			"GET /auth/browser-sessions must be registered in platform mode too (FR-080: both modes)")
	})
}
