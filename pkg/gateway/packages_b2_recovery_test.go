package gateway

import (
	"fmt"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/stretchr/testify/require"
)

// b2CommittedNeedsAttention turns the fixture into the record a first Forward
// run leaves when agent 2 (deleted by a person) still has a leftover: committed
// needs_attention, result present, no undo (B2-S-136 run 1, DB2-33).
func b2CommittedNeedsAttention(f *b2RecoveryFixture) {
	f.items[0]["outcome"], f.items[1]["outcome"], f.items[2]["outcome"] = "added", "still_present", "added"
	created := []any{}
	for _, item := range f.items {
		created = append(created, map[string]any{"source_id": item["source_id"], "new_id": item["new_id"],
			"name": item["final_name"], "type": "agent", "agent_kind": "worker", "workspace_id": f.ws})
	}
	f.doc["state"] = "needs_attention"
	f.doc["leftovers"] = []any{map[string]any{"new_id": f.itemID(1), "name": f.items[1]["final_name"], "what": "agent_folder"}}
	f.doc["result"] = map[string]any{"import_id": f.id, "mode": "new", "activation": "pending", "created": created,
		"needs_secrets": []any{}, "warnings": []any{}, "recovered": true}
}

// B2-S-136. Run 1 of the scenario is TestPackagesB2CommittedLeftoverSyncFailure;
// every second-run fixture below starts from the evidence a first run leaves,
// never from an invented uncommitted undo. Whatever the state name, a committed
// record is only settled forward (DB2-33): survivors stay byte-identical and the
// record never gains an undo.
func TestPackagesB2CommittedRetryNeverUndoesSurvivors(t *testing.T) {
	for _, state := range []string{"needs_attention", "applying", "undoing", "needs_attention_finish", "applying_T3_notes_only"} {
		t.Run(state, func(t *testing.T) {
			f := b2RecoverySeed(t, 3, 3, 3)
			b2DeleteThroughAPI(t, f, 1)
			before := b2SurvivorImage(t, f, 0, 2)
			switch state {
			case "applying_T3_notes_only":
				// v1: T4 failed; every T3 note is recorded; no committed_at.
				f.doc["state"] = "applying"
				f.write(t)
			case "needs_attention", "needs_attention_finish":
				b2CommittedNeedsAttention(f)
				f.commit(t)
			default:
				// v2: the first start's T7 failed twice, the disk keeps committed_at.
				f.doc["state"] = state
				f.commit(t)
			}
			if state == "needs_attention_finish" {
				answer := b2Request(t, f.api, http.MethodPost, "/api/v1/packages/imports/"+f.id+"/finish-cleanup", `{}`)
				require.Equal(t, http.StatusOK, answer.Code, "committed Finish clean-up settles forward; body=%s", answer.Body)
			} else {
				f.boot(t)
			}
			require.Equal(t, before, b2SurvivorImage(t, f, 0, 2), "DB2-33: survivors are never withdrawn or rewritten")
			got := f.read(t)
			require.Equal(t, "done", got["state"], "a committed record is forward whatever its state name")
			require.Equal(t, []string{"added", "deleted_elsewhere", "added"}, b2Outcomes(t, got))
			require.NotEmpty(t, got["committed_at"], "T7 writes the committed_at that T4 could not")
			require.NotNil(t, got["result"], "Forward's terminal record carries the result")
			require.Nil(t, got["undo"], "a committed retry is never an undo")
			require.NoDirExists(t, filepath.Join(f.api.homePath, "agents", f.itemID(1)), "agent 2's leftover is removed")
			wire := b2Wire(t, f.api, f.id)
			require.Equal(t, "done", wire["state"])
			require.Nil(t, wire["undo"])
			f.boot(t)
			require.Equal(t, got, f.read(t), "a settled record is not rewritten by the next start")
			require.Equal(t, before, b2SurvivorImage(t, f, 0, 2))
		})
	}
}

// B2-S-136 run 1 (DB2-34 variant of the discard_folder_remove fault): the real
// strict sync of the directory that holds agent 2's folder fails.
func TestPackagesB2CommittedLeftoverSyncFailure(t *testing.T) {
	f := b2RecoverySeed(t, 3, 3, 3)
	f.commit(t)
	b2DeleteThroughAPI(t, f, 1)
	before := b2SurvivorImage(t, f, 0, 2)
	dir := filepath.Join(f.api.homePath, "agents")
	calls := 0
	restore := fileutil.SetDirSyncFaultForTest(func(got string) error {
		if filepath.Clean(got) == dir {
			calls++
			return fmt.Errorf("B2 missing-agent directory sync fault")
		}
		return nil
	})
	t.Cleanup(restore)
	f.boot(t)
	require.Positive(t, calls, "Forward must strictly sync the parent of the folder it removed")
	require.Equal(t, before, b2SurvivorImage(t, f, 0, 2), "survivors untouched in run 1")
	got := f.read(t)
	require.Equal(t, "needs_attention", got["state"])
	require.NotEmpty(t, got["committed_at"])
	require.NotNil(t, got["result"])
	require.Nil(t, got["undo"])
	wire := b2Wire(t, f.api, f.id)
	require.Equal(t, true, wire["committed"])
	require.Nil(t, wire["undo"])
	require.Equal(t, []any{map[string]any{"new_id": f.itemID(1), "name": f.items[1]["final_name"], "what": "agent_folder"}}, wire["leftovers"])
	require.Equal(t, []string{"added", "still_present", "added"}, b2Outcomes(t, wire))
	restore()
	f.boot(t)
	require.Equal(t, "done", f.read(t)["state"], "run 2 retries only the leftover")
	require.Equal(t, before, b2SurvivorImage(t, f, 0, 2))
}
