package gateway

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackupReadbackReturnsTheCompleteImportResult(t *testing.T) {
	f := prepareBackupWorkspaceUndo(t)
	require.NotNil(t, f.result.Items)
	require.Len(t, *f.result.Items, 10, "two agents, two workspaces, four memory parts and two work-file parts")
	for _, r := range f.rooms {
		assert.Equal(t, r.source, b8Row(t, f.result.Items, "workspace:"+r.source).Name)
		for _, owner := range []string{"agent:" + r.sourceAgent, "workspace:" + r.source} {
			row := b8Row(t, f.result.Items, "agent_memory:"+owner)
			require.NotNil(t, row.Counts)
			assert.Equal(t, 1, (*row.Counts)["notes"], "fixture exports exactly one note from %s", owner)
		}
	}
	require.NotNil(t, f.result.UndoUntil)
	j := f.journal(t)
	require.NotNil(t, j.CommittedAt)
	assert.Equal(t, j.CommittedAt.Add(omnpkg.UndoWindow), *f.result.UndoUntil)

	journalPath := filepath.Join(f.dest.api.packageStagingBase(), f.stagingID, omnpkg.JournalName)
	journalBefore := fileBytes(t, journalPath)
	auditBefore := readPackageAuditEntries(t, f.dest.api.homePath)
	got := f.dest.call(t, http.MethodGet, "/api/v1/packages/import/"+f.stagingID, "", nil)
	assert.Equal(t, journalBefore, fileBytes(t, journalPath), "readback never rewrites the completed journal")
	assert.Equal(t, auditBefore, readPackageAuditEntries(t, f.dest.api.homePath), "readback starts neither an apply nor an undo")
	require.Equal(t, http.StatusOK, got.Code)
	var state gen.PackageImportState
	require.NoError(t, json.Unmarshal(got.Body, &state))
	assert.Equal(t, gen.PackageImportStateStateCommitted, state.State)
	assert.Equal(t, f.result.UndoUntil, state.UndoUntil, "the seven-day deadline comes from the same commit time")
	require.NotNil(t, state.Result)
	assert.Equal(t, f.result.Items, state.Result.Items, "readback retains the workspaces and individual note counts")
	assert.Equal(t, f.result, *state.Result, "reload reads the actual completed result rather than guessing from live agents")
}

func TestBackupReadbackDoesNotReplaceMalformedSavedResultWithASuccessfulSummary(t *testing.T) {
	f := prepareBackupWorkspaceUndo(t)
	j := f.journal(t)
	dir := filepath.Join(f.dest.api.packageStagingBase(), f.stagingID)
	j.CompletedResult = json.RawMessage(`null`)
	require.NoError(t, omnpkg.WriteJournal(dir, j))
	got := f.dest.call(t, http.MethodGet, "/api/v1/packages/import/"+f.stagingID, "", nil)
	assert.Equal(t, http.StatusInternalServerError, got.Code, "only an absent result can use the older summary path")
	var body gen.ErrorResponse
	require.NoError(t, json.Unmarshal(got.Body, &body))
	assert.Equal(t, "the import state could not be read", body.Error)
	assert.Equal(t, json.RawMessage(`null`), f.journal(t).CompletedResult, "the failed read does not write anything")
}
