package gateway

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackupWorkspaceUndoDoesNotReportMixedPhaseWorkspaceRemoved(t *testing.T) {
	f := prepareBackupWorkspaceUndo(t)
	r := f.rooms[0]
	lateFile := filepath.Join(workspace.WorkspaceDir(f.dest.api.homePath, r.workspaceID), "person-edit.txt")
	const late = "Person's file created while Undo was running.\n"
	var writeErr error
	called := false
	t.Cleanup(omnpkg.SetMemoryUndoStepForTest(func(moment, rel string) {
		if !called && moment == omnpkg.MemoryUndoMovedAside && strings.HasSuffix(rel, exportMemorySharedFact.id+".md") {
			called = true
			writeErr = os.WriteFile(lateFile, []byte(late), 0o600)
		}
	}))
	u := builtInUndo(t, f.dest, f.stagingID)
	require.True(t, called, "fixture: person edit arrived after the decide pass during an actual note removal")
	require.NoError(t, writeErr)
	require.Equal(t, late, string(fileBytes(t, lateFile)))
	ref := "workspace:" + r.source
	var phases = map[int]string{}
	for _, it := range f.journal(t).Items {
		if it.Ref == ref {
			phases[it.Phase] = it.State
		}
	}
	require.Equal(t, map[int]string{10: omnpkg.ItemStateKept, 30: omnpkg.ItemStateKept, 60: omnpkg.ItemStateUndone}, phases,
		"fixture: the workspace has both settled and kept phases")
	removed := make([]string, 0, len(u.RemovedItems))
	for _, row := range u.RemovedItems {
		removed = append(removed, row.Ref)
	}
	assert.NotContains(t, removed, ref, "no mixed-phase workspace can be reported as removed")
	assert.Contains(t, backupUndoKeptRefs(u), ref, "mixed-phase workspace is reported as kept")
	audits := readPackageAuditEntries(t, f.dest.api.homePath)
	require.NotEmpty(t, audits)
	details := audits[len(audits)-1].Details
	require.Equal(t, "undo", details["request"])
	removedAudit, ok := details["removed"].(string)
	require.True(t, ok, "fixture: audit has refs for the other removed items")
	assert.NotContains(t, strings.Split(removedAudit, ","), ref, "audit must not record a mixed-phase workspace as removed")
	assert.Equal(t, strconv.Itoa(len(u.RemovedItems)), details["removed_count"])
	assert.Equal(t, strconv.Itoa(len(u.KeptItems)), details["kept_count"])
	assertBackupUndoLateWriteOutcome(t, f, u)
}

func assertBackupUndoLateWriteOutcome(t *testing.T, f backupUndoFixture, result gen.PackageImportUndoResult) {
	t.Helper()
	kept, untouched := f.rooms[0], f.rooms[1]
	// Both late writes happen after approval, outside the imported notes and
	// work files. They keep exactly the one workspace and its team agent.
	workspaceRef, agentRef := "workspace:"+kept.source, "agent:"+kept.sourceAgent
	type label struct{ ref, kind, name string }
	wantKept := []label{{workspaceRef, "workspace", kept.source}, {agentRef, "agent", kept.sourceAgent}}
	wantRemoved := make([]label, 0, 8)
	wantRemoved = append(wantRemoved,
		label{"workspace:" + untouched.source, "workspace", untouched.source},
		label{"agent:" + untouched.sourceAgent, "agent", untouched.sourceAgent})
	for _, r := range f.rooms {
		wantRemoved = append(wantRemoved,
			label{"agent_memory:agent:" + r.sourceAgent, "agent_memory", "Memory of " + r.sourceAgent},
			label{"agent_memory:workspace:" + r.source, "agent_memory", "Memory of " + r.source},
			label{"work_files:" + r.source + "/work", "work_files", "Work files of " + r.source})
	}
	keptRows := make([]label, 0, len(result.KeptItems))
	for _, row := range result.KeptItems {
		keptRows = append(keptRows, label{row.Ref, row.Kind, row.Name})
		switch row.Ref {
		case workspaceRef:
			assert.Equal(t, "changed_during_undo", string(row.Reason))
			assert.Nil(t, row.Holds)
		case agentRef:
			assert.Equal(t, "holds_changed_item", string(row.Reason))
			if assert.NotNil(t, row.Holds) {
				assert.Equal(t, workspaceRef, *row.Holds)
			}
		}
	}
	removedRows := make([]label, 0, len(result.RemovedItems))
	for _, row := range result.RemovedItems {
		assert.Equal(t, gen.PackageItemRowActionRemoved, row.Action)
		removedRows = append(removedRows, label{row.Ref, row.Kind, row.Name})
	}
	assert.Equal(t, f.stagingID, result.StagingId)
	assert.Len(t, result.KeptItems, 2)
	assert.Len(t, result.RemovedItems, 8)
	assert.ElementsMatch(t, wantKept, keptRows)
	assert.ElementsMatch(t, wantRemoved, removedRows)
	audits := readPackageAuditEntries(t, f.dest.api.homePath)
	require.NotEmpty(t, audits)
	details := audits[len(audits)-1].Details
	assert.Equal(t, "undo", details["request"])
	assert.Equal(t, "partly_undone", details["outcome"])
	assert.Equal(t, f.stagingID, details["staging_id"])
	assert.Equal(t, "8", details["removed_count"])
	assert.Equal(t, "2", details["kept_count"])
	gotRemoved, ok := details["removed"].(string)
	require.True(t, ok)
	gotKept, ok := details["kept"].(string)
	require.True(t, ok)
	refs := make([]string, 0, len(wantRemoved))
	for _, row := range wantRemoved {
		refs = append(refs, row.ref)
	}
	assert.ElementsMatch(t, refs, strings.Split(gotRemoved, ","))
	assert.ElementsMatch(t, []string{workspaceRef + "=changed_during_undo", agentRef + "=holds_changed_item"}, strings.Split(gotKept, ","))
}
