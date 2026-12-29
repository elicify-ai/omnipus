// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/gateway/browsersession"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/stretchr/testify/require"
)

// Developer sign-in bypass must not look up the cookie unless a handler asks
// for the sign-in. Multiple consumers of one request share its first lookup.
func TestBrowserSessions_BypassLooksUpSignInOnlyOnDemand(t *testing.T) {
	home := t.TempDir()
	cfg := laneCFixtureConfig(home)
	cfg.Gateway.DevModeBypass = true
	cookie, entry := laneCSeedStoreUser(t, home, laneCUsername)
	api := &restAPI{
		homePath:  home,
		agentLoop: mustAgentLoop(t, cfg, bus.NewMessageBus(), &restMockProvider{}),
	}

	// For a known cookie, Authenticate reads this clock once to check expiry.
	// The store and credential check are real; only their clock is controlled.
	clockReads := 0
	store := browsersession.New(home, browsersession.Hooks{Now: func() time.Time {
		clockReads++
		return entry.IssuedAt.Add(time.Hour)
	}})
	api.signIns().store = store
	got, result := store.Authenticate(cookie)
	require.Equal(t, browsersession.AuthOK, result, "the fixture cookie must resolve in the real store")
	require.Equal(t, entry.ID, got.ID)
	require.Equal(t, 1, clockReads, "a store lookup of this live cookie must register once")

	request := func(t *testing.T, path string, handler http.HandlerFunc) int {
		t.Helper()
		before := clockReads
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: cookie})
		w := httptest.NewRecorder()
		reached := false
		api.withAuth(func(w http.ResponseWriter, r *http.Request) {
			reached = true
			handler(w, r)
		}).ServeHTTP(w, r)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.True(t, reached, "bypass must reach the authenticated handler")
		return clockReads - before
	}

	t.Run("ordinary_request", func(t *testing.T) {
		reads := request(t, "/api/v1/config", api.HandleConfig)
		require.Equal(t, 0, reads, "ordinary request must not look up the sign-in")
	})
	t.Run("two_consumers_in_one_request", func(t *testing.T) {
		reads := request(t, "/", func(w http.ResponseWriter, r *http.Request) {
			for _, ctx := range []context.Context{r.Context(), context.WithoutCancel(r.Context())} {
				signIn := middleware.BrowserSignInFrom(ctx)
				require.NotNil(t, signIn, "the requester must get the live sign-in")
				require.Equal(t, entry.ID, signIn.ID)
			}
			w.WriteHeader(http.StatusOK)
		})
		require.Equal(t, 1, reads, "one request must look up the sign-in exactly once")
	})
}
