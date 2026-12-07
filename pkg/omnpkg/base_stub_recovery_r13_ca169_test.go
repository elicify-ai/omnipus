package omnpkg_test

// CA169 corrects CA168: incomplete committing reverses all provably owned
// effects; committed data is never destructively recovered. P2/P3 still apply.

import (
	"context"
	"os"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func r13RequireCommittedNondestruction(t *testing.T, o *r13RecoveryOps, kind *r13RecoveryKind, original omnpkg.JournalFile, report omnpkg.RecoveryReport, pendingID string, files map[string]string) {
	t.Helper()
	// CA169 explicitly leaves completion of inconsistent committed inputs as
	// debt. These retained leaves check exact nondestruction, not Failed/Finished.
	require.Empty(t, report.RolledBack, "K5: a committed import is kept")
	require.Empty(t, kind.probe.calls, "committed items have no inverse")
	require.Empty(t, o.observations, "committed agents have no destructive edge")
	baseRecoveryAssertFiles(t, o, files)
	for _, id := range o.ids {
		require.True(t, o.alive[id], "committed agent files remain")
		require.Equal(t, id != pendingID, o.published[id], "original publication state preserved")
		require.Equal(t, id == pendingID, o.pending[id], "original pending state preserved")
		require.Equal(t, id != pendingID, o.members[id], "original membership preserved")
	}
	got, err := omnpkg.ReadJournal(o.dir)
	require.NoError(t, err, "committed journal is not destructively retired as rollback")
	require.NotEqual(t, omnpkg.JournalRolledBack, got.State)
	require.Equal(t, original.Items, got.Items)
}

func TestR13Recovery_O1bCommittingUnpublishedKeepsUnverifiedItem(t *testing.T) {
	o, _, base, j := r13RecoveryFixture(t, omnpkg.JournalCommitting, 2, "one", "kept")
	missing := o.ids[1]
	o.published[missing], o.members[missing], o.pending[missing] = false, false, true
	j.Items[1].State, j.Items[1].Identity = omnpkg.ItemStateApplying, ""
	require.NoError(t, os.WriteFile(baseRecoveryPath(o, "kept"), []byte("other writer bytes"), 0o600))
	r13SaveJournal(t, o.dir, j)
	report := omnpkg.RecoverImports(context.Background(), base, o)
	require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{j.StagingID}}, report, "CA169: incomplete committing goes backwards, not retry forever")
	require.Equal(t, []string{"item:kept", "item:one", "leave:r13-agent-two", "pending:r13-agent-two", "published:r13-agent-one"}, o.events)
	want := append([]omnpkg.JournalItem(nil), j.Items...)
	want[0].State = omnpkg.ItemStateUndone
	want[1].State, want[1].KeptReason = omnpkg.ItemStateKept, omnpkg.UndoKeptUnverifiedItem
	files := map[string]string{"one": "before:one", "kept": "other writer bytes"}
	r13RequireItemProgress(t, o, want, files)
	baseRecoveryAssertFiles(t, o, files)
	r13RequireNoAgents(t, o)
	require.Equal(t, []r13RecoveryAudit{{string(omnpkg.JournalRolledBack), "r13-agent-one,r13-agent-two", j.StagingID, omnpkg.RecoveryRolledBackMessage, []string{"unverified_item:" + j.Items[1].Ref}}}, o.audits, "P2/CA169: kept target reported by exact ref")
	require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o))
}
