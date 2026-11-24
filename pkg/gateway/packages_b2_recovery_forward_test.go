package gateway

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/stretchr/testify/require"
)

// CHECK F4 (B2-S-136): "the T6 seam count and the WithdrawPublished seam count are
// 0" in every run of a committed import, and the survivors are byte-identical
// "in every run". The counters themselves do not exist (disputes D29;
// TestPackagesB2RecoverySeamsMissing). Two observations that need no production
// code stand in for them, both made by the strict-sync recorder (b2SyncSeam):
//
//   - T6 is the operation-record write that carries state undoing (B2-S-124:
//     "writes undoing durably"); the recorder reads the record at every sync of the
//     record folder, so b2FirstRecord(events, "undoing") finds it.
//   - WithdrawPublished is a revision-checked rename of <id>.json to <id>.pending
//     followed by a strict sync (DB2-34); b2SurvivorsWithdrawn is true at any strict
//     sync made while a survivor's record is absent or its pending record exists, so
//     a withdraw-and-republish that the final byte comparison cannot see still fires.
//
// The recorder's one limit is stated in disputes D24: it sees a sync when it is
// entered, so a withdrawal that makes no strict sync at all is invisible to it.

// b2SurvivorsWithdrawn is the probe of "a survivor was withdrawn": at any strict
// directory sync, true when one of ids has no published record or has a pending
// record. A read problem other than absence never reads as withdrawn (b2Absent).
func b2SurvivorsWithdrawn(home string, ids ...string) func(dir string) bool {
	records := agentstore.RecordsDir(home)
	return func(string) bool {
		for _, id := range ids {
			if b2Absent(filepath.Join(records, id+".json")) || b2Present(filepath.Join(records, id+".pending")) {
				return true
			}
		}
		return false
	}
}

// b2RequireForwardOnly fails when a run of a committed import wrote an undoing
// record (T6) or made a strict sync while a survivor was withdrawn.
func b2RequireForwardOnly(t *testing.T, events []b2SyncEvent, run string) {
	t.Helper()
	require.Equal(t, -1, b2FirstRecord(events, "undoing"), "%s wrote an undoing record (T6) for a committed import: DB2-33, committed means never undone", run)
	require.Equal(t, -1, b2FirstHit(events), "%s made a strict sync while a survivor was withdrawn (WithdrawPublished) for a committed import", run)
}

// B2-S-136: "Given three unchanged, unused Worker agents imported into W (no main
// chat), T4 durable, the gateway stopped before T7; agent 2 then deleted through
// the agents API (its byte-identical AGENT.md stays, DeleteState keeps it); the
// seam discard_folder_remove failing for agent 2 at the first start. Variants:
// (v1) T4 had failed and every T3 is recorded (no committed_at, Commit test
// passes on the published notes); (v2) the first start's T7 fails twice, so the
// disk keeps applying with committed_at. / When run 1 (gateway starts); then, with
// the fault removed, run 2a (gateway restarts) and separately run 2b (Finish
// clean-up). / Then run 1: the record reads needs_attention with committed: true,
// committed_at set (v1: written by run 1), result present, agents 1 and 3 added,
// agent 2 still_present and listed in leftovers (agent_folder), no undo; in every
// run: agents 1 and 3's <id>.json, SOUL.md, AGENT.md, core_team entries and
// self-rows are byte-identical to before run 1; the T6 seam count and the
// WithdrawPublished seam count are 0; run 2a and 2b: agent 2's leftover removed,
// record done with agent 2 deleted_elsewhere and agents 1 and 3 added; the page
// shows the added agents, never the 'undone' wording. RED proof: revision 5's
// dispatch (needs_attention -> T6 -> undo) withdraws agents 1 and 3 in run 2."
//
// The fault of run 1 is the strict sync of agents/ failing on every call (the
// DB2-34 form of a leftover that cannot be made durable); the spec's own seam is
// TestPackagesB2RecoverySeamsMissing. The page text is user-interface text and no
// Go test asserts it: the wire record, which the page renders, has state done and
// no undo.
func TestPackagesB2CommittedRetryNoT6NoWithdraw(t *testing.T) {
	for _, variant := range []string{"v1_t4_failed_no_stamp", "v2_t7_failed_twice"} {
		for _, second := range []string{"run2a_restart", "run2b_finish_cleanup"} {
			t.Run(variant+"_"+second, func(t *testing.T) {
				f := b2RecoverySeed(t, 3, 3, 3)
				if variant == "v2_t7_failed_twice" {
					f.commit(t)
					require.NotEmpty(t, f.read(t)["committed_at"], "fixture v2: the disk keeps applying with committed_at")
				} else {
					require.Empty(t, f.read(t)["committed_at"], "fixture v1: no committed_at; every T3 note is recorded")
				}
				home := f.api.homePath
				b2DeleteThroughAPI(t, f, 1)
				before := b2SurvivorImage(t, f, 0, 2)
				agents := filepath.Clean(filepath.Join(home, "agents"))
				probe := b2SurvivorsWithdrawn(home, f.itemID(0), f.itemID(2))

				// Run 1: the leftover of agent 2 cannot be made durable.
				log1, restore1 := b2SyncSeam(t, home, f.id, probe, false)
				log1.setFailWhile(func(dir string) bool { return filepath.Clean(dir) == agents })
				f.boot(t)
				require.Positive(t, log1.failures(), "instrument: run 1 reached the strict sync of agents/ that removing agent 2's leftover needs (DB2-34)")
				b2RequireForwardOnly(t, log1.snapshot(), "run 1")
				log1.requireObserved(t)
				require.Equal(t, before, b2SurvivorImage(t, f, 0, 2), "run 1: agents 1 and 3 are byte-identical")
				got := f.read(t)
				require.Equal(t, "needs_attention", got["state"])
				require.NotEmpty(t, got["committed_at"], "run 1 writes the committed_at that T4 could not (v1)")
				require.NotNil(t, got["result"], "run 1 leaves the result")
				require.Nil(t, got["undo"], "a committed import is never undone")
				wire := b2Wire(t, f.api, f.id)
				require.Equal(t, true, wire["committed"])
				require.Nil(t, wire["undo"])
				require.Equal(t, []any{map[string]any{"new_id": f.itemID(1), "name": f.items[1]["final_name"], "what": "agent_folder"}}, wire["leftovers"])
				require.Equal(t, []string{"added", "still_present", "added"}, b2Outcomes(t, wire))
				restore1() // with the fault removed

				// Run 2: only the leftover is retried.
				log2, _ := b2SyncSeam(t, home, f.id, probe, false)
				if second == "run2a_restart" {
					f.boot(t)
				} else {
					answer := b2Request(t, f.api, http.MethodPost, "/api/v1/packages/imports/"+f.id+"/finish-cleanup", `{}`)
					require.Equal(t, http.StatusOK, answer.Code, "committed Finish clean-up settles forward; body=%s", answer.Body)
					require.Equal(t, "done", b2JSON(t, answer.Body)["state"])
				}
				run2 := log2.snapshot()
				require.Zero(t, log2.failures(), "run 2 has no fault")
				syncedAgents := false
				for _, e := range run2 {
					syncedAgents = syncedAgents || (e.dir == agents && !e.failed)
				}
				require.True(t, syncedAgents, "instrument: run 2 strictly synced agents/ after removing the leftover, so the recorder saw the run (DB2-34)")
				b2RequireForwardOnly(t, run2, "run 2")
				log2.requireObserved(t)
				require.Equal(t, before, b2SurvivorImage(t, f, 0, 2), "run 2: agents 1 and 3 are byte-identical")
				got = f.read(t)
				require.Equal(t, "done", got["state"])
				require.Equal(t, []string{"added", "deleted_elsewhere", "added"}, b2Outcomes(t, got))
				require.NotEmpty(t, got["committed_at"])
				require.NotNil(t, got["result"])
				require.Nil(t, got["undo"], "the page shows the added agents, never the 'undone' wording: the record carries no undo")
				require.NoDirExists(t, filepath.Join(home, "agents", f.itemID(1)), "agent 2's leftover is removed")
				wire = b2Wire(t, f.api, f.id)
				require.Equal(t, "done", wire["state"])
				require.Nil(t, wire["undo"])
			})
		}
	}
}

// Instrument control of B2-S-136 (passes on every revision): the two probes of
// the test above do fire. A sync made while a survivor is renamed to its pending
// record is a hit and one made while it is published is not; an operation record
// that carries state undoing is found by b2FirstRecord, and the same record
// written as done is not.
func TestPackagesB2CommittedRetryInstrumentSeesWithdrawalAndT6(t *testing.T) {
	f := b2RecoverySeed(t, 3, 3, 3)
	home := f.api.homePath
	records := agentstore.RecordsDir(home)
	survivor := f.itemID(0)
	log, _ := b2SyncSeam(t, home, f.id, b2SurvivorsWithdrawn(home, f.itemID(0), f.itemID(2)), false)

	require.NoError(t, fileutil.SyncDir(records))
	require.Equal(t, -1, b2FirstHit(log.snapshot()), "control: with both survivors published the probe stays quiet")

	published, pending := filepath.Join(records, survivor+".json"), filepath.Join(records, survivor+".pending")
	require.NoError(t, os.Rename(published, pending))
	require.NoError(t, fileutil.SyncDir(records))
	require.GreaterOrEqual(t, b2FirstHit(log.snapshot()), 0, "control: a sync made while a survivor is withdrawn is a hit")
	require.NoError(t, os.Rename(pending, published))

	opDir := filepath.Dir(b2OperationPath(home, f.id))
	f.doc["state"] = "done"
	f.write(t)
	require.NoError(t, fileutil.SyncDir(opDir))
	require.Equal(t, -1, b2FirstRecord(log.snapshot(), "undoing"), "control: a done record is not T6")
	f.doc["state"] = "undoing"
	f.write(t)
	require.NoError(t, fileutil.SyncDir(opDir))
	require.GreaterOrEqual(t, b2FirstRecord(log.snapshot(), "undoing"), 0, "control: a record that carries state undoing is T6")
	log.requireObserved(t)
}

// BLOCKED rows: each names the production seam the spec cites and the code does
// not have. They fail loudly, never skip. The observations of the tests above are
// the stand-ins that run without them (disputes D29).
func TestPackagesB2RecoverySeamsMissing(t *testing.T) {
	for _, tc := range []struct{ name, scenario, missing, spec string }{
		{"B2-S-136_discard_folder_remove", "B2-S-136", "the discard_folder_remove fault of agentstore.DiscardImportOwned (the emptied-folder removal fails after the pending record and owned files were removed) that a gateway test can switch on for the first start",
			"DB2-25 row 'DiscardImportOwned': \"Fault seam discard_folder_remove (test and UAT builds only)\", and B2-S-136 Given \"the seam discard_folder_remove failing for agent 2 at the first start\""},
		{"B2-S-136_T6_and_withdraw_counters", "B2-S-136", "call counters for T6 (the operation-record write that carries state undoing) and for agentstore.WithdrawPublished, both readable by a gateway test",
			"B2-S-136 Then \"the T6 seam count and the WithdrawPublished seam count are 0\""},
		{"B2-S-125_141_session_store_counter", "B2-S-125/141", "a construction counter for the live session store (session.NewUnifiedStoreWithHome through the shared store) readable by a gateway test, so a store opened and closed again inside start-up is seen",
			"B2-S-141 Then \"no session store was constructed before the roster (as B2-S-125)\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Fatalf("BLOCKED: %s not implemented — required by %s (%s)", tc.missing, tc.scenario, tc.spec)
		})
	}
}
