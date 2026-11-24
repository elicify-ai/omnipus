package gateway

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// b2SummaryPath is the end-of-chat summary file of agent id in workspace ws.
func b2SummaryPath(home, ws, id string) string {
	return filepath.Join(home, "workspaces", ws, ".omnipus", "carry-forward", id+".md")
}

// b2DelegationRows lists the elements of a workspace's delegation record as the
// compact JSON each was stored with, in stored order. An absent record is a
// complete, empty graph.
func b2DelegationRows(t *testing.T, home, ws string) []string {
	t.Helper()
	path, err := workspace.DelegationStorePath(home, ws)
	require.NoError(t, err)
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return []string{}
	}
	require.NoError(t, err)
	var doc struct {
		Delegation []json.RawMessage `json:"delegation"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	rows := make([]string, 0, len(doc.Delegation))
	for _, row := range doc.Delegation {
		var compact bytes.Buffer
		require.NoError(t, json.Compact(&compact, row))
		rows = append(rows, compact.String())
	}
	return rows
}

// b2RowsWithout keeps the delegation elements that do not name agent id. A new
// agent ID is a UUID, so a row names it exactly when its text contains it.
func b2RowsWithout(rows []string, id string) []string {
	kept := []string{}
	for _, row := range rows {
		if !strings.Contains(row, id) {
			kept = append(kept, row)
		}
	}
	return kept
}

// b2RowsNaming keeps the delegation elements that name agent id (the counterpart
// of b2RowsWithout).
func b2RowsNaming(rows []string, id string) []string {
	named := []string{}
	for _, row := range rows {
		if strings.Contains(row, id) {
			named = append(named, row)
		}
	}
	return named
}

// b2RequireSelfRow asserts, through the typed loader, that workspace ws's
// delegation record holds agent id's own self-row (id -> id) exactly once.
func b2RequireSelfRow(t *testing.T, home, ws, id string) {
	t.Helper()
	edges, ok := workspace.LoadDelegation(home, ws)
	require.True(t, ok, "fixture: the delegation record of %s is readable", ws)
	own := 0
	for _, e := range edges {
		if e.FromAgent == id && e.ToAgent == id {
			own++
		}
	}
	require.Equal(t, 1, own, "fixture: the join seeded agent %s's own self-row in %s exactly once (spec apply step 5)", id, ws)
}

// b2PauseGraph asserts the delegation record of the import workspace at the
// pause every removal fixture uses: inside agent 2's publication, in the join
// helper's lock hold (spec apply step 5, "join, self-row within live settings,
// sync, rename ... in one LockID(ws) hold"). Agent 1 is published; agent 2 has
// already joined and has its own self-row; each of the two is named by exactly
// that one row. It returns agent 2's ID and the record's rows as stored.
// CHECK F2: a fixture that counts only the rows naming agent 1 misses agent 2's.
func b2PauseGraph(t *testing.T, r *b2UndoRun, agent1 string) (agent2 string, rows []string) {
	t.Helper()
	agent2 = r.current()
	require.NotEqual(t, agent1, agent2, "fixture: the pause is inside the second agent's publication")
	b2RequireSelfRow(t, r.api.homePath, r.ws, agent1)
	b2RequireSelfRow(t, r.api.homePath, r.ws, agent2)
	rows = b2DelegationRows(t, r.api.homePath, r.ws)
	require.Len(t, b2RowsNaming(rows, agent1), 1, "fixture: before any edit one row names agent 1 (its self-row): %v", rows)
	require.Len(t, b2RowsNaming(rows, agent2), 1, "fixture: before any edit one row names agent 2 (its self-row): %v", rows)
	return agent2, rows
}

// b2TreeImage hashes every file under root.
func b2TreeImage(t *testing.T, root string) map[string]string {
	t.Helper()
	image := map[string]string{}
	require.NoError(t, filepath.WalkDir(root, func(path string, e fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if e.IsDir() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		image[path] = sha256hex(raw)
		return nil
	}))
	return image
}

// b2PlantBroken writes a file that is not valid JSON and returns its bytes.
func b2PlantBroken(t *testing.T, path string) string {
	t.Helper()
	body := "{ this is not valid JSON"
	b2ForeignFile(t, path, body)
	return body
}

// b2UsedRun applies a bundle of count agents whose publication of agent 2
// fails once agent 1 is published. prepare runs before the apply (it creates a
// second workspace); setup runs at the pause, with agent 1's new ID, and may
// use only lock-free direct writes. The run's audit entries are returned.
func b2UsedRun(t *testing.T, count int, prepare func(*testing.T, *b2UndoRun), setup func(*testing.T, *b2UndoRun, string)) (*b2UndoRun, *[]b2AuditEntry) {
	t.Helper()
	var audit *[]b2AuditEntry
	r := b2RunUndo(t, b2UndoOpts{count: count, failAt: 2,
		prepare: func(t *testing.T, r *b2UndoRun) {
			audit = b2RecordAudit(t)
			if prepare != nil {
				prepare(t, r)
			}
		},
		hook: func(t *testing.T, r *b2UndoRun, published []string) {
			require.Len(t, published, 1, "the pause is after agent 1's publication")
			setup(t, r, published[0])
		}})
	return r, audit
}

// b2RemovedWorkAny returns the removed_with_work row of agent id whatever its
// reason.
func b2RemovedWorkAny(t *testing.T, undo map[string]any, id string) map[string]any {
	t.Helper()
	rows, _ := undo["removed_with_work"].([]any)
	for _, raw := range rows {
		row := raw.(map[string]any)
		if row["new_id"] == id {
			return row
		}
	}
	require.Failf(t, "agent missing from removed_with_work", "agent %s not in %v", id, rows)
	return nil
}

// b2RequireRemovedWithWork checks what every removal-with-work run shares:
// 500 import_rolled_back, the record undone with agent 1 removed and the rest
// not_added, agent 1's record and prompt gone, its team entries gone, a
// removed_with_work row with the reason, and an audit entry carrying the
// removed_with_work field that names the agent and the reason. More than one
// reason accepted means the spec leaves the reason open for that fixture.
func b2RequireRemovedWithWork(t *testing.T, r *b2UndoRun, audit *[]b2AuditEntry, whys ...string) (string, map[string]any) {
	t.Helper()
	er := requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rolled_back")
	require.Equal(t, b2ApplyID, packageDetail(er, "import_id"), "details.import_id")
	doc := r.doc(t)
	require.Equal(t, "undone", doc["state"])
	got := b2Outcomes(t, doc)
	require.NotEmpty(t, got, "the record lists its items")
	want := []string{"removed"}
	for i := 1; i < len(got); i++ {
		want = append(want, "not_added")
	}
	require.Equal(t, want, got)
	id := r.ids(t)[0]
	var row map[string]any
	if len(whys) == 1 {
		row = b2RemovedWork(t, r.undo(t), id, whys[0])
	} else {
		row = b2RemovedWorkAny(t, r.undo(t), id)
		require.Contains(t, whys, row["why"], "the reason of the removal")
	}
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(r.api.homePath), id+".json"))
	require.NoFileExists(t, filepath.Join(r.api.homePath, "agents", id, "SOUL.md"))
	b2RequireOnNoTeam(t, r.api.homePath, id)
	b2RequireWorkAudit(t, audit, id, row)
	return id, row
}
