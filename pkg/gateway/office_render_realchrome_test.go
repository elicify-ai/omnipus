//go:build realchrome

package gateway

// Real-Chrome picture check for Office files (#2054 stage 2 gate, Windows
// picture check W1 to W8). Runs only with -tags realchrome, so ordinary CI and
// `go test` never build it; the manual workflow
// .github/workflows/office-windows-picture-check.yml is its one caller.
//
// It goes through the real browser.OfficeRenderer.RenderOffice, and the host
// page is served by the gateway's own SPA handler (newSPAHandlerFor), so the
// page carries the real officeRenderContentSecurityPolicy: a page that policy
// would block fails here too. No second render path, no copied policy. It never
// skips: a missing browser or SPA build is a failure, like any red test.
//
// Inputs (environment):
//
//	OMNIPUS_WINCHECK_SPA_DIR  folder holding the built SPA (office-render.html); default ../../dist/spa
//	OMNIPUS_WINCHECK_CHROME   Chrome executable; empty = the renderer's own resolver (the built-in Chrome)
//	OMNIPUS_WINCHECK_OUT      folder for the page pictures and report.txt; default a temp folder

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

var winCheckXlsxDir = filepath.Join("..", "..", "src", "components", "library", "preview", "testdata")

func winCheckRenderer(t *testing.T) *browser.OfficeRenderer {
	t.Helper()
	spa := os.Getenv("OMNIPUS_WINCHECK_SPA_DIR")
	if spa == "" {
		spa = filepath.Join("..", "..", "dist", "spa")
	}
	_, err := os.Stat(filepath.Join(spa, officeRenderHostPath))
	require.NoError(t, err, "the built SPA must hold %s (run the SPA build first)", officeRenderHostPath)
	chrome := os.Getenv("OMNIPUS_WINCHECK_CHROME")
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	cfg := func() (browser.BrowserConfig, error) {
		bc, e := browser.DefaultConfig()
		if e != nil {
			return bc, e
		}
		if chrome != "" {
			bc.ExecPath = chrome
			bc.TrustPathChrome = true
		}
		return bc, nil
	}
	return browser.NewOfficeRenderer(cfg, newSPAHandlerFor(os.DirFS(spa), nil))
}

func winCheckOut(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("OMNIPUS_WINCHECK_OUT")
	if dir == "" {
		dir = t.TempDir()
	}
	require.NoError(t, os.MkdirAll(dir, 0o755))
	return dir
}

func winCheckLog(t *testing.T, dir, line string) {
	t.Helper()
	t.Log(line)
	f, err := os.OpenFile(filepath.Join(dir, "report.txt"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	require.NoError(t, err)
	defer f.Close()
	_, err = fmt.Fprintln(f, line)
	require.NoError(t, err)
}

// winCheckColours counts the distinct colours in a picture; a blank page has
// one, a page with readable text has many (anti-aliasing alone gives dozens).
func winCheckColours(t *testing.T, data []byte) int {
	t.Helper()
	im, err := png.Decode(bytes.NewReader(data))
	require.NoError(t, err, "a page picture must be a valid PNG")
	seen := map[[4]uint32]struct{}{}
	b := im.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += 2 {
		for x := b.Min.X; x < b.Max.X; x += 2 {
			r, g, bl, a := im.At(x, y).RGBA()
			seen[[4]uint32{r, g, bl, a}] = struct{}{}
		}
	}
	return len(seen)
}

func winCheckCall(t *testing.T, r *browser.OfficeRenderer, name, path string, limit time.Duration) (*preview.OfficeRenderResult, error) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	return r.RenderOffice(ctx, preview.OfficeRenderRequest{
		Name: name, Ext: strings.ToLower(filepath.Ext(name)), Data: data, MaxLongEdge: 2000,
		Select: func(n int) (int, int, error) { return 1, n, nil },
	})
}

// winCheckRender renders a file that must succeed and saves its pictures.
func winCheckRender(t *testing.T, r *browser.OfficeRenderer, out, name, path string) *preview.OfficeRenderResult {
	t.Helper()
	res, err := winCheckCall(t, r, name, path, 4*time.Minute)
	require.NoError(t, err, "%s must render", name)
	require.NotNil(t, res)
	for i, p := range res.Pages {
		pic := filepath.Join(out, fmt.Sprintf("%s-page%02d.png", name, i+1))
		require.NoError(t, os.WriteFile(pic, p.PNG, 0o644))
	}
	return res
}

func winCheckMustFail(t *testing.T, r *browser.OfficeRenderer, out, name, path string) {
	t.Helper()
	res, err := winCheckCall(t, r, name, path, 2*time.Minute)
	require.Error(t, err, "%s must fail with a message, never produce pictures", name)
	require.Nil(t, res)
	require.NotEmpty(t, err.Error(), "the failure must carry a plain message")
	// The failure must come from the file, not from a browser that never started
	// (a first Windows run passed this check only because Chrome did not start).
	require.NotContains(t, err.Error(), "the browser did not start", "%s: Chrome must start; only the file may be refused", name)
	require.NotContains(t, err.Error(), "the render page did not open", "%s: the host page must open; only the file may be refused", name)
	winCheckLog(t, out, fmt.Sprintf("W6 %s: failed as required: %v", name, err))
}

// W1 to W4: Chrome starts headless, the render host draws a deck under the
// real page policy, pictures are not blank, and the three fonts (Calibri,
// Arial, one Windows lacks) all draw.
func TestWinCheck_DeckPicturesAndFonts(t *testing.T) {
	r := winCheckRenderer(t)
	out := winCheckOut(t)
	winCheckLog(t, out, fmt.Sprintf("host: %s/%s, chrome=%q", runtime.GOOS, runtime.GOARCH, os.Getenv("OMNIPUS_WINCHECK_CHROME")))
	res := winCheckRender(t, r, out, "deck-synthetic.pptx", filepath.Join("testdata", "windowscheck", "deck-synthetic.pptx"))
	require.Equal(t, 3, res.PageCount, "W3: three slides, three pictures")
	require.Len(t, res.Pages, 3)
	for i, p := range res.Pages {
		n := winCheckColours(t, p.PNG)
		winCheckLog(t, out, fmt.Sprintf("W3/W4 slide %d: %dx%d, %d distinct colours", i+1, p.Width, p.Height, n))
		require.Greater(t, n, 8, "W3/W4: slide %d looks blank", i+1)
	}
}

// W2/W5: the Word viewer and the Excel viewer of the host page each draw a file.
func TestWinCheck_WordAndExcelDraw(t *testing.T) {
	r := winCheckRenderer(t)
	out := winCheckOut(t)
	doc := winCheckRender(t, r, out, "report-synthetic.docx", filepath.Join("testdata", "windowscheck", "report-synthetic.docx"))
	require.NotEmpty(t, doc.Pages)
	require.Greater(t, winCheckColours(t, doc.Pages[0].PNG), 8, "W2: Word page looks blank")
	xl := winCheckRender(t, r, out, "charts.xlsx", filepath.Join(winCheckXlsxDir, "charts.xlsx"))
	require.NotEmpty(t, xl.Pages)
	require.Greater(t, winCheckColours(t, xl.Pages[0].PNG), 8, "W5: Excel sheet picture looks blank")
	winCheckLog(t, out, fmt.Sprintf("W2/W5: docx %d page(s), xlsx %d sheet(s)", len(doc.Pages), len(xl.Pages)))
}

// W6: damaged files fail with a plain message, never a blank or invented picture.
func TestWinCheck_DamagedFilesFailClearly(t *testing.T) {
	r := winCheckRenderer(t)
	out := winCheckOut(t)
	winCheckMustFail(t, r, out, "broken.pptx", filepath.Join("testdata", "windowscheck", "broken.pptx"))
	winCheckMustFail(t, r, out, "not-a-zip.xlsx", filepath.Join(winCheckXlsxDir, "not-a-zip.xlsx"))
}
