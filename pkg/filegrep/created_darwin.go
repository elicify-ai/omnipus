// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package filegrep

import (
	"io/fs"
	"syscall"
	"time"
)

// createdTime reads a file's creation (birth) time on macOS from the
// authorised file record the metadata stage already read. A zero or negative
// birth time, or a record of another kind (an in-memory file system), is
// unknown. It never opens the file.
func createdTime(_ Root, _ string, info fs.FileInfo) (created time.Time, known bool, err error) {
	if info == nil {
		return time.Time{}, false, nil
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil || st.Birthtimespec.Sec <= 0 {
		return time.Time{}, false, nil
	}
	return time.Unix(st.Birthtimespec.Sec, st.Birthtimespec.Nsec), true, nil
}
