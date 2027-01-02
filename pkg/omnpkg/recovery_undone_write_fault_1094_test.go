package omnpkg_test

// NIT 3 (#1094 review): when recovery cannot write the terminal rolled_back
// journal of a person's Undo, that pass must not report the import as rolled
// back (no rolled_back audit, not in rep.RolledBack); the next start settles
// it and audits rolled_back exactly once.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

type undoneWriteFaultOps1094 struct {
	audits       []string
	auditDetails []string
}

func (o *undoneWriteFaultOps1094) Published(string) (bool, error) { return false, nil }
func (o *undoneWriteFaultOps1094) Leave(string, string) error     { return nil }
func (o *undoneWriteFaultOps1094) Join(string, string) error      { return nil }
func (o *undoneWriteFaultOps1094) DiscardPending(string) error    { return nil }
func (o *undoneWriteFaultOps1094) UnpublishAndDiscard(string) error {
	return nil
}
func (o *undoneWriteFaultOps1094) PendingIDs() ([]string, error) { return nil, nil }
func (o *undoneWriteFaultOps1094) Audit(outcome, _, stagingID, message string, _ []string) {
	o.audits = append(o.audits, outcome+" "+stagingID)
	o.auditDetails = append(o.auditDetails, message)
}

func TestRecoveryPersonUndoJournalWriteFailureSettlesNextStart1094(t *testing.T) {
	base := t.TempDir()
	const staging = "undone-write-fault"
	dir := filepath.Join(base, staging)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	committed := time.Now().UTC().Add(-time.Hour)
	j := omnpkg.JournalFile{
		Version:     omnpkg.JournalVersionItems,
		State:       omnpkg.JournalRollbackIncomplete,
		UndoPolicy:  omnpkg.UndoPerson,
		StagingID:   staging,
		Mode:        "new",
		CommittedAt: &committed,
	}
	require.NoError(t, omnpkg.WriteJournal(dir, j))

	// The durability step fails after the rename, the one failure spot a
	// permission fixture cannot force as root; only the terminal rolled_back
	// write is made to fail.
	fault := errors.New("test: final journal write failed")
	var failed bool
	restore := fileutil.SetDirSyncFaultForTest(func(path string) error {
		if path != dir || failed {
			return nil
		}
		onDisk, err := omnpkg.ReadJournal(dir)
		if err != nil {
			t.Logf("journal not readable at this sync, no fault planted here: %v", err)
			return nil
		}
		if onDisk.State != omnpkg.JournalRolledBack {
			return nil
		}
		failed = true
		return fault
	})

	ops := &undoneWriteFaultOps1094{}
	rep := omnpkg.RecoverImports(context.Background(), base, ops)
	require.True(t, failed, "instrument: the terminal rolled_back journal write really failed")
	assertNoRolledBack1094(t, ops, rep, "the failed pass")
	require.True(t, errors.Is(errors.Join(rep.Errors...), fault), "the failed terminal write is reported as an error")

	// The unfinished state is still on disk for the next start to settle.
	left, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err, "the staging folder still holds its journal")
	require.NotEqual(t, omnpkg.JournalRolledBack, left.State, "a failed terminal write never leaves a terminal rolled_back journal")

	restore()

	second := &undoneWriteFaultOps1094{}
	rep2 := omnpkg.RecoverImports(context.Background(), base, second)
	require.Equal(t, []string{staging}, rep2.RolledBack, "the next start finishes the person's Undo")
	require.Equal(t, []string{"rolled_back " + staging}, second.audits, "the settling pass audits rolled_back exactly once")
	var settled int
	for _, outcome := range append(append([]string{}, ops.audits...), second.audits...) {
		if outcome == "rolled_back "+staging {
			settled++
		}
	}
	require.Equal(t, 1, settled, "rolled_back is audited once across both starts")
	final, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err)
	require.Equal(t, omnpkg.JournalRolledBack, final.State)
	require.Equal(t, omnpkg.UndoPerson, final.UndoPolicy)
}

func assertNoRolledBack1094(t *testing.T, ops *undoneWriteFaultOps1094, rep omnpkg.RecoveryReport, pass string) {
	t.Helper()
	for _, outcome := range ops.audits {
		require.NotContains(t, outcome, "rolled_back", "%s: no rolled_back audit while the terminal write failed", pass)
	}
	require.NotContains(t, rep.RolledBack, "undone-write-fault", "%s: a failed terminal write is not reported as rolled back", pass)
	require.Contains(t, rep.Failed, "undone-write-fault", "%s: the failed pass keeps the import for the next start", pass)
}
