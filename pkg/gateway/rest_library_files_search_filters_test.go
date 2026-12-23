// Filters on POST /api/v1/library/{workspace_id}/files/search — validation,
// strict decoding, hit/stats field presence and the no-filter baseline
// (library-search-2205-spec.md 16.2: T-I-01, T-I-02, T-I-05, T-I-06).
//
// Expected values come from the spec and the contract only: the exact 400
// messages from 8.2 (guaranteed with validation OFF — D-16), the check ORDER
// from 8.2, the null/absent rules from D-16/D-19, the field-presence rules
// from 15.1, and the baseline from T-I-06's captured golden. The repeat-type
// sentence is asserted through this REAL route with inbound schema checking
// OFF (buildLibraryTestAPI's default), so the server-side check is what
// refuses it — never the browser schema.

package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/filegrep"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"gopkg.in/yaml.v3"
)

func jsonUnmarshal2205(body string, into any) error {
	return json.Unmarshal([]byte(body), into)
}

// seedFiltersTree writes the small tree every validation row runs against:
// enough for a filters-only listing (or an empty one) to really execute.
func seedFiltersTree(t *testing.T, api *restAPI, ws string) string {
	t.Helper()
	dir := workDir(api, ws)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "leaf.txt"), []byte("plain body\n"), 0o600))
	return dir
}

// ti01Error is the handler's error shape on this route.
func ti01Error(t *testing.T, body string) string {
	t.Helper()
	var m map[string]any
	require.NoError(t, jsonUnmarshal2205(body, &m), "body: %s", body)
	msg, _ := m["error"].(string)
	return msg
}

// TestLibraryFilesSearch_FilterValidation is T-I-01: every invalid body of
// DS-5/BS-38 under BOTH validation settings — off: 400 with the exact 8.2
// message; on: 400 (any text) — except the null row, which is 200 under both
// (D-16). The order-sensitive rows (8.2's check order) pin which message a
// multi-fault body gets.
func TestLibraryFilesSearch_FilterValidation(t *testing.T) {
	const eightTypes = `["documents","spreadsheets","slides","pdfs","images","code","other","pdfs"]`

	cases := []struct {
		name       string
		body       string
		wantOff    string // exact message with validation off; "" = expect 200
		wantStatus int
	}{
		{"modified start not earlier than end", `{"query":"leaf","modified_after":"2026-12-10T00:00:00Z","modified_before":"2026-12-01T00:00:00Z"}`, "modified_after must be earlier than modified_before", 400},
		{"equal modified bounds", `{"query":"leaf","modified_after":"2026-12-10T00:00:00Z","modified_before":"2026-12-10T00:00:00Z"}`, "modified_after must be earlier than modified_before", 400},
		{"created start equals end", `{"query":"leaf","created_after":"2026-12-10T00:00:00Z","created_before":"2026-12-10T00:00:00Z"}`, "created_after must be earlier than created_before", 400},
		{"negative min size", `{"query":"leaf","min_size_bytes":-1}`, "min_size_bytes must not be negative", 400},
		{"negative max size", `{"query":"leaf","max_size_bytes":-1}`, "max_size_bytes must not be negative", 400},
		{"min above max", `{"query":"leaf","min_size_bytes":2000,"max_size_bytes":1000}`, "min_size_bytes must not be greater than max_size_bytes", 400},
		{"unknown type", `{"query":"leaf","file_types":["videos"]}`, "unknown file type: videos", 400},
		{"repeated type", `{"query":"leaf","file_types":["pdfs","pdfs"]}`, "file_types must not repeat a type: pdfs", 400},
		{"eight entries (seven plus a repeat)", `{"query":"leaf","file_types":` + eightTypes + `}`, "file_types must have at most 7 entries", 400},
		{"repeat after an unknown value still reports the unknown", `{"query":"leaf","file_types":["videos","pdfs","pdfs"]}`, "unknown file type: videos", 400},
		{"filter set, query omitted", `{"min_size_bytes":0}`, "query is required; send an empty string to list files by filters alone", 400},
		{"filter set, query null", `{"query":null,"min_size_bytes":0}`, "query is required; send an empty string to list files by filters alone", 400},
		{"query null without a filter", `{"query":null}`, "query is required; send an empty string to list files by filters alone", 400},
		{"empty words and no filter", `{"query":""}`, "query is required unless a filter is set", 400},
		// 15.1: query "May be empty only when at least one filter is set" —
		// an EMPTY list sets no filter (filters.go counts only non-empty
		// lists), so it cannot license an empty query.
		{"empty file_types list is no filter", `{"query":"","file_types":[]}`, "query is required unless a filter is set", 400},
		{"empty include_globs list is no filter", `{"query":"","include_globs":[]}`, "query is required unless a filter is set", 400},
		{"non-RFC3339 date", `{"query":"leaf","modified_after":"2026-12-01"}`, "invalid JSON body", 400},
		{"string for a size", `{"query":"leaf","min_size_bytes":"10"}`, "invalid JSON body", 400},
		{"size beyond 64 bits", `{"query":"leaf","max_size_bytes":9223372036854775808}`, "invalid JSON body", 400},
		{"empty words with a filter is list mode", `{"query":"","min_size_bytes":0}`, "", 200},
		{"whitespace words with a filter is list mode", `{"query":"   ","min_size_bytes":0}`, "", 200},
		{"explicit null filter with words is absent", `{"query":"leaf","modified_after":null}`, "", 200},
		{"zero-instant end bound with words", `{"query":"leaf","modified_before":"0001-01-01T00:00:00Z"}`, "", 200},
		{"min equals max is a legal range", `{"query":"leaf","min_size_bytes":1000,"max_size_bytes":1000}`, "", 200},
	}

	for _, tc := range cases {
		t.Run(tc.name+" (validation off)", func(t *testing.T) {
			api, ws := buildLibraryTestAPI(t)
			seedFiltersTree(t, api, ws)
			require.False(t, api.agentLoop.GetConfig().Gateway.ValidateInbound,
				"the exact-message rows must run on the unvalidated default (D-16)")
			w := libPostJSON(t, api, "/api/v1/library/"+ws+"/files/search", tc.body)
			require.Equal(t, tc.wantStatus, w.Code, "body %s -> %s", tc.body, w.Body.String())
			if tc.wantOff != "" {
				assert.Equal(t, tc.wantOff, ti01Error(t, w.Body.String()),
					"the 8.2 message must match exactly with validation off")
			}
			if tc.wantStatus == 200 && strings.Contains(tc.body, "0001-01-01") {
				resp := decodeJSON[gen.FileSearchResponse](t, w)
				assert.Empty(t, resp.Hits, "BS-52: the zero-instant end bound excludes every file")
				require.NotNil(t, resp.Stats.FilesFilteredMetadata)
				assert.Equal(t, 1, *resp.Stats.FilesFilteredMetadata,
					"BS-52: the one candidate is counted outside the date filter")
			}
		})
		t.Run(tc.name+" (validation on)", func(t *testing.T) {
			api, ws := buildLibraryTestAPI(t)
			seedFiltersTree(t, api, ws)
			api.agentLoop.GetConfig().Gateway.ValidateInbound = true
			w := libPostJSON(t, api, "/api/v1/library/"+ws+"/files/search", tc.body)
			require.Equal(t, tc.wantStatus, w.Code,
				"D-16: the same verdict under both settings; body %s -> %s", tc.body, w.Body.String())
		})
	}
}

// TestLibraryFilesSearch_StrictDecode is T-I-02 (BS-37, D-8): a misspelt
// filter key is refused — it must never run an unfiltered search.
func TestLibraryFilesSearch_StrictDecode(t *testing.T) {
	api, ws := buildLibraryTestAPI(t)
	seedFiltersTree(t, api, ws)

	w := libPostJSON(t, api, "/api/v1/library/"+ws+"/files/search",
		`{"query":"leaf","modified_afer":"2026-12-01T00:00:00Z"}`)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Equal(t, "invalid JSON body", ti01Error(t, w.Body.String()),
		"D-8: the unknown member is refused, not ignored")

	// The same body under the schema pass also refuses (its own text).
	apiOn, wsOn := buildLibraryTestAPI(t)
	seedFiltersTree(t, apiOn, wsOn)
	apiOn.agentLoop.GetConfig().Gateway.ValidateInbound = true
	wOn := libPostJSON(t, apiOn, "/api/v1/library/"+wsOn+"/files/search",
		`{"query":"leaf","modified_afer":"2026-12-01T00:00:00Z"}`)
	assert.Equal(t, http.StatusBadRequest, wOn.Code, wOn.Body.String())
}

// TestLibraryFilesSearch_HitAndStatsFields is T-I-05: the field-presence
// rules of 15.1, asserted on the RAW body so "absent" and "zero" stay
// distinguishable: size_bytes/modified_at on every file hit, neither on a
// directory hit, created_at only with a created bound, and
// files_without_created_date present (possibly 0) exactly with a created
// bound.
func TestLibraryFilesSearch_HitAndStatsFields(t *testing.T) {
	api, ws := buildLibraryTestAPI(t)
	dir := workDir(api, ws)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "sub"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "hit.txt"), []byte("body here\n"), 0o600))

	// No created bound: file hit carries size_bytes and modified_at; the
	// directory hit (query matches the folder name) carries neither; no
	// created_at anywhere; no files_without_created_date key.
	w := libPostJSON(t, api, "/api/v1/library/"+ws+"/files/search", `{"query":"hit"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	raw := w.Body.String()
	assert.Contains(t, raw, `"size_bytes":`, "FR-012: a file hit carries its size")
	assert.Contains(t, raw, `"modified_at":`, "FR-012: a file hit carries its modified time")
	assert.NotContains(t, raw, `"created_at"`, "D-6: no created bound, no created_at")
	assert.NotContains(t, raw, `"files_without_created_date"`,
		"15.1: the count key exists exactly when the request has a created bound")

	// With a created bound: files_without_created_date present (possibly 0),
	// and created_at on the listed hit — but only where this disk reports
	// birth times at all (F9: the old unconditional created_at assertion
	// assumed every test disk does). The branch is selected by the same
	// INDEPENDENT probe T-I-04 uses, never through the product.
	if probeBirthTime(dir) {
		w = libPostJSON(t, api, "/api/v1/library/"+ws+"/files/search",
			`{"query":"hit","created_after":"2020-01-01T00:00:00Z"}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		raw = w.Body.String()
		assert.Contains(t, raw, `"files_without_created_date":`,
			"15.1: present (possibly 0) exactly with a created bound")
		assert.Contains(t, raw, `"created_at":`,
			"D-6: with a created bound every listed file hit carries created_at")
	} else {
		w = libPostJSON(t, api, "/api/v1/library/"+ws+"/files/search",
			`{"query":"hit","created_after":"2020-01-01T00:00:00Z"}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		raw = w.Body.String()
		assert.Contains(t, raw, `"files_without_created_date":1`,
			"BS-12: a disk without birth times leaves the one candidate out, counted")
		assert.NotContains(t, raw, `"created_at"`,
			"BS-12: nothing is listed, so no hit carries a creation date")
	}

	// Directory hit: neither size nor modified (query matches the folder).
	api2, ws2 := buildLibraryTestAPI(t)
	dir2 := workDir(api2, ws2)
	require.NoError(t, os.MkdirAll(filepath.Join(dir2, "hitdir", "inner"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir2, "hitdir", "f.txt"), []byte("x"), 0o600))
	w2 := libPostJSON(t, api2, "/api/v1/library/"+ws2+"/files/search", `{"query":"hitdir"}`)
	require.Equal(t, http.StatusOK, w2.Code, w2.Body.String())
	resp := decodeJSON[gen.FileSearchResponse](t, w2)
	require.Len(t, resp.Hits, 1)
	require.NotNil(t, resp.Hits[0].IsDir)
	assert.True(t, *resp.Hits[0].IsDir)
	assert.Nil(t, resp.Hits[0].SizeBytes, "FR-012: a directory hit carries no size")
	assert.Nil(t, resp.Hits[0].ModifiedAt, "FR-012: a directory hit carries no modified time")
}

// goldenTI06Hit is one captured baseline hit (T-I-06).
type goldenTI06Hit struct {
	Path      string `json:"path"`
	MatchKind string `json:"match_kind"`
}

// goldenTI06 is the captured baseline of a NO-FILTER search's response on the
// tree below — hit paths, match kinds and the full stats object — captured on
// the PRE-CHANGE engine per the spec's own oracle for T-I-06 (16.2; SC-002
// "golden identical before and after") and re-asserted on the candidate: the
// filters work must not move this response by a byte, so a no-filter search
// may not even grow new stats keys. (Characterisation value by construction;
// spec-sanctioned.)
var goldenTI06 = struct {
	Hits      []goldenTI06Hit `json:"hits"`
	Truncated bool            `json:"truncated"`
	Stats     map[string]any  `json:"stats"`
}{
	Hits: []goldenTI06Hit{
		{Path: "alpha.txt", MatchKind: "content"},
		{Path: "beta/gamma needle.txt", MatchKind: "name"},
	},
	Truncated: false,
	Stats: map[string]any{
		"bytes_scanned":              float64(39),
		"dirs_visited":               float64(1),
		"files_filtered_glob":        float64(0),
		"files_pruned_ignored":       float64(2),
		"files_skipped_binary":       float64(0),
		"files_skipped_long_line":    float64(0),
		"files_skipped_per_file_cap": float64(0),
		"files_skipped_problems":     float64(0),
		"files_visited":              float64(4),
		"hits_capped_per_file":       float64(0),
		"ignore_files_unreadable":    float64(0),
	},
}

// TestLibraryFilesSearch_NoFilterResponseUnchanged is T-I-06 (BS-13): the
// no-filter baseline. The fixture holds NO protected alias (16.2's note).
func TestLibraryFilesSearch_NoFilterResponseUnchanged(t *testing.T) {
	api, ws := buildLibraryTestAPI(t)
	dir := workDir(api, ws)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "beta"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("skip.txt\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "skip.txt"), []byte("ignored body\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "alpha.txt"), []byte("needle in the text\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "beta", "gamma.md"), []byte("plain\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "beta", "gamma needle.txt"), []byte("plain\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "beta", "delta.txt"), []byte("nothing\n"), 0o600))

	w := libPostJSON(t, api, "/api/v1/library/"+ws+"/files/search", `{"query":"needle"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	resp := decodeJSON[gen.FileSearchResponse](t, w)

	gotHits := make([]goldenTI06Hit, 0, len(resp.Hits))
	for _, h := range resp.Hits {
		gotHits = append(gotHits, goldenTI06Hit{Path: h.Path, MatchKind: string(h.MatchKind)})
	}

	if len(goldenTI06.Hits) == 0 {
		t.Fatalf("GOLDEN CAPTURE (pre-change engine) — hits=%+v truncated=%v raw=%s",
			gotHits, resp.Truncated, w.Body.String())
	}
	var rawStats struct {
		Stats map[string]any `json:"stats"`
	}
	require.NoError(t, jsonUnmarshal2205(w.Body.String(), &rawStats))
	assert.Equal(t, goldenTI06.Hits, gotHits, "T-I-06: hit paths and match kinds must be unchanged")
	assert.Equal(t, goldenTI06.Truncated, resp.Truncated, "T-I-06: truncation must be unchanged")
	assert.Equal(t, goldenTI06.Stats, rawStats.Stats, "T-I-06: the stats object must be unchanged")
}

// TestLibraryFilesSearch_TypeEnumMatchesEngine is architect finding A-2, as
// strengthened by review R4-N3: the contract's `file_types` enum and the
// engine's FileTypeIDs() must stay the SAME set, and the contract side is
// read from the AUTHORITATIVE contract file at run time — never from a list
// copied into the test, which could never see a contract-only addition (the
// new generated constant would be enumerated nowhere). A later feature that
// adds a type contract-first but forgets pkg/filegrep's set (or the reverse)
// fails here loudly, naming the missing side: the engine matches "an unknown
// id matches nothing" by design, so the screen's new choice would always
// answer "No files … match these filters" with no error, and the agent tool
// would not list the type at all. Oracle: 15.1's file_types enum (the
// contract file) and 15.2's FileTypeIDs (the engine).
func TestLibraryFilesSearch_TypeEnumMatchesEngine(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "contracts", "components", "schemas", "FileSearchRequest.yaml"))
	require.NoError(t, err, "the contract file must be readable from the package directory")
	var doc struct {
		Properties struct {
			FileTypes struct {
				Items struct {
					Enum []string `yaml:"enum"`
				} `yaml:"items"`
			} `yaml:"file_types"`
		} `yaml:"properties"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc), "the contract file must parse")
	contractEnum := doc.Properties.FileTypes.Items.Enum
	require.NotEmpty(t, contractEnum, "the contract's file_types.items.enum must be present — the parse found nothing")

	contract := map[string]bool{}
	for _, id := range contractEnum {
		require.False(t, contract[id], "the contract enum repeats %q — the schema declares uniqueItems: true", id)
		contract[id] = true
	}
	engine := map[string]bool{}
	for _, id := range filegrep.FileTypeIDs() {
		engine[id] = true
	}
	for id := range contract {
		if !engine[id] {
			t.Fatalf("A-2: contract type %q is missing from the engine's FileTypeIDs() — the endpoint would accept it and the engine would match nothing", id)
		}
	}
	for id := range engine {
		if !contract[id] {
			t.Fatalf("A-2: engine type %q is missing from the contract enum — the endpoint would refuse a type the agent tool accepts", id)
		}
	}
	// The generated wire constants stay pinned to the live contract enum too
	// (subset direction only: the committed generated file must not lag the
	// YAML — if regeneration was skipped, this names the stale constant).
	// The FULL-set guard above is the contract file's job, never this
	// literal's.
	for _, id := range []gen.FileSearchRequestFileTypes{
		gen.FileSearchRequestFileTypesCode,
		gen.FileSearchRequestFileTypesDocuments,
		gen.FileSearchRequestFileTypesImages,
		gen.FileSearchRequestFileTypesOther,
		gen.FileSearchRequestFileTypesPdfs,
		gen.FileSearchRequestFileTypesSlides,
		gen.FileSearchRequestFileTypesSpreadsheets,
	} {
		require.Contains(t, contract, string(id),
			"A-2: generated constant %q is absent from the contract file's enum — regenerate the wire types", string(id))
	}
}

// parityToolPaths2205 reads the hit paths out of the grep tool's rendered
// result (the same render contract the pkg/tools-side parser uses: a name
// hit is "<path>  (name match)", a content hit "<path>:<line>:  <excerpt>",
// "(no hits)" ends the parse, header/stats/match-count lines are skipped).
// It lives here because the pkg/tools test helper is not importable across
// packages.
func parityToolPaths2205(out string) []string {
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
		if len(fields) >= 2 && allDigitsParity(fields[0]) && fields[1] == "match(es)" {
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

func allDigitsParity(s string) bool {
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

// TestLibraryFilesSearch_ToolAndEndpointParity is BS-33's THEN through both
// public callers on one fixture: "the two path sets are equal and non-empty,
// and differ from the unfiltered set". The pkg/tools rows prove the tool
// alone; without this test a row could stay green while the endpoint dropped
// a field the tool sends, or the reverse. Every BS-33 filter class is here —
// type, size, modified, include_globs and (probe-gated) created — plus the
// BS-52 zero-instant presence rows, all as FULL parity rows (multiset equal
// on both callers).
func TestLibraryFilesSearch_ToolAndEndpointParity(t *testing.T) {
	api, _ := buildLibraryTestAPI(t)
	home := api.homePath
	t.Setenv(config.EnvHome, home)
	const wsID, agentID = "ws-parity", "agent-parity"
	now := time.Now().UTC().Format(time.RFC3339)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID: wsID, Name: "parity", Status: "active", CreatedAt: now, UpdatedAt: now,
		CoreTeam: []string{agentID},
	}))
	work, err := workspace.EnsureWorkDir(home, wsID)
	require.NoError(t, err)

	// The DS-1 corpus (16.3, bodies per the tool-side tree) + the DS-7 twins.
	// k-a.pdf's body carries "report" so the pdfs TYPE filter has a real
	// bite (a word that also hits non-pdfs) for its BS-33 differ control.
	corpus := map[string]string{
		"k-a.pdf": "%PDF report", "k-B.PDF": "%PDF", "k-photo.JPG": "jpg", "k-shot.png": "png",
		"k-report-q3.xlsx": "spreadsheet words report", "k-report.csv": "spreadsheet words report",
		"k-deck.Pptx": "slides", "k-report.md": "document report", "k-letter.docx": "document",
		"k-main.go": "code", "k-conf.YAML": "code", "k-clip.mp4": "video",
		"k-archive.tar.gz": "archive", "k-README": "readme words report",
		"k-pdfs.pdf/inner.txt": "document",
		"Content/c-a.txt":      "the invoice total\n", "Content/c-a.json": "the invoice total\n",
	}
	for name, body := range corpus {
		p := filepath.Join(work, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
	}
	small := []byte("the invoice amount\n" + strings.Repeat("x", 2_000-19))
	big := []byte("the invoice amount\n" + strings.Repeat("x", 2_000_000-19))
	require.NoError(t, os.WriteFile(filepath.Join(work, "Content", "c-small.txt"), small, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(work, "Content", "c-big.txt"), big, 0o600))
	for _, tc := range []struct {
		name string
		age  time.Duration
	}{{"c-new.txt", time.Hour}, {"c-old.txt", 400 * 24 * time.Hour}} {
		p := filepath.Join(work, "Content", tc.name)
		require.NoError(t, os.WriteFile(p, []byte("the invoice amount\n"), 0o600))
		mt := time.Now().Add(-tc.age)
		require.NoError(t, os.Chtimes(p, mt, mt))
	}
	// inner.txt gets a 400-day-old mtime so the modified_after row's date
	// filter has a real bite: it matches "document" but must be excluded by
	// the date bound (BS-33's differ control), while the other two "document"
	// files keep their fresh write times.
	inner := filepath.Join(work, "k-pdfs.pdf", "inner.txt")
	innerMt := time.Now().Add(-400 * 24 * time.Hour)
	require.NoError(t, os.Chtimes(inner, innerMt, innerMt))

	// The tool caller: a real registry with the advertised parameters.
	reg := tools.NewToolRegistry()
	reg.Register(tools.NewGrepTool(work, true))
	ctx := tools.WithTurnWorkspaceDir(tools.WithAgentID(context.Background(), agentID), work)
	toolSearch := func(args map[string]any) []string {
		res := reg.ExecuteWithContext(ctx, "grep", args, "", "", nil)
		require.NotNil(t, res, "the registry returned no result")
		require.False(t, res.IsError, "parity tool call must run, got: %s", res.ForLLM)
		return parityToolPaths2205(res.ForLLM)
	}
	endpointSearch := func(body string) []string {
		w := libPostJSON(t, api, "/api/v1/library/"+wsID+"/files/search", body)
		require.Equal(t, http.StatusOK, w.Code, "parity endpoint call must run: %s", w.Body.String())
		var er struct {
			Hits []struct {
				Path string `json:"path"`
			} `json:"hits"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &er), w.Body.String())
		paths := make([]string, 0, len(er.Hits))
		for _, h := range er.Hits {
			paths = append(paths, h.Path)
		}
		return paths
	}
	assertSameMultiset := func(label string, tool, endpoint []string) {
		require.Equal(t, sortedCopy2205(tool), sortedCopy2205(endpoint),
			"BS-33: %s — the agent tool and the endpoint must return the same paths", label)
	}

	d30Start := func() time.Time {
		s := time.Now().AddDate(0, 0, -29)
		y, m, d := s.Date()
		return time.Date(y, m, d, 0, 0, 0, 0, s.Location())
	}()

	type prow struct {
		name          string
		tool          map[string]any
		body          string
		want          []string // the exact expected multiset, both callers
		differ        bool     // BS-33's "differ from the unfiltered set"
		noDifferQuery string   // the unfiltered control's query, when differ
	}
	rows := []prow{
		{
			// MV-14 arithmetic over the corpus: both spreadsheet files match
			// "report" by name AND by body (2 hits each); k-README also has
			// the word but carries no extension, so the type filter excludes
			// it; k-report.md has the word but is not a spreadsheet.
			name:   "type spreadsheets",
			tool:   map[string]any{"pattern": "report", "file_types": []any{"spreadsheets"}},
			body:   `{"query":"report","file_types":["spreadsheets"]}`,
			want:   []string{"k-report-q3.xlsx", "k-report-q3.xlsx", "k-report.csv", "k-report.csv"},
			differ: true, noDifferQuery: "report",
		},
		{
			// Smart case: an all-caps pattern is case-sensitive, so only the
			// B.PDF NAME and the literal "%PDF" bodies match. Every matching
			// file is a pdf, so the type filter excludes nothing here and
			// BS-33's differ control cannot fire for this query — its bite
			// lives in the next row, on a query that also hits non-pdfs.
			name: "type pdfs (smart case)",
			tool: map[string]any{"pattern": "PDF", "file_types": []any{"pdfs"}},
			body: `{"query":"PDF","file_types":["pdfs"]}`,
			want: []string{"k-B.PDF", "k-B.PDF", "k-a.pdf"},
		},
		{
			// BS-33 differ control for the pdfs type: "report" also matches
			// non-pdf files (md/xlsx/csv/README bodies), and the type filter
			// must exclude all of them while keeping the pdf that has it.
			name:   "type pdfs (differ control)",
			tool:   map[string]any{"pattern": "report", "file_types": []any{"pdfs"}},
			body:   `{"query":"report","file_types":["pdfs"]}`,
			want:   []string{"k-a.pdf"},
			differ: true, noDifferQuery: "report",
		},
		{
			name:   "min size",
			tool:   map[string]any{"pattern": "invoice", "min_size_bytes": int64(1000)},
			body:   `{"query":"invoice","min_size_bytes":1000}`,
			want:   []string{"Content/c-big.txt", "Content/c-small.txt"},
			differ: true, noDifferQuery: "invoice",
		},
		{
			// F3 presence: the zero bound must ARRIVE as a set filter. This
			// request carries no words, so it only runs because the size
			// bound counts as a set filter (the endpoint's hasFilter and the
			// tool's hasMetaBound both honour a present zero) — a caller that
			// drops the zero-valued bound leaves neither words nor filter:
			// the endpoint refuses with 400 and the tool refuses the call,
			// so lost presence fails this row loudly on that side. Want: the
			// whole fixture tree, all 21 regular files (US-6: every file
			// passing the filters is one hit, match_kind name, no content
			// scan).
			name: "min size zero lists every file (filters-only presence)",
			tool: map[string]any{"min_size_bytes": int64(0)},
			body: `{"query":"","min_size_bytes":0}`,
			want: []string{
				"Content/c-a.json", "Content/c-a.txt", "Content/c-big.txt",
				"Content/c-new.txt", "Content/c-old.txt", "Content/c-small.txt",
				"k-B.PDF", "k-README", "k-a.pdf", "k-archive.tar.gz",
				"k-clip.mp4", "k-conf.YAML", "k-deck.Pptx", "k-letter.docx",
				"k-main.go", "k-photo.JPG", "k-pdfs.pdf/inner.txt",
				"k-report-q3.xlsx", "k-report.csv", "k-report.md", "k-shot.png",
			},
		},
		{
			name:   "max size boundary",
			tool:   map[string]any{"pattern": "invoice", "max_size_bytes": int64(102399)},
			body:   `{"query":"invoice","max_size_bytes":102399}`,
			want:   []string{"Content/c-a.json", "Content/c-a.txt", "Content/c-new.txt", "Content/c-old.txt", "Content/c-small.txt"},
			differ: true, noDifferQuery: "invoice",
		},
		{
			// "document" hits docx, md and inner.txt; the date bound excludes
			// only inner.txt (400-day mtime, see the fixture above) — the
			// filter must narrow the unfiltered set, not reproduce it.
			name:   "modified after",
			tool:   map[string]any{"pattern": "document", "modified_after": d30Start.Format(time.RFC3339)},
			body:   `{"query":"document","modified_after":"` + d30Start.Format(time.RFC3339) + `"}`,
			want:   []string{"k-letter.docx", "k-report.md"},
			differ: true, noDifferQuery: "document",
		},
		{
			name:   "modified before",
			tool:   map[string]any{"pattern": "invoice", "modified_before": time.Now().Add(-365 * 24 * time.Hour).Format(time.RFC3339)},
			body:   `{"query":"invoice","modified_before":"` + time.Now().Add(-365*24*time.Hour).Format(time.RFC3339) + `"}`,
			want:   []string{"Content/c-old.txt"},
			differ: true, noDifferQuery: "invoice",
		},
		{
			name:   "include globs",
			tool:   map[string]any{"pattern": "document", "include_globs": []any{"**/inner.txt"}},
			body:   `{"query":"document","include_globs":["**/inner.txt"]}`,
			want:   []string{"k-pdfs.pdf/inner.txt"},
			differ: true, noDifferQuery: "document",
		},
		{
			// BS-52 presence rows: equal on both callers, no differ clause.
			name: "zero-instant before excludes everything",
			tool: map[string]any{"pattern": "invoice", "modified_before": "0001-01-01T00:00:00Z"},
			body: `{"query":"invoice","modified_before":"0001-01-01T00:00:00Z"}`,
			want: []string{},
		},
		{
			name: "zero-instant after admits all",
			tool: map[string]any{"pattern": "invoice", "modified_after": "0001-01-01T00:00:00Z"},
			body: `{"query":"invoice","modified_after":"0001-01-01T00:00:00Z"}`,
			want: []string{
				"Content/c-a.json", "Content/c-a.txt", "Content/c-big.txt",
				"Content/c-new.txt", "Content/c-old.txt", "Content/c-small.txt",
			},
		},
	}

	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			got := toolSearch(r.tool)
			endpoint := endpointSearch(r.body)
			assertSameMultiset(r.name, got, endpoint)
			// The independent oracle, per caller (F3a): each result equals the
			// row's own spec-derived multiset — never merely its length (two
			// callers returning the same wrong paths with the right count
			// would satisfy a length check).
			require.Equal(t, sortedCopy2205(r.want), sortedCopy2205(got),
				"BS-33: %s — exact expected multiset, tool side", r.name)
			require.Equal(t, sortedCopy2205(r.want), sortedCopy2205(endpoint),
				"BS-33: %s — exact expected multiset, endpoint side", r.name)
			if r.differ {
				unfiltered := toolSearch(map[string]any{"pattern": r.noDifferQuery})
				same := false
				if len(unfiltered) == len(got) {
					same = equalStrings(sortedCopy2205(got), sortedCopy2205(unfiltered))
				}
				require.False(t, same, "BS-33: %s — the filtered set must differ from the unfiltered set", r.name)
			}
		})
	}

	// Created parity, only on a disk that keeps birth times, with bounds that
	// DISCRIMINATE (the late file is born strictly after the split).
	if probeBirthTime(work) {
		time.Sleep(100 * time.Millisecond)
		split := time.Now()
		time.Sleep(50 * time.Millisecond)
		require.NoError(t, os.WriteFile(filepath.Join(work, "Content", "late.txt"), []byte("the invoice amount\n"), 0o600))
		// F3: the fixture births must actually straddle the split — verified
		// from the OS's own report, loudly, before the searches run. The old
		// whole-second wire rounding would also have hidden a violated
		// premise: a cutoff floored to :00.000 puts BOTH batches after it,
		// contradicting the late-only expectation. The bounds ride RFC3339Nano
		// so the measured cutoff keeps its sub-second precision on the wire
		// (the contract takes any valid RFC 3339 instant).
		preBirth, ok := birthTimeOf(filepath.Join(work, "Content", "c-a.txt"))
		require.True(t, ok, "the probe said this disk keeps birth times; read the pre-split file's own")
		lateBirth, okLate := birthTimeOf(filepath.Join(work, "Content", "late.txt"))
		require.True(t, okLate, "the probe said this disk keeps birth times; read the late file's own")
		require.True(t, preBirth.Before(split),
			"the pre-split batch must be born before the split (c-a.txt born %v, split %v)", preBirth, split)
		require.True(t, split.Before(lateBirth),
			"the late file must be born after the split (born %v, split %v)", lateBirth, split)
		t.Run("created after", func(t *testing.T) {
			got := toolSearch(map[string]any{"pattern": "invoice", "created_after": split.Format(time.RFC3339Nano)})
			assertSameMultiset("created after", got, endpointSearch(
				`{"query":"invoice","created_after":"`+split.Format(time.RFC3339Nano)+`"}`))
			require.Equal(t, []string{"Content/late.txt"}, got)
		})
		t.Run("created before", func(t *testing.T) {
			got := toolSearch(map[string]any{"pattern": "invoice", "created_before": split.Format(time.RFC3339Nano)})
			assertSameMultiset("created before", got, endpointSearch(
				`{"query":"invoice","created_before":"`+split.Format(time.RFC3339Nano)+`"}`))
			require.Len(t, got, 6, "the six corpus files born before the split, the late file out")
		})
	}
}

// sortedCopy2205 copies and sorts a path slice: BS-33 compares multisets,
// and the walk's listing order is not part of the spec.
func sortedCopy2205(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func equalStrings(a, b []string) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
