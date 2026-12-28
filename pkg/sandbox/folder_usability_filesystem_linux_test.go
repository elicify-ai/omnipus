//go:build linux

package sandbox

import (
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestKeepOnLocalFilesystemClassifiesRefusals(t *testing.T) {
	const dir = "data-folder-fixture"
	const cause = "probe read permission denied"
	refusal := fmt.Errorf("%w: %s", ErrLandlockFolderRefused, cause)
	for _, tc := range []struct {
		name   string
		magic  uint32
		lookup error
		keep   bool
	}{
		// Linux-owned filesystems from the folder-check contract.
		{name: "ext4", magic: 0xef53},
		{name: "xfs", magic: 0x58465342},
		{name: "btrfs", magic: 0x9123683e},
		{name: "f2fs", magic: 0xf2f52010},
		{name: "overlay", magic: 0x794c7630},
		{name: "tmpfs", magic: 0x1021994},
		{name: "zfs", magic: 0x2fc12fc1},
		{name: "bcachefs", magic: 0xca451a4e},
		{name: "docker_desktop_shared", magic: 0x6a656a63, keep: true},
		{name: "fuse", magic: 0x65735546, keep: true},
		{name: "nfs", magic: 0x6969, keep: true},
		{name: "unknown", magic: 0x12345678, keep: true},
		// Like a partial syscall result, the type must be ignored when the lookup fails.
		{name: "lookup_failed", magic: 0xef53, lookup: unix.EIO, keep: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var paths []string
			result := keepOnLocalFilesystem(refusal, dir, func(path string, out *unix.Statfs_t) error {
				paths = append(paths, path)
				setFolderFixtureFilesystemType(&out.Type, tc.magic)
				return tc.lookup
			})
			require.Equal(t, []string{dir}, paths, "look up the refused folder exactly once")
			if tc.keep {
				require.True(t, result == refusal, "preserve the original refusal for %s: got %v", tc.name, result) //nolint:errorlint // identity is the point: the error is passed on unchanged
				require.ErrorIs(t, result, ErrLandlockFolderRefused)
			} else {
				require.NotErrorIs(t, result, ErrLandlockFolderRefused, "a refusal on %s must not trigger fallback", tc.name)
				require.ErrorContains(t, result, cause, "the diagnostic must keep the original cause")
			}
		})
	}
}

// Statfs_t.Type differs in width across Linux architectures. Preserve the
// kernel's 32-bit type number even when the field is a signed 32-bit integer.
func setFolderFixtureFilesystemType[T ~int32 | ~int64 | ~uint32 | ~uint64](field *T, magic uint32) {
	*field = T(magic)
}

func TestKeepOnLocalFilesystemDoesNotLookUpNonRefusals(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "success"},
		{name: "ordinary_error", err: errors.New("restriction setup failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := keepOnLocalFilesystem(tc.err, "data-folder-fixture", func(path string, _ *unix.Statfs_t) error {
				t.Fatalf("statfs must not run for %s; got path %q", tc.name, path)
				return unix.EIO
			})
			require.True(t, result == tc.err, "the original result must be returned unchanged: got %v, want %v", result, tc.err) //nolint:errorlint // identity is the point: the error is passed on unchanged
		})
	}
}

func TestKeepOnLocalFilesystemDoesNotDegradeAfterPermissionChange(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires an ordinary user: root can read a folder after chmod removes its permissions")
	}
	dir := t.TempDir()
	folderUsabilitySeed(t, dir)
	t.Cleanup(func() { require.NoError(t, os.Chmod(dir, 0o700), "restore fixture permissions before cleanup") })
	var checked []string
	raw := checkFolderUsable(dir, func(path string) error {
		checked = append(checked, path)
		return os.Chmod(path, 0)
	})
	require.NoError(t, os.Chmod(dir, 0o700), "restore permissions before the real filesystem lookup")
	require.Equal(t, []string{dir}, checked, "change permissions only between the two probes")
	require.ErrorIs(t, raw, ErrLandlockFolderRefused, "the probe alone reports the second try as a refusal")
	require.ErrorIs(t, raw, os.ErrPermission, "the changed permissions are the cause of the refusal")

	result := keepOnLocalFilesystem(raw, dir, unix.Statfs)
	require.NotErrorIs(t, result, ErrLandlockFolderRefused, "an ordinary local filesystem must not switch off protection")
	require.ErrorContains(t, result, unix.EACCES.Error(), "retain the permission denial in the diagnostic")
	folderUsabilityAssertUnchanged(t, dir)
}
