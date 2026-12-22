package gateway

// packages_imports_list_test.go — GET /api/v1/packages/imports
// (listPackageImports, contract 093d3dd87; epic #1094 landing 1, CA ruling
// on wireframe Q2), through the registered routes.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func callPackageImportsList(t *testing.T, api *restAPI, method string) packageHTTP {
	t.Helper()
	req := packageAuthRequest(t, method, "/api/v1/packages/imports", nil)
	return serveRegisteredPackage(t, api, req)
}

func TestPackageImportsList(t *testing.T) {
	t.Run("empty_install_answers_an_empty_list", func(t *testing.T) {
		usePackageSeams(t)
		api := packageAPI(t)
		got := callPackageImportsList(t, api, http.MethodGet)
		require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
		var body gen.PackageImportList
		require.NoError(t, json.Unmarshal(got.Body, &body))
		require.NotNil(t, body.Imports, "imports is [] not null")
		require.Empty(t, body.Imports)
		require.JSONEq(t, `{"imports":[]}`, string(got.Body))
	})

	t.Run("lists_the_imports_inside_the_window_with_the_frozen_fields", func(t *testing.T) {
		usePackageSeams(t)
		now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
		packageT5.Now = func() time.Time { return now }
		api := packageAPI(t)
		base := api.packageStagingBase()
		put := func(id string, at time.Time, state omnpkg.JournalState, policy string) {
			dir := filepath.Join(base, id)
			require.NoError(t, os.MkdirAll(dir, 0o700))
			j := omnpkg.NewImportJournal(state, id, "", []string{"new-agent"})
			j.Version = omnpkg.JournalVersionItems
			j.UndoPolicy = policy
			j.CommittedAt = &at
			j.Items = []omnpkg.JournalItem{{Ref: "skill:notes", Kind: omnpkg.ElementTypeSkill, State: omnpkg.ItemStatePublished}}
			require.NoError(t, omnpkg.WriteJournal(dir, j))
		}
		older := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
		newer := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
		expired := "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
		put(older, now.Add(-30*time.Hour), omnpkg.JournalRolledBack, omnpkg.UndoPerson)
		put(newer, now.Add(-time.Hour), omnpkg.JournalDone, "")
		put(expired, now.Add(-8*24*time.Hour), omnpkg.JournalDone, "")

		got := callPackageImportsList(t, api, http.MethodGet)
		require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
		var body gen.PackageImportList
		require.NoError(t, json.Unmarshal(got.Body, &body))
		require.Len(t, body.Imports, 3, "O-79/O-80/O-81: the expired import remains listed")
		first, second, third := body.Imports[0], body.Imports[1], body.Imports[2]
		require.Equal(t, newer, first.Id, "newest first")
		require.Equal(t, gen.PackageImportSummaryStateCommitted, first.State)
		require.True(t, now.Add(-time.Hour).Equal(first.ImportedAt))
		require.True(t, now.Add(-time.Hour).Add(omnpkg.UndoWindow).Equal(first.UndoUntil))
		require.Equal(t, map[string]int{"agent": 1, "skill": 1}, first.Counts)
		require.Equal(t, older, second.Id)
		require.Equal(t, gen.PackageImportSummaryStateUndone, second.State)
		require.Equal(t, expired, third.Id, "O-81: exact expired staging ID, last in newest-first order")
		require.Equal(t, gen.PackageImportSummaryStateExpired, third.State, "O-79/O-80/O-81: server-derived expired state")
		require.True(t, now.Add(-8*24*time.Hour).Equal(third.ImportedAt), "O-81: exact expired import time")
		require.True(t, now.Add(-8*24*time.Hour).Add(omnpkg.UndoWindow).Equal(third.UndoUntil), "O-79/O-81: exact expired Undo deadline")
		require.Equal(t, map[string]int{"agent": 1, "skill": 1}, third.Counts, "O-81: frozen counts remain present after expiry")
	})

	t.Run("other_methods_answer_405", func(t *testing.T) {
		usePackageSeams(t)
		api := packageAPI(t)
		for _, m := range []string{http.MethodPost, http.MethodDelete, http.MethodPut} {
			got := callPackageImportsList(t, api, m)
			require.Equal(t, http.StatusMethodNotAllowed, got.Code, "%s body=%s", m, got.Body)
		}
	})

	t.Run("needs_authentication", func(t *testing.T) {
		usePackageSeams(t)
		api := packageAPI(t)
		req := packageAuthRequest(t, http.MethodGet, "/api/v1/packages/imports", nil)
		req.Header.Del("Authorization")
		got := serveRegisteredPackage(t, api, req)
		require.Equal(t, http.StatusUnauthorized, got.Code, "body=%s", got.Body)
	})
}
