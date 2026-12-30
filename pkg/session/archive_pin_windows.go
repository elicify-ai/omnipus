package session

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func openArchivePin(path string) (*os.File, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	// Open an absolute extended-length path, preserving UNC share spelling.
	switch {
	case strings.HasPrefix(absolute, `\\?\`), strings.HasPrefix(absolute, `\\.\`):
	case strings.HasPrefix(absolute, `\\`):
		absolute = `\\?\UNC\` + absolute[2:]
	default:
		absolute = `\\?\` + absolute
	}
	name, err := windows.UTF16PtrFromString(absolute)
	if err != nil {
		return nil, err
	}
	// The handle keeps the selected bytes; it must not refuse an ordinary
	// rename at midnight just because the reader still holds the old file.
	handle, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}
