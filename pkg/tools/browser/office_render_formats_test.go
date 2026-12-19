package browser

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/preview"
)

// TestOfficeRenderPageFormats_AcceptsOfficeFormats checks that the render
// entry point lets docx, pptx and xlsx past the format gate. A configuration
// that fails on purpose stops the call right after the gate, so no browser
// is started; reaching that error means the format was accepted.
func TestOfficeRenderPageFormats_AcceptsOfficeFormats(t *testing.T) {
	cfgErr := errors.New("stop after the format gate")
	r := NewOfficeRenderer(func() (BrowserConfig, error) { return BrowserConfig{}, cfgErr }, http.NewServeMux())

	for _, ext := range []string{".docx", ".pptx", ".xlsx"} {
		t.Run(ext, func(t *testing.T) {
			_, err := r.RenderOffice(context.Background(), preview.OfficeRenderRequest{Ext: ext})
			require.ErrorIs(t, err, cfgErr)
		})
	}
}

// TestOfficeRenderPageFormats_RejectsUnknownFormat checks the gate still
// refuses a format that is not an Office format.
func TestOfficeRenderPageFormats_RejectsUnknownFormat(t *testing.T) {
	r := NewOfficeRenderer(func() (BrowserConfig, error) { return BrowserConfig{}, nil }, http.NewServeMux())
	_, err := r.RenderOffice(context.Background(), preview.OfficeRenderRequest{Ext: ".odt"})
	require.EqualError(t, err, `unsupported Office format ".odt"`)
}
