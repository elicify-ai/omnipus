//go:build darwin || linux

package preview

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/stretchr/testify/require"
)

// TestOfficePreview_ChromePageCacheKeysSourceVersionAndReusesPictures checks,
// on the Chrome Office path, that a changed source gets its own source_version
// and picture, and that returning to an earlier source reuses its cached
// picture instead of drawing it again.
//
// History: the original test, TestOfficePreview_PageCacheKeysTheConvertedPDF
// (in gatefix_cache_office_test.go), was deleted in 84146cc91 (Stage 3, delete
// row 27). Row 27 names cache_test.go::
// TestPreviewCache_KeySeparatesSourcePageSettingsAndRenderer as its
// replacement. This test covers the same cache intent through the Chrome
// renderer boundary and is not that replacement.
//
// Oracles: the re-aim dispatch requires content/version-keyed pictures and a
// repeat cache hit; office-preview-spec.md AD-9 / FR-022 / T-24 requires a
// content-keyed page cache; MediaPreview.yaml source_version specifies the
// first 12 lowercase hex digits of the source SHA-256. A converted-PDF hash
// has no Chrome equivalent, so it is explicitly NOT asserted here.
//
// Service.Preview and its cache decisions stay real. Only drawing the page is
// replaced at the existing SetOfficeRenderer boundary. The double has no
// cache, so it cannot manufacture the reuse this test requires.
func TestOfficePreview_ChromePageCacheKeysSourceVersionAndReusesPictures(t *testing.T) {
	sourceA := reaimChromeCacheDocx(t, "source A")
	sourceB := reaimChromeCacheDocx(t, "source B")
	pageA := Page{Number: 1, Width: 1, Height: 1, PNG: gatefixPixelPNG(255, 0, 0)}
	pageB := Page{Number: 1, Width: 1, Height: 1, PNG: gatefixPixelPNG(0, 0, 255)}
	renderer := &reaimChromeCacheRenderer{pages: map[string]Page{
		string(sourceA): pageA,
		string(sourceB): pageB,
	}}
	previous := currentOfficeRenderer()
	SetOfficeRenderer(renderer)
	t.Cleanup(func() { SetOfficeRenderer(previous) })

	home := t.TempDir()
	self, err := os.Executable()
	require.NoError(t, err)
	svc, err := New(Config{Home: home, Self: self, Resolver: &component.Resolver{Home: home, Executable: self}})
	require.NoError(t, err)

	// Same filename and range, different valid source content: an old picture
	// must not survive the content/version change.
	first := gatefixOfficePreview(t, svc, sourceA)
	changed := gatefixOfficePreview(t, svc, sourceB)
	digestA, digestB := sha256.Sum256(sourceA), sha256.Sum256(sourceB)
	require.Equal(t, fmt.Sprintf("%x", digestA)[:12], first.SourceVersion, "MediaPreview source_version for A")
	require.Equal(t, fmt.Sprintf("%x", digestB)[:12], changed.SourceVersion, "MediaPreview source_version for B")
	require.NotEqual(t, first.SourceVersion, changed.SourceVersion, "changed source must have a different version")
	require.Equal(t, []Page{pageA}, first.Pages, "A's page must not be replaced by B's picture")
	require.Equal(t, []Page{pageB}, changed.Pages, "changed source must not receive A's stale picture")
	require.Empty(t, first.RenderReason)
	require.Empty(t, changed.RenderReason)
	require.Len(t, renderer.requests, 2, "instrument: both new source versions must actually reach the renderer")

	// Returning to A must use A's cached picture, not render it a third time.
	repeated := gatefixOfficePreview(t, svc, sourceA)
	require.Equal(t, first.SourceVersion, repeated.SourceVersion, "repeat source keeps its source version")
	require.Equal(t, []Page{pageA}, repeated.Pages, "cache hit must preserve the complete page")
	for _, req := range renderer.requests {
		require.Equal(t, "notes.docx", req.Name, "renderer receives the authorized source name")
		require.Equal(t, ".docx", req.Ext, "this test must exercise the Chrome Office path")
		require.Equal(t, 2000, req.MaxLongEdge, "AD-2 / ruling Q4: unchanged 2000-pixel picture limit")
	}
	if len(renderer.requests) != 2 {
		t.Logf("cache reuse: want 2 renderer calls for A, B, A; got %d", len(renderer.requests))
		t.Fatal("BLOCKED: Chrome Office page-picture cache not implemented — required by the re-aim dispatch repeat-cache-hit requirement and office-preview-spec.md AD-9 / FR-022 / T-24")
	}
}

// reaimChromeCacheRenderer is deliberately stateless apart from its call log:
// every invocation draws again, using the supplied source content. Service
// cache logic, never this double, must prevent a repeated draw.
type reaimChromeCacheRenderer struct {
	pages    map[string]Page
	requests []OfficeRenderRequest
}

func (r *reaimChromeCacheRenderer) RenderOffice(_ context.Context, req OfficeRenderRequest) (*OfficeRenderResult, error) {
	r.requests = append(r.requests, req)
	page, ok := r.pages[string(req.Data)]
	if !ok {
		return nil, fmt.Errorf("unexpected source bytes handed to the Chrome renderer")
	}
	first, last, err := req.Select(1) // Each fixture has one paragraph / one page.
	if err != nil {
		return nil, err
	}
	if first != 1 || last != 1 {
		return nil, fmt.Errorf("unexpected page selection %d..%d for a one-page fixture", first, last)
	}
	return &OfficeRenderResult{PageCount: 1, Pages: []Page{page}}, nil
}

// Valid one-paragraph OOXML packages, following the existing minimalDocx
// fixture. The paragraph is test-owned input, not renderer-observed output.
func reaimChromeCacheDocx(t *testing.T, text string) []byte {
	t.Helper()
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	for _, file := range []struct{ name, body string }{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
		{"word/document.xml", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`},
	} {
		entry, err := writer.Create(file.name)
		require.NoError(t, err)
		_, err = entry.Write([]byte(file.body))
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return data.Bytes()
}
