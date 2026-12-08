package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// Lead 09:45Z / S-22i / D8-11 / B8R-22: the import's own file inverse must
// not make an untouched new owner look externally changed. Real upload, Apply,
// work-file receipts, person-Undo loop and workspace cascade, not a kind stub.
func TestB8Contain_NewWorkspaceWithImportedWorkFile(t *testing.T) {
	for _, laterTask := range []bool{false, true} {
		name := "untouched_owner_removed"
		if laterTask {
			name = "later_task_keeps_owner_and_file"
		}
		t.Run(name, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			bundle := b8ExtendedBundle(t, []string{specSourceID}, []string{"Imported Writer"},
				b8WorkspaceElement(t, "b8-ws", "Imported Studio", []string{specSourceID}),
				b8WorkElement("b8-ws", map[string][]byte{
					"imported.txt": []byte("imported work\n"), "kb/imported-note.md": []byte("imported knowledge note\n"),
				}),
				b8KnowledgeElement("b8-ws"))
			b8UploadBundle(t, f, bundle)
			applied := b8Apply(t, f, f.first, "new", nil, nil)
			require.Equal(t, http.StatusOK, applied.Code, "real New Apply before Undo; body=%s", applied.Body)
			result := decodeApplyResult(t, applied)
			owner := b8Row(t, result.Items, "workspace:b8-ws")
			require.Equal(t, gen.PackageItemRowActionAdd, owner.Action)
			require.NotNil(t, owner.NewId)
			id := *owner.NewId
			record := filepath.Join(f.api.homePath, "workspaces", id+".json")
			work := filepath.Join(workspace.WorkspaceDir(f.api.homePath, id), "work", "imported.txt")
			knowledge := filepath.Join(workspace.WorkspaceDir(f.api.homePath, id), "work", "kb", "imported-note.md")
			require.FileExists(t, record, "positive control: real created workspace")
			require.Equal(t, "imported work\n", string(fileBytes(t, work)), "positive control: file actually imported under that owner")
			require.Equal(t, "imported knowledge note\n", string(fileBytes(t, knowledge)), "CA149 Q4: actual knowledge addition, not only a marker")
			if laterTask {
				writeTaskFile(t, f.api.homePath, "b8-later-task", id, "inbox")
			}
			beforeRecord := fileBytes(t, record)
			got := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", "application/json", nil)
			require.Equal(t, http.StatusOK, got.Code, "one real whole-import Undo, no password; body=%s", got.Body)
			var undone gen.PackageImportUndoResult
			require.NoError(t, json.Unmarshal(got.Body, &undone))
			require.Equal(t, f.id, undone.StagingId)
			if laterTask {
				require.Equal(t, beforeRecord, fileBytes(t, record), "later task keeps its owner, not merely the task file")
				require.Equal(t, "imported work\n", string(fileBytes(t, work)), "containment keeps the owner's remaining import additions")
				require.Equal(t, "imported knowledge note\n", string(fileBytes(t, knowledge)), "containment includes knowledge additions")
				require.FileExists(t, filepath.Join(f.api.homePath, "tasks", "b8-later-task.json"))
				refs := make([]string, 0, len(undone.KeptItems))
				for _, kept := range undone.KeptItems {
					refs = append(refs, kept.Ref)
				}
				require.Contains(t, refs, "workspace:b8-ws", "owner listed kept, not silently left over")
				for _, row := range undone.RemovedItems {
					require.NotEqual(t, "workspace:b8-ws", row.Ref, "kept owner must not be reported removed")
				}
			} else {
				_, err := os.Stat(record)
				require.ErrorIs(t, err, os.ErrNotExist, "untouched new workspace must be removed after its imported work-file inverse")
				require.NoDirExists(t, workspace.WorkspaceDir(f.api.homePath, id), "real cascade completes, not just record deletion")
				require.Empty(t, undone.KeptItems, "own undo progress is not a later person edit")
				refs := make([]string, 0, len(undone.RemovedItems))
				for _, row := range undone.RemovedItems {
					refs = append(refs, row.Ref)
				}
				require.Contains(t, refs, "workspace:b8-ws", "successful owner inverse is represented")
			}
		})
	}
}

// Lead 09:45Z / B8T-32: a phase-10 folder appears AFTER approval. Durable
// person policy/approval is input to the real reverse loop; no plan is re-run.
func TestB8Contain_Phase10RecreatedAfterApproval(t *testing.T) {
	f := newB6DeleteFixture(t, 1)
	const id = "b8-recreated-after-approval"
	h := f.api.newPackageHost("alice", &omnpkg.RunContext{})
	approved, err := h.Workspaces().WorkspaceFootprint(packageCtx(t), id, nil)
	require.NoError(t, err)
	require.Empty(t, approved, "positive control: the approved target has no folder or data")
	path := filepath.Join(workspace.WorkspaceDir(f.api.homePath, id), "person.txt")
	b6Write(t, path, []byte("later person's file\n"))
	live, err := h.Workspaces().WorkspaceFootprint(packageCtx(t), id, nil)
	require.NoError(t, err)
	require.NotEmpty(t, live, "instrument: the real footprint sees the recreated folder")
	it := omnpkg.JournalItem{Ref: "workspace:recreated", Kind: "workspace", Target: id, Action: "add", Identity: id, State: omnpkg.ItemStateWritten, Phase: 10, Approved: approved}
	var saved []omnpkg.JournalItem
	loop := omnpkg.NewImportLoop(h, nil, nil, []omnpkg.JournalItem{it}, func(items []omnpkg.JournalItem) error { saved = items; return nil })
	loop.SetUndoMarks(omnpkg.UndoMarks{}, func(omnpkg.UndoMarks) error {
		t.Error("refused late folder must not mark a destructive call")
		return nil
	})
	require.Empty(t, loop.UndoPerson(packageCtx(t)), "late edit is a kept outcome, not a failed inverse")
	require.Equal(t, "later person's file\n", string(fileBytes(t, path)))
	require.Len(t, saved, 1)
	require.Equal(t, omnpkg.ItemStateKept, saved[0].State)
	require.Equal(t, "changed_during_undo", saved[0].KeptReason)
}

// D8-16 / lead 09:45Z: a real workspace Replace stranded in applying is not
// owned just because its bytes happen to match what the import intended.
func TestB8Contain_ApplyingWorkspaceReplaceKeptUnverified(t *testing.T) {
	f := newB6DeleteFixture(t, 1)
	h := f.api.newPackageHost("alice", &omnpkg.RunContext{UndoPolicy: "automatic"})
	before := b6TargetSnapshot(t, f)
	it := omnpkg.JournalItem{Ref: "workspace:source", Kind: "workspace", Target: f.id, Action: "replace", State: omnpkg.ItemStateApplying, Phase: 30, WrittenFingerprint: f.combinedRev}
	var saved []omnpkg.JournalItem
	// CA175 row 15: give the host the same durable checkpoint capability as
	// a real apply. No inverse or assertion is replaced to hide not_built.
	dir := filepath.Join(t.TempDir(), "journal")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	journal := omnpkg.JournalFile{Version: 2, StagingID: "b8-applying-workspace", State: omnpkg.JournalRollingBack, Mode: "replace", UndoPolicy: omnpkg.UndoAutomatic, Items: []omnpkg.JournalItem{it}}
	persist := func(items []omnpkg.JournalItem) error {
		saved = items
		journal.Items = items
		return omnpkg.WriteJournal(dir, journal)
	}
	require.NoError(t, persist([]omnpkg.JournalItem{it}))
	loop := omnpkg.NewImportLoop(h, nil, nil, []omnpkg.JournalItem{it}, persist)
	h.checkpoint = func() error { return persist(loop.Items()) }
	require.Empty(t, loop.Undo(packageCtx(t), func(int) bool { return true }))
	require.Equal(t, before, b6TargetSnapshot(t, f), "record, instructions, task, chat, binding and private stores untouched")
	require.Len(t, saved, 1)
	require.Equal(t, omnpkg.ItemStateKept, saved[0].State)
	require.Equal(t, "unverified_item", saved[0].KeptReason)
	require.Equal(t, []string{"unverified_item:workspace:source"}, omnpkg.RecoveryLeftovers(saved), "reported by name, never silently classified undone")
}
