//go:build darwin || linux

package preview

import (
	"context"
	"os"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/stretchr/testify/require"
)

// TestPreview_PageCacheKeysTheRenderedPDF — AD-9 / FR-022 / T-24 (office-preview
// spec; Stage 3 spec docs/internal/specs/office-preview-stage3-spec.md): the
// rendered-page cache is keyed by the content of the PDF that was rendered, so
// the same PDF shown twice is drawn ONCE and a different PDF is drawn again.
//
// Replaces TestOfficePreview_PageCacheKeysTheConvertedPDF, which ran a real
// service twice over a converted PDF. The unit test
// cache_test.go::TestPreviewCache_KeySeparatesSourcePageSettingsAndRenderer
// only shows that the key has four parts; it cannot show that Service.Preview
// builds the key from the PDF and consults the cache (service.go::renderPages).
//
// Oracle: the spec, never the code. The instrument is a protocol renderer that
// stamps every START with a fresh nanosecond value before it hashes the PDF, so
// its picture is a function of the PDF AND of the start. Two equal pictures for
// one PDF can therefore only come from the cache. The real Service, launcher,
// confinement and cache stay real; only the renderer program is the test binary.
func TestPreview_PageCacheKeysTheRenderedPDF(t *testing.T) {
	pdfA := previewTestPDF()
	pdfB := append(previewTestPDF(), []byte("\n% a different document\n")...)

	// One installed copy of the renderer; each service has its own home and
	// therefore its own empty cache.
	root := gatefixInstallProgram(t, "gatefix-pdfium-stamped")
	newService := func(t *testing.T) *Service {
		t.Helper()
		home := t.TempDir()
		gatefixRegisterComponent(t, home, root, "gatefix-pdfium-stamped", component.KindPDFRenderer, "gatefix-renderer", 1)
		self, err := os.Executable()
		require.NoError(t, err)
		svc, err := New(Config{Home: home, Self: self, Resolver: &component.Resolver{Home: home, Executable: self}})
		require.NoError(t, err)
		return svc
	}
	render := func(t *testing.T, svc *Service, pdf []byte) *Result {
		t.Helper()
		adm, err := svc.Admit(context.Background(), true)
		require.NoError(t, err)
		defer adm.Release()
		res, err := svc.Preview(context.Background(), adm, Request{Name: "cache.pdf", Ext: ".pdf", Data: pdf, First: 1, Last: 1})
		require.NoError(t, err)
		require.Empty(t, res.RenderReason, "instrument: the renderer must really draw (detail %q)", res.RenderDetail)
		require.Len(t, res.Pages, 1, "instrument: one picture per one-page PDF")
		return res
	}

	svc := newService(t)
	first := render(t, svc, pdfA)
	repeat := render(t, svc, pdfA)
	other := render(t, svc, pdfB)

	require.Equal(t, first.Pages[0].PNG, repeat.Pages[0].PNG,
		"AD-9: the same PDF must come from the cache; a second draw carries a new start stamp and would differ")
	require.NotEqual(t, first.Pages[0].PNG, other.Pages[0].PNG,
		"AD-9: a different PDF must not receive the first PDF's cached picture")
	require.NotEqual(t, first.SourceVersion, other.SourceVersion, "a changed source has a different source version")
	require.Equal(t, first.SourceVersion, repeat.SourceVersion, "a repeat keeps its source version")

	// Positive control: the stamp really separates two draws of the SAME PDF.
	// A fresh service has an empty cache, so it must draw A again, and the
	// picture must differ from the first service's. Without this the equality
	// above could hold because the instrument ignores its stamp.
	fresh := render(t, newService(t), pdfA)
	require.NotEqual(t, first.Pages[0].PNG, fresh.Pages[0].PNG,
		"instrument: two real draws of one PDF must differ, or the cache-hit assertion proves nothing")
}
