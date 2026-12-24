// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_ua_labels_test.go — RED test for #1096 lane C:
// order 22 TestBrowserSessions_UserAgentLabels — the list shows every
//
//	signed-in browser with its label and device kind (User Story 8;
//	dataset D-16 rows 1–14b). Every row signs in with one User-Agent
//	and asserts the exact label and device_kind the list returns.
//
// Level note (recorded for CHECK): the spec's Test Hierarchy puts the label
// rules at Unit (Go) "in isolation". On release the label function does not
// exist — a direct call could not compile and would take the whole package's
// tests down with it. The rows are pinned here through the real sign-in and
// list surface instead, which asserts the same exact label/device_kind pairs
// from D-16; the isolated unit over the label rules is a known gap the
// implementer's function must satisfy (the same expected values, cited to
// D-16, not derived from any implementation).
//
// RED on release f1f192a7b6: POST /auth/login succeeds but there is no
// signed-in set and no list route, so every row stops at its list request.
package gateway

import (
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// laneCLoginWithUA signs in through POST /auth/login presenting the given
// User-Agent header (the sign-in's label input, D-16).
func laneCLoginWithUA(t *testing.T, srv *httptest.Server, ua string) *laneCBrowser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	b := &laneCBrowser{t: t, srv: srv, client: &http.Client{Jar: jar}}
	res := b.doFull(http.MethodPost, "/api/v1/auth/login",
		map[string]any{"username": laneCUsername, "password": laneCPassword},
		map[string]any{"User-Agent": ua})
	defer res.Body.Close()
	require.Equal(t, http.StatusOK, res.StatusCode, "login with the D-16 User-Agent must succeed: %s", laneCReadBody(t, res))
	for _, c := range res.Cookies() {
		switch c.Name {
		case laneCSessionCookie:
			b.session = c.Value
		case laneCCSRFCookie, middleware.CSRFCookieName:
			b.csrf = c.Value
		}
	}
	require.NotEmpty(t, b.session, "login must issue %s", laneCSessionCookie)
	return b
}

// laneCD16Row1UA is D-16 row 1's exact User-Agent (the anchor the boundary
// rows 14a/14b are built from).
const laneCD16Row1UA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

// laneCD16BoundaryUA builds D-16 rows 14a/14b: row 1's header with padding
// inserted after "(Macintosh; …)" so that "Chrome/" occupies bytes 506 to 512
// in the spec's 1-based numbering — "the last byte read", since only the
// first 512 bytes are read (14a) — or one byte further, so the token crosses
// the boundary (14b — a token cut at the boundary is not recognised; the
// system, read before the token, is still "desktop"). tokenStart is that
// position as a 0-based string index: 505 (0-based) is spec byte 506, so the
// token occupies 0-based [505, 511] — wholly inside the 512-byte read window
// — with extraPad shifting it right one byte at a time. The padding is
// computed from the fixed prefix, never asserted from an implementation.
func laneCD16BoundaryUA(t *testing.T, extraPad int) string {
	t.Helper()
	const (
		prefix     = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)"
		restHead   = "AppleWebKit/537.36 (KHTML, like Gecko) " // up to the Chrome/ token
		token      = "Chrome/"
		tokenStart = 505 // 0-based index of spec byte 506 (1-based, "the last byte read")
	)
	pad := tokenStart - len(prefix) - len(restHead) + extraPad
	require.True(t, pad >= 1, "D-16 row 14 boundary construction must keep at least one padding byte")
	ua := prefix + strings.Repeat(" ", pad) + restHead + "Chrome/120.0.0.0 Safari/537.36"
	require.Equal(t, tokenStart+extraPad, strings.Index(ua, token),
		"D-16 row 14 construction: Chrome/ must start exactly where the dataset places it")
	return ua
}

// TestBrowserSessions_UserAgentLabels — order 22, dataset D-16.
func TestBrowserSessions_UserAgentLabels(t *testing.T) {
	row14a := laneCD16BoundaryUA(t, 0)
	row14b := laneCD16BoundaryUA(t, 1)
	tenKB := strings.Repeat("A", 10*1024)

	rows := []struct {
		n         int
		ua        string
		sendUA    bool // row 12 sends no header at all
		wantLabel string
		wantKind  string
	}{
		{1, laneCD16Row1UA, true, "Chrome on macOS", "desktop"},
		{2, "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36 Edg/120.0.0.0", true, "Edge on Windows", "desktop"},
		{3, "Mozilla/5.0 (X11; Linux x86_64; rv:121.0) Gecko/20100101 Firefox/121.0", true, "Firefox on Linux", "desktop"},
		{4, "Mozilla/5.0 (iPad; CPU OS 17_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.1 Mobile/15E148 Safari/604.1", true, "Safari on iPadOS", "tablet"},
		{5, "Mozilla/5.0 (iPhone; CPU iPhone OS 17_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/120.0.6099.119 Mobile/15E148 Safari/604.1", true, "Chrome on iOS", "phone"},
		{6, "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Mobile Safari/537.36", true, "Chrome on Android", "phone"},
		{7, "Mozilla/5.0 (Linux; Android 14; SM-X710) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36", true, "Chrome on Android", "tablet"},
		{8, "Mozilla/5.0 (X11; CrOS x86_64 15633.69.0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36", true, "Chrome on ChromeOS", "desktop"},
		{9, "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36 OPR/105.0.0.0", true, "Opera on Windows", "desktop"},
		{10, "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.1 Safari/605.1.15", true, "Safari on macOS", "desktop"},
		{11, "curl/8.4.0", true, "Unknown browser", "unknown"},
		{12, "", false, "Unknown browser", "unknown"},
		{13, "Chrome/120 <script>", true, "Chrome", "unknown"},
		{14, tenKB, true, "Unknown browser", "unknown"},
		{14, row14a, true, "Chrome on macOS", "desktop"}, // 14a
		{14, row14b, true, "Unknown browser", "desktop"}, // 14b
	}

	for _, r := range rows {
		name := fmt.Sprintf("D-16 row %d", r.n)
		if r.n == 14 && (r.ua == row14a || r.ua == row14b) {
			if strings.Index(r.ua, "Chrome/") == 506 {
				name = "D-16 row 14a"
			} else {
				name = "D-16 row 14b"
			}
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			srv := laneCStartGateway(t, home)

			var b *laneCBrowser
			if r.sendUA {
				b = laneCLoginWithUA(t, srv, r.ua)
			} else {
				// Row 12: empty or missing header — send none.
				jar, err := cookiejar.New(nil)
				require.NoError(t, err)
				b = &laneCBrowser{t: t, srv: srv, client: &http.Client{Jar: jar}}
				res := b.doFull(http.MethodPost, "/api/v1/auth/login",
					map[string]any{"username": laneCUsername, "password": laneCPassword}, nil)
				defer res.Body.Close()
				laneCRequireStatus(t, res, http.StatusOK, "row 12: login with no User-Agent must succeed")
				for _, c := range res.Cookies() {
					if c.Name == laneCSessionCookie {
						b.session = c.Value
					}
				}
				require.NotEmpty(t, b.session, "row 12: login must issue the session cookie")
			}

			// The list shows the sign-in with its exact D-16 label and
			// device_kind. The response carries only the BrowserSession
			// properties (no hash, no address, no raw User-Agent).
			rows := laneCListSessions(t, b)
			require.Len(t, rows, 1, "%s: exactly the new sign-in is listed", name)
			row := rows[0]
			label, _ := row["label"].(string)
			kind, _ := row["device_kind"].(string)
			require.Equal(t, r.wantLabel, label, "%s: the list label must be the D-16 label", name)
			require.Equal(t, r.wantKind, kind, "%s: the list device_kind must be the D-16 kind", name)

			// No raw credential material rides the list row.
			require.NotEmpty(t, row, "%s: the row must carry the BrowserSession properties", name)
			for _, banned := range []string{"hash", "address", "user_agent", "userAgent"} {
				_, present := row[banned]
				require.False(t, present, "%s: the list row must not carry %q (BrowserSession properties only)", name, banned)
			}
		})
	}
}
