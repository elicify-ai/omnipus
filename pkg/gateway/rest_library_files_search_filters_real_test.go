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
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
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
	// totals.csv must be a CONTENT hit (DS-4: "text contains 'budget', name
	// does not"), so its body is REAL TEXT — the helper above NUL-pads, and
	// NUL bytes make a file binary and never content-scanned (the engine's
	// binary rule), so "budget" could never match its text.
	totalsBody := []byte("the budget total\n" + strings.Repeat("x", 2_000_000-17))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Finance", "totals.csv"), totalsBody, 0o600))
	require.NoError(t, os.Chtimes(filepath.Join(dir, "Finance", "totals.csv"), now.Add(-4*24*time.Hour), now.Add(-4*24*time.Hour)))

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
	// workDir is a path join only — the second tree must create its own root
	// (fixture repair; the first tree's MkdirAll above does not cover it).
	require.NoError(t, os.MkdirAll(dirS, 0o700))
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
	searchEnd := time.Now()
	resp := decodeJSON[gen.FileSearchResponse](t, w)

	if !supported {
		require.Empty(t, resp.Hits, "BS-12: an unsupported disk lists nothing under a created bound")
		require.NotNil(t, resp.Stats.FilesWithoutCreatedDate)
		assert.Equal(t, 3, *resp.Stats.FilesWithoutCreatedDate,
			"BS-12: all three candidates counted as having no creation date")
		return
	}
	// Six hits, not three: "new" matches each file's NAME and its TEXT
	// ("body new1.txt"), and the engine emits a name hit and still runs the
	// content scan — one file may appear twice (MV-14: a hit is one matching
	// line and a name match is a hit of its own; 15.2 keeps no-filter
	// behaviour unchanged).
	require.Len(t, resp.Hits, 6, "BS-11: all three created-today files, name hit + content hit each")
	for _, h := range resp.Hits {
		require.NotNil(t, h.CreatedAt, "BS-11: each hit shows its creation date")
		assert.True(t, createdAtIsToday2205F7(*h.CreatedAt, todayStart, searchEnd),
			"BS-11: created_at %v is not within today (%v to %v)", h.CreatedAt, todayStart, searchEnd)
	}
	require.NotNil(t, resp.Stats.FilesWithoutCreatedDate)
	assert.Equal(t, 0, *resp.Stats.FilesWithoutCreatedDate, "BS-14: every creation date known -> count 0")
}

// createdAtIsToday2205F7 is the exact "created today" check (CA ruling 24 Dec
// 2026, F7): not before today's start and not after the end of the search. The
// earlier check accepted the neighbouring days on both sides.
func createdAtIsToday2205F7(created, todayStart, searchEnd time.Time) bool {
	return !created.Before(todayStart) && !created.After(searchEnd)
}

// TestCreatedAtIsToday2205F7 pins the helper: a date one day off, either way,
// is refused.
func TestCreatedAtIsToday2205F7(t *testing.T) {
	start := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 24, 13, 0, 0, 0, time.UTC)
	assert.True(t, createdAtIsToday2205F7(start, start, end), "start of the day is today")
	assert.True(t, createdAtIsToday2205F7(end, start, end), "the end of the search is today")
	assert.False(t, createdAtIsToday2205F7(start.Add(-24*time.Hour), start, end), "yesterday is not today")
	assert.False(t, createdAtIsToday2205F7(start.Add(-time.Second), start, end), "one second before the start is not today")
	assert.False(t, createdAtIsToday2205F7(end.Add(24*time.Hour), start, end), "tomorrow is not today")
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

	// The protected file, then its second name INSIDE the work tree. The
	// alias's true size on disk is len(probeBody) — 28 bytes of JSON PLUS the
	// 10,000-byte pad — so every size assertion below compares against the
	// file's real byte count and a leaked size_bytes can never slip past a
	// wrong constant. One mtime unlike every other file, set AFTER linking so
	// the alias and its original share it.
	probeBody := append([]byte("{\"api_key\":\"sk-ALIAS-PROBE\"}\n"), make([]byte, 10_000)...)
	secret := filepath.Join(api.homePath, "credentials.json")
	require.NoError(t, os.WriteFile(secret, probeBody, 0o600))
	alias := filepath.Join(dir, "aliasprobe.dat")
	require.NoError(t, os.Link(secret, alias))
	uniqueMod := time.Date(2019, 3, 4, 5, 6, 7, 0, time.Local)
	require.NoError(t, os.Chtimes(alias, uniqueMod, uniqueMod))
	aliasSize := int64(len(probeBody)) // the REAL on-disk size (10,028, not the pad)

	// Control: an ORDINARY file with a matching name, a similar size over the
	// same bound and an old mtime (its own, distinct from the alias's), so
	// the filtered request below is proven able to admit SOMETHING — a pass
	// that found nothing could otherwise mean "the filters matched nothing",
	// not "the alias was refused".
	controlBody := append([]byte("aliasprobe control body\n"), make([]byte, 10_000)...)
	controlPath := filepath.Join(dir, "aliasprobe-control.txt")
	require.NoError(t, os.WriteFile(controlPath, controlBody, 0o600))
	controlMod := time.Date(2019, 5, 6, 7, 8, 9, 0, time.Local)
	require.NoError(t, os.Chtimes(controlPath, controlMod, controlMod))

	// Size+modified bounds BOTH files pass, plus a query both names match:
	// exactly the control is listed, never the alias.
	w := libPostJSON(t, api, "/api/v1/library/"+ws+"/files/search",
		`{"query":"aliasprobe","min_size_bytes":10000,"modified_before":"2020-01-01T00:00:00Z"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	resp := decodeJSON[gen.FileSearchResponse](t, w)
	require.Len(t, resp.Hits, 1,
		"BS-39: the control proves the bounds admit; the alias alone must not be there")
	assert.Equal(t, "aliasprobe-control.txt", filepath.Base(resp.Hits[0].Path),
		"BS-39: the same request must FIND the control file")
	for _, h := range resp.Hits {
		assert.NotEqual(t, "aliasprobe.dat", filepath.Base(h.Path),
			"BS-39: the alias must never be a hit")
		if h.SizeBytes != nil {
			assert.NotEqual(t, aliasSize, *h.SizeBytes,
				"SEC-2: no hit may carry the alias's true size")
		}
		if h.ModifiedAt != nil {
			assert.False(t, h.ModifiedAt.Compare(uniqueMod) == 0,
				"SEC-2: no hit may carry the alias's mtime")
		}
	}

	// A no-filter (words-only) search: the alias never appears, and no hit
	// carries its size or dates. The query matches BOTH names, so a leak
	// shows up as the alias in the hit list.
	wPlain := libPostJSON(t, api, "/api/v1/library/"+ws+"/files/search", `{"query":"probe"}`)
	require.Equal(t, http.StatusOK, wPlain.Code, wPlain.Body.String())
	respPlain := decodeJSON[gen.FileSearchResponse](t, wPlain)
	// The same query matches the control's name too, so the answer must be
	// NON-empty: require the control here, so an empty or alias-only answer
	// cannot pass the loop below (BS-39: the file is refused, the search is
	// not broken).
	plainPaths := make([]string, 0, len(respPlain.Hits))
	for _, h := range respPlain.Hits {
		plainPaths = append(plainPaths, filepath.Base(h.Path))
	}
	require.Contains(t, plainPaths, "aliasprobe-control.txt",
		"BS-39: the plain search must still find the control; an empty answer proves nothing")
	for _, h := range respPlain.Hits {
		assert.NotEqual(t, "aliasprobe.dat", filepath.Base(h.Path),
			"BS-39: a plain search must not list the alias")
		if h.SizeBytes != nil {
			assert.NotEqual(t, aliasSize, *h.SizeBytes, "SEC-2: the alias's size appears nowhere")
		}
		if h.ModifiedAt != nil {
			assert.False(t, h.ModifiedAt.Compare(uniqueMod) == 0, "SEC-2: the alias's mtime appears nowhere")
		}
	}

	// BS-39's identity check: the same request on a twin tree WITHOUT the
	// alias (but WITH the control) must equal the search WITH the alias
	// present — compared on the full hit list AND on both filter counters,
	// not just the hit count. If the implementation counts the alias in a
	// counter on purpose (it is refused by the protected check, before the
	// type/metadata checks of D-7, so equality is what the spec reads),
	// that failure is reported, not absorbed: the expectation stays.
	apiTwin, wsTwin := buildLibraryTestAPI(t)
	twinDir := workDir(apiTwin, wsTwin)
	require.NoError(t, os.MkdirAll(twinDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(twinDir, "plain.txt"), []byte("plain body\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(twinDir, "aliasprobe-control.txt"), controlBody, 0o600))
	require.NoError(t, os.Chtimes(filepath.Join(twinDir, "aliasprobe-control.txt"), controlMod, controlMod))
	wTwin := libPostJSON(t, apiTwin, "/api/v1/library/"+wsTwin+"/files/search",
		`{"query":"aliasprobe","min_size_bytes":10000,"modified_before":"2020-01-01T00:00:00Z"}`)
	require.Equal(t, http.StatusOK, wTwin.Code, wTwin.Body.String())
	respTwin := decodeJSON[gen.FileSearchResponse](t, wTwin)

	paths := make([]string, 0, len(resp.Hits))
	for _, h := range resp.Hits {
		paths = append(paths, h.Path)
	}
	twinPaths := make([]string, 0, len(respTwin.Hits))
	for _, h := range respTwin.Hits {
		twinPaths = append(twinPaths, h.Path)
	}
	assert.Equal(t, twinPaths, paths,
		"BS-39: the filtered result with the alias present must equal the search without it (full hit list)")
	assert.Equal(t, respTwin.Stats.FilesFilteredType, resp.Stats.FilesFilteredType,
		"BS-39/D-7: the type counter must be identical with and without the alias")
	assert.Equal(t, respTwin.Stats.FilesFilteredMetadata, resp.Stats.FilesFilteredMetadata,
		"BS-39/D-7: the metadata counter must be identical with and without the alias")

	// macOS leg: the same with a created filter. Platform fact (verified with
	// `touch -m -t 201905060708 f; stat -f %SB f`, coordination folder
	// gates-step3/btime-probe): setting a macOS file's MODIFIED time earlier
	// than its birth pulls the BIRTH back to the same instant — the 2019
	// Chtimes above therefore gave BOTH files 2019 birth times. The leg
	// re-creates both as fresh inodes (birth AND mtime today), so the created
	// bound admits them and only the protected check can refuse the alias
	// (BS-39's "And on macOS the same with a created filter"). No
	// modified_before here: today's mtime would fail the 2020 bound.
	if runtime.GOOS == "darwin" && probeBirthTime(dir) {
		require.NoError(t, os.Remove(alias))
		require.NoError(t, os.Remove(controlPath))
		require.NoError(t, os.Remove(secret))
		require.NoError(t, os.WriteFile(secret, probeBody, 0o600))
		require.NoError(t, os.Link(secret, alias))
		require.NoError(t, os.WriteFile(controlPath, controlBody, 0o600))
		y, m, d := time.Now().Date()
		todayStart := time.Date(y, m, d, 0, 0, 0, 0, time.Local)
		wC := libPostJSON(t, api, "/api/v1/library/"+ws+"/files/search",
			`{"query":"aliasprobe","created_after":"`+todayStart.Format(time.RFC3339)+`"}`)
		require.Equal(t, http.StatusOK, wC.Code, wC.Body.String())
		respC := decodeJSON[gen.FileSearchResponse](t, wC)
		require.Len(t, respC.Hits, 1, "BS-39 (created leg): the control proves the bound admits")
		assert.Equal(t, "aliasprobe-control.txt", filepath.Base(respC.Hits[0].Path),
			"BS-39 (created leg): the control is listed, never the alias")
	}
}

// kindChangeHookForSearch installs the deterministic kind-change hook BS-40
// requires, through the production seam
// pkg/gateway/rest_library_files_search_filters.go::fileSearchPreOpenHook —
// an atomic.Pointer[func(hostPath string)] the route calls with the host path
// JUST BEFORE the safe open of the creation read. The hook flips ONE listed
// regular file (victim) to a FIFO at exactly that moment, so the file is
// listed as regular and is no longer regular when the new filters open it.
// The previous hook value is restored by the returned func; a failed or
// never-fired flip surfaces as a test error there, never silently.
func kindChangeHookForSearch(t *testing.T, victim string) (restore func()) {
	t.Helper()
	flipped := false
	var flipErr error
	fn := func(hostPath string) {
		if flipped || filepath.Base(hostPath) != filepath.Base(victim) {
			return
		}
		flipped = true
		if err := os.Remove(hostPath); err != nil {
			flipErr = err
			return
		}
		if err := syscall.Mkfifo(hostPath, 0o600); err != nil {
			flipErr = err
		}
	}
	prev := fileSearchPreOpenHook.Swap(&fn)
	return func() {
		fileSearchPreOpenHook.Store(prev)
		if flipErr != nil {
			t.Errorf("BS-40: the pre-open hook could not flip %s to a FIFO: %v", victim, flipErr)
		}
		if !flipped {
			t.Errorf("BS-40: the pre-open hook never fired for %s — the creation read did not go through the safe-open path", victim)
		}
	}
}

// TestLibraryFilesSearch_NonRegularIgnoreFileSkippedNotBlocking is the
// founder's Q4 RED test (security review F1; spec row SEC-6, dated
// 2026-12-23): every .gitignore/.ignore the Library search reads is opened
// as in SEC-1 — a non-blocking open, the kind checked on the opened handle.
// One that is not a regular file is skipped, counted in
// `ignore_files_unreadable` when it lies in the searched folder, and the
// search continues. Before the fix the search opened the pipe with a
// blocking open and waited for a writer forever — the engine deadline and a
// client disconnect cannot interrupt it — so this test bounds itself with a
// deadline: a hang FAILS the test loudly instead of blocking the run.
func TestLibraryFilesSearch_NonRegularIgnoreFileSkippedNotBlocking(t *testing.T) {
	api, ws := buildLibraryTestAPI(t)
	dir := workDir(api, ws)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "plain.txt"), []byte("ordinary body\n"), 0o600))
	// The two non-regular ignore files, in the searched folder itself.
	require.NoError(t, syscall.Mkfifo(filepath.Join(dir, ".gitignore"), 0o600))
	require.NoError(t, syscall.Mkfifo(filepath.Join(dir, ".ignore"), 0o600))
	// After a RED failure the search goroutine is still parked on a blocking
	// open of one of the pipes, holding its walk slot — which would poison
	// every later test in this binary with "busy". Opening each pipe
	// O_RDWR|O_NONBLOCK always succeeds and satisfies a pending reader open,
	// so the abandoned search finishes and releases its slot.
	t.Cleanup(func() {
		for _, name := range []string{".gitignore", ".ignore"} {
			if f, err := os.OpenFile(filepath.Join(dir, name), os.O_RDWR|syscall.O_NONBLOCK, 0); err == nil {
				f.Close()
			}
		}
	})

	// The response is decoded into a local shape on purpose: the counter
	// arrives with the fix's contract regeneration, and a local shape keeps
	// this test compiling both before and after it.
	type resultT struct {
		code int
		body []byte
	}
	resultCh := make(chan resultT, 1)
	go func() {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/library/"+ws+"/files/search",
			// The query word is content-only on purpose (MV-14: a file whose
			// name AND content match comes back as two hits — one name hit,
			// one content hit). "body" is in the file's text but absent from
			// the name "plain.txt", so the oracle stays at exactly one hit.
			bytes.NewBufferString(`{"query":"body"}`))
		r.Header.Set("Content-Type", "application/json")
		api.HandleLibrary(w, r)
		resultCh <- resultT{code: w.Code, body: w.Body.Bytes()}
	}()

	var res resultT
	select {
	case res = <-resultCh:
	case <-time.After(15 * time.Second):
		t.Fatal("SEC-6: the search hung on a non-regular ignore file (a named pipe named " +
			".gitignore/.ignore) — an ignore file that is not a regular file must be skipped and the search must finish")
	}
	require.Equal(t, http.StatusOK, res.code, string(res.body))

	var resp struct {
		Hits []struct {
			Path string `json:"path"`
		} `json:"hits"`
		Stats struct {
			IgnoreFilesUnreadable *int `json:"ignore_files_unreadable"`
		} `json:"stats"`
	}
	require.NoError(t, json.Unmarshal(res.body, &resp), string(res.body))
	require.Len(t, resp.Hits, 1, "SEC-6: the search continues — the ordinary file is still found")
	assert.Equal(t, "plain.txt", resp.Hits[0].Path)
	require.NotNil(t, resp.Stats.IgnoreFilesUnreadable,
		"SEC-6: the skipped ignore files are counted in ignore_files_unreadable")
	assert.Equal(t, 2, *resp.Stats.IgnoreFilesUnreadable,
		"SEC-6: both non-regular ignore files in the searched folder are counted")
}

// TestLibraryFilesSearch_AncestorNonRegularIgnoreFileSkippedNotBlocking is
// SEC-6's ancestor leg (chief architect, 2026-12-23 16:25Z, item 1): a
// non-regular ignore file ABOVE the searched folder — a named pipe named
// .gitignore in the work tree root while the search is scoped to sub/ — must
// not block the search either. The ancestor layer load runs through the same
// safe open (rest_library_files_search_ignore.go::fileSearchIgnoreFS, wired
// by buildFileSearchRoots), and an ancestor ignore file that cannot be read
// degrades to "no rules from that file" WITHOUT entering
// ignore_files_unreadable — only ignore files inside the searched folder are
// counted there. The readable ancestor .ignore beside the pipe is the load
// proof: its rule must still prune sub/excluded.txt, so a build that stopped
// loading ancestor layers at all cannot pass this test either (its mutant
// would list excluded.txt and fail the hit list).
//
// Windows is excluded by this file's build tag, like the sibling FIFO test
// above (Mkfifos have no Windows leg in this fixture).
func TestLibraryFilesSearch_AncestorNonRegularIgnoreFileSkippedNotBlocking(t *testing.T) {
	api, ws := buildLibraryTestAPI(t)
	dir := workDir(api, ws)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "sub"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "sub", "inside.txt"), []byte("needle thread\n"), 0o600))
	// Would be a content hit if the walk reached it; the ancestor rule keeps
	// it out, so its absence is evidence the ancestor layer loaded and
	// applied. "needle" is in neither file's NAME (MV-14), so the unpruned
	// tree would yield exactly two hits and the pruned one exactly one.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "sub", "excluded.txt"), []byte("needle kept out\n"), 0o600))
	// The ancestor ignore files, one level ABOVE the searched folder: the
	// readable .ignore whose rule prunes excluded.txt, and the pipe under
	// test beside it.
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".ignore"), []byte("excluded.txt\n"), 0o600))
	require.NoError(t, syscall.Mkfifo(filepath.Join(dir, ".gitignore"), 0o600))
	// The same slot repair as the sibling test: a hung ancestor open keeps
	// its walk slot after a RED failure; an O_RDWR|O_NONBLOCK open of the
	// pipe always succeeds and satisfies a pending reader open, so the
	// abandoned search finishes and releases its slot.
	t.Cleanup(func() {
		if f, err := os.OpenFile(filepath.Join(dir, ".gitignore"), os.O_RDWR|syscall.O_NONBLOCK, 0); err == nil {
			f.Close()
		}
	})

	type resultT struct {
		code int
		body []byte
	}
	resultCh := make(chan resultT, 1)
	go func() {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/library/"+ws+"/files/search",
			bytes.NewBufferString(`{"query":"needle","path":"sub"}`))
		r.Header.Set("Content-Type", "application/json")
		api.HandleLibrary(w, r)
		resultCh <- resultT{code: w.Code, body: w.Body.Bytes()}
	}()

	var res resultT
	select {
	case res = <-resultCh:
	case <-time.After(15 * time.Second):
		t.Fatal("SEC-6: the search hung on a non-regular ignore file ABOVE the searched " +
			"folder — an ancestor .gitignore/.ignore must be opened through the safe open " +
			"and refused without waiting, the same as one inside the searched folder")
	}
	require.Equal(t, http.StatusOK, res.code, string(res.body))

	var resp gen.FileSearchResponse
	require.NoError(t, json.Unmarshal(res.body, &resp), string(res.body))
	assert.False(t, resp.Truncated, "SEC-6: the scoped search finishes normally, not truncated")
	paths := make([]string, 0, len(resp.Hits))
	for _, h := range resp.Hits {
		paths = append(paths, h.Path)
	}
	require.Len(t, paths, 1,
		"SEC-6: the ancestor rule pruned excluded.txt and kept inside.txt — got %v", paths)
	assert.Equal(t, "sub/inside.txt", paths[0])
	require.NotNil(t, resp.Stats.IgnoreFilesUnreadable,
		"SEC-6: the counter is reported even when nothing inside the scope was unreadable")
	assert.Equal(t, 0, *resp.Stats.IgnoreFilesUnreadable,
		"SEC-6: only ignore files inside the searched folder are counted — the ancestor pipe is not")
}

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
	api, ws := buildLibraryTestAPI(t)
	dir := workDir(api, ws)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "victim.txt"), []byte("body\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bystander.txt"), []byte("bystander\n"), 0o600))

	// The deterministic kind change (BS-40): victim.txt is a regular file
	// when listed, and is swapped to a FIFO at the exact moment the filters'
	// safe open reaches it. The hook drives the production seam; the test
	// never skips on a missing capability.
	restoreHook := kindChangeHookForSearch(t, filepath.Join(dir, "victim.txt"))
	defer restoreHook()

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
