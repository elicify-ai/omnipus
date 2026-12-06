//go:build linux

package browser

// AD-4 ta7: oracles are the private security-lead round-3 findings R3-F1 and
// R3-F2 (2026-12-05), not observed implementation output.
// R3-F1 (CWE-178): a Chrome .app bundle spelled with a mixed-case suffix
// (Chrome.APP, Chrome.App) must widen the writer check to the whole bundle,
// so an agent whose authority covers a sibling folder below Contents (the
// review's Contents/Frameworks) is refused exactly like the lowercase .app
// case — on the explicit path and on a symlinked PATH entry, both
// chromeBundleRoot branches. Allowed control: a writer outside the bundle
// must still render.
// R3-F2 (C1 regression): the final start check must see the absolutized
// executable. With the working folder inside Chrome.app/Contents/MacOS and
// the bare configured name "chrome" (review counterexample E7), a check that
// runs before filepath.Abs sees only the MacOS folder, misses the sibling
// writer and launches anyway; the pinned-absolute launch control preserves
// the round-2 F1 contract.
// Real service/authorities/file tools/resolver/check/launcher seam; Chrome
// is the existing process-edge double. No parallelism: these tests own cwd,
// PATH, observer and preview renderer. Native macOS case-insensitive-volume
// behaviour (W3) and the beyond-brief mutation sweep are not covered here.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ad4BundleFixture lays out a synthetic macOS app bundle under base:
// <base>/<bundle>/Contents/MacOS holds the process-edge double as "chrome".
// It returns the MacOS folder, the executable's absolute path, its execution
// marker and the Contents/Frameworks sibling folder the R3 findings write to.
func ad4BundleFixture(t *testing.T, f ad4ParentFixture, double, base, bundle string) (macOS, exe, marker, frameworks string) {
	t.Helper()
	macOS = filepath.Join(base, bundle, "Contents", "MacOS")
	exe, marker = ad4SurvivorChrome(t, f, macOS, "chrome")
	frameworks = filepath.Join(base, bundle, "Contents", "Frameworks")
	require.NoError(t, os.MkdirAll(frameworks, 0o700))
	return macOS, exe, marker, frameworks
}

func TestOfficeChromeProgramCheck_MixedCaseBundleWriterRefused(t *testing.T) {
	double := ad4ParentBuildDouble(t)
	// R3-F1 names Chrome.APP and Chrome.App; the lowercase case is the
	// established behaviour the mixed cases must be refused exactly like.
	for _, variant := range []struct{ name, bundle string }{
		{"lowercase_app_baseline", "Chrome.app"},
		{"upper_APP", "Chrome.APP"},
		{"title_App", "Chrome.App"},
	} {
		t.Run(variant.name, func(t *testing.T) {
			f, r := ad4SurvivorFixture(t, double)
			base := t.TempDir()
			macOS, _, marker, frameworks := ad4BundleFixture(t, f, double, base, variant.bundle)
			caller := ad4SurvivorWriter(t, frameworks)
			if variant.name == "upper_APP" {
				// Instrument control: the granted authority is really bounded
				// to the sibling folder — it cannot write outside the bundle,
				// so the expected refusal is coverage, not an all-folders grant.
				outside := filepath.Join(t.TempDir(), "outside-the-bundle.txt")
				require.NoError(t, os.WriteFile(outside, []byte("before"), 0o600))
				ad4SurvivorSafeFromWriter(t, frameworks, outside)
			}
			t.Chdir(macOS)                // The review's writer sits inside the bundle it can write.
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
				"R3-F1: the %s bundle must widen the check to the whole app; the sibling writer must be refused before the launch edge", variant.bundle)
			assert.Equal(t, []string{}, f.starts.snapshot(),
				"R3-F1: the configured path never probes; refusal must precede every program start")
			ad4ParentRequireRefusal(t, res, err, "this agent's work folder")
			ad4SurvivorAbsent(t, marker)
		})
	}

	t.Run("symlink_path_entry_into_upper_APP", func(t *testing.T) {
		f, _ := ad4SurvivorFixture(t, double)
		base := t.TempDir()
		_, exe, marker, frameworks := ad4BundleFixture(t, f, double, base, "Chrome.APP")
		caller := ad4SurvivorWriter(t, frameworks)
		alias := t.TempDir()
		require.NoError(t, os.Symlink(exe, filepath.Join(alias, "google-chrome")))
		ad4SurvivorPATH(t, f, alias)
		res, err := ad4ParentPreview(t, f, caller)
		assert.Equal(t, []string{}, f.starts.snapshot(),
			"R3-F1: the symlink-resolved mixed-case bundle is checked before the PATH probe starts anything")
		ad4ParentRequireRefusal(t, res, err, "this agent's work folder")
		ad4SurvivorAbsent(t, marker)
	})

	t.Run("allowed_writer_outside_renders_upper_APP", func(t *testing.T) {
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
			"allowed control: the mixed-case bundle renders; the configured path launches once without a probe")
		ad4SurvivorMarker(t, marker, "--remote-debugging-pipe\n")
	})
}

func TestOfficeChromeProgramCheck_C1SiblingWriterRefusedUnderBareName(t *testing.T) {
	double := ad4ParentBuildDouble(t)
	t.Run("writer_on_Frameworks_sibling_refused", func(t *testing.T) {
		f, r := ad4SurvivorFixture(t, double)
		base := t.TempDir()
		macOS, _, marker, frameworks := ad4BundleFixture(t, f, double, base, "Chrome.app")
		caller := ad4SurvivorWriter(t, frameworks)
		t.Chdir(macOS) // R3-F2 counterexample: the working folder is inside the bundle.
		t.Setenv("PATH", t.TempDir())
		f.settings.Tools.Browser.ExecPath = "chrome" // The review's bare configured name.
		f.settings.Tools.Browser.TrustPathChrome = false
		var launches []string
		stoppedAtEdge := errors.New("test stopped at the external launch edge")
		r.launch = func(_ context.Context, path string, _ pipeLaunchConfig) (*pipeLaunchResult, error) {
			launches = append(launches, path)
			return nil, stoppedAtEdge
		}
		res, err := ad4ParentPreview(t, f, caller)
		require.Empty(t, launches,
			"R3-F2/C1: the final check must see the absolutized path inside the bundle and refuse before the launch edge; a check on the bare name resolves no bundle and misses the sibling writer")
		assert.Equal(t, []string{}, f.starts.snapshot(),
			"R3-F2/C1: the configured path never probes; refusal must precede every program start")
		ad4ParentRequireRefusal(t, res, err, "this agent's work folder")
		ad4SurvivorAbsent(t, marker)
	})

	t.Run("allowed_writer_elsewhere_launches_pinned_absolute", func(t *testing.T) {
		f, r := ad4SurvivorFixture(t, double)
		base := t.TempDir()
		macOS, exe, _, _ := ad4BundleFixture(t, f, double, base, "Chrome.app")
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
			"allowed control: without bundle coverage the launch edge receives exactly the absolutized checked executable")
		assert.Equal(t, []string{}, f.starts.snapshot(),
			"allowed control: the configured path launches without a probe")
	})
}
