//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"os"
	"strconv"
	"syscall"
)

// openBackgroundLog returns the reading side of the log file that w is open
// on. The second handle is taken from w itself (its entry under
// /proc/self/fd), not from the log's path, and it is checked to be the same
// file. It is opened without waiting. nil when w is not an ordinary file with
// a single name, or the handle can't be had: the log is then not read back.
func openBackgroundLog(w *os.File) *BackgroundLog {
	info, err := w.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || st.Nlink != 1 {
		return nil
	}
	// #nosec G304 -- the name is this process's own descriptor number.
	r, err := os.OpenFile("/proc/self/fd/"+strconv.Itoa(int(w.Fd())), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	if now, statErr := r.Stat(); statErr != nil || !os.SameFile(info, now) {
		_ = r.Close()
		return nil
	}
	return &BackgroundLog{f: r, from: info.Size()}
}
