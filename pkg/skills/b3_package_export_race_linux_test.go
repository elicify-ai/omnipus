//go:build linux

package skills

// B3T-02 race rows (#1094 slice B3, spec D3-12 / B3S-04: export reads stay
// inside the skill folder, os.OpenRoot). Each case swaps a path between the
// capture's directory walk and its read, through the CaptureOpenProbe seam,
// and expects the capture to fail with ErrSkillChangedDuringExport: never a
// success, and never bytes from outside the skill folder.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// swapOnOpen runs swap once, the first time the capture is about to read a
// path ending in suffix; it reports whether it ran.
func swapOnOpen(t *testing.T, suffix string, swap func()) func() bool {
	t.Helper()
	ran := false
	prev := CaptureOpenProbe
	CaptureOpenProbe = func(op, path string) {
		if !ran && strings.HasSuffix(filepath.ToSlash(path), suffix) {
			ran = true
			swap()
		}
	}
	t.Cleanup(func() { CaptureOpenProbe = prev })
	return func() bool { return ran }
}

func TestPackageExportRaceSwaps(t *testing.T) {
	const canary = "CANARY_OUTSIDE_RACE"
	setup := func(t *testing.T) (root, dir, outsideDir string) {
		t.Helper()
		root = t.TempDir()
		dir = writeSkillFixture(t, root, "racy")
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "ref"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "ref", "a.md"), []byte("inside"), 0o644))
		outsideDir = t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(outsideDir, "a.md"), []byte(canary), 0o644))
		return root, dir, outsideDir
	}
	check := func(t *testing.T, ran func() bool, c *ExportCapture, err error) {
		t.Helper()
		require.True(t, ran(), "positive control: the swap ran between walk and read")
		require.Error(t, err)
		assert.Nil(t, c)
		assert.True(t, errors.Is(err, ErrSkillChangedDuringExport), "got %v", err)
		assert.NotContains(t, err.Error(), canary)
	}

	t.Run("file replaced by a link to a file outside", func(t *testing.T) {
		root, dir, outsideDir := setup(t)
		target := filepath.Join(dir, "ref", "a.md")
		ran := swapOnOpen(t, "ref/a.md", func() {
			require.NoError(t, os.Remove(target))
			require.NoError(t, os.Symlink(filepath.Join(outsideDir, "a.md"), target))
		})
		c, err := CaptureForExport(root, "racy")
		check(t, ran, c, err)
	})
	t.Run("folder replaced by a link to a folder outside", func(t *testing.T) {
		root, dir, outsideDir := setup(t)
		ref := filepath.Join(dir, "ref")
		ran := swapOnOpen(t, "ref/a.md", func() {
			require.NoError(t, os.Rename(ref, filepath.Join(t.TempDir(), "moved")))
			require.NoError(t, os.Symlink(outsideDir, ref))
		})
		c, err := CaptureForExport(root, "racy")
		check(t, ran, c, err)
	})
	t.Run("file grown by one byte", func(t *testing.T) {
		root, dir, _ := setup(t)
		target := filepath.Join(dir, "ref", "a.md")
		ran := swapOnOpen(t, "ref/a.md", func() {
			require.NoError(t, os.WriteFile(target, []byte("inside!"), 0o644))
		})
		c, err := CaptureForExport(root, "racy")
		check(t, ran, c, err)
	})
	t.Run("file shrunk by one byte", func(t *testing.T) {
		root, dir, _ := setup(t)
		target := filepath.Join(dir, "ref", "a.md")
		ran := swapOnOpen(t, "ref/a.md", func() {
			require.NoError(t, os.WriteFile(target, []byte("insid"), 0o644))
		})
		c, err := CaptureForExport(root, "racy")
		check(t, ran, c, err)
	})
}
