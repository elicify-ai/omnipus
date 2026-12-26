package filegrep

// T-U-03 (library-search-2205-spec.md 16.2, BS-12/BS-14/BS-43): files whose
// creation date the source cannot tell never match a created bound and are
// counted (D-15: every candidate, whether or not it contains the words,
// because the creation check runs before name and content matching; D-7:
// the rejection is also a files_filtered_metadata count).
//
// The in-memory file system never reports creation dates, so this file
// always exercises the "never known" branch regardless of the CI disk (16.2
// note under the test table).
//
// RED NOTE: references the created-bound surface and the new Stats counters
// of 15.2. Not implemented yet: the compile failure naming these fields is
// this file's saved RED.

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"
)

// tu03Tree builds n candidate files of which withWords contain the search
// word; every file passes hidden/ignore/glob checks (no ignore files here).
func tu03Tree(n, withWords int) fstest.MapFS {
	fsys := fstest.MapFS{}
	for i := 0; i < n; i++ {
		body := "filler text\n"
		if i < withWords {
			body = "this note mentions the word too\n"
		}
		fsys[fmt.Sprintf("f%02d.txt", i)] = &fstest.MapFile{Data: []byte(body)}
	}
	return fsys
}

func TestFilter_CreatedUnknownLeftOutAndCounted(t *testing.T) {
	// DS-6 row 1 / BS-12: 12 candidates, some containing the words. The
	// creation check precedes matching (D-15), so ALL 12 are counted and
	// none is listed — not even the ones whose text contains the word.
	for _, tc := range []struct{ n, withWords, wantCount int }{
		{12, 5, 12},
		{1, 1, 1},
	} {
		res, err := Search(t.Context(), oneRootFS2205(tu03Tree(tc.n, tc.withWords)), Options{
			Query: "word", Case: CaseInsensitive,
			CreatedAfter: tu02Now, HasCreatedAfter: true,
		})
		if err != nil {
			t.Fatalf("search (n=%d): %v", tc.n, err)
		}
		if len(res.Hits) != 0 {
			t.Fatalf("n=%d: no file may match a created bound when the source keeps no creation dates, got %d hits", tc.n, len(res.Hits))
		}
		if res.Stats.FilesWithoutCreatedDate != tc.wantCount {
			t.Fatalf("n=%d: FilesWithoutCreatedDate = %d, want %d (D-15: all candidates, words or not)",
				tc.n, res.Stats.FilesWithoutCreatedDate, tc.wantCount)
		}
		if res.Stats.FilesFilteredMetadata != tc.wantCount {
			t.Fatalf("n=%d: FilesFilteredMetadata = %d, want %d (D-7: unknown creation date is also a metadata rejection)",
				tc.n, res.Stats.FilesFilteredMetadata, tc.wantCount)
		}
		if res.Stats.FilesVisited != tc.n {
			t.Fatalf("n=%d: every candidate is still counted in FilesVisited (D-14), got %d", tc.n, res.Stats.FilesVisited)
		}
	}

	// BS-12 wording cross-check happens at the screen/agent level; the engine
	// contract here is the count itself. Guard the candidate filter: the tree
	// really holds 12 files whose text contains the word in 5 of them.
	fsys := tu03Tree(12, 5)
	res, err := Search(t.Context(), oneRootFS2205(fsys), Options{Query: "word", Case: CaseInsensitive})
	if err != nil {
		t.Fatalf("control search without a created bound: %v", err)
	}
	if len(res.Hits) != 5 {
		t.Fatalf("control: without a created bound exactly the 5 files whose text mentions the word must hit, got %d", len(res.Hits))
	}
	for _, h := range res.Hits {
		if !strings.HasSuffix(h.Path, ".txt") {
			t.Fatalf("unexpected hit path %q", h.Path)
		}
	}
}
