// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_end_under_lock_test.go — RED tests for #1096: the two
// requests that end sign-ins check the caller's sign-in again under the
// registry lock and answer 401 if it has ended (spec C-1 item 6 / FR-095).
//
//	TestBrowserSessions_EndUnderLockAfterCallerEnded — handler-direct:
//	a live browser sign-in is put into the request with
//	middleware.WithBrowserSignIn, the sign-in is ENDED in the store, and only
//	then is the handler called.
//
//	  1. End another browser (handleEndBrowserSession on another live
//	     sign-in): 401 "not authenticated"; that other browser is still
//	     signed in; no end event for it.
//	  2. Sign out others (handleSignOutOthers): 401 "not authenticated";
//	     all others are still signed in; no end event for them.
//	  3. End itself after it was ended: 401 "not authenticated" — not 409
//	     browser_session_is_current.
//	  Controls (the same calls with a LIVE caller sign-in): End answers
//	  204 and the other sign-in is gone; Sign out others answers 200 with
//	  the ended count and only the caller remains.
//
// Oracles come from the spec sentence, never
// from the new code. "No end event" derives from the store's own event rule:
// the ended event fires ONLY from a successful End (Store.End → Hooks.OnEnded,
// browsersession/store.go), and a successful End removes the id from the live
// set and from browser_sessions.json — so the other sign-in's continued
// presence in BOTH the live set and the store file proves no End ran, and
// with it that no event fired.
//
// The handlers run DIRECTLY (no HTTP server, no auth chain): the request
// carries the caller's identity the way the auth layer attaches it — the
// entry via middleware.WithBrowserSignIn and the account via
// UserContextKey. Nothing else is stubbed; the store is the real
// browser_sessions.json store of a real hub.
package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/browsersession"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/onboarding"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// Fixed fixture ids (16 chars, the store's id shape; distinct letters so a
// wrong id in an assertion names itself). The account is the harness's own
// fixture account — the handlers resolve the caller's set by the
// UserContextKey account, so the seed, the End and the LiveFor assertions
// must all use that one name.
const (
	laneCEndLockCaller  = "eeeeeeeeeeeeeeee" // the caller's own sign-in
	laneCEndLockOther   = "ffffffffffffffff" // another live sign-in
	laneCEndLockOther2  = "gggggggggggggggg" // a second other (the bulk case)
	laneCEndLockAccount = laneCUsername
)

// laneCEndLockEnv builds one handler-direct env: a fresh home with the
// account's sign-ins seeded into browser_sessions.json, a real hub-backed
// store, and the account's *config.UserConfig for UserContextKey. The store
// is created here (before the test ends anything) so the seed file is what
// the hub loads.
func laneCEndLockEnv(t *testing.T, ids ...string) (*restAPI, *browsersession.Store, *browsersession.Entry, *config.UserConfig) {
	t.Helper()
	home := t.TempDir()
	cfg := laneCFixtureConfig(home)
	entries := make([]laneCSignInEntry, 0, len(ids))
	for _, id := range ids {
		entries = append(entries, laneCMintEntry(id, time.Now().UTC().Add(-time.Hour), "Chrome on macOS", "desktop"))
	}
	laneCWriteSessionsFile(t, home, laneCEndLockAccount, entries)

	al := mustAgentLoop(t, cfg, bus.NewMessageBus(), &restMockProvider{})
	api := &restAPI{
		agentLoop:     al,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(home),
		homePath:      home,
		taskStore:     task.New(home + "/tasks"),
	}
	store := api.signInStore()
	require.NotNil(t, store, "the sign-in store must be live once the hub is created")
	callerEntry := store.Get(ids[0])
	require.NotNil(t, callerEntry, "the caller's seeded sign-in must be live in the published set")
	return api, store, callerEntry, &cfg.Gateway.Users[0]
}

// laneCEndLockEndCaller ends the caller's own sign-in in the store — the
// state between "put into the request" and "handler called" in the test's
// setup. Uses the production path (Store.Do + Tx.End, CauseSignOut) exactly
// as HandleLogout does.
func laneCEndLockEndCaller(t *testing.T, store *browsersession.Store) {
	t.Helper()
	var endErr error
	require.NoError(t, store.Do("sign-out", "logout", func(tx *browsersession.Tx) error {
		_, endErr = tx.End(laneCEndLockAccount, []string{laneCEndLockCaller}, browsersession.CauseSignOut)
		return nil
	}), "the fixture end of the caller's sign-in must persist through the store")
	require.NoError(t, endErr, "ending the caller's fixture sign-in must succeed")
}

// laneCEndLockRequest attaches the caller's identity the way the auth layer
// does: the sign-in entry via middleware.WithBrowserSignIn AND the account
// via UserContextKey — the handlers resolve the caller's set through the
// account, so a request without it is not the identity the handlers see in
// production.
func laneCEndLockRequest(entry *browsersession.Entry, user *config.UserConfig, method, path string) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	ctx := middleware.WithBrowserSignIn(req.Context(), entry)
	ctx = context.WithValue(ctx, UserContextKey{}, user)
	return req.WithContext(ctx)
}

// laneCEndLockStillLive asserts the other sign-in is still signed in — in the
// live set AND in browser_sessions.json — which is the no-end-event proof
// (the event fires only from a successful End, and a successful End removes
// the id from both; see the file header).
func laneCEndLockStillLive(t *testing.T, store *browsersession.Store, home, id, what string) {
	t.Helper()
	live := store.LiveFor(laneCEndLockAccount)
	found := false
	for _, e := range live {
		if e.ID == id {
			found = true
		}
	}
	require.True(t, found, "%s must still be signed in (the live set) after the stale-caller refusal", what)
	raw, err := os.ReadFile(home + "/browser_sessions.json")
	require.NoError(t, err)
	require.True(t, strings.Contains(string(raw), id),
		"%s must still be in browser_sessions.json after the stale-caller refusal (no End ran, so no end event fired)", what)
}

// laneCEndLockNotAuthenticated asserts the 401 with today's fixed text.
func laneCEndLockNotAuthenticated(t *testing.T, rec *httptest.ResponseRecorder, what string) {
	t.Helper()
	require.Equal(t, http.StatusUnauthorized, rec.Code, "%s must answer 401 to an ended caller (spec C-1 item 6 / FR-095)", what)
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), "%s must answer JSON", what)
	require.Equal(t, "not authenticated", body["error"], "%s must carry today's fixed refusal text", what)
}

// TestBrowserSessions_EndUnderLockAfterCallerEnded — the three stale-
// caller cases plus the two live-caller controls.
func TestBrowserSessions_EndUnderLockAfterCallerEnded(t *testing.T) {
	t.Run("case 1: End another browser from an ended caller answers 401 and ends nothing", func(t *testing.T) {
		api, store, caller, user := laneCEndLockEnv(t, laneCEndLockCaller, laneCEndLockOther)
		laneCEndLockEndCaller(t, store)
		req := laneCEndLockRequest(caller, user, http.MethodDelete, "/api/v1/auth/browser-sessions/"+laneCEndLockOther)
		rec := httptest.NewRecorder()
		api.handleEndBrowserSession(rec, req, laneCEndLockOther)
		laneCEndLockNotAuthenticated(t, rec, "End another browser")
		laneCEndLockStillLive(t, store, api.homePath, laneCEndLockOther, "the other browser")
	})

	t.Run("case 2: Sign out others from an ended caller answers 401 and ends nothing", func(t *testing.T) {
		api, store, caller, user := laneCEndLockEnv(t, laneCEndLockCaller, laneCEndLockOther, laneCEndLockOther2)
		laneCEndLockEndCaller(t, store)
		req := laneCEndLockRequest(caller, user, http.MethodPost, "/api/v1/auth/browser-sessions/sign-out-others")
		rec := httptest.NewRecorder()
		api.handleSignOutOthers(rec, req)
		laneCEndLockNotAuthenticated(t, rec, "Sign out others")
		laneCEndLockStillLive(t, store, api.homePath, laneCEndLockOther, "the first other browser")
		laneCEndLockStillLive(t, store, api.homePath, laneCEndLockOther2, "the second other browser")
	})

	t.Run("case 3: End itself after it was ended answers 401, not 409", func(t *testing.T) {
		api, store, caller, user := laneCEndLockEnv(t, laneCEndLockCaller, laneCEndLockOther)
		laneCEndLockEndCaller(t, store)
		req := laneCEndLockRequest(caller, user, http.MethodDelete, "/api/v1/auth/browser-sessions/"+laneCEndLockCaller)
		rec := httptest.NewRecorder()
		api.handleEndBrowserSession(rec, req, laneCEndLockCaller)
		laneCEndLockNotAuthenticated(t, rec, "End itself after it was ended")
		require.NotEqual(t, http.StatusConflict, rec.Code,
			"an ended caller ending its own id must not reach the browser_session_is_current answer")
	})

	t.Run("control: End another browser from a LIVE caller answers 204 and the other sign-in ends", func(t *testing.T) {
		api, store, caller, user := laneCEndLockEnv(t, laneCEndLockCaller, laneCEndLockOther)
		req := laneCEndLockRequest(caller, user, http.MethodDelete, "/api/v1/auth/browser-sessions/"+laneCEndLockOther)
		rec := httptest.NewRecorder()
		api.handleEndBrowserSession(rec, req, laneCEndLockOther)
		require.Equal(t, http.StatusNoContent, rec.Code, "the control End must keep today's 204")
		live := store.LiveFor(laneCEndLockAccount)
		for _, e := range live {
			require.NotEqual(t, laneCEndLockOther, e.ID, "the other browser must be signed out by the control End")
		}
	})

	t.Run("control: Sign out others from a LIVE caller answers 200 with the ended count", func(t *testing.T) {
		api, store, caller, user := laneCEndLockEnv(t, laneCEndLockCaller, laneCEndLockOther, laneCEndLockOther2)
		req := laneCEndLockRequest(caller, user, http.MethodPost, "/api/v1/auth/browser-sessions/sign-out-others")
		rec := httptest.NewRecorder()
		api.handleSignOutOthers(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, "the control Sign out others must keep today's 200")
		var body map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.Equal(t, float64(2), body["ended"], "the control must end exactly the two other sign-ins")
		live := store.LiveFor(laneCEndLockAccount)
		require.Len(t, live, 1, "only the caller's sign-in remains after the control bulk")
		require.Equal(t, laneCEndLockCaller, live[0].ID)
	})
}
