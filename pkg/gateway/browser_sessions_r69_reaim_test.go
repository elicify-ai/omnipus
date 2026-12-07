// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// CA re-aims Q1-Q13, 7 Dec 2026. These helpers assert the independent contract
// or spec, not the previously observed output. Old/new hunks are retained in
// r69/commit3-ca-reaim.diff; Q5's 512-byte backend-gap test stays unchanged.

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// bsRequireOriginalCookieExpiry binds the response to the sign-in's ORIGINAL
// issued_at + 24 h (FR-086), not to a newly granted 24 hours at response time.
func bsRequireOriginalCookieExpiry(t *testing.T, f *bsFixture, jar *bsJar, rec *httptest.ResponseRecorder) {
	t.Helper()
	users, ok := bsSessionsDiskJSON(t, f.home)["users"].(map[string]any)
	require.True(t, ok)
	entries, ok := users[bsUsername].([]any)
	require.True(t, ok)
	var original time.Time
	for _, raw := range entries {
		entry, ok := raw.(map[string]any)
		require.True(t, ok)
		if entry["id"] != bsSessionID(jar.Session) {
			continue
		}
		issued, ok := entry["issued_at"].(string)
		require.True(t, ok)
		at, err := time.Parse(time.RFC3339Nano, issued)
		require.NoError(t, err)
		original = at.Add(24 * time.Hour).Truncate(time.Second) // HTTP-date precision
	}
	require.False(t, original.IsZero(), "instrument: the known sign-in's issue time is on disk")
	resent := 0
	cookies := bsSetCookies(t, rec, bsSessionCookie)
	for _, cookie := range cookies {
		if cookie.Value != jar.Session {
			continue
		}
		resent++
		require.True(t, cookie.Expires.Equal(original), "FR-086: original expiry %s, got %s", original, cookie.Expires)
		require.Equal(t, "/", cookie.Path)
		require.Empty(t, cookie.Domain, "the genuine cookie is host-only")
	}
	require.Equal(t, 1, resent, "one genuine value is re-sent, not zero or several")
	require.NotEmpty(t, cookies)
	require.Equal(t, jar.Session, cookies[len(cookies)-1].Value, "the genuine value follows all clear lines")
}

// bsRequireFullSessionClearSet derives the exact clear paths/forms from ADR-094
// FR-015: both slash variants of every path prefix; Domain=localhost everywhere,
// host-only everywhere except exactly /. Plain HTTP is the fixture posture.
func bsRequireFullSessionClearSet(t *testing.T, rec *httptest.ResponseRecorder, requestPath string) {
	t.Helper()
	want := map[string]int{}
	parts := strings.Split(strings.Trim(requestPath, "/"), "/")
	for depth := len(parts); depth >= 0; depth-- {
		prefix := "/" + strings.Join(parts[:depth], "/")
		for _, path := range []string{prefix, prefix + "/"} {
			want[path+"|localhost"]++
			if path != "/" {
				want[path+"|"]++
			}
		}
	}
	got := map[string]int{}
	for _, cookie := range bsSetCookies(t, rec, bsSessionCookie) {
		if cookie.Value != "" {
			continue
		}
		require.Negative(t, cookie.MaxAge, "the clear line has Max-Age=0 (parsed as negative)")
		require.False(t, cookie.Expires.IsZero(), "the clear line has an explicit past Expires")
		require.True(t, cookie.Expires.Before(time.Now()), "the clear expiry is in the past")
		require.True(t, cookie.HttpOnly, "session-cookie clearing mirrors issuance")
		require.False(t, cookie.Secure, "the fixture is plain HTTP")
		got[cookie.Path+"|"+cookie.Domain]++
	}
	require.Equal(t, want, got, "ADR-094 FR-015: exact clear set, with no genuine host-only / clear")
}

// bsRequireStateSignedIn makes an optional-auth probe non-vacuous: AppState's
// contract says identity.signed_in describes THIS request, not the server.
func bsRequireStateSignedIn(t *testing.T, rec *httptest.ResponseRecorder, want bool) {
	t.Helper()
	body := bsDecodeJSON(t, rec)
	identity, ok := body["identity"].(map[string]any)
	require.True(t, ok, "AppState.identity is required")
	require.Equal(t, want, identity["signed_in"], "the optional-auth route reports this request's exact identity state")
	if !want {
		require.NotContains(t, identity, "account", "an anonymous response carries no account")
	}
}

func bsRequireExpiredLegacyOnDisk(t *testing.T, home, hash string, issued time.Time) {
	t.Helper()
	users, ok := bsSessionsDiskJSON(t, home)["users"].(map[string]any)
	require.True(t, ok)
	entries, ok := users[bsUsername].([]any)
	require.True(t, ok)
	require.Len(t, entries, 1, "D-6 row 5: migration preserves the one legacy entry's original issue time")
	entry, ok := entries[0].(map[string]any)
	require.True(t, ok)
	require.Equal(t, true, entry["legacy"])
	require.Equal(t, bsLegacyDerivedID(hash), entry["id"])
	require.Equal(t, middleware.FormatSessionIssuedAt(issued), entry["issued_at"], "re-migration never resets the lifetime")
}
