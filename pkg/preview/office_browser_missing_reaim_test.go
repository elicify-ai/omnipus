package preview_test

// Chrome-path successors for the two historical #2035 item-2 tests. The
// stale LibreOffice tests are deliberately retained unchanged. Oracles:
// docs/documents.md "When no built-in browser is available" and the
// MediaPreview.yaml browser_missing contract. This is a real tool invocation,
// not an assertion that a renderer double returns its own configured error.

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

const reaimMissingBrowserDetail = "Chrome is unavailable on this test machine"

func TestPreviewDocument_MissingBrowserResult_IsDocumentedTextOnlyOutcome(t *testing.T) {
	reaimAssertMissingBrowserOutcome(t, ".docx")
}

func TestPreviewDocument_MissingBrowserResult_SameOutcomeForEachOfficeExt(t *testing.T) {
	for _, ext := range []string{".docx", ".xlsx", ".pptx"} {
		t.Run(ext, func(t *testing.T) {
			reaimAssertMissingBrowserOutcome(t, ext)
		})
	}
}

func reaimAssertMissingBrowserOutcome(t *testing.T, ext string) {
	t.Helper()
	home, workspace := t.TempDir(), t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	self, err := os.Executable()
	require.NoError(t, err)
	svc, err := preview.New(preview.Config{Home: home, Self: self, Resolver: &component.Resolver{Home: home, Executable: self}})
	require.NoError(t, err)
	renderer := &reaimMissingBrowserRenderer{}
	preview.SetOfficeRenderer(renderer)
	t.Cleanup(func() { preview.SetOfficeRenderer(nil) })

	// The text is authored input, not read from ExtractBytes or a tool result.
	const text = "Re-aimed preview text."
	data := reaimMissingBrowserDocument(t, ext, text)
	name := "report" + ext
	path := filepath.Join(workspace, name)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	tool := tools.NewPreviewDocumentTool(workspace, true, tools.WithPreviewService(svc))
	got := tool.Execute(context.Background(), map[string]any{"file": path})
	require.NotNil(t, got)
	require.False(t, got.IsError, "docs/documents.md: absent Chrome is text-only success, not an Office refusal: %s", got.ForLLM)
	require.NotNil(t, got.DocumentPreview)
	doc := got.DocumentPreview
	reason := "browser_missing" // MediaPreview.yaml, not a consumer constant.
	digest := sha256.Sum256(data)
	require.Equal(t, generated.MediaPreview{
		SourceName: name, SourceVersion: fmt.Sprintf("%x", digest)[:12],
		PageCount: 1, FirstPage: 1, LastPage: 1,
		Outcome: "unavailable", UnavailableReason: &reason,
	}, doc.Record, "complete no-browser record must carry the contract reason, not a renderer/Office error")
	require.Empty(t, doc.PDF, "Office text-only success must not carry a converted PDF")
	require.Empty(t, doc.Pages, "missing browser cannot produce model page pictures")
	require.Empty(t, doc.Thumbnails, "missing browser cannot store chat thumbnails")
	require.Contains(t, doc.Text, text, "independently authored source text survives without Chrome")
	if ext == ".docx" {
		require.Equal(t, text, strings.TrimSpace(doc.Text), "a single plain Word paragraph retains its exact text")
	}

	// Docs specify these whole lines. Other result lines include the source
	// name/version and platform-dependent memory disclosure; do not copy them
	// from implementation output into a brittle whole-message oracle.
	var reasonLines, pageLines []string
	for _, line := range strings.Split(got.ForLLM, "\n") {
		if strings.HasPrefix(line, "page images unavailable:") {
			reasonLines = append(reasonLines, line)
		}
		if strings.HasPrefix(line, "pages:") {
			pageLines = append(pageLines, line)
		}
	}
	require.Equal(t, []string{"page images unavailable: no browser (" + reaimMissingBrowserDetail + ")"}, reasonLines,
		"exact documented no-browser sentence; no historical LibreOffice installer advice")
	require.Equal(t, []string{"pages: not counted (no page pictures)"}, pageLines,
		"without browser pictures the result must not claim pages were counted")
	require.Equal(t, "no browser ("+reaimMissingBrowserDetail+")", doc.ImagesUnavailable)
	require.NotContains(t, got.ForLLM, "omnipus office register", "LibreOffice setup is irrelevant on the Chrome path")
	require.Len(t, renderer.requests, 1, "instrument: the installed Chrome renderer boundary must actually be reached")
	req := renderer.requests[0]
	require.Equal(t, name, req.Name)
	require.Equal(t, ext, req.Ext)
	require.Equal(t, data, req.Data, "the renderer receives the bytes the real tool authorized")
	require.Equal(t, 2000, req.MaxLongEdge, "office-preview spec AD-2 / ruling Q4")
}

type reaimMissingBrowserRenderer struct{ requests []preview.OfficeRenderRequest }

func (r *reaimMissingBrowserRenderer) RenderOffice(_ context.Context, req preview.OfficeRenderRequest) (*preview.OfficeRenderResult, error) {
	r.requests = append(r.requests, req)
	return nil, &preview.BrowserMissingError{Detail: reaimMissingBrowserDetail}
}

// Minimal OOXML inputs follow the existing stage-2 fixtures in
// pkg/tools/preview_document_office_chrome_render_test.go. XML wrappers are
// fixture construction, not new product logic or a mocked text extractor.
func reaimMissingBrowserDocument(t *testing.T, ext, text string) []byte {
	t.Helper()
	type entry struct{ name, body string }
	var mainPart, mainType string
	var files []entry
	switch ext {
	case ".docx":
		mainPart, mainType = "word/document.xml", "wordprocessingml.document"
		files = []entry{{mainPart, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`}}
	case ".xlsx":
		mainPart, mainType = "xl/workbook.xml", "spreadsheetml.sheet"
		files = []entry{
			{mainPart, `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheets><sheet name="Sheet1" sheetId="1"/></sheets></workbook>`},
			{"xl/sharedStrings.xml", `<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><si><t>` + text + `</t></si></sst>`},
			{"xl/worksheets/sheet1.xml", `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="s"><v>0</v></c></row></sheetData></worksheet>`},
		}
	case ".pptx":
		mainPart, mainType = "ppt/presentation.xml", "presentationml.presentation"
		files = []entry{
			{mainPart, `<p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"/>`},
			{"ppt/slides/slide1.xml", `<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>` + text + `</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`},
		}
	default:
		t.Fatalf("unsupported fixture extension %q", ext)
	}
	files = append([]entry{{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/` + mainPart + `" ContentType="application/vnd.openxmlformats-officedocument.` + mainType + `.main+xml"/></Types>`}}, files...)
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for _, file := range files {
		part, err := writer.Create(file.name)
		require.NoError(t, err)
		_, err = part.Write([]byte(file.body))
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return buf.Bytes()
}
