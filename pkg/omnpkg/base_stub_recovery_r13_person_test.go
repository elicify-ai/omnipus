package omnpkg_test

// O5 / base J3, U2d-f: recovery consumes persisted person decisions and
// marks. It must not classify again or approve an outside edit on restart.

import (
	"context"
	"os"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// A store inverse only: the production dispatcher selects items and policy,
// supplies the guard and persists progress. The store compares, marks, restores.
type r13PersonRestoreKind struct{ *r13RecoveryKind }

func (k r13PersonRestoreKind) Undo(_ context.Context, h omnpkg.Host, it omnpkg.JournalItem) error {
	j, err := omnpkg.ReadJournal(k.dir)
	require.NoError(k.t, err)
	require.Equal(k.t, omnpkg.JournalRollingBack, j.State)
	require.Equal(k.t, omnpkg.RunOpRecover, h.Run().Op)
	require.Equal(k.t, omnpkg.UndoPerson, h.Run().UndoPolicy, "J3/U2d: never infer automatic on restart")
	*k.events = append(*k.events, "item:"+it.Target)
	k.policies = append(k.policies, h.Run().UndoPolicy)
	k.guards = append(k.guards, h.Run().Guard != nil)
	guard := h.Run().Guard
	require.NotNil(k.t, guard, "U2d: the same person guard must be supplied by the production recovery loop")
	require.Equal(k.t, it.Approved, guard.Approved, "original Approved, not a new capture")
	require.Equal(k.t, j.UndoMarks, guard.Marks, "actual durable own-progress marks")
	raw, err := os.ReadFile(baseRecoveryPath(h, it.Target))
	if err != nil {
		return err
	}
	part := baseRecoveryPart(it.Target)
	if err = omnpkg.CheckUndoParts(guard.Approved, guard.Marks, omnpkg.UndoParts{part: baseRecoveryHash(raw)}, []string{part}); err != nil {
		return err
	}
	before, err := baseRecoveryReadPrivate(h, it.Before)
	if err != nil {
		return err
	}
	if err = guard.Mark(map[string]string{part: baseRecoveryHash(before)}); err != nil {
		return err
	}
	marked, err := omnpkg.ReadJournal(k.dir)
	require.NoError(k.t, err)
	require.Equal(k.t, []string{baseRecoveryHash(before)}, marked.UndoMarks[part], "W7/U2f: mark durable BEFORE store restore")
	if err := os.WriteFile(baseRecoveryPath(h, it.Target), before, 0o600); err != nil {
		return err
	}
	it.State = omnpkg.ItemStateUndone
	return h.Checkpoint(&it)
}

func TestR13Recovery_O5PersonDecisionsApprovedAndMarksSurvive(t *testing.T) {
	for _, state := range []omnpkg.JournalState{omnpkg.JournalRollingBack, omnpkg.JournalRollbackIncomplete} {
		t.Run(string(state), func(t *testing.T) {
			o, baseKind, base, j := r13RecoveryFixture(t, state, 2, "kept", "done", "pending", "outside")
			j.UndoPolicy = omnpkg.UndoPerson
			j.Items[0].State, j.Items[0].KeptReason = omnpkg.ItemStateKept, omnpkg.UndoKeptChangedSinceImport
			j.Items[1].State = omnpkg.ItemStateUndone
			for i := 1; i < len(j.Items); i++ {
				target := j.Items[i].Target
				j.Items[i].Approved = omnpkg.UndoParts{baseRecoveryPart(target): baseRecoveryHash([]byte("imported:" + target))}
			}
			j.UndoMarks = omnpkg.UndoMarks{baseRecoveryPart("done"): []string{baseRecoveryHash([]byte("before:done"))}}
			require.NoError(t, os.WriteFile(baseRecoveryPath(o, "done"), []byte("before:done"), 0o600))
			require.NoError(t, os.WriteFile(baseRecoveryPath(o, "kept"), []byte("outside:kept"), 0o600))
			require.NoError(t, os.WriteFile(baseRecoveryPath(o, "outside"), []byte("outside:unmarked"), 0o600))
			guarded := r13NewGuardedAgentOps(o)
			j.AgentBaselines = guarded.baselines()
			r13SaveJournal(t, o.dir, j)
			omnpkg.BaseStubKindsForTest(t, r13PersonRestoreKind{baseKind})
			rep := omnpkg.RecoverImports(context.Background(), base, guarded)
			require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{j.StagingID}}, rep)
			require.Equal(t, []string{"item:outside", "item:pending", "published:r13-agent-two", "published:r13-agent-one"}, o.events, "persisted kept/done decisions are not dispatched again")
			require.Equal(t, []string{omnpkg.UndoPerson, omnpkg.UndoPerson}, baseKind.policies)
			require.Equal(t, []bool{true, true}, baseKind.guards)
			require.Zero(t, baseKind.probe.checks, "recovery must not run a new Changed/decide pass")
			want := append([]omnpkg.JournalItem(nil), j.Items...)
			want[2].State = omnpkg.ItemStateUndone
			want[3].State, want[3].KeptReason, want[3].Approved = omnpkg.ItemStateKept, omnpkg.UndoKeptChangedDuringUndo, nil
			files := map[string]string{"kept": "outside:kept", "done": "before:done", "pending": "before:pending", "outside": "outside:unmarked"}
			r13RequireItemProgress(t, o, want, files)
			marks := omnpkg.UndoMarks{
				baseRecoveryPart("done"):    []string{baseRecoveryHash([]byte("before:done"))},
				baseRecoveryPart("pending"): []string{baseRecoveryHash([]byte("before:pending"))},
			}
			removalParts := []string{"agent:r13-agent-two/revision", "agent:r13-agent-one/revision"}
			require.Len(t, o.observations, len(removalParts), "ruling 202: one snapshot per planned agent removal")
			for i, obs := range o.observations {
				marks[removalParts[i]] = []string{omnpkg.UndoEndAbsent}
				require.Equal(t, omnpkg.UndoPerson, obs.journal.UndoPolicy)
				require.Equal(t, marks, obs.journal.UndoMarks, "old and new own-progress marks persist, outside edit is never marked")
			}
			r13RequireNoAgents(t, o)
			require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o))
		})
	}
}
