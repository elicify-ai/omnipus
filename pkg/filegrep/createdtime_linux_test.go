//go:build linux

package filegrep

// Linux-only creation-date tests (library-search-2205-spec.md 16.5):
//   T-U-14 (BS-11/BS-43): the test's OWN direct unix.Statx probe decides
//     whether this disk reports birth time; the engine's result must agree —
//     created time within the write's wall-clock window, or counted unknown.
//   T-U-05 (8.2): with a created bound, a candidate that passes type, size
//     and modified is opened at most ONE additional time for the creation
//     read; candidates failing an earlier check are never opened for it.
//   T-U-17 (BS-15): one file whose creation open fails while the root stays
//     healthy is counted unreadable (files_skipped_problems), never "no
//     creation date", and never listed.
//
// RED NOTE: references the created-bound surface and Hit.Created of 15.2.
// The compile failure naming them is this file's saved RED (this file also
// type-checks the linux build under GOOS=linux go vet per 16.5).

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// tu14DiskReportsBirthTime probes the directory's own birth time with a
// direct statx call — INDEPENDENT of the engine — so the expected branch is
// selected by the disk, not by what the code happens to do.
func tu14DiskReportsBirthTime(t *testing.T, dir string) bool {
	t.Helper()
	dirfd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		t.Fatalf("probe open: %v", err)
	}
	defer unix.Close(dirfd)
	var stx unix.Statx_t
	err = unix.Statx(dirfd, "", unix.AT_EMPTY_PATH, unix.STATX_BTIME, &stx)
	if err != nil {
		return false
	}
	return stx.Mask&unix.STATX_BTIME != 0 && stx.Btime.Sec > 0
}

func TestCreatedTime_Linux(t *testing.T) {
	dir := t.TempDir()
	before := time.Now().Add(-time.Minute)
	body := []byte("created today body")
	after := time.Now().Add(time.Minute)
	p := filepath.Join(dir, "created-today.txt")
	if err := os.WriteFile(p, body, 0o600); err != nil {
		t.Fatal(err)
	}
	supported := tu14DiskReportsBirthTime(t, dir)

	res, err := Search(t.Context(), tu01Roots(t, dir), Options{
		Query: "created-today", Case: CaseSmart,
		CreatedAfter:    before,
		HasCreatedAfter: true,
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}

	if !supported {
		// BS-43: a disk that does not report birth time -> "no creation
		// date": never matches, counted.
		if len(res.Hits) != 0 {
			t.Fatalf("BS-43: unsupported disk must leave the file out, got %v", hitNames2205(res.Hits))
		}
		if res.Stats.FilesWithoutCreatedDate != 1 {
			t.Fatalf("BS-43: the file must count as having no creation date, got %d", res.Stats.FilesWithoutCreatedDate)
		}
		return
	}

	if len(res.Hits) != 1 {
		t.Fatalf("BS-11: supported disk must list the file, got %v", hitNames2205(res.Hits))
	}
	created := res.Hits[0].Created
	if created.IsZero() {
		t.Fatalf("BS-11: created time missing on a birth-time disk (probe said supported)")
	}
	if created.Before(before) || created.After(after) {
		t.Fatalf("BS-11: created time %v outside the write window (%v..%v)", created, before, after)
	}
	if res.Stats.FilesWithoutCreatedDate != 0 {
		t.Fatalf("BS-14: every creation date known -> count 0, got %d", res.Stats.FilesWithoutCreatedDate)
	}
}

func TestFilter_CreatedAtMostOneOpenPerCandidate(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"pass1.pdf", "pass2.pdf"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("%PDF"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"reject1.png", "reject2.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("png"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	counting := newCountingFS2205(os.DirFS(dir))

	// List mode (no words) + type filter + created bound: the two .png files
	// fail the type check and must NEVER be opened for the creation read;
	// the two passing candidates cost at most one additional open each.
	_, err := Search(t.Context(), oneRootFS2205(counting), Options{
		Query: "", Case: CaseSmart,
		FileTypes:        []string{"pdfs"},
		CreatedBefore:    time.Now().Add(time.Hour),
		HasCreatedBefore: true,
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	passOpens, rejectOpens := map[string]int{}, map[string]int{}
	for _, op := range counting.snapshot() {
		base := filepath.Base(op.path)
		switch {
		case strings.HasPrefix(base, "pass"):
			passOpens[base]++
		case strings.HasPrefix(base, "reject"):
			rejectOpens[base]++
		}
	}
	for name, n := range rejectOpens {
		if n != 0 {
			t.Fatalf("8.2: %s failed the type check and must never be opened for metadata, got %d opens", name, n)
		}
	}
	for name, n := range passOpens {
		if n > 1 {
			t.Fatalf("8.2: at most one additional open per passing candidate (the creation read), %s got %d", name, n)
		}
	}
}

// oneFailingOpenFS fails Open (and Stat) for exactly one name; the root
// itself stays healthy.
type oneFailingOpenFS struct {
	inner fs.FS
	fails string
}

func (f oneFailingOpenFS) Open(name string) (fs.File, error) {
	if name == f.fails {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPerm}
	}
	return f.inner.Open(name)
}

func (f oneFailingOpenFS) ReadDir(name string) ([]fs.DirEntry, error) {
	return fs.ReadDir(f.inner, name)
}

func (f oneFailingOpenFS) Stat(name string) (fs.FileInfo, error) {
	if name == f.fails {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrPerm}
	}
	return fs.Stat(f.inner, name)
}

func TestCreatedTime_ReadFailureUnderHealthyRoot(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "broken.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fine.txt"), []byte("y"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := Search(t.Context(), []Root{{Name: "", FS: oneFailingOpenFS{inner: os.DirFS(dir), fails: "broken.txt"}}}, Options{
		Query: "", Case: CaseSmart,
		CreatedAfter:    time.Now().Add(-time.Hour),
		HasCreatedAfter: true,
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if res.Truncated {
		t.Fatalf("BS-15: a healthy root with one failing file is not root_lost: reason=%s", res.TruncatedReason)
	}
	if res.Stats.FilesSkippedProblems != 1 {
		t.Fatalf("BS-15/D-9: the unreadable file counts as a per-file problem, got %d", res.Stats.FilesSkippedProblems)
	}
	if res.Stats.FilesWithoutCreatedDate != 0 {
		t.Fatalf("BS-15/D-9: 'could not look' is NOT 'has no date', got %d", res.Stats.FilesWithoutCreatedDate)
	}
	for _, h := range res.Hits {
		if h.Path == "broken.txt" {
			t.Fatal("BS-15: the unreadable file must not be listed")
		}
	}
}
