package gateway

// J3 / CA169 confirmation through lead: a committing mixed journal with a
// missing kind fails retryably, keeps its agents and emits ONE real audit with
// item_count. The core RecoveryOps.Audit interface cannot carry this field;
// exercise the actual gateway adapter, not a test-invented audit map.

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func TestR13Gateway_CommittingMissingKindAuditRetainsImport(t *testing.T) {
	f := newB8GatewayFixture(t, false)
	upload := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import", "application/octet-stream", r13CommittedBundle(t))
	require.Equal(t, http.StatusCreated, upload.Code, "actual independent format3 upload; body=%s", upload.Body)
	var preview gen.PackageImportPreview
	require.NoError(t, json.Unmarshal(upload.Body, &preview))
	f.id = preview.StagingId
	applied := b8Apply(t, f, f.first, "new", nil, nil)
	require.Equal(t, http.StatusOK, applied.Code, "real mixed import before crash input; body=%s", applied.Body)
	dir := filepath.Dir(b2JournalPath(f.api.homePath, f.id))
	j, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err)
	require.Len(t, j.IDs(), 1)
	require.Len(t, j.Items, 1)
	id := j.IDs()[0]
	agentPath := filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json")
	skillPath := filepath.Join(f.api.homePath, "skills", r13CommitSkill, "SKILL.md")
	agentBefore, skillBefore := fileBytes(t, agentPath), fileBytes(t, skillPath)
	j.State = omnpkg.JournalCommitting
	j.Items[0].Kind, j.Items[0].Ref = "r13_gateway_missing_kind", "r13_gateway_missing_kind:notes"
	require.NoError(t, omnpkg.WriteJournal(dir, j), "durable crash INPUT, not a claim that this missing kind applied")
	var subjects []string
	var entries []map[string]any
	ops := &packageRecoveryOps{pass: 1, home: f.api.homePath, cfg: f.api.agentLoop.GetConfig(), hostDeps: runtimeDeps(f.api),
		auditWrite: func(agentID string, fields map[string]any) error {
			subjects = append(subjects, agentID)
			copyFields := make(map[string]any, len(fields))
			for key, value := range fields {
				copyFields[key] = value
			}
			entries = append(entries, copyFields)
			return nil
		}}
	defer ops.close()
	report := omnpkg.RecoverImports(packageCtx(t), filepath.Join(f.api.homePath, "backups", ".staging"), ops)
	require.Equal(t, []string{f.id}, report.Failed, "J3: missing inverse kind fails before any agent undo")
	require.Empty(t, report.Finished)
	require.Empty(t, report.RolledBack)
	require.Len(t, report.Errors, 1)
	require.EqualError(t, report.Errors[0], "omnpkg: recovery of staging "+f.id+": item r13_gateway_missing_kind:notes: kind \"r13_gateway_missing_kind\" is not registered in this build")
	saved, readErr := omnpkg.ReadJournal(dir)
	require.NoError(t, readErr)
	want := j
	want.State = omnpkg.JournalRollbackIncomplete
	require.Equal(t, want, saved)
	require.Equal(t, agentBefore, fileBytes(t, agentPath), "agent record not reversed")
	require.Equal(t, skillBefore, fileBytes(t, skillPath), "item bytes not reversed without the required kind")
	require.Equal(t, []string{id}, workspaceTeam(t, f.api.homePath, f.ws))
	require.Equal(t, []string{id}, subjects, "one audit for one failed import in this pass")
	require.Equal(t, []map[string]any{{"outcome": string(omnpkg.JournalRollbackIncomplete), "staging_id": f.id, "message": omnpkg.RecoveryFailedMessage, "item_count": 1}}, entries,
		"J3: actual adapter fields include item_count; do not manufacture it in the test callback")
}
