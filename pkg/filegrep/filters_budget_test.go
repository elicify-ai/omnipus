package filegrep

// T-U-08 (library-search-2205-spec.md 16.2, BS-49; 8.2 bounds; D-14): every
// candidate is charged to the Files budget BEFORE any type or metadata check,
// so 500 candidates that all fail a created range with a Files limit of 10
// stop at max_files with at most 10 creation/metadata reads performed —
// rejected candidates consume the budget exactly like admitted ones.
//
// RED NOTE: references the created-bound surface and FilesBudget accounting
// of 15.2. The compile failure naming them is this file's saved RED. The
// "at most 10 reads" oracle comes from the spec (8.2: "with a Files limit of
// N, metadata reads are <= N"), never from the code.

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/fstest"
)

func TestFilter_CandidatesChargeFilesBudget(t *testing.T) {
	// 500 files on the in-memory FS: every one fails the created bound
	// (unknown creation date), so every candidate is a rejection.
	tree := fstest.MapFS{}
	for i := 0; i < 500; i++ {
		tree[fmt.Sprintf("bulk%03d.txt", i)] = &fstest.MapFile{Data: []byte("body")}
	}
	counting := newCountingFS2205(tree)

	res, err := Search(t.Context(), oneRootFS2205(counting), Options{
		Query: "", Case: CaseSmart,
		CreatedAfter: tu02Now, HasCreatedAfter: true,
		Limits: Limits{Files: 10},
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if !res.Truncated || res.TruncatedReason != ReasonMaxFiles {
		t.Fatalf("BS-49: want truncated with max_files, got truncated=%v reason=%s",
			res.Truncated, res.TruncatedReason)
	}
	// D-14 charges a candidate to the budget at VISIT time, and the
	// pre-change engine (bounds_test.go::TestFileGrep_BoundsMatrix "max_files",
	// kept unchanged by 16.4) pins FilesVisited = limit+1 on truncation —
	// "visits the file that trips the cap". Allow that same limit+1 here.
	if res.Stats.FilesVisited > 11 {
		t.Fatalf("D-14: candidates must stop at the Files limit (+1 for the file that trips the cap), FilesVisited=%d", res.Stats.FilesVisited)
	}
	// 8.2: with a Files limit of N, metadata reads are <= N. The counting
	// wrapper sees every per-file metadata read the engine performs as a
	// stat/open of a candidate file; directory traversals and ignore-file
	// reads are not metadata reads and are excluded by path shape.
	metadataReads := 0
	for _, op := range counting.snapshot() {
		isMetadata := (op.kind == "stat" || op.kind == "open") &&
			len(op.path) > 4 && op.path[len(op.path)-4:] == ".txt"
		if isMetadata {
			metadataReads++
		}
	}
	if metadataReads > 10 {
		t.Fatalf("BS-49: %d metadata reads for a Files limit of 10 — rejected candidates must consume the budget (D-14), not bypass it", metadataReads)
	}
}

// TestFilter_BudgetObserveCreationOpens is T-U-08's second leg (8.2 bounds;
// SEC-1): the same 500-candidate / limit-10 budget shape over a REAL tree
// with the SEC-1 capability actually wired, so the counted work includes the
// creation opens themselves — the in-memory leg above cannot observe them
// (an in-memory root has no capability and its candidates are unknown-created
// by 15.2). Every candidate fails the created bound, so each pays at most its
// one authorised metadata read plus the one creation open before rejection,
// and neither class may exceed the Files limit.
func TestFilter_BudgetObserveCreationOpens(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 500; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("bulk%03d.txt", i)), []byte("body"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	counting := newCountingFS2205(os.DirFS(dir))
	bound, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("open root: %v", err)
	}
	t.Cleanup(func() { _ = bound.Close() })

	// Since SEC-6 the same capability also carries the walk's ignore-file
	// probes (both names, even when absent, in this flat tree), so they are
	// classified by exact basename like oneCountingRoot2205 (F6) and the
	// budget below counts CANDIDATE opens only.
	res, err := Search(t.Context(), []Root{{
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
	}}, Options{
		Query: "", Case: CaseSmart,
		CreatedAfter: tu02Now, HasCreatedAfter: true,
		Limits: Limits{Files: 10},
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if !res.Truncated || res.TruncatedReason != ReasonMaxFiles {
		t.Fatalf("BS-49: want truncated with max_files, got truncated=%v reason=%s",
			res.Truncated, res.TruncatedReason)
	}
	if res.Stats.FilesVisited > 11 {
		t.Fatalf("D-14: candidates must stop at the Files limit (+1 for the file that trips the cap), FilesVisited=%d", res.Stats.FilesVisited)
	}
	metadataReads := 0
	for _, op := range counting.snapshot() {
		isMetadata := (op.kind == "stat" || op.kind == "open") &&
			len(op.path) > 4 && op.path[len(op.path)-4:] == ".txt"
		if isMetadata {
			metadataReads++
		}
	}
	if metadataReads > 10 {
		t.Fatalf("BS-49: %d metadata reads for a Files limit of 10 — rejected candidates must consume the budget (D-14), not bypass it", metadataReads)
	}
	// The creation opens are observed through the wired capability. The
	// classification above is load-bearing: candidate opens and the two
	// ignore probes are counted separately, each at its own oracle.
	candidateOpens := counting.safeOpenCount2205()
	if ignoreOpens := countKind2205(counting.snapshot(), "ignoreopen"); ignoreOpens != 2 {
		t.Fatalf("SEC-6: the flat tree's two ignore probes must appear separately at exactly 2, got %d", ignoreOpens)
	}
	if runtime.GOOS == "linux" {
		// 16.5's Linux scope: the creation read IS the wired capability, so
		// candidates pay their opens here. The positive control keeps the
		// bound honest (a wiring break would otherwise make it vacuous), and
		// 8.2 caps them at the Files limit: "at most one additional open per
		// candidate that passed type, size and modified".
		if candidateOpens == 0 {
			t.Fatal("SEC-1: the wired capability never ran for a candidate — the creation-open bound below would measure nothing")
		}
		if candidateOpens > 10 {
			t.Fatalf("8.2: %d creation opens for a Files limit of 10 — candidates rejected by the created bound must not pay beyond the budget", candidateOpens)
		}
	} else {
		// Darwin/Windows: creation dates ride the stat record the walk
		// already holds, so the capability must not run for candidates at
		// all — exact zero, not a looser bound. (Windows never enters the
		// walk's capability path any more than darwin does; the same oracle
		// applies.)
		if candidateOpens != 0 {
			t.Fatalf("8.2: %d candidate capability opens on %s — creation dates ride the stat record here and no candidate may pay an open", candidateOpens, runtime.GOOS)
		}
	}
}
