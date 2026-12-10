package omnpkg_test

// CA196 / B8-S-22d, U2a, U2f: real startup recovery of durable person
// decisions. Only the agent-store edge is fake; its supplied check is real.

import (
	"context"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

type r13GuardedAgentCall struct {
	id, revision string
	live         omnpkg.UndoParts
	checkErr     error
}

type r13GuardedAgentOps struct {
	*r13RecoveryOps
	hold         sync.Mutex
	live         map[string]omnpkg.UndoParts
	guarded      []r13GuardedAgentCall
	removeErr    error
	removeFailID string
}

var _ omnpkg.AgentGuardedRemover = (*r13GuardedAgentOps)(nil)

func r13CloneAgentParts(parts omnpkg.UndoParts) omnpkg.UndoParts {
	out := make(omnpkg.UndoParts, len(parts))
	for key, value := range parts {
		out[key] = value
	}
	return out
}

func r13NewGuardedAgentOps(o *r13RecoveryOps) *r13GuardedAgentOps {
	guarded := &r13GuardedAgentOps{r13RecoveryOps: o, live: map[string]omnpkg.UndoParts{}}
	for _, id := range o.ids {
		guarded.live[id] = omnpkg.UndoParts{
			omnpkg.AgentUndoPart(id, "revision"): baseRecoveryHash([]byte("imported-record:" + id)),
		}
	}
	return guarded
}

func (o *r13GuardedAgentOps) baselines() []omnpkg.AgentBaseline {
	out := make([]omnpkg.AgentBaseline, 0, len(o.ids))
	for _, id := range o.ids {
		out = append(out, omnpkg.AgentBaseline{
			NewID: id, SourceID: id, Name: id, Parts: r13CloneAgentParts(o.live[id]),
		})
	}
	return out
}

// A single fake store hold reads live parts, invokes the production callback,
// and removes only on success. It does NOT reimplement the undo comparison.
func (o *r13GuardedAgentOps) RemoveAgentGuarded(id, revision string, check func(omnpkg.UndoParts) error) error {
	o.hold.Lock()
	defer o.hold.Unlock()
	live := r13CloneAgentParts(o.live[id])
	index := len(o.guarded)
	o.guarded = append(o.guarded, r13GuardedAgentCall{id: id, revision: revision, live: live})
	err := check(live)
	o.guarded[index].checkErr = err
	if err != nil {
		return err
	}
	if id == o.removeFailID && o.removeErr != nil {
		return o.removeErr // the revision-checked store edge can refuse without removal
	}
	journal, err := omnpkg.ReadJournal(o.dir)
	if err != nil {
		return err
	}
	for part := range live {
		require.Contains(o.t, journal.UndoMarks[part], omnpkg.UndoEndAbsent, "U2a: own absent mark durable before removal")
	}
	return o.remove("published", id)
}

func TestR13Recovery_S22dAgentLateEditSurvivesRestart(t *testing.T) {
	for _, state := range []omnpkg.JournalState{omnpkg.JournalRollingBack, omnpkg.JournalRollbackIncomplete} {
		for _, change := range []string{"live_part_changed", "revision_conflict", "unedited_control"} {
			t.Run(string(state)+"/"+change, func(t *testing.T) {
				r13AgentRestartCase(t, state, change)
			})
		}
	}
}

func r13AgentRestartCase(t *testing.T, state omnpkg.JournalState, change string) {
	t.Helper()
	store, _, base, journal := r13RecoveryFixture(t, state, 2)
	ops := r13NewGuardedAgentOps(store)
	id, control := store.ids[1], store.ids[0]
	revision := omnpkg.AgentUndoPart(id, "revision")
	session := omnpkg.AgentUndoPart(id, omnpkg.WorkspaceSessionPart+"agent-chat")
	ops.live[id][session] = baseRecoveryHash([]byte("chat at decision"))
	journal.UndoPolicy, journal.AgentBaselines = omnpkg.UndoPerson, ops.baselines()
	approved := r13CloneAgentParts(journal.AgentBaselines[1].Parts)
	require.Equal(t, approved, ops.live[id], "instrument: original decision approved exactly the live parts")
	r13SaveJournal(t, store.dir, journal)

	// The durable decision remains unchanged. This agent's own session can
	// change without changing its record revision: only CheckAgentUndo sees it.
	if change == "live_part_changed" {
		ops.live[id][session] = baseRecoveryHash([]byte("person continued chat after decision"))
		require.NotEqual(t, approved[session], ops.live[id][session])
	}
	if change == "revision_conflict" {
		ops.removeErr, ops.removeFailID = agentstore.ErrRevisionConflict, id
	}
	liveAtRestart := r13CloneAgentParts(ops.live[id])
	// Fresh operations object: no in-memory decision is passed to recovery.
	boot := &r13GuardedAgentOps{r13RecoveryOps: store, live: ops.live, removeErr: ops.removeErr, removeFailID: ops.removeFailID}
	report := omnpkg.RecoverImports(context.Background(), base, boot)
	require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{journal.StagingID}}, report)
	require.Len(t, boot.guarded, 2, "instrument: recovery guarded the changed agent and unchanged control")
	require.Equal(t, id, boot.guarded[0].id)
	require.Equal(t, approved[revision], boot.guarded[0].revision, "pass the approved revision, not a fresh approval")
	require.Equal(t, liveAtRestart, boot.guarded[0].live)
	require.Equal(t, control, boot.guarded[1].id)
	controlRevision := omnpkg.AgentUndoPart(control, "revision")
	require.Equal(t, journal.AgentBaselines[0].Parts[controlRevision], boot.guarded[1].revision)
	require.Equal(t, journal.AgentBaselines[0].Parts, boot.guarded[1].live)
	require.NoError(t, boot.guarded[1].checkErr)
	require.False(t, store.published[control], "S-22d: the unchanged agent still finishes undo")
	require.False(t, store.pending[control])
	require.False(t, store.alive[control])
	require.False(t, store.members[control])
	require.NotEmpty(t, store.observations)
	// Completed rollback retires staging. Observe the actual durable journal
	// at the later unchanged agent's removal edge, before terminal cleanup.
	saved := store.observations[len(store.observations)-1].journal
	require.Contains(t, []omnpkg.JournalState{omnpkg.JournalRollingBack, omnpkg.JournalRollbackIncomplete}, saved.State, "W7: durable reverse intent precedes agent removal")
	require.Equal(t, omnpkg.UndoPerson, saved.UndoPolicy)
	require.Equal(t, journal.AgentBaselines, saved.AgentBaselines, "restart never approves the later state")

	wantMarks := omnpkg.UndoMarks{controlRevision: []string{omnpkg.UndoEndAbsent}}
	if change != "live_part_changed" {
		wantMarks[revision], wantMarks[session] = []string{omnpkg.UndoEndAbsent}, []string{omnpkg.UndoEndAbsent}
	}
	require.Equal(t, wantMarks, saved.UndoMarks, "U2a: rejected check marks no subject part; successful checks mark before the store edge")
	var leftovers []string
	if change == "unedited_control" {
		require.NoError(t, boot.guarded[0].checkErr)
		require.Equal(t, []string{"published:" + id, "published:" + control}, store.events)
		r13RequireNoAgents(t, store)
		require.Empty(t, saved.Items)
	} else {
		if change == "live_part_changed" {
			require.ErrorIs(t, boot.guarded[0].checkErr, omnpkg.ErrChangedSinceApproval)
			require.ErrorContains(t, boot.guarded[0].checkErr, session, "U2f: refusal identifies the later edited part")
		} else {
			require.NoError(t, boot.guarded[0].checkErr, "instrument: conflict came from the revision-checked store edge")
		}
		require.Equal(t, []string{"published:" + control}, store.events, "S-22d: only the unchanged agent is removed")
		require.True(t, store.published[id])
		require.True(t, store.alive[id])
		require.True(t, store.members[id])
		require.Equal(t, liveAtRestart, boot.live[id], "S-22d: all later agent state survives")
		require.Equal(t, []omnpkg.JournalItem{{Ref: "agent:" + id, Kind: omnpkg.ElementTypeAgent, Target: id,
			Action: omnpkg.ItemActionAdd, State: omnpkg.ItemStateKept, KeptReason: omnpkg.UndoKeptChangedDuringUndo}}, saved.Items)
		leftovers = []string{"changed_during_undo:agent:" + id}
	}
	require.Equal(t, leftovers, omnpkg.RecoveryLeftovers(saved.Items))
	require.Equal(t, []r13RecoveryAudit{{state: "rolled_back", agents: control + "," + id, staging: journal.StagingID,
		message: omnpkg.RecoveryRolledBackMessage, leftovers: leftovers}}, store.audits)
	require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, boot))
	require.Len(t, boot.guarded, 2, "terminal replay makes no second removal attempt")
}

func TestR13Recovery_S22dWorkspaceCascadeSessionMarkAllowsAgentRemoval(t *testing.T) {
	for _, state := range []omnpkg.JournalState{omnpkg.JournalRollingBack, omnpkg.JournalRollbackIncomplete} {
		t.Run(string(state), func(t *testing.T) {
			store, _, base, journal := r13RecoveryFixture(t, state, 1)
			ops := r13NewGuardedAgentOps(store)
			id := store.ids[0]
			revision := omnpkg.AgentUndoPart(id, "revision")
			workspaceSession := omnpkg.WorkspaceSessionPart + "cascade-chat"
			agentSession := omnpkg.AgentUndoPart(id, workspaceSession)
			ops.live[id][agentSession] = baseRecoveryHash([]byte("session before workspace cascade"))
			journal.UndoPolicy, journal.AgentBaselines = omnpkg.UndoPerson, ops.baselines()
			journal.UndoMarks = omnpkg.UndoMarks{workspaceSession: []string{omnpkg.UndoEndAbsent}}
			r13SaveJournal(t, store.dir, journal)
			// The cascade's already-completed removal, not a new person edit.
			liveAfterCascade := omnpkg.UndoParts{revision: ops.live[id][revision]}
			boot := &r13GuardedAgentOps{r13RecoveryOps: store, live: map[string]omnpkg.UndoParts{id: liveAfterCascade}}
			report := omnpkg.RecoverImports(context.Background(), base, boot)
			require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{journal.StagingID}}, report)
			require.Len(t, boot.guarded, 1)
			require.Equal(t, journal.AgentBaselines[0].Parts[revision], boot.guarded[0].revision)
			require.Equal(t, liveAfterCascade, boot.guarded[0].live)
			require.NoError(t, boot.guarded[0].checkErr, "U2f: workspace's own absent session mark permits the agent inverse")
			require.Equal(t, []string{"published:" + id}, store.events)
			r13RequireNoAgents(t, store)
			require.Len(t, store.observations, 1, "instrument: read durable progress before terminal staging retirement")
			saved := store.observations[0].journal
			require.Contains(t, []omnpkg.JournalState{omnpkg.JournalRollingBack, omnpkg.JournalRollbackIncomplete}, saved.State, "W7: durable reverse intent precedes agent removal")
			require.Equal(t, omnpkg.UndoPerson, saved.UndoPolicy)
			require.Empty(t, saved.Items, "own session removal never creates a kept agent")
			require.Equal(t, journal.AgentBaselines, saved.AgentBaselines)
			require.Equal(t, omnpkg.UndoMarks{workspaceSession: []string{omnpkg.UndoEndAbsent}, revision: []string{omnpkg.UndoEndAbsent}}, saved.UndoMarks)
			require.Empty(t, omnpkg.RecoveryLeftovers(saved.Items))
			require.Equal(t, []r13RecoveryAudit{{state: "rolled_back", agents: id, staging: journal.StagingID,
				message: omnpkg.RecoveryRolledBackMessage}}, store.audits)
		})
	}
}
