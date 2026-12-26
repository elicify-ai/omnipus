// The grep tool's #2205 filters through a REAL ToolRegistry (16.2: T-I-07,
// T-I-08, T-I-09, T-I-10, T-I-11). Every call goes through
// ToolRegistry.ExecuteWithContext — the normaliser (D-21) and the schema
// check run before the tool, exactly the path a real agent's call takes.
//
// Oracles: BS-32/BS-33/BS-34/BS-35/BS-36, the 8.2 tool messages, DS-1/DS-7,
// and the registry wording quoted in 8.2 ("invalid arguments for tool
// grep: …"). Expected values come from the spec, never from the tool.
//
// RED NOTE: the new filter arguments are not in the advertised schema yet,
// so today the registry refuses them outright (unexpected property) — every
// row below fails on the pre-change code with the registry refusal where the
// spec requires a filtered listing. These failing runs are the RED evidence.

package tools

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// filterToolHarness registers a real grep tool over a seeded workspace in a
// real registry and returns the registry caller.
func filterToolHarness(t *testing.T) (func(args map[string]any) (string, bool), string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	const wsID, agentID = "ws-filters", "agent-filters"
	work := seedGrepWorkspace(t, home, wsID, agentID)
	reg := NewToolRegistry()
	reg.Register(NewGrepTool(work, true))
	ctx := WithTurnWorkspaceDir(WithAgentID(context.Background(), agentID), work)
	call := func(args map[string]any) (string, bool) {
		res := reg.ExecuteWithContext(ctx, "grep", args, "", "", nil)
		require.NotNil(t, res, "registry returned no result")
		return res.ForLLM, res.IsError
	}
	return call, work
}

// seedFilterTreeWork writes the DS-1 corpus (words included) into dir so the
// agent rows and the endpoint rows run over IDENTICAL trees.
func seedFilterTreeWork(t *testing.T, dir string) {
	t.Helper()
	files := map[string]string{
		"k-a.pdf":              "%PDF",
		"k-B.PDF":              "%PDF",
		"k-photo.JPG":          "jpg",
		"k-shot.png":           "png",
		"k-report-q3.xlsx":     "spreadsheet words report",
		"k-report.csv":         "spreadsheet words report",
		"k-deck.Pptx":          "slides",
		"k-report.md":          "document report",
		"k-letter.docx":        "document",
		"k-main.go":            "code",
		"k-conf.YAML":          "code",
		"k-clip.mp4":           "video",
		"k-archive.tar.gz":     "archive",
		"k-README":             "readme words report",
		"k-pdfs.pdf/inner.txt": "document",
		"Content/c-a.txt":      "the invoice total\n",
		"Content/c-a.json":     "the invoice total\n",
	}
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
	}
	// DS-7 size/modified twins — REAL TEXT: NUL padding would make them
	// binary and never content-scanned (the engine's binary rule), so
	// "invoice" could never match their text (DS-7: "every file's TEXT
	// contains 'invoice'").
	small := []byte("the invoice amount\n" + strings.Repeat("x", 2_000-19))
	big := []byte("the invoice amount\n" + strings.Repeat("x", 2_000_000-19))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Content", "c-small.txt"), small, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Content", "c-big.txt"), big, 0o600))
	now := time.Now()
	for _, tc := range []struct {
		name string
		age  time.Duration
	}{{"c-new.txt", time.Hour}, {"c-old.txt", 400 * 24 * time.Hour}} {
		p := filepath.Join(dir, "Content", tc.name)
		require.NoError(t, os.WriteFile(p, []byte("the invoice amount\n"), 0o600))
		mt := now.Add(-tc.age)
		require.NoError(t, os.Chtimes(p, mt, mt))
	}
}

// ds7PairFile is one file of an isolated DS-7 pair; age 0 keeps the natural
// mtime.
type ds7PairFile struct {
	name string // slash path, relative to the workspace work dir
	body string
	age  time.Duration
}

// ds7PairHarness seeds a workspace holding ONLY the subtest's own DS-7 pair
// and returns the registry caller. BS-50's "for each filter only the
// admitted file is a hit" is a per-pair claim: in the shared DS-1 tree every
// twin is text containing "invoice", so each filter would admit the other
// twins alongside the pair and the rejection could not be proven.
func ds7PairHarness(t *testing.T, files []ds7PairFile) func(map[string]any) (string, bool) {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	const wsID, agentID = "ws-ds7-pair", "agent-ds7-pair"
	work := seedGrepWorkspace(t, home, wsID, agentID)
	now := time.Now()
	for _, f := range files {
		p := filepath.Join(work, filepath.FromSlash(f.name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte(f.body), 0o600))
		if f.age != 0 {
			mt := now.Add(-f.age)
			require.NoError(t, os.Chtimes(p, mt, mt))
		}
	}
	reg := NewToolRegistry()
	reg.Register(NewGrepTool(work, true))
	ctx := WithTurnWorkspaceDir(WithAgentID(context.Background(), agentID), work)
	return func(args map[string]any) (string, bool) {
		res := reg.ExecuteWithContext(ctx, "grep", args, "", "", nil)
		require.NotNil(t, res, "registry returned no result")
		return res.ForLLM, res.IsError
	}
}

// pathsInResult2205 reads the hit paths out of the tool's rendered result.
// Render shapes (pkg/tools/grep.go::renderGrepResult): a name hit is
// "<path>  (name match)"; a content hit is "<path>:<line>:  <excerpt>"; a
// context line is "<path>-<line>-  <text>". Header lines (grep …, the match
// count, stats: …) are skipped, and "(no hits)" ends the parse — everything
// after it is the zero-hit explanation block ("N file(s)/director(ies) were
// pruned …", "N file(s) were skipped as binary …"), never paths.
func pathsInResult2205(out string) []string {
	var paths []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "(no hits)" {
			break
		}
		if line == "" || strings.HasPrefix(line, "grep ") || strings.HasPrefix(line, "stats:") ||
			strings.HasPrefix(line, "(") || strings.HasPrefix(line, "match") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 1 {
			continue
		}
		// The match-count verdict line ("2 match(es) — truncated: false")
		// leads with the bare count; skip exactly that shape, not any line
		// whose excerpt merely mentions matches.
		if len(fields) >= 2 && allDigits2205(fields[0]) && fields[1] == "match(es)" {
			continue
		}
		p := fields[0]
		if strings.Contains(p, ":") {
			p = p[:strings.Index(p, ":")]
		} else if strings.HasSuffix(p, "-") {
			p = p[:strings.LastIndex(p, "-")]
		}
		if p == "" || p == "--" {
			continue
		}
		paths = append(paths, p)
	}
	return paths
}

func allDigits2205(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func assertFilteredPaths2205(t *testing.T, label string, got, want []string) {
	t.Helper()
	// BS-33 compares MULTISETS: the walk's listing order is not part of the
	// spec, so both sides are sorted copies before the exact comparison.
	gotS := append([]string(nil), got...)
	wantS := append([]string(nil), want...)
	sort.Strings(gotS)
	sort.Strings(wantS)
	if len(gotS) != len(wantS) {
		t.Fatalf("%s: got paths %v, want exactly %v", label, got, want)
	}
	for i := range wantS {
		if gotS[i] != wantS[i] {
			t.Fatalf("%s: got paths %v, want exactly %v", label, got, want)
		}
	}
}

// TestGrep_FiltersMatchLibraryEndpoint is T-I-07 (BS-33/BS-50): every row of
// BS-33 through the agent tool; the unfiltered set differs; the DS-7
// content-only pairs admit exactly one twin per filter.
func TestGrep_FiltersMatchLibraryEndpoint(t *testing.T) {
	call, work := filterToolHarness(t)
	seedFilterTreeWork(t, work)

	// The rows share one shape: query + filter -> exact expected paths.
	// noDiffer marks a row whose filter CANNOT narrow its unfiltered set (so
	// BS-33's differ control would fail by construction, not by defect) — the
	// control's bite is proven on the rows that can narrow.
	type row struct {
		name     string
		args     map[string]any
		query    string
		want     []string
		noDiffer bool
	}
	baseRows := []row{
		{
			// A file whose NAME and TEXT both contain the word yields a name
			// hit AND a content hit — MV-14 emits the name hit and still
			// dispatches the content scan, and the spec keeps no-filter
			// behaviour unchanged (15.2), so the doubled paths are the
			// engine's contract.
			name:  "file_types other+spreadsheets",
			args:  map[string]any{"file_types": []any{"other", "spreadsheets"}},
			query: "report",
			want:  []string{"k-README", "k-report-q3.xlsx", "k-report-q3.xlsx", "k-report.csv", "k-report.csv"},
		},
		{
			// Smart case: "PDF" is uppercase, so matching is case-sensitive —
			// k-B.PDF matches by name and text (two hits), k-a.pdf only by
			// text (its name has no uppercase PDF). Every file that matches
			// "PDF" is a pdf, so the type filter cannot narrow the unfiltered
			// set here — noDiffer; the type filter's bite is proven by the
			// other+spreadsheets row above.
			name:     "file_types pdfs",
			args:     map[string]any{"file_types": []any{"pdfs"}},
			query:    "PDF",
			want:     []string{"k-B.PDF", "k-B.PDF", "k-a.pdf"},
			noDiffer: true,
		},
	}

	d30Start := func() time.Time {
		s := time.Now().AddDate(0, 0, -29)
		y, m, d := s.Date()
		return time.Date(y, m, d, 0, 0, 0, 0, s.Location())
	}()

	// Five probe-independent date/size rows are appended below; len(baseRows)
	// is the literal's own count, so the slice is allocated once.
	rows := make([]row, 0, len(baseRows)+5)
	rows = append(rows, baseRows...)
	rows = append(rows,
		row{
			// DS-7's fixed mtimes make this row discriminating: "invoice"
			// hits all six Content twins, and the date bound must exclude
			// exactly c-old (400 days old) while keeping the five fresh ones
			// — the unfiltered set (six) differs from the filtered one
			// (five), both non-empty (BS-33).
			name:  "modified_after only",
			args:  map[string]any{"modified_after": d30Start.Format(time.RFC3339)},
			query: "invoice",
			want:  []string{"Content/c-a.json", "Content/c-a.txt", "Content/c-big.txt", "Content/c-new.txt", "Content/c-small.txt"},
		},
		row{
			// DS-7's fixed mtimes make this row discriminating and NON-empty
			// (BS-33's Then requires a non-empty set): only c-old was last
			// modified 400 days ago; c-new (1 h) and every DS-1 file stay out.
			name:  "modified_before only",
			args:  map[string]any{"modified_before": time.Now().Add(-365 * 24 * time.Hour).Format(time.RFC3339)},
			query: "invoice",
			want:  []string{"Content/c-old.txt"},
		},
		row{
			// Boundary: min_size_bytes 0 admits every file by construction,
			// so the filter cannot narrow the unfiltered set — noDiffer.
			name:     "min_size_bytes zero",
			args:     map[string]any{"min_size_bytes": int64(0)},
			query:    "slides",
			want:     []string{"k-deck.Pptx"},
			noDiffer: true,
		},
		row{
			// F3 presence: the zero bound must ARRIVE as a set filter. This
			// row sends NO pattern, so list mode runs only because the size
			// bound counts as a set filter (grepHasFilter -> hasMetaBound
			// honours a present zero) — a caller that drops the zero-valued
			// bound leaves neither words nor filter: the tool refuses the
			// call and this row fails loudly on that side. Want: the whole
			// DS-1 tree, all 21 regular files (US-6: every file passing the
			// filters is one hit).
			name: "min_size_bytes zero lists every file without a pattern (presence)",
			args: map[string]any{"min_size_bytes": int64(0)},
			want: []string{
				"Content/c-a.json", "Content/c-a.txt", "Content/c-big.txt",
				"Content/c-new.txt", "Content/c-old.txt", "Content/c-small.txt",
				"k-B.PDF", "k-README", "k-a.pdf", "k-archive.tar.gz",
				"k-clip.mp4", "k-conf.YAML", "k-deck.Pptx", "k-letter.docx",
				"k-main.go", "k-photo.JPG", "k-pdfs.pdf/inner.txt",
				"k-report-q3.xlsx", "k-report.csv", "k-report.md", "k-shot.png",
			},
		},
		row{
			// Size arithmetic: only the two big twins clear a 1000-byte
			// minimum — c-small is 2,000 bytes, c-big is 2,000,000; the four
			// 18/19-byte files stay out.
			name:  "min_size_bytes above zero",
			args:  map[string]any{"min_size_bytes": int64(1000)},
			query: "invoice",
			want:  []string{"Content/c-big.txt", "Content/c-small.txt"},
		},
		row{
			name:  "max_size_bytes on a boundary",
			args:  map[string]any{"max_size_bytes": int64(102399)},
			query: "invoice",
			want:  []string{"Content/c-a.json", "Content/c-a.txt", "Content/c-new.txt", "Content/c-old.txt", "Content/c-small.txt"},
		},
	)

	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			filtered := map[string]any{}
			for k, v := range r.args {
				filtered[k] = v
			}
			if r.query != "" {
				filtered["pattern"] = r.query
			}
			out, isErr := call(filtered)
			require.False(t, isErr, "a valid filtered search must run, got error: %s", out)
			got := pathsInResult2205(out)
			assertFilteredPaths2205(t, r.name, got, r.want)

			// BS-33: the unfiltered set differs from the filtered one. A
			// filters-only row (no words) has no unfiltered control to run:
			// the same call without its bound would have neither words nor
			// filter, which is a refused call, not a result set — that row's
			// oracle is the presence claim itself, not a differ.
			if r.query != "" {
				unfilteredArgs := map[string]any{"pattern": r.query}
				for k := range r.args {
					delete(unfilteredArgs, k)
				}
				outU, isErrU := call(unfilteredArgs)
				require.False(t, isErrU, "the unfiltered control search must run: %s", outU)
				gotU := pathsInResult2205(outU)
				// BS-33's Then: the filtered set "differ[s] from the unfiltered
				// set" — equal sets are a failure. (The old condition was dead:
				// after the exact assertion above, len(got) == len(r.want), so
				// the second conjunct could never hold.) Rows whose filter cannot
				// narrow by construction carry noDiffer and say why.
				if !r.noDiffer && sameStringSet2205(got, gotU) {
					t.Fatalf("%s: the filtered result must differ from the unfiltered set %v", r.name, gotU)
				}
			}
		})
	}

	// BS-33's created rows run only where the disk keeps birth times. The
	// bounds DISCRIMINATE: the corpus is seeded first, then a late file is
	// created strictly after the split instant, so created_after admits only
	// the late file and created_before admits only the six earlier ones.
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		supported := probeBirthTimeGrep(work)
		if supported {
			time.Sleep(100 * time.Millisecond) // keep the batch births clear of the split
			split := time.Now()
			time.Sleep(50 * time.Millisecond) // the late file's birth lands strictly after split
			late := filepath.Join(work, "Content", "late.txt")
			require.NoError(t, os.WriteFile(late, []byte("the invoice amount\n"), 0o600))
			// F3: the fixture births must actually straddle the split —
			// verified from the OS's own report, loudly, before the calls run.
			// The old whole-second wire rounding would also have hidden a
			// violated premise: a cutoff floored to :00.000 puts BOTH batches
			// after it, contradicting the late-only expectation. The bounds
			// ride RFC3339Nano so the measured cutoff keeps its sub-second
			// precision on the wire (the contract takes any valid RFC 3339
			// instant).
			preBirth, ok := birthTimeOfGrep(filepath.Join(work, "Content", "c-a.txt"))
			require.True(t, ok, "the probe said this disk keeps birth times; read the pre-split file's own")
			lateBirth, okLate := birthTimeOfGrep(late)
			require.True(t, okLate, "the probe said this disk keeps birth times; read the late file's own")
			require.True(t, preBirth.Before(split),
				"the pre-split batch must be born before the split (c-a.txt born %v, split %v)", preBirth, split)
			require.True(t, split.Before(lateBirth),
				"the late file must be born after the split (born %v, split %v)", lateBirth, split)
			t.Run("created_after only admits the later-born file", func(t *testing.T) {
				out, isErr := call(map[string]any{"pattern": "invoice", "created_after": split.Format(time.RFC3339Nano)})
				require.False(t, isErr, out)
				got := pathsInResult2205(out)
				assertFilteredPaths2205(t, "created_after", got, []string{"Content/late.txt"})
			})
			t.Run("created_before only admits the earlier batch", func(t *testing.T) {
				out, isErr := call(map[string]any{"pattern": "invoice", "created_before": split.Format(time.RFC3339Nano)})
				require.False(t, isErr, out)
				got := pathsInResult2205(out)
				// All six corpus files with "invoice" were born before the
				// split; the late file stays out.
				assertFilteredPaths2205(t, "created_before", got, []string{
					"Content/c-a.json", "Content/c-a.txt", "Content/c-big.txt",
					"Content/c-new.txt", "Content/c-old.txt", "Content/c-small.txt",
				})
			})
			// BS-52 (endpoint AND tool): the zero instant is a real bound —
			// as an end it excludes every file (D-19 presence), as a start it
			// admits all six.
			t.Run("zero-instant before bound excludes every file", func(t *testing.T) {
				out, isErr := call(map[string]any{"pattern": "invoice", "modified_before": "0001-01-01T00:00:00Z"})
				require.False(t, isErr, out)
				assert.Contains(t, out, "(no hits)", "BS-52: the zero end bound excludes every file")
				assert.Contains(t, out, "22 outside the date or size filters",
					"BS-52: all 22 tree files counted as metadata-rejected (15 DS-1 + 6 Content + the late file)")
			})
			t.Run("zero-instant after bound admits every invoice file", func(t *testing.T) {
				out, isErr := call(map[string]any{"pattern": "invoice", "modified_after": "0001-01-01T00:00:00Z"})
				require.False(t, isErr, out)
				got := pathsInResult2205(out)
				// The zero START bound admits everything: the six corpus
				// twins AND the late file (this block wrote it — its modified
				// time is also after the zero instant).
				assertFilteredPaths2205(t, "zero-instant after", got, []string{
					"Content/c-a.json", "Content/c-a.txt", "Content/c-big.txt",
					"Content/c-new.txt", "Content/c-old.txt", "Content/c-small.txt",
					"Content/late.txt",
				})
			})
		}
	}

	// DS-7 content-only pairs, filter by filter — each pair isolated in its
	// own folder (see ds7PairHarness): exactly one admitted twin.
	t.Run("DS-7 documents admits c-a.txt only", func(t *testing.T) {
		callPair := ds7PairHarness(t, []ds7PairFile{
			{name: "Content/c-a.txt", body: "the invoice total\n"},
			{name: "Content/c-a.json", body: "the invoice total\n"},
		})
		out, isErr := callPair(map[string]any{"pattern": "invoice", "file_types": []any{"documents"}})
		require.False(t, isErr, out)
		got := pathsInResult2205(out)
		assertFilteredPaths2205(t, "documents", got, []string{"Content/c-a.txt"})
	})
	t.Run("DS-7 under 100KB admits c-small.txt only", func(t *testing.T) {
		callPair := ds7PairHarness(t, []ds7PairFile{
			{name: "Content/c-small.txt", body: "the invoice amount\n" + strings.Repeat("x", 2_000-19)},
			{name: "Content/c-big.txt", body: "the invoice amount\n" + strings.Repeat("x", 2_000_000-19)},
		})
		out, isErr := callPair(map[string]any{"pattern": "invoice", "max_size_bytes": int64(102399)})
		require.False(t, isErr, out)
		got := pathsInResult2205(out)
		assertFilteredPaths2205(t, "under 100KB", got, []string{"Content/c-small.txt"})
	})
	t.Run("DS-7 modified last 30 days admits c-new.txt only", func(t *testing.T) {
		callPair := ds7PairHarness(t, []ds7PairFile{
			{name: "Content/c-new.txt", body: "the invoice amount\n", age: time.Hour},
			{name: "Content/c-old.txt", body: "the invoice amount\n", age: 400 * 24 * time.Hour},
		})
		out, isErr := callPair(map[string]any{"pattern": "invoice", "modified_after": d30Start.Format(time.RFC3339)})
		require.False(t, isErr, out)
		got := pathsInResult2205(out)
		assertFilteredPaths2205(t, "last 30 days", got, []string{"Content/c-new.txt"})
	})
}

func sameStringSet2205(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	set := map[string]int{}
	for _, s := range a {
		set[s]++
	}
	for _, s := range b {
		set[s]--
		if set[s] < 0 {
			return false
		}
	}
	return true
}

// TestGrep_FilterArgErrors is T-I-08 (BS-35/BS-38): the registry's shape
// errors, every Execute message of 8.2, and the null-equals-absent rule.
func TestGrep_FilterArgErrors(t *testing.T) {
	call, work := filterToolHarness(t)
	seedFilterTreeWork(t, work)

	// Registry-voice helper: a shape refusal carries the registry's own
	// "invalid arguments for tool …" prefix (its exact wording is the
	// registry's; 8.2/D-21 quote it) and NOT the tool's "grep: " voice.
	assertRegistryRefusal := func(t *testing.T, out string) {
		t.Helper()
		assert.Contains(t, out, "invalid arguments for tool",
			"8.2/D-21: the shape error must come from the registry before the tool")
		assert.NotContains(t, out, "grep: ",
			"the tool's own Execute messages must not fire for a shape refusal")
	}

	t.Run("registry rejects a string for a size", func(t *testing.T) {
		out, isErr := call(map[string]any{"pattern": "x", "min_size_bytes": "10"})
		require.True(t, isErr, "a string size must be refused by the registry: %s", out)
		assertRegistryRefusal(t, out)
	})
	t.Run("registry rejects a fractional size", func(t *testing.T) {
		out, isErr := call(map[string]any{"pattern": "x", "max_size_bytes": 10.5})
		require.True(t, isErr, out)
		assertRegistryRefusal(t, out)
	})
	t.Run("registry rejects an unknown file type", func(t *testing.T) {
		out, isErr := call(map[string]any{"pattern": "x", "file_types": []any{"videos"}})
		require.True(t, isErr, out)
		assertRegistryRefusal(t, out)
	})
	t.Run("registry rejects a non-array file_types", func(t *testing.T) {
		out, isErr := call(map[string]any{"pattern": "x", "file_types": "pdfs"})
		require.True(t, isErr, out)
		assertRegistryRefusal(t, out)
	})

	// Execute-level messages (exact text of 8.2).
	exec := []struct {
		name string
		args map[string]any
		want string
	}{
		{"malformed date", map[string]any{"pattern": "x", "modified_after": "last tuesday"},
			"grep: modified_after must be an RFC 3339 date-time such as 2026-12-01T00:00:00Z"},
		{"negative size", map[string]any{"pattern": "x", "min_size_bytes": int64(-1)},
			"grep: min_size_bytes must be a whole number from 0 to 9007199254740991"},
		{"too-large size", map[string]any{"pattern": "x", "max_size_bytes": int64(9007199254740992)},
			"grep: max_size_bytes must be a whole number from 0 to 9007199254740991"},
		{"modified range inverted", map[string]any{"pattern": "x", "modified_after": "2026-12-10T00:00:00Z", "modified_before": "2026-12-01T00:00:00Z"},
			"grep: modified_after must be earlier than modified_before"},
		{"created range inverted", map[string]any{"pattern": "x", "created_after": "2026-12-10T00:00:00Z", "created_before": "2026-12-01T00:00:00Z"},
			"grep: created_after must be earlier than created_before"},
		{"min above max", map[string]any{"pattern": "x", "min_size_bytes": int64(2000), "max_size_bytes": int64(1000)},
			"grep: min_size_bytes must not be greater than max_size_bytes"},
		{"eight types", map[string]any{"pattern": "x", "file_types": []any{"documents", "spreadsheets", "slides", "pdfs", "images", "code", "other", "pdfs"}},
			"grep: file_types must have at most 7 entries"},
		{"repeated type", map[string]any{"pattern": "x", "file_types": []any{"pdfs", "pdfs"}},
			"grep: file_types must not repeat a type: pdfs"},
		{"no pattern and no filter", map[string]any{},
			"grep: pattern is required unless a filter is set"},
	}
	for _, tc := range exec {
		t.Run("execute: "+tc.name, func(t *testing.T) {
			out, isErr := call(tc.args)
			require.True(t, isErr, "8.2: %s must be refused, got result: %s", tc.name, out)
			assert.Contains(t, out, tc.want, "the exact 8.2 tool message")
		})
	}

	// D-21: a null new filter argument is removed before the registry check
	// and treated as absent — the search runs.
	for _, arg := range []string{"file_types", "modified_after", "modified_before", "created_after", "created_before", "min_size_bytes", "max_size_bytes"} {
		t.Run("null "+arg+" is absent", func(t *testing.T) {
			out, isErr := call(map[string]any{"pattern": "document", arg: nil})
			require.False(t, isErr, "D-21: a null %s must be treated as absent, got: %s", arg, out)
			assert.Contains(t, out, "k-report.md", "the search ran unfiltered")
		})
	}
}

// TestGrep_CountsInResult is T-I-09 (BS-34/BS-25): the three stats sentences
// appear in the rendered result when the counts are above zero.
func TestGrep_CountsInResult(t *testing.T) {
	call, work := filterToolHarness(t)
	seedFilterTreeWork(t, work)

	// Exact counts, derived from the fixture arithmetic (never from a run):
	// query "document" over pdfs with a 1000-byte floor. BS-25's counters
	// partition every VISITED file by the stage that rejected it — not just
	// the word-matching ones. 21 files are visited (15 DS-1 + 6 Content);
	// the pdfs type admits exactly two of them (k-a.pdf, k-B.PDF), so 19 are
	// "outside the type filter"; both admitted PDFs (5 bytes each) then fail
	// the 1000-byte floor, giving 2 "outside the date or size filters".
	// 19 + 2 = 21 — the counters partition the visited set. The two counts
	// are distinguishable, so a renderer that swapped them, or printed either
	// as zero, fails here.
	out, isErr := call(map[string]any{
		"pattern":        "document",
		"file_types":     []any{"pdfs"},
		"min_size_bytes": int64(1000),
	})
	require.False(t, isErr, "the search must run, got: %s", out)
	assert.Contains(t, out, "19 outside the type filter", "BS-25: the exact type-rejection count (every visited non-pdf)")
	assert.Contains(t, out, "2 outside the date or size filters", "BS-25: the exact date/size-rejection count (the two small PDFs)")
	assert.Contains(t, out, "(no hits)", "every candidate was rejected")

	// BS-34: the left-out sentence WITH its count. The branch is selected by
	// the independent probe; a probe whose target cannot even be stat'd is
	// inconclusive and fails instead of selecting "unsupported" silently.
	if _, err := os.Stat(work); err != nil {
		t.Fatalf("the probe target must be readable for the branch selection: %v", err)
	}
	probeOut, isErr := call(map[string]any{
		"pattern":       "invoice",
		"created_after": time.Now().Add(-time.Hour).Format(time.RFC3339),
	})
	require.False(t, isErr, probeOut)
	if probeBirthTimeGrep(work) {
		assert.Contains(t, probeOut, "0 files have no creation date and were left out",
			"BS-34: the sentence names the count even when it is zero")
	} else {
		assert.Contains(t, probeOut, "21 files have no creation date and were left out",
			"BS-34: the exact left-out count (15 DS-1 + 6 Content)")
	}
}

// TestGrep_FiltersWithoutPattern is T-I-10 (BS-36): filters alone list files;
// a 100 MB sparse file is listed by size alone; no pattern and no filter is
// refused.
func TestGrep_FiltersWithoutPattern(t *testing.T) {
	call, work := filterToolHarness(t)
	// The big sparse file goes in BEFORE the DS-1 corpus so both exist.
	big := filepath.Join(work, "huge.bin")
	f, err := os.Create(big)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	require.NoError(t, os.Truncate(big, 104_857_600))
	seedFilterTreeWork(t, work)

	t.Run("size alone lists the sparse file", func(t *testing.T) {
		out, isErr := call(map[string]any{"min_size_bytes": int64(104857600)})
		require.False(t, isErr, "BS-36: filters alone list files, got: %s", out)
		assert.Contains(t, out, "huge.bin", "every file of 100 MB and up is listed")
		assert.NotContains(t, out, "k-a.pdf", "smaller files stay out")
	})
	t.Run("no pattern and no filter is refused", func(t *testing.T) {
		out, isErr := call(map[string]any{})
		require.True(t, isErr, out)
		assert.Contains(t, out, "grep: pattern is required unless a filter is set")
	})
	// Chief-architect ruling 2026-12-23 14:56Z (spec 3.2 sentence): grep and
	// the Library search box treat a whitespace-only pattern differently ON
	// PURPOSE — grep does NOT trim; it searches for the spaces literally.
	// "%PDF" contains no space, so the literal search finds nothing; list
	// mode (what a trimmed pattern would do) would list both PDFs by name.
	t.Run("a whitespace-only pattern is a literal search, not list mode", func(t *testing.T) {
		out, isErr := call(map[string]any{"pattern": " ", "file_types": []any{"pdfs"}})
		require.False(t, isErr, "the literal search must run, got error: %s", out)
		assert.Contains(t, out, "(no hits)", "no PDF body contains a space")
		assert.NotContains(t, out, "(name match)", "list mode would have named both PDFs")
	})
}

// TestGrep_TypeFilter is T-I-11 (BS-32): the agent narrows by type through
// the real registry path.
func TestGrep_TypeFilter(t *testing.T) {
	call, work := filterToolHarness(t)
	seedFilterTreeWork(t, work)

	out, isErr := call(map[string]any{"pattern": "report", "file_types": []any{"spreadsheets"}})
	require.False(t, isErr, "BS-32: a valid type filter must run, got: %s", out)
	// Both k-report* files match by name AND text — two hits each (MV-14:
	// the name hit is emitted and the content scan still runs; the spec
	// keeps no-filter behaviour unchanged, 15.2).
	got := pathsInResult2205(out)
	assertFilteredPaths2205(t, "spreadsheets", got, []string{"k-report-q3.xlsx", "k-report-q3.xlsx", "k-report.csv", "k-report.csv"})
}

// TestGrep_ProtectedAliasRefused is spec row 34 (BS-39, SEC-2) through the
// agent tool: the same protected-alias case as the route test (T-I-12), on
// the call path a real agent takes. A hard link inside the work tree to
// $OMNIPUS_HOME/credentials.json passes every bound — its name matches the
// query, its true size is over the minimum, its mtime is old — so ONLY the
// protected-file check can refuse it. An ordinary control file of the same
// shape must be FOUND by the same call, so a refusal can never mean "the
// filters matched nothing". The refusal must also leak neither the secret
// bytes nor the protected file's real name (chat-links alias precedent).
//
// RED: like the rows above, the registry refuses the new filter arguments
// today; the saved failing run is this file's evidence.
func TestGrep_ProtectedAliasRefused(t *testing.T) {
	call, work := filterToolHarness(t)

	// The guard resolves symlinks before matching, so the protected file is
	// written at the REAL home path (chat-links alias precedent): /var is a
	// symlink to /private/var on this platform's temp dirs.
	realHome, err := filepath.EvalSymlinks(os.Getenv(config.EnvHome))
	require.NoError(t, err)
	secret := filepath.Join(realHome, "credentials.json")
	probeBody := append([]byte("{\"api_key\":\"sk-ALIAS-PROBE\"}\n"), make([]byte, 10_000)...)
	require.NoError(t, os.WriteFile(secret, probeBody, 0o600))
	alias := filepath.Join(work, "aliasprobe.dat")
	require.NoError(t, os.Link(secret, alias))
	uniqueMod := time.Date(2019, 3, 4, 5, 6, 7, 0, time.Local)
	require.NoError(t, os.Chtimes(alias, uniqueMod, uniqueMod))

	// Control: ordinary, matching name, over the size bound, old mtime — the
	// same bounds admit it, so the refusal is attributable to the alias alone.
	controlBody := append([]byte("aliasprobe control body\n"), make([]byte, 10_000)...)
	control := filepath.Join(work, "aliasprobe-control.txt")
	require.NoError(t, os.WriteFile(control, controlBody, 0o600))
	controlMod := time.Date(2019, 5, 6, 7, 8, 9, 0, time.Local)
	require.NoError(t, os.Chtimes(control, controlMod, controlMod))

	t.Run("filtered call lists the control, never the alias", func(t *testing.T) {
		out, isErr := call(map[string]any{
			"pattern":         "aliasprobe",
			"min_size_bytes":  int64(10_000),
			"modified_before": "2020-01-01T00:00:00Z",
		})
		require.False(t, isErr, "a valid filtered search must run, got error: %s", out)
		assertFilteredPaths2205(t, "BS-39 via grep", pathsInResult2205(out), []string{"aliasprobe-control.txt"})
		assert.NotContains(t, out, "sk-ALIAS-PROBE", "SEC-2: the alias refusal leaks no secret bytes")
		assert.NotContains(t, out, "credentials.json", "SEC-2: the refusal names no protected file")
	})

	t.Run("plain query lists the control, never the alias", func(t *testing.T) {
		out, isErr := call(map[string]any{"pattern": "probe"})
		require.False(t, isErr, "a plain search must run, got error: %s", out)
		paths := pathsInResult2205(out)
		assert.NotContains(t, paths, "aliasprobe.dat", "BS-39: a plain search must not list the alias")
		assert.Contains(t, paths, "aliasprobe-control.txt", "the control must stay findable")
	})
}
