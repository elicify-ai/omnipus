package filegrep

// T-U-10 (library-search-2205-spec.md 16.2, BS-27/BS-29): list mode — with a
// filter set and no words, EVERY admitted regular file is one hit, sorted by
// path; a capped list is truncated with reason max_matches and stays sorted
// (the spec promises "sorted by path, may be cut off", never "the first N by
// path" — NB-12 — so the test asserts sorting and the count, not WHICH
// subset).
//
// RED NOTE: references Options.FileTypes of 15.2. The compile failure naming
// it is this file's saved RED.

import (
	"fmt"
	"sort"
	"testing"
	"testing/fstest"
)

func TestListMode_EmptyQueryWithFilter(t *testing.T) {
	// BS-27: two roots — the work tree plus a mount-like second root; hits
	// carry the root-name prefix ("mount/file") exactly as a words search
	// would, and the final list is sorted by path across roots.
	tree := fstest.MapFS{
		"k-B.PDF":  {Data: []byte("%PDF")},
		"k-a.pdf":  {Data: []byte("%PDF")},
		"keep.txt": {Data: []byte("not a pdf")},
	}
	mount := fstest.MapFS{
		"m.pdf": {Data: []byte("%PDF")},
	}
	res, err := Search(t.Context(), []Root{
		{Name: "", FS: tree},
		{Name: "docs", FS: mount},
	}, Options{Query: "", Case: CaseSmart, FileTypes: []string{"pdfs"}})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	got := make([]string, 0, len(res.Hits))
	for _, h := range res.Hits {
		got = append(got, h.Path)
		if h.Kind != KindName || h.IsDir {
			t.Fatalf("list mode: every hit is a name hit on a file, got %+v", h)
		}
	}
	want := []string{"docs/m.pdf", "k-B.PDF", "k-a.pdf"}
	if len(got) != len(want) {
		t.Fatalf("BS-27: got %v, want exactly %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("BS-27: got %v, want exactly %v (sorted by path)", got, want)
		}
	}

	// BS-29: more matches than the cap — 1,200 PDFs, match cap 1,000: exactly
	// 1,000 hits, still sorted, truncated with max_matches. No claim about
	// WHICH 1,000 (NB-12).
	big := fstest.MapFS{}
	for i := 0; i < 1200; i++ {
		big[fmt.Sprintf("d%02d/f%04d.pdf", i%40, i)] = &fstest.MapFile{Data: []byte("%PDF")}
	}
	resCapped, err := Search(t.Context(), oneRootFS2205(big), Options{
		Query: "", Case: CaseSmart, FileTypes: []string{"pdfs"},
		Limits: Limits{Matches: 1000},
	})
	if err != nil {
		t.Fatalf("capped search: %v", err)
	}
	if !resCapped.Truncated || resCapped.TruncatedReason != ReasonMaxMatches {
		t.Fatalf("BS-29: want truncated with max_matches, got truncated=%v reason=%s",
			resCapped.Truncated, resCapped.TruncatedReason)
	}
	if len(resCapped.Hits) != 1000 {
		t.Fatalf("BS-29: want 1000 hits at the cap, got %d", len(resCapped.Hits))
	}
	paths := make([]string, 0, len(resCapped.Hits))
	for _, h := range resCapped.Hits {
		paths = append(paths, h.Path)
	}
	if !sort.StringsAreSorted(paths) {
		t.Fatalf("BS-29: a capped list is still sorted by path (NB-12 says only that), got an unsorted list")
	}
	seen := map[string]bool{}
	for _, p := range paths {
		if seen[p] {
			t.Fatalf("BS-29: duplicate hit path %q", p)
		}
		seen[p] = true
	}
}
