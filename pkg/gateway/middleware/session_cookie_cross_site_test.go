// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package middleware

// Layer 2 of FIX4 preview-cookie-residual (2026-09-14): the omnipus-session
// cookie does not authenticate a CROSS-SITE SUBRESOURCE request.
//
// WHY. ADR-067 D15.8 measured WebKit attaching the SameSite=Strict session
// cookie to a framed preview's subresource requests, while itself labelling them
// Sec-Fetch-Site: cross-site — in every framed shape, the product's included.
// Chromium and Firefox withhold it everywhere. SameSite cannot help, because
// site-for-cookies is computed from the top-level page and the top-level page is
// Omnipus. Layer 1 (pkg/gateway/library_isolation_policy.go) stops a preview
// reaching the API whenever an origin is known; this layer covers what Layer 1
// cannot — the 'self' fallback on a wildcard bind with no gateway.public_url —
// by refusing to treat such a request's cookie as a credential at all.
//
// WHY IT BREAKS NOTHING LEGITIMATE. The cookie is SameSite=Strict, so Chromium
// and Firefox never send it on a cross-site request: any flow relying on a
// cross-site subresource carrying it already fails on two engines of three. The
// SPA's own subresources are same-origin (measured 2026-09-14:
// Sec-Fetch-Site: same-origin on all three engines), a top-level navigation is
// Sec-Fetch-Dest: document, fetch and XHR are "empty", a WebSocket handshake is
// "websocket", and the Library preview frame itself is a same-origin "iframe" —
// none of which the rule touches. A request with no Fetch Metadata at all (a
// CLI, an older browser, a proxy that strips the headers) is unaffected.

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// crossSitePlaintext is a valid session token for the test user. Validity is
// the point: every refusal below is of a cookie that WOULD authenticate on any
// other request, which is what separates "ignored" from "invalid".
const crossSitePlaintext = "session-token-alice-cross-site-0123456789ab"

// The rule's destination list, typed from the fix's written rule rather than
// read off the implementation, was: the subresource destinations (image,
// style, script, font, audio, video, track, object, embed) plus the two
// nested-navigation destinations (iframe, frame), which a preview under the
// 'self' fallback could otherwise aim at the API. The var went with the
// removed tests above; the list stays documented here for the store-based
// resolver's rows.

// fetchMetadataRequest builds a GET to an authenticated API path carrying the
// given Fetch Metadata and, when cookieValue is non-empty, the session cookie.
func fetchMetadataRequest(site, dest, cookieValue string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces", nil)
	if site != "" {
		r.Header.Set("Sec-Fetch-Site", site)
	}
	if dest != "" {
		r.Header.Set("Sec-Fetch-Dest", dest)
	}
	if cookieValue != "" {
		r.AddCookie(&http.Cookie{Name: SessionCookieName, Value: cookieValue})
	}
	return r
}

// TestResolveUserFromCookie_IgnoredOnACrossSiteSubresourceRequest,
// TestResolveUserFromCookie_HonouredOutsideTheCrossSiteSubresourceRule and
// TestResolveUserFromCookie_CrossSiteSubresourceWithoutCookieIsPlainNotFound
// are REMOVED (Chief Architect ruling P3-B, 20 Dec 2026, 01:27Z): their whole
// point was ResolveUserFromCookie's cross-site subresource refusal against
// the old single-slot session_token_hash on UserConfig — storage removed by
// the signed-in-browsers spec (signed-in-browsers-spec.md lines 287/289: the
// session store reads no session_token_hash and no session_issued_at from
// config.json, FR-100; the fields are removed together with every reader).
// The rule itself is LIVE: ResolveBrowserSignIn (browser_signin.go) still
// refuses the cookie on a cross-site subresource request and returns
// ErrSessionCookieCrossSiteSubresource (wrapping ErrSessionNotFound), so the
// IsCrossSiteSubresourceRequest matrix must be re-derived from the written
// rule (documented below) for the store-based resolver by the lane C tests
// in pkg/gateway. The file stays (no deletion) as the
// tombstone of the removed tests.

// TestLogInvalidSessionCookiePresent_NamesTheCrossSiteSubresourceCase pins the
// observability half. The refused cookie may be perfectly valid, so logging it
// as "present but invalid" would send an operator chasing a replay attack that
// is not happening, while hiding the thing that is.
func TestLogInvalidSessionCookiePresent_NamesTheCrossSiteSubresourceCase(t *testing.T) {
	cfg := &config.Config{Gateway: config.GatewayConfig{AuthMismatchLogLevel: "warn"}}

	rec := &slogRecorder{}
	old := slog.Default()
	slog.SetDefault(slog.New(rec))
	t.Cleanup(func() { slog.SetDefault(old) })

	LogInvalidSessionCookiePresent(fetchMetadataRequest("cross-site", "image", crossSitePlaintext), cfg)
	require.Len(t, rec.records, 1, "a refused cross-site subresource cookie must be logged exactly once")
	assert.Contains(t, rec.records[0].Message, "ignored on a cross-site subresource request")
	assert.NotContains(t, rec.records[0].Message, "cookie present but invalid")

	// POSITIVE CONTROL: an invalid cookie on an ordinary request still gets the
	// original message, so the branch above is not simply a renamed log line.
	rec.records = nil
	LogInvalidSessionCookiePresent(fetchMetadataRequest("same-origin", "empty", "not-a-real-token"), cfg)
	require.Len(t, rec.records, 1)
	assert.Contains(t, rec.records[0].Message, "cookie present but invalid")

	// And no cookie at all stays silent, cross-site subresource or not.
	rec.records = nil
	LogInvalidSessionCookiePresent(fetchMetadataRequest("cross-site", "image", ""), cfg)
	assert.Empty(t, rec.records)
}

// TestRequireSessionCookieOrBearer_CrossSiteSubresourceCookieIs401 is REMOVED
// (Chief Architect ruling P3-B, 20 Dec 2026, 01:27Z) with the middleware it
// drove: RequireSessionCookieOrBearer's cookie branch resolved the old
// single-slot session_token_hash on UserConfig (signed-in-browsers-spec.md
// lines 287/289 — the store reads no session_token_hash from config.json,
// FR-100; the fields are removed together with every reader), so the
// middleware goes with its reader. The cross-site refusal is live on the
// store-based ResolveBrowserSignIn (browser_signin.go) and is covered by the
// lane C tests in pkg/gateway. The file stays (no deletion) as the tombstone
// of the removed test.
