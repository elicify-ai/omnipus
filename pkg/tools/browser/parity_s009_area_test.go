package browser

// parity_s009_area_test.go — FR-009 "Screenshot of a part" acceptance tests
// (spec §FR-009, scenarios S-009.1 to S-009.3).
//
// Oracles come from the spec's scenario table:
//   S-009.1  /tiles, view 1280 x 720; screenshot area:view → picture of
//            1280 x 720 (times the pixel density); red, no blue
//   S-009.2  screenshot area:element, blue box → 200 x 100, at least 99 %
//            blue
//   S-009.3  screenshot area:element without a locator → refused with M-64
//
// M-64: "area \"element\" needs a selector, text, or role with name."
//
// `area` is a NEW browser_screenshot argument (today's schema takes no
// properties at all); the rows die loudly with BLOCKED naming FR-009 until
// it exists — never a skip. The pixel oracles decode the saved picture the
// way S-030 does: through the tool's own result path, then image.Decode.

import (
	"bytes"
	"encoding/json"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// parityAreaRegistry boots one browser whose tools share ONE agent home (the
// screenshots land there) and returns the registry and the home.
func parityAreaRegistry(t *testing.T) (*tools.ToolRegistry, string) {
	t.Helper()
	ssrf := securityCheckerForParity()
	mgr, err := NewBrowserManager(parityCfg(t), ssrf)
	require.NoError(t, err)
	mgr.key = testKey
	t.Cleanup(mgr.Shutdown)
	home := t.TempDir()
	registry := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(registry, newFixedResolver(mgr), true, home, true))
	return registry, home
}

// parityShotPicture takes a screenshot with the given arguments, decodes the
// saved picture and returns it. The result's JSON is read as the FIRST JSON
// value: after it comes the general tool layer's inline-media line, which is
// not the browser tool's payload (S-009.1/.2).
func parityShotPicture(t *testing.T, registry *tools.ToolRegistry, args map[string]any) image.Image {
	t.Helper()
	res := parityExec(t, registry, "browser_screenshot", args)
	require.NotNil(t, res)
	require.False(t, res.IsError, "the screenshot must succeed; got: %s", res.ForLLM)
	path := findFilePath(decodeFirstJSON(t, res.ForLLM))
	require.NotEmpty(t, path, "the result names the picture's path; got: %s", res.ForLLM)
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "the picture exists at the named path")
	img, format, err := image.Decode(bytes.NewReader(raw))
	require.NoError(t, err, "the picture decodes (got format %q)", format)
	return img
}

// TestParity_S009_1_AreaView_WholeViewRed: area:view on /tiles — a picture
// of the view's size, showing the red box and not the blue one far below
// (spec S-009.1). The spec's row names "view 1280 x 720", so the view is SET
// first through the agent's own navigate (turn-scoped;
// S-009.1: the row never set it).
func TestParity_S009_1_AreaView_WholeViewRed(t *testing.T) {
	registry, _ := parityAreaRegistry(t)
	srv := parityPages(t)

	res := parityExec(t, registry, "browser_navigate",
		map[string]any{"url": srv.MainURL("/tiles"),
			"view": map[string]any{"width": 1280, "height": 720}})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the 1280x720 navigation must succeed; got: %s", res.ForLLM)

	needParam(t, registry, "browser_screenshot", "area", "FR-009/S-009.1")

	// The view's real size, read rather than assumed; the picture must be
	// that size times the pixel density.
	var dims struct {
		Result string `json:"result"`
	}
	sizeRes := parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": "JSON.stringify([window.innerWidth, window.innerHeight, window.devicePixelRatio])"})
	require.False(t, sizeRes.IsError, "reading the view size must succeed; got: %s", sizeRes.ForLLM)
	require.NoError(t, json.Unmarshal([]byte(sizeRes.ForLLM), &dims), "the evaluate result must decode; got: %s", sizeRes.ForLLM)
	var whd []float64
	require.NoError(t, json.Unmarshal([]byte(dims.Result), &whd), "the view dims must decode; got: %s", dims.Result)
	require.Len(t, whd, 3)

	img := parityShotPicture(t, registry, map[string]any{"area": "view"})
	b := img.Bounds()
	require.Equal(t, int(whd[0]*whd[2]), b.Dx(),
		"the picture is the view's width times the pixel density (spec S-009.1)")
	require.Equal(t, int(whd[1]*whd[2]), b.Dy(),
		"the picture is the view's height times the pixel density (spec S-009.1)")

	// Red, no blue: the red box sits at the top of the view; the blue box is
	// 3,000 pixels down and must not be in the picture.
	require.True(t, hasPixelNear(img, 255, 0, 0), "the red box is in the picture")
	require.False(t, hasPixelNear(img, 0, 0, 255), "the blue box is NOT in the picture (spec S-009.1)")
}

// TestParity_S009_2_AreaElement_BlueBoxExactlyItsBox: area:element on the
// blue box — 200 x 100, at least 99 % blue (spec S-009.2).
func TestParity_S009_2_AreaElement_BlueBoxExactlyItsBox(t *testing.T) {
	registry, _ := parityAreaRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/tiles"))

	needParam(t, registry, "browser_screenshot", "area", "FR-009/S-009.2")
	img := parityShotPicture(t, registry, map[string]any{"area": "element", "selector": "#blue"})

	b := img.Bounds()
	require.Equal(t, 200, b.Dx(), "the element picture is the box's 200 px wide (spec S-009.2)")
	require.Equal(t, 100, b.Dy(), "the element picture is the box's 100 px high (spec S-009.2)")

	blue := countPixelsNear(img, 0, 0, 255)
	total := b.Dx() * b.Dy()
	require.GreaterOrEqual(t, blue*100, total*99, "at least 99 % of the picture is blue (spec S-009.2)")
}

// TestParity_S009_3_AreaElementWithoutLocator_M64: area "element" without a
// locator is refused with M-64 (spec S-009.3).
func TestParity_S009_3_AreaElementWithoutLocator_M64(t *testing.T) {
	registry, _ := parityAreaRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/tiles"))

	needParam(t, registry, "browser_screenshot", "area", "FR-009/S-009.3")
	res := parityExec(t, registry, "browser_screenshot",
		map[string]any{"area": "element"})
	wantRefusal(t, res, "browser_screenshot",
		`area "element" needs a selector, text, or role with name`)
}

// --- pixel helpers, shared with the S-009 rows ---

// hasPixelNear reports whether the picture holds a pixel within tolerance of
// r/g/b.
func hasPixelNear(img image.Image, r, g, b uint8) bool {
	return countPixelsNear(img, r, g, b) > 0
}

// countPixelsNear counts pixels within tolerance of r/g/b.
func countPixelsNear(img image.Image, r, g, b uint8) int {
	n := 0
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			if channelNear(uint8(cr>>8), r) && channelNear(uint8(cg>>8), g) && channelNear(uint8(cb>>8), b) {
				n++
			}
		}
	}
	return n
}

// channelNear compares two channel bytes with a small tolerance for JPEG-ish
// noise (browser_screenshot's stored pictures are JPEG — see S-030).
func channelNear(a, want uint8) bool {
	d := int(a) - int(want)
	if d < 0 {
		d = -d
	}
	return d <= 12
}
