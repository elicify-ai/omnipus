package omnpkg_test

// BASE DONE item 4, W1 and S9 J3; spec-base.md:454,516,755,811.
// This small leaf can be carried to BE1's exact pre-fix base independently of
// the larger six-kind journey. It tests recovery, not a test-owned recovery loop.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func TestBaseStubKindEndToEndRecoveryNoAgent(t *testing.T) {
	t.Logf("execution: HEAVY_SLOT=%s; spec=BASE DONE item 4 / W1 / no-agent journal", os.Getenv("HEAVY_SLOT"))
	t.Run("W1_planned_item_only_journal_is_valid", func(t *testing.T) {
		// Use a registered kind, so rejection cannot be excused as an unknown
		// adapter. Nothing was written; W1's planned item owns no live state.
		_, registered := omnpkg.KindOf("skill")
		require.True(t, registered, "positive control: skill is registered")
		base := t.TempDir()
		const stagingID = "base-gate-no-agent"
		dir := filepath.Join(base, stagingID)
		require.NoError(t, os.MkdirAll(dir, 0o700))
		j := omnpkg.JournalFile{
			Version: 2, State: omnpkg.JournalStarted, StagingID: stagingID,
			Mode: "new", UndoPolicy: omnpkg.UndoAutomatic,
			Items: []omnpkg.JournalItem{{
				Ref: "skill:base-gate-unwritten", Kind: "skill", Target: "base-gate-unwritten",
				Action: "add", State: "planned", Phase: 10,
				Identity: "base-gate-no-agent-minted", Fingerprint: "planned-content",
			}},
		}
		require.Empty(t, j.IDs(), "the specimen must name no agent")
		require.NoError(t, omnpkg.WriteJournal(dir, j))
		reopened, err := omnpkg.ReadJournal(dir)
		require.NoError(t, err)
		require.Equal(t, j, reopened, "instrument control: real durable item-only journal")
		ops := &baseGateNoAgentRecoveryOps{fakeHost: newFakeHost(t)}
		report := omnpkg.RecoverImports(context.Background(), base, ops)
		if len(report.Errors) != 0 || len(report.Failed) != 0 {
			t.Fatalf("BLOCKED: item-only startup recovery not implemented — required by spec-base.md:755,811 (W1); want RolledBack=[%s] Failed=[] Errors=[]; got RolledBack=%v Failed=%v Errors=%v", stagingID, report.RolledBack, report.Failed, report.Errors)
		}
		require.Equal(t, []string{stagingID}, report.RolledBack, "W1 must settle backwards, without requiring an agent")
		require.Empty(t, report.Finished, "started is not committing or committed")
		require.Empty(t, ops.calls, "a planned item-only journal cannot mutate an agent")
		again := omnpkg.RecoverImports(context.Background(), base, ops)
		require.Empty(t, again.Errors)
		require.Empty(t, again.Failed)
		require.Empty(t, again.Finished)
		require.Empty(t, again.RolledBack, "recovery is idempotent on a second start")
		require.Empty(t, ops.calls)
	})
}

type baseGateNoAgentRecoveryOps struct {
	*fakeHost
	calls []string
}

func (o *baseGateNoAgentRecoveryOps) unexpected(call string) error {
	o.calls = append(o.calls, call)
	return fmt.Errorf("BASE DONE: unexpected agent mutation/query %s", call)
}
func (o *baseGateNoAgentRecoveryOps) Published(id string) (bool, error) {
	return false, o.unexpected("published:" + id)
}
func (o *baseGateNoAgentRecoveryOps) Leave(ws, id string) error {
	return o.unexpected("leave:" + ws + ":" + id)
}
func (o *baseGateNoAgentRecoveryOps) Join(ws, id string) error {
	return o.unexpected("join:" + ws + ":" + id)
}
func (o *baseGateNoAgentRecoveryOps) DiscardPending(id string) error {
	return o.unexpected("discard:" + id)
}
func (o *baseGateNoAgentRecoveryOps) UnpublishAndDiscard(id string) error {
	return o.unexpected("unpublish:" + id)
}
func (o *baseGateNoAgentRecoveryOps) PendingIDs() ([]string, error)       { return nil, nil }
func (o *baseGateNoAgentRecoveryOps) Audit(_, _, _, _ string, _ []string) {}
