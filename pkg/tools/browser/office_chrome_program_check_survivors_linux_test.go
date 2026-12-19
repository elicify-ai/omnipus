//go:build linux

package browser

// AD-4 ta6: oracles are the private security-lead F1/F3 table (2026-12-05)
// and developer-report-3 TEST-AUTHOR NEEDS, not observed implementation output.
// Real service/authorities/resolver/check/launcher/CDP; only Chrome and its
// page are the existing process-edge double. F1 also observes the existing
// launch seam, complemented by a real-launch, two-executable reproduction.
// No parallelism: these tests own cwd, PATH, observer and preview renderer.
// M04/M18/M19, native platforms and atomic check-to-start races are not covered.
// Requested COPY probes/local GREEN do not constitute independent CHECK.

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/fstest"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ad4SurvivorFixture(t *testing.T, double string) (ad4ParentFixture, *OfficeRenderer) {
	t.Helper()
	f := ad4ParentNewFixture(t, double)
	// Keep package discovery in test-owned storage, never the runner's install.
	withPackageChromeRoot(t, filepath.Join(t.TempDir(), "absent-package"))
	host := http.FileServer(http.FS(fstest.MapFS{
		"office-render.html": &fstest.MapFile{Data: []byte("<!doctype html><title>Office renderer fixture</title>")},
	}))
	r := NewOfficeRenderer(func() (BrowserConfig, error) {
		return OfficeRenderBrowserConfig(f.settings)
	}, host)
	// The serial parent fixture owns installation and cleanup of the renderer.
	preview.SetOfficeRenderer(r)
	return f, r
}

func ad4SurvivorChrome(t *testing.T, f ad4ParentFixture, root, name string) (exe, marker string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(root, 0o700))
	for _, file := range []string{"chrome-double", "fakechrome.script.json"} {
		data, err := os.ReadFile(filepath.Join(f.root, file))
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(root, file), data, 0o700))
	}
	exe, marker = filepath.Join(root, name), filepath.Join(root, "execution-marker")
	wrapper := "#!/bin/sh\nset -eu\nprintf '%s\\n' \"${1-}\" >> " + ad4ParentQuote(marker) +
		"\nexec " + ad4ParentQuote(filepath.Join(root, "chrome-double")) + " \"$@\"\n"
	require.NoError(t, os.WriteFile(exe, []byte(wrapper), 0o700))
	ad4SurvivorAbsent(t, marker)
	return exe, marker
}

func ad4SurvivorAbsent(t *testing.T, path string) {
	t.Helper()
	_, err := os.Stat(path)
	require.ErrorIs(t, err, os.ErrNotExist, "the other executable must not have run: %s", path)
}

func ad4SurvivorMarker(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err, "positive execution control must create its marker")
	require.Equal(t, want, string(data))
}

func ad4SurvivorWriter(t *testing.T, root string) []component.WriteRoot {
	t.Helper()
	ad4ParentWrite(t, tools.WithAgentID(context.Background(), "survivor-writer"),
		root, filepath.Join(root, "authority-proof"))
	return preview.TurnWriteRoots(fspolicy.FSPolicy{WorkDir: root})
}

func ad4SurvivorSafeFromWriter(t *testing.T, writer, safeFile string) {
	t.Helper()
	before, err := os.ReadFile(safeFile)
	require.NoError(t, err)
	ctx := tools.WithAgentID(context.Background(), "survivor-writer")
	denied := tools.NewWriteFileTool(writer, true, nil).Execute(ctx, map[string]any{
		"path": safeFile, "content": "must not write the safe program", "overwrite": true,
	})
	require.True(t, denied.IsError)
	require.ErrorIs(t, denied.Err, tools.ErrOutsideScope)
	after, err := os.ReadFile(safeFile)
	require.NoError(t, err)
	require.Equal(t, before, after)
}

func ad4SurvivorPATH(t *testing.T, f ad4ParentFixture, dir string) {
	t.Helper()
	t.Setenv("PATH", dir) // Absolute and exclusive: no host Chrome candidates.
	t.Setenv("OMNIPUS_BROWSER_FORCE_MANAGED", "0")
	f.settings.Tools.Browser.ExecPath = ""
	f.settings.Tools.Browser.TrustPathChrome = true
	f.settings.Tools.Browser.PreferPackaged = false
}

func TestOfficeChromeProgramCheck_SurvivorF1AbsoluteLaunchPath(t *testing.T) {
	double := ad4ParentBuildDouble(t)
	for _, state := range []string{"safe_A_writable_PATH_B", "writer_covers_A", "safe_A_no_PATH_B"} {
		t.Run(state, func(t *testing.T) {
			f, r := ad4SurvivorFixture(t, double)
			exeA, markerA := ad4SurvivorChrome(t, f, f.root, "chrome")
			pathB := t.TempDir()
			var markerB string
			var caller []component.WriteRoot
			if state != "safe_A_no_PATH_B" {
				exeB, marker := ad4SurvivorChrome(t, f, pathB, "chrome")
				markerB = marker
				a, err := os.Stat(exeA)
				require.NoError(t, err)
				b, err := os.Stat(exeB)
				require.NoError(t, err)
				require.False(t, os.SameFile(a, b), "F1 needs two different executables")
				caller = ad4SurvivorWriter(t, pathB)
				ad4SurvivorSafeFromWriter(t, pathB, exeA)
			}
			if state == "writer_covers_A" {
				caller = ad4SurvivorWriter(t, f.root)
			}
			t.Chdir(f.root) // Only after the process-edge double has been built.
			t.Setenv("PATH", pathB)
			f.settings.Tools.Browser.ExecPath = "chrome"
			f.settings.Tools.Browser.TrustPathChrome = false
			var launches []string
			stoppedAtEdge := errors.New("test stopped at the external launch edge")
			r.launch = func(_ context.Context, path string, _ pipeLaunchConfig) (*pipeLaunchResult, error) {
				launches = append(launches, path)
				return nil, stoppedAtEdge
			}
			res, err := ad4ParentPreview(t, f, caller)
			if state == "writer_covers_A" {
				require.Empty(t, launches, "covered cwd must refuse before the launch edge")
				ad4ParentRequireRefusal(t, res, err, "this agent's work folder")
			} else {
				// The seam stops before CDP. Its received argument, not the
				// service's unrelated fallback representation, is this oracle.
				require.Equal(t, []string{exeA}, launches, "F1: launch exactly the absolute checked A/chrome, never the bare name")
			}
			require.Equal(t, []string{}, f.starts.snapshot(), "configured override must not probe; seam performs no real launch")
			ad4SurvivorAbsent(t, markerA)
			if markerB != "" {
				ad4SurvivorAbsent(t, markerB)
			}
		})
	}
}

func TestOfficeChromeProgramCheck_SurvivorF1RealLaunchPinned(t *testing.T) {
	double := ad4ParentBuildDouble(t)
	f, _ := ad4SurvivorFixture(t, double)
	exeA, markerA := ad4SurvivorChrome(t, f, f.root, "chrome")
	pathB := t.TempDir()
	_, markerB := ad4SurvivorChrome(t, f, pathB, "chrome")
	caller := ad4SurvivorWriter(t, pathB)
	ad4SurvivorSafeFromWriter(t, pathB, exeA)
	t.Chdir(f.root)
	t.Setenv("PATH", pathB)
	f.settings.Tools.Browser.ExecPath = "chrome"
	f.settings.Tools.Browser.TrustPathChrome = false
	res, err := ad4ParentPreview(t, f, caller)
	ad4ParentRequireRendered(t, res, err)
	require.Equal(t, []string{"launch"}, f.starts.snapshot(), "configured path launches once, without a version probe")
	// Test the unsafe marker first so the unfixed two-file bypass is explicit.
	ad4SurvivorAbsent(t, markerB)
	ad4SurvivorMarker(t, markerA, "--remote-debugging-pipe\n")
}

func TestOfficeChromeProgramCheck_SurvivorM03SymlinkTarget(t *testing.T) {
	double := ad4ParentBuildDouble(t)
	for _, covered := range []bool{false, true} {
		name := "safe_target"
		if covered {
			name = "writer_covered_target"
		}
		t.Run(name, func(t *testing.T) {
			f, _ := ad4SurvivorFixture(t, double)
			alias := t.TempDir()
			target := filepath.Join(f.root, "chrome")
			require.NoError(t, os.Symlink(target, filepath.Join(alias, "google-chrome")))
			ad4SurvivorPATH(t, f, alias)
			var caller []component.WriteRoot
			if covered {
				caller = ad4SurvivorWriter(t, f.root)
				aliasControl := filepath.Join(alias, "authority-outside-target")
				require.NoError(t, os.WriteFile(aliasControl, []byte("safe alias folder"), 0o600))
				ad4SurvivorSafeFromWriter(t, f.root, aliasControl)
			}
			res, err := ad4ParentPreview(t, f, caller)
			if covered {
				assert.Equal(t, []string{}, f.starts.snapshot(), "M03: even the symlink's version probe must not start")
				ad4ParentRequireRefusal(t, res, err, "this agent's work folder")
			} else {
				ad4ParentRequireRendered(t, res, err)
				require.Equal(t, []string{"probe", "launch"}, f.starts.snapshot())
			}
		})
	}
}

func TestOfficeChromeProgramCheck_SurvivorM09TrustedPATH(t *testing.T) {
	double := ad4ParentBuildDouble(t)
	for _, covered := range []bool{false, true} {
		name := "safe_candidate"
		if covered {
			name = "writer_covered_candidate"
		}
		t.Run(name, func(t *testing.T) {
			f, _ := ad4SurvivorFixture(t, double)
			path := t.TempDir()
			_, marker := ad4SurvivorChrome(t, f, path, "google-chrome")
			ad4SurvivorPATH(t, f, path)
			var caller []component.WriteRoot
			if covered {
				caller = ad4SurvivorWriter(t, path)
			}
			res, err := ad4ParentPreview(t, f, caller)
			if covered {
				assert.Equal(t, []string{}, f.starts.snapshot(), "M09: launch recheck is too late to protect the PATH probe")
				ad4ParentRequireRefusal(t, res, err, "this agent's work folder")
				ad4SurvivorAbsent(t, marker)
			} else {
				ad4ParentRequireRendered(t, res, err)
				require.Equal(t, []string{"probe", "launch"}, f.starts.snapshot())
				ad4SurvivorMarker(t, marker, "--version\n--remote-debugging-pipe\n")
			}
		})
	}
}

func TestOfficeChromeProgramCheck_SurvivorM10NoFallbackAfterRefusal(t *testing.T) {
	double := ad4ParentBuildDouble(t)
	for _, candidate := range []bool{false, true} {
		name := "safe_fallback_is_usable"
		if candidate {
			name = "unsafe_PATH_refusal_is_final"
		}
		t.Run(name, func(t *testing.T) {
			if !candidate && runtime.GOOS == "linux" && runtime.GOARCH == "arm64" {
				t.Skip("does not apply on linux/arm64: the version check runs only for a downloaded Chrome and there is no downloadable Chrome build for linux/arm64; #2131, review by 20 Dec 2026 (founder 6 Dec 2026)")
			}
			f, _ := ad4SurvivorFixture(t, double)
			_, fallbackMarker := ad4SurvivorChrome(t, f, f.root, "chrome")
			path := t.TempDir()
			ad4SurvivorPATH(t, f, path)
			var caller []component.WriteRoot
			var candidateMarker string
			if candidate {
				_, candidateMarker = ad4SurvivorChrome(t, f, path, "google-chrome")
				caller = ad4SurvivorWriter(t, path)
				ad4SurvivorSafeFromWriter(t, path, filepath.Join(f.root, "chrome"))
			}
			res, err := ad4ParentPreview(t, f, caller)
			if candidate {
				assert.Equal(t, []string{}, f.starts.snapshot(), "M10: neither refused candidate nor safe fallback may start")
				ad4ParentRequireRefusal(t, res, err, "this agent's work folder")
				ad4SurvivorAbsent(t, candidateMarker)
				ad4SurvivorAbsent(t, fallbackMarker)
			} else {
				ad4ParentRequireRendered(t, res, err)
				require.Equal(t, []string{"probe", "launch"}, f.starts.snapshot())
				ad4SurvivorMarker(t, fallbackMarker, "--version\n--remote-debugging-pipe\n")
			}
		})
	}
}

func TestOfficeChromeProgramCheck_SurvivorM11RefusalNotCached(t *testing.T) {
	if runtime.GOOS == "linux" && runtime.GOARCH == "arm64" {
		t.Skip("does not apply on linux/arm64: the version check runs only for a downloaded Chrome and there is no downloadable Chrome build for linux/arm64; #2131, review by 20 Dec 2026 (founder 6 Dec 2026)")
	}
	double := ad4ParentBuildDouble(t)
	f, r := ad4SurvivorFixture(t, double)
	caller, grant := ad4ParentGrantWriter(t, f, "configured_writer")
	res, err := ad4ParentPreview(t, f, caller)
	ad4ParentRequireRefusal(t, res, err, grant)
	require.Equal(t, []string{}, f.starts.snapshot())
	r.execPath.mu.Lock()
	failErr, failUntil, failPath, success := r.execPath.failErr, r.execPath.failUntil, r.execPath.failPath, r.execPath.success
	r.execPath.mu.Unlock()
	// All fields must be empty immediately. Retry alone cannot kill M11:
	// its regular-file failPath is evicted on retry even with this bug.
	assert.Nil(t, failErr, "M11: an authority refusal is not a cacheable resolution failure")
	assert.True(t, failUntil.IsZero(), "M11: no negative-cache deadline after refusal")
	assert.Equal(t, "", failPath, "M11: no refused executable stored in the failure cache")
	assert.Equal(t, "", success, "the refused probe did not resolve an approved executable")
	f.settings.Tools.AllowWritePaths = nil // Revoke the actual configured grant.
	res, err = ad4ParentPreview(t, f, nil) // SAME renderer; no manual cache reset.
	ad4ParentRequireRendered(t, res, err)
	require.Equal(t, []string{"probe", "launch"}, f.starts.snapshot(), "revocation permits a fresh probe and launch")
}
