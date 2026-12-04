package gateway

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// b2SelfRowLeftover is the record a 2-agent import leaves when agent 2's publish
// failed and agent 1's LeaveImportedTeamEntry failed once: needs_attention,
// agent 1 gone from the agent stores but still on core_team and still holding its
// recorded self-row (depth 10, the ceiling at prepare), agent 2 never added.
func b2SelfRowLeftover(t *testing.T) *b2RecoveryFixture {
	t.Helper()
	f := b2RecoverySeed(t, 2, 2, 1)
	b2Erase(t, f, 1, "")
	b2Erase(t, f, 0, "team")
	f.items[0]["outcome"], f.items[1]["outcome"] = "still_present", "not_added"
	f.doc["state"] = "needs_attention"
	f.doc["undo"] = map[string]any{"reason_code": "step_failed", "reason_message": "B2 Worker 2 could not be added.",
		"remaining": []any{map[string]any{"new_id": f.itemID(0), "name": f.items[0]["final_name"], "what": "team_entry"}}}
	f.write(t)
	require.Contains(t, workspaceTeam(t, f.api.homePath, f.ws), f.itemID(0), "fixture: agent 1 is still on core_team")
	require.Len(t, b2EdgesNaming(t, f.api.homePath, f.ws, f.itemID(0), true), 1, "fixture: agent 1 still holds its self-row")
	return f
}

// B2-S-075 (a)-(d), D3 rows 26-29: ownership of a self-row is the historical
// record, never a recomputation from today's settings. Finish clean-up runs, then
// the gateway restarts; the restart changes nothing.
func TestPackagesB2SelfRowOwnershipIsHistorical(t *testing.T) {
	five := 5
	cases := []struct {
		name  string
		setup func(t *testing.T, f *b2RecoveryFixture)
		owned bool // the recorded row is recognised as owned and removed
	}{
		{"a_ceiling_lowered_only", func(t *testing.T, f *b2RecoveryFixture) {
			f.api.agentLoop.GetConfig().Performance.MaxDelegationDepth = five
		}, true},
		{"b_edited_row_equals_new_seed", func(t *testing.T, f *b2RecoveryFixture) {
			f.api.agentLoop.GetConfig().Performance.MaxDelegationDepth = five
			for i := range f.edges {
				if f.edges[i].FromAgent == f.itemID(0) && f.edges[i].ToAgent == f.itemID(0) {
					f.edges[i].Depth = &five
				}
			}
			f.saveEdges(t)
		}, false},
		{"c_added_to_exclusions_only", func(t *testing.T, f *b2RecoveryFixture) {
			b2ExcludeSelfEdge(t, f.api, f.itemID(0))
		}, true},
		{"d_excluded_at_prepare_then_a_person_drew_a_row", func(t *testing.T, f *b2RecoveryFixture) {
			f.items[0]["seeded_self_row"] = nil
			f.write(t)
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := b2SelfRowLeftover(t)
			id := f.itemID(0)
			tc.setup(t, f)
			foreign := b2EdgesNaming(t, f.api.homePath, f.ws, id, false)
			person := b2EdgesNaming(t, f.api.homePath, f.ws, id, true)
			require.Len(t, person, 1, "fixture: one row names agent 1")

			b2Settle(t, f, "finish_cleanup")
			got := f.read(t)
			require.Equal(t, "undone", got["state"], "left_in_place never blocks undone")
			require.NotContains(t, b2Outcomes(t, got), "still_present")
			require.NotContains(t, workspaceTeam(t, f.api.homePath, f.ws), id, "the core_team entry is removed")
			require.Equal(t, foreign, b2EdgesNaming(t, f.api.homePath, f.ws, id, false), "every foreign row is byte-identical")
			wire := b2Wire(t, f.api, f.id)
			if tc.owned {
				require.Empty(t, b2EdgesNaming(t, f.api.homePath, f.ws, id, true), "the untouched recorded row is recognised as owned and removed")
				require.NotContains(t, b2LeftInPlace(wire, id), "delegation_lines")
			} else {
				require.Equal(t, person, b2EdgesNaming(t, f.api.homePath, f.ws, id, true), "the person's row stays with every field unchanged")
				require.Contains(t, b2LeftInPlace(wire, id), "delegation_lines", "and is reported as left in place")
			}

			image, rows := b2WriteImage(t, f.api.homePath), b2Edges(t, f.api.homePath, f.ws)
			f.boot(t)
			require.Equal(t, "undone", f.read(t)["state"])
			require.Equal(t, image, b2WriteImage(t, f.api.homePath), "the restart writes to no store")
			require.Equal(t, rows, b2Edges(t, f.api.homePath, f.ws), "and leaves the delegation record as it is")
		})
	}
}

// B2-S-075 (b), inventory variant: the person's edited row is not the recorded
// row, so the use inventory reports the agent as used (it is removed with its
// work) and never as unused with an owned self-row.
func TestPackagesB2EditedSelfRowCountsAsUse(t *testing.T) {
	r, audit := b2UsedRun(t, 2, nil, func(t *testing.T, r *b2UndoRun, id string) {
		edges, ok := workspace.LoadDelegation(r.api.homePath, r.ws)
		require.True(t, ok, "fixture: the record is readable")
		five := 5
		edited := 0
		for i := range edges {
			if edges[i].FromAgent == id && edges[i].ToAgent == id {
				edges[i].Depth = &five
				edited++
			}
		}
		require.Equal(t, 1, edited, "fixture: agent 1 holds one self-row")
		require.NoError(t, workspace.SaveDelegation(r.api.homePath, r.ws, edges))
		r.api.agentLoop.GetConfig().Performance.MaxDelegationDepth = five
	})
	b2RequireRemovedWithWork(t, r, audit, "used")
}

// B2-S-075 (e) (r5): the exclusion is added between prepare and publication, so
// the live settings no longer produce the recorded row; ImportJoinAndPublish adds
// no self-row, the import ends done and a later clean-up finds nothing to remove.
func TestPackagesB2ExclusionAfterPrepareAddsNoSelfRow(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	ws := createWorkspaceViaAPI(t, api, "B2 graph", "")
	staging := b2Preview(t, api, "Agent 1").StagingId
	var id string
	b2OnFirstRecord(t, api, func(doc map[string]any) {
		id = b2DocItemID(t, doc, 0)
		b2ExcludeSelfEdge(t, api, id)
	})
	got := callPackageApply(t, api, staging, b2ApplyIDBody(t, ws))
	require.NotEmpty(t, id, "the operation record became durable (write-ahead W1) before any agent write")
	require.Equal(t, http.StatusOK, got.Code, "the import ends done; body=%s", got.Body)
	require.Equal(t, "done", b2ReadOperation(t, api.homePath, b2ApplyID)["state"])
	require.Contains(t, workspaceTeam(t, api.homePath, ws), id, "the team entry is added")
	require.Empty(t, b2EdgesNaming(t, api.homePath, ws, id, true), "no self-row is added for an agent the live settings exclude")
	requirePackageStatus(t, b2FinishCleanup(t, api, b2ApplyID), http.StatusConflict, "cleanup_not_needed")
}

// B2-S-076, clean-up variant (D3 rows 31-33 and the unreadable file): agent 1 is
// already withdrawn; W's delegation record is incomplete. The clean-up removes
// the team entry, never edits the record, reports delegation_not_edited and ends
// undone with nothing left to retry, through Finish clean-up and through a
// restart, and a later Finish clean-up answers cleanup_not_needed.
func TestPackagesB2IncompleteGraphCleanupNeverEditsIt(t *testing.T) {
	for _, kind := range []string{"invalid_element", "duplicate_pair", "unknown_field", "malformed"} {
		for _, via := range []string{"finish_cleanup", "restart"} {
			t.Run(kind+"_"+via, func(t *testing.T) {
				f := b2SelfRowLeftover(t)
				id := f.itemID(0)
				path := b2DelegationPath(t, f.api.homePath, f.ws)
				written := b2MakeIncomplete(t, f.api.homePath, f.ws, kind, id)

				b2Settle(t, f, via)
				got := f.read(t)
				require.Equal(t, "undone", got["state"], "left_in_place never blocks undone")
				require.NotContains(t, b2Outcomes(t, got), "still_present")
				wire := b2Wire(t, f.api, f.id)
				require.Empty(t, b2Remaining(wire, id), "nothing is left to retry")
				require.Contains(t, b2LeftInPlace(wire, id), "delegation_not_edited")
				require.Equal(t, written, string(fileBytes(t, path)), "the delegation record is byte-identical before and after")
				require.NotContains(t, workspaceTeam(t, f.api.homePath, f.ws), id, "the core_team entry is removed")

				image := b2WriteImage(t, f.api.homePath)
				f.boot(t)
				require.Equal(t, "undone", f.read(t)["state"], "the same after a restart")
				require.Equal(t, image, b2WriteImage(t, f.api.homePath), "a restart writes to no store")
				require.Equal(t, written, string(fileBytes(t, path)))
				requirePackageStatus(t, b2FinishCleanup(t, f.api, f.id), http.StatusConflict, "cleanup_not_needed")
			})
		}
	}
}

// B2-S-137 (failing import; RED for R5-MAJ-001): W and the unrelated workspace V
// have no delegation file. A 2-agent import fails at agent 2 with agent 1 unused;
// the inventory reads both as complete and empty, agent 1 is removed, W's file is
// absent again and no file is ever created in V.
func TestPackagesB2FailingImportKeepsAbsentGraphAbsent(t *testing.T) {
	for _, kind := range []string{"never_existed", "last_row_removed"} {
		t.Run(kind, func(t *testing.T) {
			var wPath, vPath string
			r := b2RunUndo(t, b2UndoOpts{count: 2, failAt: 2, prepare: func(t *testing.T, r *b2UndoRun) {
				other := createWorkspaceViaAPI(t, r.api, "Unrelated empty graph", "")
				vPath = b2DelegationPath(t, r.api.homePath, other)
				wPath = b2DelegationRecord(t, r.api.homePath, r.ws, kind)
			}})
			requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rolled_back")
			doc := r.doc(t)
			require.Equal(t, "undone", doc["state"])
			require.Equal(t, []string{"removed", "not_added"}, b2Outcomes(t, doc), "the inventory found agent 1 unused")
			b2RequireNoRemovedWork(t, r.undo(t))
			require.NoFileExists(t, wPath, "absent stays absent: W's file is in the state it had before the import")
			require.NoFileExists(t, vPath, "no file is ever created in V")
		})
	}
}

// B2-S-137 negative control: an existing delegation record that cannot be read
// (here a directory where the file belongs) is not an empty graph. Prepare
// answers 409 workspace_delegation_unreadable and writes nothing.
func TestPackagesB2UnreadableDelegationFileRefusesImport(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	ws := createWorkspaceViaAPI(t, api, "B2 graph", "")
	require.NoError(t, os.MkdirAll(b2DelegationPath(t, api.homePath, ws), 0o700), "fixture: the record exists but cannot be read")
	prev := b2Preview(t, api, "Writer")
	before := b2StoreImage(t, api.homePath)
	got := callPackageApply(t, api, prev.StagingId, applyBody("new", ws))
	requirePackageStatus(t, got, http.StatusConflict, "workspace_delegation_unreadable")
	require.Equal(t, before, b2StoreImage(t, api.homePath), "nothing is written")
	b2RequireStagingReady(t, api, prev.StagingId)
}

// B2-S-138 (r6; RED for R5-MAJ-002), second variant: the save of W's delegation
// record without agent 1's proven self-row succeeds, but the strict sync of the
// delegation folder fails. The fault is armed at agent 2's pause and fires only
// once agent 1's self-row is absent from the record, so it hits the removal
// under test and not the earlier syncs of the folder.
func TestPackagesB2SelfRowSyncFailureStaysRetryable(t *testing.T) {
	for _, via := range []string{"restart", "finish_cleanup"} {
		t.Run(via, func(t *testing.T) {
			var id1 string
			var foreign []string
			armed, faults := false, 0
			var restore func()
			r := b2RunUndo(t, b2UndoOpts{count: 2, failAt: 2,
				prepare: func(t *testing.T, r *b2UndoRun) {
					path := b2DelegationRecord(t, r.api.homePath, r.ws, "valid")
					foreign = b2DelegationRows(t, r.api.homePath, r.ws)
					dir := filepath.Dir(path)
					restore = fileutil.SetDirSyncFaultForTest(func(got string) error {
						if !armed || filepath.Clean(got) != filepath.Clean(dir) {
							return nil
						}
						if present, ok := b2SelfRowPresent(path, id1); ok && !present {
							faults++
							return errors.New("B2 delegation folder sync fault")
						}
						return nil
					})
					t.Cleanup(restore)
				},
				hook: func(t *testing.T, _ *b2UndoRun, published []string) { id1, armed = published[0], true }})
			require.Positive(t, faults, "the strict sync of W's delegation folder after agent 1's self-row removal was attempted")
			er := requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rollback_incomplete")
			require.Equal(t, b2ApplyID, packageDetail(er, "import_id"))
			doc := r.doc(t)
			require.Equal(t, "needs_attention", doc["state"], "never undone while the removal is not durable")
			require.Equal(t, []string{"still_present", "not_added"}, b2Outcomes(t, doc))
			wire := r.wire(t)
			require.Equal(t, []string{"self_row"}, b2Remaining(wire, id1), "undo.remaining names the proven own self-row")
			require.Empty(t, b2LeftInPlace(wire, id1), "it is neither left_in_place nor delegation_not_edited")
			require.NotContains(t, workspaceTeam(t, r.api.homePath, r.ws), id1, "the core_team removal had succeeded")

			restore()
			if via == "restart" {
				require.NoError(t, r.api.recoverImportsBeforeRoster(packageCtx(t)))
			} else {
				answer := b2FinishCleanup(t, r.api, b2ApplyID)
				require.Equal(t, http.StatusOK, answer.Code, "Finish clean-up; body=%s", answer.Body)
			}
			after := r.doc(t)
			require.Equal(t, "undone", after["state"])
			require.Equal(t, []string{"removed", "not_added"}, b2Outcomes(t, after))
			require.Empty(t, b2EdgesNaming(t, r.api.homePath, r.ws, id1, true), "the self-row is gone")
			require.Equal(t, foreign, b2DelegationRows(t, r.api.homePath, r.ws), "every foreign row is byte-identical")
		})
	}
}

// B2-S-138, first variant.
func TestPackagesB2SelfRowSaveFailureStaysRetryable(t *testing.T) {
	t.Fatal("BLOCKED: the seam leave_delegation_save (a failure of the save inside LeaveImportedTeamEntry for agent 1 after its core_team removal succeeded) is not implemented, and the function itself does not exist — required by B2-S-138 / D9; to assert once present: apply answers 500 import_rollback_incomplete; the record reads needs_attention with agent 1 still_present and undo.remaining self_row (not left_in_place, not delegation_not_edited); agent 1 is not on core_team; after a restart with the fault removed, and separately after Finish clean-up, the self-row is gone, every foreign row is byte-identical and the record reads undone with agent 1 removed")
}
