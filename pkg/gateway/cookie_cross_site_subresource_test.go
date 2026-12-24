// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Layer 2 of FIX4 preview-cookie-residual (2026-09-14), proven through the live
// gateway auth paths rather than the middleware helper alone.
//
// The rule (ADR-067 D15.8): the omnipus-session cookie is ignored on a request
// marked Sec-Fetch-Site: cross-site with a subresource Sec-Fetch-Dest — the
// store-based resolver middleware.ResolveBrowserSignIn returns
// ErrSessionCookieCrossSiteSubresource for it (the middleware-level matrix
// lives on in IsCrossSiteSubresourceRequest). This file proves the gateway's
// cookie-auth call sites actually inherit it — checkBearerAuth (every withAuth
// route) and withOptionalAuth — and that a same-origin request carrying the
// same valid sign-in cookie is unaffected on each. A rule that only the
// helper's own tests exercise would be the documented-but-unwired shape.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/browsersession"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// crossSiteGatewayBoard builds the cross-site rule's fixture over the browser
// sign-in store (FR-100 seeding, spec line 287; FR-092: the cookie resolves
// against the store — Chief Architect ruling P3-B, 20 Dec 2026, ruling 1).
// The old single-slot session_token_hash seeding is removed (spec line 289).
// It returns the config, the store to put in the request context
// (withSignInStore), and the store sign-in's plaintext cookie
// "<id>.<secret>" (FR-077).
func crossSiteGatewayBoard(t *testing.T) (*config.Config, *browsersession.Store, string) {
	t.Helper()
	home := t.TempDir()
	cookie, _ := laneCSeedStoreUser(t, home, "real-user")
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			Users:                []config.UserConfig{{Username: "real-user"}},
			AuthMismatchLogLevel: "warn",
		},
	}
	store := browsersession.New(home, browsersession.Hooks{})
	return cfg, store, cookie
}

func crossSiteGatewayRequest(site, dest, cookieValue string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces", nil)
	r.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: cookieValue})
	if site != "" {
		r.Header.Set("Sec-Fetch-Site", site)
	}
	if dest != "" {
		r.Header.Set("Sec-Fetch-Dest", dest)
	}
	return r
}

// TestCheckBearerAuth_IgnoresSessionCookieOnCrossSiteSubresource is the
// withAuth path: an authenticated API GET that a framed preview's <img> could
// aim at, carrying a VALID session cookie the way WebKit sends it.
func TestCheckBearerAuth_IgnoresSessionCookieOnCrossSiteSubresource(t *testing.T) {
	cfg, store, cookie := crossSiteGatewayBoard(t)

	// POSITIVE CONTROL: the same cookie authenticates the SPA's own same-origin
	// image request. Without it, the 401 below could just be a bad cookie.
	okRec := httptest.NewRecorder()
	ok := checkBearerAuth(withSignInStore(context.Background(), store), okRec,
		crossSiteGatewayRequest("same-origin", "image", cookie), cfg)
	require.True(t, ok.Authenticated, "the valid sign-in cookie must authenticate a same-origin request (FR-092)")
	require.NotNil(t, ok.User)
	require.Equal(t, "real-user", ok.User.Username)

	recorder := installCookieAuthLogRecorder(t)
	for _, dest := range []string{"image", "script", "style", "iframe"} {
		t.Run(dest, func(t *testing.T) {
			w := httptest.NewRecorder()
			got := checkBearerAuth(withSignInStore(context.Background(), store), w,
				crossSiteGatewayRequest("cross-site", dest, cookie), cfg)
			assert.False(t, got.Authenticated,
				"a cross-site %s request must not be authenticated by the session cookie — this is the request "+
					"WebKit sends from a framed preview (ADR-067 D15.8)", dest)
			assert.Nil(t, got.User)
			assert.Equal(t, http.StatusUnauthorized, w.Code)
		})
	}
	assert.True(t, recorder.contains("ignored on a cross-site subresource request"),
		"the refusal must be logged under its own name")
	assert.False(t, recorder.contains("cookie present but invalid"),
		"and must not be logged as an invalid cookie: the cookie is valid")

	// Top-level navigation is deliberately outside the rule.
	navRec := httptest.NewRecorder()
	nav := checkBearerAuth(withSignInStore(context.Background(), store), navRec,
		crossSiteGatewayRequest("cross-site", "document", cookie), cfg)
	assert.True(t, nav.Authenticated, "a top-level document request keeps cookie auth")
}

// TestWithOptionalAuth_CrossSiteSubresourceCookieIsAnonymous is the optional
// auth path: the handler still runs, but with no user in context.
func TestWithOptionalAuth_CrossSiteSubresourceCookieIsAnonymous(t *testing.T) {
	home := t.TempDir()
	cookie, _ := laneCSeedStoreUser(t, home, "real-user")
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			Users:                []config.UserConfig{{Username: "real-user"}},
			AuthMismatchLogLevel: "warn",
		},
	}
	// withOptionalAuth resolves the cookie against the restAPI's own store
	// (rest_auth.go), derived from (agentLoop, homePath).
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustAgentLoop(t, cfg, msgBus, &restMockProvider{})
	a := &restAPI{agentLoop: al, homePath: home}
	var seen []*config.UserConfig
	handler := a.withOptionalAuth(func(w http.ResponseWriter, r *http.Request) {
		user, _ := r.Context().Value(UserContextKey{}).(*config.UserConfig)
		seen = append(seen, user)
		w.WriteHeader(http.StatusOK)
	})

	serve := func(site, dest string) {
		r := crossSiteGatewayRequest(site, dest, cookie)
		r = r.WithContext(context.WithValue(r.Context(), configContextKey{}, cfg))
		handler(httptest.NewRecorder(), r)
	}
	serve("same-origin", "image")
	serve("cross-site", "image")

	require.Len(t, seen, 2, "the optional-auth handler must run for both requests")
	require.NotNil(t, seen[0], "positive control: a same-origin request carries the cookie's user (FR-092)")
	assert.Equal(t, "real-user", seen[0].Username)
	assert.Nil(t, seen[1],
		"a cross-site subresource request must reach an optional-auth handler as anonymous, not as the user")
}
