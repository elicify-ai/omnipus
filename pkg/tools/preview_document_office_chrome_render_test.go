// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// RED tests — Office preview redesign #2054, lane B backend, stage 2
// POSITIVE render path (spec part R2; S-B1/S-B2 acceptance shapes; Chief
// Architect rulings Q1/Q4/Q5/Q6): with a usable built-in Chrome on the
// machine, preview_document on an Office file returns page pictures — one
// per page for Word (approximate, Q6), one per slide for PowerPoint (Q5's
// shape, S-B2), one per sheet for Excel (Q5) — plus the docextract text
// (Q1), a complete display record, and never a converted PDF (R2.12).
//
// RED expectation (baseline f5fa94e1d): the Office branch still requires a
// registered LibreOffice, so a machine that HAS the seeded browser double
// still dies with the tool's Office refusal — observed on the red run as
// "preview_document: Office preview is not installed. Ask the person to
// re-run the Omnipus installer, or to run \"omnipus office register
// <folder>\". PDF preview works without it." The branch under test launches
// the browser for real and is observed through the double's CDP
// conversation (pkg/mcp's stub_mcp_server build shape; cdppipe framing).
//
// Traces to: R2.1 (Chrome branch renders the pictures), R2.2 (same viewer
// renderer as stage 1 — the render happens inside the browser page the
// double hosts), R2.3 (pages map to pages/slides/sheets), R2.4 + Q1 (text
// via pkg/docextract), R2.12 (Office files stop reaching models as a
// converted PDF), S-B1 (result states the delivered range; record
// first_page/last_page + today's "thumbnails stored: N of N" builder line),
// S-B2 (one picture per slide, in order), Q4/Q5/Q6 (page shapes).

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/docextract"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/stretchr/testify/require"
)

// The fakechrome double's scripting knobs (see testdata/fakechrome/main.go):
// FAKECHROME_PAGES answers Runtime.evaluate page-count questions,
// FAKECHROME_LOG records every received CDP method so a test can prove the
// pictures really came through the browser conversation. They reach the
// double through the ordinary environment the launcher passes on.
const (
	fakeChromePagesEnv = "FAKECHROME_PAGES"
	fakeChromeLogEnv   = "FAKECHROME_LOG"
)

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
// lives — and scripts its conversation via the environment the launcher
// passes on. A non-Linux pod has no managed-layout double shape to stand in
// (posix paths, chrome-linux64 layout), so the caller says so rather than
// pretending. Inlined per subtest: the copy plus the two t.Setenv knobs.
func installFakeChromeDouble(t *testing.T, home, bin, cdpLog string, pages int) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("linux managed-layout browser double (chrome-linux64 layout)")
	}
	target := managedChromePath(home)
	require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
	data, err := os.ReadFile(bin)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(target, data, 0o755), "the double installs at the managed layout")
	t.Setenv(fakeChromePagesEnv, strconv.Itoa(pages))
	t.Setenv(fakeChromeLogEnv, cdpLog)
}

func TestPreviewDocument_OfficeWithChrome_RendersPicturesPerPageNotPDF(t *testing.T) {
	for _, tc := range []struct {
		name         string
		ext          string
		fixture      func(t *testing.T) []byte
		doublePages  int
		wantPictures int // Q5/Q6: sheets and approximate Word pages; slide count for .pptx
		seedText     string
	}{
		{
			name:         "docx one approximate page (Q6)",
			ext:          ".docx",
			fixture:      func(t *testing.T) []byte { return makeStage2Docx(t, "Alpha report", "Beta section", "Gamma total") },
			doublePages:  1,
			wantPictures: 1,
			seedText:     "Alpha report",
		},
		{
			name:         "pptx one picture per slide in order (S-B2)",
			ext:          ".pptx",
			fixture:      func(t *testing.T) []byte { return makeStage2Pptx(t, "Slide one title", "Slide two title") },
			doublePages:  2,
			wantPictures: 2,
			seedText:     "Slide one title",
		},
		{
			name:         "xlsx one picture per sheet (Q5)",
			ext:          ".xlsx",
			fixture:      func(t *testing.T) []byte { return makeStage2Xlsx(t, "Revenue", "Total") },
			doublePages:  1,
			wantPictures: 1,
			seedText:     "Revenue",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("OMNIPUS_HOME", home)
			cdpLog := filepath.Join(t.TempDir(), "fake-cdp.log")
			bin := buildFakeChrome(t)
			installFakeChromeDouble(t, home, bin, cdpLog, tc.doublePages)

			svc := newStage2TestService(t, home)
			store := media.NewFileMediaStoreWithCleanup(media.MediaCleanerConfig{
				Enabled: true, MaxAge: time.Nanosecond, Interval: time.Hour,
			})
			t.Cleanup(store.Stop)
			ws := t.TempDir()
			tool := NewPreviewDocumentTool(ws, true, WithPreviewService(svc))
			tool.SetMediaStore(store)

			docBytes := tc.fixture(t)

			// Fixture instrument check (rule 6): the fixture must be a real
			// OOXML package the spec-named extractor genuinely reads, so a
			// failure below is the branch contract, never a broken fixture.
			wantText, wantOK, wantReason := docextract.ExtractBytes(docBytes, "", "fixture"+tc.ext)
			require.True(t, wantOK, "fixture must extract through pkg/docextract: %s", wantReason)
			require.Contains(t, wantText, tc.seedText, "fixture must carry its text through the extractor")

			path := filepath.Join(ws, "fixture"+tc.ext)
			require.NoError(t, os.WriteFile(path, docBytes, 0o600))

			got := tool.Execute(testContext(t), map[string]any{"file": path})
			require.False(t, got.IsError, "a machine WITH the browser renders page pictures; got: %s", got.ForLLM)
			require.NotNil(t, got.DocumentPreview)
			doc := got.DocumentPreview

			// R2.12: an Office file never reaches the model as a PDF — the
			// positive path included.
			require.Empty(t, doc.PDF, "Office input stops being delivered as a converted PDF on the Chrome path too (R2.12)")

			// The pictures: eager or lazy (RenderPages is the live-turn
			// contract), but by the end of the call they exist.
			pages := doc.Pages
			if len(pages) == 0 && doc.RenderPages != nil {
				rendered, unavailable, note := doc.RenderPages(context.Background())
				require.Empty(t, unavailable, "with the browser double live, pages render; note: %s", note)
				pages = rendered
			}
			require.Len(t, pages, tc.wantPictures, "one picture per page/slide/sheet (Q5/Q6, S-B2)")
			for i, p := range pages {
				require.Equal(t, i+1, p.Number, "pictures stay in page/slide/sheet order")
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
			require.Len(t, doc.Thumbnails, tc.wantPictures, "the person gets the stored display group")
			for i, thumb := range doc.Thumbnails {
				require.Equal(t, i+1, thumb.PageNumber, "thumbnails stay in page order")
			}

			// S-B1: the result states the delivered range — today's shared
			// builder line (preview_document_result.go buildResult), which
			// stage 2 reuses for the display group.
			require.Contains(t, got.ForLLM, fmt.Sprintf("thumbnails stored: %d of %d", tc.wantPictures, tc.wantPictures))

			// Ruling Q1: the text form is still the pure-Go extractor's.
			// (Contains, not equality: the positive path may append
			// builder notes; exact wording is the prompt lane's, not a
			// spec-pinned oracle.)
			require.Contains(t, doc.Text, wantText, "the text form is pkg/docextract's (ruling Q1)")

			// The pictures demonstrably went through the browser double —
			// the CDP conversation must show a real screenshot exchange.
			// (If the launcher scrubs the environment, FAKECHROME_LOG never
			// reaches the double and this fails by design: the test then
			// says the conversation could not be observed.)
			logData, readErr := os.ReadFile(cdpLog)
			require.NoError(t, readErr, "the double's CDP log must be written (FAKECHROME_LOG must reach the double)")
			require.Contains(t, string(logData), "Page.captureScreenshot",
				"the pictures must come from the browser conversation, not a hidden path")
		})
	}
}
