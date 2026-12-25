// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// ADR-094 S-4.4 / FR-015 (founder decision 2026-11-09, option B): after the
// planted-cookie clear lines, the gateway re-sends the ALREADY-VALIDATED
// genuine session cookie in the same response, so the genuine login survives
// the clear set in a real browser. It never mints a new session.
//
// Oracle (independent of the implementation): RFC 6265 §5.3 step 5 — a
// Domain attribute naming a public suffix identical to the request host makes
// the cookie HOST-ONLY. "localhost" is a public suffix (the list's default
// "*" rule), so on a gateway reached as http://localhost:<port> the FR-015
// "Domain=localhost; Path=/" clear line addresses the same jar entry as the
// genuine host-only Path=/ omnipus-session and deletes it (Chromium and
// Firefox do exactly this: /workspace/e2e-art/probes/cookie-probe-clear.log).
// net/http/cookiejar with the public-suffix list implements that rule, so the
// verdict is the jar's, not a reading of the Set-Cookie text.
//
// Unit boundary: the REAL production middleware chain and auth
// (piRedNewPlantedHarness), a real httptest server reached as "localhost",
// and a real RFC 6265 jar.

import (
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/net/publicsuffix"

	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// plantedResendJar is a real RFC 6265 jar plus a client pointed at the
// harness through host "localhost" (as a local install and the E2E shard
// reach the gateway), not the 127.0.0.1 the listener binds.
type plantedResendJar struct {
	base   *url.URL
	jar    *cookiejar.Jar
	client *http.Client
}

func newPlantedResendJar(t *testing.T, h *piRedPlantedHarness) *plantedResendJar {
	t.Helper()
	base, err := url.Parse(strings.Replace(h.srv.URL, "127.0.0.1", "localhost", 1))
	require.NoError(t, err)
	jar, err := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	require.NoError(t, err)
	return &plantedResendJar{base: base, jar: jar, client: &http.Client{Jar: jar}}
}

func (j *plantedResendJar) url(path string) *url.URL {
	u := *j.base
	u.Path = path
	return &u
}

// set stores a host-only cookie at cookiePath (no Domain attribute).
func (j *plantedResendJar) set(cookiePath, value string) {
	j.jar.SetCookies(j.url(cookiePath), []*http.Cookie{{Name: middleware.SessionCookieName, Value: value, Path: cookiePath}})
}

func (j *plantedResendJar) sessionValues(path string) []string {
	var vals []string
	for _, c := range j.jar.Cookies(j.url(path)) {
		if c.Name == middleware.SessionCookieName {
			vals = append(vals, c.Value)
		}
	}
	return vals
}

func (j *plantedResendJar) do(t *testing.T, method, path string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, j.url(path).String(), nil)
	require.NoError(t, err)
	resp, err := j.client.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// nonEmptySessionSetCookies returns every omnipus-session Set-Cookie line on
// resp that carries a value (clear lines are empty-valued).
func nonEmptySessionSetCookies(t *testing.T, resp *http.Response) []*http.Cookie {
	t.Helper()
	var out []*http.Cookie
	for _, raw := range resp.Header.Values("Set-Cookie") {
		c, err := http.ParseSetCookie(raw)
		require.NoError(t, err, "every Set-Cookie line must parse: %q", raw)
		if c.Name == middleware.SessionCookieName && c.Value != "" {
			out = append(out, c)
		}
	}
	return out
}

// TestPreviewPlantedCookieResendKeepsGenuineSession — S-4.4 as a unit: the
// user is signed in, a preview planted omnipus-session at /api/, the SPA's
// next request carries both values and meets the guard; once the jar has
// applied the response, exactly the genuine session remains, at Path=/.
func TestPreviewPlantedCookieResendKeepsGenuineSession(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		t.Run(method, func(t *testing.T) {
			h := piRedNewPlantedHarness(t)
			j := newPlantedResendJar(t, h)
			// The re-send expires at the sign-in's original expiry, issued_at
			// + 24 h (FR-079, the sign-in lifetime; FR-086: the re-send keeps
			// the entry's own expiry).
			wantExpiry := h.entry.IssuedAt.Add(24 * time.Hour)
			idsBefore := laneCSessionIDs(t, h.home, "pi-red-planted-user")

			j.set("/", h.sessionTok)
			j.set("/api/", "PLANTED")
			require.Len(t, j.sessionValues("/api/v1/agents"), 2,
				"instrument check: an /api/ request must carry both values before the guard")

			resp := j.do(t, method, "/api/v1/agents")
			t.Cleanup(func() { _ = resp.Body.Close() })
			require.NotEmpty(t, resp.Header.Values("Set-Cookie"),
				"instrument check: the guard must have detected the duplicate and emitted clear lines")

			require.Equal(t, []string{h.sessionTok}, j.sessionValues("/api/v1/agents"),
				"FR-015/S-4.4: after the response is applied by an RFC 6265 jar, exactly the genuine "+
					"omnipus-session must remain for /api/ requests (empty = the genuine login was "+
					"deleted by the Domain=localhost; Path=/ clear line, host-only on host localhost)")
			require.Equal(t, []string{h.sessionTok}, j.sessionValues("/"),
				"FR-015: the genuine host-only Path=/ session must survive the clear")

			resent := nonEmptySessionSetCookies(t, resp)
			require.Len(t, resent, 1, "exactly one session cookie is re-sent")
			c := resent[0]
			require.Equal(t, h.sessionTok, c.Value, "the re-sent value is the genuine one, never a new session")
			require.Equal(t, "/", c.Path, "re-sent at the genuine cookie's Path=/")
			require.Empty(t, c.Domain, "re-sent host-only, like the original")
			require.True(t, c.HttpOnly, "re-sent HttpOnly, like the original")
			require.Equal(t, http.SameSiteStrictMode, c.SameSite, "re-sent SameSite=Strict, like the original")
			require.False(t, c.Secure, "Secure mirrors the plain-HTTP request posture, like the original")

			// Same expiry as the original: issued_at + 24 h as an absolute
			// Expires, and NO Max-Age (a jar counts Max-Age from receipt, so
			// it could outlive the original — security review CWE-613).
			require.True(t, c.Expires.Equal(wantExpiry),
				"re-sent Expires must be the original expiry %s, got %s", wantExpiry, c.Expires)
			require.Zero(t, c.MaxAge, "the re-send carries no Max-Age attribute")

			// Order: the re-send comes after every clear line, so a browser
			// applying the lines in order ends with the genuine cookie.
			resendIdx, lastClearIdx := -1, -1
			for i, raw := range resp.Header.Values("Set-Cookie") {
				sc, err := http.ParseSetCookie(raw)
				require.NoError(t, err)
				if sc.Name != middleware.SessionCookieName {
					continue
				}
				if sc.Value == "" {
					lastClearIdx = i
				} else {
					resendIdx = i
				}
			}
			require.Greater(t, lastClearIdx, -1, "instrument check: omnipus-session clear lines are present")
			require.Greater(t, resendIdx, lastClearIdx, "the re-send comes after every omnipus-session clear line")

			require.Equal(t, []string{h.entry.ID}, laneCSessionIDs(t, h.home, "pi-red-planted-user"),
				"no new sign-in is minted: browser_sessions.json still holds exactly the fixture entry (FR-015)")
			require.Equal(t, idsBefore, laneCSessionIDs(t, h.home, "pi-red-planted-user"),
				"the store is unchanged by the guard's response")
		})
	}
}

// TestPreviewPlantedCookieResendNegatives — a value that does not validate is
// never re-sent, and no session is ever minted in its place.
func TestPreviewPlantedCookieResendNegatives(t *testing.T) {
	cases := []struct {
		name    string
		cookies string
	}{
		{"genuine_invalid", "omnipus-session=NOT-A-SESSION; omnipus-session=PLANTED"},
		{"genuine_absent_two_plants", "omnipus-session=PLANTED-1; omnipus-session=PLANTED-2"},
	}
	for _, tc := range cases {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			t.Run(tc.name+"_"+method, func(t *testing.T) {
				h := piRedNewPlantedHarness(t)
				idsBefore := laneCSessionIDs(t, h.home, "pi-red-planted-user")

				resp := h.piRedDoPlanted(t, method, "/api/v1/agents", tc.cookies, "", "")
				t.Cleanup(func() { _ = resp.Body.Close() })
				n := piRedAssertClearSet(t, resp, "omnipus-session", "/api/v1/agents", false)
				require.Equal(t, 15, n, "instrument check: the clear set is still emitted")
				require.Empty(t, nonEmptySessionSetCookies(t, resp),
					"no omnipus-session value is re-sent when none of the presented values validates")
				require.Equal(t, idsBefore, laneCSessionIDs(t, h.home, "pi-red-planted-user"),
					"no new sign-in is minted")
			})
		}
	}
}

// TestPreviewPlantedCookieResendNeedsIssueTime is REMOVED (Chief Architect
// ruling P3-B, 20 Dec 2026, 01:27Z): its first two rows ("legacy session
// without an issue time", "unparseable issue time") existed only because the
// old single-slot session_issued_at was an OPTIONAL config.json field a
// record could lack — the store's every entry carries issued_at (C-1
// Storage), so a sign-in without a parseable issue time cannot exist any
// more (signed-in-browsers-spec.md lines 287/289: the session store reads no
// session_token_hash and no session_issued_at from config.json, FR-100; the
// fields are removed together with every reader). The third row's behaviour —
// an expired sign-in is never re-sent, a re-send can never lengthen a session
// — is live on the store (FR-086: an expired sign-in is not valid) and is
// covered by TestPreviewPlantedCookieResendExpiredSignInNotResent below.
// The file stays (no deletion) as the tombstone of the removed rows.

// TestPreviewPlantedCookieLegacySessionSignedOutOnce is REMOVED for the same
// reason (P3-B, spec lines 287/289): a "session issued before
// session_issued_at existed" cannot exist in the store. Its real-behaviour
// core — when nothing is re-sent, the RFC 6265 jar's genuine cookie is
// deleted by the Domain=localhost; Path=/ clear line and the user is signed
// out ONCE — is asserted by the expired row below, driven through the same
// real jar.

// TestLegacySessionWithoutIssueTime_StillAuthenticates is REMOVED for the
// same reason (P3-B, spec lines 287/289): there is no user record without an
// issue time any more. The upgrade cases it covered live on: a leftover
// session_token_hash/session_issued_at key in an old config.json is ignored
// and grants no sign-in (spec line 287), covered by the lane C test
// TestBrowserSessions_OldSingleSlotGrantsNothing (order 33); a single store
// cookie on an ordinary request still authenticates with nothing re-issued,
// covered by TestPreviewPlantedCookieDetection row6 (DS-5 row 6 pin,
// preview_planted_cookie_red_test.go).

// TestPreviewPlantedCookieResendExpiredSignInNotResent — the live core of the
// removed rows: a sign-in whose original expiry (issued_at + 24 h, FR-079)
// has passed is not valid (FR-086), so it is NOT re-sent; on a planted-cookie
// event the Domain=localhost; Path=/ clear line (host-only on host localhost
// under RFC 6265, as in Chromium and Firefox) deletes it — that user is
// signed out ONCE, and no new sign-in is minted in its place.
func TestPreviewPlantedCookieResendExpiredSignInNotResent(t *testing.T) {
	h := piRedNewPlantedHarness(t)
	// Rewrite the store file with the SAME id and secret but an issue time 25
	// hours ago: the store reads its file once, lazily, so the first request
	// loads the expired sign-in.
	expired := h.entry
	expired.IssuedAt = time.Now().UTC().Add(-25 * time.Hour)
	laneCWriteSessionsFile(t, h.home, "pi-red-planted-user", []laneCSignInEntry{expired})
	idsBefore := laneCSessionIDs(t, h.home, "pi-red-planted-user")

	j := newPlantedResendJar(t, h)
	j.set("/", h.sessionTok)
	j.set("/api/", "PLANTED")
	require.Len(t, j.sessionValues("/api/v1/agents"), 2,
		"instrument check: an /api/ request must carry both values before the guard")

	resp := j.do(t, http.MethodGet, "/api/v1/agents")
	t.Cleanup(func() { _ = resp.Body.Close() })
	n := piRedAssertClearSet(t, resp, "omnipus-session", "/api/v1/agents", false)
	require.Equal(t, 15, n, "instrument check: the clear set is still emitted")
	require.Empty(t, nonEmptySessionSetCookies(t, resp),
		"an expired sign-in is never re-sent: a re-send can never lengthen a session (FR-086)")
	require.Empty(t, j.sessionValues("/"),
		"real behaviour, unchanged: nothing re-sent means the jar's genuine cookie is deleted by the clear line")
	require.Equal(t, idsBefore, laneCSessionIDs(t, h.home, "pi-red-planted-user"),
		"no new sign-in is minted in the expired one's place")
}
