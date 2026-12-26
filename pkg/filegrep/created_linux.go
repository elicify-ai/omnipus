// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package filegrep

import (
	"errors"
	"fmt"
	"io/fs"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// createdTime reads a file's creation (birth) time on Linux. The handle comes
// from the root's safe-open capability (Root.OpenRegular); the birth time is
// read from that same handle with statx. known is false when the root has no
// capability, the kernel or file system does not report a birth time, or the
// handle cannot be queried this way. err is a failed open or read (a
// per-file problem, or a lost root, decided by the caller).
func createdTime(root Root, rel string, _ fs.FileInfo) (created time.Time, known bool, err error) {
	if root.OpenRegular == nil {
		return time.Time{}, false, nil
	}
	f, err := root.OpenRegular(rel)
	if err != nil {
		return time.Time{}, false, err
	}
	// A read-only handle: a failed close cannot change what was read.
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return time.Time{}, false, err
	}
	if !info.Mode().IsRegular() {
		return time.Time{}, false, &fs.PathError{Op: "open", Path: rel, Err: ErrNotRegular}
	}
	conn, ok := f.(syscall.Conn)
	if !ok {
		return time.Time{}, false, nil
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return time.Time{}, false, err
	}
	var stx unix.Statx_t
	var statxErr error
	if ctlErr := raw.Control(func(fd uintptr) {
		statxErr = unix.Statx(int(fd), "", unix.AT_EMPTY_PATH, unix.STATX_BTIME, &stx)
	}); ctlErr != nil {
		return time.Time{}, false, ctlErr
	}
	if statxErr != nil {
		if errors.Is(statxErr, unix.ENOSYS) || errors.Is(statxErr, unix.EINVAL) || errors.Is(statxErr, unix.EPERM) {
			return time.Time{}, false, nil
		}
		return time.Time{}, false, fmt.Errorf("statx %s: %w", rel, statxErr)
	}
	if stx.Mask&unix.STATX_BTIME == 0 || stx.Btime.Sec <= 0 {
		return time.Time{}, false, nil
	}
	return time.Unix(stx.Btime.Sec, int64(stx.Btime.Nsec)), true, nil
}
