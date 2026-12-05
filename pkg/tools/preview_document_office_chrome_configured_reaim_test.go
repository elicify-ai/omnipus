//go:build linux

package tools_test

// E1-E4 successors: retain the original protocol/result assertions, but use
// the documented tools.browser.exec_path instead of a chrome-linux64 layout.
// Real config mapping, resolver, process/CDP, renderer, Service and tool; only
// the external Chrome process is doubled. This does not execute viewer JS or
// prove document layout, glyph quality, sandboxing or an arm64 run.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/docextract"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/stretchr/testify/require"
)

func configuredOfficeRenderer(t *testing.T, executable string) {
	t.Helper()
	var cfg config.Config
	cfg.Tools.Browser.ExecPath = executable
	cfg.Tools.Browser.ProfileDir = filepath.Join(t.TempDir(), "isolated-profile")
	host := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<!doctype html><title>Office transport fixture</title>"))
	})
	preview.SetOfficeRenderer(browser.NewOfficeRenderer(func() (browser.BrowserConfig, error) {
		return browser.OfficeRenderBrowserConfig(&cfg)
	}, host))
	t.Cleanup(func() { preview.SetOfficeRenderer(nil) })
}

func configuredOfficeProcess(t *testing.T, script fakeChromeScript) string {
	t.Helper()
	// buildFakeChrome returns a native binary in an arbitrary temporary folder;
	// no managed-layout installation and no architecture-dependent discovery.
	bin := buildFakeChrome(t)
	script.Log = filepath.Join(filepath.Dir(bin), "configured-cdp.log")
	script.HostPage = true
	raw, err := json.Marshal(script)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(bin), "fakechrome.script.json"), raw, 0o600))
	configuredOfficeRenderer(t, bin)
	t.Cleanup(func() {
		if t.Failed() {
			data, readErr := os.ReadFile(script.Log)
			t.Logf("configured Chrome process trace (read error %v):\n%s", readErr, data)
		}
	})
	return script.Log
}

func configuredOfficeTool(t *testing.T, home, workspace string) *tools.PreviewDocumentTool {
	t.Helper()
	svc := newStage2TestService(t, home)
	store := media.NewFileMediaStoreWithCleanup(media.MediaCleanerConfig{
		Enabled: true, MaxAge: time.Nanosecond, Interval: time.Hour,
	})
	t.Cleanup(store.Stop)
	tool := tools.NewPreviewDocumentTool(workspace, true, tools.WithPreviewService(svc))
	tool.SetMediaStore(store)
	return tool
}

func configuredOfficeInput(t *testing.T, workspace, name string, data []byte, seed string) (string, string) {
	t.Helper()
	// Q1 explicitly names this independent extractor as the text oracle.
	text, ok, reason := docextract.ExtractBytes(data, "", name)
	require.True(t, ok, "instrument: authored OOXML must extract before preview: %s", reason)
	require.Contains(t, text, seed, "instrument: the fixture actually contains the authored text")
	path := filepath.Join(workspace, name)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path, text
}

func configuredOfficeVersion(data []byte) string {
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum)[:12] // MediaPreview contract: first12 lowercase SHA-256 digits
}

func requireConfiguredOfficePictures(t *testing.T, doc *tools.DocumentPreview, name string, data []byte, count int) {
	t.Helper()
	// Complete record derives from the authored page count and MediaPreview,
	// never from a previous Service result.
	require.Equal(t, generated.MediaPreview{
		SourceName: name, SourceVersion: configuredOfficeVersion(data),
		FirstPage: 1, LastPage: count, PageCount: count, Outcome: "complete",
	}, doc.Record, "complete source/range/outcome record, with no unavailable reason")
	require.Empty(t, doc.PDF, "R2.12: Office is never delivered as a converted PDF")
	require.Empty(t, doc.ImagesUnavailable, "the configured browser really produced pictures")
	require.Len(t, doc.Pages, count, "R2.1/S-B2: one ordered picture per authored page/slide/sheet")
	require.Len(t, doc.Thumbnails, count, "every requested picture must actually be stored")
	for i, page := range doc.Pages {
		require.Equal(t, i+1, page.Number, "picture order")
		picture, err := png.Decode(bytes.NewReader(page.PNG))
		require.NoError(t, err, "picture %d must be a decodable PNG", i+1)
		// These are the process fixture's independently authored 2x2 red
		// pixels, not evidence that a real document has this layout.
		require.Equal(t, 2, picture.Bounds().Dx())
		require.Equal(t, 2, picture.Bounds().Dy())
		for y := 0; y < 2; y++ {
			for x := 0; x < 2; x++ {
				require.Equal(t, color.RGBA{R: 200, G: 20, B: 20, A: 255}, color.RGBAModel.Convert(picture.At(x, y)), "fixture pixel at %d,%d", x, y)
			}
		}
		thumb := doc.Thumbnails[i]
		require.Equal(t, i+1, thumb.PageNumber, "stored thumbnails retain page order")
		// Characterization detail only: this filename template is the existing
		// thumbnail builder's convention, not a separately specified oracle.
		require.Equal(t, fmt.Sprintf("page-%d.png", i+1), thumb.Filename)
		require.Equal(t, "image/png", thumb.ContentType)
		require.Equal(t, fmt.Sprintf("%s · page %d of %d", name, i+1, count), thumb.Caption, "documented page caption")
		require.NotEmpty(t, thumb.Ref, "the thumbnail has an actual storage reference")
	}
}

func requireConfiguredOfficeTrace(t *testing.T, path, format, outcome string, captures int) {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "instrument: configured process actually launched")
	trace := string(raw)
	require.Contains(t, trace, "recv Fetch.fulfillRequest", "R2.7: in-process host interception really ran")
	require.Contains(t, trace, "eval:bytes-chunk", "instrument: input transport ran, not a missing-browser shortcut")
	require.Equal(t, 1, strings.Count(trace, "eval:render-input format="+format+" -> "+outcome+"\n"), "the correct format reached the host exactly once")
	require.Equal(t, captures, strings.Count(trace, "recv Page.captureScreenshot "), "exact real capture command count")
}

func TestPreviewDocument_ConfiguredChrome_RendersPicturesPerPageNotPDF(t *testing.T) {
	for _, tc := range []struct {
		format string
		pages  int
		seed   string
		data   func(*testing.T) []byte
	}{
		{"docx", 1, "Alpha report", func(t *testing.T) []byte { return makeStage2Docx(t, "Alpha report", "Beta section", "Gamma total") }},
		{"pptx", 2, "Slide one title", func(t *testing.T) []byte { return makeStage2Pptx(t, "Slide one title", "Slide two title") }},
	} {
		t.Run(tc.format, func(t *testing.T) {
			home, workspace := t.TempDir(), t.TempDir()
			t.Setenv("OMNIPUS_HOME", home)
			trace := configuredOfficeProcess(t, fakeChromeScript{Format: tc.format, Pages: tc.pages})
			tool := configuredOfficeTool(t, home, workspace)
			data := tc.data(t)
			name := "fixture." + tc.format
			path, text := configuredOfficeInput(t, workspace, name, data, tc.seed)
			got := tool.Execute(renderContext(t), map[string]any{"file": path})
			require.False(t, got.IsError, "configured browser previews the authored file: %s", got.ForLLM)
			require.NotNil(t, got.DocumentPreview)
			requireConfiguredOfficePictures(t, got.DocumentPreview, name, data, tc.pages)
			require.Equal(t, text, got.DocumentPreview.Text, "Q1: exact extractor text survives")
			require.Contains(t, got.ForLLM, fmt.Sprintf("thumbnails stored: %d of %d", tc.pages, tc.pages))
			requireConfiguredOfficeTrace(t, trace, tc.format, "rendered", tc.pages)
		})
	}
}

func TestPreviewDocument_ConfiguredChrome_HostFailureIsRendererFailed(t *testing.T) {
	home, workspace := t.TempDir(), t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	trace := configuredOfficeProcess(t, fakeChromeScript{Format: "xlsx", Pages: 1, PageFails: true})
	tool := configuredOfficeTool(t, home, workspace)
	data := makeStage2Xlsx(t, "Revenue", "Total")
	path, text := configuredOfficeInput(t, workspace, "book.xlsx", data, "Revenue")
	got := tool.Execute(renderContext(t), map[string]any{"file": path})
	requireConfiguredOfficeFailure(t, got, "book.xlsx", data, text)
	require.Contains(t, got.ForLLM, "the render page could not draw the file", "Q2: actual host failure reaches the model")
	require.Contains(t, got.ForLLM, "pages: not counted", "no page count is claimed without pictures")
	requireConfiguredOfficeTrace(t, trace, "xlsx", "failed", 0)
}

func requireConfiguredOfficeFailure(t *testing.T, got *tools.ToolResult, name string, data []byte, text string) {
	t.Helper()
	require.False(t, got.IsError, "honest unavailable answer, not tool refusal: %s", got.ForLLM)
	require.NotNil(t, got.DocumentPreview)
	doc := got.DocumentPreview
	require.Equal(t, name, doc.Record.SourceName)
	require.Equal(t, configuredOfficeVersion(data), doc.Record.SourceVersion)
	require.Equal(t, "unavailable", doc.Record.Outcome)
	require.NotNil(t, doc.Record.UnavailableReason)
	require.NotEqual(t, "browser_missing", *doc.Record.UnavailableReason, "an engaged renderer is not a missing browser")
	require.Equal(t, "renderer_failed", *doc.Record.UnavailableReason, "MediaPreview renderer-failure classification")
	require.Regexp(t, `(?m)^page images unavailable: .+$`, got.ForLLM)
	require.Equal(t, text, doc.Text, "Q1: even a failed renderer retains the exact extractor text")
	require.Empty(t, doc.PDF, "R2.12: no silent converted-PDF fallback")
	require.Empty(t, doc.Pages)
	require.Empty(t, doc.Thumbnails)
}

func TestPreviewDocument_ConfiguredChrome_LaunchFailureIsRendererFailed(t *testing.T) {
	home, workspace, processDir := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	bin := filepath.Join(processDir, "configured-chrome")
	marker := filepath.Join(processDir, "launched")
	// The independent version control succeeds. The configured-path resolver
	// itself does stat/mode checks, not a version probe. A non-probe start
	// leaves a durable external-process marker and dies before speaking CDP.
	crash := "#!/bin/sh\n" +
		"if [ \"$1\" = \"--version\" ]; then printf '%s\\n' 'FakeChrome/131.0.6778.108'; exit 0; fi\n" +
		"printf '%s\\n' 'started' > \"${0%/*}/launched\"\nexit 1\n"
	require.NoError(t, os.WriteFile(bin, []byte(crash), 0o755))
	version, err := exec.Command(bin, "--version").CombinedOutput()
	require.NoError(t, err, "instrument: version control must succeed")
	require.Equal(t, "FakeChrome/131.0.6778.108\n", string(version))
	require.NoFileExists(t, marker, "the probe is not a renderer launch")
	configuredOfficeRenderer(t, bin)
	tool := configuredOfficeTool(t, home, workspace)
	data := makeStage2Docx(t, "Crash report paragraph")
	path, text := configuredOfficeInput(t, workspace, "crash.docx", data, "Crash report paragraph")
	ctx, cancel := context.WithTimeout(renderContext(t), 20*time.Second)
	defer cancel()
	got := tool.Execute(ctx, map[string]any{"file": path})
	requireConfiguredOfficeFailure(t, got, "crash.docx", data, text)
	require.Contains(t, got.ForLLM, "did not start", "Q2: the actual launch failure reaches the model")
	launched, err := os.ReadFile(marker)
	require.NoError(t, err, "instrument: configured executable really ran, not default discovery")
	require.Equal(t, "started\n", string(launched))
}

func TestPreviewDocument_ConfiguredChrome_XlsxKeepsCellSheetAndPageMetadata(t *testing.T) {
	home, workspace := t.TempDir(), t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	trace := configuredOfficeProcess(t, fakeChromeScript{
		Format: "xlsx", Pages: 2,
		Sheets: []fakeChromeSheet{
			{Name: "Revenue Q4", RowsShown: 1, ColsShown: 2, RowsTotal: 1, ColsTotal: 2},
			{Name: "Notes", RowsShown: 40, ColsShown: 12, RowsTotal: 900, ColsTotal: 30},
		},
	})
	tool := configuredOfficeTool(t, home, workspace)
	data := makeStage2Xlsx(t, "Revenue", "Total")
	path, text := configuredOfficeInput(t, workspace, "book.xlsx", data, "Revenue")
	got := tool.Execute(renderContext(t), map[string]any{"file": path})
	require.False(t, got.IsError, "configured Chrome maps sheet pictures: %s", got.ForLLM)
	require.NotNil(t, got.DocumentPreview)
	requireConfiguredOfficePictures(t, got.DocumentPreview, "book.xlsx", data, 2)
	require.Equal(t, text, got.DocumentPreview.Text)
	require.Contains(t, got.DocumentPreview.Text, "Revenue")
	require.Contains(t, got.DocumentPreview.Text, "Total")
	require.Contains(t, got.ForLLM, "thumbnails stored: 2 of 2")
	var notes []string
	for _, line := range strings.Split(got.ForLLM, "\n") {
		if strings.HasPrefix(line, "sheet ") {
			notes = append(notes, line)
		}
	}
	require.Equal(t, []string{
		"sheet 1 (Revenue Q4): first 1 rows and 2 columns shown; read_file has all cells",
		"sheet 2 (Notes): first 40 rows and 12 columns shown; read_file has all cells",
	}, notes, "Q5: exact sheet identity/count lines, in order, not a partial substring check")
	requireConfiguredOfficeTrace(t, trace, "xlsx", "rendered", 2)
}
