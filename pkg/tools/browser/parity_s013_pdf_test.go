package browser

// parity_s013_pdf_test.go — FR-013 "Save as PDF" acceptance tests (spec
// §FR-013, scenarios S-013.1 to S-013.4).
//
// Oracles come from the spec's scenario table and FR-013's text:
//   S-013.1  /a; screenshot format:pdf → a PDF in the working folder, one
//            page, 595 x 842 points (at most 1 off), containing the page's
//            text
//   S-013.2  paper: Letter, landscape:true → 792 x 612 points
//   S-013.3  format:pdf with area:element → refused with M-13
//   S-013.4  the PDF limit set to 1 KB in the test → M-25; no file
//
// FR-013: the file is saved in the working folder; the result gives path,
// size and number of pages; the PDF itself is not put into the conversation.
// Over 100 MB: M-25. M-13: "<option> and <option> can't be used together.
// Nothing was done."
//
// `format`, `paper` and `landscape` are NEW browser_screenshot arguments;
// the rows die loudly with BLOCKED naming FR-013 until they exist — never a
// skip. The page-text oracle reads the PDF with the same reader the product
// uses (ledongthuc/pdf, as page_pdf.go does): Chrome writes text as glyph
// numbers in the content streams, so the words occur in no raw stream
// (S-013.1) — a literal stream
// search can never see the text.

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ledongthuc/pdf"
	"github.com/stretchr/testify/require"
)

// TestParity_S013_1_PdfDefaultA4: format:pdf on /a — a PDF in the working
// folder, one page, 595 x 842 points, carrying the page's text; the result
// gives path, size and pages, and the PDF is not put into the conversation
// (spec S-013.1).
func TestParity_S013_1_PdfDefaultA4(t *testing.T) {
	registry, home := parityAreaRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/a"))

	needParam(t, registry, "browser_screenshot", "format", "FR-013/S-013.1")
	res := parityExec(t, registry, "browser_screenshot",
		map[string]any{"format": "pdf"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the PDF must succeed; got: %s", res.ForLLM)

	// The result gives path, size and number of pages (FR-013).
	path := findFilePath(decodeJSON(t, res.ForLLM))
	require.NotEmpty(t, path, "the result names the file's path; got: %s", res.ForLLM)
	// The PREFIX is compared resolved: on this Mac /var is a link to
	// /private/var, so the tool's saved path may carry the resolved folder
	// the temp home's /var/... spelling hides (S-013.1).
	resolvedHome, err := filepath.EvalSymlinks(home)
	require.NoError(t, err, "resolving the working folder")
	require.True(t, strings.HasPrefix(path, resolvedHome),
		"the PDF is saved in the working folder (FR-013); path %s, home %s", path, resolvedHome)
	require.Contains(t, res.ForLLM, "pages", "the result gives the number of pages (FR-013)")

	// The PDF itself is NOT put into the conversation: the result is a small
	// JSON object, not a base64 blob.
	require.Less(t, len(res.ForLLM), 2000,
		"the result must not carry the PDF itself; got %d bytes", len(res.ForLLM))
	require.NotContains(t, res.ForLLM, "data:application/pdf",
		"the result must not embed the PDF as a data URL")

	// The file: a real one-page A4 PDF carrying the page's text.
	raw := parityReadFile(t, path)
	require.Greater(t, len(raw), 1000, "the PDF is not empty")
	require.True(t, bytes.HasPrefix(raw, []byte("%PDF")), "the file is a PDF")
	w, h, pages := pdfPageBoxes(t, raw)
	require.Len(t, pages, 1, "one page (spec S-013.1)")
	require.InDelta(t, 595, w, 1, "A4 width is 595 points, at most 1 off (spec S-013.1)")
	require.InDelta(t, 842, h, 1, "A4 height is 842 points, at most 1 off (spec S-013.1)")

	require.Contains(t, pdfPlainTextOf(t, raw), "Visits:",
		"the PDF contains the page's text (spec S-013.1)")
}

// TestParity_S013_2_PdfLetterLandscape: paper Letter with landscape —
// 792 x 612 points (spec S-013.2).
func TestParity_S013_2_PdfLetterLandscape(t *testing.T) {
	registry, _ := parityAreaRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/a"))

	needParam(t, registry, "browser_screenshot", "format", "FR-013/S-013.2")
	needParam(t, registry, "browser_screenshot", "paper", "FR-013/S-013.2")
	needParam(t, registry, "browser_screenshot", "landscape", "FR-013/S-013.2")
	res := parityExec(t, registry, "browser_screenshot",
		map[string]any{"format": "pdf", "paper": "Letter", "landscape": true})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the Letter PDF must succeed; got: %s", res.ForLLM)

	raw := parityReadFile(t, findFilePath(decodeJSON(t, res.ForLLM)))
	w, h, _ := pdfPageBoxes(t, raw)
	require.InDelta(t, 792, w, 1, "Letter landscape is 792 points wide (spec S-013.2)")
	require.InDelta(t, 612, h, 1, "Letter landscape is 612 points high (spec S-013.2)")
}

// TestParity_S013_3_PdfAndArea_M13: format pdf with area element — the two
// options can't be used together; refused with M-13 (spec S-013.3).
func TestParity_S013_3_PdfAndArea_M13(t *testing.T) {
	registry, _ := parityAreaRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/a"))

	needParam(t, registry, "browser_screenshot", "format", "FR-013/S-013.3")
	needParam(t, registry, "browser_screenshot", "area", "FR-013/S-013.3")
	res := parityExec(t, registry, "browser_screenshot",
		map[string]any{"format": "pdf", "area": "element", "selector": "#red"})
	wantRefusal(t, res, "browser_screenshot",
		"can't be used together", "Nothing was done")
}

// TestParity_S013_4_PdfOverLimit_M25: the PDF limit is set to 1 KB in the
// test — the seam the product keeps for exactly this (maxPDFBytes in
// page_pdf.go, S-013.4) — and the refusal is
// M-25 with nothing saved: the working folder holds no PDF (spec S-013.4).
func TestParity_S013_4_PdfOverLimit_M25(t *testing.T) {
	registry, home := parityAreaRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/a"))

	needParam(t, registry, "browser_screenshot", "format", "FR-013/S-013.4")
	old := maxPDFBytes
	maxPDFBytes = 1 << 10
	t.Cleanup(func() { maxPDFBytes = old })

	res := parityExec(t, registry, "browser_screenshot",
		map[string]any{"format": "pdf"})
	wantRefusal(t, res, "browser_screenshot",
		"larger than 100 MB", "Nothing was saved")

	// No file: the working folder holds no PDF after the refusal.
	entries, err := os.ReadDir(home)
	require.NoError(t, err, "listing the working folder")
	for _, e := range entries {
		require.NotEqual(t, ".pdf", filepath.Ext(e.Name()),
			"nothing was saved into the working folder (spec S-013.4)")
	}
}

// --- PDF inspection helpers ---

// parityReadFile reads a saved file, failing the test when it is absent.
func parityReadFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "the file exists at the named path: %s", path)
	return raw
}

// pdfPageBoxes returns the first page's width and height in points and the
// slice of MediaBox sizes found (one per page).
func pdfPageBoxes(t *testing.T, raw []byte) (float64, float64, []mediaBox) {
	t.Helper()
	var boxes []mediaBox
	for i := 0; i+len("/MediaBox [") <= len(raw); {
		at := bytes.Index(raw[i:], []byte("/MediaBox ["))
		if at < 0 {
			break
		}
		at += i + len("/MediaBox [")
		end := bytes.IndexByte(raw[at:], ']')
		if end < 0 {
			break
		}
		fields := strings.Fields(string(raw[at : at+end]))
		if len(fields) == 4 {
			boxes = append(boxes, mediaBox{
				w: parsePoints(t, fields[2]),
				h: parsePoints(t, fields[3]),
			})
		}
		i = at + end
	}
	require.NotEmpty(t, boxes, "the PDF carries a /MediaBox")
	return boxes[0].w, boxes[0].h, boxes
}

type mediaBox struct {
	w, h float64
}

// parsePoints parses a PDF number ("595.276" or "595").
func parsePoints(t *testing.T, s string) float64 {
	t.Helper()
	f, err := strconv.ParseFloat(s, 64)
	require.NoError(t, err, "a MediaBox field must be a number; got %q", s)
	return f
}

// pdfPlainTextOf reads the PDF's text with the same reader the product uses
// (page_pdf.go reads pages with ledongthuc/pdf): Chrome writes text as glyph
// numbers in the content streams, so the words occur in no raw stream
// (S-013.1).
func pdfPlainTextOf(t *testing.T, raw []byte) string {
	t.Helper()
	r, err := pdf.NewReader(bytes.NewReader(raw), int64(len(raw)))
	require.NoError(t, err, "reading the PDF")
	text, err := r.GetPlainText()
	require.NoError(t, err, "reading the PDF's text")
	plain, err := io.ReadAll(text)
	require.NoError(t, err, "reading the PDF's text")
	return string(plain)
}
