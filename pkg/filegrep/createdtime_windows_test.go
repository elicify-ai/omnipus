//go:build windows

package filegrep

// T-U-16 (library-search-2205-spec.md 16.2/16.5, BS-11/BS-43): the Windows
// creation-date branch. Window oracle on a real temp dir (CreationTime within
// the write's wall-clock window), plus E-12: a record reporting a ZERO
// CreationTime means "no creation date" (counted, never listed). The zero
// case is driven test-side with a crafted fs.FileInfo whose Sys() is a
// *syscall.Win32FileAttributeData with a zero CreationTime. CI-only today
// (16.5: the new windows-latest step runs this exact test).
//
// RED NOTE: references the created-bound surface and Hit.Created of 15.2.
// The compile failure (under GOOS=windows go vet per 16.5) naming those
// fields is this file's saved RED.

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"testing/fstest"
	"time"
)

func TestCreatedTime_Windows(t *testing.T) {
	dir := t.TempDir()
	before := time.Now().Add(-time.Minute)
	body := []byte("created today body")
	after := time.Now().Add(time.Minute)
	p := filepath.Join(dir, "created-today.txt")
	if err := os.WriteFile(p, body, 0o600); err != nil {
		t.Fatal(err)
	}

	// The test's own probe: read CreationTime through GetFileInformationByHandle
	// equivalents via syscall on the path's parent — simplified: Windows NTFS
	// always keeps creation times, so the branch decision checks the record
	// the OS reports for the file itself.
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	wfd, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	// syscall.Filetime has no IsZero: a zero FILETIME is both halves zero.
	// "Supported" means the record CARRIES a creation time, so both halves
	// zero (the missing date, E-12/BS-43) must read NOT supported.
	supported := ok && !(wfd.CreationTime.HighDateTime == 0 && wfd.CreationTime.LowDateTime == 0)

	res, err := Search(t.Context(), tu01Roots(t, dir), Options{
		Query: "created-today", Case: CaseSmart,
		CreatedAfter:    before,
		HasCreatedAfter: true,
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}

	if !supported {
		if len(res.Hits) != 0 || res.Stats.FilesWithoutCreatedDate != 1 {
			t.Fatalf("BS-43: a zero CreationTime must leave the file out and count it, hits=%d count=%d",
				len(res.Hits), res.Stats.FilesWithoutCreatedDate)
		}
		return
	}
	if len(res.Hits) != 1 {
		t.Fatalf("BS-11: supported disk must list the file, got %v", hitNames2205(res.Hits))
	}
	created := res.Hits[0].Created
	if created.IsZero() || created.Before(before) || created.After(after) {
		t.Fatalf("BS-11: created time %v must be within the write window (%v..%v)", created, before, after)
	}
}

// zeroCreationFS serves a crafted record for one name: a
// *syscall.Win32FileAttributeData with a ZERO CreationTime (E-12) but a real
// size and mod time.
type zeroCreationFS struct {
	inner fs.FS
	name  string
	size  int64
	mod   time.Time
}

func (z zeroCreationFS) Open(name string) (fs.File, error) { return z.inner.Open(name) }

func (z zeroCreationFS) ReadDir(name string) ([]fs.DirEntry, error) { return fs.ReadDir(z.inner, name) }

func (z zeroCreationFS) Stat(name string) (fs.FileInfo, error) {
	if name == z.name {
		return zeroCreationInfo2205{name: z.name, size: z.size, mod: z.mod}, nil
	}
	return fs.Stat(z.inner, name)
}

type zeroCreationInfo2205 struct {
	name string
	size int64
	mod  time.Time
}

func (i zeroCreationInfo2205) Name() string       { return i.name }
func (i zeroCreationInfo2205) Size() int64        { return i.size }
func (i zeroCreationInfo2205) ModTime() time.Time { return i.mod }
func (i zeroCreationInfo2205) IsDir() bool        { return false }
func (i zeroCreationInfo2205) Mode() fs.FileMode  { return 0 } // regular file
func (i zeroCreationInfo2205) Type() fs.FileMode  { return 0 }
func (i zeroCreationInfo2205) Sys() any {
	w := &syscall.Win32FileAttributeData{}
	// CreationTime zeroed on purpose: Windows reports no creation time.
	w.LastWriteTime = syscall.NsecToFiletime(i.mod.UnixNano())
	w.FileSizeHigh = uint32(i.size >> 32)
	w.FileSizeLow = uint32(i.size)
	return w
}

func TestCreatedTime_WindowsZeroCreationIsUnknown(t *testing.T) {
	inner := fstest.MapFS{"zeroed.txt": {Data: []byte("body")}}
	mod := time.Now().Add(-time.Hour)

	res, err := Search(t.Context(), []Root{{Name: "", FS: zeroCreationFS{
		inner: inner, name: "zeroed.txt", size: 4, mod: mod,
	}}}, Options{
		Query: "", Case: CaseSmart,
		CreatedAfter:    time.Now().Add(-24 * time.Hour),
		HasCreatedAfter: true,
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(res.Hits) != 0 {
		t.Fatalf("E-12: a zero reported CreationTime means NO creation date; the file must not match, got %v",
			hitNames2205(res.Hits))
	}
	if res.Stats.FilesWithoutCreatedDate != 1 {
		t.Fatalf("E-12: the zero-creation file counts as 'no creation date', got %d", res.Stats.FilesWithoutCreatedDate)
	}
}
