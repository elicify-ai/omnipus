package gateway

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/stretchr/testify/require"
)

// B3R-02 / DB3-5(i): real agent persistence stamps an outside-created skill
// after phase-10 Merge. That stamp must not make a merge-owned-nothing skill
// incomplete or eligible for deletion by person Undo.
func TestB8SkillRoutes_UnstampedMergeThenAgentGrantAndUndo(t *testing.T) {
	f := newB8GatewayFixture(t, false)
	root := filepath.Join(f.api.homePath, "skills", "b8-notes")
	oldMD := []byte("---\nname: b8-notes\ndescription: Keeps outside notes for a task.\n---\n# Outside notes\n")
	b6Write(t, filepath.Join(root, "SKILL.md"), oldMD)
	b6Write(t, filepath.Join(root, "old.md"), []byte("outside original note\n"))
	require.NoFileExists(t, filepath.Join(root, ".omnipus-identity"), "fixture: not installed or stamped by Omnipus")
	const base = "omnipus/skills/b8-notes/"
	incoming := b8BundleElement{Element: omnpkg.ManifestElement{Type: "skill", SourceID: "b8-notes", Name: "b8-notes"}, Files: map[string][]byte{
		base + "SKILL.md": []byte("---\nname: b8-notes\ndescription: Keeps incoming notes for a task.\n---\n# Incoming notes\n"),
		base + "new.md":   []byte("incoming note\n"),
	}}
	record := mainRecord(specSourceID, "Imported Writer", "Uses existing notes")
	record["skills"] = []string{"b8-notes"}
	b8UploadBundle(t, f, b8AgentRecordBundle(t, record, incoming))
	preview := b8Preview(t, b8Replan(t, f, f.first, "merge", nil))
	require.Equal(t, "merge", string(b8Row(t, preview.Items, "skill:b8-notes").Action))
	require.NoFileExists(t, filepath.Join(root, ".omnipus-identity"), "upload and replan mint no stamp")
	got := b8Apply(t, f, f.first, "merge", preview.PlanDigest, nil)
	require.Equal(t, http.StatusOK, got.Code, "actual phase-10 Merge then agent persistence; body=%s", got.Body)
	result := decodeApplyResult(t, got)
	require.Equal(t, "merge", string(result.Mode))
	require.Len(t, result.Created, 1)
	generation, err := skills.ReadGeneration(root)
	require.NoError(t, err)
	require.NotEmpty(t, generation, "instrument: BindGrants during new-agent persistence really stamped the original skill")
	created, err := agentstore.New(f.api.homePath).Get(result.Created[0].NewId)
	require.NoError(t, err)
	require.Equal(t, []string{"b8-notes"}, created.Skills)
	require.Equal(t, map[string]string{"b8-notes": generation}, created.SkillGrants)
	journal, err := omnpkg.ReadJournal(filepath.Dir(b2JournalPath(f.api.homePath, f.id)))
	require.NoError(t, err)
	var matching []omnpkg.JournalItem
	for _, item := range journal.Items {
		if item.Ref == "skill:b8-notes" {
			matching = append(matching, item)
		}
	}
	require.Len(t, matching, 1)
	require.Equal(t, "merge", matching[0].Action)
	require.Equal(t, omnpkg.ItemStateUnchanged, matching[0].State)
	require.Empty(t, matching[0].Identity, "Merge recorded the explicit empty pre-agent incarnation")
	require.Empty(t, matching[0].Before)
	undone := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", "application/json", nil)
	require.Equal(t, http.StatusOK, undone.Code, "whole-import Undo; body=%s", undone.Body)
	var answer gen.PackageImportUndoResult
	require.NoError(t, json.Unmarshal(undone.Body, &answer))
	require.Empty(t, answer.KeptItems, "a stamp created by this import is not an outside edit")
	require.Equal(t, oldMD, fileBytes(t, filepath.Join(root, "SKILL.md")))
	require.Equal(t, "outside original note\n", string(fileBytes(t, filepath.Join(root, "old.md"))))
	require.NoFileExists(t, filepath.Join(root, "new.md"))
	after, err := skills.ReadGeneration(root)
	require.NoError(t, err)
	require.Equal(t, generation, after, "Merge Undo owns no existing skill data or stamp")
	require.NoFileExists(t, filepath.Join(f.api.homePath, "entities", "agents", result.Created[0].NewId+".json"), "positive control: the imported agent really was removed")
}
