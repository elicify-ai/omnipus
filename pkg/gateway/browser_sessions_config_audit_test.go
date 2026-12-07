// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Signed-in browsers (#1096, #1519 lane C) — the configuration read never
// shows sign-ins (order 19, T8/FR-100), sign-in events are audited (order 20,
// FR-088), and the auth-limiter test fixture (order 22, FR-098/#598).
//
// RED author: qa-lead. Oracles: spec scenario "The configuration read never
// shows sign-ins" (no `sessions`, no `session_token_hash`, no `hash` key
// under any user, no string matching ^\$2[aby]\$); scenario "Sign-in events
// are audited" (browser_sign_in.created / .ended with its cause; each names
// the account and the sign-in id; none holds a cookie value or hash; no
// auditor → nothing written, same answers); FR-098 (fresh limiters per test
// via a fixture; production limits unchanged: 429 after 5 failures).

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
)

// ---------------------------------------------------------------------------
// Order 19 — TestGetConfig_NeverServesSessions
// ---------------------------------------------------------------------------

// walkJSONStrings visits every string value in a decoded JSON document.
func walkJSONStrings(v any, visit func(path string, s string)) {
	switch tv := v.(type) {
	case map[string]any:
		for k, sub := range tv {
			visit(k, "")
			walkJSONStrings(sub, visit)
		}
	case []any:
		for _, sub := range tv {
			walkJSONStrings(sub, visit)
		}
	case string:
		visit("", tv)
	}
}

// TestGetConfig_NeverServesSessions: with two live sign-ins (one legacy, so
// config.json still holds the old session_token_hash) and two stored bearer
// tokens, GET /config contains no `sessions`, no `session_token_hash` or
// `hash` key under any user, and no string matching a bcrypt hash.
func TestGetConfig_NeverServesSessions(t *testing.T) {
	f := newBSFixture(t)
	jar := f.login(bsChromeUA) // sign-in 1 + bearer token 1
	_ = f.login(bsSafariUA)    // sign-in 2 + bearer token 2

	// The GET must be authenticated (bearer is fine).
	rec := f.do(http.MethodGet, "/api/v1/config", nil, "", bearerHeader(jar.Bearer), false)
	require.Equal(t, http.StatusOK, rec.Code, "got %d: %s", rec.Code, rec.Body.String())
	var body any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))

	walkJSONStrings(body, func(path, s string) {
		require.NotEqual(t, "sessions", path, "GET /config must never show a sessions key (FR-100)")
		require.NotEqual(t, "session_token_hash", path, "GET /config must never show session_token_hash")
		require.NotEqual(t, "hash", path, "GET /config must never show a hash key under any user")
		require.NotRegexp(t, `^\$2[aby]\$`, s, "no bcrypt-hash string may be served by GET /config")
	})
}

// ---------------------------------------------------------------------------
// Order 20 — TestBrowserSessions_Audit
// ---------------------------------------------------------------------------

// bsAuditEvents reads the event names (in order) from auditDir/audit.jsonl,
// with each row's full entry for the content assertions.
func bsAuditEvents(t *testing.T, auditDir string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(auditDir, "audit.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	require.NoError(t, err)
	var rows []map[string]any
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil && m["event"] != nil {
			rows = append(rows, m)
		}
	}
	return rows
}

// newBSFixtureWithAuditor is newBSFixture with the restAPI's auditor wired to
// its own temp audit directory. Returns the audit directory.
func newBSFixtureWithAuditor(t *testing.T) (*bsFixture, string) {
	t.Helper()
	auditDir := filepath.Join(t.TempDir(), "system")
	require.NoError(t, os.MkdirAll(auditDir, 0o700))
	logger, err := audit.NewLogger(audit.LoggerConfig{Dir: auditDir, RetentionDays: 90})
	require.NoError(t, err)
	t.Cleanup(func() { _ = logger.Close() })
	f := newBSFixture(t)
	f.auditLogger = logger
	// startAPI builds the restAPI with auditor: f.auditLogger, so the logger
	// must be set before the API exists: restart once to rebuild it. No
	// sessions are on disk yet, so the fresh store is exactly the fixture's
	// empty starting state.
	f.restartAPI()
	return f, auditDir
}

// requireAuditEvents asserts the audit log holds EXACTLY the expected
// (event, cause) sequence, each naming the account and the sign-in id, none
// holding a cookie value or hash.
func requireAuditEvents(t *testing.T, auditDir string, want []struct {
	event string
	cause string
}, forbidden ...string) {
	t.Helper()
	rows := bsAuditEvents(t, auditDir)
	require.Len(t, rows, len(want), "exactly the expected audit events, got %v", rows)
	for i, w := range want {
		require.Equal(t, w.event, rows[i]["event"], "event %d", i)
		blob, err := json.Marshal(rows[i])
		require.NoError(t, err)
		require.Contains(t, string(blob), bsUsername, "event %d must name the account", i)
		for _, f := range forbidden {
			require.NotContains(t, string(blob), f, "event %d must not carry secret material", i)
		}
		if w.cause != "" {
			details, _ := rows[i]["details"].(map[string]any)
			require.Equal(t, w.cause, details["cause"], "event %d must carry its cause", i)
		}
	}
}

// TestBrowserSessions_Audit runs the audit scenario's steps, each in its own
// fixture so the expected event list stays exact.
func TestBrowserSessions_Audit(t *testing.T) {
	t.Run("created per sign-in", func(t *testing.T) {
		f, auditDir := newBSFixtureWithAuditor(t)
		_ = f.login(bsChromeUA)
		_ = f.login(bsSafariUA)
		requireAuditEvents(t, auditDir, []struct {
			event string
			cause string
		}{
			{event: "browser_sign_in.created"},
			{event: "browser_sign_in.created"},
		})
	})

	t.Run("ended with cause end", func(t *testing.T) {
		f, auditDir := newBSFixtureWithAuditor(t)
		a := f.login(bsChromeUA)
		b := f.login(bsSafariUA)
		require.Equal(t, http.StatusNoContent,
			f.do(http.MethodDelete, bsEndPath(bsSessionID(b.Session)), a, "", nil, true).Code)
		requireAuditEvents(t, auditDir, []struct {
			event string
			cause string
		}{
			{event: "browser_sign_in.created"},
			{event: "browser_sign_in.created"},
			{event: "browser_sign_in.ended", cause: "end"},
		})
	})

	t.Run("two ended with cause sign_out_others", func(t *testing.T) {
		f, auditDir := newBSFixtureWithAuditor(t)
		a := f.login(bsChromeUA)
		f.login(bsSafariUA)
		f.login(bsFirefoxUA)
		require.Equal(t, http.StatusOK, f.do(http.MethodPost, bsOthersPath, a, "", nil, true).Code)
		requireAuditEvents(t, auditDir, []struct {
			event string
			cause string
		}{
			{event: "browser_sign_in.created"},
			{event: "browser_sign_in.created"},
			{event: "browser_sign_in.created"},
			{event: "browser_sign_in.ended", cause: "sign_out_others"},
			{event: "browser_sign_in.ended", cause: "sign_out_others"},
		})
	})

	t.Run("ended with cause sign_out", func(t *testing.T) {
		f, auditDir := newBSFixtureWithAuditor(t)
		a := f.login(bsChromeUA)
		f.login(bsSafariUA)
		require.Equal(t, http.StatusNoContent,
			f.do(http.MethodPost, "/api/v1/auth/logout", a, "", nil, true).Code)
		requireAuditEvents(t, auditDir, []struct {
			event string
			cause string
		}{
			{event: "browser_sign_in.created"},
			{event: "browser_sign_in.created"},
			{event: "browser_sign_in.ended", cause: "sign_out"},
		})
	})

	t.Run("ended with cause eviction", func(t *testing.T) {
		// CA Q7 / FR-088: eleven sign-ins create eleven events; the cap
		// produces one more event, for the unambiguously oldest sign-in.
		base := time.Now().UTC().Truncate(time.Second)
		clock := bsQ12NewClock(t, base)
		f, auditDir := newBSFixtureWithAuditor(t)
		var oldestID string
		for i := 0; i < 10; i++ {
			clock.set(base.Add(time.Duration(i) * time.Minute))
			rec := f.tryLogin(bsUsername, bsPassword, fmt.Sprintf("evict-filler-%d/1.0", i))
			require.Equal(t, http.StatusOK, rec.Code)
			if i == 0 {
				cookies := bsSetCookies(t, rec, bsSessionCookie)
				require.Len(t, cookies, 1, "instrument: the first sign-in minted one session cookie")
				oldestID = bsSessionID(cookies[0].Value)
				require.Len(t, oldestID, 16, "instrument: the oldest sign-in has its own id")
			}
		}
		clock.set(base.Add(10 * time.Minute))
		rec := f.tryLogin(bsUsername, bsPassword, "evict-11th/1.0")
		require.Equal(t, http.StatusOK, rec.Code, "the 11th sign-in succeeds and evicts (got %d: %s)", rec.Code, rec.Body.String())
		rows := bsAuditEvents(t, auditDir)
		require.Len(t, rows, 12, "eleven created events and one eviction ended event")
		created, ended := 0, 0
		var eviction bool
		for _, r := range rows {
			switch r["event"] {
			case "browser_sign_in.created":
				created++
			case "browser_sign_in.ended":
				ended++
				details, ok := r["details"].(map[string]any)
				require.True(t, ok, "the ended event carries its details")
				require.Equal(t, "eviction", details["cause"])
				require.Equal(t, oldestID, details["sign_in_id"], "the sole ended entry is the oldest sign-in")
				eviction = true
			}
		}
		require.Equal(t, 11, created)
		require.Equal(t, 1, ended)
		require.True(t, eviction, "the eviction ends exactly one sign-in with cause eviction")
	})

	t.Run("two ended with cause password_change", func(t *testing.T) {
		f, auditDir := newBSFixtureWithAuditor(t)
		a := f.login(bsChromeUA)
		f.login(bsSafariUA)
		require.Equal(t, http.StatusOK, f.do(http.MethodPost, "/api/v1/auth/change-password", a,
			`{"current_password":"`+bsPassword+`","new_password":"BS-NewPassw0rd-2"}`, nil, true).Code)
		requireAuditEvents(t, auditDir, []struct {
			event string
			cause string
		}{
			{event: "browser_sign_in.created"},
			{event: "browser_sign_in.created"},
			{event: "browser_sign_in.ended", cause: "password_change"},
			{event: "browser_sign_in.ended", cause: "password_change"},
		})
	})

	t.Run("expired ends are audited too", bsQ12AuditExpiry)

	t.Run("no auditor configured writes nothing", func(t *testing.T) {
		f := newBSFixture(t) // no auditor wired
		a := f.login(bsChromeUA)
		b := f.login(bsSafariUA)
		require.Equal(t, http.StatusNoContent,
			f.do(http.MethodDelete, bsEndPath(bsSessionID(b.Session)), a, "", nil, true).Code)
		// Same answers, nothing written: the sign-ins still behave.
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, b, "", nil, false), "the ended browser")
	})
}

// ---------------------------------------------------------------------------
// Order 22 — TestAuthLimiters_IsolatedPerTest
// ---------------------------------------------------------------------------

// TestAuthLimiters_IsolatedPerTest drives CA Q10 / FR-098 through two
// consecutive child tests, each with its own fixture and eleven sign-ins.
// No in-place reset or restart stands in for a new test. Construction and
// t.Cleanup restoration are exercised together, not claimed as separate proofs.
// The real 5-failure login and 10/min reauth limits remain positive controls.
func TestAuthLimiters_IsolatedPerTest(t *testing.T) {
	poisoned := newBSFixture(t)
	poisonedJar := poisoned.login("")
	for i := 0; i < 10; i++ {
		rec := poisoned.do(http.MethodPost, "/api/v1/auth/reauth", poisonedJar,
			`{"password":"`+bsPassword+`"}`, nil, true)
		require.Equal(t, http.StatusOK, rec.Code)
	}
	reauth := poisoned.do(http.MethodPost, "/api/v1/auth/reauth", poisonedJar,
		`{"password":"`+bsPassword+`"}`, nil, true)
	require.Equal(t, http.StatusTooManyRequests, reauth.Code, "control: the sibling reauth limiter is really poisoned")
	for i := 0; i < 5; i++ {
		rec := poisoned.tryLogin(bsUsername, "WrongPassword-"+string(rune('a'+i)), "")
		require.Equal(t, http.StatusUnauthorized, rec.Code)
	}
	rec := poisoned.tryLogin(bsUsername, "WrongPassword-6th", "")
	require.Equal(t, http.StatusTooManyRequests, rec.Code,
		"control: the earlier step really left the login limiter poisoned")

	for _, name := range []string{"first fresh test", "next fresh test"} {
		t.Run(name, func(t *testing.T) {
			f := newBSFixture(t)
			var jar *bsJar
			for i := 0; i < 11; i++ {
				jar = f.login(fmt.Sprintf("limiter-batch/1.0 run %d", i))
			}
			// Use the eleventh jar: no twelfth login is hidden in this control.
			for i := 0; i < 10; i++ {
				rec := f.do(http.MethodPost, "/api/v1/auth/reauth", jar,
					`{"password":"`+bsPassword+`"}`, nil, true)
				require.Equal(t, http.StatusOK, rec.Code, "fresh reauth %d must pass: %s", i+1, rec.Body.String())
			}
			rec := f.do(http.MethodPost, "/api/v1/auth/reauth", jar,
				`{"password":"`+bsPassword+`"}`, nil, true)
			require.Equal(t, http.StatusTooManyRequests, rec.Code,
				"control: the production reauth limiter still caps at 10/min")

			for i := 0; i < 5; i++ {
				rec := f.tryLogin(bsUsername, "WrongPassword-late-"+string(rune('a'+i)), "")
				require.Equal(t, http.StatusUnauthorized, rec.Code)
			}
			rec = f.tryLogin(bsUsername, "WrongPassword-late-6th", "")
			require.Equal(t, http.StatusTooManyRequests, rec.Code,
				"the production login limiter still answers 429 after 5 failures")
		})
	}
}
