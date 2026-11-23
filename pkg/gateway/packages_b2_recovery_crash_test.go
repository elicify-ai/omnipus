package gateway

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// B2-S-100: a stop at each D4 point 1-7 is undone at the next start, before the
// roster loads; every import-owned artifact is gone and one package_recovery
// audit entry is written.
func TestPackagesB2RecoveryBeforeCommit(t *testing.T) {
	for point := 1; point <= 7; point++ {
		t.Run(fmt.Sprintf("D4_%d", point), func(t *testing.T) {
			pendings, published := 0, 0
			if point >= 2 {
				pendings = 1
			}
			if point >= 4 {
				pendings = 3
			}
			if point >= 6 {
				published = 1
			}
			if point == 7 {
				published = 2
			}
			f := b2RecoverySeed(t, 3, pendings, published)
			audit := b2RecordAudit(t)
			if point == 2 {
				delete(f.items[0], "revision") // pending 1 exists, its T2 note does not
			}
			if point == 5 {
				addTeamMember(t, f.api.homePath, f.ws, f.itemID(0)) // joined, not renamed
			}
			if point == 6 {
				delete(f.items[0], "published") // renamed, T3 note not written
			}
			if point == 7 {
				addTeamMember(t, f.api.homePath, f.ws, f.itemID(2)) // agent 3 joined, not renamed
			}
			f.write(t)
			f.boot(t)
			for i := range f.items {
				b2RequireGone(t, f, i)
			}
			got := f.read(t)
			require.Equal(t, "undone", got["state"])
			undo, ok := b2Wire(t, f.api, f.id)["undo"].(map[string]any)
			require.True(t, ok, "the lookup carries the undo")
			require.Equal(t, "gateway_stopped", undo["reason_code"])
			want := []string{"not_added", "not_added", "not_added"}
			for i := 0; i < published; i++ {
				want[i] = "removed"
			}
			require.Equal(t, want, b2Outcomes(t, got))
			require.Len(t, b2AuditKinds(*audit, "recovery"), 1, "one package_recovery entry for the recovered import")
		})
	}
}

// B2-S-101: a stop at D4 points 8-10 is finished forward.
func TestPackagesB2RecoveryAtCommit(t *testing.T) {
	for _, point := range []int{8, 9, 10} {
		t.Run(fmt.Sprintf("D4_%d", point), func(t *testing.T) {
			f := b2RecoverySeed(t, 3, 3, 3)
			if point == 8 {
				delete(f.items[2], "published") // last rename done, before T3 and T4
				f.write(t)
			} else {
				f.commit(t)
			}
			before := b2SurvivorImage(t, f, 0, 1, 2)
			f.boot(t)
			require.Equal(t, before, b2SurvivorImage(t, f, 0, 1, 2), "all three agents stay, nothing is rewritten")
			got := f.read(t)
			require.Equal(t, "done", got["state"])
			require.Equal(t, []string{"added", "added", "added"}, b2Outcomes(t, got))
			result, ok := got["result"].(map[string]any)
			require.True(t, ok, "a recovered record carries its result")
			require.Equal(t, true, result["recovered"])
			require.Equal(t, "pending", result["activation"])
			require.Len(t, result["created"], 3)
			codes := []string{}
			for _, raw := range result["warnings"].([]any) {
				codes = append(codes, raw.(map[string]any)["code"].(string))
			}
			require.Contains(t, codes, "import_recovered")
		})
	}
}

// B2-S-101a (C6): one agent, the crash points S1-S3.
func TestPackagesB2SingleAgentC6(t *testing.T) {
	for _, point := range []string{"S1_join", "S2_self_row", "S3_rename_before_note"} {
		t.Run(point, func(t *testing.T) {
			published := 0
			if point == "S3_rename_before_note" {
				published = 1
			}
			f := b2RecoverySeed(t, 1, 1, published)
			if published == 0 {
				addTeamMember(t, f.api.homePath, f.ws, f.itemID(0)) // the join happened
			}
			if point == "S2_self_row" {
				f.edges = append(f.edges, f.items[0]["seeded_self_row"].(workspace.DelegationEdge))
				f.saveEdges(t)
			}
			delete(f.items[0], "published")
			f.write(t)
			f.boot(t)
			if published == 1 {
				require.Equal(t, "done", f.read(t)["state"], "the last rename is the single-agent commit, T4 is not needed")
				require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), f.itemID(0)+".json"))
				require.Contains(t, workspaceTeam(t, f.api.homePath, f.ws), f.itemID(0))
			} else {
				b2RequireGone(t, f, 0)
				require.Equal(t, "undone", f.read(t)["state"])
				require.Equal(t, []string{"not_added"}, b2Outcomes(t, f.read(t)))
			}
		})
	}
}

// B2-S-102: Forward writes no team or delegation data and no T6, even when the
// delegation record of the workspace is incomplete.
func TestPackagesB2ForwardPreservesForeignGraph(t *testing.T) {
	f := b2RecoverySeed(t, 3, 3, 3)
	f.commit(t)
	path, err := workspace.DelegationStorePath(f.api.homePath, f.ws)
	require.NoError(t, err)
	incomplete := `{"workspace_id":"` + f.ws + `","delegation":[` +
		`{"from_agent":"x","to_agent":"y","modes":["direct"],"depth":5,"future_permission":"preserve"},` +
		`{"from_agent":"p","to_agent":"q","modes":["direct"],"depth":2},` +
		`{"from_agent":"p","to_agent":"q","modes":["task"],"depth":3}]}`
	require.NoError(t, os.WriteFile(path, []byte(incomplete), 0o600))
	wsPath := filepath.Join(f.api.homePath, "workspaces", f.ws+".json")
	beforeDelegation, beforeWorkspace := fileBytes(t, path), fileBytes(t, wsPath)
	writes := 0
	packageT5.SaveDelegation = func(string, string, []workspace.DelegationEdge) error {
		writes++
		return fmt.Errorf("Forward must not write delegation data")
	}
	packageT5.WriteWorkspace = func(string, string, workspace.Workspace) error {
		writes++
		return fmt.Errorf("Forward must not write workspace data")
	}
	f.boot(t)
	require.Zero(t, writes, "no write counted by the seams")
	require.Equal(t, beforeDelegation, fileBytes(t, path))
	require.Equal(t, beforeWorkspace, fileBytes(t, wsPath))
	got := f.read(t)
	require.Equal(t, "done", got["state"])
	require.Equal(t, []string{"added", "added", "added"}, b2Outcomes(t, got))
	require.Nil(t, got["undo"], "no T6 and no undo for a committed record")
}

// b2UndoingFixture is the record a crashed undo of B2-S-060 leaves: five items,
// agents 1-2 published, agent 2 possibly already withdrawn or discarded.
func b2UndoingFixture(t *testing.T, point string) *b2RecoveryFixture {
	t.Helper()
	f := b2RecoverySeed(t, 5, 5, 2)
	f.doc["state"] = "undoing"
	f.doc["undo"] = map[string]any{"reason_code": "step_failed", "reason_message": "B2 Worker 3 could not be added."}
	if point != "D4_12_undoing" {
		for _, i := range []int{2, 3, 4} {
			b2Erase(t, f, i, "") // the reverse-order undo already discarded pendings 5, 4 and 3
		}
		id := f.itemID(1)
		records := agentstore.RecordsDir(f.api.homePath)
		require.NoError(t, os.Rename(filepath.Join(records, id+".json"), filepath.Join(records, id+".pending")))
		if point == "D4_11b_discarded" {
			require.NoError(t, os.Remove(filepath.Join(records, id+".pending")))
			for _, name := range []string{"SOUL.md", "AGENT.md"} {
				require.NoError(t, os.Remove(filepath.Join(f.api.homePath, "agents", id, name)))
			}
			require.NoError(t, os.Remove(filepath.Join(f.api.homePath, "agents", id)))
		}
	}
	f.write(t)
	return f
}

// B2-S-103: a stop during the undo is continued and ends undone, with outcomes
// that never claim an external deletion for the import own withdraw.
func TestPackagesB2RecoveryDuringUndo(t *testing.T) {
	for _, point := range []string{"D4_11_withdrawn", "D4_11b_discarded", "D4_12_undoing"} {
		t.Run(point, func(t *testing.T) {
			f := b2UndoingFixture(t, point)
			f.boot(t)
			for i := range f.items {
				b2RequireGone(t, f, i)
			}
			want := []string{"removed", "gone", "not_added", "not_added", "not_added"}
			if point == "D4_12_undoing" {
				want[1] = "removed"
			}
			require.Equal(t, "undone", f.read(t)["state"])
			require.Equal(t, want, b2Outcomes(t, f.read(t)), "agent 2 is gone or removed, never deleted_elsewhere")
		})
	}
}

// B2-S-103b: the record and disk of B2-S-066 (agent 1 folder left behind, no
// pending record) finish at restart; the record never ends undone while the
// folder exists.
func TestPackagesB2RecoveryPartialDiscard(t *testing.T) {
	f := b2RecoverySeed(t, 2, 2, 2)
	b2Erase(t, f, 1, "")
	b2Erase(t, f, 0, "folder")
	folder := filepath.Join(f.api.homePath, "agents", f.itemID(0))
	require.DirExists(t, folder, "fixture: only the emptied folder of agent 1 remains")
	f.doc["state"] = "needs_attention"
	f.doc["undo"] = map[string]any{"reason_code": "step_failed", "reason_message": "B2 Worker 2 could not be added.",
		"remaining": []any{map[string]any{"new_id": f.itemID(0), "name": f.items[0]["final_name"], "what": "agent_folder"}}}
	f.items[0]["outcome"], f.items[1]["outcome"] = "still_present", "removed"
	f.write(t)
	f.boot(t)
	require.NoDirExists(t, folder)
	got := f.read(t)
	require.Equal(t, "undone", got["state"])
	outcomes := b2Outcomes(t, got)
	require.Equal(t, "removed", outcomes[1], "the settled outcome of agent 2 is kept")
	// B2-S-066 does not say whether the retried item reads removed or gone
	// (DB2-30 allows either); the test pins only that it is a settled outcome.
	require.Contains(t, []string{"removed", "gone"}, outcomes[0])
	undo, ok := b2Wire(t, f.api, f.id)["undo"].(map[string]any)
	require.True(t, ok, "the lookup carries the undo")
	require.Empty(t, undo["remaining"], "nothing remains once the folder is removed")
}
