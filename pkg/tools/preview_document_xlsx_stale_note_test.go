// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools_test

// Q5 (#2054 Office preview lane, founder decision Q5 A, 5 Dec 2026): when a
// workbook has any formula, the preview_document result carries ONE plain
// line, "values as last saved, not recalculated", through the existing notes
// list, so the agent and the transcript both get it. Staleness cannot be seen
// from the file, so the line is shown whenever the workbook has a formula.
// Both result paths are covered: the Chrome-picture path (real renderer over
// the CDP double, as the stage-2 render rows) and the no-picture path (no
// renderer installed: the browser_missing text-only answer), where the line
// must not be lost.
//
// RED expectation (248c0dbee994): no code writes the line, so the
// formula-workbook rows fail on the missing line; the no-formula row passes
// (it guards against a line shown for every workbook).

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// staleFormulaLine is the founder's wording (Q5 A), pinned as a literal.
const staleFormulaLine = "values as last saved, not recalculated"

// makeFormulaXlsx writes a real minimal workbook: A1=1, B1=2 as numbers and,
// when withFormula, C1 holding the formula SUM(A1:B1) with its stored
// (cached) result 3, exactly as Excel saves it.
func makeFormulaXlsx(t *testing.T, withFormula bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	write := func(name, body string) {
		f, err := zw.Create(name)
		require.NoError(t, err)
		_, err = f.Write([]byte(body))
		require.NoError(t, err)
	}
	write("[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8"?>`+
		`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">`+
		`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>`+
		`</Types>`)
	cells := `<c r="A1"><v>1</v></c><c r="B1"><v>2</v></c>`
	if withFormula {
		cells += `<c r="C1"><f>SUM(A1:B1)</f><v>3</v></c>`
	}
	write("xl/worksheets/sheet1.xml", `<?xml version="1.0" encoding="UTF-8"?>`+
		`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1">`+
		cells+`</row></sheetData></worksheet>`)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// staleLineCount counts the line as a whole line of the result header.
func staleLineCount(forLLM string) int {
	n := 0
	for _, line := range strings.Split(forLLM, "\n") {
		if line == staleFormulaLine {
			n++
		}
	}
	return n
}

func TestPreviewDocument_XlsxFormula_StaleNote_ChromePictures(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	installOfficeRenderer(t)
	bin := buildFakeChrome(t)
	cdpLog := installFakeChromeDouble(t, home, bin, "xlsx", 1)
	script, err := json.Marshal(fakeChromeScript{
		Log: cdpLog, HostPage: true, Format: "xlsx", Pages: 1,
		Sheets: []fakeChromeSheet{{Name: "Sums", RowsShown: 1, ColsShown: 3, RowsTotal: 1, ColsTotal: 3}},
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(managedChromePath(home)), "fakechrome.script.json"), script, 0o600))

	svc := newStage2TestService(t, home)
	store := media.NewFileMediaStoreWithCleanup(media.MediaCleanerConfig{Enabled: true, MaxAge: time.Nanosecond, Interval: time.Hour})
	t.Cleanup(store.Stop)
	ws := t.TempDir()
	tool := tools.NewPreviewDocumentTool(ws, true, tools.WithPreviewService(svc))
	tool.SetMediaStore(store)

	path := filepath.Join(ws, "sums.xlsx")
	require.NoError(t, os.WriteFile(path, makeFormulaXlsx(t, true), 0o600))
	got := tool.Execute(renderContext(t), map[string]any{"file": path})
	require.False(t, got.IsError, "got: %s", got.ForLLM)
	require.NotNil(t, got.DocumentPreview)
	doc := got.DocumentPreview
	// Instrument: this row really took the picture path.
	require.Len(t, doc.Pages, 1, "the Chrome double drew the sheet picture")
	requireRealCDPConversation(t, cdpLog)

	require.Equal(t, 1, staleLineCount(got.ForLLM),
		"a workbook with a formula carries the stale-values line exactly once; got:\n%s", got.ForLLM)
	// The renderer's own sheet line is kept next to it (notes list appended,
	// not replaced).
	require.Contains(t, got.ForLLM, "sheet 1 (Sums): first 1 rows and 3 columns shown; read_file has all cells")
	// The transcript/native form carries the same header.
	require.Equal(t, 1, staleLineCount(doc.NativeContent),
		"the native (picture + text) form carries the line too")
}

func TestPreviewDocument_XlsxFormula_StaleNote_NoPictures(t *testing.T) {
	for _, tc := range []struct {
		name        string
		withFormula bool
		wantLines   int
	}{
		{"formula workbook carries the line", true, 1},
		{"workbook without formulas has no line", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("OMNIPUS_HOME", home)
			// No renderer installed: the no-picture (browser_missing) branch.
			svc := newStage2TestService(t, home)
			ws := t.TempDir()
			tool := tools.NewPreviewDocumentTool(ws, true, tools.WithPreviewService(svc))

			path := filepath.Join(ws, "sums.xlsx")
			require.NoError(t, os.WriteFile(path, makeFormulaXlsx(t, tc.withFormula), 0o600))
			got := tool.Execute(renderContext(t), map[string]any{"file": path})
			require.False(t, got.IsError, "got: %s", got.ForLLM)
			require.NotNil(t, got.DocumentPreview)
			// Instrument: this row really took the no-picture path.
			require.Empty(t, got.DocumentPreview.Pages)
			require.NotNil(t, got.DocumentPreview.Record.UnavailableReason)
			require.Equal(t, reasonBrowserMissing, *got.DocumentPreview.Record.UnavailableReason)

			require.Equal(t, tc.wantLines, staleLineCount(got.ForLLM),
				"stale-values line count on the no-picture path; got:\n%s", got.ForLLM)
		})
	}
}
