// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// RED tests — Office preview redesign #2054, lane B backend, stage 2 (spec
// part R2, /workspace/.cache/tmp/g3j0/office-spec/cover.md; Chief Architect's
// rulings Q1/Q2/Q3): the preview_document Office branch stops converting via
// LibreOffice and renders with the built-in Chrome instead.
//
// RED expectation (baseline f5fa94e1d): the Office branch still requires a
// registered LibreOffice, so every call below dies today with the tool's
// Office refusal — observed on the red run as "preview_document: Office
// preview is not installed. Ask the person to re-run the Omnipus installer,
// or to run \"omnipus office register <folder>\". PDF preview works without
// it." — instead of the stage-2 contract. The browser here is faked at the
// process edge only (executable doubles seeded at the ADR-052 managed
// layout) — never a mock of pkg/preview or pkg/tools.
//
// Traces to: R2.1 (Chrome branch), R2.4 + ruling Q1 (text via pkg/docextract),
// R2.5 + ruling Q3 (no-browser text-only result, reason browser_missing),
// R2.6/S8 + ruling Q2 (honest per-call failure, no silent fallback), R2.12
// (Office files stop reaching models as a converted PDF), R2.13 (input gates
// unchanged).

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/docextract"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/stretchr/testify/require"
)

// browserMissingReason is the contract value for "no browser on this machine"
// (Chief Architect ruling Q3, same shape as the existing renderer_missing):
// pinned as the literal from the ruling, not as a Go constant, so this file
// compiles before the implementation adds preview.ReasonBrowserMissing.
const browserMissingReason = "browser_missing"

// unavailableLineRe is the R2.5 line shape: today's
// "page images unavailable: <reason>" (buildResult) must keep its shape and
// name the no-browser situation instead of a renderer.
var unavailableLineRe = regexp.MustCompile(`(?m)^page images unavailable: .+$`)

// --- real OOXML fixtures (real packages, built in-test; tiny by design) -----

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
	var doc strings.Builder
	doc.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	doc.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, p := range paragraphs {
		doc.WriteString(`<w:p><w:r><w:t>` + p + `</w:t></w:r></w:p>`)
	}
	doc.WriteString(`</w:body></w:document>`)
	f, err := zw.Create("word/document.xml")
	require.NoError(t, err)
	_, err = f.Write([]byte(doc.String()))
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

	var sst strings.Builder
	sst.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	sst.WriteString(`<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" count="` + strconv.Itoa(len(cellTexts)) + `" uniqueCount="` + strconv.Itoa(len(cellTexts)) + `">`)
	for _, text := range cellTexts {
		sst.WriteString(`<si><t>` + text + `</t></si>`)
	}
	sst.WriteString(`</sst>`)
	f, err := zw.Create("xl/sharedStrings.xml")
	require.NoError(t, err)
	_, err = f.Write([]byte(sst.String()))
	require.NoError(t, err)

	var sheet strings.Builder
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	sheet.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1">`)
	for i := range cellTexts {
		sheet.WriteString(`<c r="` + columnLetter(i+1) + `1" t="s"><v>` + strconv.Itoa(i) + `</v></c>`)
	}
	sheet.WriteString(`</row></sheetData></worksheet>`)
	sheetFile, err := zw.Create("xl/worksheets/sheet1.xml")
	require.NoError(t, err)
	_, err = sheetFile.Write([]byte(sheet.String()))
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

// --- service and browser doubles ---------------------------------------------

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
// package resolves on Linux (installer.go::findInstalledBinary scanning
// <installRoot>/<version>/<build-subdir>/<binary>; package_chrome.go layout
// chrome-linux64/chrome).
func managedChromePath(home string) string {
	return filepath.Join(home, "browser", "chromium", "131.0.6778.108", "chrome-linux64", "chrome")
}

// seedChromeDouble writes an executable shell-script double at the managed
// layout. script "crash" exits non-zero immediately (a Chrome that cannot
// start); script "marker" touches markerPath and exits — doctor must classify
// it without ever running it.
func seedChromeDouble(t *testing.T, home, script, markerPath string) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("posix shell-script browser double (linux managed layout)")
	}
	bin := managedChromePath(home)
	require.NoError(t, os.MkdirAll(filepath.Dir(bin), 0o755))
	body := "#!/bin/sh\nexit 1\n"
	if script == "marker" {
		body = "#!/bin/sh\n touch '" + markerPath + "'\nexit 0\n"
	}
	require.NoError(t, os.WriteFile(bin, []byte(body), 0o755))
	return bin
}

// --- stage-2 no-browser contract (R2.5, R2.4/Q1, R2.12, Q3) ------------------

func TestPreviewDocument_OfficeNoBrowser_TextOnlyWithBrowserMissingReason(t *testing.T) {
	for _, tc := range []struct {
		ext      string
		fixture  func(t *testing.T) []byte
		seedText string
	}{
		{".docx", func(t *testing.T) []byte {
			return makeStage2Docx(t, "Alpha report", "Beta section", "Gamma total")
		}, "Alpha report"},
		{".pptx", func(t *testing.T) []byte {
			return makeStage2Pptx(t, "Slide one title", "Slide two title")
		}, "Slide one title"},
		{".xlsx", func(t *testing.T) []byte {
			return makeStage2Xlsx(t, "Revenue", "Total")
		}, "Revenue"},
	} {
		t.Run(tc.ext, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("OMNIPUS_HOME", home)
			svc := newStage2TestService(t, home)
			ws := t.TempDir()
			data := tc.fixture(t)

			// Fixture instrument check (rule 6): the fixture must be a real
			// OOXML package the spec-named extractor genuinely reads, so a
			// failure below is the branch contract, never a broken fixture.
			// This same extraction is also the Q1 oracle asserted below.
			wantText, wantOK, wantReason := docextract.ExtractBytes(data, "", "fixture"+tc.ext)
			require.True(t, wantOK, "fixture must extract through pkg/docextract: %s", wantReason)
			require.Contains(t, wantText, tc.seedText, "fixture must carry its text through the extractor")

			path := filepath.Join(ws, "fixture"+tc.ext)
			require.NoError(t, os.WriteFile(path, data, 0o600))
			tool := NewPreviewDocumentTool(ws, true, WithPreviewService(svc))

			got := tool.Execute(context.Background(), map[string]any{"file": path})
			require.False(t, got.IsError, "a machine with no browser gets a text-only answer, not a refusal; got: %s", got.ForLLM)
			require.NotNil(t, got.DocumentPreview, "the tool result still carries the preview forms")
			doc := got.DocumentPreview

			// R2.12/Q3: the record carries the new no-browser reason.
			require.NotNil(t, doc.Record.UnavailableReason, "the no-browser record carries unavailable_reason")
			require.Equal(t, browserMissingReason, *doc.Record.UnavailableReason)
			require.Equal(t, "unavailable", doc.Record.Outcome)

			// R2.5: the text carries the explicit unavailable line, in
			// today's shape, naming pictures (not a renderer refusal).
			require.Regexp(t, unavailableLineRe, got.ForLLM)
			require.Contains(t, got.ForLLM, strings.ToLower("browser"), "the unavailable line names the browser situation")

			// Ruling Q1(a): the text form is docextract's, never the
			// converted-PDF page form.
			require.Equal(t, wantText, doc.Text, "the tool result's text is the pure-Go extractor's text (ruling Q1)")
			require.NotContains(t, doc.Text, "--- page ", "the converted-PDF text form is gone for Office files (ruling Q1)")

			// R2.12: an Office file never reaches the model as a PDF.
			require.Empty(t, doc.PDF, "Office files stop being delivered as a converted PDF (R2.12)")

			// Text-only: no thumbnails, no page pictures.
			require.Empty(t, doc.Thumbnails, "a no-browser preview stores no thumbnails")
			require.Empty(t, doc.Pages, "a no-browser preview renders no page pictures")
		})
	}
}

// --- honest per-call failure (S8, R2.6, ruling Q2) ---------------------------

// TestPreviewDocument_OfficeChromeCrash_HonestFailureNotFallback seeds a
// Chrome double that cannot even start. The call must come back as a
// non-error result whose text carries the real reason plus the extracted
// text — never a silent LibreOffice conversion and never a blank result.
func TestPreviewDocument_OfficeChromeCrash_HonestFailureNotFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	seedChromeDouble(t, home, "crash", "")
	svc := newStage2TestService(t, home)
	ws := t.TempDir()
	data := makeStage2Docx(t, "Crash report paragraph")
	path := filepath.Join(ws, "crash.docx")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	tool := NewPreviewDocumentTool(ws, true, WithPreviewService(svc))

	got := tool.Execute(context.Background(), map[string]any{"file": path})
	require.False(t, got.IsError, "a Chrome launch failure is an honest unavailable answer, not a tool refusal; got: %s", got.ForLLM)
	require.NotNil(t, got.DocumentPreview)
	doc := got.DocumentPreview
	require.Equal(t, "unavailable", doc.Record.Outcome)
	require.NotNil(t, doc.Record.UnavailableReason, "a failed Chrome render still names its reason")
	require.NotEqual(t, "", *doc.Record.UnavailableReason)
	require.Regexp(t, unavailableLineRe, got.ForLLM)
	// Ruling Q1 survives a failed render: the text is still delivered.
	wantText, wantOK, wantReason := docextract.ExtractBytes(data, "", "crash.docx")
	require.True(t, wantOK, "fixture instrument check: %s", wantReason)
	require.Equal(t, wantText, doc.Text)
	require.Empty(t, doc.PDF, "no converted PDF is produced for Office input on any stage-2 path (R2.12)")
	require.Empty(t, doc.Thumbnails)
	require.Empty(t, doc.Pages)
}
