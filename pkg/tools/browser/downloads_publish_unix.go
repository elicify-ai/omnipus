//go:build linux || darwin

package browser

import (
	"os"

	"golang.org/x/sys/unix"
)

// linkInto gives a file from another folder a second name in the open folder. The
// error is fs.ErrExist when the name is taken.
func linkInto(staged string, folder *os.Root, name string) error {
	return inFolder(folder, func(fd int) error {
		return unix.Linkat(unix.AT_FDCWD, staged, fd, name, 0)
	})
}

// inFolder calls do with the descriptor of the open folder.
func inFolder(folder *os.Root, do func(fd int) error) error {
	dir, err := folder.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return do(int(dir.Fd()))
}
