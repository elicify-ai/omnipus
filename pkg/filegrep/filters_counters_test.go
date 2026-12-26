package filegrep

// T-U-07 (library-search-2205-spec.md 16.2, BS-25): rejection counters count
// a file ONCE, at the FIRST check it fails (D-7): type rejections in
// FilesFilteredType, date/size rejections (unknown creation date included) in
// FilesFilteredMetadata. Type is checked before metadata (15.2's per-file
// order), so a file failing both counts only in the type counter.
//
// RED NOTE: references the Options filter surface and the new Stats counters
// of 15.2. The compile failure naming them is this file's saved RED.

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestFilter_TypeAndMetadataCounters(t *testing.T) {
	// Mixed tree: 3 files fail the type filter (.png with types=[pdfs]);
	// 5 .pdf files then fail the size bound (all bigger than 10 bytes);
	// 2 .pdf files pass everything.
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	for _, n := range []string{"c1.png", "c2.png", "c3.png"} {
		write(n, "img")
	}
	for _, n := range []string{"p1.pdf", "p2.pdf", "p3.pdf", "p4.pdf", "p5.pdf"} {
		write(n, "some longer pdf content so it exceeds ten bytes")
	}
	write("p6.pdf", "%PDF")
	write("p7.pdf", "%PDF")

	opts := Options{
		Query: "", Case: CaseSmart,
		FileTypes:    []string{"pdfs"},
		MinSizeBytes: 0, HasMinSizeBytes: true, // any bound activates the metadata stage
		MaxSizeBytes: 10, HasMaxSizeBytes: true,
	}
	res, err := Search(t.Context(), tu01Roots(t, dir), opts)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if res.Stats.FilesFilteredType != 3 {
		t.Fatalf("FilesFilteredType = %d, want 3 (BS-25: exactly the three .png files)", res.Stats.FilesFilteredType)
	}
	if res.Stats.FilesFilteredMetadata != 5 {
		t.Fatalf("FilesFilteredMetadata = %d, want 5 (the five oversized .pdf files)", res.Stats.FilesFilteredMetadata)
	}
	if res.Stats.FilesVisited != 10 {
		t.Fatalf("FilesVisited = %d, want 10 (D-14: every candidate, rejected ones included)", res.Stats.FilesVisited)
	}
	if len(res.Hits) != 2 {
		t.Fatalf("hits = %v, want exactly p6.pdf and p7.pdf", hitNames2205(res.Hits))
	}

	// All-rejected case: every candidate fails the type filter.
	resAll, err := Search(t.Context(), oneRootFS2205(fstest.MapFS{
		"x.png": {Data: []byte("a")},
		"y.gif": {Data: []byte("b")},
	}), Options{Query: "", FileTypes: []string{"pdfs"}})
	if err != nil {
		t.Fatalf("all-rejected search: %v", err)
	}
	if resAll.Stats.FilesFilteredType != 2 || resAll.Stats.FilesFilteredMetadata != 0 {
		t.Fatalf("all-rejected: type=%d metadata=%d, want 2/0 (D-7: first failing check only)",
			resAll.Stats.FilesFilteredType, resAll.Stats.FilesFilteredMetadata)
	}
	if len(resAll.Hits) != 0 {
		t.Fatalf("all-rejected: no hits allowed, got %v", hitNames2205(resAll.Hits))
	}

	// Unknown-created subset: with a created bound on the in-memory FS every
	// candidate passes type (unset) and size/modified (unset) and then fails
	// on the unknown creation date: FilesFilteredType=0,
	// FilesFilteredMetadata=N, FilesWithoutCreatedDate=N.
	resUnknown, err := Search(t.Context(), oneRootFS2205(tu03Tree(4, 0)), Options{
		CreatedBefore: tu02Now, HasCreatedBefore: true,
	})
	if err != nil {
		t.Fatalf("unknown-created search: %v", err)
	}
	if resUnknown.Stats.FilesFilteredType != 0 {
		t.Fatalf("unknown-created: FilesFilteredType = %d, want 0", resUnknown.Stats.FilesFilteredType)
	}
	if resUnknown.Stats.FilesFilteredMetadata != 4 || resUnknown.Stats.FilesWithoutCreatedDate != 4 {
		t.Fatalf("unknown-created: metadata=%d unknown=%d, want 4/4 (D-7/D-15)",
			resUnknown.Stats.FilesFilteredMetadata, resUnknown.Stats.FilesWithoutCreatedDate)
	}
}
