package omnpkg_test

// Oracles: spec-base K5/J3/W7, CA166 and CA169 correcting CA168's O1b condition.
// Mutation executions belong to independent CHECK, never this test author.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func TestR13Recovery_O1CompletionByState(t *testing.T) {
	for _, state := range []omnpkg.JournalState{omnpkg.JournalCommitting, omnpkg.JournalCommitted, omnpkg.JournalStarted} {
		for _, count := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s_%d", state, count), func(t *testing.T) {
				o, kind, base, original := r13RecoveryFixture(t, state, count, "one", "two")
				report := omnpkg.RecoverImports(context.Background(), base, o)
				require.Empty(t, report.Errors)
				require.Empty(t, report.Failed)
				if state != omnpkg.JournalStarted {
					require.Equal(t, []string{original.StagingID}, report.Finished, "CA168 Q1: committing AND committed finish, never undo")
					require.Empty(t, report.RolledBack)
					got, err := omnpkg.ReadJournal(o.dir)
					require.NoError(t, err)
					want := original
					want.State = omnpkg.JournalDone
					require.Equal(t, want, got, "actual done mark preserves every completed item and undo metadata")
					baseRecoveryAssertFiles(t, o, map[string]string{"one": "imported:one", "two": "imported:two"})
					require.Empty(t, kind.probe.calls, "a committed item has no inverse")
					require.Empty(t, o.observations, "no destructive agent edge on forward completion")
					var wantEvents []string
					if count == 1 {
						wantEvents = []string{"join:" + o.ids[0]} // J4's idempotent single-agent rejoin.
					}
					require.Equal(t, wantEvents, o.events)
					for _, id := range o.ids {
						require.True(t, o.published[id])
						require.True(t, o.alive[id])
						require.True(t, o.members[id])
					}
				} else {
					require.Equal(t, []string{original.StagingID}, report.RolledBack, "CA168: same complete items in started must go backwards")
					require.Empty(t, report.Finished)
					wantEvents := []string{"item:two", "item:one"}
					for i := count - 1; i >= 0; i-- {
						wantEvents = append(wantEvents, "published:"+o.ids[i])
					}
					require.Equal(t, wantEvents, o.events)
					wantItems := append([]omnpkg.JournalItem(nil), original.Items...)
					for i := range wantItems {
						wantItems[i].State = omnpkg.ItemStateUndone
					}
					r13RequireItemProgress(t, o, wantItems, map[string]string{"one": "before:one", "two": "before:two"})
					r13RequireNoAgents(t, o)
				}
				require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o), "a next start repeats no completed recovery")
			})
		}
	}
}

func TestR13Recovery_O1bUnpublishedAgentNeverPartlyUndoes(t *testing.T) {
	for _, state := range []omnpkg.JournalState{omnpkg.JournalCommitting, omnpkg.JournalCommitted} {
		for _, count := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s_%d", state, count), func(t *testing.T) {
				o, kind, base, original := r13RecoveryFixture(t, state, count, "one", "two")
				missing := o.ids[count-1]
				o.published[missing], o.members[missing], o.pending[missing] = false, false, true
				report := omnpkg.RecoverImports(context.Background(), base, o)
				if state == omnpkg.JournalCommitted {
					// CA169/K5: committed keeps data. Incomplete committed closing
					// is explicit debt: no Failed/Finished oracle, never destruction.
					r13RequireCommittedNondestruction(t, o, kind, original, report, missing,
						map[string]string{"one": "imported:one", "two": "imported:two"})
					return
				}
				require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{original.StagingID}}, report,
					"CA169/K5: incomplete committing import is fully undone, never only its agents")
				wantEvents := []string{"item:two", "item:one"}
				for i := count - 1; i >= 0; i-- {
					if o.ids[i] == missing {
						wantEvents = append(wantEvents, "leave:"+missing, "pending:"+missing)
					} else {
						wantEvents = append(wantEvents, "published:"+o.ids[i])
					}
				}
				require.Equal(t, wantEvents, o.events)
				want := append([]omnpkg.JournalItem(nil), original.Items...)
				for i := range want {
					want[i].State = omnpkg.ItemStateUndone
				}
				r13RequireItemProgress(t, o, want, map[string]string{"one": "before:one", "two": "before:two"})
				baseRecoveryAssertFiles(t, o, map[string]string{"one": "before:one", "two": "before:two"})
				r13RequireNoAgents(t, o)
				require.Equal(t, []r13RecoveryAudit{{string(omnpkg.JournalRolledBack), strings.Join(o.ids, ","), original.StagingID, omnpkg.RecoveryRolledBackMessage, nil}}, o.audits)
				require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o))
			})
		}
	}
}

func TestR13Recovery_O1bChecksEveryItemBeforeClosing(t *testing.T) {
	for _, problem := range []string{"planned", "unregistered_kind"} {
		for _, state := range []omnpkg.JournalState{omnpkg.JournalCommitting, omnpkg.JournalCommitted} {
			t.Run(string(state)+"_"+problem, func(t *testing.T) {
				o, kind, base, j := r13RecoveryFixture(t, state, 2, "one")
				if problem == "planned" {
					j.Items[0].State = omnpkg.ItemStatePlanned
				} else {
					j.Items[0].Kind, j.Items[0].Ref = "r13_missing_kind", "r13_missing_kind:one"
				}
				r13SaveJournal(t, o.dir, j)
				report := omnpkg.RecoverImports(context.Background(), base, o)
				if state == omnpkg.JournalCommitted {
					// CA169: incomplete committed closing remains debt; K5 still
					// forbids destructive recovery. Do not invent Failed/Finished.
					r13RequireCommittedNondestruction(t, o, kind, j, report, "", map[string]string{"one": "imported:one"})
					return
				}
				if problem == "planned" {
					require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{j.StagingID}}, report, "CA169/K5: incomplete committing rolls back")
					require.Equal(t, []string{"published:r13-agent-two", "published:r13-agent-one"}, o.events)
					require.Empty(t, kind.probe.calls, "P3: planned item is never owned, even when target bytes match")
					r13RequireItemProgress(t, o, j.Items, map[string]string{"one": "imported:one"})
					r13RequireNoAgents(t, o)
					require.Equal(t, []r13RecoveryAudit{{string(omnpkg.JournalRolledBack), strings.Join(o.ids, ","), j.StagingID, omnpkg.RecoveryRolledBackMessage, nil}}, o.audits)
					require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o))
				} else {
					// J3 (spec-base line519), confirmed by CA through lead: a
					// missing inverse kind fails retryably BEFORE any agent undo.
					require.Equal(t, []string{j.StagingID}, report.Failed)
					require.Empty(t, report.Finished)
					require.Empty(t, report.RolledBack)
					require.Len(t, report.Errors, 1)
					require.EqualError(t, report.Errors[0], "omnpkg: recovery of staging "+j.StagingID+": item r13_missing_kind:one: kind \"r13_missing_kind\" is not registered in this build")
					got, err := omnpkg.ReadJournal(o.dir)
					require.NoError(t, err)
					want := j
					want.State = omnpkg.JournalRollbackIncomplete
					require.Equal(t, want, got)
					require.Empty(t, o.events)
					require.Empty(t, o.observations)
					require.Empty(t, o.queries)
					for _, id := range o.ids {
						require.True(t, o.published[id])
						require.True(t, o.alive[id])
						require.True(t, o.members[id])
					}
					require.Equal(t, []r13RecoveryAudit{{string(omnpkg.JournalRollbackIncomplete), strings.Join(o.ids, ","), j.StagingID, omnpkg.RecoveryFailedMessage, nil}}, o.audits)
				}
				baseRecoveryAssertFiles(t, o, map[string]string{"one": "imported:one"})
			})
		}
	}
}

func TestR13Recovery_O2ItemFailureStopsAgentsAndRetries(t *testing.T) {
	o, kind, base, original := r13RecoveryFixture(t, omnpkg.JournalStarted, 2, "one")
	failure := errors.New("r13 store inverse failed")
	kind.undoErr = failure
	first := omnpkg.RecoverImports(context.Background(), base, o)
	require.Equal(t, []string{original.StagingID}, first.Failed)
	require.Empty(t, first.Finished)
	require.Empty(t, first.RolledBack, "J3/M10: failed item inverse must STOP before any agent rollback")
	require.Len(t, first.Errors, 1)
	require.ErrorIs(t, first.Errors[0], failure)
	got, err := omnpkg.ReadJournal(o.dir)
	require.NoError(t, err)
	want := original
	want.State = omnpkg.JournalRollbackIncomplete
	require.Equal(t, want, got, "exact durable failed journal remains for next start")
	require.Equal(t, []string{"item:one"}, o.events, "no agent event after failed item undo")
	require.Empty(t, o.queries, "agent publication cannot decide past a failed item inverse")
	require.Empty(t, o.observations)
	for _, id := range o.ids {
		require.True(t, o.published[id])
		require.True(t, o.members[id])
		require.True(t, o.alive[id])
	}
	baseRecoveryAssertFiles(t, o, map[string]string{"one": "imported:one"})
	require.Equal(t, []r13RecoveryAudit{{string(omnpkg.JournalRollbackIncomplete), strings.Join(o.ids, ","), original.StagingID, omnpkg.RecoveryFailedMessage, nil}}, o.audits)

	// Only the external store fault changes. Actual next-start recovery must
	// retry the item first, then reverse agents, not merely report success.
	kind.undoErr = nil
	second := omnpkg.RecoverImports(context.Background(), base, o)
	require.Empty(t, second.Errors)
	require.Empty(t, second.Failed)
	require.Empty(t, second.Finished)
	require.Equal(t, []string{original.StagingID}, second.RolledBack)
	require.Equal(t, []string{"item:one", "item:one", "published:" + o.ids[1], "published:" + o.ids[0]}, o.events)
	wantItems := append([]omnpkg.JournalItem(nil), original.Items...)
	wantItems[0].State = omnpkg.ItemStateUndone
	r13RequireItemProgress(t, o, wantItems, map[string]string{"one": "before:one"})
	r13RequireNoAgents(t, o)
	require.Len(t, o.audits, 2)
	require.Equal(t, string(omnpkg.JournalRolledBack), o.audits[1].state)
	require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o))
	require.Len(t, o.events, 4, "no completed inverse repeated on third start")
}
