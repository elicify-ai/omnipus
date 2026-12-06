// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Signed-in browsers (#1096, #1519 lane C) — browser label and device kind
// (TDD order 23; Dataset D-16).
//
// RED author: qa-lead. Oracle: spec Dataset D-16 — the rules, in order, first
// match wins; only the first 512 bytes of User-Agent are read; the header is
// never stored or logged. Expected labels/kinds below are copied from the
// dataset rows, never from implementation output.

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// d16Rows is Dataset D-16 (rows 1–14b; row 15, the migrated legacy entry, is
// the last subtest here). Relevant tokens only — each UA is the dataset's row.
var d16Rows = []struct {
	name     string
	ua       string
	label    string
	kind     string
	disabled string // set when the row is deferred (reason in the report)
}{
	{
		name:  "row 1 Chrome on macOS (Chrome also carries Safari/)",
		ua:    "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
		label: "Chrome on macOS", kind: "desktop",
	},
	{
		name:  "row 2 Edge on Windows (Edge before Chrome)",
		ua:    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36 Edg/120.0.0.0",
		label: "Edge on Windows", kind: "desktop",
	},
	{
		name:  "row 3 Firefox on Linux",
		ua:    "Mozilla/5.0 (X11; Linux x86_64; rv:121.0) Gecko/20100101 Firefox/121.0",
		label: "Firefox on Linux", kind: "desktop",
	},
	{
		name:  "row 4 Safari on iPadOS",
		ua:    "Mozilla/5.0 (iPad; CPU OS 17_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.1 Mobile/15E148 Safari/604.1",
		label: "Safari on iPadOS", kind: "tablet",
	},
	{
		name:  "row 5 Chrome on iOS (CriOS before Safari)",
		ua:    "Mozilla/5.0 (iPhone; CPU iPhone OS 17_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/120.0 Mobile/15E148 Safari/604.1",
		label: "Chrome on iOS", kind: "phone",
	},
	{
		name:  "row 6 Chrome on Android phone (Android before Linux)",
		ua:    "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Mobile Safari/537.36",
		label: "Chrome on Android", kind: "phone",
	},
	{
		name:  "row 7 Chrome on Android tablet (no Mobile)",
		ua:    "Mozilla/5.0 (Linux; Android 14; SM-X710) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36",
		label: "Chrome on Android", kind: "tablet",
	},
	{
		name:  "row 8 Chrome on ChromeOS",
		ua:    "Mozilla/5.0 (X11; CrOS x86_64 15633.69.0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36",
		label: "Chrome on ChromeOS", kind: "desktop",
	},
	{
		name:  "row 9 Opera on Windows",
		ua:    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36 OPR/105.0",
		label: "Opera on Windows", kind: "desktop",
	},
	{
		name:  "row 10 Safari on macOS",
		ua:    "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.1 Safari/605.1.15",
		label: "Safari on macOS", kind: "desktop",
	},
	{
		name: "row 11 curl", ua: "curl/8.4.0",
		label: "Unknown browser", kind: "unknown",
	},
	{
		name: "row 12 empty User-Agent", ua: "",
		label: "Unknown browser", kind: "unknown",
	},
	{
		name: "row 13 markup in the header", ua: "Chrome/120 <script>",
		label: "Chrome", kind: "unknown",
	},
	{
		name: "row 14 10 KB of A (only 512 bytes read)", ua: strings.Repeat("A", 10240),
		label: "Unknown browser", kind: "unknown",
	},
}

// TestBrowserSessions_UserAgentLabels drives every D-16 row through a real
// sign-in carrying the row's User-Agent and requires the list to show exactly
// the dataset's label and device_kind.
func TestBrowserSessions_UserAgentLabels(t *testing.T) {
	for _, row := range d16Rows {
		t.Run(row.name, func(t *testing.T) {
			f := newBSFixture(t)
			jar := f.login(row.ua)
			list := f.do(http.MethodGet, bsListPath, jar, "", nil, false)
			require.Equalf(t, http.StatusOK, list.Code,
				"the list must answer for the signed-in browser (got %d: %s)", list.Code, list.Body.String())
			body := bsDecodeJSON(t, list)
			sessions, _ := body["sessions"].([]any)
			require.Len(t, sessions, 1, "exactly the one sign-in is listed")
			r, _ := sessions[0].(map[string]any)
			require.Equal(t, row.label, r["label"], "D-16 %s: label", row.name)
			require.Equal(t, row.kind, r["device_kind"], "D-16 %s: device_kind", row.name)
		})
	}

	// Rows 14a/14b: the 512-byte read boundary, built from row 1's header with
	// padding inserted after the platform token so `Chrome/` sits wholly
	// inside (14a) or crosses (14b) the last byte read.
	base := d16Rows[0].ua
	marker := "Chrome/"
	prefix := base[:strings.Index(base, marker)]
	suffix := base[strings.Index(base, marker):]
	platformPart := "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) "
	buildBoundaryUA := func(beforeMarkerLen int) string {
		// total bytes before `Chrome/` = beforeMarkerLen; padding keeps the
		// token order intact so only the read boundary changes.
		pad := beforeMarkerLen - len(prefix)
		require.Greater(t, pad, 0)
		return prefix[:len(platformPart)] + strings.Repeat("x", pad) + prefix[len(platformPart):] + suffix
	}
	t.Run("row 14a token wholly inside the first 512 bytes", func(t *testing.T) {
		// `Chrome/` occupies bytes 506–512 (the last byte read).
		ua := buildBoundaryUA(505)
		f := newBSFixture(t)
		jar := f.login(ua)
		list := f.do(http.MethodGet, bsListPath, jar, "", nil, false)
		body := bsDecodeJSON(t, list)
		sessions, _ := body["sessions"].([]any)
		require.Len(t, sessions, 1)
		r, _ := sessions[0].(map[string]any)
		require.Equal(t, "Chrome on macOS", r["label"], "a token wholly inside the first 512 bytes is recognised")
		require.Equal(t, "desktop", r["device_kind"])
	})
	t.Run("row 14b token cut at the boundary is not recognised", func(t *testing.T) {
		// One more padding byte: `Chrome/` crosses byte 512 and `Safari/` lies
		// beyond it — Unknown browser, but the system is still read.
		ua := buildBoundaryUA(506)
		f := newBSFixture(t)
		jar := f.login(ua)
		list := f.do(http.MethodGet, bsListPath, jar, "", nil, false)
		body := bsDecodeJSON(t, list)
		sessions, _ := body["sessions"].([]any)
		require.Len(t, sessions, 1)
		r, _ := sessions[0].(map[string]any)
		require.Equal(t, "Unknown browser", r["label"],
			"a token cut at the 512-byte boundary is not recognised (D-16 row 14b)")
		require.Equal(t, "desktop", r["device_kind"],
			"the system is still read even when the browser token is cut")
	})

	// D-16 row 15: a migrated legacy entry starts as "Unknown browser" and
	// takes the first request's UA-derived label in memory.
	t.Run("row 15 migrated legacy entry, then a labelled request", func(t *testing.T) {
		legacyToken := bsSessionToken(t)
		f, _ := bsNewLegacyFixture(t, legacyToken, time.Now().Add(-2*time.Hour))
		before := f.do(http.MethodGet, bsListPath, &bsJar{Session: legacyToken}, "", nil, false)
		require.Equalf(t, http.StatusOK, before.Code,
			"the legacy sign-in must be listed (got %d: %s)", before.Code, before.Body.String())
		body := bsDecodeJSON(t, before)
		sessions, _ := body["sessions"].([]any)
		require.Len(t, sessions, 1)
		r, _ := sessions[0].(map[string]any)
		require.Equal(t, "Unknown browser", r["label"],
			"before its first request the migrated entry is Unknown browser (D-16 row 15)")
		require.Equal(t, "unknown", r["device_kind"])

		// The first request carries row 1's header.
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, &bsJar{Session: legacyToken}, "",
			map[string]string{"User-Agent": bsChromeUA}, false), "the legacy browser's first labelled request")

		after := f.do(http.MethodGet, bsListPath, &bsJar{Session: legacyToken}, "", nil, false)
		body2 := bsDecodeJSON(t, after)
		sessions2, _ := body2["sessions"].([]any)
		require.Len(t, sessions2, 1)
		r2, _ := sessions2[0].(map[string]any)
		require.Equal(t, "Chrome on macOS", r2["label"],
			"after the first request the label is the request's UA-derived one (D-16 row 15)")
		require.Equal(t, "desktop", r2["device_kind"])
	})
}

// The raw header is never stored or logged (FR-076): the list response carries
// only the BrowserSession properties, and no response ever contains the raw
// User-Agent text of the sign-in.
func TestBrowserSessions_ListCarriesNoRawUserAgent(t *testing.T) {
	secret := "SomeVerySecretBrowserStringThatMustNeverBeStored-1234567890"
	f := newBSFixture(t)
	jar := f.login("curl/8.4.0 " + secret)
	list := f.do(http.MethodGet, bsListPath, jar, "", nil, false)
	require.Equal(t, http.StatusOK, list.Code)
	require.NotContains(t, list.Body.String(), secret,
		"the raw User-Agent (or any part of it) must never be stored or served (FR-076, T8)")
}
