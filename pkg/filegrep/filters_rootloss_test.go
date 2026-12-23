package filegrep

// T-U-12 (library-search-2205-spec.md 16.2, BS-48): a root that fails DURING
// the metadata stage is reported as root_lost (D-9: "could not look" is not
// "has no date"), the healthy root's hits are kept, and a single failing
// file under a healthy root stays a per-file problem (files_skipped_problems),
// never root_lost and never a "no creation date" count.
//
// RED NOTE: references the created-bound surface and the new Stats counters
// of 15.2. The compile failure naming them is this file's saved RED.

import (
	"io/fs"
	"testing"
	"testing/fstest"
	"time"
)

// rootLossAfterListingFS lists its entries normally, then fails: every Stat
// of the root itself (".") and of any file fails, which is exactly a root
// that died after its listing was read. The metadata stage must probe the
// root, see it gone, and report root_lost.
type rootLossAfterListingFS struct{ inner fs.FS }

func (r rootLossAfterListingFS) Open(name string) (fs.File, error) { return r.inner.Open(name) }

func (r rootLossAfterListingFS) ReadDir(name string) ([]fs.DirEntry, error) {
	return fs.ReadDir(r.inner, name)
}

func (r rootLossAfterListingFS) Stat(name string) (fs.FileInfo, error) {
	return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrClosed}
}

// oneDeadFileFS is a healthy root where exactly one named file fails its
// metadata read; everything else works. Stat(".") succeeds (root healthy).
type oneDeadFileFS struct {
	inner fs.FS
	dead  string
}

func (o oneDeadFileFS) Open(name string) (fs.File, error) { return o.inner.Open(name) }

func (o oneDeadFileFS) ReadDir(name string) ([]fs.DirEntry, error) {
	return fs.ReadDir(o.inner, name)
}

func (o oneDeadFileFS) Stat(name string) (fs.FileInfo, error) {
	if name == o.dead {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrPermission}
	}
	return fs.Stat(o.inner, name)
}

var tu12CreatedBound = Options{
	CreatedBefore:    time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC),
	HasCreatedBefore: true,
}

func TestMetadataStage_RootLossIsFatal(t *testing.T) {
	// BS-48: a mount whose listing was read and whose root then fails, next
	// to a healthy work tree. The healthy root's hits still appear, and the
	// answer is truncated with root_lost naming the dead root.
	healthy := fstest.MapFS{"alive.txt": {Data: []byte("alive body")}}
	res, err := Search(t.Context(), []Root{
		{Name: "", FS: healthy},
		{Name: "m", FS: rootLossAfterListingFS{inner: fstest.MapFS{"gone.txt": {Data: []byte("x")}}}},
	}, tu12CreatedBound)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if !res.Truncated || res.TruncatedReason != ReasonRootLost {
		t.Fatalf("BS-48/D-9: want truncated root_lost, got truncated=%v reason=%s",
			res.Truncated, res.TruncatedReason)
	}
	if res.TruncatedRoot != "m" {
		t.Fatalf("BS-48: TruncatedRoot must name the dead root, got %q", res.TruncatedRoot)
	}
	foundAlive := false
	for _, h := range res.Hits {
		if h.Path == "alive.txt" {
			foundAlive = true
		}
	}
	if !foundAlive {
		t.Fatalf("BS-48: the healthy root's hit must survive, got %v", hitPaths2205(res.Hits))
	}

	// Contrast: ONE unreadable file under a healthy root is a per-file
	// problem — truncated stays false, the file is counted in
	// FilesSkippedProblems, and it is NOT counted as "no creation date".
	resOne, err := Search(t.Context(), []Root{
		{Name: "", FS: oneDeadFileFS{
			inner: fstest.MapFS{"dead.txt": {Data: []byte("x")}, "ok.txt": {Data: []byte("y")}},
			dead:  "dead.txt",
		}},
	}, tu12CreatedBound)
	if err != nil {
		t.Fatalf("single-failure search: %v", err)
	}
	if resOne.Truncated {
		t.Fatalf("a single unreadable file under a healthy root is not root_lost: reason=%s", resOne.TruncatedReason)
	}
	if resOne.Stats.FilesSkippedProblems != 1 {
		t.Fatalf("D-9: the unreadable file counts in files_skipped_problems, got %d", resOne.Stats.FilesSkippedProblems)
	}
	if resOne.Stats.FilesWithoutCreatedDate != 0 {
		t.Fatalf("D-9: an unreadable file is NOT a 'no creation date' count, got %d", resOne.Stats.FilesWithoutCreatedDate)
	}
}
