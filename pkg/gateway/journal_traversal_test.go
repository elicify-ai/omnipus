//go:build linux

package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// Invalid staging IDs must be refused before any journal open, even when a
// readable journal exists at the path a missing guard would otherwise select.
// Direct handlers keep mux normalization from concealing a removed ID guard.
// Linux is explicit: the non-Linux open-watch stub cannot prove no reads.
func TestPackageJournalTraversalIDsRefusedWithoutIO(t *testing.T) {
	usePackageSeams(t)
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	packageT5.Now = func() time.Time { return at }
	const canonical = "81818181-8181-4181-8181-818181818181"
	const sentinel = "PRIVATE_JOURNAL_TRAVERSAL_SENTINEL"
	for _, tc := range []struct{ name, id string }{
		{"parent_child", "../x"},
		{"parent", ".."},
		{"slash", "a/b"},
		{"backslash", `a\b`},
		{"encoded_parent", "%2e%2e"},
		{"absolute", "/absolute-journal-id"},
		{"dotted_uuid", canonical + "."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := packageSecurityAPI(t)
			base := api.packageStagingBase()
			require.NoError(t, os.MkdirAll(base, 0o700))
			id := tc.id
			if tc.name == "absolute" {
				id = filepath.Join(api.homePath, "absolute-journal-id")
				require.True(t, filepath.IsAbs(id), "fixture ID is an absolute path")
			}
			dir := filepath.Join(base, id)
			if tc.name == "parent_child" || tc.name == "parent" {
				rel, err := filepath.Rel(base, dir)
				require.NoError(t, err)
				require.Equal(t, filepath.FromSlash(id), rel, "fixture really escapes the staging base")
			}
			seed := omnpkg.JournalFile{Version: 2, State: omnpkg.JournalDone,
				StagingID: id, WorkspaceID: sentinel, Mode: "new", CommittedAt: &at}
			require.NoError(t, os.MkdirAll(dir, 0o700))
			require.NoError(t, omnpkg.WriteJournal(dir, seed))
			paths := []string{filepath.Join(dir, omnpkg.JournalName)}
			if tc.name == "absolute" {
				// Watch both the joined path and the absolute directory itself.
				require.NoError(t, os.MkdirAll(id, 0o700))
				require.NoError(t, omnpkg.WriteJournal(id, seed))
				paths = append(paths, filepath.Join(id, omnpkg.JournalName))
			}
			marker := filepath.Join(api.homePath, "backups", "sentinel.txt")
			require.NoError(t, os.WriteFile(marker, []byte(sentinel), 0o600))
			paths = append(paths, marker)
			before := make(map[string][]byte, len(paths))
			for _, path := range paths {
				raw, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Contains(t, string(raw), sentinel, "instrument: every watched file contains the canary")
				before[path] = raw
			}
			listing := reviewListing(t, filepath.Join(api.homePath, "backups"))
			watch := newOpenWatch(t, paths)
			read, err := omnpkg.ReadJournal(dir)
			require.NoError(t, err)
			require.Equal(t, seed, read, "instrument: real ReadJournal can read the planted target")
			watch.requireProbeSeen(t, "instrument: observer sees a deliberate ReadJournal open")

			for _, method := range []string{http.MethodGet, http.MethodPost} {
				t.Run(method, func(t *testing.T) {
					w := newPackageDeadlineRecorder()
					code := "staging_not_found"
					if method == http.MethodGet {
						api.handlePackageImportGet(w, id)
					} else {
						code = "import_not_found"
						r := httptest.NewRequest(method, "/api/v1/packages/import/"+url.PathEscape(id)+"/undo", nil).WithContext(packageCtx(t))
						require.Equal(t, "/api/v1/packages/import/"+id+"/undo", r.URL.Path, "handler receives the exact adversarial ID")
						api.handlePackageImportUndo(w, r)
					}
					watch.requireNoOpens(t, "refusal never opens a selected journal or outside sentinel")
					requirePackageStatus(t, packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()}, http.StatusNotFound, code)
					require.NotContains(t, w.Body.String(), sentinel, "outside contents never enter the response")
					require.Equal(t, listing, reviewListing(t, filepath.Join(api.homePath, "backups")), "refusal creates or removes no backup entry")
					for _, path := range paths {
						raw, err := os.ReadFile(path)
						require.NoError(t, err)
						require.Equal(t, before[path], raw, "refusal leaves %s unchanged", path)
						watch.requireProbeSeen(t, "instrument: observer still sees the verification read")
					}
				})
			}
		})
	}
	t.Run("canonical_uuid_readback_control", func(t *testing.T) {
		api := packageSecurityAPI(t)
		dir := filepath.Join(api.packageStagingBase(), canonical)
		require.NoError(t, os.MkdirAll(dir, 0o700))
		require.NoError(t, omnpkg.WriteJournal(dir, omnpkg.JournalFile{Version: 2,
			State: omnpkg.JournalDone, StagingID: canonical, Mode: "new", CommittedAt: &at}))
		watch := newOpenWatch(t, []string{filepath.Join(dir, omnpkg.JournalName)})
		w := newPackageDeadlineRecorder()
		api.handlePackageImportGet(w, canonical)
		require.Equal(t, http.StatusOK, w.Code, "a canonical UUID reaches state readback; body=%s", w.Body.String())
		watch.requireProbeSeen(t, "positive control: state handler actually opens the real journal")
		var state gen.PackageImportState
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &state))
		require.Equal(t, gen.PackageImportStateStateCommitted, state.State)
		require.NotNil(t, state.UndoUntil)
		require.Equal(t, at.Add(7*24*time.Hour), *state.UndoUntil, "documented seven-day Undo window")
	})
}
