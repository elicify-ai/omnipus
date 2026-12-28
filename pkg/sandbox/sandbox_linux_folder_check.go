//go:build linux

// Omnipus - Ultra-lightweight personal AI gateway
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// folderCheckFilePrefix starts the name of the small file the folder check
// creates and removes again. The rest of the name is random.
const folderCheckFilePrefix = ".omnipus-folder-check-"

// folderCheckContent is what the check writes and expects to read back.
const folderCheckContent = "omnipus folder check\n"

// CheckFolderUsable tries whether programs can use dir under Landlock: list
// it, create a small file, read it back and remove exactly that file.
//
//   - nil: all of it worked under a rule set that grants only dir, with full
//     rights.
//   - an error wrapping ErrLandlockFolderRefused: the same try worked without
//     Landlock, under it a step ended with EACCES or EPERM, and the folder is
//     not on one of Linux's own disk file systems (see localFilesystems).
//   - any other error: the try already failed without Landlock, or the check
//     itself could not be made. It never wraps ErrLandlockFolderRefused.
//
// The rule set is put on a thread of its own that ends with the check, so the
// calling process stays unrestricted.
func (lb *LinuxBackend) CheckFolderUsable(dir string) error {
	if lb == nil {
		return errors.New("landlock: folder check: no backend")
	}
	return keepOnLocalFilesystem(checkFolderUsable(dir, lb.restrictThreadToFolder), dir, unix.Statfs)
}

// localFilesystems are Linux's own file systems, by the type statfs(2)
// reports. Landlock is known to work on them. A refusal there has another
// cause, for example permissions that changed between the two tries, and must
// not switch the protection off. On every other type the two tries alone
// decide, with that remaining uncertainty.
var localFilesystems = map[uint32]string{
	unix.BCACHEFS_SUPER_MAGIC:  "bcachefs",
	unix.BTRFS_SUPER_MAGIC:     "btrfs",
	unix.EXT4_SUPER_MAGIC:      "ext4",
	unix.F2FS_SUPER_MAGIC:      "f2fs",
	unix.OVERLAYFS_SUPER_MAGIC: "overlay",
	unix.TMPFS_MAGIC:           "tmpfs",
	unix.XFS_SUPER_MAGIC:       "xfs",
	0x2fc12fc1:                 "zfs",
}

// keepOnLocalFilesystem passes err on, except for a refusal on a file system
// from localFilesystems: that becomes an error that no longer wraps
// ErrLandlockFolderRefused. A type that cannot be read counts as unknown, so
// the refusal stays one.
func keepOnLocalFilesystem(err error, dir string, statfs func(string, *unix.Statfs_t) error) error {
	if !errors.Is(err, ErrLandlockFolderRefused) {
		return err
	}
	var stat unix.Statfs_t
	if statErr := statfs(dir, &stat); statErr != nil {
		slog.Debug("Landlock: folder check: file system type not readable", "error", statErr)
		return err
	}
	// #nosec G115 -- the type is a 32-bit magic number; its Go type differs by processor.
	if name, local := localFilesystems[uint32(stat.Type)]; local {
		return fmt.Errorf("landlock: folder check: refused on a local %s file system, where Landlock works: %s",
			name, err.Error())
	}
	return err
}

// checkFolderUsable is CheckFolderUsable with the restriction passed in. The
// unrestricted try runs first, on the caller's thread. restrict then runs on
// a locked thread that is thrown away afterwards, before the second try.
func checkFolderUsable(dir string, restrict func(dir string) error) error {
	if leftover, step, err := tryFolder(dir); err != nil {
		err = fmt.Errorf("landlock: folder check without the protection: %s: %w", step, err)
		return withLeftover(err, leftover)
	}

	var (
		restrictErr error
		leftover    string
		step        string
		tryErr      error
	)
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Never unlocked: Landlock rules stay on the thread, so Go must end
		// it with this goroutine instead of reusing it.
		runtime.LockOSThread()
		if restrictErr = restrict(dir); restrictErr != nil {
			return
		}
		leftover, step, tryErr = tryFolder(dir)
	}()
	<-done

	if restrictErr != nil {
		return fmt.Errorf("landlock: folder check: the rule set could not be applied: %w", restrictErr)
	}
	if tryErr == nil {
		return nil
	}
	// Back on an unrestricted thread: a file the restricted try could not
	// remove is removed here.
	if errors.Is(tryErr, unix.EACCES) || errors.Is(tryErr, unix.EPERM) {
		return withLeftover(fmt.Errorf("%w: %s: %w", ErrLandlockFolderRefused, step, tryErr), leftover)
	}
	return withLeftover(fmt.Errorf("landlock: folder check under the protection: %s: %w", step, tryErr), leftover)
}

// withLeftover removes the check's file when a failed try left it behind and
// returns err, with a removal failure added as text only: what err wraps does
// not change, and a file that stays is never an error of its own.
func withLeftover(err error, leftover string) error {
	if leftover == "" {
		return err
	}
	if rmErr := unix.Unlink(leftover); rmErr != nil && !errors.Is(rmErr, unix.ENOENT) {
		return fmt.Errorf("%w (the check's file %s could not be removed: %s)",
			err, filepath.Base(leftover), rmErr.Error())
	}
	return err
}

// tryFolder lists dir, creates a file with a random name in it, reads it back
// and removes it. On failure it names the step. leftover is the path of the
// file when it was created and could not be removed here.
func tryFolder(dir string) (leftover, step string, err error) {
	if err = listFolder(dir); err != nil {
		return "", "list", err
	}
	var random [8]byte
	if _, err = rand.Read(random[:]); err != nil {
		return "", "name", fmt.Errorf("random file name: %w", err)
	}
	path := filepath.Join(dir, folderCheckFilePrefix+hex.EncodeToString(random[:]))

	// O_EXCL: the file must be new, and a link at that name is not followed.
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o600) // #nosec G304 -- path is the checked folder plus a fixed prefix and 16 random hex digits made here.
	if err != nil {
		return "", "create", err
	}
	step, err = writeAndReadBack(file, path)
	if err == nil {
		step = "remove"
		if err = unix.Unlink(path); err == nil {
			return "", "", nil
		}
		return path, step, err
	}
	if rmErr := unix.Unlink(path); rmErr != nil && !errors.Is(rmErr, unix.ENOENT) {
		return path, step, err
	}
	return "", step, err
}

// listFolder opens dir and reads one entry. An empty folder is fine.
func listFolder(dir string) error {
	folder, err := os.Open(dir) // #nosec G304 -- dir is the folder under check, chosen by the caller.
	if err != nil {
		return err
	}
	_, err = folder.Readdirnames(1)
	closeErr := folder.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return closeErr
}

// writeAndReadBack writes the check's content to file, closes it and reads it
// back from path. It names the step that failed.
func writeAndReadBack(file *os.File, path string) (step string, err error) {
	_, err = file.WriteString(folderCheckContent)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "write", err
	}
	back, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW, 0) // #nosec G304 -- the file this check created a moment ago.
	if err != nil {
		return "read", err
	}
	content, err := io.ReadAll(io.LimitReader(back, int64(len(folderCheckContent))+1))
	if closeErr := back.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "read", err
	}
	if string(content) != folderCheckContent {
		return "read", errors.New("the file read back differs from what was written")
	}
	return "", nil
}

// restrictThreadToFolder puts a Landlock rule set on the calling thread that
// handles every filesystem right this kernel knows and grants all of them on
// dir only. Network access is not handled. The caller must have locked the
// thread and must give it up afterwards.
func (lb *LinuxBackend) restrictThreadToFolder(dir string) error {
	if _, _, errno := unix.RawSyscall(unix.SYS_PRCTL, unix.PR_SET_NO_NEW_PRIVS, 1, 0); errno != 0 {
		return fmt.Errorf("prctl(PR_SET_NO_NEW_PRIVS): %w", errno)
	}
	attr := landlockRulesetAttr{handledAccessFS: lb.allRights}
	rulesetFd, _, errno := unix.Syscall(
		sysLandlockCreateRuleset,
		uintptr(unsafe.Pointer(&attr)), // #nosec G103 -- landlock_create_ruleset(2): attr is a stack-allocated landlockRulesetAttr passed by pointer only for this synchronous syscall; the kernel does not retain the pointer past the call.
		unsafe.Sizeof(attr),
		0,
	)
	if errno != 0 {
		return fmt.Errorf("create_ruleset: %w", errno)
	}
	// #nosec G115 -- landlock_create_ruleset(2) returned this fd on the success path; a file descriptor is a small non-negative int below RLIMIT_NOFILE.
	rulesetFdInt := int(rulesetFd)
	defer func() {
		if closeErr := unix.Close(rulesetFdInt); closeErr != nil {
			slog.Debug("Landlock: failed to close ruleset fd", "error", closeErr)
		}
	}()

	if err := addLandlockPathRule(rulesetFdInt, dir, lb.allRights, lb.allRights); err != nil {
		return err
	}
	if _, _, errno := unix.Syscall(sysLandlockRestrictSelf, rulesetFd, 0, 0); errno != 0 {
		return fmt.Errorf("restrict_self: %w", errno)
	}
	return nil
}
