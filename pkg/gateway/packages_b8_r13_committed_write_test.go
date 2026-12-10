package gateway

// CA169 corrects CA168: the synced committing mark is the success boundary.
// A committing-write failure undoes the import; a committed-only failure after
// committing keeps it. Real routes, item writes, agent publication and startup.

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const r13CommitSkill = "r13-commit-notes"

// r13CommittedBundle is independently rendered format3 input (K3/BASE-01/02),
// never a production export used as its own expected output.
func r13CommittedBundle(t *testing.T) []byte {
	t.Helper()
	parts, doc := b2GatewayPartsFor(t, []string{specSourceID}, []string{"R13 imported worker"}, 3)
	path := "omnipus/skills/" + r13CommitSkill + "/SKILL.md"
	body := []byte("---\nname: " + r13CommitSkill + "\ndescription: Keeps short notes for the import durability row.\n---\n# Imported notes\n")
	elements, ok := doc["elements"].([]map[string]any)
	require.True(t, ok)
	for _, el := range elements {
		kind, kindOK := el["type"].(string)
		require.True(t, kindOK)
		sourceID, sourceIDOK := el["source_id"].(string)
		require.True(t, sourceIDOK)
		el["ref"] = kind + ":" + sourceID
		el["requires"] = []string{}
	}
	counts, ok := doc["counts"].(map[string]int)
	require.True(t, ok)
	files, ok := doc["files"].(map[string]any)
	require.True(t, ok)
	doc["elements"] = append(elements, map[string]any{
		"type": "skill", "schema": 1, "ref": "skill:" + r13CommitSkill,
		"source_id": r13CommitSkill, "name": r13CommitSkill, "requires": []string{},
		"files": []string{path}, "bytes": len(body),
	})
	counts["skill"] = 1
	files[path] = map[string]any{"sha256": sha256hex(body), "size": len(body)}
	parts = append(parts, tarPart{name: path, body: body})
	return b2GatewayRender(t, parts, doc)
}

func TestR13Gateway_CommittingBoundaryDurability(t *testing.T) {
	for _, faultAt := range []omnpkg.JournalState{"", omnpkg.JournalCommitting, omnpkg.JournalCommitted} {
		name := "healthy"
		if faultAt != "" {
			name = string(faultAt) + "_sync_failure"
		}
		t.Run(name, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			upload := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import", "application/octet-stream", r13CommittedBundle(t))
			require.Equal(t, http.StatusCreated, upload.Code, "fixture upload; body=%s", upload.Body)
			var preview gen.PackageImportPreview
			require.NoError(t, json.Unmarshal(upload.Body, &preview))
			f.id = preview.StagingId
			require.NotEmpty(t, f.id)
			dir := filepath.Dir(b2JournalPath(f.api.homePath, f.id))
			var seen omnpkg.JournalFile
			var states []omnpkg.JournalState
			fired := 0
			restore := fileutil.SetDirSyncFaultForTest(func(syncDir string) error {
				if syncDir != dir {
					return nil
				}
				j, err := omnpkg.ReadJournal(dir)
				if errors.Is(err, os.ErrNotExist) {
					return nil // unrelated private-dir sync, no journal exists yet
				}
				require.NoError(t, err)
				states = append(states, j.State)
				if j.State == omnpkg.JournalCommitting || j.State == omnpkg.JournalCommitted {
					seen = j
					require.Len(t, j.IDs(), 1)
					require.Len(t, j.Items, 1)
					require.Equal(t, "skill:"+r13CommitSkill, j.Items[0].Ref)
					require.Equal(t, omnpkg.ItemStatePublished, j.Items[0].State)
					require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), j.IDs()[0]+".json"), "agent really published before the boundary")
					require.FileExists(t, filepath.Join(f.api.homePath, "skills", r13CommitSkill, "SKILL.md"), "actual item write completed")
				}
				if faultAt != "" && j.State == faultAt && fired == 0 {
					fired++
					return errors.New("R13 " + string(faultAt) + " journal directory fsync failed")
				}
				return nil
			})
			t.Cleanup(restore)
			got := b8Apply(t, f, f.first, "new", nil, nil)
			require.Len(t, seen.IDs(), 1, "instrument reached actual publication and journal write")
			id := seen.IDs()[0]
			if faultAt != "" {
				require.Equal(t, 1, fired, "instrument must fail exactly the selected journal write")
			} else {
				require.Zero(t, fired)
			}
			if faultAt == omnpkg.JournalCommitting {
				assert.Equal(t, http.StatusInternalServerError, got.Code, "CA169/W8: failed committing sync is pre-commit; body=%s", got.Body)
				er := decodePackageErr(t, got.Body)
				assert.Equal(t, omnpkg.CodeImportRolledBack, packageErrCode(er), "one-time fault allows complete rollback")
			} else {
				assert.Equal(t, http.StatusOK, got.Code, "CA169: committed-only fault is after the committing boundary; body=%s", got.Body)
				committing, committed := -1, -1
				for i, state := range states {
					if state == omnpkg.JournalCommitting && committing < 0 {
						committing = i
					}
					if state == omnpkg.JournalCommitted && committed < 0 {
						committed = i
					}
				}
				assert.GreaterOrEqual(t, committing, 0, "W8: real committing sync must precede committed, not a warning-only legacy path")
				assert.Greater(t, committed, committing, "strict writer reached committed only after the non-faulted committing boundary")
			}
			var completedItems []omnpkg.JournalItem
			if faultAt != omnpkg.JournalCommitting {
				beforeRestart, readErr := omnpkg.ReadJournal(dir)
				require.NoError(t, readErr)
				completedItems = beforeRestart.Items // invariant boundary after normal baseline capture
			}
			// Non-fatal response/order assertions retain independent restart evidence.
			require.NoError(t, f.api.recoverImportsBeforeRoster(packageCtx(t)))
			f.api.recoverImportsBeforeListener(packageCtx(t))
			if faultAt == omnpkg.JournalCommitting {
				assert.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json"))
				assert.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".pending"))
				assert.NoDirExists(t, filepath.Join(f.api.homePath, "agents", id))
				assert.NotContains(t, workspaceTeam(t, f.api.homePath, f.ws), id)
				b2RequireNoEdges(t, f.api.homePath, f.ws, id)
				assert.NoDirExists(t, filepath.Join(f.api.homePath, "skills", r13CommitSkill), "restart leaves no item from failed import")
				_, err := os.Stat(filepath.Join(f.api.homePath, "skills", r13CommitSkill, "SKILL.md"))
				assert.ErrorIs(t, err, os.ErrNotExist)
			} else {
				agent, err := agentstore.New(f.api.homePath).Get(id)
				require.NoError(t, err, "successful import survives actual startup")
				assert.Equal(t, "R13 imported worker", agent.Name)
				assert.FileExists(t, filepath.Join(f.api.homePath, "agents", id, "SOUL.md"))
				assert.FileExists(t, filepath.Join(f.api.homePath, "skills", r13CommitSkill, "SKILL.md"))
				assert.Equal(t, []string{id}, workspaceTeam(t, f.api.homePath, f.ws))
				j, readErr := omnpkg.ReadJournal(dir)
				require.NoError(t, readErr)
				assert.Equal(t, omnpkg.JournalDone, j.State)
				assert.Equal(t, completedItems, j.Items, "restart never reverses or discards a successful item's final progress")
			}
		})
	}
}
