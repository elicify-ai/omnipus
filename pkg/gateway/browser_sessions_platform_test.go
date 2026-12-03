// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Signed-in browsers (#1096, #1519 lane C) — order 17:
// TestBrowserSessions_PlatformSeam. A platform-mode sign-in joins the set
// through the real seam (signin_provider.go::Host), and the desktop claim
// step re-sends the same sign-in without adding an entry.
//
// RED author: qa-lead. Oracle: the scenario "A platform-mode sign-in joins
// the set" (both A and B answer 200; the set holds exactly two entries; B's
// re-sent cookie keeps B's ORIGINAL expiry; no third entry exists; this
// proves the engine side only — the real provider and desktop claim are
// hands-on row G-28, FR-101) and FR-087's platform sentences. Expected
// outcomes come from the scenario, never from the code.

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// bsPlatformSeamProvider is a test provider registered through the real seam
// whose routes sign browsers in through Host.IssueSession and re-send a
// minted sign-in through Host.WriteSessionToken — the scenario's two calls.
type bsPlatformSeamProvider struct {
	once    sync.Once
	limiter RateLimiter
	mu      sync.Mutex
	tokens  map[string]string // username -> the token IssueSession returned
}

func (p *bsPlatformSeamProvider) Name() string { return "seam-test" }

func (p *bsPlatformSeamProvider) Routes(h Host) []ProviderRoute {
	p.once.Do(func() { p.limiter = h.NewRateLimiter(60, time.Minute) })
	issue := func(w http.ResponseWriter, r *http.Request) {
		username := r.URL.Query().Get("u")
		token, err := h.IssueSession(w, r, username)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		p.mu.Lock()
		p.tokens[username] = token
		p.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}
	claim := func(w http.ResponseWriter, r *http.Request) {
		username := r.URL.Query().Get("u")
		p.mu.Lock()
		token := p.tokens[username]
		p.mu.Unlock()
		if token == "" {
			http.Error(w, "no minted sign-in for "+username, http.StatusNotFound)
			return
		}
		h.WriteSessionToken(w, r, token)
		w.WriteHeader(http.StatusOK)
	}
	return []ProviderRoute{
		{Path: "/api/v1/auth/session", Handler: issue, CSRFExempt: true},
		{Path: "/api/v1/auth/platform/claim", Handler: claim},
	}
}

func TestBrowserSessions_PlatformSeam(t *testing.T) {
	withEdition(t, config.EditionHosted)
	setSignInProviderForTest(t, &bsPlatformSeamProvider{tokens: map[string]string{}})
	f := newBSFixture(t)

	// Browser A signs in through the provider.
	recA := f.do(http.MethodGet, "/api/v1/auth/session?u="+bsUsername, nil, "",
		map[string]string{"User-Agent": bsChromeUA}, false)
	require.Equal(t, http.StatusOK, recA.Code, "A's provider sign-in: %s", recA.Body.String())
	a := bsJarFromResponse(t, recA)

	// Browser B signs in through Host.IssueSession.
	recB := f.do(http.MethodGet, "/api/v1/auth/session?u="+bsUsername, nil, "",
		map[string]string{"User-Agent": bsSafariUA}, false)
	require.Equal(t, http.StatusOK, recB.Code, "B's provider sign-in: %s", recB.Body.String())
	b := bsJarFromResponse(t, recB)
	bFirstMaxAge := firstSessionMaxAge(t, recB)

	// The claim step re-sends B's sign-in on a second response through
	// Host.WriteSessionToken.
	recClaim := f.do(http.MethodGet, "/api/v1/auth/platform/claim?u="+bsUsername, nil, "", nil, false)
	require.Equal(t, http.StatusOK, recClaim.Code, "the claim step: %s", recClaim.Body.String())
	bClaimed := bsJarFromResponse(t, recClaim)
	bClaimMaxAge := firstSessionMaxAge(t, recClaim)

	// Both A and B answer 200.
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, a, "", nil, false), "browser A")
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, bClaimed, "", nil, false), "browser B (claimed cookie)")
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, b, "", nil, false), "browser B (original cookie)")

	// The set holds exactly two entries, and the claim added no third.
	ids := bsDiskIDs(t, f.home)
	require.Len(t, ids, 2, "the set holds exactly two entries after the claim")
	require.Contains(t, ids, bsSessionID(a.Session))
	require.Equal(t, bsSessionID(b.Session), bsSessionID(bClaimed.Session),
		"the claim re-sends the same sign-in: the same cookie value")

	// B's re-sent cookie keeps B's original expiry: a reset would start a
	// fresh 24 hours (a LARGER Max-Age); keeping issued_at gives the same or
	// one-second-less remaining life.
	require.LessOrEqual(t, bClaimMaxAge, bFirstMaxAge,
		"the claim must keep B's original expiry, not reset it (fresh 24 h would be larger)")
}

// firstSessionMaxAge returns the Max-Age of the first Set-Cookie for the
// session cookie in the response.
func firstSessionMaxAge(t *testing.T, rec *httptest.ResponseRecorder) int {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == bsSessionCookie {
			require.NotEqual(t, 0, c.MaxAge, "instrument: the session cookie carries a Max-Age")
			return c.MaxAge
		}
	}
	t.Fatal("no Set-Cookie for the session cookie in the response")
	return 0
}
