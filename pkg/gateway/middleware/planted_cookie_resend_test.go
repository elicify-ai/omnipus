// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package middleware

// FR-015 genuine-session re-send (founder decision 2026-11-09): the refusal
// branches of the re-send that the gateway-level tests
// (pkg/gateway/preview_planted_cookie_resend_test.go) cannot reach with a
// single-account harness.
//
// The rows verify against the BROWSER SIGN-IN STORE (FR-086,
// WithPlantedCookieSessionStore → genuineStoreResend), the production wiring
// (auth.go::plantedCookieGuard passes a.signInStore). The previous rows
// verified against the old single-slot session_token_hash on UserConfig —
// storage removed by the signed-in-browsers spec (lines 287/289: the session
// store reads no session_token_hash and no session_issued_at from config.json,
// FR-100; the fields are removed together with every reader), so the rows are
// RE-POINTED at the store by Chief Architect ruling P3-B (20 Dec 2026,
// 01:27Z, ruling 1: update the old tests whose storage the spec changes).
// The budget, refusal and expiry-ordering properties are unchanged.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/browsersession"
)

// mintUser is REMOVED with the old branch it seeded (P3-B, spec lines
// 287/289): it wrote SessionTokenHash + SessionIssuedAt on UserConfig. The
// store-based rows seed browsersession.Store directly.

// newResendStore builds a real browsersession.Store in a temp home.
func newResendStore(t *testing.T) *browsersession.Store {
	t.Helper()
	return browsersession.New(t.TempDir(), browsersession.Hooks{})
}

// mintResendSignIn mints one fresh sign-in for user in store through the
// store's own PrepareSignIn, returning the plaintext cookie "<id>.<secret>"
// (FR-077) and the published entry (the store truncates its issue time to the
// second).
func mintResendSignIn(t *testing.T, store *browsersession.Store, user string) (string, *browsersession.Entry) {
	t.Helper()
	var cookie string
	var entry *browsersession.Entry
	require.NoError(t, store.Do("test-seed", "", func(tx *browsersession.Tx) error {
		p, err := tx.PrepareSignIn(user, "Chrome on macOS", "desktop")
		if err != nil {
			return err
		}
		p.Commit()
		cookie = p.Cookie
		entry = p.Entry()
		return nil
	}))
	require.NotEmpty(t, cookie, "the fixture sign-in must mint its plaintext cookie")
	return cookie, entry
}

func TestGenuineSessionResend_RefusalBranches(t *testing.T) {
	store := newResendStore(t)
	cookieA, _ := mintResendSignIn(t, store, "alice")
	cookieB, _ := mintResendSignIn(t, store, "bob")

	newReq := func(cookie string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "http://localhost/api/v1/agents", nil)
		r.Header.Set("Cookie", cookie)
		return r
	}

	t.Run("control_one_valid_value_is_resent", func(t *testing.T) {
		c := genuineStoreResend(newReq("omnipus-session="+cookieA+"; omnipus-session=PLANTED"), store)
		require.NotNil(t, c)
		require.Equal(t, cookieA, c.Value)
	})

	t.Run("two_different_valid_sessions_no_resend", func(t *testing.T) {
		c := genuineStoreResend(newReq("omnipus-session="+cookieA+"; omnipus-session="+cookieB), store)
		require.Nil(t, c, "two distinct values validate (alice's and bob's sign-ins are both in the store): there is no single genuine session to re-send")
	})

	t.Run("cross_site_subresource_no_resend", func(t *testing.T) {
		r := newReq("omnipus-session=" + cookieA + "; omnipus-session=PLANTED")
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		r.Header.Set("Sec-Fetch-Dest", "image")
		require.Nil(t, genuineStoreResend(r, store),
			"a cookie the store-based resolver refuses to evaluate is never re-sent")
	})
}

// guardResponse runs one request with cookieHeader through the real
// PlantedCookieGuard wired with the sign-in store, and returns the response
// headers.
func guardResponse(t *testing.T, store *browsersession.Store, cookieHeader string) http.Header {
	t.Helper()
	guard := PlantedCookieGuard(WithPlantedCookieSessionStore(func() *browsersession.Store { return store }))
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	r := httptest.NewRequest(http.MethodGet, "http://localhost/api/v1/agents", nil)
	r.Header.Set("Cookie", cookieHeader)
	w := httptest.NewRecorder()
	guard(next).ServeHTTP(w, r)
	resp := w.Result()
	defer func() { _ = resp.Body.Close() }()
	return resp.Header
}

func resentSessionCookies(t *testing.T, resp http.Header) []*http.Cookie {
	t.Helper()
	var out []*http.Cookie
	for _, raw := range resp.Values("Set-Cookie") {
		c, err := http.ParseSetCookie(raw)
		require.NoError(t, err, raw)
		if c.Name == SessionCookieName && c.Value != "" {
			out = append(out, c)
		}
	}
	return out
}

func clearLineCount(t *testing.T, resp http.Header) int {
	t.Helper()
	n := 0
	for _, raw := range resp.Values("Set-Cookie") {
		c, err := http.ParseSetCookie(raw)
		require.NoError(t, err, raw)
		if c.Name == SessionCookieName && c.Value == "" {
			n++
		}
	}
	return n
}

// countComparisons installs the BcryptHash.Verify seam with a counting
// wrapper around the real bcrypt compare. The store's VerifyCandidate
// verifies through the same seam, so the budget rows count the store branch's
// comparisons too.
func countComparisons(t *testing.T) *int {
	t.Helper()
	n := 0
	restore := config.SetCompareHashAndPasswordForTest(func(h, p []byte) error {
		n++
		return bcrypt.CompareHashAndPassword(h, p)
	})
	t.Cleanup(restore)
	return &n
}

// TestPlantedCookieResend_VerificationBudget — security review CWE-400: the
// re-send must not turn a pre-authentication request into unbounded bcrypt
// work. Repeated copies of one value are verified once; a request presenting
// more distinct values than the budget is not verified at all (fail-closed:
// the clear lines are still sent, nothing is re-sent).
func TestPlantedCookieResend_VerificationBudget(t *testing.T) {
	store := newResendStore(t)
	cookie, _ := mintResendSignIn(t, store, "alice")

	t.Run("control_genuine_plus_one_plant", func(t *testing.T) {
		n := countComparisons(t)
		resp := guardResponse(t, store, "omnipus-session="+cookie+"; omnipus-session=PLANTED")
		require.Len(t, resentSessionCookies(t, resp), 1, "the genuine session is re-sent")
		require.LessOrEqual(t, *n, 2, "at most one comparison per distinct candidate")
	})

	t.Run("many_duplicates_of_one_invalid_value_compared_once", func(t *testing.T) {
		n := countComparisons(t)
		resp := guardResponse(t, store, strings.TrimSuffix(strings.Repeat("omnipus-session=BAD; ", 50), "; "))
		require.Positive(t, clearLineCount(t, resp), "instrument check: the duplicate was detected")
		require.Empty(t, resentSessionCookies(t, resp))
		require.LessOrEqual(t, *n, 1,
			"50 copies of one value cost at most one comparison, not 50 (the store's id-shape prefilter may refuse it before any compare)")
	})

	t.Run("many_distinct_values_over_budget_not_verified", func(t *testing.T) {
		n := countComparisons(t)
		parts := []string{"omnipus-session=" + cookie}
		for i := 0; i < 50; i++ {
			parts = append(parts, fmt.Sprintf("omnipus-session=PLANT-%d", i))
		}
		resp := guardResponse(t, store, strings.Join(parts, "; "))
		require.Positive(t, clearLineCount(t, resp), "fail-closed: the clear lines are still sent")
		require.Empty(t, resentSessionCookies(t, resp), "over budget: nothing is re-sent")
		require.Equal(t, 0, *n, "over budget: no bcrypt comparison runs at all (FR-086 refuses before any compare)")
	})
}

// TestPlantedCookieResend_ExpiryCheckedAfterVerification — security review
// CWE-613: the original expiry is checked with a clock read AFTER the bcrypt
// work, and the re-send carries only the absolute Expires (no Max-Age, which
// a jar would count from receipt and so could outlive the original). The
// original expiry is the sign-in's issued_at + 24 h (FR-079, Q112 A).
func TestPlantedCookieResend_ExpiryCheckedAfterVerification(t *testing.T) {
	store := newResendStore(t)
	cookie, entry := mintResendSignIn(t, store, "alice")
	deadline := entry.IssuedAt.Add(24 * time.Hour) // the sign-in lifetime (FR-079)
	require.Equal(t, deadline, store.Get(entry.ID).ExpiresAt(),
		"fixture precondition: the store entry's expiry is issued_at + 24 h to the second")

	fake := deadline.Add(-2 * time.Second)
	prevNow := plantedResendNow
	plantedResendNow = func() time.Time { return fake }
	t.Cleanup(func() { plantedResendNow = prevNow })

	t.Run("verification_crosses_the_original_deadline_no_resend", func(t *testing.T) {
		fake = deadline.Add(-2 * time.Second)
		restore := config.SetCompareHashAndPasswordForTest(func(h, p []byte) error {
			fake = deadline.Add(5 * time.Second) // the comparison takes us past the deadline
			return bcrypt.CompareHashAndPassword(h, p)
		})
		t.Cleanup(restore)
		resp := guardResponse(t, store, "omnipus-session="+cookie+"; omnipus-session=PLANTED")
		require.Empty(t, resentSessionCookies(t, resp),
			"the original expiry passed during verification: no re-send")
	})

	t.Run("expires_only_at_the_original_expiry", func(t *testing.T) {
		fake = deadline.Add(-time.Hour)
		restore := config.SetCompareHashAndPasswordForTest(nil)
		t.Cleanup(restore)
		resp := guardResponse(t, store, "omnipus-session="+cookie+"; omnipus-session=PLANTED")
		resent := resentSessionCookies(t, resp)
		require.Len(t, resent, 1)
		require.True(t, resent[0].Expires.Equal(deadline),
			"Expires is issued_at + 24 h to the second: want %s, got %s", deadline, resent[0].Expires)
		require.Zero(t, resent[0].MaxAge, "no Max-Age attribute on the re-send")
		for _, raw := range resp.Values("Set-Cookie") {
			if strings.HasPrefix(raw, SessionCookieName+"="+cookie) {
				require.NotContains(t, strings.ToLower(raw), "max-age", "re-send line: %q", raw)
			}
		}
	})
}
