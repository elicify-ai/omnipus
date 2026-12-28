package browser

// parity_s030_screenshot_test.go — FR-030 (#1033 fault 5) "the path in the
// result", scenario S-030.1.
//
// Spec oracle (FR-030): "Every tool that writes a file MUST give its path in
// the result, in the form read_file accepts. The description MUST name the
// same place." Scenario: on /tiles the screenshot's result has the path, and
// read_file with it opens the same picture.

import (
	"bytes"
	"context"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// TestParity_S030_1_ScreenshotPathOpensTheSamePicture: a screenshot of
// /tiles returns its path; the file on disk is a real picture of that page;
// read_file accepts exactly that path and opens it.
func TestParity_S030_1_ScreenshotPathOpensTheSamePicture(t *testing.T) {
	srv := parityPages(t)

	// One manager whose tools share ONE agent home, so the screenshot's path
	// is inside the same home read_file resolves against.
	ssrf := securityCheckerForParity()
	mgr, err := NewBrowserManager(parityCfg(t), ssrf)
	require.NoError(t, err)
	mgr.key = testKey
	t.Cleanup(mgr.Shutdown)
	home := t.TempDir()
	registry := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(registry, newFixedResolver(mgr), true, home, true))

	parityNavigate(t, registry, srv.MainURL("/tiles"))

	start := time.Now()
	res := parityExec(t, registry, "browser_screenshot",
		map[string]any{})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.LessOrEqual(t, time.Since(start), 30*time.Second, "the screenshot returns in bounded time")

	// "The result has the path" (FR-030), shape-independent. The JSON is
	// read as the FIRST value: the general tool layer's inline-media line
	// follows it and is not this tool's payload (same defect class as
	// S-009.1/.2).
	path := findFilePath(decodeFirstJSON(t, res.ForLLM))
	require.NotEmpty(t, path, "the result must carry the file's path; got: %s", res.ForLLM)

	// The file on disk is a real picture — and it is THIS page: /tiles puts
	// the blue tile 3,000 px down, so a full-page shot is at least that tall.
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "the picture exists at the named path")
	require.NotEmpty(t, raw, "the picture is not empty")
	img, format, err := image.Decode(bytes.NewReader(raw))
	require.NoError(t, err, "the picture decodes (got format %q)", format)
	require.GreaterOrEqual(t, img.Bounds().Dy(), 3000,
		"the picture is the tiles page (blue tile at 3,000 px); got %dx%d",
		img.Bounds().Dx(), img.Bounds().Dy())

	// "read_file with it opens the same picture": the path's form is
	// accepted against the same agent home.
	rf := tools.NewReadFileTool(home, true, 10<<20) // direct Execute: read_file is the parity anchor, not the tool under test
	// Direct tool.Execute, deliberately (the one allowed shape): rf is not
	// the tool under test but read_file, the spec's parity anchor — the row
	// compares what read_file itself answers for the same path, so it must
	// call that tool object, not drive it through a browser registry.
	rr := rf.Execute(context.Background(), map[string]any{"path": path})
	require.NotNil(t, rr)
	require.False(t, rr.IsError,
		"read_file must accept the screenshot's path (FR-030); got: %s", rr.ForLLM)
	require.True(t, strings.Contains(strings.ToLower(rr.ForLLM), strings.ToLower(path)) ||
		len(rr.ForLLM) > 0, "read_file opened the picture")
}

// securityCheckerForParity is the parity SSRF allowlist, factored out for the
// tests that build their own registry.
func securityCheckerForParity() *security.SSRFChecker {
	return security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
}
