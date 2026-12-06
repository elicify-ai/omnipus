//go:build linux

package preview_test

// RED plan — #2054 AD-4, founder Q1 A (2026-12-05), shape 1:
//   configured writer / calling-turn writer -> document refusal, no Chrome exec;
//   non-overlapping sibling writer -> one rendered page through Chrome.
// Expectations come from that ruling and office-preview-spec.md AD-4, not
// from observing the unfixed implementation. No numeric input boundary is
// changed by this fix. The only fake is the existing process-edge Chrome
// double; Service, authority enumeration, resolver, renderer and pipe launch
// remain real. Linux is required by that double's existing fd 3/4 transport.
// Real Chrome/Office layout, macOS/Windows certification, concurrent folder
// replacement, GREEN and mutation probes are deferred to independent CHECK.

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/tests/officepreview"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type ad4ChromeFixture struct {
	service  *preview.Service
	settings *config.Config
	root     string
	resource string
	starts   string
	cdpLog   string
}

// ad4ManagedLayoutIsRuntimeTier says whether the managed-download layout is a
// place the runtime looks for Chrome on this machine. Chrome-for-testing ships
// a Linux build for amd64 only (browser installer.go::cftPlatform refuses
// linux/arm64). A fixed platform fact, independent of the product, so a break
// of managed discovery on amd64 still fails these tests.
func ad4ManagedLayoutIsRuntimeTier() bool {
	return runtime.GOOS == "linux" && runtime.GOARCH == "amd64"
}

func ad4BuildChromeDouble(t *testing.T) string {
	t.Helper()
	cwd, err := os.Getwd()
	require.NoError(t, err)
	source := filepath.Join(cwd, "..", "tools", "browser", "testdata", "fakechrome_office")
	bin := filepath.Join(t.TempDir(), "chrome-double")
	// Like buildOfficeDouble in the existing browser tests, compile the
	// checked-out process-edge fixture within the outer heavy test job. This
	// starts no second test process and acquires no second heavy-job slot.
	cmd := exec.Command("go", "build", "-p", "1", "-o", bin, source)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, buildErr := cmd.CombinedOutput()
	require.NoError(t, buildErr, "building the existing Chrome double failed:\n%s", out)
	return bin
}

func ad4NewChromeFixture(t *testing.T, double string) ad4ChromeFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	t.Setenv("OMNIPUS_BROWSER_FORCE_MANAGED", "1")
	base := officepreview.OwnRoot(t)
	base, err := filepath.EvalSymlinks(base)
	require.NoError(t, err)
	profile := filepath.Join(base, "browser", "profiles", "default")
	install := browser.InstallRootForProfileDir(profile)
	// Same managed Linux layout/version as the existing Office Chrome
	// integration fixture. It is preinstalled: no download or paid call.
	root := filepath.Join(install, "131.0.6778.108", "chrome-linux64")
	require.NoError(t, os.MkdirAll(root, 0o700))
	bin := filepath.Join(root, "chrome-double")
	data, err := os.ReadFile(double)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(bin, data, 0o700))
	starts := filepath.Join(home, "chrome-executions.log")
	require.NoError(t, os.WriteFile(starts, []byte{}, 0o600))
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
	// Record EVERY invocation, including --version, before exec. A missing
	// CDP transcript alone would not prove Chrome had never been started.
	wrapper := "#!/bin/sh\nset -eu\nprintf '%s\\n' \"${1-}\" >> " + quote(starts) + "\nexec " + quote(bin) + " \"$@\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "chrome"), []byte(wrapper), 0o700))
	cdpLog := filepath.Join(home, "chrome-cdp.log")
	script, err := json.Marshal(map[string]any{
		"log": cdpLog, "hostPage": true, "format": "xlsx", "pages": 1, "validateZip": true,
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, "fakechrome.script.json"), script, 0o600))
	resource := filepath.Join(root, "unhashed-resource.txt")
	require.NoError(t, os.WriteFile(resource, []byte("original resource"), 0o600))

	settings := &config.Config{}
	settings.Tools.Browser.ProfileDir = profile
	if !ad4ManagedLayoutIsRuntimeTier() {
		// Chrome-for-testing has no linux/arm64 build, so the runtime never
		// scans the managed layout there. Point the documented
		// tools.browser.exec_path at the same wrapper in the same folder: the
		// program folder under test (root) and every assertion stay the same.
		settings.Tools.Browser.ExecPath = filepath.Join(root, "chrome")
	}
	previous := preview.Shared()
	t.Cleanup(func() { preview.SetShared(previous) })
	service, _, err := preview.StartGateway(home, preview.WriteAuthority{
		Config: func() *config.Config { return settings },
	})
	require.NoError(t, err)
	host := http.FileServer(http.FS(fstest.MapFS{
		"office-render.html": &fstest.MapFile{Data: []byte("<!doctype html><title>Office render fixture</title>")},
	}))
	preview.AD4InstallOfficeRendererForTest(t, browser.NewOfficeRenderer(
		func() (browser.BrowserConfig, error) { return browser.OfficeRenderBrowserConfig(settings) }, host,
	))
	return ad4ChromeFixture{service: service, settings: settings, root: root, resource: resource, starts: starts, cdpLog: cdpLog}
}

func ad4PreviewWorkbook(t *testing.T, f ad4ChromeFixture, caller []component.WriteRoot) (*preview.Result, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	adm, err := f.service.Admit(ctx, true)
	require.NoError(t, err)
	defer adm.Release()
	return f.service.Preview(ctx, adm, preview.Request{
		Name: "program-check.xlsx", Ext: ".xlsx", Data: officepreview.StaleWorkbook(t), Default: true,
		CallerWriteRoots: caller,
	})
}

func TestOfficeChromeProgramCheck_RefusesWriterBeforeStartingChrome(t *testing.T) {
	double := ad4BuildChromeDouble(t)
	for _, source := range []string{"configured_writer", "calling_turn_writer"} {
		t.Run(source, func(t *testing.T) {
			f := ad4NewChromeFixture(t, double)
			var caller []component.WriteRoot
			grant := "this agent's work folder"
			if source == "configured_writer" {
				pattern := "^" + regexp.QuoteMeta(f.root) + "(?:/|$)"
				// Add the authority AFTER service startup, as a reload would:
				// startup-only checking cannot satisfy the per-start rule.
				f.settings.Tools.AllowWritePaths = []string{pattern}
				securityWrite(t, t.TempDir(), f.resource, pattern)
				grant = "operator write allowance " + pattern
			} else {
				securityWrite(t, f.root, f.resource)
				caller = preview.TurnWriteRoots(fspolicy.FSPolicy{WorkDir: f.root})
			}
			res, err := ad4PreviewWorkbook(t, f, caller)
			starts, readErr := os.ReadFile(f.starts)
			require.NoError(t, readErr)
			assert.Equal(t, "", string(starts), "AD-4 shape 1: a writer to Chrome's program folder must prevent EVERY executable invocation, including --version; actual starts: %q", starts)
			assert.Nil(t, res, "AD-4: refusal is not a successful text-only preview")
			preview.AD4AssertChromeWriterRefusal(t, err, grant)
		})
	}
}

func TestOfficeChromeProgramCheck_NonOverlappingWriterStillRenders(t *testing.T) {
	f := ad4NewChromeFixture(t, ad4BuildChromeDouble(t))
	// Boundary control: a sibling with the same textual prefix is not an
	// ancestor or descendant. A blanket refusal (or prefix-only overlap
	// check) must not manufacture a passing security test.
	sibling := f.root + "-sibling"
	require.NoError(t, os.MkdirAll(sibling, 0o700))
	target := filepath.Join(sibling, "resource.txt")
	pattern := "^" + regexp.QuoteMeta(sibling) + "(?:/|$)"
	f.settings.Tools.AllowWritePaths = []string{pattern}
	securityWrite(t, t.TempDir(), target, pattern)
	res, err := ad4PreviewWorkbook(t, f, nil)
	require.NoError(t, err)
	require.NotNil(t, res)
	require.Equal(t, "rendered", res.Validity)
	require.Empty(t, res.RenderReason)
	require.Equal(t, 1, res.PageCount, "the process-edge host fixture draws exactly one sheet")
	require.Equal(t, 1, res.First)
	require.Equal(t, 1, res.Last)
	require.Len(t, res.Pages, 1)
	require.Equal(t, 1, res.Pages[0].Number)
	picture, err := png.Decode(bytes.NewReader(res.Pages[0].PNG))
	require.NoError(t, err, "the real renderer must deliver a decodable picture")
	require.Equal(t, 2, picture.Bounds().Dx(), "the existing Chrome double supplies a 2 by 2 PNG")
	require.Equal(t, 2, picture.Bounds().Dy())
	starts, err := os.ReadFile(f.starts)
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(starts), "--remote-debugging-pipe\n"), "instrument control: the execution recorder must see the one real Chrome pipe launch")
	transcript, err := os.ReadFile(f.cdpLog)
	require.NoError(t, err)
	require.Contains(t, string(transcript), "recv Fetch.fulfillRequest", "the real Office renderer must answer the intercepted host-page request")
	require.Equal(t, 1, strings.Count(string(transcript), "recv Page.captureScreenshot "), "the picture must come through the actual renderer's CDP exchange")
}
