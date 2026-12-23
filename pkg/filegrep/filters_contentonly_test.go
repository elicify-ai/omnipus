package filegrep

// T-U-22 (library-search-2205-spec.md 16.2, BS-50; DS-7; E-23): content-only
// hits obey every filter exactly like name hits and carry the same metadata;
// the rejected twin of each pair is counted, never listed; with NO filter,
// both twins of every pair are content hits carrying size and modified time.
//
// RED NOTE: references the Options filter surface and Hit metadata of 15.2.
// The compile failure naming them is this file's saved RED.

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// tu22Tree is DS-7 (folder "Content"; every file's TEXT contains "invoice",
// no file's name does): three admitted/rejected twins, one per filter kind.
func tu22Tree(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "Content"), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name string, size int, mod time.Time) {
		t.Helper()
		p := filepath.Join(dir, "Content", name)
		body := make([]byte, size)
		copy(body, "the invoice amount is due\n")
		if err := os.WriteFile(p, body, 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatalf("chtimes %s: %v", name, err)
		}
	}
	now := time.Now()
	write("c-a.txt", 64, now.Add(-time.Hour))          // Documents: admitted
	write("c-a.json", 64, now.Add(-time.Hour))         // Documents: rejected (type)
	write("c-small.txt", 2_000, now.Add(-time.Hour))   // Under 100 KB: admitted
	write("c-big.txt", 2_000_000, now.Add(-time.Hour)) // Under 100 KB: rejected (size)
	write("c-new.txt", 64, now.Add(-time.Hour))        // Last 30 days: admitted
	write("c-old.txt", 64, now.Add(-400*24*time.Hour)) // Last 30 days: rejected (modified)
	return dir
}

// tu22ContentSearch runs the word "invoice" (name never matches) with the
// given options and returns the hit paths.
func tu22ContentSearch(t *testing.T, dir string, opts Options) []string {
	t.Helper()
	opts.Query = "invoice"
	opts.Case = CaseInsensitive
	res, err := Search(t.Context(), tu01Roots(t, dir), opts)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	for _, h := range res.Hits {
		if h.Kind != KindContent {
			t.Fatalf("BS-50: every hit must be a content hit (no name contains the word), got %+v", h)
		}
	}
	return hitPaths2205(res.Hits)
}

func tu22Opts(mod time.Time) Options {
	d30 := mod.AddDate(0, 0, -29)
	y, m, d := d30.Date()
	startOfDay := time.Date(y, m, d, 0, 0, 0, 0, mod.Location())
	return Options{ModifiedAfter: startOfDay, HasModifiedAfter: true}
}

func TestFilter_ContentOnlyHits(t *testing.T) {
	dir := tu22Tree(t)
	content := filepath.Join(dir, "Content")

	// Documents: only c-a.txt; the json twin is counted outside the type
	// filter.
	typeOpts := Options{FileTypes: []string{"documents"}}
	gotDocs := tu22ContentSearch(t, content, typeOpts)
	if len(gotDocs) != 1 || filepath.Base(gotDocs[0]) != "c-a.txt" {
		t.Fatalf("Documents: got %v, want exactly c-a.txt", gotDocs)
	}
	resDocs, err := Search(t.Context(), tu01Roots(t, content), func() Options { o := typeOpts; o.Query = "invoice"; return o }())
	if err != nil {
		t.Fatal(err)
	}
	if resDocs.Stats.FilesFilteredType != 1 {
		t.Fatalf("Documents: the rejected twin must be counted, got %d", resDocs.Stats.FilesFilteredType)
	}

	// Under 100 KB: only c-small.txt; c-big.txt counted outside the size
	// filter.
	sizeOpts := Options{MaxSizeBytes: 102_399, HasMaxSizeBytes: true}
	gotSize := tu22ContentSearch(t, content, sizeOpts)
	if len(gotSize) != 1 || filepath.Base(gotSize[0]) != "c-small.txt" {
		t.Fatalf("Under 100 KB: got %v, want exactly c-small.txt", gotSize)
	}
	resSize, err := Search(t.Context(), tu01Roots(t, content), func() Options { o := sizeOpts; o.Query = "invoice"; return o }())
	if err != nil {
		t.Fatal(err)
	}
	if resSize.Stats.FilesFilteredMetadata != 1 {
		t.Fatalf("Under 100 KB: the rejected twin must be counted, got %d", resSize.Stats.FilesFilteredMetadata)
	}

	// Modified last 30 days: only c-new.txt; c-old.txt counted outside the
	// date filter.
	now := time.Now()
	modOpts := tu22Opts(now)
	gotMod := tu22ContentSearch(t, content, modOpts)
	if len(gotMod) != 1 || filepath.Base(gotMod[0]) != "c-new.txt" {
		t.Fatalf("Last 30 days: got %v, want exactly c-new.txt", gotMod)
	}
	resMod, err := Search(t.Context(), tu01Roots(t, content), func() Options { o := modOpts; o.Query = "invoice"; return o }())
	if err != nil {
		t.Fatal(err)
	}
	if resMod.Stats.FilesFilteredMetadata != 1 {
		t.Fatalf("Last 30 days: the rejected twin must be counted, got %d", resMod.Stats.FilesFilteredMetadata)
	}

	// No filter: BOTH twins of every pair are content hits carrying size and
	// modified time.
	resNone, err := Search(t.Context(), tu01Roots(t, content), Options{Query: "invoice", Case: CaseInsensitive})
	if err != nil {
		t.Fatal(err)
	}
	if len(resNone.Hits) != 6 {
		t.Fatalf("no filter: all six files are content hits, got %d (%v)", len(resNone.Hits), hitPaths2205(resNone.Hits))
	}
	for _, h := range resNone.Hits {
		if h.Size == 0 || h.ModTime.IsZero() {
			t.Fatalf("E-23: content hit %q must carry size and modified time with no filter, got size=%d mod=%v",
				h.Path, h.Size, h.ModTime)
		}
	}
}
