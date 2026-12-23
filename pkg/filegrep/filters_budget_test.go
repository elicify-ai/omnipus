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
