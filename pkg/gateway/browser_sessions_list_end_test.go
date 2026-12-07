// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Signed-in browsers (#1096, #1519 lane C) — the three endpoints against
// their full response matrix (TDD order 9; Dataset D-7), including the
// checkpoint-1 failed-save rows 12–14 and the FR-099 scenario "Sign out
// other browsers and Sign out with a failed save".
//
// RED author: qa-lead. Oracles: spec C-1 (paths, response matrix, the exact
// fixed error bodies), the BrowserSessionList order rule (current first; then
// the rest by last_used_at newest first), BrowserSession's exact property set
// (additionalProperties: false), FR-082 (one fixed 404 body for unknown,
// malformed, removed and expired ids; 409 for the caller's own), D-7 rows
// 1–14, FR-081 (CSRF by credential), FR-099 (a failed save is refused at once
// in memory and saved by the next successful write), the BDD scenarios
// "Ending another browser", "Signing out every other browser", "Ending a
// browser that is already gone", "Ending a sign-in without the CSRF header is
// refused", "An End whose save fails is refused at once…", "Sign out other
// browsers and Sign out with a failed save".

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// bsSafariUA / bsFirefoxUA are D-16 rows 4 and 3: distinct labels for the
// three-browser fixtures.
const (
	bsSafariUA  = "Mozilla/5.0 (iPad; CPU OS 17_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.1 Mobile/15E148 Safari/604.1"
	bsFirefoxUA = "Mozilla/5.0 (X11; Linux x86_64; rv:121.0) Gecko/20100101 Firefox/121.0"
)

// TestBrowserSessions_ListEndSignOutOthers drives the three routes end to end:
// the list (shape, order, current marking), End (204 / 409 own / the one 404
// body), sign-out-others (200 {ended:n}), and the D-7 CSRF and mixed-credential
// rows. Nothing here invents wording: every asserted body is copied from the
// spec's fixed-body table.
func TestBrowserSessions_ListEndSignOutOthers(t *testing.T) {
	f := newBSFixture(t)

	chrome := f.login(bsChromeUA)   // signed in first; mint counts as use
	safari := f.login(bsSafariUA)   // used second
	firefox := f.login(bsFirefoxUA) // used third (newest)

	safariID := bsSessionID(safari.Session)
	firefoxID := bsSessionID(firefox.Session)
	require.Len(t, safariID, 16, "precondition: new-format ids")

	// ---- GET /auth/browser-sessions -------------------------------------
	t.Run("list shape, order and current marking", func(t *testing.T) {
		rec := f.do(http.MethodGet, bsListPath, chrome, "", nil, false)
		body := bsDecodeJSON(t, rec)
		require.Equal(t, float64(10), body["max_sessions"],
			"max_sessions is 10 (founder #1096 Q1 A)")
		require.Nil(t, body["last_used_at"], "the list itself carries no last use")
		sessions, _ := body["sessions"].([]any)
		require.Len(t, sessions, 3, "three browsers are signed in")

		// Order: the current sign-in first; the rest by last_used_at, newest
		// first — firefox (newest use), then safari, then chrome is first as
		// current regardless of age.
		labels := []string{}
		currents := []bool{}
		ids := []string{}
		for _, s := range sessions {
			row, _ := s.(map[string]any)
			labels = append(labels, row["label"].(string))
			currents = append(currents, row["current"].(bool))
			ids = append(ids, row["id"].(string))
		}
		require.Equal(t, []string{"Chrome on macOS", "Firefox on Linux", "Safari on iPadOS"}, labels,
			"the current sign-in is listed first, the rest newest-used first")
		require.Equal(t, []bool{true, false, false}, currents,
			"current is true only for the caller's own browser sign-in")

		// Row shape: exactly the BrowserSession properties (C-1: the id is a
		// non-secret routing prefix; no hash, no address, no raw UA).
		row, _ := sessions[0].(map[string]any)
		require.Equal(t, bsSessionID(chrome.Session), row["id"], "the id is the cookie's id")
		for _, key := range []string{"id", "label", "device_kind", "signed_in_at", "last_used_at", "expires_at", "current"} {
			require.Contains(t, row, key, "BrowserSession must carry %q", key)
		}
		require.Len(t, row, 7, "BrowserSession carries exactly its seven properties (additionalProperties: false)")

		// 24-hour lifetime: expires_at - signed_in_at = SessionCookieMaxAge
		// (founder Q112 A).
		const rfc3339 = "2006-01-02T15:04:05Z07:00"
		signedIn, err := time.Parse(time.RFC3339, row["signed_in_at"].(string))
		require.NoError(t, err)
		expires, err := time.Parse(time.RFC3339, row["expires_at"].(string))
		require.NoError(t, err)
		require.Equal(t, 24*time.Hour, expires.Sub(signedIn),
			"expires_at is signed_in_at plus the 24-hour lifetime (founder Q112 A)")
		_ = ids
		_ = rfc3339
	})

	// ---- End (D-7 rows 1, 2, 3, 4, 6, 7) --------------------------------
	t.Run("end another live sign-in", func(t *testing.T) {
		rec := f.do(http.MethodDelete, bsEndPath(safariID), chrome, "", nil, true)
		require.Equal(t, http.StatusNoContent, rec.Code, "D-7 row 1: 204 (got %d: %s)", rec.Code, rec.Body.String())
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, safari, "", nil, false),
			"Safari after its sign-in was ended")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, firefox, "", nil, false),
			"Firefox is unaffected")
		// The removal is on disk: the reload lists two rows.
		body := bsDecodeJSON(t, f.do(http.MethodGet, bsListPath, chrome, "", nil, false))
		sessions, _ := body["sessions"].([]any)
		require.Len(t, sessions, 2, "the ended sign-in is gone from the list")
	})

	t.Run("end the caller's own sign-in is refused 409", func(t *testing.T) {
		rec := f.do(http.MethodDelete, bsEndPath(bsSessionID(chrome.Session)), chrome, "", nil, true)
		bsAssertError(t, rec, http.StatusConflict, bsErrCurrentText, bsErrCurrentCode, nil)
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, chrome, "", nil, false),
			"the caller's own sign-in survives the 409")
	})

	t.Run("the one 404 body for unknown, malformed, removed and expired", func(t *testing.T) {
		// D-7 row 3: well-formed unknown id.
		rec := f.do(http.MethodDelete, bsEndPath(strings.Repeat("z", 16)), chrome, "", nil, true)
		bsAssertError(t, rec, http.StatusNotFound, bsErrNotFoundText, bsErrNotFoundCode, nil)

		// D-7 row 6: `abc` fails the pattern — the same fixed body.
		rec = f.do(http.MethodDelete, bsEndPath("abc"), chrome, "", nil, true)
		bsAssertError(t, rec, http.StatusNotFound, bsErrNotFoundText, bsErrNotFoundCode, nil)

		// D-7 row 7: 16 chars with an encoded `/` — no path traversal, the
		// same fixed body.
		rec = f.do(http.MethodDelete, bsEndPath("AAAA%2FAAAAAAAAAA"), chrome, "", nil, true)
		bsAssertError(t, rec, http.StatusNotFound, bsErrNotFoundText, bsErrNotFoundCode, nil)

		// D-7 row 4: an id ended a moment ago and saved — the same fixed body.
		rec = f.do(http.MethodDelete, bsEndPath(safariID), chrome, "", nil, true)
		bsAssertError(t, rec, http.StatusNotFound, bsErrNotFoundText, bsErrNotFoundCode, nil)
	})

	t.Run("end an expired sign-in answers the same 404 (D-7 row 5)", func(t *testing.T) {
		f := newBSFixture(t) // this row rewrites the set and restarts its own gateway
		// A sign-in issued 25 hours ago, crafted in the set file the way C-1
		// Storage defines it; a restart makes the store read it.
		expiredSecret := bsSessionToken(t)
		liveSecret := bsSessionToken(t)
		bsWriteSessionsFile(t, f.home, []bsSessionEntry{
			{ID: "EXPIREDAAAAAAAA0", Hash: bsHashPassword(t, expiredSecret),
				IssuedAt: time.Now().Add(-25 * time.Hour), Label: "Unknown browser", DeviceKind: "unknown"},
			{ID: "LIVEAAAAAAAAAAA1", Hash: bsHashPassword(t, liveSecret),
				IssuedAt: time.Now(), Label: "Edge on Windows", DeviceKind: "desktop"},
		})
		f.restartAPI()
		liveJar := &bsJar{Session: "LIVEAAAAAAAAAAA1." + liveSecret}

		// Precondition: the live crafted sign-in authenticates, the expired
		// one is refused.
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, liveJar, "", nil, false), "the live crafted sign-in")
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath,
			&bsJar{Session: "EXPIREDAAAAAAAA0." + expiredSecret}, "", nil, false), "the expired crafted sign-in")

		// The list never shows expired ones.
		body := bsDecodeJSON(t, f.do(http.MethodGet, bsListPath, liveJar, "", nil, false))
		sessions, _ := body["sessions"].([]any)
		require.Len(t, sessions, 1, "expired sign-ins are never listed")

		// End of the expired id: the one 404 body.
		rec := f.do(http.MethodDelete, bsEndPath("EXPIREDAAAAAAAA0"), liveJar, "", nil, true)
		bsAssertError(t, rec, http.StatusNotFound, bsErrNotFoundText, bsErrNotFoundCode, nil)
	})

	// ---- CSRF (D-7 rows 9, 10; FR-081) ----------------------------------
	t.Run("cookie mutations need the CSRF header", func(t *testing.T) {
		// (a) no X-CSRF-Token; (b) a header that does not match the cookie.
		for _, tc := range []struct {
			name string
			hdr  map[string]string
		}{
			{"missing X-CSRF-Token", nil},
			{"mismatched X-CSRF-Token", map[string]string{"X-Csrf-Token": "not-the-cookie-value"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rec := f.do(http.MethodDelete, bsEndPath(firefoxID), chrome, "", tc.hdr, false)
				require.Equal(t, http.StatusForbidden, rec.Code,
					"today's CSRF refusal (got %d: %s)", rec.Code, rec.Body.String())
				// Every sign-in is still live.
				bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, firefox, "", nil, false),
					"the target sign-in survives the refused End")
				bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, chrome, "", nil, false),
					"the caller survives the refused End")

				rec = f.do(http.MethodPost, bsOthersPath, chrome, "", tc.hdr, false)
				require.Equal(t, http.StatusForbidden, rec.Code,
					"sign-out-others is refused without the CSRF header too (got %d: %s)", rec.Code, rec.Body.String())
				bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, firefox, "", nil, false),
					"nothing ended by the refused bulk call")
			})
		}
	})

	// ---- sign-out-others (200 {ended:n}) --------------------------------
	t.Run("sign out other browsers", func(t *testing.T) {
		// chrome + firefox are live; the bulk call ends firefox only.
		rec := f.do(http.MethodPost, bsOthersPath, chrome, "", nil, true)
		require.Equal(t, http.StatusOK, rec.Code, "got %d: %s", rec.Code, rec.Body.String())
		var body struct {
			Ended int `json:"ended"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.Equal(t, 1, body.Ended, "exactly the one other browser was ended")
		require.Equal(t, map[string]any{"ended": float64(1)}, bsBodyMap(t, rec),
			"the response carries exactly {ended: n}")

		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, firefox, "", nil, false), "firefox")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, chrome, "", nil, false), "the caller stays signed in")

		// A second bulk call: nothing left to end.
		rec = f.do(http.MethodPost, bsOthersPath, chrome, "", nil, true)
		require.Equal(t, http.StatusOK, rec.Code)
		body = struct {
			Ended int `json:"ended"`
		}{}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.Equal(t, 0, body.Ended, "nothing left to end")
	})

	// ---- D-7 row 11: mixed cookie+bearer DELETE -------------------------
	t.Run("mixed cookie and bearer DELETE is a bearer request", func(t *testing.T) {
		// A fresh browser to end, so the mixed request has a real target.
		target := f.login(bsFirefoxUA)
		targetID := bsSessionID(target.Session)
		hdr := bearerHeader(chrome.Bearer)
		rec := f.do(http.MethodDelete, bsEndPath(targetID), chrome, "", hdr, false)
		require.Equal(t, http.StatusNoContent, rec.Code,
			"a mixed request is a bearer request: no CSRF needed, the End is allowed (D-7 row 11; got %d: %s)",
			rec.Code, rec.Body.String())
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, target, "", nil, false), "the ended target")
	})

	// ---- D-7 rows 12–14: an End whose save fails (FR-099) ---------------
	// The accepted risk (T11, DOC-009) is deliberately NOT pinned as a
	// requirement anywhere here: a failing disk plus a restart before any
	// successful write brings the ended sign-in back until its 24 h end. The
	// documentation carries that risk; no test requires it (checkpoint 1).
	t.Run("an End whose save fails is refused at once and saved by the next write", func(t *testing.T) {
		g := newBSFixture(t)
		caller := g.login(bsChromeUA)
		target := g.login(bsFirefoxUA)
		targetID := bsSessionID(target.Session)
		_, targetSecret, _ := strings.Cut(target.Session, ".")

		// The write fault: a read-only home folder — reads still work, no
		// temporary file can be created, so the store's atomic write fails
		// and the file keeps its previous content (the write-failure
		// seam's filesystem shape, FR-099).
		require.NoError(t, os.Chmod(g.home, 0o555))
		t.Cleanup(func() { _ = os.Chmod(g.home, 0o755) })

		logs := &bsLogCapture{}
		prevLogger := slog.Default()
		slog.SetDefault(slog.New(logs))
		rec := g.do(http.MethodDelete, bsEndPath(targetID), caller, "", nil, true)
		slog.SetDefault(prevLogger)
		require.NoError(t, os.Chmod(g.home, 0o755)) // the fault is cleared again

		// D-7 row 12: the plain uncoded 500 with the exact fixed body.
		bsAssertUncodedError(t, rec, http.StatusInternalServerError, bsErrNotSavedText)

		// Refused at once — the end happens in memory, before any save (C-1).
		bsRequireRefused(t, g.do(http.MethodGet, bsValidatePath, target, "", nil, false),
			"the ended sign-in is refused although its removal could not be saved")

		// Not listed.
		body := bsDecodeJSON(t, g.do(http.MethodGet, bsListPath, caller, "", nil, false))
		sessions, _ := body["sessions"].([]any)
		require.Len(t, sessions, 1, "only the caller is listed")
		shown, _ := sessions[0].(map[string]any)
		require.Equal(t, bsSessionID(caller.Session), shown["id"],
			"the ended sign-in is not listed although the save failed")

		// One ERROR naming the failed save, with no hash and no cookie.
		errs := logs.errorRecords()
		require.Len(t, errs, 1, "exactly one ERROR is logged for the failed save, got %d", len(errs))
		blob := errs[0].Message
		errs[0].Attrs(func(a slog.Attr) bool {
			blob += " " + fmt.Sprint(a.Value.Any())
			return true
		})
		require.Contains(t, blob, "save", "the ERROR names the failed save")
		require.NotContains(t, blob, targetSecret, "the ERROR carries no cookie secret")
		require.NotRegexp(t, `\$2[aby]\$`, blob, "the ERROR carries no hash")

		// D-7 row 13: ending the same id again while the write still fails
		// answers 404 — the id is no longer in the set.
		rec = g.do(http.MethodDelete, bsEndPath(targetID), caller, "", nil, true)
		bsAssertError(t, rec, http.StatusNotFound, bsErrNotFoundText, bsErrNotFoundCode, nil)

		// D-7 row 14: the fault cleared and a new sign-in made — the next
		// successful write of any cause saves the removal, with no separate
		// retry. The ended entry is gone from disk…
		d := g.login(bsSafariUA)
		users, _ := bsSessionsDiskJSON(t, g.home)["users"].(map[string]any)
		rows, _ := users[bsUsername].([]any)
		onDisk := []string{}
		for _, r := range rows {
			m, _ := r.(map[string]any)
			id, _ := m["id"].(string)
			onDisk = append(onDisk, id)
		}
		require.Equal(t, []string{bsSessionID(caller.Session), bsSessionID(d.Session)}, onDisk,
			"the file holds exactly the surviving sign-ins; the ended entry is gone")

		// …and the old cookie stays refused after a restart.
		g.restartAPI()
		bsRequireRefused(t, g.do(http.MethodGet, bsValidatePath, target, "", nil, false),
			"after the removal was saved, the ended sign-in stays refused after a restart")
	})

	// ---- FR-099: Sign out other browsers and Sign out with a failed save
	t.Run("Sign out other browsers and Sign out with a failed save", func(t *testing.T) {
		g := newBSFixture(t)
		a := g.login(bsChromeUA)
		b := g.login(bsSafariUA)
		c := g.login(bsFirefoxUA)
		aID, bID, cID := bsSessionID(a.Session), bsSessionID(b.Session), bsSessionID(c.Session)

		// The write fault on for the bulk call.
		require.NoError(t, os.Chmod(g.home, 0o555))
		t.Cleanup(func() { _ = os.Chmod(g.home, 0o755) })
		rec := g.do(http.MethodPost, bsOthersPath, a, "", nil, true)
		require.NoError(t, os.Chmod(g.home, 0o755))

		// The uncoded 500 body; B and C are refused at once and not listed.
		bsAssertUncodedError(t, rec, http.StatusInternalServerError, bsErrNotSavedText)
		bsRequireRefused(t, g.do(http.MethodGet, bsValidatePath, b, "", nil, false), "browser B")
		bsRequireRefused(t, g.do(http.MethodGet, bsValidatePath, c, "", nil, false), "browser C")
		body := bsDecodeJSON(t, g.do(http.MethodGet, bsListPath, a, "", nil, false))
		sessions, _ := body["sessions"].([]any)
		require.Len(t, sessions, 1, "only A is listed after the bulk sign-out")
		shown, _ := sessions[0].(map[string]any)
		require.Equal(t, aID, shown["id"], "the refused sign-ins are not listed")

		// A second bulk call answers 200 {ended: 0} — nothing left to end.
		rec = g.do(http.MethodPost, bsOthersPath, a, "", nil, true)
		require.Equal(t, http.StatusOK, rec.Code, "got %d: %s", rec.Code, rec.Body.String())
		require.Equal(t, map[string]any{"ended": float64(0)}, bsBodyMap(t, rec))

		// A signs out while the write still fails: the same 500, both cookies
		// are cleared in the response, and A's old cookie answers 401.
		require.NoError(t, os.Chmod(g.home, 0o555))
		rec = g.do(http.MethodPost, "/api/v1/auth/logout", a, "", nil, true)
		require.NoError(t, os.Chmod(g.home, 0o755))
		bsAssertUncodedError(t, rec, http.StatusInternalServerError, bsErrNotSavedText)
		for _, name := range []string{bsSessionCookie, bsHTTPCSRFCookie} {
			cleared := false
			for _, ck := range rec.Result().Cookies() {
				if ck.Name != name {
					continue
				}
				expired := ck.MaxAge < 0 || (!ck.Expires.IsZero() && ck.Expires.Before(time.Now()))
				if ck.Value == "" && expired {
					cleared = true
				}
			}
			require.True(t, cleared, "the %s cookie must be cleared even when the save fails", name)
		}
		bsRequireRefused(t, g.do(http.MethodGet, bsValidatePath, a, "", nil, false),
			"A's old cookie answers 401 although the save failed")

		// The fault cleared and browser D signed in: browser_sessions.json
		// holds only D — the removals of A, B and C were saved by that write.
		d := g.login(bsChromeUA)
		users, _ := bsSessionsDiskJSON(t, g.home)["users"].(map[string]any)
		rows, _ := users[bsUsername].([]any)
		onDisk := []string{}
		for _, r := range rows {
			m, _ := r.(map[string]any)
			id, _ := m["id"].(string)
			onDisk = append(onDisk, id)
		}
		require.Equal(t, []string{bsSessionID(d.Session)}, onDisk, "only D remains on disk")
		require.NotContains(t, onDisk, aID, "A's removal was saved by the next write")
		require.NotContains(t, onDisk, bID, "B's removal was saved by the next write")
		require.NotContains(t, onDisk, cID, "C's removal was saved by the next write")
	})
}

// bsLogCapture is an slog.Handler that records every record it receives so a
// test can assert the ERROR log without a production seam.
type bsLogCapture struct {
	mu      sync.Mutex
	records []slog.Record
}

func (h *bsLogCapture) Enabled(context.Context, slog.Level) bool { return true }

func (h *bsLogCapture) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, r)
	return nil
}

func (h *bsLogCapture) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *bsLogCapture) WithGroup(string) slog.Handler      { return h }

// errorRecords returns the captured records at ERROR level or above.
func (h *bsLogCapture) errorRecords() []slog.Record {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []slog.Record
	for _, r := range h.records {
		if r.Level >= slog.LevelError {
			out = append(out, r)
		}
	}
	return out
}

// mustMap decodes a whole JSON object response.
func bsBodyMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &m), "body: %s", rec.Body.String())
	return m
}
