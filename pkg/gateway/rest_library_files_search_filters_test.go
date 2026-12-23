// Filters on POST /api/v1/library/{workspace_id}/files/search — validation,
// strict decoding, hit/stats field presence and the no-filter baseline
// (library-search-2205-spec.md 16.2: T-I-01, T-I-02, T-I-05, T-I-06).
//
// Expected values come from the spec and the contract only: the exact 400
// messages from 8.2 (guaranteed with validation OFF — D-16), the check ORDER
// from 8.2, the null/absent rules from D-16/D-19, the field-presence rules
// from 15.1, and the baseline from T-I-06's captured golden. The architecture
// direction for the repeat-type sentence: it is asserted through this REAL
// route with inbound schema checking OFF (buildLibraryTestAPI's default), so
// the server-side check is what refuses it — never the browser schema.

package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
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

	// With a created bound: files_without_created_date present (possibly 0).
	w = libPostJSON(t, api, "/api/v1/library/"+ws+"/files/search",
		`{"query":"hit","created_after":"2020-01-01T00:00:00Z"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	raw = w.Body.String()
	assert.Contains(t, raw, `"files_without_created_date":`,
		"15.1: present (possibly 0) exactly with a created bound")
	assert.Contains(t, raw, `"created_at":`,
		"D-6: with a created bound every listed file hit carries created_at")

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
