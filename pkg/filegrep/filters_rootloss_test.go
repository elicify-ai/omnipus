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

// rootLossAfterListingFS stays healthy until its listing has been read, and
// dies only once the metadata stage begins: from the first candidate Stat
// on, EVERY Stat fails — the candidate's and the engine's root re-probe
// (perFileFailure). The old shape failed every Stat including ".", so
// walkRoot's initial root check failed before any listing and the test
// passed at the wrong stage. The counters let the test prove the advertised
// stage was actually reached (listing read, candidate read attempted).
type rootLossAfterListingFS struct {
	inner         fs.FS
	listingReads  int
	candidateHits int // candidate Stats attempted after the listing
}

func (r *rootLossAfterListingFS) Open(name string) (fs.File, error) { return r.inner.Open(name) }

func (r *rootLossAfterListingFS) ReadDir(name string) ([]fs.DirEntry, error) {
	d, err := fs.ReadDir(r.inner, name)
	if err == nil {
		r.listingReads++
	}
	return d, err
}

func (r *rootLossAfterListingFS) Stat(name string) (fs.FileInfo, error) {
	if !r.listed() {
		// Before the listing: the initial root check (".") must succeed, or
		// the fixture fails at the wrong stage again.
		return fs.Stat(r.inner, name)
	}
	if name != "." {
		r.candidateHits++
	}
	// After the listing: the root is gone — candidates and the root probe
	// alike see exactly BS-48's "root then fails".
	return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrClosed}
}

func (r *rootLossAfterListingFS) listed() bool { return r.listingReads > 0 }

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

// tu12ModifiedBound drives the metadata stage with a MODIFIED bound (15.2:
// the stage runs "when any date/size bound is set"), so the healthy root's
// hit passes on its real modification time on EVERY OS — a created bound
// would exclude an in-memory root's file as unknown-created (15.2) and the
// leg would have nothing to keep.
var tu12ModifiedBound = Options{
	ModifiedBefore:    time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC),
	HasModifiedBefore: true,
}

// tu12CreatedBound is the created bound for the second leg, where the
// unknown-creation count itself is the assertion.
var tu12CreatedBound = Options{
	CreatedBefore:    time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC),
	HasCreatedBefore: true,
}

func TestMetadataStage_RootLossIsFatal(t *testing.T) {
	// BS-48: a mount whose listing was read and whose root then fails, next
	// to a healthy work tree. The healthy root's hits still appear, and the
	// answer is truncated with root_lost naming the dead root.
	healthy := fstest.MapFS{"alive.txt": {Data: []byte("alive body")}}
	dead := &rootLossAfterListingFS{inner: fstest.MapFS{"gone.txt": {Data: []byte("x")}}}
	res, err := Search(t.Context(), []Root{
		{Name: "", FS: healthy},
		{Name: "m", FS: dead},
	}, tu12ModifiedBound)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	// The fixture must have reached its ADVERTISED stage: the listing was
	// read and the failing candidate read actually happened. A root that
	// dies before either would make this test green for the wrong reason.
	if dead.listingReads == 0 {
		t.Fatal("BS-48: the fixture's listing was never read — the root failed too early")
	}
	if dead.candidateHits == 0 {
		t.Fatal("BS-48: the failing candidate metadata read never happened — the root failed before the metadata stage")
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
	// 15.2: an in-memory FS has no creation capability, so ok.txt's creation
	// date is UNKNOWN, and "unknown also FilesWithoutCreatedDate" (15.2 order
	// per file) — the count is exactly 1, and it is ok.txt, never the
	// unreadable one: "could not look" is not "has no date" (D-9/BS-15).
	if resOne.Stats.FilesWithoutCreatedDate != 1 {
		t.Fatalf("15.2: the in-memory file's unknown creation date counts, the unreadable one must not; got %d", resOne.Stats.FilesWithoutCreatedDate)
	}
}
