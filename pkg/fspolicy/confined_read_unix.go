//go:build linux || darwin

package fspolicy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

func openMount(root, name, home string, info os.FileInfo, directory bool) (*os.File, error) {
	parent, err := os.Open("/")
	if err != nil {
		return nil, err
	}
	if root != "/" {
		walkHome := info
		if isWithinOrEqual(root, home) && root != home {
			walkHome = nil
		}
		parent, err = walkMount(parent, root[1:], walkHome, true, true)
		if err != nil {
			return nil, err
		}
	}
	actual, err := parent.Stat()
	if err != nil {
		parent.Close()
		return nil, err
	}
	contains, err := mountContainsHome(root, actual, home, info)
	if err != nil {
		parent.Close()
		return nil, err
	}
	if contains {
		if PathCoversFold(home, filepath.Join(root, name)) {
			parent.Close()
			return nil, ErrInsideHome
		}
		return walkMount(parent, name, info, directory, false)
	}
	defer parent.Close()
	if BeforeOpenComponent != nil {
		BeforeOpenComponent(".")
	}
	// The trailing component requires a directory before open can block on a FIFO.
	dir, err := os.OpenRoot(root + string(os.PathSeparator) + ".")
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ENOTDIR) {
		return nil, ErrUnsafePath
	}
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	reopened, err := dir.Stat(".")
	if err != nil {
		return nil, err
	}
	if !os.SameFile(actual, reopened) {
		return nil, ErrUnsafePath
	}
	return dir.OpenFile(name, os.O_RDONLY|unix.O_NONBLOCK, 0)
}

func walkMount(parent *os.File, name string, home os.FileInfo, directory, root bool) (*os.File, error) {
	parts := strings.Split(name, "/")
	for i, part := range parts {
		flags := unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC | unix.O_NOFOLLOW
		if i < len(parts)-1 {
			flags = searchOnly | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_DIRECTORY
		} else if directory {
			flags |= unix.O_DIRECTORY
		}
		if BeforeOpenComponent != nil {
			BeforeOpenComponent(part)
		}
		fd, err := unix.Openat(int(parent.Fd()), part, flags, 0)
		if errors.Is(err, unix.ENOTDIR) {
			var entry unix.Stat_t
			if root || unix.Fstatat(int(parent.Fd()), part, &entry, unix.AT_SYMLINK_NOFOLLOW) == nil && entry.Mode&unix.S_IFMT == unix.S_IFLNK {
				err = ErrUnsafePath
			}
		}
		parent.Close()
		if err != nil {
			return nil, err
		}
		parent = os.NewFile(uintptr(fd), part)
		info, err := parent.Stat()
		if err != nil {
			parent.Close()
			return nil, err
		}
		if home != nil && os.SameFile(info, home) {
			parent.Close()
			return nil, ErrInsideHome
		}
	}
	return parent, nil
}
