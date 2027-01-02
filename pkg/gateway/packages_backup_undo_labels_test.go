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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackupUndoCountsAndNamesEachLogicalItem(t *testing.T) {
	f := prepareBackupWorkspaceUndo(t)
	response := f.dest.call(t, http.MethodGet, "/api/v1/packages/imports", "", nil)
	require.Equal(t, http.StatusOK, response.Code)
	var list gen.PackageImportList
	require.NoError(t, json.Unmarshal(response.Body, &list))
	require.Len(t, list.Imports, 1, "only the synthetic import was made on this install")
	assert.Equal(t, f.stagingID, list.Imports[0].Id)
	assert.Equal(t, map[string]int{"agent": 2, "workspace": 2, "agent_memory": 4, "work_files": 2}, list.Imports[0].Counts,
		"Earlier imports counts items, not the three write phases of a workspace")

	// Keep one workspace and its memory, so both sides of the outcome have names.
	kept, removed := f.rooms[0], f.rooms[1]
	edit := append(fileBytes(t, kept.sharedNote), []byte("Person's corrected note.\n")...)
	require.NoError(t, os.WriteFile(kept.sharedNote, edit, 0o600))
	outcome := builtInUndo(t, f.dest, f.stagingID)
	assert.Equal(t, edit, fileBytes(t, kept.sharedNote))
	assert.Len(t, outcome.KeptItems, 3, "edited memory, its workspace and the agent on its team")
	assert.Len(t, outcome.RemovedItems, 7, "all seven other logical items were undone")
	total := 0
	for _, count := range list.Imports[0].Counts {
		total += count
	}
	assert.Equal(t, total, len(outcome.KeptItems)+len(outcome.RemovedItems), "dialog and outcome use the same units")

	seen := map[string]bool{}
	for _, row := range outcome.RemovedItems {
		assert.False(t, seen[row.Ref], "removed item must only be listed once: %s", row.Ref)
		seen[row.Ref] = true
		if row.Ref == "workspace:"+removed.source {
			assert.Equal(t, removed.source, row.Name, "use the workspace's actual name rather than its new internal ID")
			assert.Equal(t, "workspace", row.Kind)
			assert.Equal(t, "Workspaces", row.KindLabel)
		}
		if row.Ref == "agent_memory:agent:"+removed.sourceAgent {
			assert.Equal(t, "Memory of "+removed.sourceAgent, row.Name, "distinguish the removed memory by its owner")
			assert.Equal(t, "agent_memory", row.Kind)
		}
	}
	for _, row := range outcome.KeptItems {
		assert.False(t, seen[row.Ref], "kept item must not also be removed or listed twice: %s", row.Ref)
		seen[row.Ref] = true
		if row.Ref == "workspace:"+kept.source {
			assert.Equal(t, kept.source, row.Name, "name the kept workspace rather than its new internal ID")
			assert.Equal(t, "workspace", row.Kind)
		}
		if row.Ref == "agent_memory:workspace:"+kept.source {
			assert.Equal(t, "Memory of "+kept.source, row.Name, "distinguish the retained memory by its owner")
			assert.Equal(t, "agent_memory", row.Kind)
		}
	}
	for _, ref := range []string{"workspace:" + removed.source, "workspace:" + kept.source, "agent_memory:agent:" + removed.sourceAgent, "agent_memory:workspace:" + kept.source} {
		assert.Contains(t, seen, ref, "the tested item is present on the expected outcome list")
	}
}

func TestBackupUndoCountsTheReplacementOfAnExistingAgentOnce(t *testing.T) {
	s, ws := emptyExportMemoryDestination(t, exportMemoryServer{})
	const local = "local-writer"
	const old = "The person's original prompt.\n"
	soul := filepath.Join(s.seedAgent(t, local, "Writer", ""), "SOUL.md")
	require.NoError(t, os.WriteFile(soul, []byte(old), 0o600))
	archive := b8ExtendedBundle(t, []string{specSourceID}, []string{"Writer"},
		b8WorkspaceElement(t, "destination", "Empty destination", []string{}))
	p := builtInUpload(t, s, archive)
	preview := builtInReplan(t, s, p.StagingId, "replace")
	row := b8Row(t, preview.Items, "agent:"+specSourceID)
	require.Equal(t, gen.PackageItemRowActionReplace, row.Action)
	require.NotNil(t, row.TargetId)
	require.Equal(t, local, *row.TargetId, "fixture: Replace targets the already installed Writer")
	applied := builtInApply(t, s, preview, "replace", &ws)
	require.Empty(t, applied.Created, "this operation changed an agent, it did not create one")
	require.NotEqual(t, []byte(old), fileBytes(t, soul), "the existing prompt changed on disk")

	listed := s.call(t, http.MethodGet, "/api/v1/packages/imports", "", nil)
	require.Equal(t, http.StatusOK, listed.Code)
	var list gen.PackageImportList
	require.NoError(t, json.Unmarshal(listed.Body, &list))
	require.Len(t, list.Imports, 1)
	require.Equal(t, p.StagingId, list.Imports[0].Id)
	assert.Equal(t, map[string]int{"agent": 1, "workspace": 1}, list.Imports[0].Counts,
		"both items changed; neither the number of write phases nor the new-agent list is the count")

	outcome := builtInUndo(t, s, p.StagingId)
	require.Empty(t, outcome.KeptItems)
	type named struct{ ref, kind, name string }
	restored := make([]named, 0, len(outcome.RemovedItems))
	for _, got := range outcome.RemovedItems {
		assert.Equal(t, gen.PackageItemRowActionRestore, got.Action)
		restored = append(restored, named{got.Ref, got.Kind, got.Name})
	}
	assert.ElementsMatch(t, []named{{"agent:" + specSourceID, "agent", "Writer"}, {"workspace:destination", "workspace", "Empty destination"}}, restored)
	assert.Equal(t, []byte(old), fileBytes(t, soul), "Undo puts the original prompt back exactly")
}

func TestBackupUndoWithDamagedSavedResultStillUndoesAndNamesItemsByKind1094(t *testing.T) {
	for _, tc := range []struct {
		name          string
		withSkill     bool
		withConnector bool
		ref           string
		kindName      string
		internalID    string
	}{
		{name: "skill", withSkill: true, ref: "skill:" + undoRaceSkill, kindName: "Skill", internalID: undoRaceSkill},
		{name: "connector", withConnector: true, ref: "connector:" + omnpkg.ConnectorSourceID("undo-mcp"),
			kindName: "MCP server", internalID: omnpkg.ConnectorSourceID("undo-mcp")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, id := undoRaceWithKinds(t, tc.withSkill, tc.withConnector)
			dir := filepath.Dir(b2JournalPath(f.api.homePath, f.id))
			j, err := omnpkg.ReadJournal(dir)
			require.NoError(t, err)
			require.NotEmpty(t, j.CompletedResult, "setup: a committed import saved its result")
			j.CompletedResult = json.RawMessage("[]") // valid JSON of the wrong shape, so the result cannot be decoded
			require.NoError(t, omnpkg.WriteJournal(dir, j))

			answer := undoRaceAnswer(t, undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
			assert.Empty(t, answer.KeptItems, "an unreadable saved result keeps no item from being undone")
			require.NotNil(t, answer.Warnings, "the undo reports that the saved names could not be loaded")
			unavailable := 0
			for _, warning := range *answer.Warnings {
				if warning.Code == "result_unavailable" {
					unavailable++
				}
			}
			assert.Equal(t, 1, unavailable, "exactly one result_unavailable warning")

			rows := map[string]gen.PackageItemRow{}
			refs := make([]string, 0, len(answer.RemovedItems))
			for _, row := range answer.RemovedItems {
				refs = append(refs, row.Ref)
				rows[row.Ref] = row
				assert.NotEmpty(t, row.Name, "every removed row keeps a display name: %s", row.Ref)
				assert.NotEqual(t, id, row.Name, "no row shows the internal agent ID as its name: %s", row.Ref)
				assert.NotEqual(t, tc.internalID, row.Name, "no row shows the internal ID as its name: %s", row.Ref)
			}
			wantRefs := []string{"agent:" + specSourceID, tc.ref}
			assert.ElementsMatch(t, wantRefs, refs, "the whole import is still undone")
			require.Contains(t, rows, tc.ref, "the item whose name was only in the saved result is listed")
			assert.Equal(t, tc.kindName, rows[tc.ref].Name,
				"without the saved name the row shows its kind name, never an internal ID")
			assert.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json"),
				"the imported agent record is really removed")
			if tc.withSkill {
				assert.NoDirExists(t, filepath.Join(f.api.homePath, "skills", undoRaceSkill),
					"the imported skill folder is really removed")
			}
		})
	}
}
