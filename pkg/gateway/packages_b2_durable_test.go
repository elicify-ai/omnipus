package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// b2OpFolderFault fails the directory sync of the operation folder of import id
// while when(record) holds, where record is operation.json as it stands on disk
// at that moment. The rename has already happened, so the new bytes are in
// place and not durable: the "after the rename" column of the spec's table of
// durable transitions, through the existing dirSyncFault hook. limit bounds the
// number of faults (0 = every match). It returns the fault counter and the
// function that removes the hook (a restart without a fault).
func b2OpFolderFault(t *testing.T, home, id string, limit int, when func(rec map[string]any) bool) (faults *int, stop func()) {
	t.Helper()
	path := b2OperationPath(home, id)
	opDir := filepath.Dir(path)
	faults = new(int)
	// CHECK F7: a record that exists but cannot be read or decoded is noted and
	// fails the test at cleanup; only a record that does not exist yet means "no
	// fault to inject".
	obs := &b2Observer{}
	stop = fileutil.SetDirSyncFaultForTest(func(dir string) error {
		if filepath.Clean(dir) != opDir || (limit > 0 && *faults >= limit) {
			return nil
		}
		rec, present, readErr := b2ReadJSONIfPresent(path)
		obs.note(readErr)
		if !present || !when(rec) {
			return nil
		}
		*faults++
		return errors.New("B2 fault: directory sync of the operation folder failed")
	})
	t.Cleanup(stop)
	t.Cleanup(func() { obs.check(t, "b2OpFolderFault: the operation record") })
	return faults, stop
}

func b2RecState(rec map[string]any) string {
	state, _ := rec["state"].(string)
	return state
}

// b2RequireListedUnresolved asserts that the list route carries the import in its
// unresolved array with the given state (DB2-15: every record in applying,
// undoing, needs_attention or unreadable is listed there, with no count limit).
func b2RequireListedUnresolved(t *testing.T, api *restAPI, id, state string) {
	t.Helper()
	got := b2Request(t, api, http.MethodGet, "/api/v1/packages/imports", "")
	require.Equal(t, http.StatusOK, got.Code, "the list route; body=%s", got.Body)
	rows, ok := b2JSON(t, got.Body)["unresolved"].([]any)
	require.True(t, ok, "the list carries unresolved")
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		if row["import_id"] == id {
			require.Equal(t, state, row["state"], "the unresolved row of the import")
			return
		}
	}
	require.Failf(t, "import missing from unresolved", "import %s is not in %v", id, rows)
}

// b2RecItem is item i of a parsed operation record, nil when it has none.
func b2RecItem(rec map[string]any, i int) map[string]any {
	items, _ := rec["items"].([]any)
	if i >= len(items) {
		return nil
	}
	item, _ := items[i].(map[string]any)
	return item
}

// b2RecPublished counts the items the record notes as published (T3).
func b2RecPublished(rec map[string]any) int {
	n := 0
	for i := 0; b2RecItem(rec, i) != nil; i++ {
		if b2RecItem(rec, i)["published"] == true {
			n++
		}
	}
	return n
}

// b2StoresOutsideImports is the store image without the operation records.
func b2StoresOutsideImports(t *testing.T, home string) map[string]string {
	t.Helper()
	image := b2StoreImage(t, home)
	imports := filepath.Join(home, "backups", ".imports") + string(filepath.Separator)
	for path := range image {
		if strings.HasPrefix(path, imports) {
			delete(image, path)
		}
	}
	return image
}

// b2RequireStagingReleased checks that FinishApply consumed the staging (DB2-26,
// T7 and T8): the registry entry is done, so no second apply can use it, and
// its folder is gone. It is the observable form of "the staging is released".
func b2RequireStagingReleased(t *testing.T, api *restAPI, id string) {
	t.Helper()
	state, err := api.packageRegistry().State(id)
	require.NoError(t, err, "the registry still knows the staging")
	require.Equal(t, omnpkg.StagingDone, state, "FinishApply released the staging although the terminal write failed")
	require.NoDirExists(t, filepath.Join(api.packageStagingBase(), id), "the staging folder was deleted")
}

// b2SettleSurvivor checks the operation record a failed T1 may leave behind:
// none, or an undone record (reason record_write_failed) with every item
// not_added, or an applying record that the next start settles the same way
// (reason gateway_stopped). Nothing but these is allowed.
func b2SettleSurvivor(t *testing.T, api *restAPI, stop func()) {
	t.Helper()
	if _, err := os.Stat(b2OperationPath(api.homePath, b2ApplyID)); err != nil {
		require.ErrorIs(t, err, os.ErrNotExist, "no record, or a readable one")
		return
	}
	doc := b2ReadOperation(t, api.homePath, b2ApplyID)
	reason := "record_write_failed"
	if b2RecState(doc) == "applying" {
		stop()
		require.NoError(t, api.recoverImportsBeforeRoster(packageCtx(t)))
		doc = b2ReadOperation(t, api.homePath, b2ApplyID)
		reason = "gateway_stopped"
	}
	require.Equal(t, "undone", b2RecState(doc), "a surviving record is undone, never applying or done")
	for _, outcome := range b2Outcomes(t, doc) {
		require.Equal(t, "not_added", outcome, "nothing was ever written, so every item is not_added")
	}
	undo, ok := b2Wire(t, api, b2ApplyID)["undo"].(map[string]any)
	require.True(t, ok, "an undone record carries its undo")
	require.Equal(t, reason, undo["reason_code"])
}

// B2-S-120 (T1, D9 rows 1 and 2): the operation record cannot be created. Row 1
// is the failure before any record exists; the spec's rename-step seam on
// WriteFileAtomicSyncDir does not exist, so the folder that cannot be created
// (a regular file where the imports folder must be) stands for it, and the
// seam itself is B2-S-120 in TestPackagesB2DurableFaultSeamsMissing. Row 2 is
// the failing directory sync after the rename, once and on every attempt.
func TestPackagesB2RecordCreationFailure(t *testing.T) {
	for _, kind := range []string{"folder_cannot_be_created", "first_sync_after_rename", "every_sync_after_rename"} {
		t.Run(kind, func(t *testing.T) {
			api := packageAPI(t)
			usePackageSeams(t)
			packageT5.Reload = func() (bool, error) { return true, nil }
			ws := createWorkspaceViaAPI(t, api, "Record failure", "")
			prev := b2Preview(t, api, "Agent 1")
			planted := filepath.Join(api.homePath, "backups", ".imports")
			var faults *int
			stop := func() {}
			switch kind {
			case "folder_cannot_be_created":
				require.NoError(t, os.MkdirAll(filepath.Dir(planted), 0o700))
				require.NoError(t, os.WriteFile(planted, []byte("a file where the imports folder must be"), 0o600))
			case "first_sync_after_rename":
				faults, stop = b2OpFolderFault(t, api.homePath, b2ApplyID, 1, func(map[string]any) bool { return true })
			default:
				faults, stop = b2OpFolderFault(t, api.homePath, b2ApplyID, 0, func(map[string]any) bool { return true })
			}
			before := b2StoresOutsideImports(t, api.homePath)
			records := b2DirNames(t, agentstore.RecordsDir(api.homePath))
			team := workspaceTeam(t, api.homePath, ws)

			got := callPackageApply(t, api, prev.StagingId, b2ApplyIDBody(t, ws))
			er := requirePackageStatus(t, got, http.StatusInternalServerError, "import_record_failed")
			require.Equal(t, b2ApplyID, packageDetail(er, "import_id"), "details.import_id names the operation")
			if faults != nil {
				require.Positive(t, *faults, "the fault was reached: a record write was followed by a sync of its folder")
			}
			require.Equal(t, before, b2StoresOutsideImports(t, api.homePath), "no store byte changed and no file appeared")
			require.Equal(t, records, b2DirNames(t, agentstore.RecordsDir(api.homePath)), "no .pending or .json record exists for any item")
			require.Equal(t, team, workspaceTeam(t, api.homePath, ws), "the team is unchanged")
			b2RequireStagingReady(t, api, prev.StagingId)
			if faults != nil {
				b2SettleSurvivor(t, api, stop)
			}

			stop()
			if faults == nil {
				require.NoError(t, os.Remove(planted))
			}
			again := callPackageApply(t, api, prev.StagingId, b2ApplyBody(t, ws, "88888888-8888-4888-8888-888888888888", ""))
			require.Equal(t, http.StatusOK, again.Code, "the person may import again with a new import_id; body=%s", again.Body)
		})
	}
}

// B2-S-121 (T2, D9 row 3): the revision note of agent 2 fails after the rename.
// The apply never publishes agent 2 (W2) and undoes; a restart taken right
// after the failure (the crash seam of the spec is the hand-written record of
// that moment) also ends undone with the pendings discarded.
func TestPackagesB2RevisionNoteFailure(t *testing.T) {
	t.Run("apply", func(t *testing.T) {
		api := packageAPI(t)
		usePackageSeams(t)
		packageT5.Reload = func() (bool, error) { return true, nil }
		ws := createWorkspaceViaAPI(t, api, "Revision failure", "")
		prev := b2Preview(t, api, "Agent 1", "Agent 2")
		publications := 0
		packageT5.PublishRename = func(string, string) error { publications++; return nil }
		faults, _ := b2OpFolderFault(t, api.homePath, b2ApplyID, 1, func(rec map[string]any) bool {
			item := b2RecItem(rec, 1)
			return b2RecState(rec) == "applying" && item != nil && item["revision"] != nil
		})

		got := callPackageApply(t, api, prev.StagingId, b2ApplyIDBody(t, ws))
		require.Positive(t, *faults, "T2 of agent 2 was written and its sync failed")
		require.Zero(t, publications, "W2: nothing is published while a revision note is not durable")
		er := requirePackageStatus(t, got, http.StatusInternalServerError, "import_rolled_back")
		require.Equal(t, b2ApplyID, packageDetail(er, "import_id"))
		doc := b2ReadOperation(t, api.homePath, b2ApplyID)
		require.Equal(t, "undone", doc["state"])
		require.Equal(t, []string{"not_added", "not_added"}, b2Outcomes(t, doc))
		b2RequireApplyItemsGone(t, api, ws, doc)

		require.NoError(t, api.recoverImportsBeforeRoster(packageCtx(t)), "a restart right after the failure")
		again := b2ReadOperation(t, api.homePath, b2ApplyID)
		require.Equal(t, "undone", again["state"])
		require.Equal(t, []string{"not_added", "not_added"}, b2Outcomes(t, again))
	})
	t.Run("restart_after_failure", func(t *testing.T) {
		f := b2RecoverySeed(t, 2, 2, 0)
		delete(f.items[1], "revision")
		f.write(t)
		require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), f.itemID(1)+".pending"), "fixture: agent 2's pending exists, its revision never became durable")

		f.boot(t)
		doc := f.read(t)
		require.Equal(t, "undone", doc["state"])
		require.Equal(t, []string{"not_added", "not_added"}, b2Outcomes(t, doc))
		b2RequireGone(t, f, 0)
		b2RequireGone(t, f, 1)
	})
}

// B2-S-122 (T3, D9 row 4), the sync fault after the rename: a note that is not
// durable never stops the import. Agent 2 of 3 is on disk when agent 3's
// publish fails, so the undo withdraws it; when it is the last agent's note
// that fails, the import is done and answers 200. The before-the-rename column
// is B2-S-122 in TestPackagesB2DurableFaultSeamsMissing.
func TestPackagesB2PublishedNoteFailure(t *testing.T) {
	noteFault := func(count int) func(map[string]any) bool {
		return func(rec map[string]any) bool {
			_, committed := rec["committed_at"]
			return b2RecState(rec) == "applying" && !committed && b2RecPublished(rec) == count
		}
	}
	t.Run("agent_2_of_3_then_agent_3_fails", func(t *testing.T) {
		var faults *int
		r := b2RunUndo(t, b2UndoOpts{count: 3, failAt: 3, prepare: func(t *testing.T, r *b2UndoRun) {
			faults, _ = b2OpFolderFault(t, r.api.homePath, b2ApplyID, 0, noteFault(2))
		}})
		require.Positive(t, *faults, "the note of agent 2 was written and its sync failed")
		require.Len(t, r.calls, 3, "T3 never stops the import: all three publications were attempted")
		require.Equal(t, r.calls, r.ids(t), "the publications ran in manifest order")
		requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rolled_back")
		doc := r.doc(t)
		require.Equal(t, "undone", doc["state"])
		require.Equal(t, []string{"removed", "removed", "not_added"}, b2Outcomes(t, doc), "agent 2, on disk without a durable note, is withdrawn and removed")
		for _, id := range r.ids(t) {
			b2RequireAgentGone(t, r.api, r.ws, id)
		}
	})
	t.Run("last_agent", func(t *testing.T) {
		var faults *int
		r := b2RunUndo(t, b2UndoOpts{count: 3, prepare: func(t *testing.T, r *b2UndoRun) {
			faults, _ = b2OpFolderFault(t, r.api.homePath, b2ApplyID, 0, noteFault(3))
		}})
		require.Positive(t, *faults, "the note of the last agent was written and its sync failed")
		require.Equal(t, http.StatusOK, r.got.Code, "the commit point was passed, so the missing note changes nothing; body=%s", r.got.Body)
		doc := r.doc(t)
		require.Equal(t, "done", doc["state"])
		require.Equal(t, []string{"added", "added", "added"}, b2Outcomes(t, doc))
		require.Contains(t, doc, "committed_at")
		for _, id := range r.ids(t) {
			require.FileExists(t, filepath.Join(agentstore.RecordsDir(r.api.homePath), id+".json"))
			require.Contains(t, workspaceTeam(t, r.api.homePath, r.ws), id)
		}
	})
}

// B2-S-123 (T7 and T8, D9 rows 5 and 6), the sync fault after the rename: the
// terminal write fails twice (one write and exactly one retry). The agents were
// added or removed regardless, the staging is released, the next import is
// admitted, and a restart finds the terminal state on disk. The before-the-rename
// column (the recovered result and its warnings) is B2-S-123 and B2-S-123b in
// TestPackagesB2DurableFaultSeamsMissing.
func TestPackagesB2TerminalWriteFailure(t *testing.T) {
	t.Run("done_not_saved", func(t *testing.T) {
		var faults *int
		r := b2RunUndo(t, b2UndoOpts{count: 3, prepare: func(t *testing.T, r *b2UndoRun) {
			faults, _ = b2OpFolderFault(t, r.api.homePath, b2ApplyID, 0, func(rec map[string]any) bool { return b2RecState(rec) == "done" })
		}})
		require.Equal(t, http.StatusOK, r.got.Code, "the commit passed, so a failed T7 cannot undo; body=%s", r.got.Body)
		require.Equal(t, 2, *faults, "T7 is written once and retried exactly once")
		body := b2JSON(t, r.got.Body)
		require.Equal(t, false, body["record_saved"])
		require.Len(t, body["created"], 3)
		wire := r.wire(t)
		require.Equal(t, "done", wire["state"], "the lookup answers the terminal state from memory")
		require.Equal(t, false, wire["record_saved"])
		b2RequireStagingReleased(t, r.api, r.staging)
		other := b2Preview(t, r.api, "Another")
		second := callPackageApply(t, r.api, other.StagingId, b2ApplyBody(t, r.ws, "77777777-7777-4777-8777-777777777777", ""))
		require.Equal(t, http.StatusOK, second.Code, "a second import is admitted: no gate or slot leaked; body=%s", second.Body)
		require.Equal(t, "done", b2ReadOperation(t, r.api.homePath, "77777777-7777-4777-8777-777777777777")["state"])

		require.NoError(t, r.api.recoverImportsBeforeRoster(packageCtx(t)))
		require.Equal(t, "done", r.doc(t)["state"], "after a restart the record on disk reads done")
	})
	t.Run("undone_not_saved", func(t *testing.T) {
		var faults *int
		r := b2RunUndo(t, b2UndoOpts{count: 2, failAt: 2, prepare: func(t *testing.T, r *b2UndoRun) {
			faults, _ = b2OpFolderFault(t, r.api.homePath, b2ApplyID, 0, func(rec map[string]any) bool { return b2RecState(rec) == "undone" })
		}})
		er := requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rolled_back")
		require.Equal(t, "false", packageDetail(er, "record_saved"), "details.record_saved says the record was not saved")
		require.Equal(t, 2, *faults, "T8 is written once and retried exactly once")
		wire := r.wire(t)
		require.Equal(t, "undone", wire["state"])
		require.Equal(t, false, wire["record_saved"])
		b2RequireStagingReleased(t, r.api, r.staging)

		require.NoError(t, r.api.recoverImportsBeforeRoster(packageCtx(t)))
		doc := r.doc(t)
		require.Equal(t, "undone", doc["state"], "after a restart the terminal state is on disk, re-verified")
		require.Equal(t, []string{"removed", "not_added"}, b2Outcomes(t, doc))
		for _, id := range r.ids(t) {
			b2RequireAgentGone(t, r.api, r.ws, id)
		}
	})
}

// B2-S-124 (T6, D9 row 7b): start-up never withdraws without a durable
// undoing. The first start finds an applying record that did not pass the
// commit point (D4 point 7: agents 1-2 published, 3 pending) and its write of
// undoing fails after the rename: nothing is withdrawn, discarded or left, and
// the disk now says undoing. The next fault-free start, from those bytes,
// writes undoing durably and only then undoes. (r7) With agent 1 edited in
// between, start-up leaves it for Finish clean-up, which removes it with its
// work. The before-the-rename column is B2-S-124 in
// TestPackagesB2DurableFaultSeamsMissing.
func TestPackagesB2StartupUndoNeedsDurableUndoing(t *testing.T) {
	for _, variant := range []string{"unused_agents", "agent_edited"} {
		t.Run(variant, func(t *testing.T) {
			f := b2RecoverySeed(t, 3, 3, 2)
			published := []string{f.itemID(0), f.itemID(1)}
			survivors := b2SurvivorImage(t, f, 0, 1)
			faults, stop := b2OpFolderFault(t, f.api.homePath, f.id, 1, func(rec map[string]any) bool { return b2RecState(rec) == "undoing" })

			f.boot(t)
			require.Equal(t, 1, *faults, "T6 was written once and its sync failed")
			require.Equal(t, survivors, b2SurvivorImage(t, f, 0, 1), "no agent was withdrawn, changed or removed from the team")
			require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), f.itemID(2)+".pending"), "nothing was discarded")
			require.DirExists(t, filepath.Join(f.api.homePath, "agents", f.itemID(2)))
			require.Equal(t, "undoing", f.read(t)["state"], "the next start begins from the bytes the failed write left")
			b2RequireListedUnresolved(t, f.api, f.id, "undoing")

			stop()
			if variant == "agent_edited" {
				b2EditPrompt(t, f.api, published[0])
			}
			firstUndoing, withdrawnFirst := false, false
			t.Cleanup(fileutil.SetDirSyncFaultForTest(func(dir string) error {
				if filepath.Clean(dir) != filepath.Dir(b2OperationPath(f.api.homePath, f.id)) || firstUndoing {
					return nil
				}
				if raw, readErr := os.ReadFile(b2OperationPath(f.api.homePath, f.id)); readErr == nil {
					var rec map[string]any
					if json.Unmarshal(raw, &rec) == nil && b2RecState(rec) == "undoing" {
						firstUndoing = true
						for _, id := range published {
							if _, statErr := os.Stat(filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json")); statErr != nil {
								withdrawnFirst = true
							}
						}
					}
				}
				return nil
			}))
			f.boot(t)
			require.True(t, firstUndoing, "undoing was written durably")
			require.False(t, withdrawnFirst, "no agent was withdrawn before that write")

			if variant == "unused_agents" {
				doc := f.read(t)
				require.Equal(t, "undone", doc["state"])
				require.Equal(t, []string{"removed", "removed", "not_added"}, b2Outcomes(t, doc))
				for i := 0; i < 3; i++ {
					b2RequireGone(t, f, i)
				}
				return
			}
			require.Equal(t, "needs_attention", f.read(t)["state"], "start-up never removes an agent that carries work")
			require.Equal(t, []string{"still_present", "removed", "not_added"}, b2Outcomes(t, f.read(t)))
			require.Equal(t, []string{"agent_with_work"}, b2Remaining(b2Wire(t, f.api, f.id), published[0]))
			b2Settle(t, f, "finish")
			doc := f.read(t)
			require.Equal(t, "undone", doc["state"])
			require.Equal(t, []string{"removed", "removed", "not_added"}, b2Outcomes(t, doc))
			undo, ok := b2Wire(t, f.api, f.id)["undo"].(map[string]any)
			require.True(t, ok)
			b2RemovedWork(t, undo, published[0], "changed")
			for i := 0; i < 3; i++ {
				b2RequireGone(t, f, i)
			}
		})
	}
}

// B2-S-124b (D9 row 8): the apply's own undo never withdraws without a durable
// undoing. Agent 1 is published, agent 2's publish fails, and the write of
// undoing fails: agent 1 stays published and still_present (agent), the
// pendings are discarded, and the answer is import_rollback_incomplete. After a
// restart a durable undoing and an undo remove agent 1 (removed, never gone or
// deleted_elsewhere). The fault is the failing directory sync after the rename;
// the before-the-rename column is B2-S-124b in
// TestPackagesB2DurableFaultSeamsMissing.
func TestPackagesB2ApplyUndoNeedsDurableUndoing(t *testing.T) {
	var faults *int
	r := b2RunUndo(t, b2UndoOpts{count: 3, failAt: 2, prepare: func(t *testing.T, r *b2UndoRun) {
		faults, _ = b2OpFolderFault(t, r.api.homePath, b2ApplyID, 1, func(rec map[string]any) bool { return b2RecState(rec) == "undoing" })
	}})
	require.Equal(t, 1, *faults, "the write of undoing was attempted once and its sync failed")
	ids := r.ids(t)
	er := requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rollback_incomplete")
	require.Equal(t, b2ApplyID, packageDetail(er, "import_id"))
	require.FileExists(t, filepath.Join(agentstore.RecordsDir(r.api.homePath), ids[0]+".json"), "agent 1 was not withdrawn")
	require.Contains(t, workspaceTeam(t, r.api.homePath, r.ws), ids[0], "agent 1 is still on the team")
	require.Contains(t, b2Remaining(r.wire(t), ids[0]), "agent", "agent 1 is still_present as a published agent")
	for _, id := range ids[1:] {
		require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(r.api.homePath), id+".pending"), "the pendings are discarded")
		require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(r.api.homePath), id+".json"))
	}

	require.NoError(t, r.api.recoverImportsBeforeRoster(packageCtx(t)))
	doc := r.doc(t)
	require.Equal(t, "undone", doc["state"], "the restart settles the record with a durable undoing and an undo")
	require.Equal(t, []string{"removed", "not_added", "not_added"}, b2Outcomes(t, doc), "agent 1 is removed, not gone and not deleted_elsewhere")
	for _, id := range ids {
		b2RequireAgentGone(t, r.api, r.ws, id)
	}
}

// B2-S-129: staging is never needed by recovery. A record left applying with
// the commit passed (D4 point 9) has its staging folder on disk. A new upload
// runs the staging sweep, which deletes that journal-less folder and leaves the
// operation record byte-identical; a new apply is admitted; the next start
// settles the old record from the record alone (done, a recovered result).
// The spec's first start with T7 failing twice before the rename is emulated by
// not running it: the failure leaves exactly these bytes on disk (the seam is
// B2-S-129 in TestPackagesB2DurableFaultSeamsMissing).
func TestPackagesB2StagingNeverNeededByRecovery(t *testing.T) {
	f := b2RecoverySeed(t, 3, 3, 3)
	packageT5.Reload = func() (bool, error) { return true, nil }
	f.commit(t)
	staging := filepath.Join(f.api.packageStagingBase(), b2String(t, f.doc, "staging_id"))
	require.NoError(t, os.MkdirAll(staging, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(staging, "payload.omnpkg"), []byte("staged bytes"), 0o600))
	record := fileBytes(t, b2OperationPath(f.api.homePath, f.id))

	other := b2Preview(t, f.api, "Another")
	require.NoDirExists(t, staging, "the sweep deleted the journal-less staging folder of the unresolved import")
	require.Equal(t, record, fileBytes(t, b2OperationPath(f.api.homePath, f.id)), "the operation record is byte-identical after the sweep")
	got := callPackageApply(t, f.api, other.StagingId, b2ApplyBody(t, f.ws, "99999999-9999-4999-8999-999999999999", ""))
	require.Equal(t, http.StatusOK, got.Code, "a new apply is admitted (no import_in_progress); body=%s", got.Body)

	f.boot(t)
	doc := f.read(t)
	require.Equal(t, "done", doc["state"], "the next start settles the old record without its staging")
	require.Equal(t, []string{"added", "added", "added"}, b2Outcomes(t, doc))
	result, ok := b2Wire(t, f.api, f.id)["result"].(map[string]any)
	require.True(t, ok, "a done record carries its result")
	require.Equal(t, true, result["recovered"], "the result is labelled recovered")
	require.NoDirExists(t, staging, "no staging folder is present for the old record")
}

// BLOCKED rows: each names the production seam or hook the spec cites and the
// code does not have. They fail loudly, never skip.
func TestPackagesB2DurableFaultSeamsMissing(t *testing.T) {
	rename := "fileutil.WriteFileAtomicSyncDir fault seam on its rename step (the old file stays)"
	for _, tc := range []struct{ scenario, missing string }{
		{"B2-S-070", "a gateway-reachable fault on the directory sync that follows a publish rename (agentstore.PublishPending syncs through its unexported syncDirFn and os.Open, not fileutil.SyncDir)"},
		{"B2-S-120", rename + " for T1: the failure before the rename, the answer import_record_failed and the staging back to ready"},
		{"B2-S-122", rename + " for T3 of agent 2 of 3: the import continues, the later undo withdraws agent 2 from disk, and T3 of the last agent leaves the import done"},
		{"B2-S-123", rename + " for T7 twice and for T8 twice: the recovered result (recovered true, result_inputs, import_recovered, activation pending, no main_chat_pending) and the re-verified undo"},
		{"B2-S-123b", rename + " for two T7 writes: recovered warnings keeping their installed/removed and configured/no longer configured direction"},
		{"B2-S-124", rename + " for T6 at start-up: the disk keeps applying and the next start writes undoing durably"},
		{"B2-S-124b", rename + " for T6 in the apply's own undo: the disk keeps applying and the restart removes agent 1"},
		{"B2-S-129", rename + " for T7 twice at start-up: the record stays applying while the sweep and a new apply run"},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			t.Fatalf("BLOCKED: %s not implemented — required by %s (spec: durable state, \"fault seams on fileutil.WriteFileAtomicSyncDir's rename step and on fileutil.SyncDir\")", tc.missing, tc.scenario)
		})
	}
}
