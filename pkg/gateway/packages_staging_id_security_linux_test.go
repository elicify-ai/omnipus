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

// Lead security follow-up: validate before opening any selected journal, even
// when a readable, committed journal was planted at the rejected location.
// Calls the concrete handlers, not a stand-in: mux path cleaning/dispatch must
// not mask a removed handler guard. This is not an auth or full-Apply test.
// Lexical acceptance/status is a characterization test: the contract declares
// unknown-ID 404s but no UUID grammar. URN/braces are accepted controls, not
// asserted malformed. Linux owns the real IN_OPEN proof; no silent stub here.
func TestPackageStagingIDs_ValidateBeforeJournalRead(t *testing.T) {
	const canonical = "81818181-8181-4181-8181-818181818181"
	for _, tc := range []struct {
		name, id string
		accepted bool
	}{
		{"parent_traversal", "../x", false},
		{"slash", "a/b", false},
		{"backslash", `a\b`, false},
		{"hidden", ".hidden", false},
		{"empty", "", false},
		{"dotted", canonical + ".", false},
		{"non_uuid", "not-a-uuid", false},
		{"canonical_uuid_control", canonical, true},
		{"urn_uuid_characterization", "urn:uuid:" + canonical, true},
		{"braced_uuid_characterization", "{" + canonical + "}", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				t.Run(method, func(t *testing.T) {
					usePackageSeams(t)
					at := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
					packageT5.Now = func() time.Time { return at }
					api := packageAPI(t)
					base := api.packageStagingBase()
					dir := filepath.Join(base, tc.id)
					if tc.name == "parent_traversal" {
						rel, err := filepath.Rel(base, dir)
						require.NoError(t, err)
						require.Equal(t, filepath.Join("..", "x"), rel, "instrument watches a real journal outside staging")
					}
					require.NoError(t, os.MkdirAll(dir, 0o700))
					seed := omnpkg.JournalFile{Version: 2, State: omnpkg.JournalDone, StagingID: tc.id, Mode: "new", CommittedAt: &at}
					require.NoError(t, omnpkg.WriteJournal(dir, seed))
					path := filepath.Join(dir, omnpkg.JournalName)
					before := fileBytes(t, path)
					watch := newOpenWatch(t, []string{path})
					require.Equal(t, before, fileBytes(t, path))
					watch.requireProbeSeen(t, "instrument: the planted journal is readable and the watcher sees its open")

					w := newPackageDeadlineRecorder()
					if method == http.MethodGet {
						api.handlePackageImportGet(w, tc.id)
					} else {
						urlPath := "/api/v1/packages/import/" + url.PathEscape(tc.id) + "/undo"
						r := httptest.NewRequest(http.MethodPost, urlPath, nil).WithContext(packageCtx(t))
						require.Equal(t, "/api/v1/packages/import/"+tc.id+"/undo", r.URL.Path, "the raw handler receives exactly the adversarial ID, not a mux-normalized substitute")
						api.handlePackageImportUndo(w, r)
					}
					got := packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()}
					if !tc.accepted {
						watch.requireNoOpens(t, "rejected ID never opens the planted journal, including a traversal target outside staging")
						code := omnpkg.CodeStagingNotFound
						if method == http.MethodPost {
							code = omnpkg.CodeImportNotFound
						}
						requirePackageStatus(t, got, http.StatusNotFound, code)
						require.Equal(t, before, fileBytes(t, path), "refusal does not rewrite a planted journal")
						return
					}
					require.Positive(t, watch.drain(t), "accepted control reaches the seeded journal; guard-removal probes are not hidden by missing files")
					require.Equal(t, http.StatusOK, got.Code, "accepted-form characterization; body=%s", got.Body)
					if method == http.MethodGet {
						var state gen.PackageImportState
						require.NoError(t, json.Unmarshal(got.Body, &state))
						require.Equal(t, gen.PackageImportStateStateCommitted, state.State)
						require.NotNil(t, state.UndoUntil)
						require.True(t, at.Add(7*24*time.Hour).Equal(*state.UndoUntil), "Q139: exactly seven days from the fixed commit")
						require.NotNil(t, state.Result)
						require.Empty(t, state.Result.Created, "seed has no agent rows")
						require.Equal(t, before, fileBytes(t, path), "GET readback is read-only")
					} else {
						var result gen.PackageImportUndoResult
						require.NoError(t, json.Unmarshal(got.Body, &result))
						require.Equal(t, tc.id, result.StagingId)
						require.Equal(t, []gen.PackageItemRow{}, result.RemovedItems)
						require.Empty(t, result.KeptItems, "seed has no items to retain")
						saved, err := omnpkg.ReadJournal(dir)
						require.NoError(t, err)
						require.Equal(t, omnpkg.JournalRolledBack, saved.State)
						require.Equal(t, omnpkg.UndoPerson, saved.UndoPolicy)
					}
				})
			}
		})
	}
}
