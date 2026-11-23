package gateway

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/stretchr/testify/require"
)

// not-wire-format: bookkeeping of one watched apply (test only).
type b2DurableRun struct {
	run  *b2UndoRun
	id1  string
	log  *b2SyncLog
	stop func()
}

// b2DurableApply runs a 2-agent import that fails at agent 2 with agent 1
// unused (D3 row 1), watched by the recording seam from the moment the undo
// begins: the seam is armed in agent 2's PublishRename, before its rename. With
// failFirst the first strict sync that follows the point's change fails once.
func b2DurableApply(t *testing.T, p b2DirPoint, failFirst bool) *b2DurableRun {
	t.Helper()
	d := &b2DurableRun{}
	armed := false
	probe := func(dir string) bool {
		if !armed {
			return false
		}
		home, ws := d.run.api.homePath, d.run.ws
		return dir == p.dir(home, ws, d.id1) && p.visible(home, ws, d.id1)
	}
	d.run = b2RunUndo(t, b2UndoOpts{count: 2, failAt: 2,
		prepare: func(t *testing.T, r *b2UndoRun) {
			d.run = r
			if p.graph == "foreign" {
				b2DelegationRecord(t, r.api.homePath, r.ws, "valid")
			}
			d.log, d.stop = b2SyncSeam(t, r.api.homePath, b2ApplyID, probe, failFirst)
		},
		hook: func(_ *testing.T, _ *b2UndoRun, published []string) {
			d.id1 = published[0]
			d.log.mark()
			armed = true
		}})
	return d
}

// b2Leftovers lists, sorted, the leftovers kinds a committed needs_attention
// record reports for agent id.
func b2Leftovers(wire map[string]any, id string) []string {
	rows, _ := wire["leftovers"].([]any)
	out := []string{}
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		if row["new_id"] == id {
			what, _ := row["what"].(string)
			out = append(out, what)
		}
	}
	sort.Strings(out)
	return out
}

// B2-S-139 (apply's undo, then restart; RED for R5-MAJ-004): with the strict
// sync of each directory DB2-34 requires failed in turn, once, right after the
// change it follows, the record reads needs_attention (never undone) with
// agent 1 still_present, naming the artifact of that directory. A restart with
// no fault then ends undone, and before it writes undone it syncs every
// required directory again, without error, although the filesystem already
// shows every change.
func TestPackagesB2RemovalsAreDurableBeforeTerminalRecord(t *testing.T) {
	for _, p := range b2DirPoints() {
		t.Run(p.name, func(t *testing.T) {
			d := b2DurableApply(t, p, true)
			r := d.run
			require.Equal(t, 1, d.log.failures(), "the strict directory sync that follows the change was failed once")
			er := requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rollback_incomplete")
			require.Equal(t, b2ApplyID, packageDetail(er, "import_id"))
			doc := r.doc(t)
			require.Equal(t, "needs_attention", doc["state"], "a removal whose directory was not synced never reads undone")
			require.Equal(t, []string{"still_present", "not_added"}, b2Outcomes(t, doc))
			remaining := b2Remaining(r.wire(t), d.id1)
			require.Len(t, remaining, 1, "agent 1 is listed once, naming the artifact whose directory was not synced")
			require.Contains(t, p.what, remaining[0], "the artifact of the directory that could not be synced")

			d.stop()
			again, restore := b2SyncSeam(t, r.api.homePath, b2ApplyID, nil, false)
			require.NoError(t, r.api.recoverImportsBeforeRoster(packageCtx(t)))
			restore()
			settled := r.doc(t)
			require.Equal(t, "undone", settled["state"], "the fault-free restart ends undone")
			outcomes := b2Outcomes(t, settled)
			// Spec gap D13: DB2-30 names removed and gone for an item found absent by a later run.
			require.Contains(t, []string{"removed", "gone"}, outcomes[0], "agent 1 has nothing left")
			require.Equal(t, "not_added", outcomes[1])
			b2RequireAgentGone(t, r.api, r.ws, d.id1)
			b2RequireDirsSyncedBeforeRecord(t, again.snapshot(), "undone", b2RequiredDirs(t, r.api.homePath, r.ws))
		})
	}
}

// B2-S-139 control: with no fault, the strict sync that follows each change
// is made and returns before the undone record is written, and every required
// directory is synced before it (the recording seam's log, never a kill).
func TestPackagesB2RemovalSyncsPrecedeTerminalRecordWithoutFault(t *testing.T) {
	for _, p := range b2DirPoints() {
		t.Run(p.name, func(t *testing.T) {
			d := b2DurableApply(t, p, false)
			r := d.run
			requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rolled_back")
			require.Equal(t, "undone", r.doc(t)["state"])
			events := d.log.snapshot()
			undone := b2FirstRecord(events, "undone")
			require.GreaterOrEqual(t, undone, 0, "the undo wrote its terminal record")
			hit := b2FirstHit(events)
			require.GreaterOrEqual(t, hit, 0, "the strict sync that follows the change was made")
			require.Less(t, hit, undone, "and returned before the terminal record was written")
			b2RequireDirsSyncedBeforeRecord(t, events, "undone", b2RequiredDirs(t, r.api.homePath, r.ws))
		})
	}
}

// B2-S-139 (Forward): the same ordering for the missing-branch removals of a
// committed import, on B2-S-126's fixture (agent 2's record file removed by a
// person; its team entry, self-row, owned files and folder remain). A failed
// strict sync makes the committed record needs_attention with agent 2 listed in
// leftovers; the next start ends done (agent 2 deleted_elsewhere) after syncing
// every required directory again.
func TestPackagesB2ForwardRemovalsAreDurableBeforeDone(t *testing.T) {
	forward := map[string]bool{"home_agents_after_folder_removal": true, "agent_folder_after_owned_files": true,
		"workspaces_after_core_team": true, "delegation_after_rewrite": true}
	for _, p := range b2DirPoints() {
		if !forward[p.name] {
			continue
		}
		t.Run(p.name, func(t *testing.T) {
			f := b2RecoverySeed(t, 3, 3, 3)
			f.commit(t)
			home, id := f.api.homePath, f.itemID(1)
			require.NoError(t, os.Remove(filepath.Join(agentstore.RecordsDir(home), id+".json")))
			probe := func(dir string) bool { return dir == p.dir(home, f.ws, id) && p.visible(home, f.ws, id) }
			log, stop := b2SyncSeam(t, home, f.id, probe, true)

			f.boot(t)
			require.Equal(t, 1, log.failures(), "the strict directory sync that follows the change was failed once")
			doc := f.read(t)
			require.Equal(t, "needs_attention", doc["state"], "a leftover whose directory was not synced is still a leftover")
			require.Equal(t, []string{"added", "still_present", "added"}, b2Outcomes(t, doc))
			wire := b2Wire(t, f.api, f.id)
			require.Equal(t, true, wire["committed"], "the committed form of needs_attention")
			require.Nil(t, wire["undo"], "a committed record never undoes")
			leftover := b2Leftovers(wire, id)
			require.Len(t, leftover, 1, "agent 2 is listed once, naming the artifact whose directory was not synced")
			require.Contains(t, p.what, leftover[0])

			stop()
			again, restore := b2SyncSeam(t, home, f.id, nil, false)
			f.boot(t)
			restore()
			settled := f.read(t)
			require.Equal(t, "done", settled["state"], "the fault-free restart finishes the import")
			require.Equal(t, []string{"added", "deleted_elsewhere", "added"}, b2Outcomes(t, settled))
			b2RequireGone(t, f, 1)
			b2RequireDirsSyncedBeforeRecord(t, again.snapshot(), "done", b2RequiredDirs(t, home, f.ws))
		})
	}
}
