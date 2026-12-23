// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package filegrep

import (
	"io/fs"
	"syscall"
	"time"
)

// createdTime reads a file's creation time on Windows from the authorised
// file record the metadata stage already read. A zero creation time, or a
// record of another kind (an in-memory file system), is unknown. It never
// opens the file.
func createdTime(_ Root, _ string, info fs.FileInfo) (created time.Time, known bool, err error) {
	if info == nil {
		return time.Time{}, false, nil
	}
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok || data == nil || (data.CreationTime.HighDateTime == 0 && data.CreationTime.LowDateTime == 0) {
		return time.Time{}, false, nil
	}
	return time.Unix(0, data.CreationTime.Nanoseconds()), true, nil
}
