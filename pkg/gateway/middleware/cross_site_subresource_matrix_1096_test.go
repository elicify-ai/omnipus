// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// cross_site_subresource_matrix_1096_test.go — the direct cross-site
// subresource matrix, re-derived (R5 audit finding 3; CA addendum 21 Dec
// 22:38Z: every case of the four removed tests must be covered). The removed
// tests (session_cookie_cross_site_test.go at origin/release/v0.1.1) drove
// ResolveUserFromCookie and RequireSessionCookieOrBearer, both removed with
// the old single-slot storage (signed-in-browsers-spec.md lines 287/289: the
// session store reads no session_token_hash and no session_issued_at from
// config.json, FR-100; the fields are removed together with every reader; CA
// ruling P3-B, 20 Dec 2026 01:27Z). At this head the same cases go through
// the two live surfaces named by the CA: the rule IsCrossSiteSubresourceRequest
// (session_cookie.go) directly, and the store-based resolver
// ResolveBrowserSignIn (browser_signin.go) where the error distinction lives
// (FR-094: the cookie is never evaluated on a cross-site subresource request;
// the refusal is ErrSessionCookieCrossSiteSubresource wrapping
// ErrSessionNotFound).
//
// Oracle: the removed tests' own expectations and the written rule (ADR-067
// D15.8: Sec-Fetch-Site: cross-site with a subresource Sec-Fetch-Dest), typed
// here as literals — never the code's output. The destination list below is
// the old matrix's own list, typed from the fix's written rule: the nine
// subresource destinations plus the two nested-navigation destinations.
package middleware

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/browsersession"
)

// crossSiteSubresourceDestsFromRule is the rule's destination list, typed
// from the fix's written rule rather than read off the implementation.
var crossSiteSubresourceDestsFromRule = []string{
	"image", "style", "script", "font", "audio", "video", "track", "object", "embed",
	"iframe", "frame",
}

// TestIsCrossSiteSubresourceRequest_DirectMatrix pins the rule itself: the
// dest loop with a positive control and the case and whitespace variants
// (the removed TestResolveUserFromCookie_IgnoredOnACrossSiteSubresourceRequest's
// rule half, driven directly as the CA names).
func TestIsCrossSiteSubresourceRequest_DirectMatrix(t *testing.T) {
	// POSITIVE CONTROL: with no Fetch Metadata at all the rule matches
	// nothing — every refusal below is of the labelling, not of the absence
	// of headers.
	require.False(t, IsCrossSiteSubresourceRequest(laneMResolveRequest("", "", "")),
		"a request with no Fetch Metadata is not a cross-site subresource request")

	// The dest loop: cross-site with every subresource destination in the
	// written rule is a cross-site subresource request.
	for _, dest := range crossSiteSubresourceDestsFromRule {
		t.Run("blocked/cross-site "+dest, func(t *testing.T) {
			require.True(t, IsCrossSiteSubresourceRequest(laneMResolveRequest("", "cross-site", dest)),
				"Sec-Fetch-Site: cross-site with Sec-Fetch-Dest: %s is a cross-site subresource request", dest)
		})
	}

	// Fetch Metadata values are lower-case tokens, but a proxy or a test
	// client may not keep them that way. Case and surrounding space must not
	// reopen the hole. The resolver half comes from the old test too: the
	// same valid cookie is refused at the resolver with a nil user and the
	// cross-site error in the chain (FR-094).
	users := []config.UserConfig{{Username: "alice"}}
	store := browsersession.New(t.TempDir(), browsersession.Hooks{})
	cookie, _ := mintResendSignIn(t, store, "alice")
	for _, pair := range [][2]string{{"Cross-Site", "Image"}, {" cross-site ", " script "}, {"CROSS-SITE", "IFRAME"}} {
		t.Run("blocked/variant "+pair[0]+"/"+pair[1], func(t *testing.T) {
			r := laneMResolveRequest(cookie, pair[0], pair[1])
			require.True(t, IsCrossSiteSubresourceRequest(r),
				"site %q dest %q must match like its lower-case trimmed form", pair[0], pair[1])
			user, entry, err := ResolveBrowserSignIn(r, store, users)
			require.Nil(t, user,
				"a VALID session cookie on a cross-site subresource request labelled %q/%q must not authenticate", pair[0], pair[1])
			require.Nil(t, entry)
			require.ErrorIs(t, err, ErrSessionCookieCrossSiteSubresource,
				"the refusal must be distinguishable from an invalid cookie, for the log and for callers")
		})
	}
}

// honouredCrossSiteCases is the old matrix's fifteen honoured combinations,
// every one kept (CA addendum: all 15, every one). Each guards against
// over-blocking: the rule must not match, and the resolver must still
// authenticate the same valid cookie.
var honouredCrossSiteCases = []struct {
	name, site, dest string
}{
	{"no Fetch Metadata (CLI, older browser, stripping proxy)", "", ""},
	{"the SPA's own image (measured same-origin on all three engines)", "same-origin", "image"},
	{"a same-origin script", "same-origin", "script"},
	{"a same-site subresource", "same-site", "image"},
	{"a user-typed navigation", "none", "document"},
	{"a same-origin top-level navigation", "same-origin", "document"},
	{"a cross-site top-level navigation (kept unaffected by design)", "cross-site", "document"},
	{"a same-origin fetch or XHR", "same-origin", "empty"},
	{"a cross-site fetch (connect-src 'none' and SameSite cover it)", "cross-site", "empty"},
	{"a WebSocket handshake", "same-origin", "websocket"},
	{"a same-origin worker", "same-origin", "worker"},
	{"the Library preview frame itself", "same-origin", "iframe"},
	{"cross-site with no destination", "cross-site", ""},
	{"a subresource destination with no site", "", "image"},
	{"an unknown site value", "cross-origin", "image"},
}

// TestResolveBrowserSignIn_HonouredOutsideTheCrossSiteSubresourceRule pins
// the removed TestResolveUserFromCookie_HonouredOutsideTheCrossSiteSubresourceRule's
// fifteen rows at the live resolver: the rule does not match AND the same
// valid cookie still authenticates (the store-based resolver the spec put in
// the old test's place, signed-in-browsers-spec.md line 287, FR-092).
func TestResolveBrowserSignIn_HonouredOutsideTheCrossSiteSubresourceRule(t *testing.T) {
	users := []config.UserConfig{{Username: "alice"}}
	store := browsersession.New(t.TempDir(), browsersession.Hooks{})
	cookie, _ := mintResendSignIn(t, store, "alice")

	for i, tc := range honouredCrossSiteCases {
		t.Run(fmt.Sprintf("honoured/%02d %s", i+1, tc.name), func(t *testing.T) {
			r := laneMResolveRequest(cookie, tc.site, tc.dest)
			require.False(t, IsCrossSiteSubresourceRequest(r),
				"the rule must not match site %q dest %q", tc.site, tc.dest)
			user, entry, err := ResolveBrowserSignIn(r, store, users)
			require.NoError(t, err, "the session cookie must still authenticate here")
			require.NotNil(t, user)
			require.NotNil(t, entry)
			require.Equal(t, "alice", user.Username)
		})
	}
}

// TestResolveBrowserSignIn_RefusesCrossSiteSubresourceDests pins the removed
// TestRequireSessionCookieOrBearer_CrossSiteSubresourceCookieIs401's dest
// loop at the resolver: the SAME valid cookie that authenticates on a
// same-origin request (the honoured table's control row) is refused on every
// cross-site subresource destination, with the refusal distinguishable from
// an invalid cookie (FR-094) and still wrapping ErrSessionNotFound so every
// no-usable-cookie handling applies unchanged. The old test's HTTP 401
// mapping lived in the removed middleware; the gateway layer's mapping of
// this refusal is pinned by pkg/gateway's own cross-site rows.
func TestResolveBrowserSignIn_RefusesCrossSiteSubresourceDests(t *testing.T) {
	users := []config.UserConfig{{Username: "alice"}}
	store := browsersession.New(t.TempDir(), browsersession.Hooks{})
	cookie, _ := mintResendSignIn(t, store, "alice")

	for _, dest := range crossSiteSubresourceDestsFromRule {
		t.Run("refused/cross-site "+dest, func(t *testing.T) {
			user, entry, err := ResolveBrowserSignIn(laneMResolveRequest(cookie, "cross-site", dest), store, users)
			require.Nil(t, user,
				"a VALID session cookie on a cross-site %s request must not authenticate", dest)
			require.Nil(t, entry)
			require.ErrorIs(t, err, ErrSessionCookieCrossSiteSubresource,
				"the refusal must be distinguishable from an invalid cookie, for the log and for callers")
			require.ErrorIs(t, err, ErrSessionNotFound,
				"and it must wrap ErrSessionNotFound, so every existing no-usable-cookie handling applies unchanged")
		})
	}
}

// TestResolveBrowserSignIn_CrossSiteSubresourceWithoutCookieIsPlainNotFound
// keeps the two "no user" answers apart (the removed
// TestResolveUserFromCookie_CrossSiteSubresourceWithoutCookieIsPlainNotFound):
// a request that carries no cookie at all is the routine case and must not be
// reported as a refused cookie.
func TestResolveBrowserSignIn_CrossSiteSubresourceWithoutCookieIsPlainNotFound(t *testing.T) {
	users := []config.UserConfig{{Username: "alice"}}
	store := browsersession.New(t.TempDir(), browsersession.Hooks{})
	user, entry, err := ResolveBrowserSignIn(laneMResolveRequest("", "cross-site", "image"), store, users)
	require.Nil(t, user)
	require.Nil(t, entry)
	require.ErrorIs(t, err, ErrSessionNotFound)
	require.NotErrorIs(t, err, ErrSessionCookieCrossSiteSubresource,
		"no cookie is the routine case: it must not be reported as a refused cookie")
}
