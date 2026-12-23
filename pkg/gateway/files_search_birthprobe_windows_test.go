// Independent birth-time probe for the files-search filter tests (16.2
// T-I-04). Windows variant: the OS's own file attribute data carries a real
// creation time on the Windows file systems, so this probe answers what the
// disk actually reports — a disk without creation dates takes the tests'
// unknown-date branch (counted in files_without_created_date), never a
// blanket "unsupported" answer.

//go:build windows

package gateway

import (
	"os"
	"syscall"
	"time"
)

// birthTimeOf reads the creation time the OS itself reports for one path
// (FileInfo.Sys() *syscall.Win32FileAttributeData .CreationTime). The raw
// FILETIME is 100 ns units since 1601-01-01 UTC; the constant below is the
// 1601-to-1970 offset. ok is false when the OS reports the zero FILETIME —
// a creation date this disk does not keep.
func birthTimeOf(path string) (time.Time, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}, false
	}
	attr, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return time.Time{}, false
	}
	ft := int64(attr.CreationTime.HighDateTime)<<32 | int64(attr.CreationTime.LowDateTime)
	if ft == 0 {
		return time.Time{}, false
	}
	return time.Unix(0, (ft-116444736000000000)*100).UTC(), true
}

func probeBirthTime(path string) bool {
	_, ok := birthTimeOf(path)
	return ok
}
