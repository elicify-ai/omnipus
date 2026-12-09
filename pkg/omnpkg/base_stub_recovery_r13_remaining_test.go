package omnpkg_test

// O3/O4/O6/O7, base J2/J3, W7 and CA166: real startup dispatch and
// checkpoint IO, with actual before-image restores and agent-store edges.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func TestR13Recovery_O3IncompleteResumesOnlyUnfinishedItems(t *testing.T) {
	o, kind, base, j := r13RecoveryFixture(t, omnpkg.JournalRollbackIncomplete, 2, "one", "two")
	j.Items[1].State = omnpkg.ItemStateUndone
	require.NoError(t, os.WriteFile(baseRecoveryPath(o, "two"), []byte("before:two"), 0o600))
	r13SaveJournal(t, o.dir, j)
	rep := omnpkg.RecoverImports(context.Background(), base, o)
	require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{j.StagingID}}, rep, "J3: incomplete reverse intent never finishes forward")
	require.Equal(t, []string{"item:one", "published:r13-agent-two", "published:r13-agent-one"}, o.events, "finished inverse is not repeated")
	require.Equal(t, []string{omnpkg.UndoAutomatic}, kind.policies)
	require.Equal(t, []bool{false}, kind.guards)
	want := append([]omnpkg.JournalItem(nil), j.Items...)
	want[0].State = omnpkg.ItemStateUndone
	r13RequireItemProgress(t, o, want, map[string]string{"one": "before:one", "two": "before:two"})
	r13RequireNoAgents(t, o)
	require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o))
}

func TestR13Recovery_O4ItemsPrecedeEveryAgentPublicationClass(t *testing.T) {
	for _, tc := range []struct {
		name               string
		published, pending []bool
		want               []string
	}{
		{"pending_one", []bool{false}, []bool{true}, []string{"item:one", "leave:r13-agent-one", "pending:r13-agent-one"}},
		{"unpublished_one", []bool{false}, []bool{false}, []string{"item:one", "leave:r13-agent-one", "files:r13-agent-one"}},
		{"half_pending", []bool{true, false}, []bool{false, true}, []string{"item:one", "leave:r13-agent-two", "pending:r13-agent-two", "published:r13-agent-one"}},
		{"half_unpublished", []bool{true, false}, []bool{false, false}, []string{"item:one", "leave:r13-agent-two", "files:r13-agent-two", "published:r13-agent-one"}},
		{"both_pending", []bool{false, false}, []bool{true, true}, []string{"item:one", "leave:r13-agent-two", "pending:r13-agent-two", "leave:r13-agent-one", "pending:r13-agent-one"}},
		{"both_unpublished", []bool{false, false}, []bool{false, false}, []string{"item:one", "leave:r13-agent-two", "files:r13-agent-two", "leave:r13-agent-one", "files:r13-agent-one"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, _, base, j := r13RecoveryFixture(t, omnpkg.JournalStarted, len(tc.published), "one")
			for i, id := range o.ids {
				o.published[id], o.pending[id] = tc.published[i], tc.pending[i]
			}
			rep := omnpkg.RecoverImports(context.Background(), base, o)
			require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{j.StagingID}}, rep)
			require.Equal(t, tc.want, o.events, "J2: item-first, then reverse agent order, using the correct pending/files edge")
			want := append([]omnpkg.JournalItem(nil), j.Items...)
			want[0].State = omnpkg.ItemStateUndone
			r13RequireItemProgress(t, o, want, map[string]string{"one": "before:one"})
			r13RequireNoAgents(t, o)
			require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o))
		})
	}
}

// Deliberately expose only the real store-edge interfaces, never Host.
// This models a missing recovery dependency, not a replacement dispatcher.
type r13NoHostRecoveryOps struct {
	omnpkg.RecoveryOps
	omnpkg.PublishedRemover
	omnpkg.ImportedFilesRemover
}

func TestR13Recovery_O6MissingKindOrHostKeepsMixedJournal(t *testing.T) {
	for _, problem := range []string{"unregistered_kind", "no_host"} {
		t.Run(problem, func(t *testing.T) {
			o, _, base, j := r13RecoveryFixture(t, omnpkg.JournalStarted, 2, "one")
			var ops omnpkg.RecoveryOps = o
			wantError := fmt.Sprintf("item %s is written and these recovery operations carry no Host for the undo of kind %s", j.Items[0].Ref, j.Items[0].Kind)
			if problem == "unregistered_kind" {
				j.Items[0].Kind, j.Items[0].Ref = "r13_missing_kind", "r13_missing_kind:one"
				wantError = `item r13_missing_kind:one: kind "r13_missing_kind" is not registered in this build`
			} else {
				ops = r13NoHostRecoveryOps{o, o, o}
			}
			r13SaveJournal(t, o.dir, j)
			rep := omnpkg.RecoverImports(context.Background(), base, ops)
			require.Equal(t, []string{j.StagingID}, rep.Failed, "J3: dependency failure is retained, never silently skipped")
			require.Empty(t, rep.Finished)
			require.Empty(t, rep.RolledBack)
			require.Len(t, rep.Errors, 1)
			require.EqualError(t, rep.Errors[0], "omnpkg: recovery of staging "+j.StagingID+": "+wantError)
			got, err := omnpkg.ReadJournal(o.dir)
			require.NoError(t, err)
			want := j
			want.State = omnpkg.JournalRollbackIncomplete
			require.Equal(t, want, got, "unchanged items and a durable retryable failure")
			require.Empty(t, o.events, "neither item nor agent inverse may run without its required dependency")
			require.Empty(t, o.queries)
			baseRecoveryAssertFiles(t, o, map[string]string{"one": "imported:one"})
			for _, id := range o.ids {
				require.True(t, o.published[id])
				require.True(t, o.alive[id])
				require.True(t, o.members[id])
			}
			require.Equal(t, []r13RecoveryAudit{{string(omnpkg.JournalRollbackIncomplete), "r13-agent-one,r13-agent-two", j.StagingID, omnpkg.RecoveryFailedMessage, nil}}, o.audits)
		})
	}
}

func TestR13Recovery_O7ProbeFailureRetriesWithoutRepeatingItem(t *testing.T) {
	o, _, base, j := r13RecoveryFixture(t, omnpkg.JournalStarted, 2, "one")
	failure := errors.New("R13 publication read failed")
	o.probeErr, o.probeFailID = failure, o.ids[1]
	first := omnpkg.RecoverImports(context.Background(), base, o)
	require.Equal(t, []string{j.StagingID}, first.Failed)
	require.Empty(t, first.Finished)
	require.Empty(t, first.RolledBack)
	require.Len(t, first.Errors, 1)
	require.ErrorIs(t, first.Errors[0], failure)
	require.Equal(t, []string{"item:one"}, o.events)
	require.Equal(t, o.ids, o.queries)
	got, err := omnpkg.ReadJournal(o.dir)
	require.NoError(t, err)
	want := j
	want.State, want.Items[0].State = omnpkg.JournalRollbackIncomplete, omnpkg.ItemStateUndone
	require.Equal(t, want, got, "completed item survives a later publication-probe failure")
	baseRecoveryAssertFiles(t, o, map[string]string{"one": "before:one"})
	for _, id := range o.ids {
		require.True(t, o.published[id])
		require.True(t, o.alive[id])
	}
	require.Empty(t, o.observations, "failed publication probe cannot reach any agent inverse")
	o.probeErr = nil // Release only the external store fault; no journal repair.
	second := omnpkg.RecoverImports(context.Background(), base, o)
	require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{j.StagingID}}, second)
	require.Equal(t, []string{"item:one", "published:r13-agent-two", "published:r13-agent-one"}, o.events)
	// J3: retry continues the persisted incomplete reverse, no new item inverse.
	r13RequireItemProgressInStates(t, o, []omnpkg.JournalState{omnpkg.JournalRollbackIncomplete, omnpkg.JournalRollbackIncomplete}, want.Items, map[string]string{"one": "before:one"})
	r13RequireNoAgents(t, o)
	require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o))
}

func TestR13Recovery_O7PartialAgentFailureRetriesRemainder(t *testing.T) {
	o, _, base, j := r13RecoveryFixture(t, omnpkg.JournalStarted, 2, "one")
	failure := errors.New("R13 agent removal failed")
	o.removeErr, o.removeFailID = failure, o.ids[0]
	first := omnpkg.RecoverImports(context.Background(), base, o)
	require.Equal(t, []string{j.StagingID}, first.Failed)
	require.Empty(t, first.Finished)
	require.Empty(t, first.RolledBack)
	require.Len(t, first.Errors, 1)
	require.ErrorIs(t, first.Errors[0], failure)
	require.True(t, o.published[o.ids[0]], "failed agent still exists")
	require.False(t, o.published[o.ids[1]], "earlier successful reverse agent step really happened")
	require.False(t, o.alive[o.ids[1]])
	got, err := omnpkg.ReadJournal(o.dir)
	require.NoError(t, err)
	want := j
	want.State, want.Items[0].State = omnpkg.JournalRollbackIncomplete, omnpkg.ItemStateUndone
	require.Equal(t, want, got)
	require.Equal(t, []string{"item:one", "published:r13-agent-two", "published:r13-agent-one"}, o.events)
	require.Len(t, o.observations, 2, "both first-attempt agent inverse edges were reached")
	r13RequireItemProgress(t, o, want.Items, map[string]string{"one": "before:one"})
	o.removeErr = nil
	second := omnpkg.RecoverImports(context.Background(), base, o)
	require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{j.StagingID}}, second)
	require.Equal(t, []string{"item:one", "published:r13-agent-two", "published:r13-agent-one", "leave:r13-agent-two", "files:r13-agent-two", "published:r13-agent-one"}, o.events,
		"retry does not repeat finished item or published removal; it idempotently cleans absent agent's owned files")
	// W7 intent on the first attempt; J3 persisted incomplete on each retry edge.
	r13RequireItemProgressInStates(t, o, []omnpkg.JournalState{
		omnpkg.JournalRollingBack, omnpkg.JournalRollingBack,
		omnpkg.JournalRollbackIncomplete, omnpkg.JournalRollbackIncomplete, omnpkg.JournalRollbackIncomplete,
	}, want.Items, map[string]string{"one": "before:one"})
	r13RequireNoAgents(t, o)
	require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o))
}
