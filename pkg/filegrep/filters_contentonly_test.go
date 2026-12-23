package filegrep

// T-U-22 (library-search-2205-spec.md 16.2, BS-50; DS-7; E-23): content-only
// hits obey every filter exactly like name hits and carry the same metadata;
// the rejected twin of each pair is counted, never listed; with NO filter,
// both twins of each pair are content hits carrying size and modified time.
//
// Each pair gets its OWN folder: BS-50 pins "for each filter only the
// admitted file is a hit", which a shared folder would break — DS-7's
// admitted twins share extensions (three .txt files), so a Documents search
// over one folder would admit all of them. The bodies are real text (FR-005:
// NUL-padded buffers are binary and never content-scanned).
//
// RED NOTE: references the Options filter surface and Hit metadata of 15.2.
// The compile failure naming them is this file's saved RED.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tu22PairDir writes one DS-7 pair into its own temp folder: admitted and
// rejected twin, each with text containing "invoice" EXACTLY ONCE (one
// matching line = one hit; BS-50 counts files, not occurrences), padded with
// plain filler to the requested size. NUL padding would make the file binary
// and never content-scanned (FR-005).
func tu22PairDir(t *testing.T, admitted, rejected string, admitSize, rejectSize int64, admitMod, rejectMod time.Time) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name string, size int64, mod time.Time) {
		t.Helper()
		p := filepath.Join(dir, name)
		var b strings.Builder
		b.WriteString("the invoice amount is due\n") // the one occurrence
		if pad := int(size) - b.Len(); pad > 0 {
			b.WriteString(strings.Repeat("x", pad))
		}
		if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatalf("chtimes %s: %v", name, err)
		}
	}
	write(admitted, admitSize, admitMod)
	write(rejected, rejectSize, rejectMod)
	return dir
}

// tu22ContentSearch runs the word "invoice" (no name contains it) with the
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

// tu22Opts builds the "Modified: Last 30 days" bound (D-4: local calendar
// days; start = 30 days back at local midnight).
func tu22Opts(mod time.Time) Options {
	d30 := mod.AddDate(0, 0, -29)
	y, m, d := d30.Date()
	startOfDay := time.Date(y, m, d, 0, 0, 0, 0, mod.Location())
	return Options{ModifiedAfter: startOfDay, HasModifiedAfter: true}
}

func TestFilter_ContentOnlyHits(t *testing.T) {
	now := time.Now()
	hourAgo := now.Add(-time.Hour)

	// DS-7 pair 1: Documents — c-a.txt (.txt) admitted, c-a.json (Code) is
	// the rejected twin, counted outside the type filter.
	docsDir := tu22PairDir(t, "c-a.txt", "c-a.json", 64, 64, hourAgo, hourAgo)
	gotDocs := tu22ContentSearch(t, docsDir, Options{FileTypes: []string{"documents"}})
	if len(gotDocs) != 1 || filepath.Base(gotDocs[0]) != "c-a.txt" {
		t.Fatalf("Documents: got %v, want exactly c-a.txt", gotDocs)
	}
	resDocs, err := Search(t.Context(), tu01Roots(t, docsDir), Options{Query: "invoice", Case: CaseInsensitive, FileTypes: []string{"documents"}})
	if err != nil {
		t.Fatal(err)
	}
	if resDocs.Stats.FilesFilteredType != 1 {
		t.Fatalf("Documents: the rejected twin must be counted, got %d", resDocs.Stats.FilesFilteredType)
	}

	// DS-7 pair 2: Under 100 KB — c-small.txt (2,000 bytes) admitted,
	// c-big.txt (2,000,000) rejected, counted outside the date/size filter.
	sizeDir := tu22PairDir(t, "c-small.txt", "c-big.txt", 2_000, 2_000_000, hourAgo, hourAgo)
	gotSize := tu22ContentSearch(t, sizeDir, Options{MaxSizeBytes: 102_399, HasMaxSizeBytes: true})
	if len(gotSize) != 1 || filepath.Base(gotSize[0]) != "c-small.txt" {
		t.Fatalf("Under 100 KB: got %v, want exactly c-small.txt", gotSize)
	}
	resSize, err := Search(t.Context(), tu01Roots(t, sizeDir), Options{Query: "invoice", Case: CaseInsensitive, MaxSizeBytes: 102_399, HasMaxSizeBytes: true})
	if err != nil {
		t.Fatal(err)
	}
	if resSize.Stats.FilesFilteredMetadata != 1 {
		t.Fatalf("Under 100 KB: the rejected twin must be counted, got %d", resSize.Stats.FilesFilteredMetadata)
	}

	// DS-7 pair 3: Modified last 30 days — c-new.txt (1 hour ago) admitted,
	// c-old.txt (400 days ago) rejected.
	modOpts := tu22Opts(now)
	modDir := tu22PairDir(t, "c-new.txt", "c-old.txt", 64, 64, hourAgo, now.Add(-400*24*time.Hour))
	gotMod := tu22ContentSearch(t, modDir, modOpts)
	if len(gotMod) != 1 || filepath.Base(gotMod[0]) != "c-new.txt" {
		t.Fatalf("Last 30 days: got %v, want exactly c-new.txt", gotMod)
	}
	resMod, err := Search(t.Context(), tu01Roots(t, modDir), func() Options { o := modOpts; o.Query = "invoice"; o.Case = CaseInsensitive; return o }())
	if err != nil {
		t.Fatal(err)
	}
	if resMod.Stats.FilesFilteredMetadata != 1 {
		t.Fatalf("Last 30 days: the rejected twin must be counted, got %d", resMod.Stats.FilesFilteredMetadata)
	}

	// No filter: BOTH files of EVERY pair are content hits carrying size and
	// modified time (BS-50's closing "And", E-23) — all three pair folders.
	for pair, pairDir := range map[string]string{
		"Documents pair":    docsDir,
		"Under 100 KB pair": sizeDir,
		"Last 30 days pair": modDir,
	} {
		resNone, err := Search(t.Context(), tu01Roots(t, pairDir), Options{Query: "invoice", Case: CaseInsensitive})
		if err != nil {
			t.Fatalf("no-filter search (%s): %v", pair, err)
		}
		if len(resNone.Hits) != 2 {
			t.Fatalf("no filter (%s): both pair files are content hits, got %d (%v)", pair, len(resNone.Hits), hitPaths2205(resNone.Hits))
		}
		for _, h := range resNone.Hits {
			if h.Size == 0 || h.ModTime.IsZero() {
				t.Fatalf("E-23 (%s): content hit %q must carry size and modified time with no filter, got size=%d mod=%v",
					pair, h.Path, h.Size, h.ModTime)
			}
		}
	}
}
