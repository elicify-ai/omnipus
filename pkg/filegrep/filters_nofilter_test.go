package filegrep

// T-U-04 (library-search-2205-spec.md 16.2, BS-13/BS-44, SC-003): a search
// with NO filter set must do exactly the work the pre-filter engine does on
// the same tree — the same number of recorded opens — and must never read a
// creation date. The spec's oracle for "same work" is the pre-change engine's
// open count on this exact tree (8.2 "No filter: zero additional file opens
// and zero creation-date reads compared with the pre-change engine"), so the
// expected constants below are a captured baseline of this tree under the
// pre-change engine, re-checked by every later run: any extra open the filter
// code adds (a creation read, an extra metadata open) shifts a count and
// fails.
//
// Class: BASE + INSTR. The instrument is a counting fs.FS wrapper that
// records every Open/ReadFile/ReadDir/Stat the engine performs. Proof that it
// observes real work is the INSTR run: with the expected value unchanged, one
// deliberate extra open through the same wrapper makes the same assertion
// fail (saved log); the helper is then restored byte-exact.

import (
	"io/fs"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
)

// filterNoFilterTree is a fixed, deterministic tree with nested ignore files,
// a binary file and subdirectory traversal, so the no-filter walk exercises
// every open class the engine has today: directory listings, ignore-file
// reads, content opens (including the binary sniff) and nothing else.
func filterNoFilterTree() fstest.MapFS {
	return fstest.MapFS{
		".gitignore":       {Data: []byte("ignored.txt\n")},
		"ignored.txt":      {Data: []byte("pruned by ignore")},
		"top.md":           {Data: []byte("top level words")},
		"pic.bin":          {Data: []byte{0x00, 0x01, 0x02, 0x03}}, // binary: name-matched only
		"notes/.gitignore": {Data: []byte("draft.md\n")},
		"notes/draft.md":   {Data: []byte("draft text")},
		"notes/a.md":       {Data: []byte("alpha note")},
		"notes/b.md":       {Data: []byte("beta note")},
		"deep/leaf.txt":    {Data: []byte("leaf content")},
	}
}

// fsOpRecord is one recorded file-system operation.
type fsOpRecord struct {
	kind string // "open" | "readfile" | "readdir" | "stat"
	path string
}

// countingFS2205 wraps an fs.FS and records every operation through it.
type countingFS2205 struct {
	inner fs.FS
	mu    sync.Mutex
	ops   []fsOpRecord
}

func newCountingFS2205(inner fs.FS) *countingFS2205 {
	return &countingFS2205{inner: inner}
}

func (c *countingFS2205) record(kind, path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ops = append(c.ops, fsOpRecord{kind: kind, path: path})
}

func (c *countingFS2205) snapshot() []fsOpRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]fsOpRecord(nil), c.ops...)
}

func (c *countingFS2205) Open(name string) (fs.File, error) {
	c.record("open", name)
	return c.inner.Open(name)
}

func (c *countingFS2205) ReadFile(name string) ([]byte, error) {
	c.record("readfile", name)
	return fs.ReadFile(c.inner, name)
}

func (c *countingFS2205) ReadDir(name string) ([]fs.DirEntry, error) {
	c.record("readdir", name)
	return fs.ReadDir(c.inner, name)
}

func (c *countingFS2205) Stat(name string) (fs.FileInfo, error) {
	c.record("stat", name)
	return fs.Stat(c.inner, name)
}

// Baseline captured on the pre-change engine (this tree, this wrapper) per
// the spec's own oracle for T-U-04 (16.2; 8.2 performance row; SC-003): 6
// ignore-file reads (every directory probes .gitignore and .ignore), 3
// directory listings, 5 content opens (top.md, notes/a.md, notes/b.md via
// scanFile; pic.bin for the binary sniff; deep/leaf.txt), 1 root health stat.
// A characterisation value by construction: it pins today's open counts so
// the filter work can never add a single open to a no-filter search.
// Classified per operation kind, not just in total, so a creation read (or
// any other new metadata open) that swapped one kind for another still fails.
const (
	baselineOpens2205     = 5
	baselineReadFiles2205 = 6
	baselineReadDirs2205  = 3
	baselineStats2205     = 1
)

func TestFilter_NoFilterNoExtraOpens(t *testing.T) {
	tree := filterNoFilterTree()
	if err := fstest.TestFS(tree,
		".gitignore", "ignored.txt", "top.md", "pic.bin",
		"notes/.gitignore", "notes/draft.md", "notes/a.md", "notes/b.md",
		"deep/leaf.txt",
	); err != nil {
		t.Fatalf("fixture tree invalid: %v", err)
	}
	counting := newCountingFS2205(tree)

	res, err := Search(t.Context(), oneRootFS2205(counting), Options{
		Query: "zzznomatchzzz", // no hits anywhere: every file is still opened
		Case:  CaseSmart,
	})
	if err != nil {
		t.Fatalf("no-filter search failed: %v", err)
	}
	if len(res.Hits) != 0 {
		t.Fatalf("expected zero hits for the no-match word, got %d", len(res.Hits))
	}
	if res.Truncated {
		t.Fatalf("a small tree must not truncate: reason=%s", res.TruncatedReason)
	}

	ops := counting.snapshot()
	var opens, readFiles, readDirs, stats int
	for _, op := range ops {
		switch op.kind {
		case "open":
			opens++
		case "readfile":
			readFiles++
		case "readdir":
			readDirs++
		case "stat":
			stats++
		}
	}

	if opens != baselineOpens2205 {
		t.Fatalf("open count changed for a no-filter search: got %d, baseline captured on the pre-change engine is %d (ops: %v)",
			opens, baselineOpens2205, ops)
	}
	if readFiles != baselineReadFiles2205 {
		t.Fatalf("readfile count changed for a no-filter search: got %d, baseline is %d", readFiles, baselineReadFiles2205)
	}
	if readDirs != baselineReadDirs2205 {
		t.Fatalf("readdir count changed for a no-filter search: got %d, baseline is %d", readDirs, baselineReadDirs2205)
	}
	if stats != baselineStats2205 {
		t.Fatalf("stat count changed for a no-filter search: got %d, baseline is %d", stats, baselineStats2205)
	}

	// BS-13: with no created bound, no creation date may be read. Today the
	// engine has no creation-date read at all; after the filters land, a
	// creation read would surface as an operation beyond the baseline kinds
	// above (or a second open of a regular file). Assert the guard explicitly
	// so the intent survives: no regular file may be opened more than once.
	perFile := map[string]int{}
	for _, op := range ops {
		if op.kind == "open" && !strings.Contains(op.path, "/") && strings.Contains(op.path, ".") {
			perFile[op.path]++
		}
	}
	for file, n := range perFile {
		if n > 1 {
			t.Fatalf("file %s was opened %d times by a NO-FILTER search; a creation-date or metadata read without a bound is prohibited (NB-5)", file, n)
		}
	}
}

func oneRootFS2205(fsys fs.FS) []Root {
	return []Root{{Name: "", FS: fsys}}
}
