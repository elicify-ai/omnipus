//go:build linux

package component_test

// T-130 (c) — office-preview spec §3.9 (2026-11-21, founder decision OF;
// FR-067, behavior B-90): EACH shipped own-folder shape is accepted when the
// registration's program path is set explicitly (the RegisterOptions
// program field, spec §3.9 OF-3): P = T/usr (the deb/rpm shape),
// T/usr/local (installer default and Docker) and T/home/u/.local (the
// per-user installer shape), with the fixture at <OWN>/pdfium-custom, and a
// dotted name (<OWN>/./pdfium-dotted) is accepted (as-given, cleaned).
//
// Oracles are the spec sentence above, never the code. RED status per the
// spec's T-130 note: (c) is a GUARD row — it passes before and after §3.9
// and guards against over-refusal; no false RED is claimed.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/stretchr/testify/require"
)

func TestT130_EachOwnFolderShapeAccepted(t *testing.T) {
	t130 := t.TempDir()
	for _, shape := range []struct {
		name string
		bin  string
	}{
		{"deb", filepath.Join(t130, "usr", "bin", "omnipus")},
		{"installer-default-docker", filepath.Join(t130, "usr", "local", "bin", "omnipus")},
		{"per-user-installer", filepath.Join(t130, "home", "u", ".local", "bin", "omnipus")},
	} {
		t.Run(shape.name, func(t *testing.T) {
			// P/bin/omnipus must exist for dir(E) to resolve; a copy of the
			// test binary is never executed here, it only names the program
			// path.
			require.NoError(t, os.MkdirAll(filepath.Dir(shape.bin), 0o755))
			raw, rawErr := os.ReadFile(mustTestBinary(t))
			require.NoError(t, rawErr)
			require.NoError(t, os.WriteFile(shape.bin, raw, 0o755))
			own := filepath.Clean(filepath.Join(filepath.Dir(shape.bin), "..", "share", "omnipus"))
			require.NoError(t, os.MkdirAll(own, 0o755))
			t.Cleanup(func() { _ = os.RemoveAll(own) })
			home := t.TempDir()

			// Renderer at <OWN>/pdfium-custom: accepted.
			rendererRoot := filepath.Join(own, "pdfium-custom")
			t130RendererFixture(t, rendererRoot)
			manifest, err := component.RegisterRenderer(component.RegisterOptions{
				Home: home, Folder: rendererRoot, Operator: "t130c", GOOS: "linux", Program: shape.bin,
			})
			require.NoError(t, err, "T-130(c): the %s shape accepts a renderer inside its own folder", shape.name)
			require.NotNil(t, manifest)
			require.Equal(t, filepath.Clean(rendererRoot), filepath.Clean(manifest.Root))

			// The same shape of folder named with a dot: accepted as given,
			// cleaned.
			dottedRoot := filepath.Join(own, "pdfium-dotted")
			t130RendererFixture(t, dottedRoot)
			manifest, err = component.RegisterRenderer(component.RegisterOptions{
				Home: home, Folder: own + string(filepath.Separator) + "." + string(filepath.Separator) + "pdfium-dotted",
				Operator: "t130c", GOOS: "linux", Program: shape.bin,
			})
			require.NoError(t, err, "T-130(c): a dotted name for a folder inside own is accepted")
			require.NotNil(t, manifest)
			require.Equal(t, filepath.Clean(dottedRoot), filepath.Clean(manifest.Root),
				"T-130(c): the dotted name resolves to the same cleaned root")
		})
	}
}

// mustTestBinary returns the running test binary's resolved path.
func mustTestBinary(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	require.NoError(t, err)
	resolved, err := filepath.EvalSymlinks(self)
	require.NoError(t, err)
	return resolved
}
