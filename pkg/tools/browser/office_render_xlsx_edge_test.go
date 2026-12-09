package browser

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/preview"
)

// Edge tests for the xlsx entry of the Office render host (#2054). The
// renderer hands the file to the host page and maps the page's outcome; it
// never opens the package itself. These tests run the real RenderOffice
// against a process-edge Chrome double (testdata/fakechrome_office, the
// stage-2 double with a stand-in for the page's reader: a package that is not
// a whole zip is reported "failed", as the real reader's ZIP_* / NOT_XLSX
// codes would). The code under test, the CDP conversation, the byte hand-over
// and the outcome mapping are all real.

// officeFailedDrawMessage is the renderer's one sentence for a page that
// reported "failed" (waitOfficeState). The page never sends a reason, so the
// sentence is the same for every format.
const officeFailedDrawMessage = "the render page could not draw the file"

// buildOfficeDouble compiles the Chrome double once per test.
func buildOfficeDouble(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the Chrome double speaks the Linux pipe launch path")
	}
	cwd, err := os.Getwd()
	require.NoError(t, err)
	bin := filepath.Join(t.TempDir(), "chrome")
	cmd := exec.Command("go", "build", "-o", bin, filepath.Join(cwd, "testdata", "fakechrome_office"))
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, buildErr := cmd.CombinedOutput()
	require.NoError(t, buildErr, "building the Chrome double failed:\n%s", out)
	return bin
}

// newDoubleRenderer is a real OfficeRenderer whose browser is the double,
// scripted for one format.
func newDoubleRenderer(t *testing.T, format string) *OfficeRenderer {
	t.Helper()
	bin := buildOfficeDouble(t)
	script, err := json.Marshal(map[string]any{
		"hostPage": true, "format": format, "pages": 1, "validateZip": true,
	})
	require.NoError(t, err)
	// The launch path scrubs the child's environment, so the double reads its
	// script from a file beside its executable.
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(bin), "fakechrome.script.json"), script, 0o600))
	profile := filepath.Join(t.TempDir(), "profile")
	host := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<!doctype html><title>office render host page</title>"))
	})
	return NewOfficeRenderer(func() (BrowserConfig, error) {
		bc, cfgErr := OfficeRenderBrowserConfig(nil)
		if cfgErr != nil {
			return BrowserConfig{}, cfgErr
		}
		bc.ExecPath, bc.ProfileDir = bin, profile
		return bc, nil
	}, host)
}

// makeEdgeXlsx is a whole .xlsx package (a zip with the three parts every
// workbook needs), padded so that cutting it in half removes the central
// directory at its end.
func makeEdgeXlsx(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{
		"[Content_Types].xml":      `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`,
		"xl/workbook.xml":          `<?xml version="1.0"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheets><sheet name="Revenue" sheetId="1"/></sheets></workbook>`,
		"xl/worksheets/sheet1.xml": `<?xml version="1.0"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` + string(bytes.Repeat([]byte(`<row><c t="inlineStr"><is><t>Total</t></is></c></row>`), 400)) + `</sheetData></worksheet>`,
	} {
		w, err := zw.Create(name)
		require.NoError(t, err)
		_, err = w.Write([]byte(body))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func requireRenderFails(t *testing.T, r *OfficeRenderer, ext string, data []byte) {
	t.Helper()
	var res *preview.OfficeRenderResult
	var err error
	require.NotPanics(t, func() {
		res, err = r.RenderOffice(context.Background(), preview.OfficeRenderRequest{
			Name: "book" + ext, Ext: ext, Data: data, MaxLongEdge: 2000,
			Select: func(n int) (int, int, error) { return 1, n, nil },
		})
	}, "a damaged file never panics the renderer")
	require.Error(t, err, "a damaged file is never an empty success")
	require.Nil(t, res, "a failed render hands back no pictures")
	var missing *preview.BrowserMissingError
	require.False(t, errors.As(err, &missing), "a damaged file is not a missing browser: %v", err)
	require.EqualError(t, err, officeFailedDrawMessage)
}

// (a) A truncated, non-zip or empty .xlsx through the capture entry returns
// the renderer's clear error: no panic, no empty success, no pictures.
func TestOfficeRenderXlsx_DamagedBytesFailClearly(t *testing.T) {
	whole := makeEdgeXlsx(t)
	for name, data := range map[string][]byte{
		"truncated zip": whole[:len(whole)/2],
		"not a zip":     []byte("this is not a workbook"),
		"empty":         {},
	} {
		t.Run(name, func(t *testing.T) {
			requireRenderFails(t, newDoubleRenderer(t, "xlsx"), ".xlsx", data)
		})
	}
}

// Control for the test above: the same entry, the same double, a whole
// package. Without it the damaged-file rows could pass against a double that
// refuses everything.
func TestOfficeRenderXlsx_WholePackageRenders(t *testing.T) {
	r := newDoubleRenderer(t, "xlsx")
	res, err := r.RenderOffice(context.Background(), preview.OfficeRenderRequest{
		Name: "book.xlsx", Ext: ".xlsx", Data: makeEdgeXlsx(t), MaxLongEdge: 2000,
		Select: func(n int) (int, int, error) { return 1, n, nil },
	})
	require.NoError(t, err)
	require.Equal(t, 1, res.PageCount)
	require.Len(t, res.Pages, 1)
	require.NotEmpty(t, res.Pages[0].PNG)
}

// (c) The error text for a damaged xlsx is the existing formats' text: the
// renderer's sentence does not name the format and does not differ by it.
func TestOfficeRenderXlsx_DamagedFileWordingMatchesOtherFormats(t *testing.T) {
	damaged := makeEdgeXlsx(t)[:100]
	for _, ext := range []string{".docx", ".pptx", ".xlsx"} {
		t.Run(ext, func(t *testing.T) {
			requireRenderFails(t, newDoubleRenderer(t, ext[1:]), ext, damaged)
		})
	}
}

// (b) The renderer has no size limit of its own for any format: the preview
// input limit is enforced before the renderer is called
// (pkg/tools/preview_document.go, preview.MaxInputBytes). So an xlsx over the
// limit must be treated exactly like a docx or pptx over it at this entry:
// same path, same outcome. The configuration failure stops each call right
// after the gates, before any browser starts, so no 50 MB hand-over runs.
func TestOfficeRenderXlsx_OversizeIsTreatedLikeOtherFormats(t *testing.T) {
	cfgErr := errors.New("stop after the gates")
	r := NewOfficeRenderer(func() (BrowserConfig, error) { return BrowserConfig{}, cfgErr }, http.NewServeMux())
	big := make([]byte, preview.MaxInputBytes+1)

	texts := make([]string, 0, 3)
	for _, ext := range []string{".docx", ".pptx", ".xlsx"} {
		_, err := r.RenderOffice(context.Background(), preview.OfficeRenderRequest{Ext: ext, Data: big})
		require.ErrorIs(t, err, cfgErr, "%s over the limit takes the same path as under it", ext)
		texts = append(texts, err.Error())
	}
	require.Equal(t, texts[0], texts[1])
	require.Equal(t, texts[0], texts[2], "xlsx over the limit reads like the other formats")
}
