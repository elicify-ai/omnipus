package omnpkg_test

// O8/O9 / CA104 second half, CA105/109 and base P2/J3: reach the real
// RecoverImports dispatcher with agents, not merely the direct undoItems helper.

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// A real persistence edge: saves only the kind-supplied item in the actual
// journal. It never writes ImportLoop.items or chooses an expected outcome.
// Dropping undoItemHost.Checkpoint's copy must still lose the kept decision
// when the production loop next checkpoints/settles; that is the O9 mutant.
type r13CheckpointRecoveryOps struct {
	*r13RecoveryOps
	checkpointed []omnpkg.JournalItem
}

func (o *r13CheckpointRecoveryOps) Checkpoint(it *omnpkg.JournalItem) error {
	if it == nil {
		return fmt.Errorf("R13 recovery checkpoint received nil item")
	}
	j, err := omnpkg.ReadJournal(o.dir)
	if err != nil {
		return err
	}
	for i := range j.Items {
		if j.Items[i].Ref == it.Ref && j.Items[i].Phase == it.Phase {
			j.Items[i] = *it
			if err := omnpkg.WriteJournal(o.dir, j); err != nil {
				return err
			}
			o.checkpointed = append(o.checkpointed, *it)
			return nil
		}
	}
	return fmt.Errorf("R13 recovery checkpoint names no item %s/%d", it.Ref, it.Phase)
}

func TestR13Recovery_O8PersistedKeptMixedItemReachesAudit(t *testing.T) {
	o, _, base, j := r13RecoveryFixture(t, omnpkg.JournalRollbackIncomplete, 2, "kept")
	j.Items[0].State, j.Items[0].KeptReason = omnpkg.ItemStateKept, omnpkg.UndoKeptUnverifiedItem
	require.NoError(t, os.WriteFile(baseRecoveryPath(o, "kept"), []byte("other writer bytes"), 0o600))
	r13SaveJournal(t, o.dir, j)
	rep := omnpkg.RecoverImports(context.Background(), base, o)
	require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{j.StagingID}}, rep)
	require.Equal(t, []string{"published:r13-agent-two", "published:r13-agent-one"}, o.events, "persisted kept decision has no kind inverse")
	// No item inverse is needed, so no artificial rolling_back checkpoint
	// is required. The durable kept state and bytes must precede every agent.
	for _, obs := range o.observations {
		require.Equal(t, j.Items, obs.journal.Items)
		require.Equal(t, map[string]string{"kept": "other writer bytes"}, obs.files)
	}
	baseRecoveryAssertFiles(t, o, map[string]string{"kept": "other writer bytes"})
	require.Equal(t, []r13RecoveryAudit{{string(omnpkg.JournalRolledBack), "r13-agent-one,r13-agent-two", j.StagingID, omnpkg.RecoveryRolledBackMessage, []string{"unverified_item:" + j.Items[0].Ref}}}, o.audits,
		"CA105/109: the actual mixed-journal audit receives the exact kept-item name")
	r13RequireNoAgents(t, o)
	require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o))
	require.Len(t, o.audits, 1, "a later startup never duplicates the settled import's audit")
}

func TestR13Recovery_O9ApplyingKeptNilThroughStartup(t *testing.T) {
	for _, lowerCheckpoint := range []bool{false, true} {
		name := "single_item"
		targets := []string{"kept"}
		if lowerCheckpoint {
			name, targets = "later_loop_checkpoint", []string{"one", "kept"}
		}
		t.Run(name, func(t *testing.T) {
			o, kind, base, j := r13RecoveryFixture(t, omnpkg.JournalStarted, 2, targets...)
			last := len(j.Items) - 1
			j.Items[last].State, j.Items[last].Identity = omnpkg.ItemStateApplying, ""
			require.NoError(t, os.WriteFile(baseRecoveryPath(o, "kept"), []byte("other writer bytes"), 0o600))
			r13SaveJournal(t, o.dir, j)
			durable := &r13CheckpointRecoveryOps{r13RecoveryOps: o}
			rep := omnpkg.RecoverImports(context.Background(), base, durable)
			require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{j.StagingID}}, rep, "CA104: checkpoint kept + nil is success, never an inverse failure")
			wantEvents := []string{"item:kept"}
			want := append([]omnpkg.JournalItem(nil), j.Items...)
			want[last].State, want[last].KeptReason = omnpkg.ItemStateKept, omnpkg.UndoKeptUnverifiedItem
			files := map[string]string{"kept": "other writer bytes"}
			if lowerCheckpoint {
				wantEvents = append(wantEvents, "item:one")
				want[0].State = omnpkg.ItemStateUndone
				files["one"] = "before:one"
			}
			wantEvents = append(wantEvents, "published:r13-agent-two", "published:r13-agent-one")
			require.Equal(t, wantEvents, o.events, "actual dispatcher reaches the applying kind before agents")
			require.Len(t, durable.checkpointed, len(targets), "instrument: every actual store inverse checkpoint completed")
			require.Equal(t, want[last], durable.checkpointed[0], "kind returned the exact kept item then nil")
			require.Equal(t, omnpkg.UndoAutomatic, kind.policies[0])
			r13RequireItemProgress(t, o, want, files)
			baseRecoveryAssertFiles(t, o, files)
			require.Equal(t, []r13RecoveryAudit{{string(omnpkg.JournalRolledBack), "r13-agent-one,r13-agent-two", j.StagingID, omnpkg.RecoveryRolledBackMessage, []string{"unverified_item:" + j.Items[last].Ref}}}, o.audits,
				"P2/CA104/105: startup preserves kept in its own final journal snapshot AND audit, not merely the Host's earlier checkpoint")
			r13RequireNoAgents(t, o)
			require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, durable))
		})
	}
}
