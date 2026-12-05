// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package preview

import (
	"archive/zip"
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

// Unit rows for AddXlsxStaleNote (#2054 Q5): which workbooks get the line.
// The end-to-end rows (both result paths through preview_document) are in
// pkg/tools/preview_document_xlsx_stale_note_test.go.

func staleNoteWorkbook(t *testing.T, sheets map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range sheets {
		f, err := zw.Create(name)
		require.NoError(t, err)
		_, err = f.Write([]byte(body))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

const staleNoteSheetHead = `<?xml version="1.0" encoding="UTF-8"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1">`
const staleNoteSheetTail = `</row></sheetData></worksheet>`

func TestAddXlsxStaleNote(t *testing.T) {
	plain := staleNoteSheetHead + `<c r="A1"><v>1</v></c>` + staleNoteSheetTail
	for _, tc := range []struct {
		name   string
		ext    string
		office bool
		data   []byte
		notes  []string
		want   []string
	}{
		{"formula with stored result", ".xlsx", true, staleNoteWorkbook(t, map[string]string{
			"xl/worksheets/sheet1.xml": staleNoteSheetHead + `<c r="A1"><f>1+1</f><v>2</v></c>` + staleNoteSheetTail,
		}), nil, []string{XlsxStaleNote}},
		{"formula without stored result", ".xlsx", true, staleNoteWorkbook(t, map[string]string{
			"xl/worksheets/sheet1.xml": staleNoteSheetHead + `<c r="A1"><f>1+1</f></c>` + staleNoteSheetTail,
		}), nil, []string{XlsxStaleNote}},
		{"shared formula on a later sheet only", ".xlsx", true, staleNoteWorkbook(t, map[string]string{
			"xl/worksheets/sheet1.xml": plain,
			"xl/worksheets/sheet2.xml": staleNoteSheetHead + `<c r="B2"><f t="shared" si="0"/><v>4</v></c>` + staleNoteSheetTail,
		}), nil, []string{XlsxStaleNote}},
		{"renderer notes are kept, line appended", ".xlsx", true, staleNoteWorkbook(t, map[string]string{
			"xl/worksheets/sheet1.xml": staleNoteSheetHead + `<c r="A1"><f>1+1</f><v>2</v></c>` + staleNoteSheetTail,
		}), []string{"sheet 1 (S): first 1 rows and 1 columns shown; read_file has all cells"},
			[]string{"sheet 1 (S): first 1 rows and 1 columns shown; read_file has all cells", XlsxStaleNote}},
		{"no formula", ".xlsx", true, staleNoteWorkbook(t, map[string]string{
			"xl/worksheets/sheet1.xml": plain,
		}), nil, nil},
		{"f outside a worksheet part does not count", ".xlsx", true, staleNoteWorkbook(t, map[string]string{
			"xl/worksheets/sheet1.xml": plain,
			"xl/sharedStrings.xml":     `<sst><si><t>f</t></si><f/></sst>`,
		}), nil, nil},
		{"unreadable workbook still gets the line", ".xlsx", true, []byte("not a zip"), nil, []string{XlsxStaleNote}},
		{"broken worksheet XML still gets the line", ".xlsx", true, staleNoteWorkbook(t, map[string]string{
			"xl/worksheets/sheet1.xml": staleNoteSheetHead + `<c r="A1"><v>1</c>`,
		}), nil, []string{XlsxStaleNote}},
		{"Word file never gets the line", ".docx", true, staleNoteWorkbook(t, map[string]string{
			"xl/worksheets/sheet1.xml": staleNoteSheetHead + `<c r="A1"><f>1+1</f></c>` + staleNoteSheetTail,
		}), nil, nil},
		{"non-Office result never gets the line", ".xlsx", false, staleNoteWorkbook(t, map[string]string{
			"xl/worksheets/sheet1.xml": staleNoteSheetHead + `<c r="A1"><f>1+1</f></c>` + staleNoteSheetTail,
		}), nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := &Result{OfficeText: tc.office, Ext: tc.ext, Notes: tc.notes}
			AddXlsxStaleNote(res, "book"+tc.ext, tc.data)
			require.Equal(t, tc.want, res.Notes)
		})
	}
	// A nil result is a no-op, not a panic.
	AddXlsxStaleNote(nil, "book.xlsx", nil)
}

func TestXlsxHasFormula_BudgetExceededIsAnError(t *testing.T) {
	// A worksheet larger than the scan budget with no formula before the
	// limit is reported as an error, never as "no formula".
	big := bytes.Repeat([]byte(`<c r="A1"><v>1</v></c>`), xlsxFormulaScanBudget/20+1)
	data := staleNoteWorkbook(t, map[string]string{
		"xl/worksheets/sheet1.xml": staleNoteSheetHead + string(big) + staleNoteSheetTail,
	})
	has, err := xlsxHasFormula(data)
	require.ErrorIs(t, err, errXlsxFormulaScanBudget)
	require.False(t, has)
}
