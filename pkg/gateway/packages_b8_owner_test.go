package gateway

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// B8T-11 / D8-9 / W-04,05. Replace collision overwrites follow founder
// Q3 B and CA134 (the superseding file rule), NOT stale B8R-09. Merge keeps
// local collisions. Both modes undo their own additions without cleaning the
// existing owner or its unrelated work. Full registered HTTP loop/stores.
func TestB8Owner_ExistingWorkspaceFilesAndKnowledge(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			work := filepath.Join(workspace.WorkspaceDir(f.api.homePath, f.ws), "work")
			for rel, body := range map[string]string{
				"clash.txt": "local work\n", "retained.txt": "unrelated local work\n",
				"kb/clash.md": "local knowledge\n", "kb/retained.md": "unrelated local knowledge\n",
				"kb/.obsidian/settings.json": "local marker settings\n",
			} {
				b6Write(t, filepath.Join(work, filepath.FromSlash(rel)), []byte(body))
			}
			knowledge := b8KnowledgeElement("b8-owner")
			// CA179 / D6-3: when work_files travels, it alone carries the notes.
			bundle := b8ExtendedBundle(t, []string{specSourceID}, []string{"Imported Writer"},
				b8WorkspaceElement(t, "b8-owner", "B8 destination", []string{specSourceID}),
				b8WorkElement("b8-owner", map[string][]byte{
					"clash.txt": []byte("incoming work\n"), "new.txt": []byte("added work\n"),
					"kb/clash.md": []byte("incoming knowledge\n"), "kb/imported-note.md": []byte("imported knowledge note\n"),
				}), knowledge)
			b8UploadBundle(t, f, bundle)
			p := b8Preview(t, b8Replan(t, f, f.first, mode, nil))
			owner := b8Row(t, p.Items, "workspace:b8-owner")
			require.Equal(t, mode, string(owner.Action))
			require.NotNil(t, owner.TargetId)
			require.Equal(t, f.ws, *owner.TargetId)
			for _, ref := range []string{"work_files:b8-owner/work", "knowledge:b8-owner/kb"} {
				require.Equal(t, mode, string(b8Row(t, p.Items, ref).Action), "CA151 Q2 / CA157(b): owned action follows its existing owner's selected mode, never a separate pick")
			}
			applied := b8Apply(t, f, f.first, mode, p.PlanDigest, nil)
			require.Equal(t, http.StatusOK, applied.Code, "real mixed Apply; body=%s", applied.Body)
			result := decodeApplyResult(t, applied)
			filesRow := b8Row(t, result.Items, "work_files:b8-owner/work")
			if mode == "replace" {
				require.NotNil(t, filesRow.Overwrites)
				require.Equal(t, []string{"clash.txt", "kb/clash.md"}, *filesRow.Overwrites, "D6-3: both actual overwritten paths belong to work_files")
				require.NotNil(t, filesRow.OverwriteCount)
				require.Equal(t, 2, *filesRow.OverwriteCount)
			} else {
				require.Nil(t, filesRow.Overwrites)
				require.Nil(t, filesRow.OverwriteCount)
			}
			knowledgeRow := b8Row(t, result.Items, "knowledge:b8-owner/kb")
			require.Nil(t, knowledgeRow.Overwrites, "D6-3: the descriptor never overwrites a note")
			require.Nil(t, knowledgeRow.OverwriteCount)
			for _, tc := range []struct{ path, local, incoming string }{
				{"clash.txt", "local work\n", "incoming work\n"},
				{"kb/clash.md", "local knowledge\n", "incoming knowledge\n"},
			} {
				want := tc.local
				if mode == "replace" {
					want = tc.incoming
				}
				require.Equal(t, want, string(fileBytes(t, filepath.Join(work, tc.path))))
			}
			require.Equal(t, "added work\n", string(fileBytes(t, filepath.Join(work, "new.txt"))))
			require.Equal(t, "imported knowledge note\n", string(fileBytes(t, filepath.Join(work, "kb", "imported-note.md"))))
			undone := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", "application/json", nil)
			require.Equal(t, http.StatusOK, undone.Code, "real whole-import person Undo; body=%s", undone.Body)
			var answer gen.PackageImportUndoResult
			require.NoError(t, json.Unmarshal(undone.Body, &answer))
			require.Empty(t, answer.KeptItems, "untouched existing owner follows its inverse without false containment")
			for rel, body := range map[string]string{"clash.txt": "local work\n", "retained.txt": "unrelated local work\n", "kb/clash.md": "local knowledge\n", "kb/retained.md": "unrelated local knowledge\n", "kb/.obsidian/settings.json": "local marker settings\n"} {
				require.Equal(t, body, string(fileBytes(t, filepath.Join(work, filepath.FromSlash(rel)))), "original owner data survives at %s", rel)
			}
			require.NoFileExists(t, filepath.Join(work, "new.txt"))
			require.NoFileExists(t, filepath.Join(work, "kb", "imported-note.md"))
			require.FileExists(t, filepath.Join(f.api.homePath, "workspaces", f.ws+".json"), "existing owner never cascade-removed")
		})
	}
}
