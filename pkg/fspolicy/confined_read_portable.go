package fspolicy

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func openPortableMount(root, name, home string, info os.FileInfo) (*os.File, error) {
	inside := isWithinOrEqual(root, home) && root != home
	volume := filepath.VolumeName(root) + string(filepath.Separator)
	parent, rootErr := os.OpenRoot(volume)
	if rootErr != nil {
		return nil, rootErr
	}
	defer func() { parent.Close() }()
	for part := range strings.SplitSeq(strings.TrimPrefix(root, volume), string(filepath.Separator)) {
		if part == "" {
			continue
		}
		if BeforeOpenComponent != nil {
			BeforeOpenComponent(part)
		}
		entry, statErr := parent.Lstat(part)
		if statErr != nil {
			return nil, statErr
		}
		if !entry.IsDir() {
			return nil, ErrUnsafePath
		}
		if !inside && info != nil && os.SameFile(entry, info) {
			return nil, ErrInsideHome
		}
		child, err := parent.OpenRoot(part)
		if err != nil {
			return nil, err
		}
		parent.Close()
		parent = child
		actual, err := parent.Stat(".")
		if err != nil {
			return nil, err
		}
		if !os.SameFile(entry, actual) {
			return nil, ErrUnsafePath
		}
	}
	actual, err := parent.Stat(".")
	if err != nil {
		return nil, err
	}
	contains, err := mountContainsHome(root, actual, home, info)
	if err != nil {
		return nil, err
	}
	if contains {
		return nil, refusalError("platform lacks no-follow open")
	}
	return parent.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
