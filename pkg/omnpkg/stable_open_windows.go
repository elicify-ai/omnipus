//go:build windows

package omnpkg

// stable_open_windows.go — the no-follow source of ReadStableIn on Windows
// (base S6 "Rooted capture", DLJ-3, LJ3-06). Every component is opened with
// NtCreateFile relative to the folder handle before it, with
// FILE_OPEN_REPARSE_POINT, so a reparse point (symbolic link, junction,
// mount point) is opened as itself and never followed; a component whose
// attributes carry FILE_ATTRIBUTE_REPARSE_POINT is refused as a link before
// anything is read through it. Folders are opened without FILE_SHARE_DELETE,
// so the chain cannot be renamed or replaced while it is held.

import (
	"errors"
	"io/fs"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// noFollowSource reads names relative to the folder handle dir.
type noFollowSource struct{ dir *os.File }

// ntOpenAt opens name relative to the folder handle parent.
func ntOpenAt(parent windows.Handle, name string, access, options uint32) (windows.Handle, error) {
	uname, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return 0, err
	}
	oa := windows.OBJECT_ATTRIBUTES{
		RootDirectory: parent,
		ObjectName:    uname,
		Attributes:    windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE,
	}
	oa.Length = uint32(unsafe.Sizeof(oa))
	var h windows.Handle
	var iosb windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, access|windows.SYNCHRONIZE, &oa, &iosb, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, windows.FILE_OPEN,
		options|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		var st windows.NTStatus
		if errors.As(err, &st) {
			switch st {
			case windows.STATUS_REPARSE_POINT_ENCOUNTERED:
				return 0, linkError{name}
			case windows.STATUS_OBJECT_NAME_NOT_FOUND, windows.STATUS_OBJECT_PATH_NOT_FOUND:
				return 0, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
			}
			return 0, &fs.PathError{Op: "open", Path: name, Err: st.Errno()}
		}
		return 0, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	return h, nil
}

// isReparse reports whether the open handle h is a reparse point.
func isReparse(h windows.Handle) (bool, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return false, err
	}
	return info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0, nil
}

// walkParent opens every folder of rel except the leaf, refusing a reparse
// point at any component (linkError).
func (s noFollowSource) walkParent(rel string) (windows.Handle, string, func(), error) {
	parts, err := splitRel(rel)
	if err != nil {
		return 0, "", nil, err
	}
	h := windows.Handle(s.dir.Fd())
	var opened []windows.Handle
	closeAll := func() {
		for _, o := range opened {
			_ = windows.CloseHandle(o)
		}
	}
	for _, p := range parts[:len(parts)-1] {
		nh, err := ntOpenAt(h, p, windows.FILE_LIST_DIRECTORY|windows.FILE_READ_ATTRIBUTES, 0)
		if err != nil {
			closeAll()
			return 0, "", nil, err
		}
		opened = append(opened, nh)
		rp, err := isReparse(nh)
		if err != nil || rp {
			closeAll()
			if err != nil {
				return 0, "", nil, &fs.PathError{Op: "stat", Path: p, Err: err}
			}
			return 0, "", nil, linkError{p}
		}
		h = nh
	}
	return h, parts[len(parts)-1], closeAll, nil
}

// Lstat opens the leaf itself (never its target) for its attributes.
func (s noFollowSource) Lstat(rel string) (fs.FileInfo, error) {
	parent, leaf, done, err := s.walkParent(rel)
	var le linkError
	if errors.As(err, &le) {
		return linkInfo(le), nil
	}
	if err != nil {
		return nil, err
	}
	defer done()
	h, err := ntOpenAt(parent, leaf, windows.FILE_READ_ATTRIBUTES, 0)
	if errors.As(err, &le) {
		return linkInfo{name: leaf}, nil
	}
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), leaf)
	defer f.Close()
	if rp, err := isReparse(h); err != nil {
		return nil, &fs.PathError{Op: "stat", Path: leaf, Err: err}
	} else if rp {
		return linkInfo{name: leaf}, nil
	}
	return f.Stat()
}

// Open opens the leaf for reading; a reparse point swapped in after Lstat is
// opened as itself and refused before any byte is read.
func (s noFollowSource) Open(rel string) (*os.File, error) {
	parent, leaf, done, err := s.walkParent(rel)
	if err != nil {
		return nil, err
	}
	defer done()
	if testHookBeforeLeafOpen != nil {
		testHookBeforeLeafOpen(rel)
	}
	h, err := ntOpenAt(parent, leaf, windows.GENERIC_READ, windows.FILE_NON_DIRECTORY_FILE)
	if err != nil {
		return nil, err
	}
	if rp, err := isReparse(h); err != nil || rp {
		_ = windows.CloseHandle(h)
		if err != nil {
			return nil, &fs.PathError{Op: "stat", Path: leaf, Err: err}
		}
		return nil, linkError{leaf}
	}
	return os.NewFile(uintptr(h), leaf), nil
}

// sameFile is os.SameFile: on Windows it compares the volume serial number
// and the file index of the two handles.
func sameFile(a, b fs.FileInfo) bool { return os.SameFile(a, b) }

// list opens every folder of parts relative to the one before it with
// FILE_OPEN_REPARSE_POINT, refusing a reparse point, and lists the last one
// from its handle: entries are described by the listing itself, never by
// opening them.
func (s noFollowSource) list(parts []string) ([]RootedEntry, error) {
	h := windows.Handle(s.dir.Fd())
	var opened []windows.Handle
	defer func() {
		for _, o := range opened {
			_ = windows.CloseHandle(o)
		}
	}()
	for _, p := range parts {
		nh, err := ntOpenAt(h, p, windows.FILE_LIST_DIRECTORY|windows.FILE_READ_ATTRIBUTES, windows.FILE_DIRECTORY_FILE)
		if err != nil {
			return nil, err
		}
		opened = append(opened, nh)
		rp, err := isReparse(nh)
		if err != nil {
			return nil, &fs.PathError{Op: "stat", Path: p, Err: err}
		}
		if rp {
			return nil, linkError{p}
		}
		h = nh
	}
	var d *os.File
	if len(parts) == 0 {
		d = s.dir
	} else {
		// The File owns the last handle from here on.
		opened = opened[:len(opened)-1]
		d = os.NewFile(uintptr(h), parts[len(parts)-1])
		defer d.Close()
	}
	ents, err := d.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	out := make([]RootedEntry, 0, len(ents))
	for _, e := range ents {
		info, err := e.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, err
		}
		out = append(out, RootedEntry{Name: e.Name(), Mode: info.Mode().Type(), Size: info.Size()})
	}
	return out, nil
}
