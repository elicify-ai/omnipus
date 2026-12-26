// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_signin_edges_test.go — checker round 3, removed-tests #7–#11, #18
// (resolver edge cases) and #20 (the AuthMismatchLogLevel mapping): the old
// single-slot resolver tests (ResolveUserFromCookie /
// RequireSessionCookieOrBearer, session_cookie_test.go at release
// 460841689b:206–640) were removed with that API; this file pins the same
// edge oracles against the store-based resolver the spec replaced them with
// (signed-in-browsers-spec.md line 287, FR-077, FR-092, C-1 Storage). Every
// expected value here comes from the spec's written rules, never from the
// resolver's output.
package middleware

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// laneMResolveRequest builds a request carrying the given session cookie
// value (or none when empty) plus the given Sec-Fetch headers, the way the
// gateway's cookie-auth call sites receive one.
func laneMResolveRequest(cookieValue, site, dest string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces", nil)
	if cookieValue != "" {
		r.AddCookie(&http.Cookie{Name: SessionCookieName, Value: cookieValue})
	}
	if site != "" {
		r.Header.Set("Sec-Fetch-Site", site)
	}
	if dest != "" {
		r.Header.Set("Sec-Fetch-Dest", dest)
	}
	return r
}

// TestResolveBrowserSignIn_EdgeMatrix — removed tests #7–#11 and the resolver
// half of #18, re-derived from the spec's written rules (FR-077: the secret
// is the proof; FR-092: the cookie resolves against the store; C-1 Storage:
// a removed account is refused; FR-094: the cross-site subresource refusal).
func TestResolveBrowserSignIn_EdgeMatrix(t *testing.T) {
	users := []config.UserConfig{{Username: "alice"}, {Username: "bob"}}

	t.Run("cookie absent → ErrSessionNotFound (#7)", func(t *testing.T) {
		store := newResendStore(t)
		user, entry, err := ResolveBrowserSignIn(laneMResolveRequest("", "", ""), store, users)
		require.ErrorIs(t, err, ErrSessionNotFound)
		require.Nil(t, user)
		require.Nil(t, entry)
	})

	t.Run("present but empty cookie value → ErrSessionNotFound (#11)", func(t *testing.T) {
		store := newResendStore(t)
		r := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces", nil)
		r.AddCookie(&http.Cookie{Name: SessionCookieName, Value: ""})
		user, entry, err := ResolveBrowserSignIn(r, store, users)
		require.ErrorIs(t, err, ErrSessionNotFound)
		require.Nil(t, user)
		require.Nil(t, entry)
	})

	t.Run("cookie names no live sign-in → ErrSessionNotFound (#8)", func(t *testing.T) {
		store := newResendStore(t)
		user, entry, err := ResolveBrowserSignIn(laneMResolveRequest("unknownid0000001.its-secret-value", "", ""), store, users)
		require.ErrorIs(t, err, ErrSessionNotFound)
		require.Nil(t, user)
		require.Nil(t, entry)
	})

	t.Run("valid id, wrong secret (the proof fails) → ErrSessionNotFound", func(t *testing.T) {
		store := newResendStore(t)
		_, entry := mintResendSignIn(t, store, "alice")
		user, got, err := ResolveBrowserSignIn(laneMResolveRequest(entry.ID+".a-wrong-secret", "", ""), store, users)
		require.ErrorIs(t, err, ErrSessionNotFound,
			"FR-077: the secret is the proof — an id with the wrong secret is refused")
		require.Nil(t, user)
		require.Nil(t, got)
	})

	t.Run("nil store → ErrSessionNotFound (deny-by-default, Hard Constraint 6)", func(t *testing.T) {
		user, entry, err := ResolveBrowserSignIn(laneMResolveRequest("whatever.whatever", "", ""), nil, users)
		require.ErrorIs(t, err, ErrSessionNotFound)
		require.Nil(t, user)
		require.Nil(t, entry)
	})

	t.Run("cross-site subresource with a valid cookie → ErrSessionCookieCrossSiteSubresource (#5 resolver half)", func(t *testing.T) {
		store := newResendStore(t)
		cookie, _ := mintResendSignIn(t, store, "alice")
		_, _, err := ResolveBrowserSignIn(laneMResolveRequest(cookie, "cross-site", "image"), store, users)
		require.ErrorIs(t, err, ErrSessionCookieCrossSiteSubresource,
			"FR-094: the cookie is never evaluated on a cross-site subresource request")
		// The same request same-origin authenticates (the rule is the
		// labelling, not the cookie).
		user, _, errOK := ResolveBrowserSignIn(laneMResolveRequest(cookie, "same-origin", "image"), store, users)
		require.NoError(t, errOK)
		require.NotNil(t, user)
	})

	t.Run("multiple users configured → the entry's OWN user matches (#10)", func(t *testing.T) {
		store := newResendStore(t)
		cookie, entry := mintResendSignIn(t, store, "bob")
		user, got, err := ResolveBrowserSignIn(laneMResolveRequest(cookie, "", ""), store, users)
		require.NoError(t, err)
		require.NotNil(t, user)
		require.Equal(t, "bob", user.Username,
			"the resolver matches the sign-in's own account, not the first configured user")
		require.NotNil(t, got)
		require.Equal(t, entry.ID, got.ID)
	})

	t.Run("removed account → ErrSessionNotFound (C-1 Storage, #9)", func(t *testing.T) {
		store := newResendStore(t)
		cookie, _ := mintResendSignIn(t, store, "gone-user")
		user, got, err := ResolveBrowserSignIn(laneMResolveRequest(cookie, "", ""), store, users)
		require.ErrorIs(t, err, ErrSessionNotFound,
			"C-1 Storage: the account no longer exists, so the sign-in is refused")
		require.Nil(t, user)
		require.Nil(t, got)
	})

	t.Run("positive control: a valid cookie of a configured user resolves", func(t *testing.T) {
		store := newResendStore(t)
		cookie, entry := mintResendSignIn(t, store, "alice")
		user, got, err := ResolveBrowserSignIn(laneMResolveRequest(cookie, "", ""), store, users)
		require.NoError(t, err)
		require.NotNil(t, user)
		require.Equal(t, "alice", user.Username)
		require.NotNil(t, got)
		require.Equal(t, entry.ID, got.ID)
	})
}

// TestLogInvalidSessionCookiePresent_UsesTheConfiguredLevel — removed test
// #20 (the AuthMismatchLogLevel mapping): the level is the configured one,
// defaulting to warn; an unknown value falls back to warn (fail-loud); a nil
// cfg logs at the default rather than skipping the signal; and the routine
// no-cookie request stays silent.
func TestLogInvalidSessionCookiePresent_UsesTheConfiguredLevel(t *testing.T) {
	cases := []struct {
		name   string
		level  string
		nilCfg bool
		want   slog.Level
	}{
		{name: "default empty → warn", level: "", want: slog.LevelWarn},
		{name: "debug → debug", level: "debug", want: slog.LevelDebug},
		{name: "info → info", level: "info", want: slog.LevelInfo},
		{name: "warn → warn", level: "warn", want: slog.LevelWarn},
		{name: "unknown value falls back to warn (fail-loud)", level: "shout", want: slog.LevelWarn},
		{name: "nil cfg logs at the default level", nilCfg: true, want: slog.LevelWarn},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			capture := laneMCaptureLogsNew(t)
			r := laneMResolveRequest("a-cookie-that-matches-nothing", "", "")
			if tc.nilCfg {
				LogInvalidSessionCookiePresent(r, nil)
			} else {
				cfg := &config.Config{Gateway: config.GatewayConfig{AuthMismatchLogLevel: tc.level}}
				LogInvalidSessionCookiePresent(r, cfg)
			}
			records := capture.records()
			require.Len(t, records, 1, "the invalid-cookie signal is logged exactly once")
			require.Equal(t, tc.want, records[0].level,
				"the signal is logged at the configured level (AuthMismatchLogLevel)")
			require.Contains(t, records[0].msg, "cookie present but invalid")
		})
	}

	t.Run("no cookie at all is silent (the routine case)", func(t *testing.T) {
		capture := laneMCaptureLogsNew(t)
		LogInvalidSessionCookiePresent(laneMResolveRequest("", "", ""),
			&config.Config{Gateway: config.GatewayConfig{AuthMismatchLogLevel: "debug"}})
		assert.Empty(t, capture.records(),
			"a request that carries no omnipus-session cookie logs nothing — that is not a security signal")
	})
}

// laneMCapturedLog is one captured record.
type laneMCapturedLog struct {
	level slog.Level
	msg   string
}

// laneMCaptureLogs swaps the default slog logger for a capturing handler and
// restores it on cleanup (test-side only).
type laneMCaptureLogs struct {
	mu       sync.Mutex
	captured []laneMCapturedLog
}

func laneMCaptureLogsNew(t *testing.T) *laneMCaptureLogs {
	t.Helper()
	c := &laneMCaptureLogs{}
	prev := slog.Default()
	slog.SetDefault(slog.New(c))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return c
}

func (c *laneMCaptureLogs) Enabled(_ context.Context, _ slog.Level) bool { return true }

func (c *laneMCaptureLogs) Handle(_ context.Context, r slog.Record) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.captured = append(c.captured, laneMCapturedLog{level: r.Level, msg: r.Message})
	return nil
}

func (c *laneMCaptureLogs) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *laneMCaptureLogs) WithGroup(string) slog.Handler      { return c }

func (c *laneMCaptureLogs) records() []laneMCapturedLog {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]laneMCapturedLog{}, c.captured...)
}
