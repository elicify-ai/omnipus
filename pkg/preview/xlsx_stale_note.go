// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package preview

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// XlsxStaleNote is the one line an Excel preview carries when the workbook
// has a formula (#2054, founder decision Q5 A, 5 Dec 2026): the values shown
// are the results Excel stored at the last save; Omnipus never recalculates
// them, and whether they are stale cannot be seen from the file.
const XlsxStaleNote = "values as last saved, not recalculated"

// xlsxFormulaScanBudget bounds the decompressed worksheet bytes the formula
// scan reads (the same 25 MiB as pkg/docextract's archive budget).
const xlsxFormulaScanBudget = 25 << 20

var errXlsxFormulaScanBudget = errors.New("worksheets exceed the 25 MiB scan budget before a formula was found")

// AddXlsxStaleNote appends XlsxStaleNote to res.Notes for an Excel result
// (res.OfficeText with Ext ".xlsx") whose workbook data has a formula. It is
// called after Preview, so the line is there on the picture path and on the
// no-picture path alike. When the workbook cannot be scanned to the end, the
// line is shown too: a formula cannot be ruled out, and the line is true for
// any workbook Omnipus shows. The scan problem is logged.
func AddXlsxStaleNote(res *Result, name string, data []byte) {
	if res == nil || !res.OfficeText || res.Ext != ".xlsx" {
		return
	}
	has, err := xlsxHasFormula(data)
	if err != nil {
		logger.WarnCF("preview", "Excel formula scan incomplete; showing the stored-values line",
			map[string]any{"name": name, "error": err.Error()})
		has = true
	}
	if has {
		res.Notes = append(res.Notes, XlsxStaleNote)
	}
}

// xlsxHasFormula reports whether any worksheet of the workbook has a formula
// element (<f>, which also marks shared and array formulas). Worksheets are
// found the way pkg/docextract's extractXlsx finds them.
func xlsxHasFormula(data []byte) (bool, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return false, fmt.Errorf("open workbook: %w", err)
	}
	remaining := int64(xlsxFormulaScanBudget)
	for _, f := range zr.File {
		if !strings.HasPrefix(f.Name, "xl/worksheets/sheet") || !strings.HasSuffix(f.Name, ".xml") {
			continue
		}
		found, used, err := worksheetHasFormula(f, remaining)
		remaining -= used
		if err != nil {
			return false, fmt.Errorf("%s: %w", f.Name, err)
		}
		if found {
			return true, nil
		}
	}
	return false, nil
}

// worksheetHasFormula streams one worksheet and stops at its first <f>. It
// reads at most budget decompressed bytes and returns how many it read.
func worksheetHasFormula(f *zip.File, budget int64) (found bool, used int64, err error) {
	rc, err := f.Open()
	if err != nil {
		return false, 0, err
	}
	defer rc.Close()
	// One byte past the budget tells "exactly at the limit" from "over it".
	lr := &io.LimitedReader{R: rc, N: budget + 1}
	defer func() { used = min(budget+1-lr.N, budget) }()
	dec := xml.NewDecoder(lr)
	for {
		tok, tokErr := dec.Token()
		if el, ok := tok.(xml.StartElement); ok && tokErr == nil && el.Name.Local == "f" {
			return true, 0, nil
		}
		if lr.N == 0 {
			return false, 0, errXlsxFormulaScanBudget
		}
		if errors.Is(tokErr, io.EOF) {
			return false, 0, nil
		}
		if tokErr != nil {
			return false, 0, tokErr
		}
	}
}
