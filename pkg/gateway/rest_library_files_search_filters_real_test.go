// Filters on POST /api/v1/library/{workspace_id}/files/search — real files,
// real creation dates, protected aliases and the walk slot (16.2: T-I-03,
// T-I-04, T-I-12, T-I-13). Oracles: DS-4, BS-7/BS-16, BS-11/BS-12, BS-39,
// BS-40 and SEC-2. Expected values come from the spec, never the code.
//
// Build tag: the protected-alias test uses hard links and the creation-date
// branch is 16.5's linux+darwin scope; Windows has no hard-link leg in this
// fixture.

//go:build linux || darwin

package gateway

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/filegrep"
)

// TestLibraryFilesSearch_ModifiedAndSizeRealFiles is T-I-03: DS-4 under
// "budget" + Spreadsheets + Last 30 days + 1-10 MB — exactly Finance/Q3
// budget.xlsx and Finance/totals.csv (totals.csv is a CONTENT hit: the word
// is only in its text). Size edges are DS-3's exact byte counts (BS-16), the
// modified start is D-4's calendar-day rule.
func TestLibraryFilesSearch_ModifiedAndSizeRealFiles(t *testing.T) {
	api, ws := buildLibraryTestAPI(t)
	dir := workDir(api, ws)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "Finance", "old"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "Finance", "budget-archive"), 0o700))
	now := time.Now()

	write := func(rel string, size int, age time.Duration, body string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		data := make([]byte, size)
		copy(data, body)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		mt := now.Add(-age)
		require.NoError(t, os.Chtimes(p, mt, mt))
	}

	write("Finance/Q3 budget.xlsx", 2_000_000, 4*24*time.Hour, "%XLSX budget book")
	write("Finance/old/budget-draft.csv", 18_000, 14*24*time.Hour, "budget csv")
	write("Finance/budget notes.md", 2_000_000, 4*24*time.Hour, "budget note")
	write("Finance/budget-2024.xlsx", 2_000_000, 400*24*time.Hour, "budget old book")
	write("Finance/forecast.xlsx", 2_000_000, 4*24*time.Hour, "forecast book")
	write("Finance/totals.csv", 2_000_000, 4*24*time.Hour, "the budget total\n")

	// DS-4: words + type + modified + size.
	start := now.AddDate(0, 0, -29)
	y, m, d := start.Date()
	startOfDay := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	body := `{"query":"budget","file_types":["spreadsheets"],` +
		`"modified_after":"` + startOfDay.Format(time.RFC3339) + `",` +
		`"min_size_bytes":1048576,"max_size_bytes":10485759,"path":"Finance"}`
	w := libPostJSON(t, api, "/api/v1/library/"+ws+"/files/search", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	resp := decodeJSON[gen.FileSearchResponse](t, w)

	paths := make([]string, 0, len(resp.Hits))
	for _, h := range resp.Hits {
		if h.IsDir != nil && *h.IsDir {
			t.Fatalf("D-5: folder %q must never be listed under a filter", h.Path)
		}
		paths = append(paths, h.Path)
	}
	require.Len(t, paths, 2, "DS-4: exactly the two admitted files, got %v", paths)
	assert.Equal(t, "Finance/Q3 budget.xlsx", paths[0])
	assert.Equal(t, "Finance/totals.csv", paths[1])
	// BS-19: totals.csv is a content hit — the word is only in its text.
	for _, h := range resp.Hits {
		if h.Path == "Finance/totals.csv" {
			assert.Equal(t, gen.FileSearchResponseHitsMatchKindContent, h.MatchKind,
				"BS-19: the name-only word must produce a content hit for totals.csv")
		}
	}

	// BS-16 through the route: DS-3's boundary sizes with a max bound.
	apiS, wsS := buildLibraryTestAPI(t)
	dirS := workDir(apiS, wsS)
	for _, tc := range []struct {
		name  string
		size  int64
		inMax bool
	}{{"b-102399.txt", 102_399, true}, {"b-102400.txt", 102_400, false}} {
		require.NoError(t, os.WriteFile(filepath.Join(dirS, tc.name), make([]byte, tc.size), 0o600))
	}
	wS := libPostJSON(t, apiS, "/api/v1/library/"+wsS+"/files/search",
		`{"query":"","max_size_bytes":102399}`)
	require.Equal(t, http.StatusOK, wS.Code, wS.Body.String())
	respS := decodeJSON[gen.FileSearchResponse](t, wS)
	require.Len(t, respS.Hits, 1, "DS-3: under 100 KB admits 102,399 and not 102,400")
	assert.Equal(t, "b-102399.txt", respS.Hits[0].Path)
}

// birthTimeSupportedOn probes the directory's disk for birth-time support
// INDEPENDENT of the product, so T-I-04's expected branch is selected by the
// disk (16.2 T-I-04 "independent probe selects the branch").
func birthTimeSupportedOn(t *testing.T, dir string) bool {
	t.Helper()
	return probeBirthTime(dir)
}

// TestLibraryFilesSearch_CreatedRealFiles is T-I-04 (BS-11/BS-12/BS-14): on
// a probed-supported disk the created-today files are listed each with
// created_at; on a probed-unsupported disk none is listed and the count names
// every candidate.
func TestLibraryFilesSearch_CreatedRealFiles(t *testing.T) {
	api, ws := buildLibraryTestAPI(t)
	dir := workDir(api, ws)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	for _, name := range []string{"new1.txt", "new2.txt", "new3.txt"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("body "+name+"\n"), 0o600))
	}
	supported := birthTimeSupportedOn(t, dir)

	// Created: Today — the screen resolves start = 00:00 today (D-4).
	y, m, d := time.Now().Date()
	todayStart := time.Date(y, m, d, 0, 0, 0, 0, time.Local)
	req := `{"query":"new","created_after":"` + todayStart.Format(time.RFC3339) + `"}`
	w := libPostJSON(t, api, "/api/v1/library/"+ws+"/files/search", req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	resp := decodeJSON[gen.FileSearchResponse](t, w)

	if !supported {
		require.Empty(t, resp.Hits, "BS-12: an unsupported disk lists nothing under a created bound")
		require.NotNil(t, resp.Stats.FilesWithoutCreatedDate)
		assert.Equal(t, 3, *resp.Stats.FilesWithoutCreatedDate,
			"BS-12: all three candidates counted as having no creation date")
		return
	}
	require.Len(t, resp.Hits, 3, "BS-11: all three created-today files listed")
	for _, h := range resp.Hits {
		require.NotNil(t, h.CreatedAt, "BS-11: each hit shows its creation date")
		assert.True(t, h.CreatedAt.After(todayStart.Add(-24*time.Hour)) && h.CreatedAt.Before(time.Now().Add(24*time.Hour)),
			"BS-11: created_at %v is today's date", h.CreatedAt)
	}
	require.NotNil(t, resp.Stats.FilesWithoutCreatedDate)
	assert.Equal(t, 0, *resp.Stats.FilesWithoutCreatedDate, "BS-14: every creation date known -> count 0")
}

// TestFilesSearch_ProtectedAliasMetadata is T-I-12 (BS-39, SEC-2): a second
// name (hard link) inside the workspace for a protected file —
// $OMNIPUS_HOME/credentials.json, the fixture shape the carve-out tests use —
// never becomes a hit, its size and dates appear nowhere, and the filtered
// result is identical to the same search without that file. On macOS the same
// with a created filter.
func TestFilesSearch_ProtectedAliasMetadata(t *testing.T) {
	api, ws := buildLibraryTestAPI(t)
	dir := workDir(api, ws)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "plain.txt"), []byte("plain body\n"), 0o600))

	// The protected file, then its second name INSIDE the work tree. One
	// unique size (exactly 10,000 bytes) and one mtime unlike every other
	// file, so the bounds below only the alias would pass; the mtime is set
	// AFTER linking so the alias and its original share it.
	probeBody := append([]byte("{\"api_key\":\"sk-ALIAS-PROBE\"}\n"), make([]byte, 10_000)...)
	secret := filepath.Join(api.homePath, "credentials.json")
	require.NoError(t, os.WriteFile(secret, probeBody, 0o600))
	alias := filepath.Join(dir, "aliasprobe.dat")
	require.NoError(t, os.Link(secret, alias))
	uniqueMod := time.Date(2019, 3, 4, 5, 6, 7, 0, time.Local)
	require.NoError(t, os.Chtimes(alias, uniqueMod, uniqueMod))

	// Size+modified bounds ONLY the alias would pass, plus a query only its
	// name matches: the candidate answers 0 hits; a leak answers with the
	// alias.
	w := libPostJSON(t, api, "/api/v1/library/"+ws+"/files/search",
		`{"query":"aliasprobe","min_size_bytes":10000,"modified_before":"2020-01-01T00:00:00Z"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	resp := decodeJSON[gen.FileSearchResponse](t, w)
	for _, h := range resp.Hits {
		assert.NotEqual(t, "aliasprobe.dat", filepath.Base(h.Path),
			"BS-39: the alias must never be a hit")
		assert.Nil(t, h.SizeBytes, "SEC-2: no hit may carry the alias's size")
	}
	assert.Empty(t, resp.Hits, "BS-39: bounds only the alias passes must list nothing")

	// A no-filter (words-only) search: the alias never appears, and no hit
	// carries its size or dates. The query matches the alias's NAME, so a
	// leak shows up as the alias in the hit list.
	wPlain := libPostJSON(t, api, "/api/v1/library/"+ws+"/files/search", `{"query":"probe"}`)
	require.Equal(t, http.StatusOK, wPlain.Code, wPlain.Body.String())
	respPlain := decodeJSON[gen.FileSearchResponse](t, wPlain)
	for _, h := range respPlain.Hits {
		assert.NotEqual(t, "aliasprobe.dat", filepath.Base(h.Path),
			"BS-39: a plain search must not list the alias")
		if h.SizeBytes != nil {
			assert.NotEqual(t, int64(10_000), *h.SizeBytes, "SEC-2: the alias's size appears nowhere")
		}
		if h.ModifiedAt != nil {
			assert.False(t, h.ModifiedAt.Compare(uniqueMod) == 0, "SEC-2: the alias's mtime appears nowhere")
		}
	}

	// BS-39's identity check: the same request on a twin tree WITHOUT the
	// alias returns the same hits.
	apiTwin, wsTwin := buildLibraryTestAPI(t)
	require.NoError(t, os.MkdirAll(workDir(apiTwin, wsTwin), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(workDir(apiTwin, wsTwin), "plain.txt"), []byte("plain body\n"), 0o600))
	wTwin := libPostJSON(t, apiTwin, "/api/v1/library/"+wsTwin+"/files/search",
		`{"query":"aliasprobe","min_size_bytes":10000,"modified_before":"2020-01-01T00:00:00Z"}`)
	require.Equal(t, http.StatusOK, wTwin.Code, wTwin.Body.String())
	respTwin := decodeJSON[gen.FileSearchResponse](t, wTwin)
	assert.Len(t, resp.Hits, len(respTwin.Hits),
		"BS-39: the filtered result with the alias present must equal the search without it")

	// macOS leg: the same with a created filter.
	if runtime.GOOS == "darwin" && probeBirthTime(dir) {
		y, m, d := time.Now().Date()
		todayStart := time.Date(y, m, d, 0, 0, 0, 0, time.Local)
		wC := libPostJSON(t, api, "/api/v1/library/"+ws+"/files/search",
			`{"query":"aliasprobe","created_after":"`+todayStart.Format(time.RFC3339)+`","modified_before":"2020-01-01T00:00:00Z"}`)
		require.Equal(t, http.StatusOK, wC.Code, wC.Body.String())
		respC := decodeJSON[gen.FileSearchResponse](t, wC)
		for _, h := range respC.Hits {
			assert.NotEqual(t, "aliasprobe.dat", filepath.Base(h.Path),
				"BS-39 (created leg): the alias must never be a hit")
			assert.Nil(t, h.CreatedAt, "SEC-2: the alias's creation date appears nowhere")
		}
		assert.Empty(t, respC.Hits)
	}
}

// kindChangeHookForSearch installs the deterministic kind-change hook BS-40
// requires: the hook flips ONE listed regular file to non-regular at the
// moment the new filters open it. The Library route has no such seam in the
// pre-change code, so this returns ok=false today; the test then fails with
// the loud BLOCKED fatal below — a named missing element, never a silent
// skip. When the developers add the seam (the established shape is grep's
// settable pre-open hook in pkg/tools), this function drives it.
func kindChangeHookForSearch(t *testing.T) (release func(), ok bool) {
	t.Helper()
	return nil, false
}

// walkSlotHandle2205 holds one shared walk slot (MV-11) for T-I-13.
type walkSlotHandle2205 struct{ held bool }

func acquireWalkSlot2205(t *testing.T) walkSlotHandle2205 {
	t.Helper()
	if !filegrep.TryAcquireNow() {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		require.True(t, filegrep.TryAcquire(ctx), "the test could not acquire a walk slot to hold")
	}
	return walkSlotHandle2205{held: true}
}

func (s walkSlotHandle2205) release() {
	if s.held {
		filegrep.Release()
	}
}

func (s walkSlotHandle2205) assertSecondSlotAcquirable(t *testing.T) {
	t.Helper()
	if !filegrep.TryAcquireNow() {
		t.Fatal("BS-40: the route never released its walk slot — the release is part of the contract")
	}
	filegrep.Release()
}

// TestLibraryFilesSearch_KindChangeDuringOpen is T-I-13 (BS-40): a file
// listed as regular that is no longer a regular file when the new filters
// open it — the search finishes before its deadline, the file is refused and
// counted, and the walk slot is released (the test holds the OTHER shared
// slot throughout and re-acquires the released one afterwards).
func TestLibraryFilesSearch_KindChangeDuringOpen(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("BS-40 is specified for Linux (16.5); this runner is another OS")
	}
	hookRelease, hookOK := kindChangeHookForSearch(t)
	if !hookOK {
		t.Fatal("BLOCKED: the Library files-search route has no deterministic kind-change test hook — " +
			"required by library-search-2205-spec.md 16.2 T-I-13 / BS-40 (the hook must flip the kind of " +
			"one listed file to non-regular at the moment the new filters open it)")
	}
	defer hookRelease()

	api, ws := buildLibraryTestAPI(t)
	dir := workDir(api, ws)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "victim.txt"), []byte("body\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bystander.txt"), []byte("bystander\n"), 0o600))

	// Hold the OTHER shared walk slot for the whole check (MV-11: two slots).
	slot := acquireWalkSlot2205(t)
	defer slot.release()

	y, m, d := time.Now().Date()
	todayStart := time.Date(y, m, d, 0, 0, 0, 0, time.Local)
	w := libPostJSON(t, api, "/api/v1/library/"+ws+"/files/search",
		`{"query":"","created_after":"`+todayStart.Format(time.RFC3339)+`"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	resp := decodeJSON[gen.FileSearchResponse](t, w)
	assert.False(t, resp.Truncated, "BS-40: the search completes before its deadline")
	assert.Equal(t, 1, resp.Stats.FilesSkippedProblems,
		"BS-40: the kind-changed file is refused and counted as a per-file problem")
	for _, h := range resp.Hits {
		assert.NotEqual(t, "victim.txt", filepath.Base(h.Path),
			"BS-40: the file that stopped being regular is never a hit")
	}

	// The released slot: after the search returned, the test can still
	// acquire a second slot while still holding its own.
	slot.assertSecondSlotAcquirable(t)
}
