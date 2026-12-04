package gateway

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

func b2MapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	return keys
}

// B2-S-104: an operation record that is not valid JSON is listed as unreadable
// with only import_id, state and updated_at; start-up changes nothing.
func TestPackagesB2UnreadableRecord(t *testing.T) {
	f := b2RecoverySeed(t, 1, 0, 0)
	path := b2OperationPath(f.api.homePath, f.id)
	require.NoError(t, os.WriteFile(path, []byte("{"), 0o600))
	before := b2StoreImage(t, f.api.homePath)
	f.boot(t)
	require.Equal(t, before, b2StoreImage(t, f.api.homePath), "unreadable owns an unknown set; no store or record is touched")
	got := b2Request(t, f.api, http.MethodGet, "/api/v1/packages/imports", "")
	require.Equal(t, http.StatusOK, got.Code, "B2-S-104: list route; body=%s", got.Body)
	list := b2JSON(t, got.Body)
	rows, ok := list["unresolved"].([]any)
	require.True(t, ok, "the list carries unresolved")
	require.Len(t, rows, 1)
	record := rows[0].(map[string]any)
	require.Equal(t, "unreadable", record["state"])
	require.Equal(t, f.id, record["import_id"])
	require.NotEmpty(t, record["updated_at"])
	require.ElementsMatch(t, []string{"import_id", "state", "updated_at"}, b2MapKeys(record))
	require.Empty(t, list["recent"], "an unreadable record is never a recent import")
}

// B2-S-127: an unreadable operation record means the ownership set is
// incomplete, so the orphan sweep is skipped; with it gone the next start
// discards the true orphan.
func TestPackagesB2UnreadableProtectsOrphanPending(t *testing.T) {
	f := b2RecoverySeed(t, 1, 0, 0)
	require.NoError(t, os.WriteFile(b2OperationPath(f.api.homePath, f.id), []byte("{"), 0o600))
	id := "44444444-4444-4444-8444-444444444444"
	writePendingOnly(t, f.api.homePath, id)
	path := filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".pending")
	before := fileBytes(t, path)
	f.boot(t)
	require.FileExists(t, path, "the orphan sweep is skipped entirely for this start: an unreadable record leaves the ownership set incomplete")
	require.Equal(t, before, fileBytes(t, path), "the pending record is untouched")
	require.NoError(t, os.RemoveAll(filepath.Dir(b2OperationPath(f.api.homePath, f.id))))
	f.boot(t)
	require.NoFileExists(t, path, "with the ownership set complete, the true orphan is discarded")
}

// B2-S-105: a pre-B2 staging journal is still finished forward, and the orphan
// sweep keeps every pending record named by an operation record, whatever its
// state.
func TestPackagesB2LegacyJournalAndOwnedPending(t *testing.T) {
	f := b2RecoverySeed(t, 1, 1, 0)
	f.doc["state"] = "done"
	f.doc["retain_until"] = time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339Nano)
	f.write(t)
	id := "55555555-5555-4555-8555-555555555555"
	writePublished(t, f.api.homePath, id, f.ws)
	writeStagingJournal(t, f.api.homePath, "legacy-b2-control", id, f.ws, omnpkg.JournalStarted)
	f.boot(t)
	require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json"), "the pre-B2 published journal still finishes forward")
	require.NoDirExists(t, filepath.Join(f.api.homePath, "backups", ".staging", "legacy-b2-control"))
	require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), f.itemID(0)+".pending"),
		"a pending record named by an operation record is not an orphan, whatever the record state")
}

// B2-S-126: a committed import whose agent 2 was deleted before the restart is
// not re-joined; its import-owned leftovers are removed and anything a person
// put there stays.
func TestPackagesB2ForwardMissingAgentOwnedOnly(t *testing.T) {
	for _, kind := range []string{"record_only_removed", "ordinary_delete_with_notes"} {
		t.Run(kind, func(t *testing.T) {
			f := b2RecoverySeed(t, 3, 3, 3)
			f.commit(t)
			id := f.itemID(1)
			notes := filepath.Join(f.api.homePath, "agents", id, "notes.txt")
			if kind == "record_only_removed" {
				require.NoError(t, os.Remove(filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json")))
			} else {
				require.NoError(t, os.WriteFile(notes, []byte("user data"), 0o600))
				b2DeleteThroughAPI(t, f, 1)
			}
			survivors := b2SurvivorImage(t, f, 0, 2)
			others := b2EdgesNaming(t, f.api.homePath, f.ws, id, false)
			require.Len(t, others, 3, "fixture: the foreign row and the self-rows of agents 1 and 3")
			f.boot(t)
			require.Equal(t, survivors, b2SurvivorImage(t, f, 0, 2), "agents 1 and 3 stay joined and byte-identical")
			require.NotContains(t, workspaceTeam(t, f.api.homePath, f.ws), id, "agent 2 is not re-joined")
			b2RequireNoEdges(t, f.api.homePath, f.ws, id)
			require.Equal(t, others, b2Edges(t, f.api.homePath, f.ws), "every other edge of the workspace is unchanged")
			require.NoFileExists(t, filepath.Join(f.api.homePath, "agents", id, "AGENT.md"), "the byte-identical AGENT.md the import wrote is removed")
			require.NoFileExists(t, filepath.Join(f.api.homePath, "agents", id, "SOUL.md"))
			got := f.read(t)
			require.Equal(t, "done", got["state"], "never needs_attention because of a person's file")
			require.Equal(t, []string{"added", "deleted_elsewhere", "added"}, b2Outcomes(t, got))
			left, _ := b2Wire(t, f.api, f.id)["left_in_place"].([]any)
			if kind == "ordinary_delete_with_notes" {
				require.Equal(t, []byte("user data"), fileBytes(t, notes), "notes.txt is byte-identical")
				require.DirExists(t, filepath.Join(f.api.homePath, "agents", id))
				require.Equal(t, []any{map[string]any{"new_id": id, "name": f.items[1]["final_name"], "what": "files"}}, left)
			} else {
				require.NoDirExists(t, filepath.Join(f.api.homePath, "agents", id), "the then-empty folder is removed")
				require.Empty(t, left)
			}
		})
	}
}

// B2-S-128 (byte-identity part, REST fixture): recovery never restores a
// permission the operator revoked after the commit point. The scenario's other
// half, the real delegation check denying agent 1 delegating to itself, needs no
// seam in package agent: the registered delegate tool carries the real checker.
// It is asserted, through the real start-up, by
// TestPackagesB2BootRecoveryRespectsRevocation.
func TestPackagesB2ForwardRespectsRevocation(t *testing.T) {
	for _, how := range []string{"restart", "finish_cleanup"} {
		t.Run(how, func(t *testing.T) {
			f := b2RecoverySeed(t, 3, 3, 3)
			f.commit(t) // T7 failed twice: the committed record is still applying on disk
			chat := b2Chat(t, f.api, f.itemID(0))
			// The operator revokes: agent 1 loses its self-row and is excluded, agent 2 leaves the team.
			f.dropSelfRow(t, 0)
			b2ExcludeSelfEdge(t, f.api, f.itemID(0))
			removeTeamMember(t, f.api.homePath, f.ws, f.itemID(1))
			wsPath := filepath.Join(f.api.homePath, "workspaces", f.ws+".json")
			dPath, err := workspace.DelegationStorePath(f.api.homePath, f.ws)
			require.NoError(t, err)
			beforeW, beforeD, beforeChat := fileBytes(t, wsPath), fileBytes(t, dPath), fileBytes(t, chat)
			if how == "restart" {
				f.boot(t)
			} else {
				answer := b2Request(t, f.api, http.MethodPost, "/api/v1/packages/imports/"+f.id+"/finish-cleanup", `{}`)
				require.Equal(t, http.StatusOK, answer.Code, "body=%s", answer.Body)
			}
			got := f.read(t)
			require.Equal(t, "done", got["state"])
			require.Equal(t, []string{"added", "added", "added"}, b2Outcomes(t, got))
			require.Equal(t, beforeW, fileBytes(t, wsPath), "the workspace record is byte-identical to the operator result")
			require.Equal(t, beforeD, fileBytes(t, dPath), "the delegation record is byte-identical to the operator result")
			b2RequireNoEdges(t, f.api.homePath, f.ws, f.itemID(0))
			require.NotContains(t, workspaceTeam(t, f.api.homePath, f.ws), f.itemID(1), "agent 2 is still not on the team")
			require.Equal(t, beforeChat, fileBytes(t, chat), "the chat of agent 1 is unchanged")
		})
	}
}

// B2-S-141: start-up never removes work (DEL-10: no live session store before
// the roster); Finish clean-up does, with the normal delete steps.
func TestPackagesB2StartupDefersWorkRemoval(t *testing.T) {
	f := b2RecoverySeed(t, 3, 3, 2)
	chat := b2Chat(t, f.api, f.itemID(0))
	beforeChat := fileBytes(t, chat)
	before := b2SurvivorImage(t, f, 0)
	ownRows := b2EdgesNaming(t, f.api.homePath, f.ws, f.itemID(0), true)
	f.boot(t)
	require.Equal(t, beforeChat, fileBytes(t, chat), "start-up must not remove attached work")
	require.Equal(t, before, b2SurvivorImage(t, f, 0), "agent 1 record, prompt and team entry are byte-identical")
	require.Equal(t, ownRows, b2EdgesNaming(t, f.api.homePath, f.ws, f.itemID(0), true), "agent 1 delegation rows are untouched")
	b2RequireGone(t, f, 1)
	got := f.read(t)
	require.Equal(t, "needs_attention", got["state"])
	require.Equal(t, []string{"still_present", "removed", "not_added"}, b2Outcomes(t, got))
	undo, ok := b2Wire(t, f.api, f.id)["undo"].(map[string]any)
	require.True(t, ok, "the lookup carries the undo")
	require.Equal(t, []any{map[string]any{"new_id": f.itemID(0), "name": f.items[0]["final_name"], "what": "agent_with_work"}}, undo["remaining"])
	finish := b2Request(t, f.api, http.MethodPost, "/api/v1/packages/imports/"+f.id+"/finish-cleanup", `{}`)
	require.Equal(t, http.StatusOK, finish.Code, "Finish clean-up has the live session store; body=%s", finish.Body)
	op := b2JSON(t, finish.Body)
	require.Equal(t, "undone", op["state"])
	require.NoFileExists(t, chat)
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), f.itemID(0)+".json"))
	work := op["undo"].(map[string]any)["removed_with_work"].([]any)
	require.Len(t, work, 1)
	row := work[0].(map[string]any)
	require.Equal(t, f.itemID(0), row["new_id"])
	require.Equal(t, "used", row["why"])
	require.Equal(t, float64(1), row["sessions_deleted"])
}
