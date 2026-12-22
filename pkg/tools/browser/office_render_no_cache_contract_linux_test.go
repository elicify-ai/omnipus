//go:build linux

package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/stretchr/testify/require"
)

// AD-9 / ruling D1: the page's third recorder-state field must survive the
// real RenderOffice CDP pipeline. Only Chrome is substituted, at the process
// edge. A legacy two-field state means no flag; it is not a missing-browser
// success or a shortcut around real rendering.
func TestOfficeRenderCache_NoCacheFlagCrossesRecorder(t *testing.T) {
	for _, tc := range []struct {
		name       string
		fields     int
		scriptFlag bool
		wantFlag   bool
	}{
		{"three-fields-true", 3, true, true},
		{"three-fields-false", 3, false, false},
		{"legacy-two-fields", 2, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cwd, err := os.Getwd()
			require.NoError(t, err)
			bin := filepath.Join(t.TempDir(), "chrome")
			fixture := filepath.Join(cwd, "..", "..", "..", "tests", "reaim", "fakechrome_office_cache")
			cmd := exec.Command("go", "build", "-o", bin, fixture)
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
			buildOutput, err := cmd.CombinedOutput()
			require.NoError(t, err, "building process-edge fixture: %s", buildOutput)
			log := filepath.Join(filepath.Dir(bin), "cdp.log")
			script, err := json.Marshal(map[string]any{"fields": tc.fields, "noCache": tc.scriptFlag, "log": log})
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(bin), "cache-chrome.script.json"), script, 0o600))
			host := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("<!doctype html><title>Office no-cache contract fixture</title>"))
			})
			profile := filepath.Join(t.TempDir(), "profile")
			r := NewOfficeRenderer(func() (BrowserConfig, error) {
				bc, cfgErr := OfficeRenderBrowserConfig(nil)
				bc.ExecPath, bc.ProfileDir = bin, profile
				return bc, cfgErr
			}, host)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			var selected []int
			got, err := r.RenderOffice(ctx, preview.OfficeRenderRequest{
				Name: "report.xlsx", Ext: ".xlsx", Data: []byte("authorized Office bytes"), MaxLongEdge: 2000,
				Select: func(count int) (int, int, error) { selected = append(selected, count); return 1, count, nil },
			})
			require.NoError(t, err)
			require.NotNil(t, got)
			require.Equal(t, tc.wantFlag, got.NoCache, "D1: the real recorder/result mapping must preserve the page's noCache flag")
			require.Equal(t, []int{1}, selected, "instrument: real page count must drive selection exactly once")
			require.Equal(t, 1, got.PageCount)
			require.False(t, got.Approximate)
			require.Equal(t, []string{"sheet 1 (Sheet1): first 2 rows and 3 columns shown; read_file has all cells"}, got.Notes)
			require.Len(t, got.Pages, 1)
			require.Equal(t, 1, got.Pages[0].Number)
			// AD-2/Q4: 2x capture, bounded by 2000 px. This fixture's
			// 960x540 page fits at 2x, hence 1920x1080 (not CSS pixels).
			require.Equal(t, 1920, got.Pages[0].Width)
			require.Equal(t, 1080, got.Pages[0].Height)
			picture, err := png.Decode(bytes.NewReader(got.Pages[0].PNG))
			require.NoError(t, err)
			require.Equal(t, color.RGBA{R: 3, G: 4, B: 5, A: 255}, color.RGBAModel.Convert(picture.At(0, 0)))
			trace, err := os.ReadFile(log)
			require.NoError(t, err)
			require.Equal(t, 1, strings.Count(string(trace), "render-input\n"), "instrument: file handoff must reach the process edge")
			require.Contains(t, string(trace), "recv Page.captureScreenshot\n", "instrument: actual capture, not a text-only shortcut")
			wantState := "state=true/rendered"
			if tc.fields == 3 {
				if tc.scriptFlag {
					wantState += "/true"
				} else {
					wantState += "/false"
				}
			}
			require.Contains(t, string(trace), wantState+"\n")
		})
	}
}
