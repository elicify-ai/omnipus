package browser

import (
	"os"

	"golang.org/x/sys/unix"
)

// renameNew renames a file in folder in one step and never replaces another one.
// Not every file system can do it.
func renameNew(folder *os.Root, from, to string) error {
	return inFolder(folder, func(fd int) error {
		return unix.Renameat2(fd, from, fd, to, unix.RENAME_NOREPLACE)
	})
}
