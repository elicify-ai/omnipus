// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Office render host page headers (#2054, Chief Architect ruling 3 Dec 2026,
// from A1's frame spike). Oracles are the ruling's text, never the handler:
//
//  1. exactly office-render.html carries the strict host policy, never cached;
//  2. Access-Control-Allow-Origin: * on assets/* only, never Allow-Credentials;
//  3. every other SPA response keeps frame-ancestors 'none'.

// officeRenderPolicyFromRuling is the policy text of the ruling, written out
// here on purpose (not read from the constant) so a drift in the constant is
// caught.
const officeRenderPolicyFromRuling = "sandbox allow-scripts; default-src 'none'; script-src 'self'; " +
	"style-src 'self' 'unsafe-inline'; img-src blob: data:; font-src blob: data:; media-src blob: data:; " +
	"connect-src 'none'; frame-src 'none'; worker-src 'none'; object-src 'none'; base-uri 'none'; " +
	"form-action 'none'; frame-ancestors 'self'"

func officeRenderFixtureFS(t *testing.T) fstest.MapFS {
	t.Helper()
	fixture := spaFixtureFS()
	fsys, ok := fixture.(fstest.MapFS)
	if !ok {
		t.Fatalf("spaFixtureFS() returned %T; want fstest.MapFS for the Office render fixture", fixture)
	}
	fsys["office-render.html"] = &fstest.MapFile{Data: []byte("<!doctype html><title>host</title>")}
	fsys["assets/office-render-Ab12.js"] = &fstest.MapFile{Data: []byte("export {}")}
	fsys["assets/index-Cd34.css"] = &fstest.MapFile{Data: []byte("body{}")}
	fsys["sw.js"] = &fstest.MapFile{Data: []byte("// sw")}
	fsys["manifest.json"] = &fstest.MapFile{Data: []byte("{}")}
	fsys["favicon.svg"] = &fstest.MapFile{Data: []byte("<svg/>")}
	return fsys
}

func TestSpaCsp_OfficeRenderHostGetsTheStrictPolicy(t *testing.T) {
	rec := spaResponseFromFS(t, officeRenderFixtureFS(t), "/office-render.html")
	require.Equal(t, 200, rec.Code)
	got := rec.Header().Values(headerContentSecurityPolicy)
	require.Len(t, got, 1, "exactly one policy header: two are intersected, not merged")
	assert.Equal(t, officeRenderPolicyFromRuling, got[0])
	assert.Equal(t, "no-cache, no-store, must-revalidate", rec.Header().Get("Cache-Control"),
		"the host page references hashed bundles and must never be cached")
	assert.Empty(t, rec.Header().Get("Access-Control-Allow-Origin"),
		"the host document itself is not an asset and gets no CORS header")
	assert.Empty(t, rec.Header().Get("Access-Control-Allow-Credentials"))
}

func TestSpaCsp_AssetsAllowAnyOriginWithoutCredentials(t *testing.T) {
	fsys := officeRenderFixtureFS(t)
	for _, target := range []string{"/assets/office-render-Ab12.js", "/assets/index-Cd34.css"} {
		rec := spaResponseFromFS(t, fsys, target)
		require.Equal(t, 200, rec.Code, target)
		assert.Equal(t, "*", rec.Header().Get("Access-Control-Allow-Origin"), target)
		assert.Empty(t, rec.Header().Values("Access-Control-Allow-Credentials"), target)
	}
	for _, target := range []string{
		"/", "/index.html", "/office-render.html", "/sw.js", "/manifest.json", "/favicon.svg",
		"/" + pdfJSWorkerPath, "/library", "/assets/missing-file.js",
	} {
		rec := spaResponseFromFS(t, fsys, target)
		assert.Empty(t, rec.Header().Get("Access-Control-Allow-Origin"),
			"%s is outside assets/ (or not a served asset) and must carry no CORS header", target)
		assert.Empty(t, rec.Header().Values("Access-Control-Allow-Credentials"), target)
	}
}

// TestSpaCsp_FrameAncestorsNoneOnEveryOtherPath pins that the host page's
// frame-ancestors 'self' exception does not spread: every other response the
// SPA handler gives — documents, assets, the PDF.js worker, client routes,
// unknown paths — still forbids framing.
func TestSpaCsp_FrameAncestorsNoneOnEveryOtherPath(t *testing.T) {
	fsys := officeRenderFixtureFS(t)
	targets := []string{
		"/", "/index.html", "/sw.js", "/manifest.json", "/favicon.svg",
		"/assets/office-render-Ab12.js", "/assets/index-Cd34.css", "/" + pdfJSWorkerPath,
		"/library", "/office-render", "/office-render.html/", "/Office-Render.html",
		"/sub/office-render.html", "/office-render.htm",
	}
	for _, target := range targets {
		rec := spaResponseFromFS(t, fsys, target)
		got := rec.Header().Values(headerContentSecurityPolicy)
		require.Len(t, got, 1, target)
		assert.Contains(t, got[0], "frame-ancestors 'none'", target)
		assert.NotContains(t, got[0], "frame-ancestors 'self'", target)
		assert.NotEqual(t, officeRenderPolicyFromRuling, got[0], target)
	}
}

// TestSpaCsp_OfficeRenderHostPathIsTheOneVitePublishes ties the Go constant to
// the build entry in vite.config.ts (as for pdfJSWorkerPath): a rename on one
// side would serve the host page under the SPA policy, whose frame-ancestors
// 'none' blanks the Library frame with nothing naming the cause.
func TestSpaCsp_OfficeRenderHostPathIsTheOneVitePublishes(t *testing.T) {
	assert.Equal(t, "office-render.html", officeRenderHostPath)
	raw, err := os.ReadFile("../../vite.config.ts")
	require.NoError(t, err, "vite.config.ts must be readable — it is this test's oracle")
	re := regexp.MustCompile(`['"\x60]([^'"\x60]*office-render\.html)['"\x60]`)
	m := re.FindSubmatch(raw)
	require.Len(t, m, 2,
		"vite.config.ts names no office-render.html build entry; a missing oracle is not a pass")
	entry := strings.TrimPrefix(strings.TrimPrefix(string(m[1]), "./"), "/")
	assert.Equal(t, officeRenderHostPath, entry,
		"the policy branch must name the host page the build actually emits")
	_, statErr := os.Stat("../../" + officeRenderHostPath)
	assert.NoError(t, statErr, "the host page's Vite entry must exist at the repo root")
}
