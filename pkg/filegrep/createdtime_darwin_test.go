//go:build darwin

package filegrep

// T-U-15 (library-search-2205-spec.md 16.2/16.5, BS-11/BS-43): the macOS
// creation-date branch. Window oracle on a real temp dir (birth time within
// the write's wall-clock window), plus E-12: a record reporting a ZERO birth
// time means "no creation date" (counted, never listed, never a fake value).
// The zero-value case is driven test-side with a crafted fs.FileInfo whose
// Sys() is a *syscall.Stat_t with a zero Birthtimespec — no production seam
// needed. This file also is the 16.5 macOS compile proof under
// GOOS=darwin go vet.
//
// RED NOTE: references the created-bound surface and Hit.Created of 15.2.
// The compile failure naming them is this file's saved RED.

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"testing/fstest"
	"time"
)

func TestCreatedTime_Darwin(t *testing.T) {
	dir := t.TempDir()
	before := time.Now().Add(-time.Minute)
	body := []byte("created today body")
	after := time.Now().Add(time.Minute)
	p := filepath.Join(dir, "created-today.txt")
	if err := os.WriteFile(p, body, 0o600); err != nil {
		t.Fatal(err)
	}

	// The test's own probe decides whether this disk keeps birth times —
	// independent of the engine.
	var st syscall.Stat_t
	if err := syscall.Stat(p, &st); err != nil {
		t.Fatalf("probe: %v", err)
	}
	supported := st.Birthtimespec.Sec > 0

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
			t.Fatalf("BS-43: a disk without birth time must leave the file out and count it, hits=%d count=%d",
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

// zeroBirthFS serves a crafted record for one name: a *syscall.Stat_t with a
// ZERO Birthtimespec (E-12) but a real size and mod time. Everything else is
// the inner FS.
type zeroBirthFS struct {
	inner fs.FS
	name  string
	size  int64
	mod   time.Time
}

func (z zeroBirthFS) Open(name string) (fs.File, error) { return z.inner.Open(name) }

func (z zeroBirthFS) ReadDir(name string) ([]fs.DirEntry, error) { return fs.ReadDir(z.inner, name) }

func (z zeroBirthFS) Stat(name string) (fs.FileInfo, error) {
	if name == z.name {
		return zeroBirthInfo2205{name: name, size: z.size, mod: z.mod}, nil
	}
	return fs.Stat(z.inner, name)
}

type zeroBirthInfo2205 struct {
	name string
	size int64
	mod  time.Time
}

func (i zeroBirthInfo2205) Name() string       { return i.name }
func (i zeroBirthInfo2205) Size() int64        { return i.size }
func (i zeroBirthInfo2205) ModTime() time.Time { return i.mod }
func (i zeroBirthInfo2205) IsDir() bool        { return false }
func (i zeroBirthInfo2205) Mode() fs.FileMode  { return 0 } // regular file
func (i zeroBirthInfo2205) Type() fs.FileMode  { return 0 }
func (i zeroBirthInfo2205) Sys() any {
	st := &syscall.Stat_t{}
	st.Birthtimespec = syscall.Timespec{} // zero: macOS reports no birth time
	st.Mtimespec = syscall.NsecToTimespec(i.mod.UnixNano())
	st.Size = i.size
	return st
}

func TestCreatedTime_DarwinZeroBirthIsUnknown(t *testing.T) {
	inner := fstest.MapFS{"zeroed.txt": {Data: []byte("body")}}
	mod := time.Now().Add(-time.Hour)

	res, err := Search(t.Context(), []Root{{Name: "", FS: zeroBirthFS{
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
		t.Fatalf("E-12: a zero reported birth time means NO creation date; the file must not match, got %v",
			hitNames2205(res.Hits))
	}
	if res.Stats.FilesWithoutCreatedDate != 1 {
		t.Fatalf("E-12: the zero-birth file counts as 'no creation date', got %d", res.Stats.FilesWithoutCreatedDate)
	}
	if res.Stats.FilesSkippedProblems != 0 {
		t.Fatalf("E-12: a zero birth time is a record, not a read failure, got %d problems", res.Stats.FilesSkippedProblems)
	}
	// The metadata that IS known still applies: with no created bound the
	// file is a name/content hit carrying size and modified time.
	resNoBound, err := Search(t.Context(), []Root{{Name: "", FS: zeroBirthFS{
		inner: inner, name: "zeroed.txt", size: 4, mod: mod,
	}}}, Options{Query: "zeroed", Case: CaseSmart})
	if err != nil {
		t.Fatal(err)
	}
	if len(resNoBound.Hits) != 1 || resNoBound.Hits[0].Size != 4 || resNoBound.Hits[0].ModTime.IsZero() {
		t.Fatalf("metadata must still flow for a known record, got %+v", resNoBound.Hits)
	}
}
