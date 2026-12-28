//go:build linux

package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestFolderUsabilityGrantSucceedsWithoutArtifacts(t *testing.T) {
	backend := folderUsabilityKernel(t)
	dir := t.TempDir()
	folderUsabilitySeed(t, dir)
	var checked []string
	err := checkFolderUsable(dir, func(path string) error {
		checked = append(checked, path)
		return folderUsabilityRestrict(path, landlockFSBaseV1)
	})
	require.Equal(t, []string{dir}, checked, "the probe must install the supplied restriction exactly once")
	require.NoError(t, err, "the folder is usable under a ruleset granting it")
	folderUsabilityAssertUnchanged(t, dir)

	require.NoError(t, backend.CheckFolderUsable(dir), "the Linux entry point must accept this ordinary folder")
	folderUsabilityAssertUnchanged(t, dir)
}

func TestFolderUsabilityKernelRefusalLeavesNoArtifact(t *testing.T) {
	folderUsabilityKernel(t)
	root := t.TempDir()
	other := filepath.Join(root, "only-grant")
	require.NoError(t, os.Mkdir(other, 0o700))
	for _, tc := range []struct {
		name   string
		rights uint64
	}{
		{"folder_not_granted", landlockFSBaseV1},
		// Permit list/create/read but no removal, so a failed protected try may
		// actually leave behind a probe. Recovery must happen without the rule.
		{"removal_refused", landlockAccessFSRemoveFile},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			folderUsabilitySeed(t, dir)
			err := checkFolderUsable(dir, func(string) error {
				return folderUsabilityRestrict(other, tc.rights)
			})
			require.ErrorIs(t, err, ErrLandlockFolderRefused, "the folder works without the rule but the real rule refuses a probe operation")
			folderUsabilityAssertUnchanged(t, dir)
		})
	}
}

func TestFolderUsabilityOrdinaryFailureDoesNotRestrict(t *testing.T) {
	const nonRootChild = "OMNIPUS_TEST_FOLDER_USABILITY_UNPRIVILEGED"
	if os.Getenv(nonRootChild) == "1" {
		// The executable has already been loaded, so no change to the test
		// binary or its containing directories is needed. This is a fresh process.
		const nobody = 65534
		require.NoError(t, syscall.Setuid(nobody), "drop root before creating the fixture")
		folderUsabilityReadOnly(t)
		return
	}
	t.Run("missing", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "not-created")
		_, err := os.ReadDir(dir)
		require.ErrorIs(t, err, os.ErrNotExist, "control: the folder is missing")
		folderUsabilityAssertOrdinaryFailure(t, dir)
	})
	t.Run("read_only", func(t *testing.T) {
		if os.Geteuid() != 0 {
			folderUsabilityReadOnly(t)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFolderUsabilityOrdinaryFailureDoesNotRestrict$", "-test.v")
		cmd.Env = []string{nonRootChild + "=1"}
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "non-root read-only probe process:\n%s", out)
		require.Contains(t, string(out), "unprivileged write refused before checking the folder")
	})
}

func TestFolderUsabilityRestrictionErrorIsNotFolderRefusal(t *testing.T) {
	dir := t.TempDir()
	folderUsabilitySeed(t, dir)
	var checked []string
	err := checkFolderUsable(dir, func(path string) error {
		checked = append(checked, path)
		return fmt.Errorf("restriction setup: %w", unix.EPERM)
	})
	require.Equal(t, []string{dir}, checked, "the restriction callback must run once for the usable folder")
	require.Error(t, err, "the check must report an error if restriction setup failed")
	require.NotErrorIs(t, err, ErrLandlockFolderRefused, "EPERM installing the rules is not EPERM operating on the folder")
	folderUsabilityAssertUnchanged(t, dir)
}

func TestFolderUsabilityRestrictionDoesNotReachOtherThreads(t *testing.T) {
	folderUsabilityKernel(t)
	dir, outside := t.TempDir(), t.TempDir()
	const content = "outside witness"
	file := filepath.Join(outside, "witness")
	require.NoError(t, os.WriteFile(file, []byte(content), 0o600))

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	caller := unix.Gettid()
	var restricted int
	err := checkFolderUsable(dir, func(granted string) error {
		restricted = unix.Gettid()
		if restricted == caller {
			return fmt.Errorf("restriction attempted on calling thread %d", caller)
		}
		if err := folderUsabilityRestrict(granted, landlockFSBaseV1); err != nil {
			return err
		}
		if _, err := os.ReadFile(file); !errors.Is(err, os.ErrPermission) {
			return fmt.Errorf("protected thread could open the outside witness: got %q, want permission denied", fmt.Sprint(err))
		}
		return nil
	})
	require.NotZero(t, restricted, "the restriction callback must execute")
	require.NoError(t, err, "the probe thread is restricted while the granted folder works")
	data, err := os.ReadFile(file)
	require.NoError(t, err, "the pinned caller must remain able to open the outside witness")
	require.Equal(t, content, string(data))

	type openResult struct {
		tid     int
		content string
		err     error
	}
	opened := make(chan openResult, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		data, err := os.ReadFile(file)
		opened <- openResult{unix.Gettid(), string(data), err}
	}()
	got := <-opened
	require.NotEqual(t, caller, got.tid, "the second open must run on a different OS thread")
	require.NotEqual(t, restricted, got.tid, "the restricted OS thread must not return to the scheduler")
	require.NoError(t, got.err, "the new worker must be able to open the outside witness")
	require.Equal(t, content, got.content)
}

func folderUsabilityKernel(t *testing.T) *LinuxBackend {
	t.Helper()
	backend, ok := NewLinuxBackend()
	if !ok {
		t.Skip("Landlock is missing on this kernel")
	}
	return backend
}

// Install a kernel policy without calling LinuxBackend.ApplyWithMode: that
// boot entry would latch process-wide state and confound a per-thread probe.
func folderUsabilityRestrict(allow string, rights uint64) error {
	attr := landlockRulesetAttr{handledAccessFS: rights}
	fd, _, errno := unix.Syscall(sysLandlockCreateRuleset, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr.handledAccessFS), 0)
	if errno != 0 {
		return fmt.Errorf("test ruleset creation: %w", errno)
	}
	defer func() {
		if closeErr := unix.Close(int(fd)); closeErr != nil {
			panic(closeErr)
		}
	}()
	if err := addLandlockPathRule(int(fd), allow, rights, rights); err != nil {
		return fmt.Errorf("test ruleset grant: %w", err)
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("test ruleset no-new-privs: %w", err)
	}
	if _, _, errno := unix.Syscall(sysLandlockRestrictSelf, fd, 0, 0); errno != 0 {
		return fmt.Errorf("test ruleset attach: %w", errno)
	}
	return nil
}

func folderUsabilitySeed(t *testing.T, dir string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "existing"), []byte("keep"), 0o600))
}

func folderUsabilityAssertUnchanged(t *testing.T, dir string) {
	t.Helper()
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, files, 1, "only the original file should remain; files: %v", files)
	require.Equal(t, "existing", files[0].Name(), "the probe must remove only its own file")
	data, err := os.ReadFile(filepath.Join(dir, "existing"))
	require.NoError(t, err)
	require.Equal(t, "keep", string(data), "the original file must be untouched")
}

func folderUsabilityReadOnly(t *testing.T) {
	t.Helper()
	require.NotZero(t, os.Geteuid(), "permission control must run as non-root")
	dir := t.TempDir()
	folderUsabilitySeed(t, dir)
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { require.NoError(t, os.Chmod(dir, 0o700)) })
	witness := filepath.Join(dir, "independent-create-control")
	require.ErrorIs(t, os.WriteFile(witness, []byte("control"), 0o600), os.ErrPermission)
	t.Log("unprivileged write refused before checking the folder")
	folderUsabilityAssertOrdinaryFailure(t, dir)
	folderUsabilityAssertUnchanged(t, dir)
}

func folderUsabilityAssertOrdinaryFailure(t *testing.T, dir string) {
	t.Helper()
	calls := 0
	err := checkFolderUsable(dir, func(string) error {
		calls++
		return nil
	})
	require.Zero(t, calls, "an unprotected failure must stop before restriction")
	require.Error(t, err, "the unprotected probe must report an error")
	require.NotErrorIs(t, err, ErrLandlockFolderRefused, "a failure that occurs without Landlock must not cause fallback")
}
