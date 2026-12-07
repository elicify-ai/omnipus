//go:build linux

package browser

// AD-4 ta8: oracles are the round-4 CHECK survivors F1/M07 and F2/M06
// (security-private 2026-12-05-teamc-ad4-r4-mutants.md, "Survivors"), the
// round-3 review's whole-app promise (R3-F1, E9) and the documented
// chromeBundleRoot/chromeProgramRoots contract — not observed implementation
// output.
// R8-T1 (F1/M07): the writer check covers the WHOLE .app bundle in any
// letter case. An agent whose only authority is a folder under the app root
// but outside Contents (the CHECK's Chrome.APP/OtherResources) must be
// refused before any program start; a writer outside the app still renders
// and the launch seam receives exactly the pinned absolute executable
// (round-2 F1 contract).
// R8-T2 (F2/M06): ".app" is a bundle suffix — the exact extension, any
// letter case — never a substring of a longer name. A normal folder
// Chrome.app.backup is not a bundle: the executable's own folder stays the
// covered root, so a writer on its Contents/Frameworks sibling must NOT be
// refused (the preview renders). The writer-covering-the-executable-folder
// control keeps this pair from passing by refusing everything; the render
// case keeps it from passing by refusing nothing.
// Real service/authorities/file tools/resolver/check; Chrome is the existing
// process-edge double; the launch seam stops refusal/seam cases at the
// external edge while the render controls really launch. No parallelism:
// these tests own cwd, PATH, observer and preview renderer. The mutation
// sweep beyond the two named survivors, native macOS case-insensitive-volume
// behaviour and exact-cut CI are not covered here.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOfficeChromeProgramCheck_AppRootWriterOutsideContentsRefused(t *testing.T) {
	double := ad4ParentBuildDouble(t)

	t.Run("writer_on_OtherResources_outside_Contents_refused", func(t *testing.T) {
		f, r := ad4SurvivorFixture(t, double)
		base := t.TempDir()
		macOS, _, marker, _ := ad4BundleFixture(t, f, double, base, "Chrome.APP")
		other := filepath.Join(base, "Chrome.APP", "OtherResources")
		require.NoError(t, os.MkdirAll(other, 0o700))
		caller := ad4SurvivorWriter(t, other)
		// Instrument control: the granted authority is really bounded to the
		// app-root resource folder — it can write neither the executable nor
		// anything outside the app, so the expected refusal is whole-app
		// coverage, not an all-folders grant.
		ad4SurvivorSafeFromWriter(t, other, filepath.Join(macOS, "chrome"))
		outside := filepath.Join(t.TempDir(), "outside-the-app.txt")
		require.NoError(t, os.WriteFile(outside, []byte("before"), 0o600))
		ad4SurvivorSafeFromWriter(t, other, outside)
		t.Chdir(macOS)                // The writer sits inside the bundle it can write.
		t.Setenv("PATH", t.TempDir()) // Exclusive: no host Chrome candidates.
		f.settings.Tools.Browser.ExecPath = "chrome"
		f.settings.Tools.Browser.TrustPathChrome = false
		var launches []string
		stoppedAtEdge := errors.New("test stopped at the external launch edge")
		r.launch = func(_ context.Context, path string, _ pipeLaunchConfig) (*pipeLaunchResult, error) {
			launches = append(launches, path)
			return nil, stoppedAtEdge
		}
		res, err := ad4ParentPreview(t, f, caller)
		require.Empty(t, launches,
			"F1/M07: the whole Chrome.APP app is the covered root, not only its Contents; a writer on an app-root folder outside Contents must be refused before the launch edge")
		assert.Equal(t, []string{}, f.starts.snapshot(),
			"F1/M07: the configured path never probes; refusal must precede every program start")
		ad4ParentRequireRefusal(t, res, err, "this agent's work folder")
		ad4SurvivorAbsent(t, marker)
	})

	t.Run("allowed_writer_outside_app_renders", func(t *testing.T) {
		f, _ := ad4SurvivorFixture(t, double)
		base := t.TempDir()
		macOS, _, marker, _ := ad4BundleFixture(t, f, double, base, "Chrome.APP")
		elsewhere := t.TempDir()
		caller := ad4SurvivorWriter(t, elsewhere)
		// The writer cannot write the bundle executable: no coverage, no refusal.
		ad4SurvivorSafeFromWriter(t, elsewhere, filepath.Join(macOS, "chrome"))
		t.Chdir(macOS)
		t.Setenv("PATH", t.TempDir())
		f.settings.Tools.Browser.ExecPath = "chrome"
		f.settings.Tools.Browser.TrustPathChrome = false
		res, err := ad4ParentPreview(t, f, caller)
		ad4ParentRequireRendered(t, res, err)
		require.Equal(t, []string{"launch"}, f.starts.snapshot(),
			"allowed control: the whole-app root never over-refuses a writer outside the app; the configured path launches once without a probe")
		ad4SurvivorMarker(t, marker, "--remote-debugging-pipe\n")
	})

	t.Run("allowed_writer_outside_app_launches_pinned_absolute", func(t *testing.T) {
		f, r := ad4SurvivorFixture(t, double)
		base := t.TempDir()
		macOS, exe, _, _ := ad4BundleFixture(t, f, double, base, "Chrome.APP")
		elsewhere := t.TempDir()
		caller := ad4SurvivorWriter(t, elsewhere)
		t.Chdir(macOS)
		t.Setenv("PATH", t.TempDir())
		f.settings.Tools.Browser.ExecPath = "chrome"
		f.settings.Tools.Browser.TrustPathChrome = false
		var launches []string
		stoppedAtEdge := errors.New("test stopped at the external launch edge")
		r.launch = func(_ context.Context, path string, _ pipeLaunchConfig) (*pipeLaunchResult, error) {
			launches = append(launches, path)
			return nil, stoppedAtEdge
		}
		// The seam stops before CDP; the Service's fallback representation of
		// that launch failure is not this oracle (SurvivorF1AbsoluteLaunchPath).
		_, _ = ad4ParentPreview(t, f, caller)
		require.Equal(t, []string{exe}, launches,
			"allowed control: without whole-app coverage the launch edge receives exactly the absolutized checked executable")
		assert.Equal(t, []string{}, f.starts.snapshot(),
			"allowed control: the configured path launches without a probe")
	})
}

func TestOfficeChromeProgramCheck_NonBundleBackupFolderWriterAllowed(t *testing.T) {
	double := ad4ParentBuildDouble(t)

	t.Run("dot_app_inside_longer_name_is_not_a_bundle", func(t *testing.T) {
		f, _ := ad4SurvivorFixture(t, double)
		base := t.TempDir()
		// The CHECK's F2/M06 counterexample: a NORMAL folder whose name merely
		// contains ".app". chromeBundleRoot's contract: the nearest enclosing
		// ".app" folder — the exact extension, any letter case — else the
		// executable's own folder. Chrome.app.backup is not an .app folder, so
		// the MacOS folder stays the covered root and the Contents/Frameworks
		// writer must NOT be refused.
		macOS, _, marker, frameworks := ad4BundleFixture(t, f, double, base, "Chrome.app.backup")
		caller := ad4SurvivorWriter(t, frameworks)
		// The writer cannot write the executable: the expected render is real
		// non-coverage, not an authority that secretly spans the program root.
		ad4SurvivorSafeFromWriter(t, frameworks, filepath.Join(macOS, "chrome"))
		t.Chdir(macOS)
		t.Setenv("PATH", t.TempDir())
		f.settings.Tools.Browser.ExecPath = "chrome"
		f.settings.Tools.Browser.TrustPathChrome = false
		res, err := ad4ParentPreview(t, f, caller)
		ad4ParentRequireRendered(t, res, err)
		require.Equal(t, []string{"launch"}, f.starts.snapshot(),
			"F2/M06: .app inside a longer folder name is not a bundle suffix; the exact-extension rule keeps the executable's own folder as the covered root, so the Frameworks writer must not over-refuse")
		ad4SurvivorMarker(t, marker, "--remote-debugging-pipe\n")
	})

	t.Run("writer_covering_executable_folder_refused", func(t *testing.T) {
		f, r := ad4SurvivorFixture(t, double)
		base := t.TempDir()
		macOS, _, marker, frameworks := ad4BundleFixture(t, f, double, base, "Chrome.app.backup")
		caller := ad4SurvivorWriter(t, macOS) // The executable's own folder: always a covered program root.
		// Instrument control: the authority is bounded to the MacOS folder — it
		// cannot write the sibling folder, so the expected refusal is coverage
		// of the program root, not an all-folders grant.
		outside := filepath.Join(frameworks, "outside-the-program-root.txt")
		require.NoError(t, os.WriteFile(outside, []byte("before"), 0o600))
		ad4SurvivorSafeFromWriter(t, macOS, outside)
		t.Chdir(macOS)
		t.Setenv("PATH", t.TempDir())
		f.settings.Tools.Browser.ExecPath = "chrome"
		f.settings.Tools.Browser.TrustPathChrome = false
		var launches []string
		stoppedAtEdge := errors.New("test stopped at the external launch edge")
		r.launch = func(_ context.Context, path string, _ pipeLaunchConfig) (*pipeLaunchResult, error) {
			launches = append(launches, path)
			return nil, stoppedAtEdge
		}
		res, err := ad4ParentPreview(t, f, caller)
		require.Empty(t, launches,
			"refused control: the executable's own folder is always a covered root; without this case the pair could pass by refusing nothing")
		assert.Equal(t, []string{}, f.starts.snapshot(),
			"refused control: the configured path never probes; refusal must precede every program start")
		ad4ParentRequireRefusal(t, res, err, "this agent's work folder")
		ad4SurvivorAbsent(t, marker)
	})
}
