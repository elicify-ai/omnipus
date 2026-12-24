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
	"sync/atomic"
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

// tu01Sec1Roots2205 builds the same root WITH the SEC-1 safe-open capability
// wired (Root.OpenRegular, c1e7d51ba's field): 15.2 (Linux creation read)
// reports the creation date UNKNOWN for "a root without the capability", and
// SEC-1 requires every root a caller passes to supply it. Tests that assert a
// REAL creation date (or its honest absence per disk) on Linux use this one.
// The bound is closed with the test.
func tu01Sec1Roots2205(t *testing.T, dir string) []Root {
	t.Helper()
	bound, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("open root: %v", err)
	}
	t.Cleanup(func() { _ = bound.Close() })
	return []Root{{
		Name:        "",
		FS:          os.DirFS(dir),
		OpenRegular: func(name string) (fs.File, error) { return OpenRegularIn(bound, name) },
	}}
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

	res, err := Search(t.Context(), tu01Sec1Roots2205(t, dir), Options{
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
	for _, name := range []string{"pass-a.pdf", "pass-b.pdf"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("%PDF"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"rejT-c.png", "rejT-d.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("png"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Size-rejected: over the test's own 1,000-byte max.
	if err := os.WriteFile(filepath.Join(dir, "rejS-e.pdf"), []byte(strings.Repeat("x", 2_001)), 0o600); err != nil {
		t.Fatal(err)
	}
	// Modified-rejected: last modified 400 days ago, bound is last 7 days.
	oldPDF := filepath.Join(dir, "rejM-f.pdf")
	if err := os.WriteFile(oldPDF, []byte("%PDF"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-400 * 24 * time.Hour)
	if err := os.Chtimes(oldPDF, old, old); err != nil {
		t.Fatal(err)
	}
	counting := newCountingFS2205(os.DirFS(dir))
	bound, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("open root: %v", err)
	}
	t.Cleanup(func() { _ = bound.Close() })

	// List mode (no words), every bound class in play, with the SEC-1
	// capability wired so the creation read goes through the root's own
	// OpenRegular (recorded in the safeopen slot, invisible to the generic
	// op buckets). Since SEC-6 the same capability also carries the walk's
	// ignore-file probes — both names, even when absent, in this flat tree —
	// so they are classified by exact basename like oneCountingRoot2205 and
	// safeopen keeps meaning exactly the opens charged to candidates (F6).
	roots := []Root{{
		Name: "",
		FS:   counting,
		OpenRegular: func(name string) (fs.File, error) {
			if base := filepath.Base(name); base == ".gitignore" || base == ".ignore" {
				counting.record("ignoreopen", name)
			} else {
				counting.recordSafeOpen(name)
			}
			return OpenRegularIn(bound, name)
		},
	}}
	// The per-disk decision (R4-N2, chief ruling: no "either is fine"):
	// known births admit exactly the two passing candidates; unknown births
	// admit NOTHING under the created bound and count both candidates as
	// unknown. The capability-call accounting below is the same in both
	// cases — the creation open is attempted for every candidate that
	// passed the cheap bounds, whether the disk then reports a date.
	supported := tu14DiskReportsBirthTime(t, dir)
	res, err := Search(t.Context(), roots, Options{
		Query: "", Case: CaseSmart,
		FileTypes:        []string{"pdfs"},
		MaxSizeBytes:     1000,
		HasMaxSizeBytes:  true,
		ModifiedAfter:    time.Now().Add(-7 * 24 * time.Hour),
		HasModifiedAfter: true,
		CreatedBefore:    time.Now().Add(time.Hour),
		HasCreatedBefore: true,
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if supported {
		if len(res.Hits) != 2 {
			t.Fatalf("fixture broken: exactly the two passing candidates must be listed, got %v", hitPaths2205(res.Hits))
		}
		if res.Stats.FilesWithoutCreatedDate != 0 {
			t.Fatalf("BS-14: every creation date known -> count 0, got %d", res.Stats.FilesWithoutCreatedDate)
		}
	} else {
		if len(res.Hits) != 0 {
			t.Fatalf("15.2: a disk without birth time must admit nothing under a created bound, got %v", hitPaths2205(res.Hits))
		}
		if res.Stats.FilesWithoutCreatedDate != 2 {
			t.Fatalf("BS-43: both candidates must count as having no creation date, got %d", res.Stats.FilesWithoutCreatedDate)
		}
	}
	type bucket struct{ generic, safe int }
	ops := map[string]bucket{}
	for _, op := range counting.snapshot() {
		base := filepath.Base(op.path)
		if !strings.HasPrefix(base, "pass") && !strings.HasPrefix(base, "rejT") &&
			!strings.HasPrefix(base, "rejS") && !strings.HasPrefix(base, "rejM") {
			continue
		}
		b := ops[base]
		if op.kind == "safeopen" {
			b.safe++
		} else {
			b.generic++
		}
		ops[base] = b
	}
	for name, b := range ops {
		switch {
		case strings.HasPrefix(name, "rejT"):
			// The type check needs only the name: never any read.
			if b.generic != 0 || b.safe != 0 {
				t.Fatalf("8.2: %s failed the type check and must never be read, got %d generic + %d safe opens", name, b.generic, b.safe)
			}
		case strings.HasPrefix(name, "rejS"), strings.HasPrefix(name, "rejM"):
			// One authorised metadata read at most; NEVER the creation open.
			if b.generic > 1 {
				t.Fatalf("8.2: %s got more than the one authorised metadata read (%d)", name, b.generic)
			}
			if b.safe != 0 {
				t.Fatalf("8.2: %s failed size/modified and must never be opened for its creation date, got %d safe opens", name, b.safe)
			}
		default: // pass-*
			if b.generic > 1 {
				t.Fatalf("8.2: more than one generic read per passing candidate (the authorised metadata read), %s got %d", name, b.generic)
			}
			if b.safe != 1 {
				t.Fatalf("8.2: %s passed every cheap bound and must show its ONE creation open, got %d", name, b.safe)
			}
		}
	}
	if got := counting.safeOpenCount2205(); got != 2 {
		t.Fatalf("8.2: exactly the two candidates that passed the cheap bounds may pay the creation open, got %d safe opens", got)
	}
	// The classification is load-bearing (F6): the flat tree's two ignore
	// probes must appear separately, at their exact count.
	if got := countKind2205(counting.snapshot(), "ignoreopen"); got != 2 {
		t.Fatalf("SEC-6: the flat tree's two ignore probes must be classified separately and appear exactly, got %d", got)
	}
}

// TestCreatedTime_ReadFailureUnderHealthyRoot is T-U-17 (BS-15): one file
// whose creation OPEN fails while the root stays healthy is counted
// unreadable (files_skipped_problems), never "no creation date", never
// listed, never root_lost. The failure lives in the SEC-1 CAPABILITY, not in
// a Stat: the metadata stat stays healthy for every file, because a failing
// Stat makes readMeta skip the file before the creation read is ever
// attempted and the test would pass at the wrong stage.
func TestCreatedTime_ReadFailureUnderHealthyRoot(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "broken.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fine.txt"), []byte("y"), 0o600); err != nil {
		t.Fatal(err)
	}

	bound, berr := os.OpenRoot(dir)
	if berr != nil {
		t.Fatalf("open root: %v", berr)
	}
	t.Cleanup(func() { _ = bound.Close() })
	var capCalls, capBroken atomic.Int64
	res, err := Search(t.Context(), []Root{{
		Name: "root",
		FS:   os.DirFS(dir),
		OpenRegular: func(name string) (fs.File, error) {
			capCalls.Add(1)
			if name == "broken.txt" {
				capBroken.Add(1)
				return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
			}
			return OpenRegularIn(bound, name)
		},
	}}, Options{
		Query:           "",
		Case:            CaseSmart,
		CreatedAfter:    time.Now().Add(-time.Hour),
		HasCreatedAfter: true,
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	// The advertised stage: the failing capability was ATTEMPTED for the
	// broken file, and the healthy file's read went through the same
	// capability (15.2 SEC-1: the creation read is the capability).
	if capBroken.Load() == 0 {
		t.Fatal("BS-15: the failing capability was never reached for broken.txt — the fixture failed at the wrong stage")
	}
	if capCalls.Load() < 2 {
		t.Fatal("BS-15: fine.txt's creation read must go through the same capability")
	}
	if res.Truncated {
		t.Fatalf("BS-15: a healthy root with one failing open is not root_lost: reason=%s", res.TruncatedReason)
	}
	// 15.2: "open failure → error (then root probe)" — the root probe finds a
	// healthy root, so the failure is a per-file problem (D-9/BS-15), never
	// root_lost and never the unknown-date count.
	if res.Stats.FilesSkippedProblems != 1 {
		t.Fatalf("BS-15/D-9: the unreadable file counts as a per-file problem, got %d", res.Stats.FilesSkippedProblems)
	}
	// "Could not look" is NOT "has no date" (D-9/BS-15): broken.txt must not
	// be in the count. The count therefore holds only fine.txt, and only when
	// this disk reports birth times at all (15.2: the capability's statx read
	// is unknown on a disk without birth time) — the test's own probe decides,
	// exactly as T-U-14.
	if res.Stats.FilesWithoutCreatedDate != boolToInt2205(!tu14DiskReportsBirthTime(t, dir)) {
		t.Fatalf("BS-15/D-9: the count must hold fine.txt alone (1 when the disk has no birth time, 0 when it does), got %d",
			res.Stats.FilesWithoutCreatedDate)
	}
	// CR-06: the root carries Name "root", so the engine reports paths
	// prefixed with it (filegrep.go::reportedPath) — the assertions below use
	// the EXACT reported paths, never the bare file names.
	const (
		reportedBroken = "root/broken.txt"
		reportedFine   = "root/fine.txt"
	)
	// R4-N2: the per-disk decision picks the exact hit expectation — known
	// births list exactly the healthy file under its reported path; unknown
	// births admit nothing (fine.txt's own unknown count is asserted above).
	// Never "either is fine".
	if tu14DiskReportsBirthTime(t, dir) {
		foundFine := 0
		for _, h := range res.Hits {
			if h.Path == reportedBroken {
				t.Fatal("BS-15: the unreadable file must not be listed")
			}
			if h.Path == reportedFine {
				foundFine++
			}
		}
		if len(res.Hits) != 1 || foundFine != 1 {
			t.Fatalf("BS-15: exactly the healthy file must be listed under its reported path %q, got %v", reportedFine, hitPaths2205(res.Hits))
		}
	} else {
		if len(res.Hits) != 0 {
			t.Fatalf("15.2: a disk without birth time admits nothing under a created bound, got %v", hitPaths2205(res.Hits))
		}
	}
}

func boolToInt2205(b bool) int {
	if b {
		return 1
	}
	return 0
}
