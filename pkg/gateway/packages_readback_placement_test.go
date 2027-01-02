package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

const (
	placementUnlisted = "75757575-7575-4575-8575-757575757575"
	placementTeam     = "Cedarwatch Observatory"
)

func applyWithoutPlacementAnswer(t *testing.T) (exportMemoryServer, string, string, string) {
	t.Helper()
	source := newExportMemoryServer(t)
	source.seedAgent(t, specSourceID, "Writer", "")
	source.seedAgent(t, placementUnlisted, "Reviewer", "")
	require.NoError(t, workspace.SaveRecord(source.api.homePath, workspace.Workspace{
		ID: "observatory", Name: placementTeam, Status: "active", CoreTeam: []string{specSourceID},
	}))
	bundle := source.download(t, source.review(t, exportMemoryEverything()))
	dest, fallback := emptyExportMemoryDestination(t, source)
	got := dest.call(t, http.MethodPost, "/api/v1/packages/import", "application/octet-stream", bundle)
	require.Equal(t, http.StatusCreated, got.Code, "stage backup: %s", got.Body)
	var preview gen.PackageImportPreview
	require.NoError(t, json.Unmarshal(got.Body, &preview))
	route := "/api/v1/packages/import/" + preview.StagingId
	apply := gen.PackageImportApplyRequest{Mode: "new", WorkspaceId: &fallback}
	// Verify the server committed, but do not use its Apply result to recover placement.
	got = dest.call(t, http.MethodPost, route+"/apply", "application/json", b8JSON(t, apply))
	require.Equal(t, http.StatusOK, got.Code, "commit backup: %s", got.Body)
	ids, err := workspace.ListWorkspaceIDs(dest.api.homePath)
	require.NoError(t, err)
	require.Len(t, ids, 2, "the restored workspace must be separate from the chosen destination")
	for _, id := range ids {
		if id == fallback {
			continue
		}
		restored, err := workspace.LoadRecord(dest.api.homePath, id)
		require.NoError(t, err)
		require.Equal(t, placementTeam, restored.Name)
		return dest, preview.StagingId, fallback, id
	}
	t.Fatal("fixture did not restore a workspace outside the selected destination")
	return exportMemoryServer{}, "", "", ""
}

func placementReadback(t *testing.T, dest exportMemoryServer, stagingID string, want gen.PackageImportStateState) gen.PackageImportState {
	t.Helper()
	got := dest.call(t, http.MethodGet, "/api/v1/packages/import/"+stagingID, "", nil)
	require.Equal(t, http.StatusOK, got.Code, "read back import state: %s", got.Body)
	var state gen.PackageImportState
	require.NoError(t, json.Unmarshal(got.Body, &state))
	require.Equal(t, want, state.State)
	return state
}

func requirePlacementReadback(t *testing.T, dest exportMemoryServer, stagingID, fallback, bundled string, legacy bool) []string {
	t.Helper()
	state := placementReadback(t, dest, stagingID, gen.PackageImportStateStateCommitted)
	require.NotNil(t, state.Result)
	require.Len(t, state.Result.Created, 2)
	placements, ids, names := map[string]string{}, map[string]string{}, map[string]string{}
	for _, row := range state.Result.Created {
		placements[row.SourceId], ids[row.SourceId], names[row.SourceId] = row.WorkspaceId, row.NewId, row.Name
	}
	require.Equal(t, map[string]string{specSourceID: "Writer", placementUnlisted: "Reviewer"}, names)
	require.Equal(t, []string{ids[specSourceID]}, workspaceTeam(t, dest.api.homePath, bundled), "only the writer belongs to the bundled workspace")
	require.Equal(t, []string{ids[placementUnlisted]}, workspaceTeam(t, dest.api.homePath, fallback), "only the reviewer belongs to the selected destination")
	wantBundled := bundled
	if legacy {
		wantBundled = fallback
	}
	require.Equal(t, map[string]string{specSourceID: wantBundled, placementUnlisted: fallback}, placements,
		"committed readback must name each actual workspace, or the selected destination for a legacy journal")
	return []string{ids[specSourceID], ids[placementUnlisted]}
}

func TestPackageGetReadback_PreservesSplitPlacementAfterLostApplyAnswer(t *testing.T) {
	dest, stagingID, fallback, bundled := applyWithoutPlacementAnswer(t)
	requirePlacementReadback(t, dest, stagingID, fallback, bundled, false)
}

func TestPackageGetReadback_PlacementJournalCompatibility(t *testing.T) {
	for _, format := range []string{"legacy", "current"} {
		for _, inverse := range []string{"undo", "startup recovery"} {
			t.Run(format+"/"+inverse, func(t *testing.T) {
				dest, id, fallback, bundled := applyWithoutPlacementAnswer(t)
				path := b2JournalPath(dest.api.homePath, id)
				legacy := format == "legacy"
				if legacy {
					raw, err := os.ReadFile(path)
					require.NoError(t, err)
					var old map[string]json.RawMessage
					require.NoError(t, json.Unmarshal(raw, &old))
					delete(old, "agent_workspace_ids")
					// A journal from before the placement map also had no saved result.
					delete(old, "completed_result")
					b2PutJSON(t, path, old)
				}
				ids := requirePlacementReadback(t, dest, id, fallback, bundled, legacy)
				if inverse == "undo" {
					got := dest.call(t, http.MethodPost, "/api/v1/packages/import/"+id+"/undo", "application/json", nil)
					require.Equal(t, http.StatusOK, got.Code, "person Undo: %s", got.Body)
					placementReadback(t, dest, id, gen.PackageImportStateStateUndone)
				} else {
					// Use a durable reverse intent as boot input, not a process crash simulation.
					dir := filepath.Dir(path)
					journal, err := omnpkg.ReadJournal(dir)
					require.NoError(t, err)
					journal.State, journal.UndoPolicy = omnpkg.JournalRollingBack, omnpkg.UndoAutomatic
					require.NoError(t, omnpkg.WriteJournal(dir, journal))
					require.NoError(t, dest.api.recoverImportsBeforeRoster(packageCtx(t)))
				}
				for _, agentID := range ids {
					require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(dest.api.homePath), agentID+".json"))
				}
				require.Empty(t, workspaceTeam(t, dest.api.homePath, fallback), "the selected workspace survives without the imported membership")
				require.NoDirExists(t, workspace.WorkspaceDir(dest.api.homePath, bundled), "the bundled workspace is undone too")
			})
		}
	}
}
