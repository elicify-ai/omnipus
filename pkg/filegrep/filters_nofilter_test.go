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

// ── SEC-1 safe-open counting (wired to the backend's landed form) ───────────
//
// Spec row 4's safe-open path landed as c1e7d51ba: the capability is a FIELD
// on filegrep.Root (Root.OpenRegular RegularOpener), not an optional method
// on the root's fs.FS — fs.Sub-scoped roots would silently drop a method
// (RED-REPORT Q3 is settled). The engine calls it only for reads that need
// an open handle beyond the content scan (today: the creation-time read,
// which runs only while a created bound is set); a root with a nil
// OpenRegular reports creation times as unknown.
//
// The tests therefore wire Root.OpenRegular to the wrapper's DEDICATED slot:
// every engine call records exactly one "safeopen" op and serves the bytes
// from the SAME wrapped tree, unrecorded in the plain open bucket — so the
// two buckets stay disjoint and a metadata read through the safe path can
// never masquerade as (or hide inside) a walk open. Guards: a no-filter
// search must record ZERO safeopens (case 1; BS-13/NB-5: no bound, no
// creation read), a hit search at most one per hit (case 2). Planted-proof
// follows the same instrument rule as every count here: one open THROUGH
// EXACTLY THIS PATH (a call of the wired Root.OpenRegular closure, precisely
// what the engine would do) must make the guard fail, then be restored.
func (c *countingFS2205) recordSafeOpen(name string) {
	c.record("safeopen", name)
}

func (c *countingFS2205) safeOpenCount2205() int {
	n := 0
	for _, op := range c.snapshot() {
		if op.kind == "safeopen" {
			n++
		}
	}
	return n
}

// countsByKind2205 tallies recorded operations per kind.
func countsByKind2205(ops []fsOpRecord) map[string]int {
	counts := map[string]int{}
	for _, op := range ops {
		counts[op.kind]++
	}
	return counts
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
//
// SEC-6 relabel (a9168f9c7): the 6 ignore probes no longer appear in the
// readfile bucket — they run through the root safe-open capability and are
// bucketed as "ignoreopen" (oneCountingRoot2205). baselineReadFiles2205 now
// anchors the ignoreopen expectation and the total-read-work invariant; the
// plain readfile bucket must be empty for a no-filter search.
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
	roots := oneCountingRoot2205(counting)

	res, err := Search(t.Context(), roots, Options{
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
	opens := countKind2205(ops, "open")
	readFiles := countKind2205(ops, "readfile")
	readDirs := countKind2205(ops, "readdir")
	stats := countKind2205(ops, "stat")
	ignoreOpens := countKind2205(ops, "ignoreopen")

	if opens != baselineOpens2205 {
		t.Fatalf("open count changed for a no-filter search: got %d, baseline captured on the pre-change engine is %d (ops: %v)",
			opens, baselineOpens2205, ops)
	}
	// SEC-6 (a9168f9c7): the six ignore-file probes moved OUT of the plain
	// readfile bucket (fs.ReadFile) INTO the root safe-open path — same work,
	// new label. The bucket must now be empty: a no-filter search must not
	// read any CONTENT through the plain read route.
	if readFiles != 0 {
		t.Fatalf("readfile count changed for a no-filter search: got %d, want 0 (the six ignore probes are SEC-6 safe opens now)", readFiles)
	}
	if readDirs != baselineReadDirs2205 {
		t.Fatalf("readdir count changed for a no-filter search: got %d, baseline is %d", readDirs, baselineReadDirs2205)
	}
	if stats != baselineStats2205 {
		t.Fatalf("stat count changed for a no-filter search: got %d, baseline is %d", stats, baselineStats2205)
	}
	// The six probes are exactly where SEC-6 says: through the root safe-open
	// capability, in their own bucket. Same count as the old readfile
	// baseline — the work did not grow, only the label moved.
	if ignoreOpens != baselineReadFiles2205 {
		t.Fatalf("ignore-file opens: got %d, want %d (3 listing dirs x .gitignore/.ignore, all through the SEC-6 safe-open path)", ignoreOpens, baselineReadFiles2205)
	}
	// Total work must not have grown with the relabel: ALL opens together —
	// walk opens + plain reads + ignore opens + charged safe opens + stats —
	// stays at exactly the pre-fix total (5 opens + 6 reads + 1 stat).
	totalWork := opens + readFiles + ignoreOpens + counting.safeOpenCount2205() + stats
	if totalWork != baselineOpens2205+baselineReadFiles2205+baselineStats2205 {
		t.Fatalf("total open/read work grew for a no-filter search: %d (open %d + readfile %d + ignoreopen %d + safeopen %d + stat %d), pre-fix total is %d",
			totalWork, opens, readFiles, ignoreOpens, counting.safeOpenCount2205(), stats, baselineOpens2205+baselineReadFiles2205+baselineStats2205)
	}

	// BS-13: with no created bound, no creation date may be read. The
	// safe-open slot counts ONLY opens charged to candidates (the ignore
	// probes are bucketed separately above), so this zero is a measurement,
	// not a vacuous pass over a nil field: no regular file may be opened more
	// than once, and the creation-read path must not run at all.
	if got := counting.safeOpenCount2205(); got != 0 {
		t.Fatalf("safe-open path ran for a NO-FILTER, NO-BOUND search: %d opens (BS-13/NB-5: no created bound, no creation read)", got)
	}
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

// oneCountingRoot2205 builds the single unnamed root with the safe-open
// capability (Root.OpenRegular, the backend's landed form, c1e7d51ba) wired
// to the wrapper's dedicated "safeopen" slot: the closure records exactly one
// safeopen per engine call and serves the handle from the same wrapped tree
// WITHOUT a plain-open record, so the safe path and the walk's open bucket
// stay disjoint.
//
// Since the SEC-6 fix (a9168f9c7) the engine ALSO reads a root's ignore
// files (.gitignore/.ignore) through this same capability. Those opens are
// not work charged to hits — they are the fixed ignore-layer probes — so the
// closure buckets them as "ignoreopen", keeping the "safeopen" slot meaning
// exactly what SEC-1 means by it: an open made for a candidate's metadata
// (today, its creation-time read).
func oneCountingRoot2205(counting *countingFS2205) []Root {
	return []Root{{
		Name: "",
		FS:   counting,
		OpenRegular: func(name string) (fs.File, error) {
			if name == ".gitignore" || name == ".ignore" ||
				strings.HasSuffix(name, "/.gitignore") || strings.HasSuffix(name, "/.ignore") {
				counting.record("ignoreopen", name)
			} else {
				counting.recordSafeOpen(name)
			}
			return counting.inner.Open(name)
		},
	}}
}

// countKind2205 counts the recorded ops of one kind.
func countKind2205(ops []fsOpRecord, kind string) int {
	n := 0
	for _, op := range ops {
		if op.kind == kind {
			n++
		}
	}
	return n
}

// filterHitTree2205 is the second case's tree: exactly ONE name hit and ONE
// content hit for the query "alpha", plus the same walk classes as the
// no-hit tree (ignore probe, binary-free regular files, a second directory),
// so the baseline captures the search WITH hits on the pre-change engine.
func filterHitTree2205() fstest.MapFS {
	return fstest.MapFS{
		".gitignore":    {Data: []byte("ignored.txt\n")},
		"ignored.txt":   {Data: []byte("pruned by ignore")},
		"alpha.txt":     {Data: []byte("nothing matching inside")},  // NAME hit for "alpha"
		"docs/beta.md":  {Data: []byte("the alpha word sits here")}, // CONTENT hit for "alpha"
		"docs/other.md": {Data: []byte("unrelated words")},
	}
}

// Baseline for the hit tree captured on the pre-change engine (same
// characterisation basis as the no-hit baselines above), classified per
// operation kind. The filter change may add AT MOST one record read per hit
// (the metadata each file hit must now carry: size and modified date, D-6) —
// recorded through the read/stat kinds. Opens and directory reads must stay
// EXACTLY at baseline: a filter search with words walks the same tree and
// may not open any file twice or list any directory twice, whatever it reads
// afterwards. If the backend lands the safe-open path (SEC-1, spec row 4),
// its opens are counted through the dedicated slot above and likewise may
// not exceed one per hit.
const (
	// Captured on the pre-change engine in the scratch clone at 07fc1550d
	// (the committed package cannot compile with the RED files present).
	// Tree walk: 1 root stat, 4 ignore-file reads (both .gitignore and
	// .ignore are probed in each of the two listed directories), 2
	// directory reads; every regular file is opened once for its content
	// scan (the ignored one is pruned, never opened): 3 opens.
	// SEC-6 relabel (a9168f9c7): the 4 ignore probes moved from the readfile
	// bucket to the root safe-open path ("ignoreopen"); the constant now
	// anchors the ignoreopen expectation and the total-work invariant.
	baselineHitOpens2205     = 3
	baselineHitReadFiles2205 = 4
	baselineHitReadDirs2205  = 2
	baselineHitStats2205     = 1
)

func TestFilter_NoFilterHitSearchWorkProfile2205(t *testing.T) {
	tree := filterHitTree2205()
	if err := fstest.TestFS(tree,
		".gitignore", "ignored.txt", "alpha.txt", "docs/beta.md", "docs/other.md",
	); err != nil {
		t.Fatalf("fixture tree invalid: %v", err)
	}
	counting := newCountingFS2205(tree)
	roots := oneCountingRoot2205(counting)

	res, err := Search(t.Context(), roots, Options{
		Query: "alpha", // exactly one name hit and one content hit
		Case:  CaseSmart,
	})
	if err != nil {
		t.Fatalf("no-filter hit search failed: %v", err)
	}
	if res.Truncated {
		t.Fatalf("a small tree must not truncate: reason=%s", res.TruncatedReason)
	}
	if len(res.Hits) != 2 {
		t.Fatalf("fixture broken: want exactly one name hit and one content hit, got %d hits (%v)", len(res.Hits), res.Hits)
	}
	kinds := map[MatchKind]int{}
	for _, h := range res.Hits {
		kinds[h.Kind]++
	}
	nameHits, contentHits := kinds["name"], kinds["content"]
	if nameHits != 1 || contentHits != 1 {
		t.Fatalf("fixture broken: want 1 name hit and 1 content hit, got %d name / %d content (%v)", nameHits, contentHits, res.Hits)
	}

	ops := counting.snapshot()
	counts := countsByKind2205(ops)
	if counts["open"] != baselineHitOpens2205 {
		t.Fatalf("open count changed for a hit search: got %d, baseline captured on the pre-change engine is %d (ops: %v)",
			counts["open"], baselineHitOpens2205, ops)
	}
	if counts["readdir"] != baselineHitReadDirs2205 {
		t.Fatalf("readdir count changed for a hit search: got %d, baseline is %d", counts["readdir"], baselineHitReadDirs2205)
	}
	// At most ONE extra record read per hit (D-6 metadata), on top of the
	// pre-change read budget; reads and stats are the record kinds the
	// metadata read can use. The SEC-6 ignore opens are bucketed separately
	// (ignoreopen) and excluded here on purpose: they are the fixed ignore
	// probes, not per-hit record work.
	recordReads := counts["readfile"] + counts["stat"]
	baselineRecordReads := baselineHitReadFiles2205 + baselineHitStats2205
	if recordReads > baselineRecordReads+len(res.Hits) {
		t.Fatalf("record reads grew beyond one per hit: got %d (readfile %d + stat %d), baseline is %d and %d hits allow at most %d",
			recordReads, counts["readfile"], counts["stat"], baselineRecordReads, len(res.Hits), baselineRecordReads+len(res.Hits))
	}
	// SEC-6: the ignore layer probes both names in both listed directories
	// (root + docs/) through the root safe-open capability — same four probes
	// the pre-change engine made as plain reads, now in their own bucket.
	if got := countKind2205(ops, "ignoreopen"); got != baselineHitReadFiles2205 {
		t.Fatalf("ignore-file opens: got %d, want %d (2 listing dirs x .gitignore/.ignore through the SEC-6 safe-open path)", got, baselineHitReadFiles2205)
	}
	// 8.2: "No filter: zero additional file opens and ZERO creation-date
	// reads." No created bound is set, so the SEC-1 capability must never run
	// for a candidate — and the capability IS wired (oneCountingRoot2205), so
	// this zero is a measurement, not a vacuous pass over a nil field. The
	// ignore probes are in the ignoreopen bucket, not here (SEC-6).
	if got := counting.safeOpenCount2205(); got != 0 {
		t.Fatalf("8.2: a search with no created bound must run zero creation reads (safe opens), got %d", got)
	}
	// The total read work must not have grown with the relabel either: plain
	// record reads + ignore opens + charged safe opens stays at the pre-fix
	// budget plus at most one record read per hit.
	totalReads := recordReads + countKind2205(ops, "ignoreopen") + counting.safeOpenCount2205()
	if totalReads > baselineRecordReads+len(res.Hits) {
		t.Fatalf("total read work grew beyond the budget: %d (record %d + ignoreopen %d + safeopen %d), baseline %d + %d hits",
			totalReads, recordReads, countKind2205(ops, "ignoreopen"), counting.safeOpenCount2205(), baselineRecordReads, len(res.Hits))
	}
}
