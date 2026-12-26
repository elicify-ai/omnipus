// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_platform_test.go — RED test for #1096 lane C:
// order 17 TestBrowserSessions_PlatformSeam — a platform-mode sign-in joins
//
//	the set like a local one (FR-087, FR-101 engine side; BDD
//	"A platform-mode sign-in joins the set"): a test provider
//	registered through the real seam (signin_provider.go) signs in
//	browsers through Host.IssueSession; the desktop claim step
//	re-sends the same sign-in through Host.WriteSessionToken and adds
//	no entry, so B's re-sent cookie keeps B's original expiry.
//
// The real provider and desktop claim are outside this repository — hands-on
// row G-28 covers them; this test proves the engine side only (the spec's
// own note on the scenario).
//
// RED on release f1f192a7b6: IssueSession overwrites the single-slot
// session_token_hash, so B's issue ends A's sign-in and A's next request
// answers 401; there is no browser-sessions set to hold two entries.
package gateway

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// laneCPlatformProvider is the test sign-in provider for order 17: its
// routes are the engine-side steps under test. The issue route calls
// Host.IssueSession (mint an ordinary session); the claim route re-sends the
// SAME token through Host.WriteSessionToken on a second response — the
// desktop claim step's shape (FR-087).
type laneCPlatformProvider struct {
	mu    sync.Mutex
	token string // the token IssueSession last returned (the claim re-sends it)
}

func (p *laneCPlatformProvider) Name() string { return "lanec-platform" }

func (p *laneCPlatformProvider) Routes(h Host) []ProviderRoute {
	lim := h.NewRateLimiter(1000, time.Minute)
	issue := func(w http.ResponseWriter, r *http.Request) {
		token, err := h.IssueSession(w, r, laneCUsername)
		if err != nil {
			http.Error(w, "issue failed", http.StatusInternalServerError)
			return
		}
		p.mu.Lock()
		p.token = token
		p.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}
	claim := func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		token := p.token
		p.mu.Unlock()
		h.WriteSessionToken(w, r, token)
		w.WriteHeader(http.StatusOK)
	}
	return []ProviderRoute{
		{Path: "/api/v1/auth/platform/lanec-issue", Handler: lim.Wrap(issue), CSRFExempt: true},
		{Path: "/api/v1/auth/platform/lanec-claim", Handler: lim.Wrap(claim), CSRFExempt: true},
	}
}

func (p *laneCPlatformProvider) lastToken() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.token
}

// laneCPlatformSignIn signs a browser in through the provider's issue route
// and returns the browser plus the issued session token (the cookie value).
func laneCPlatformSignIn(t *testing.T, srv *httptest.Server, provider *laneCPlatformProvider) *laneCBrowser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	b := &laneCBrowser{t: t, srv: srv, client: &http.Client{Jar: jar}}
	res := b.raw(http.MethodPost, "/api/v1/auth/platform/lanec-issue", nil)
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusOK, "the provider's issue route must mint a session")
	var session string
	for _, c := range res.Cookies() {
		if c.Name == laneCSessionCookie {
			session = c.Value
		}
	}
	require.NotEmpty(t, session, "the issue response must set %s", laneCSessionCookie)
	require.Equal(t, provider.lastToken(), session,
		"the issued cookie must be the token IssueSession returned (the claim re-sends this exact sign-in)")

	// Self-seed the CSRF pair (double-submit compares cookie and header only).
	u, err := url.Parse(srv.URL)
	require.NoError(t, err)
	jar.SetCookies(u, []*http.Cookie{
		{Name: laneCCSRFCookie, Value: laneCFixtureCSRF},
	})
	b.session = session
	b.csrf = laneCFixtureCSRF
	return b
}

// TestBrowserSessions_PlatformSeam — order 17, engine side only.
func TestBrowserSessions_PlatformSeam(t *testing.T) {
	withEdition(t, config.EditionHosted) // platform auth mode
	provider := &laneCPlatformProvider{}
	setSignInProviderForTest(t, provider)

	home := t.TempDir()
	srv := laneCStartGatewayCfg(t, laneCFixtureConfig(home), home)

	// Given: browser A signed in through the provider.
	a := laneCPlatformSignIn(t, srv, provider)
	// The ids are the cookie values' id prefixes: IssueSession mints its own
	// id server-side (FR-077), so no fixture id is assumed (BE report 5b:
	// the row used fixed ids).
	aID := strings.SplitN(a.session, ".", 2)[0]
	require.NotEmpty(t, aID, "the issued cookie carries the <id>.<secret> shape (FR-077)")

	resA := a.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer resA.Body.Close()
	laneCRequireStatus(t, resA, http.StatusOK, "browser A must be signed in through the platform seam")
	rowsA := laneCListSessions(t, a)
	require.Len(t, rowsA, 1, "exactly A's sign-in exists after A's issue")

	// When: the provider signs in browser B through Host.IssueSession…
	b := laneCPlatformSignIn(t, srv, provider)
	bID := strings.SplitN(b.session, ".", 2)[0]
	require.NotEqual(t, aID, bID, "the second issue mints its own sign-in id")

	resB := b.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer resB.Body.Close()
	laneCRequireStatus(t, resB, http.StatusOK,
		"browser B must be signed in through the platform seam (Host.IssueSession joins the set)")
	rows := laneCListSessions(t, b)
	require.Len(t, rows, 2, "the set must hold exactly two entries: A's and B's")
	bIssued := laneCRowOf(rows, bID)
	bSignedInAt, _ := bIssued["signed_in_at"].(string) // the wire field (BrowserSession schema), not issued_at
	bExpiresAt, _ := bIssued["expires_at"].(string)
	require.NotEmpty(t, bSignedInAt, "B's row must carry signed_in_at")

	idsBefore := laneCSessionIDs(t, home, laneCUsername)
	require.Len(t, idsBefore, 2, "browser_sessions.json holds exactly two entries before the claim")
	require.Contains(t, idsBefore, aID)
	require.Contains(t, idsBefore, bID)

	// …and re-sends B's sign-in on a second response through
	// Host.WriteSessionToken (the desktop claim step).
	claimRes := b.raw(http.MethodPost, "/api/v1/auth/platform/lanec-claim", nil)
	defer claimRes.Body.Close()
	laneCRequireStatus(t, claimRes, http.StatusOK, "the claim step must re-issue B's cookie")
	var reSent string
	for _, c := range claimRes.Cookies() {
		if c.Name == laneCSessionCookie {
			reSent = c.Value
		}
	}
	require.Equal(t, b.session, reSent,
		"the claim step re-sends the SAME sign-in: B's re-sent cookie keeps B's original value")

	// Then: both A and B answer 200; the set holds exactly two entries; B's
	// original expiry is unchanged; no third entry exists.
	resA2 := a.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer resA2.Body.Close()
	laneCRequireStatus(t, resA2, http.StatusOK, "A must still be signed in after B's issue and claim")
	resB2 := b.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer resB2.Body.Close()
	laneCRequireStatus(t, resB2, http.StatusOK, "B must still be signed in after the claim")

	rowsAfter := laneCListSessions(t, b)
	require.Len(t, rowsAfter, 2, "the claim step adds no entry: exactly two remain")
	bRowAfter := laneCRowOf(rowsAfter, bID)
	signedInAfter, _ := bRowAfter["signed_in_at"].(string)
	expiresAfter, _ := bRowAfter["expires_at"].(string)
	require.Equal(t, bSignedInAt, signedInAfter, "B's signed_in_at (its original expiry basis) must not change at the claim")
	require.Equal(t, bExpiresAt, expiresAfter, "B's expires_at must keep B's original expiry")

	idsAfter := laneCSessionIDs(t, home, laneCUsername)
	require.Len(t, idsAfter, 2, "no third entry exists after the claim")
	require.Equal(t, idsBefore, idsAfter, "browser_sessions.json is unchanged by the claim step")
}

// laneCRowOf returns the list row with the given id.
func laneCRowOf(rows []map[string]any, id string) map[string]any {
	for _, r := range rows {
		if v, _ := r["id"].(string); v == id {
			return r
		}
	}
	return map[string]any{}
}
