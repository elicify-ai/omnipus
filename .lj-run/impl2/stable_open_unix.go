//go:build linux || darwin

package omnpkg

// stable_open_unix.go — the no-follow source of ReadStableIn on Unix (base
// S6 "Rooted capture", spec-large-files-jobs.md DLJ-3 and LJ3-06, B3
// request 3, B5 request 2). Every folder below the root is opened with
// openat(O_DIRECTORY|O_NOFOLLOW) relative to the folder before it, and the
// leaf with openat(O_NOFOLLOW|O_NONBLOCK): a link at any component fails
// (ELOOP or ENOTDIR) and its target is never opened; a FIFO cannot block
// the open. os.Root is not used for this, because it follows links that
// stay inside the root.

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// noFollowSource reads names relative to the folder handle dir.
type noFollowSource struct{ dir *os.File }

// walkParent opens every folder of rel except the leaf, without following
// a link. It returns the leaf's folder descriptor (dir's own descriptor for
// a top-level name), the leaf name and the function that closes what it
// opened. A component that is a link is reported as linkErr.
func (s noFollowSource) walkParent(rel string) (int, string, func(), error) {
	parts, err := splitRel(rel)
	if err != nil {
		return -1, "", nil, err
	}
	fd := int(s.dir.Fd())
	var opened []int
	closeAll := func() {
		for _, o := range opened {
			_ = unix.Close(o)
		}
	}
	for _, p := range parts[:len(parts)-1] {
		nfd, err := unix.Openat(fd, p, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			var st unix.Stat_t
			if serr := unix.Fstatat(fd, p, &st, unix.AT_SYMLINK_NOFOLLOW); serr == nil && st.Mode&unix.S_IFMT == unix.S_IFLNK {
				closeAll()
				return -1, "", nil, linkErr{p}
			}
			closeAll()
			return -1, "", nil, &fs.PathError{Op: "openat", Path: p, Err: err}
		}
		opened = append(opened, nfd)
		fd = nfd
	}
	return fd, parts[len(parts)-1], closeAll, nil
}

// Lstat is fstatat(AT_SYMLINK_NOFOLLOW) of the leaf in its folder. A link
// in a folder component answers a link FileInfo, so the caller refuses
// "link" before any open.
func (s noFollowSource) Lstat(rel string) (fs.FileInfo, error) {
	fd, leaf, done, err := s.walkParent(rel)
	var le linkErr
	if errors.As(err, &le) {
		return linkInfo{name: le.name}, nil
	}
	if err != nil {
		return nil, err
	}
	defer done()
	var st unix.Stat_t
	if err := unix.Fstatat(fd, leaf, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil, &fs.PathError{Op: "lstat", Path: leaf, Err: err}
	}
	return newStatInfo(leaf, &st), nil
}

// Open opens the leaf with O_NOFOLLOW and O_NONBLOCK. A leaf swapped to a
// link after Lstat fails here (ELOOP), so its target is never opened.
func (s noFollowSource) Open(rel string) (*os.File, error) {
	fd, leaf, done, err := s.walkParent(rel)
	if err != nil {
		return nil, err
	}
	defer done()
	if testHookBeforeLeafOpen != nil {
		testHookBeforeLeafOpen(rel)
	}
	lfd, err := unix.Openat(fd, leaf, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "openat", Path: leaf, Err: err}
	}
	return os.NewFile(uintptr(lfd), leaf), nil
}

// statInfo is an fs.FileInfo made from a unix.Stat_t.
type statInfo struct {
	name  string
	size  int64
	mode  fs.FileMode
	mtime time.Time
	sys   *unix.Stat_t
}

func newStatInfo(name string, st *unix.Stat_t) statInfo {
	m := fs.FileMode(st.Mode & 0o777)
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		m |= fs.ModeDir
	case unix.S_IFLNK:
		m |= fs.ModeSymlink
	case unix.S_IFIFO:
		m |= fs.ModeNamedPipe
	case unix.S_IFSOCK:
		m |= fs.ModeSocket
	case unix.S_IFCHR:
		m |= fs.ModeDevice | fs.ModeCharDevice
	case unix.S_IFBLK:
		m |= fs.ModeDevice
	case unix.S_IFREG:
	default:
		m |= fs.ModeIrregular
	}
	sec, nsec := st.Mtim.Unix()
	return statInfo{name: name, size: st.Size, mode: m, mtime: time.Unix(sec, nsec), sys: st}
}

func (i statInfo) Name() string       { return i.name }
func (i statInfo) Size() int64        { return i.size }
func (i statInfo) Mode() fs.FileMode  { return i.mode }
func (i statInfo) ModTime() time.Time { return i.mtime }
func (i statInfo) IsDir() bool        { return i.mode.IsDir() }
func (i statInfo) Sys() any           { return i.sys }

// fileIdentity returns the device and inode behind fi.
func fileIdentity(fi fs.FileInfo) (dev, ino uint64, ok bool) {
	switch st := fi.Sys().(type) {
	case *unix.Stat_t:
		if st == nil {
			return 0, 0, false
		}
		return uint64(st.Dev), st.Ino, true //nolint:unconvert // Dev is int32 on darwin
	case *syscall.Stat_t:
		if st == nil {
			return 0, 0, false
		}
		return uint64(st.Dev), st.Ino, true //nolint:unconvert // Dev is int32 on darwin
	}
	return 0, 0, false
}

// sameFile reports whether a and b are the same file (device and inode).
func sameFile(a, b fs.FileInfo) bool {
	da, ia, okA := fileIdentity(a)
	db, ib, okB := fileIdentity(b)
	if okA && okB {
		return da == db && ia == ib
	}
	return os.SameFile(a, b)
}

// list opens every folder of parts with O_DIRECTORY|O_NOFOLLOW relative to
// the one before it and describes each name of the last one with
// fstatat(AT_SYMLINK_NOFOLLOW): nothing is followed.
func (s noFollowSource) list(parts []string) ([]RootedEntry, error) {
	fd := int(s.dir.Fd())
	var opened []int
	defer func() {
		for _, o := range opened {
			_ = unix.Close(o)
		}
	}()
	for _, p := range parts {
		nfd, err := unix.Openat(fd, p, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			var st unix.Stat_t
			if serr := unix.Fstatat(fd, p, &st, unix.AT_SYMLINK_NOFOLLOW); serr == nil && st.Mode&unix.S_IFMT == unix.S_IFLNK {
				return nil, linkErr{p}
			}
			return nil, &fs.PathError{Op: "openat", Path: p, Err: err}
		}
		opened = append(opened, nfd)
		fd = nfd
	}
	dfd, err := unix.Dup(fd)
	if err != nil {
		return nil, &fs.PathError{Op: "dup", Path: ".", Err: err}
	}
	f := os.NewFile(uintptr(dfd), ".")
	names, err := f.Readdirnames(-1)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	out := make([]RootedEntry, 0, len(names))
	for _, n := range names {
		var st unix.Stat_t
		if err := unix.Fstatat(fd, n, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			if errors.Is(err, unix.ENOENT) {
				continue // removed since the listing
			}
			return nil, &fs.PathError{Op: "fstatat", Path: n, Err: err}
		}
		info := newStatInfo(n, &st)
		out = append(out, RootedEntry{Name: n, Mode: info.Mode().Type(), Size: info.Size()})
	}
	return out, nil
}
