package omnpkg_test

// Oracles: CA166, CA168 as corrected by CA169, spec-base I5/K5, W6/W7,
// U1 and J3. These additions never change existing assertions. The separate
// CHECK instance runs M1/M8 (Present), M2 (W6), and M6 (J3).

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

const r13GapKindType = "r13_gap_leaf"

// A filesystem store edge, not a recovery implementation. Recovery, inverse
// selection, ordering and checkpoint persistence all remain production code.
// beforeUndo observes disk DURING an inverse, before final synchronization.
type r13GapRecoveryKind struct {
	*r13RecoveryKind
	beforeUndo     map[string]omnpkg.JournalFile
	journalReads   []string
	presentTargets []string
}

func (k *r13GapRecoveryKind) Info() omnpkg.KindInfo {
	info := k.r13RecoveryKind.Info()
	info.Type, info.Prefix = r13GapKindType, "omnipus/r13-gap/"
	return info
}

func (k *r13GapRecoveryKind) Present(_ context.Context, h omnpkg.Host, it omnpkg.JournalItem) (bool, error) {
	k.presentTargets = append(k.presentTargets, it.Target)
	_, err := os.Stat(baseRecoveryPath(h, it.Target))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (k *r13GapRecoveryKind) Undo(ctx context.Context, h omnpkg.Host, it omnpkg.JournalItem) error {
	if want, observe := k.beforeUndo[it.Target]; observe {
		got, err := omnpkg.ReadJournal(k.dir)
		require.NoError(k.t, err, "W6 observation reads the actual staging journal")
		require.Equal(k.t, want, got, "W6: previous inverse must be durable BEFORE the next inverse starts")
		k.journalReads = append(k.journalReads, it.Target)
	}
	return k.r13RecoveryKind.Undo(ctx, h, it)
}

func r13GapFixture(t *testing.T, state omnpkg.JournalState, agents int, targets ...string) (*r13RecoveryOps, *r13GapRecoveryKind, string, omnpkg.JournalFile) {
	t.Helper()
	// The old fixture isolates its own kind. Capture the real registry first,
	// then append our store-edge kind to a copy, never replace real kinds.
	registered := append([]omnpkg.ItemKind{}, omnpkg.Kinds()...)
	o, leaf, base, j := r13RecoveryFixture(t, state, agents, targets...)
	kind := &r13GapRecoveryKind{r13RecoveryKind: leaf}
	omnpkg.BaseStubKindsForTest(t, append(registered, kind)...)
	_, skillRegistered := omnpkg.KindOf("skill")
	require.True(t, skillRegistered, "instrument: production kinds remain registered")
	for i := range j.Items {
		j.Items[i].Kind, j.Items[i].Ref = r13GapKindType, r13GapKindType+":"+j.Items[i].Target
	}
	r13SaveJournal(t, o.dir, j)
	return o, kind, base, j
}

func TestR13Recovery_CommittingMissingDiskTargetUndoesInsteadOfKeeping(t *testing.T) {
	for _, state := range []string{omnpkg.ItemStateWritten, omnpkg.ItemStatePublished} {
		for _, agents := range []int{1, 2} {
			for _, present := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s_agents%d_present%t", state, agents, present), func(t *testing.T) {
					o, kind, base, j := r13GapFixture(t, omnpkg.JournalCommitting, agents, "one")
					j.Items[0].State = state
					missing := baseRecoveryItem("missing", state, 40)
					missing.Kind, missing.Ref = r13GapKindType, r13GapKindType+":missing"
					missing.Action, missing.Identity, missing.Before = omnpkg.ItemActionReplace, "", "missing.before"
					j.Items = append(j.Items, missing)
					private, err := omnpkg.OpenDirStore(filepath.Join(o.dir, "private"))
					require.NoError(t, err)
					before, err := private.Create(missing.Before)
					require.NoError(t, err)
					_, err = before.Write([]byte("before:missing"))
					require.NoError(t, err)
					require.NoError(t, before.Close())
					require.NoError(t, private.Close())
					// No deletion is needed to model the crash: the absent target
					// has never been created. Both journal item states are complete.
					if present {
						require.NoError(t, os.WriteFile(baseRecoveryPath(o, "missing"), []byte("imported:missing"), 0o600))
					} else {
						require.NoFileExists(t, baseRecoveryPath(o, "missing"), "instrument: real target is absent despite complete state")
					}
					r13SaveJournal(t, o.dir, j)
					report := omnpkg.RecoverImports(context.Background(), base, o)
					if present {
						require.Equal(t, omnpkg.RecoveryReport{Finished: []string{j.StagingID}}, report, "K5/CA169: complete committing control is kept")
						want := j
						want.State = omnpkg.JournalDone
						got, readErr := omnpkg.ReadJournal(o.dir)
						require.NoError(t, readErr)
						require.Equal(t, want, got)
						baseRecoveryAssertFiles(t, o, map[string]string{"one": "imported:one", "missing": "imported:missing"})
						require.Empty(t, o.observations)
						require.Empty(t, kind.probe.calls)
						message := omnpkg.RecoveryClosedMessage
						var events []string
						if agents == 1 {
							message, events = omnpkg.RecoveryFinishedMessage, []string{"join:" + o.ids[0]}
						}
						require.Equal(t, events, o.events)
						for _, id := range o.ids {
							require.True(t, o.published[id])
							require.True(t, o.alive[id])
							require.True(t, o.members[id])
							require.False(t, o.pending[id])
						}
						require.Equal(t, []r13RecoveryAudit{{string(omnpkg.JournalDone), strings.Join(o.ids, ","), j.StagingID, message, nil}}, o.audits)
					} else {
						require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{j.StagingID}}, report, "CA169 correction 1/K5: false Present means undo, not keep")
						events := []string{"item:missing", "item:one"}
						for i := agents - 1; i >= 0; i-- {
							events = append(events, "published:"+o.ids[i])
						}
						require.Equal(t, events, o.events, "CA166/J2: item inverses precede every agent inverse")
						want := append([]omnpkg.JournalItem(nil), j.Items...)
						for i := range want {
							want[i].State = omnpkg.ItemStateUndone
						}
						files := map[string]string{"one": "before:one", "missing": "before:missing"}
						r13RequireItemProgress(t, o, want, files)
						baseRecoveryAssertFiles(t, o, files)
						r13RequireNoAgents(t, o)
						require.Equal(t, []r13RecoveryAudit{{string(omnpkg.JournalRolledBack), strings.Join(o.ids, ","), j.StagingID, omnpkg.RecoveryRolledBackMessage, nil}}, o.audits)
					}
					require.Equal(t, []string{"one", "missing"}, kind.presentTargets, "I5: engine asks the real disk kind for each complete-state item")
					require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o), "settled import is not repeated")
					require.Len(t, o.audits, 1, "one audit for the recovered import, not one per start")
				})
			}
		}
	}
}

func TestR13Recovery_W6PreviousUndoIsOnDiskBeforeNextInverse(t *testing.T) {
	// J2 runs phase 30 (first) before phase 20 (second). W6 requires that
	// progress on disk while phase 20 is entered, not just at end-of-run sync.
	o, kind, base, j := r13GapFixture(t, omnpkg.JournalStarted, 2, "second", "first")
	intermediate := j
	intermediate.State = omnpkg.JournalRollingBack
	intermediate.Items = append([]omnpkg.JournalItem(nil), j.Items...)
	intermediate.Items[1].State = omnpkg.ItemStateUndone
	kind.beforeUndo = map[string]omnpkg.JournalFile{"second": intermediate}
	report := omnpkg.RecoverImports(context.Background(), base, o)
	require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{j.StagingID}}, report)
	require.Equal(t, []string{"second"}, kind.journalReads, "instrument: second actual inverse checked durable progress")
	require.Equal(t, []string{"item:first", "item:second", "published:r13-agent-two", "published:r13-agent-one"}, o.events)
	want := append([]omnpkg.JournalItem(nil), j.Items...)
	for i := range want {
		want[i].State = omnpkg.ItemStateUndone
	}
	files := map[string]string{"first": "before:first", "second": "before:second"}
	r13RequireItemProgress(t, o, want, files)
	baseRecoveryAssertFiles(t, o, files)
	r13RequireNoAgents(t, o)
	require.Equal(t, []r13RecoveryAudit{{string(omnpkg.JournalRolledBack), strings.Join(o.ids, ","), j.StagingID, omnpkg.RecoveryRolledBackMessage, nil}}, o.audits)
	require.Equal(t, omnpkg.RecoveryReport{}, omnpkg.RecoverImports(context.Background(), base, o))
	require.Equal(t, []string{"second"}, kind.journalReads, "no completed inverse runs again")
}

func TestR13Recovery_J3UnregisteredPlannedKindStopsBeforeAgentUndo(t *testing.T) {
	for _, state := range []omnpkg.JournalState{omnpkg.JournalStarted, omnpkg.JournalRollingBack} {
		t.Run(string(state), func(t *testing.T) {
			o, _, base, j := r13GapFixture(t, state, 2, "one")
			j.Items[0].Kind, j.Items[0].Ref = "r13_unregistered_kind", "r13_unregistered_kind:one"
			j.Items[0].State = omnpkg.ItemStatePlanned
			_, registered := omnpkg.KindOf(j.Items[0].Kind)
			require.False(t, registered, "instrument: the journal really names an absent kind")
			r13SaveJournal(t, o.dir, j)
			report := omnpkg.RecoverImports(context.Background(), base, o)
			// The planned state is deliberate: without the J3 preflight, the
			// undo loop has no live item to reject and would undo the agents.
			// These behavioural assertions precede the secondary error wording.
			require.Empty(t, o.events, "J3/M6: an unregistered journal kind stops BEFORE any agent is undone")
			require.Empty(t, o.observations)
			require.Empty(t, o.queries, "agent publication cannot bypass the missing-kind preflight")
			for _, id := range o.ids {
				require.True(t, o.published[id])
				require.True(t, o.alive[id])
				require.True(t, o.members[id])
				require.False(t, o.pending[id])
			}
			require.Equal(t, []string{j.StagingID}, report.Failed)
			require.Empty(t, report.RolledBack)
			require.Empty(t, report.Finished)
			got, err := omnpkg.ReadJournal(o.dir)
			require.NoError(t, err)
			want := j
			want.State = omnpkg.JournalRollbackIncomplete
			require.Equal(t, want, got, "J3: retryable durable failure retains every item unchanged")
			baseRecoveryAssertFiles(t, o, map[string]string{"one": "imported:one"})
			require.Equal(t, []r13RecoveryAudit{{string(omnpkg.JournalRollbackIncomplete), strings.Join(o.ids, ","), j.StagingID, omnpkg.RecoveryFailedMessage, nil}}, o.audits)
			require.Len(t, report.Errors, 1)
			require.EqualError(t, report.Errors[0], "omnpkg: recovery of staging "+j.StagingID+": item "+j.Items[0].Ref+": kind \""+j.Items[0].Kind+"\" is not registered in this build")
		})
	}
}
