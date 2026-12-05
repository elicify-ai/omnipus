package omnpkg_test

// Oracle: /workspace/logs/1094/spec-b6-workspace.md, D6-4; and
// /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md,
// ruling 52: export/import preserves executable work files, not ordinary ones.
// This row tests the real listing's owner-execute signal, not import modes.
// GREEN and mutation proof remain deferred to an independent CHECK instance.

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestB6ListDirInPreservesOwnerExecutableBit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows: this row requires Unix permission bits; it does not certify Windows executable-file semantics")
	}
	for _, tc := range []struct {
		name          string
		mode          os.FileMode
		wantOwnerExec os.FileMode
	}{
		{name: "executable_0755", mode: 0o755, wantOwnerExec: 0o100},
		{name: "ordinary_0644", mode: 0o644, wantOwnerExec: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "source-file")
			require.NoError(t, os.WriteFile(path, []byte("source bytes"), 0o600))
			require.NoError(t, os.Chmod(path, tc.mode))
			info, err := os.Lstat(path)
			require.NoError(t, err)
			require.Equal(t, tc.mode, info.Mode().Perm(), "instrument: exact real fixture permissions, independent of umask")
			require.True(t, info.Mode().IsRegular(), "instrument: the source itself is a regular file")

			root, err := os.OpenRoot(dir)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, root.Close()) })
			entries, err := omnpkg.ListDirIn(root, ".", omnpkg.StableReadOptions{
				File: "source-file", Code: omnpkg.CodeWorkspaceNotExportable,
			})
			require.NoError(t, err, "O-D6-4: list the actual rooted source folder")
			require.Len(t, entries, 1, "O-D6-4: exactly the one real source file is listed")
			assert.Equal(t, "source-file", entries[0].Name, "O-D6-4: exact listed source name")
			assert.True(t, entries[0].Mode.IsRegular(), "O-D6-4: permission preservation must retain regular-file type checks")
			assert.Equal(t, tc.wantOwnerExec, entries[0].Mode.Perm()&0o100, "O-D6-4/O-52: listed owner-execute bit matches the executable or ordinary source")
		})
	}
}
