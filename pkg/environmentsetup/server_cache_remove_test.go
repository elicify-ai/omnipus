package environmentsetup

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Deleting a connected server takes its own cache folder along, and nothing
// else (#2338).

func TestRemoveServerCache_RemovesOnlyThatServer(t *testing.T) {
	home := t.TempDir()
	gone, err := EnsureServerCache(home, "my wiki")
	require.NoError(t, err)
	kept, err := EnsureServerCache(home, "my-wiki")
	require.NoError(t, err)
	for _, dir := range []string{gone.NPM, kept.NPM} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "package"), []byte("x"), 0o600))
	}

	require.NoError(t, RemoveServerCache(home, "my wiki"))

	require.NoDirExists(t, filepath.Dir(gone.NPM))
	require.FileExists(t, filepath.Join(kept.NPM, "package"))
}

func TestRemoveServerCache_NothingThereIsNoError(t *testing.T) {
	home := t.TempDir()
	require.NoError(t, RemoveServerCache(home, "never started"))
	require.NoError(t, RemoveServerCache(filepath.Join(home, "missing"), "never started"))
}

func TestRemoveServerCache_FollowsNoLink(t *testing.T) {
	for _, tc := range []struct {
		name        string
		linkAt      func(folder string) string
		wantRefused bool
	}{
		{"in place of the folder of the server", func(folder string) string { return folder }, false},
		{"in place of the folder above it", filepath.Dir, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, outside := t.TempDir(), t.TempDir()
			cache, err := EnsureServerCache(home, "wiki")
			require.NoError(t, err)
			link := tc.linkAt(filepath.Dir(cache.NPM))
			// The target of the link has the same inner layout, so that a
			// removal that follows the link would find something to delete.
			rel, err := filepath.Rel(link, cache.NPM)
			require.NoError(t, err)
			target := filepath.Join(outside, rel)
			require.NoError(t, os.MkdirAll(target, 0o700))
			precious := filepath.Join(target, "precious")
			require.NoError(t, os.WriteFile(precious, []byte("x"), 0o600))
			require.NoError(t, os.Rename(link, link+"-moved"))
			require.NoError(t, os.Symlink(outside, link))

			err = RemoveServerCache(home, "wiki")

			require.FileExists(t, precious)
			if tc.wantRefused {
				require.ErrorContains(t, err, "is a symlink")
				return
			}
			require.NoError(t, err)
			_, err = os.Lstat(link)
			require.ErrorIs(t, err, os.ErrNotExist)
		})
	}
}
