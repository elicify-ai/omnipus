package gateway

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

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
	var removed []string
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
}
