// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Package tools_test is the EXTERNAL test package for the stage-2 Office
// Chrome render rows (#2054 lane B, fix pass 2). It must stay external: the
// Office renderer is installed as process-wide state (pkg/preview
// SetOfficeRenderer) by the GATEWAY at boot
// (pkg/gateway/gateway_boot.go::startDocumentPreview — pkg/preview cannot
// reach the browser package itself), so a test inside package tools runs with
// no renderer installed at all and every row degenerates to the no-browser
// answer. From here the test installs the SAME production renderer object the
// gateway installs — browser.NewOfficeRenderer over a handler that serves the
// render host page — and the real launch, CDP, page-protocol and result
// builder code runs end to end. t.Cleanup uninstalls it so the package's
// other tests keep the no-renderer world they assume.
//
// The browser is faked at the process edge only: a compiled CDP-pipe double
// (testdata/fakechrome) seeded at the ADR-052 managed layout, reached through
// the REAL resolver → --version probe → pipe launch path, incl. the scrubbed
// child environment. The double is scripted by a sibling fakechrome.script.json
// (env knobs cannot reach the double: cdppipe launches children from the
// closed allowlist) into speaking the host page's protocol
// (src/office-render/protocol.ts, messages tagged omnipus-office-render; the
// input {source, type: "render", format, bytes}; pages marked
// [data-office-page], Word with data-page-aspect) and answering every real
// Page.captureScreenshot with a decodable PNG. The in-process request
// interception is exercised for real too: the double raises the page request
// as paused, and the renderer must answer it from the host handler
// (Fetch.fulfillRequest in the double's log).
//
// RED history: wave 2 (2fe1d4958) ran this file inside package tools with no
// renderer installed — all subtests got 0 pictures through the no-browser
// answer, and the fake answered every query with the page count. Fix pass 2
// installs the renderer, scripts the protocol, and splits Excel out to its
// honest row (the host page does not draw sheets yet).
//
// Traces to: R2.1 (Chrome branch renders the pictures; Excel half pending the
// host page's Excel viewer — see the xlsx row), R2.2 (the same viewer page —
// the protocol conversation mirrors protocol.ts), R2.3 (pages map to
// pages/slides), R2.4 + Q1 (text via pkg/docextract), R2.6/Q2 + S8 (an honest
// per-call failure, no silent fallback), R2.7 (the page's bytes come only
// through the in-process interception), R2.12 (Office files stop reaching
// models as a converted PDF), R2.13 (input gates unchanged), S-B1 (result
// states the delivered range; complete record), S-B2 (one picture per slide,
// in order), Q4 (MaxLongEdge respected by the renderer's clips), Q5 (Excel
// per-sheet shape — pending row), Q6 (Word page shapes).
package tools_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/docextract"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

// Reasons pinned as literals from the ruling/contract (MediaPreview.yaml,
// direction check Q3), not as Go constants, so these rows compile against the
// contract text.
const (
	reasonBrowserMissing = "browser_missing"
	reasonRendererFailed = "renderer_failed"
)

// --- real OOXML fixtures (mirror the internal-package helpers; one author) —

// makeStage2Docx writes a real (minimal but valid) OOXML word-processing
// package: [Content_Types].xml declares the Word main type and
// word/document.xml carries one paragraph per argument. pkg/docextract and
// officeContentCheck parse it through their ordinary paths.
func makeStage2Docx(t *testing.T, paragraphs ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	ct, err := zw.Create("[Content_Types].xml")
	require.NoError(t, err)
	_, err = ct.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>` +
		`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
		`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>` +
		`</Types>`))
	require.NoError(t, err)
	var doc bytes.Buffer
	doc.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	doc.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, p := range paragraphs {
		doc.WriteString(`<w:p><w:r><w:t>` + p + `</w:t></w:r></w:p>`)
	}
	doc.WriteString(`</w:body></w:document>`)
	f, err := zw.Create("word/document.xml")
	require.NoError(t, err)
	_, err = f.Write(doc.Bytes())
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// makeStage2Pptx writes a real minimal OOXML presentation package: one slide
// per slideTexts element, each carrying DrawingML <a:t> runs.
func makeStage2Pptx(t *testing.T, slideTexts ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	ct, err := zw.Create("[Content_Types].xml")
	require.NoError(t, err)
	_, err = ct.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>` +
		`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
		`<Override PartName="/ppt/presentation.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml"/>` +
		`</Types>`))
	require.NoError(t, err)
	for i, text := range slideTexts {
		name := "ppt/slides/slide" + strconv.Itoa(i+1) + ".xml"
		f, createErr := zw.Create(name)
		require.NoError(t, createErr)
		slide := `<?xml version="1.0" encoding="UTF-8"?>` +
			`<p:sld xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" ` +
			`xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main">` +
			`<p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>` + text + `</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`
		_, writeErr := f.Write([]byte(slide))
		require.NoError(t, writeErr)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// makeStage2Xlsx writes a real minimal OOXML spreadsheet package: a shared
// strings pool plus one worksheet whose cells reference the pool.
func makeStage2Xlsx(t *testing.T, cellTexts ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	ct, err := zw.Create("[Content_Types].xml")
	require.NoError(t, err)
	_, err = ct.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>` +
		`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
		`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` +
		`</Types>`))
	require.NoError(t, err)
	var sst bytes.Buffer
	sst.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	sst.WriteString(`<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" count="` + strconv.Itoa(len(cellTexts)) + `" uniqueCount="` + strconv.Itoa(len(cellTexts)) + `">`)
	for _, text := range cellTexts {
		sst.WriteString(`<si><t>` + text + `</t></si>`)
	}
	sst.WriteString(`</sst>`)
	f, err := zw.Create("xl/sharedStrings.xml")
	require.NoError(t, err)
	_, err = f.Write(sst.Bytes())
	require.NoError(t, err)
	var sheet bytes.Buffer
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	sheet.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1">`)
	for i := range cellTexts {
		sheet.WriteString(`<c r="` + columnLetter(i+1) + `1" t="s"><v>` + strconv.Itoa(i) + `</v></c>`)
	}
	sheet.WriteString(`</row></sheetData></worksheet>`)
	sheetFile, err := zw.Create("xl/worksheets/sheet1.xml")
	require.NoError(t, err)
	_, err = sheetFile.Write(sheet.Bytes())
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func columnLetter(n int) string {
	name := ""
	for n > 0 {
		name = string(rune('A'+(n-1)%26)) + name
		n = (n - 1) / 26
	}
	return name
}

// --- test service, renderer install, browser double -------------------------

// newStage2TestService builds a real preview.Service over a home the test
// controls, so browser doubles can be seeded at the ADR-052 managed layout
// under the SAME home the service classifies (<home>/browser/chromium).
// Nothing is registered: the machine has no LibreOffice and no PDF renderer.
func newStage2TestService(t *testing.T, home string) *preview.Service {
	t.Helper()
	self, err := os.Executable()
	require.NoError(t, err)
	resolver := &component.Resolver{Home: home, Executable: self}
	svc, err := preview.New(preview.Config{Home: home, Self: self, Resolver: resolver})
	require.NoError(t, err)
	return svc
}

// managedChromePath returns the managed-layout executable path the browser
// package resolves on Linux (installer.go::findInstalledBuild scanning
// <installRoot>/<version>/chrome-linux64/chrome; InstallRootForProfileDir
// over DefaultConfig's <home>/browser/profiles/default profile).
func managedChromePath(home string) string {
	return filepath.Join(home, "browser", "chromium", "131.0.6778.108", "chrome-linux64", "chrome")
}

// managedLayoutIsRuntimeTier says whether the managed-download layout is a
// place the runtime looks for Chrome on this machine. Chrome-for-testing
// ships a Linux build for amd64 only, so on linux/arm64 the runtime never
// scans the managed layout (browser installer.go::cftPlatform refuses that
// platform). Written here as a fixed platform fact, independent of the
// product, so a product break of managed discovery on amd64 still fails.
func managedLayoutIsRuntimeTier() bool {
	return runtime.GOOS == "linux" && runtime.GOARCH == "amd64"
}

// chromeDoublePath is where a test plants its Chrome double: the managed
// layout where that is a runtime tier, otherwise the operator's documented
// tools.browser.exec_path (installOfficeRenderer configures it to this same
// path). Both are real resolution tiers; the render pipeline after
// resolution is the same.
func chromeDoublePath(home string) string {
	if managedLayoutIsRuntimeTier() {
		return managedChromePath(home)
	}
	return filepath.Join(home, "configured-chrome", "chrome")
}

// renderContext carries a transcript session id like the turn engine's, so
// the stored thumbnails take the session uploads path (testContext's shape in
// the internal package).
func renderContext(t *testing.T) context.Context {
	t.Helper()
	return tools.WithTranscriptSessionID(context.Background(), "session-office-render")
}

// installOfficeRenderer does what the gateway does at boot
// (gateway_boot.go::startDocumentPreview): install the real browser renderer
// over a handler that serves the render host page. The handler here is a
// minimal file server carrying office-render.html — the same file name the
// embedded SPA build ships (gateway embed.go::officeRenderHostPath); the
// gateway's full SPA handler with its per-path policies is covered by the
// gateway's own embed tests. The install is process-global: uninstalled at
// cleanup so the package's no-renderer rows keep the world they assume.
// Where the managed layout is not a runtime tier, the renderer's config
// carries tools.browser.exec_path = chromeDoublePath(home).
func installOfficeRenderer(t *testing.T, home string) {
	t.Helper()
	host := http.FileServer(http.FS(fstest.MapFS{
		"office-render.html": &fstest.MapFile{Data: []byte("<!doctype html><html><body>office render host page</body></html>")},
	}))
	var cfg *config.Config
	if !managedLayoutIsRuntimeTier() {
		cfg = &config.Config{}
		cfg.Tools.Browser.ExecPath = chromeDoublePath(home)
	}
	preview.SetOfficeRenderer(browser.NewOfficeRenderer(
		func() (browser.BrowserConfig, error) { return browser.OfficeRenderBrowserConfig(cfg) },
		host,
	))
	t.Cleanup(func() { preview.SetOfficeRenderer(nil) })
}

// fakeChromeScript is the double's behaviour file. The real launch path
// scrubs the child environment (cdppipe allocator.go: sandbox.ScrubGatewayEnv
// plus the HOME/XDG overrides), so the test scripts the double through this
// sibling file instead of env vars.
type fakeChromeScript struct {
	Log      string `json:"log"`
	HostPage bool   `json:"hostPage"`
	Format   string `json:"format"`
	Pages    int    `json:"pages"`
	// PageFails makes the simulated host page report "failed" for the
	// render input (the double's scripted outcome; see its package doc).
	PageFails bool `json:"pageFails"`
	// Sheets: the per-page sheet facts the double reports for xlsx (see the
	// double's scriptSheet).
	Sheets []fakeChromeSheet `json:"sheets,omitempty"`
}

// fakeChromeSheet mirrors the double's scriptSheet.
type fakeChromeSheet struct {
	Name      string `json:"name"`
	RowsShown int    `json:"rowsShown"`
	ColsShown int    `json:"colsShown"`
	RowsTotal int    `json:"rowsTotal"`
	ColsTotal int    `json:"colsTotal"`
}

// buildFakeChrome compiles the CDP pipe test double on demand
// (pkg/mcp's stub_mcp_server shape: go build -o <tmp> <testdata dir>).
func buildFakeChrome(t *testing.T) string {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("buildFakeChrome: getwd: %v", err)
	}
	srcDir := filepath.Join(cwd, "testdata", "fakechrome")
	if _, err := os.Stat(filepath.Join(srcDir, "main.go")); err != nil {
		t.Fatalf("BLOCKED: fakechrome source missing at %s — required by the stage-2 render tests (testdata/fakechrome/main.go): %v", srcDir, err)
	}
	binPath := filepath.Join(t.TempDir(), "fakechrome")
	cmd := exec.Command("go", "build", "-o", binPath, srcDir)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, buildErr := cmd.CombinedOutput()
	if buildErr != nil {
		t.Fatalf("buildFakeChrome: go build failed:\n%s\nerr: %v", out, buildErr)
	}
	return binPath
}

// installFakeChromeDouble places the compiled double at the ADR-052 managed
// layout under the service home — exactly where a real managed Chromium
// lives — with its script file beside it, and returns the CDP log path. On
// Linux where the managed layout is no runtime tier (arm64) it goes to the
// configured exec path instead (chromeDoublePath). A non-Linux pod has no managed-layout double shape to stand in (posix paths,
// chrome-linux64 layout), so the caller says so rather than pretending.
func installFakeChromeDouble(t *testing.T, home, bin, format string, pages int) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("linux managed-layout browser double (chrome-linux64 layout)")
	}
	target := chromeDoublePath(home)
	require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
	data, err := os.ReadFile(bin)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(target, data, 0o755), "the double installs at the managed layout (or the configured exec path where the managed layout is no runtime tier)")
	cdpLog := filepath.Join(t.TempDir(), "fake-cdp.log")
	script, err := json.Marshal(fakeChromeScript{Log: cdpLog, HostPage: true, Format: format, Pages: pages})
	require.NoError(t, err)
	// The double reads fakechrome.script.json from its own folder (see its
	// loadScript) — the exact sibling name, not a suffixed executable name.
	scriptPath := filepath.Join(filepath.Dir(target), "fakechrome.script.json")
	require.NoError(t, os.WriteFile(scriptPath, script, 0o600),
		"the double's script file sits beside the executable (the launch env is scrubbed)")
	return cdpLog
}

// requireRealCDPConversation proves the pictures went through the browser
// conversation: the CDP log must show the page request answered by the
// in-process interception (R2.7) and the real screenshot exchange (R2.1) —
// a hidden non-browser path never produces either line.
func requireRealCDPConversation(t *testing.T, cdpLog string) {
	t.Helper()
	logData, readErr := os.ReadFile(cdpLog)
	require.NoError(t, readErr, "the double's CDP log must be written (the script file must reach the double)")
	require.Contains(t, string(logData), "Fetch.fulfillRequest",
		"the host page's request must be answered by the in-process interception, not a network path (R2.7)")
	require.Contains(t, string(logData), "Page.captureScreenshot",
		"the pictures must come from the browser conversation, not a hidden path")
}

// --- the positive Chrome path (R2.1, S-B1, S-B2, Q1, R2.12, R2.8) -----------

func TestPreviewDocument_OfficeWithChrome_RendersPicturesPerPageNotPDF(t *testing.T) {
	for _, tc := range []struct {
		name         string
		ext          string
		doubleFormat string
		fixture      func(t *testing.T) []byte
		doublePages  int
		wantPictures int // Q5/Q6 shape: pages (Word), slides (PowerPoint)
		seedText     string
	}{
		{
			name:         "docx one picture per viewer page (R2.1, S-B1)",
			ext:          ".docx",
			doubleFormat: "docx",
			fixture:      func(t *testing.T) []byte { return makeStage2Docx(t, "Alpha report", "Beta section", "Gamma total") },
			doublePages:  1,
			wantPictures: 1,
			seedText:     "Alpha report",
		},
		{
			name:         "pptx one picture per slide in order (S-B2)",
			ext:          ".pptx",
			doubleFormat: "pptx",
			fixture:      func(t *testing.T) []byte { return makeStage2Pptx(t, "Slide one title", "Slide two title") },
			doublePages:  2,
			wantPictures: 2,
			seedText:     "Slide one title",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("OMNIPUS_HOME", home)
			installOfficeRenderer(t, home)
			bin := buildFakeChrome(t)
			cdpLog := installFakeChromeDouble(t, home, bin, tc.doubleFormat, tc.doublePages)

			svc := newStage2TestService(t, home)
			store := media.NewFileMediaStoreWithCleanup(media.MediaCleanerConfig{
				Enabled: true, MaxAge: time.Nanosecond, Interval: time.Hour,
			})
			t.Cleanup(store.Stop)
			ws := t.TempDir()
			tool := tools.NewPreviewDocumentTool(ws, true, tools.WithPreviewService(svc))
			tool.SetMediaStore(store)

			docBytes := tc.fixture(t)

			// Fixture instrument check (rule 6): the fixture must be a real
			// OOXML package the spec-named extractor genuinely reads, so a
			// failure below is the branch contract, never a broken fixture.
			// This same extraction is also the Q1 oracle asserted below.
			wantText, wantOK, wantReason := docextract.ExtractBytes(docBytes, "", "fixture"+tc.ext)
			require.True(t, wantOK, "fixture must extract through pkg/docextract: %s", wantReason)
			require.Contains(t, wantText, tc.seedText, "fixture must carry its text through the extractor")

			path := filepath.Join(ws, "fixture"+tc.ext)
			require.NoError(t, os.WriteFile(path, docBytes, 0o600))

			got := tool.Execute(renderContext(t), map[string]any{"file": path})
			// Triage aid: on any failure below, print the double's whole CDP
			// conversation, so a hung protocol step is visible from the log
			// alone (the double's own log file dies with the runner's /tmp).
			t.Cleanup(func() {
				if t.Failed() {
					if b, err := os.ReadFile(cdpLog); err == nil {
						t.Logf("fakechrome CDP conversation:\n%s", b)
					} else {
						t.Logf("fakechrome CDP log unreadable: %v", err)
					}
				}
			})
			require.False(t, got.IsError, "a machine WITH the browser renders page pictures; got: %s", got.ForLLM)
			require.NotNil(t, got.DocumentPreview)
			doc := got.DocumentPreview

			// R2.12: an Office file never reaches the model as a PDF — the
			// positive path included.
			require.Empty(t, doc.PDF, "Office input stops being delivered as a converted PDF on the Chrome path too (R2.12)")

			// R2.1/S-B2: one picture per page/slide, in document order, each
			// a real decodable PNG (the double answers every capture with a
			// real PNG, so a non-PNG here means a hidden byte path).
			require.Len(t, doc.Pages, tc.wantPictures, "one picture per page/slide (R2.1, S-B2, Q5/Q6 shape)")
			for i, p := range doc.Pages {
				require.Equal(t, i+1, p.Number, "pictures stay in page/slide order (S-B2)")
				require.NotEmpty(t, p.PNG, "page %d carries image bytes", i+1)
				_, decErr := png.Decode(bytes.NewReader(p.PNG))
				require.NoError(t, decErr, "page %d image is a real PNG", i+1)
			}

			// The display record (contract MediaPreview, spec §5.2):
			// complete = every page in first_page..last_page stored.
			require.Equal(t, "complete", doc.Record.Outcome, "every requested page stored")
			require.Nil(t, doc.Record.UnavailableReason, "no reason on a complete record")
			require.Equal(t, 1, doc.Record.FirstPage)
			require.Equal(t, tc.wantPictures, doc.Record.LastPage)
			require.Equal(t, tc.wantPictures, doc.Record.PageCount)
			require.Len(t, doc.Thumbnails, tc.wantPictures, "the person gets the stored display group (R2.8)")
			for i, thumb := range doc.Thumbnails {
				require.Equal(t, i+1, thumb.PageNumber, "thumbnails stay in page order")
			}

			// S-B1: the result states the delivered range — today's shared
			// builder line (preview_document_result.go buildResult), which
			// stage 2 reuses for the display group.
			require.Contains(t, got.ForLLM, fmt.Sprintf("thumbnails stored: %d of %d", tc.wantPictures, tc.wantPictures))

			// Ruling Q1: the text form is exactly the pure-Go extractor's —
			// officeTextForm returns docextract's text verbatim when nothing
			// truncated it.
			require.Equal(t, wantText, doc.Text, "the text form is pkg/docextract's, byte for byte (ruling Q1)")

			// R2.7 + R2.1: the pictures demonstrably went through the browser
			// conversation over the in-process interception.
			requireRealCDPConversation(t, cdpLog)
		})
	}
}

// --- Excel when the host page reports it failed (R2.6, S8, Q2) --------------
//
// Renamed from ..._RendererFailedWhileHostPageCannotDrawSheets: the row no
// longer checks a format refusal but the page's "failed" report.
//
// The render host page now accepts Excel (protocol.ts OfficeRenderFormat
// includes "xlsx"; browser.officeRenderPageFormats since ef3791129), so the
// old format-gate refusal this row pinned no longer exists. What stays true
// is the failure path it guarded: when the page is handed the workbook and
// reports it could not draw it, the call answers honestly per call (ruling
// Q2: no silent fallback) with the renderer_failed reason — never
// browser_missing (a renderer IS installed and the browser started) — and
// the real reason reaches the model. The page never sends text from the
// file, so the reason is the renderer's one sentence for a "failed" report.
//
// A Chrome double is seeded at the managed layout (scripted to report
// "failed"), so no real Chromium is resolved or downloaded. Its CDP log
// proves the workbook was handed to the page as xlsx, i.e. the failure came
// from the page's report and not from an earlier gate or the resolver.

func TestPreviewDocument_OfficeXlsx_RendererFailedWhenHostPageReportsFailed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	installOfficeRenderer(t, home)
	bin := buildFakeChrome(t)
	cdpLog := installFakeChromeDouble(t, home, bin, "xlsx", 1)
	// Re-script the double: the page reports "failed" for the render input.
	failScript, err := json.Marshal(fakeChromeScript{Log: cdpLog, HostPage: true, Format: "xlsx", Pages: 1, PageFails: true})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(chromeDoublePath(home)), "fakechrome.script.json"), failScript, 0o600))
	svc := newStage2TestService(t, home)
	ws := t.TempDir()
	data := makeStage2Xlsx(t, "Revenue", "Total")
	path := filepath.Join(ws, "book.xlsx")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	tool := tools.NewPreviewDocumentTool(ws, true, tools.WithPreviewService(svc))

	// Fixture instrument check (rule 6): the extractor must read the fixture,
	// so the text oracle below is the extractor's, not an accident.
	wantText, wantOK, wantReason := docextract.ExtractBytes(data, "", "book.xlsx")
	require.True(t, wantOK, "fixture must extract through pkg/docextract: %s", wantReason)
	require.Contains(t, wantText, "Revenue", "fixture must carry its text through the extractor")

	got := tool.Execute(renderContext(t), map[string]any{"file": path})
	t.Cleanup(func() {
		if t.Failed() {
			if b, readErr := os.ReadFile(cdpLog); readErr == nil {
				t.Logf("fakechrome CDP conversation:\n%s", b)
			} else {
				t.Logf("fakechrome CDP log unreadable: %v", readErr)
			}
		}
	})
	require.False(t, got.IsError, "a workbook the page could not draw is an honest unavailable answer, not a tool refusal; got: %s", got.ForLLM)
	require.NotNil(t, got.DocumentPreview)
	doc := got.DocumentPreview

	// R2.6/Q2/S8: honest per-call failure with its real reason.
	require.Equal(t, "unavailable", doc.Record.Outcome)
	require.NotNil(t, doc.Record.UnavailableReason, "the record names why there are no pictures")
	require.NotEqual(t, reasonBrowserMissing, *doc.Record.UnavailableReason,
		"browser_missing is the no-renderer answer; this row runs WITH the renderer installed")
	require.Equal(t, reasonRendererFailed, *doc.Record.UnavailableReason,
		"the page's failed report is renderer_failed")
	require.Contains(t, got.ForLLM, "page images unavailable: ",
		"R2.5's unavailable line shape keeps naming the situation")
	require.Contains(t, got.ForLLM, "the render page could not draw the file",
		"the real reason reaches the model (honest failure, Q2)")

	// The failure came from the page's report on the handed-over workbook:
	// the double was asked to draw xlsx, and no picture was taken.
	logData, readErr := os.ReadFile(cdpLog)
	require.NoError(t, readErr, "the double's CDP log must be written (the double must have been launched)")
	require.Contains(t, string(logData), "Fetch.fulfillRequest",
		"the host page's request is answered by the in-process interception (R2.7)")
	require.Contains(t, string(logData), "eval:render-input format=xlsx -> failed",
		"the workbook reached the page as xlsx and the page reported failed")
	require.NotContains(t, string(logData), "Page.captureScreenshot",
		"no picture is taken after the page reported failed")
	require.Contains(t, got.ForLLM, "pages: not counted",
		"no page count is claimed without pictures")

	// Ruling Q1 survives a failed render: the text is still delivered.
	require.Equal(t, wantText, doc.Text)
	require.Empty(t, doc.PDF, "no converted PDF is produced for Office input on any stage-2 path (R2.12)")
	require.Empty(t, doc.Thumbnails)
	require.Empty(t, doc.Pages)
}

// --- a Chrome that cannot start (R2.6, S8, Q2; T2.8 shape) ------------------
//
// Moved here from the internal-package branch file in fix pass 2: the row
// only means anything once the renderer IS installed — the reason pin below
// is what makes it fail if the renderer goes missing (the wave-2 defect: the
// same missing-renderer browser_missing answer satisfied every assertion).

func TestPreviewDocument_OfficeChromeCrash_LaunchFailureIsHonestRendererFailed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	installOfficeRenderer(t, home)

	// A double that survives the resolver's --version probe (so resolution
	// succeeds and the branch proceeds to a real launch) and then dies before
	// speaking CDP. If it failed the probe too, the answer would be
	// browser_missing — the missing-renderer cause this row must stay
	// distinct from.
	target := chromeDoublePath(home)
	require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
	crashDouble := "#!/bin/sh\n" +
		"if [ \"$1\" = \"--version\" ]; then echo \"FakeChrome/131.0.6778.108\"; exit 0; fi\n" +
		"exit 1\n"
	require.NoError(t, os.WriteFile(target, []byte(crashDouble), 0o755))

	svc := newStage2TestService(t, home)
	ws := t.TempDir()
	data := makeStage2Docx(t, "Crash report paragraph")
	path := filepath.Join(ws, "crash.docx")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	tool := tools.NewPreviewDocumentTool(ws, true, tools.WithPreviewService(svc))

	// Fixture instrument check (rule 6).
	wantText, wantOK, wantReason := docextract.ExtractBytes(data, "", "crash.docx")
	require.True(t, wantOK, "fixture instrument check: %s", wantReason)

	got := tool.Execute(context.Background(), map[string]any{"file": path})
	require.False(t, got.IsError, "a Chrome launch failure is an honest unavailable answer, not a tool refusal; got: %s", got.ForLLM)
	require.NotNil(t, got.DocumentPreview)
	doc := got.DocumentPreview
	require.Equal(t, "unavailable", doc.Record.Outcome)
	require.NotNil(t, doc.Record.UnavailableReason, "a failed Chrome render still names its reason")
	require.NotEqual(t, reasonBrowserMissing, *doc.Record.UnavailableReason,
		"browser_missing is the no-renderer answer; this row runs WITH the renderer installed")
	require.Equal(t, reasonRendererFailed, *doc.Record.UnavailableReason,
		"the renderer was engaged and its launch failed — renderer_failed; browser_missing here means "+
			"the Office renderer is not installed (the wave-2 defect this row now catches)")
	require.Regexp(t, `(?m)^page images unavailable: .+$`, got.ForLLM)
	require.Contains(t, got.ForLLM, "did not start",
		"the real launch failure reaches the model (R2.6: reported with its reason)")
	// Ruling Q1 survives a failed render: the text is still delivered.
	require.Equal(t, wantText, doc.Text)
	require.Empty(t, doc.PDF, "no converted PDF is produced for Office input on any stage-2 path (R2.12)")
	require.Empty(t, doc.Thumbnails)
	require.Empty(t, doc.Pages)
}

// --- Excel picture for an agent, request to capture (pta3-agentpic) ----------
//
// pta-r3-707d74838.md asked for request-to-capture coverage of the agent's
// Excel picture once the Go allow-list accepts xlsx (it does at this head:
// preview_document.go case ".pdf", ".docx", ".xlsx", ".pptx";
// browser.officeRenderPageFormats has "xlsx"). Only the failure row existed.
// This row runs preview_document on a real .xlsx through the real renderer
// and the Chrome double, scripted with the sheet facts the host page writes
// (two sheets), and checks end to end: a real cell's text reaches the agent
// (pkg/docextract's text form), each sheet picture is a real PNG in order,
// each picture's line names its sheet and the rows/columns shown, and the
// display record is complete.
func TestPreviewDocument_OfficeXlsx_AgentPictureCarriesCellSheetAndPageMetadata(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	installOfficeRenderer(t, home)
	bin := buildFakeChrome(t)
	cdpLog := installFakeChromeDouble(t, home, bin, "xlsx", 2)
	// Re-script the double with the two sheets' facts (same file the
	// installer wrote; the double reads it at start).
	script, err := json.Marshal(fakeChromeScript{
		Log: cdpLog, HostPage: true, Format: "xlsx", Pages: 2,
		Sheets: []fakeChromeSheet{
			{Name: "Revenue Q4", RowsShown: 1, ColsShown: 2, RowsTotal: 1, ColsTotal: 2},
			{Name: "Notes", RowsShown: 40, ColsShown: 12, RowsTotal: 900, ColsTotal: 30},
		},
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(chromeDoublePath(home)), "fakechrome.script.json"), script, 0o600))

	svc := newStage2TestService(t, home)
	store := media.NewFileMediaStoreWithCleanup(media.MediaCleanerConfig{Enabled: true, MaxAge: time.Nanosecond, Interval: time.Hour})
	t.Cleanup(store.Stop)
	ws := t.TempDir()
	tool := tools.NewPreviewDocumentTool(ws, true, tools.WithPreviewService(svc))
	tool.SetMediaStore(store)

	data := makeStage2Xlsx(t, "Revenue", "Total")
	wantText, wantOK, wantReason := docextract.ExtractBytes(data, "", "book.xlsx")
	require.True(t, wantOK, "fixture must extract through pkg/docextract: %s", wantReason)
	require.Contains(t, wantText, "Revenue", "instrument: the fixture's real cell A1 is in the extractor's text")
	path := filepath.Join(ws, "book.xlsx")
	require.NoError(t, os.WriteFile(path, data, 0o600))

	got := tool.Execute(renderContext(t), map[string]any{"file": path})
	t.Cleanup(func() {
		if t.Failed() {
			if b, rerr := os.ReadFile(cdpLog); rerr == nil {
				t.Logf("fakechrome CDP conversation:\n%s", b)
			}
		}
	})
	require.False(t, got.IsError, "an agent xlsx preview renders sheet pictures; got: %s", got.ForLLM)
	require.NotNil(t, got.DocumentPreview)
	doc := got.DocumentPreview
	require.Empty(t, doc.PDF, "an Excel file never reaches the model as a PDF")

	// A real cell: the agent's text form is the extractor's, byte for byte,
	// and carries the workbook's cell text.
	require.Equal(t, wantText, doc.Text, "the text form is pkg/docextract's (ruling Q1)")
	require.Contains(t, doc.Text, "Revenue")
	require.Contains(t, doc.Text, "Total")

	// Page metadata: one real PNG per sheet, in order, and a complete record.
	require.Len(t, doc.Pages, 2, "one picture per sheet")
	for i, p := range doc.Pages {
		require.Equal(t, i+1, p.Number, "sheet pictures stay in sheet order")
		_, decErr := png.Decode(bytes.NewReader(p.PNG))
		require.NoError(t, decErr, "sheet picture %d is a real PNG", i+1)
	}
	require.Equal(t, "complete", doc.Record.Outcome)
	require.Equal(t, 1, doc.Record.FirstPage)
	require.Equal(t, 2, doc.Record.LastPage)
	require.Equal(t, 2, doc.Record.PageCount)
	require.Contains(t, got.ForLLM, "thumbnails stored: 2 of 2")

	// Sheet identity: each picture's line names its sheet and what it shows
	// (ruling Q5 line, browser.excelSheetNote).
	require.Contains(t, got.ForLLM, "sheet 1 (Revenue Q4): first 1 rows and 2 columns shown; read_file has all cells")
	require.Contains(t, got.ForLLM, "sheet 2 (Notes): first 40 rows and 12 columns shown; read_file has all cells")

	// The workbook reached the page as xlsx and the page reported rendered.
	logData, err := os.ReadFile(cdpLog)
	require.NoError(t, err)
	require.Contains(t, string(logData), "eval:render-input format=xlsx -> rendered")
	requireRealCDPConversation(t, cdpLog)
}
