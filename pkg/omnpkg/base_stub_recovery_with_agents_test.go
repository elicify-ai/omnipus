package omnpkg_test

// CA166 / base W2-W9: mixed journals must use real item recovery before
// agent rollback. The fixture kind is one store inverse, not recovery logic.
// Real RecoverImports, journal IO, private images and ImportLoop stay intact.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

type b8R9RecoveryKind struct {
	baseRecoveryKind
	t      *testing.T
	dir    string
	events *[]string
}

func (k b8R9RecoveryKind) Undo(ctx context.Context, h omnpkg.Host, item omnpkg.JournalItem) error {
	journal, err := omnpkg.ReadJournal(k.dir)
	require.NoError(k.t, err)
	require.Equal(k.t, omnpkg.JournalRollingBack, journal.State, "reverse intent must be durable before the first inverse")
	require.Equal(k.t, omnpkg.RunOpRecover, h.Run().Op)
	require.Equal(k.t, omnpkg.UndoAutomatic, h.Run().UndoPolicy)
	*k.events = append(*k.events, "item:"+item.Target)
	return k.baseRecoveryKind.Undo(ctx, h, item)
}

type b8R9RecoveryAudit struct {
	state, agents, staging, message string
	leftovers                       []string
}

type b8R9RecoveryOps struct {
	*fakeHost
	t         *testing.T
	dir, ws   string
	ids       []string
	published map[string]bool
	members   map[string]bool
	wantItems []omnpkg.JournalItem
	events    []string
	joins     []string
	audits    []b8R9RecoveryAudit
}

func (o *b8R9RecoveryOps) Published(id string) (bool, error) {
	_, known := o.published[id]
	require.True(o.t, known, "publication query must name an imported agent")
	return o.published[id], nil
}

func (o *b8R9RecoveryOps) Leave(ws, id string) error {
	require.Equal(o.t, o.ws, ws)
	o.assertItemsUndone()
	o.members[id] = false
	return nil
}

func (o *b8R9RecoveryOps) Join(ws, id string) error {
	require.Equal(o.t, o.ws, ws)
	o.joins = append(o.joins, ws+":"+id)
	o.members[id] = true
	return nil
}

func (o *b8R9RecoveryOps) discard(id string) error {
	_, known := o.published[id]
	require.True(o.t, known, "agent rollback must name an imported agent")
	o.assertItemsUndone()
	o.events = append(o.events, "agent:"+id)
	o.published[id], o.members[id] = false, false
	return nil
}

func (o *b8R9RecoveryOps) DiscardPending(id string) error      { return o.discard(id) }
func (o *b8R9RecoveryOps) UnpublishAndDiscard(id string) error { return o.discard(id) }
func (o *b8R9RecoveryOps) RemovePublished(id string) error     { return o.discard(id) }
func (*b8R9RecoveryOps) PendingIDs() ([]string, error)         { return nil, nil }

func (o *b8R9RecoveryOps) Audit(state, agents, staging, message string, leftovers []string) {
	o.audits = append(o.audits, b8R9RecoveryAudit{state, agents, staging, message, append([]string(nil), leftovers...)})
}

func (o *b8R9RecoveryOps) assertItemsUndone() {
	o.t.Helper()
	journal, err := omnpkg.ReadJournal(o.dir)
	require.NoError(o.t, err, "agent rollback must not retire the item journal before all item inverses finish")
	require.Equal(o.t, o.wantItems, journal.Items, "every item inverse must be durably settled BEFORE any agent rollback")
	baseRecoveryAssertFiles(o.t, o, map[string]string{"one": "before phase20\n", "two": "before phase30\n"})
}

func b8R9RecoveryFixture(t *testing.T, state omnpkg.JournalState, count int, withItems bool) (*b8R9RecoveryOps, string, string) {
	t.Helper()
	base := t.TempDir()
	const stagingID = "r9-mixed-recovery"
	dir := filepath.Join(base, stagingID)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	o := &b8R9RecoveryOps{fakeHost: newFakeHost(t), t: t, dir: dir, ws: "r9-workspace",
		ids: []string{"r9-added-one", "r9-added-two"}[:count], published: map[string]bool{}, members: map[string]bool{}}
	for _, id := range o.ids {
		o.published[id], o.members[id] = true, true
	}
	journal := omnpkg.NewImportJournal(state, stagingID, o.ws, o.ids)
	if !withItems {
		// The control also reads back done: retain its closed journal in the
		// normal Undo window. A journal without this time is retired whole.
		committedAt := time.Now().UTC()
		journal.CommittedAt = &committedAt
	}
	if withItems {
		journal.Version, journal.Mode, journal.UndoPolicy = omnpkg.JournalVersionItems, "replace", omnpkg.UndoAutomatic
		private, err := omnpkg.OpenDirStore(filepath.Join(dir, "private"))
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Join(o.Home(), "base-recovery-live"), 0o700))
		for i, target := range []string{"one", "two"} {
			phase := []int{omnpkg.PhaseAgentsPending, omnpkg.PhaseWorkspace}[i]
			item := baseRecoveryItem(target, omnpkg.ItemStateWritten, phase)
			item.Action, item.Identity, item.Before = omnpkg.ItemActionReplace, "", target+".before"
			journal.Items = append(journal.Items, item)
			before := fmt.Sprintf("before phase%d\n", phase)
			w, createErr := private.Create(item.Before)
			require.NoError(t, createErr)
			_, writeErr := w.Write([]byte(before))
			require.NoError(t, writeErr)
			require.NoError(t, w.Close())
			require.NoError(t, os.WriteFile(baseRecoveryPath(o, target), []byte(fmt.Sprintf("imported phase%d\n", phase)), 0o600))
			item.State = omnpkg.ItemStateUndone
			o.wantItems = append(o.wantItems, item)
		}
		require.NoError(t, private.Close())
		// Crash before phase60: this item was never applied and must not run
		// either forward or backward. Its target deliberately has no file.
		last := baseRecoveryItem("last-never-written", omnpkg.ItemStatePlanned, omnpkg.PhaseLast)
		journal.Items = append(journal.Items, last)
		o.wantItems = append(o.wantItems, last)
		probe := &baseRecoveryProbe{}
		omnpkg.BaseStubKindsForTest(t, b8R9RecoveryKind{baseRecoveryKind{probe: probe}, t, dir, &o.events})
	}
	require.NoError(t, omnpkg.WriteJournal(dir, journal))
	reopened, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err)
	require.Equal(t, journal, reopened, "instrument: exact real durable crash snapshot")
	for _, id := range o.ids {
		published, pubErr := o.Published(id)
		require.NoError(t, pubErr)
		require.True(t, published, "control: every named agent really is published at this store edge")
	}
	return o, base, stagingID
}

func TestBaseStubRecoveryItemsWithAgents_UndoesBeforeAgents(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state omnpkg.JournalState
		count int
	}{
		{"rolling_back_one", omnpkg.JournalRollingBack, 1},
		{"rolling_back_two", omnpkg.JournalRollingBack, 2},
		// The actual Apply producer serializes JournalStarted while applying.
		{"started_all_published_before_phase60", omnpkg.JournalStarted, 2},
		// Also cover CA166's literal spelling; there is no invented
		// JournalApplying constant. Unknown unfinished states cannot complete.
		{"applying_all_published_before_phase60", omnpkg.JournalState("applying"), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, base, id := b8R9RecoveryFixture(t, tc.state, tc.count, true)
			report := omnpkg.RecoverImports(context.Background(), base, o)
			require.Empty(t, report.Errors)
			require.Empty(t, report.Failed)
			require.Equal(t, []string{id}, report.RolledBack, "CA166: agent publication cannot bypass the item journal or finish an uncommitted import")
			require.Empty(t, report.Finished)
			wantEvents := []string{"item:two", "item:one"}
			for i := len(o.ids) - 1; i >= 0; i-- {
				wantEvents = append(wantEvents, "agent:"+o.ids[i])
			}
			require.Equal(t, wantEvents, o.events, "reverse item phases FIRST, then reverse agent order; planned phase60 never runs")
			require.Empty(t, o.joins, "an uncommitted mixed import must never finish forward by rejoining")
			for _, agentID := range o.ids {
				require.False(t, o.published[agentID], "no imported agent survives rollback")
				require.False(t, o.members[agentID], "no imported membership survives rollback")
			}
			baseRecoveryAssertFiles(t, o, map[string]string{"one": "before phase20\n", "two": "before phase30\n"})
			require.Equal(t, []b8R9RecoveryAudit{{string(omnpkg.JournalRolledBack), strings.Join(o.ids, ","), id, omnpkg.RecoveryRolledBackMessage, nil}}, o.audits)
			again := omnpkg.RecoverImports(context.Background(), base, o)
			require.Equal(t, omnpkg.RecoveryReport{}, again, "a second start repeats no completed inverse")
			require.Equal(t, wantEvents, o.events)
			require.Len(t, o.audits, 1)
		})
	}
}

func TestBaseStubRecoveryAgentOnly_AllPublishedClosesDone(t *testing.T) {
	for _, count := range []int{1, 2} {
		t.Run(fmt.Sprintf("agents_%d", count), func(t *testing.T) {
			o, base, id := b8R9RecoveryFixture(t, omnpkg.JournalStarted, count, false)
			report := omnpkg.RecoverImports(context.Background(), base, o)
			require.Empty(t, report.Errors)
			require.Empty(t, report.Failed)
			require.Empty(t, report.RolledBack, "CA166 control: item-less B2 publication rule is unchanged")
			require.Equal(t, []string{id}, report.Finished)
			require.Empty(t, o.events, "no item or agent rollback in the item-less control")
			for _, agentID := range o.ids {
				require.True(t, o.published[agentID])
				require.True(t, o.members[agentID])
			}
			saved, err := omnpkg.ReadJournal(o.dir)
			require.NoError(t, err)
			require.Equal(t, omnpkg.JournalDone, saved.State)
			require.Empty(t, saved.Items)
			require.Equal(t, o.ids, saved.IDs())
			require.Len(t, o.audits, 1)
			require.Equal(t, string(omnpkg.JournalDone), o.audits[0].state)
			require.Equal(t, strings.Join(o.ids, ","), o.audits[0].agents)
			require.Equal(t, id, o.audits[0].staging)
			require.Empty(t, o.audits[0].leftovers)
			wantJoins := []string(nil)
			if count == 1 {
				wantJoins = []string{o.ws + ":" + o.ids[0]}
				require.Equal(t, omnpkg.RecoveryFinishedMessage, o.audits[0].message)
			} else {
				require.Equal(t, omnpkg.RecoveryClosedMessage, o.audits[0].message)
			}
			require.Equal(t, wantJoins, o.joins)
			again := omnpkg.RecoverImports(context.Background(), base, o)
			require.Equal(t, omnpkg.RecoveryReport{}, again)
			require.Len(t, o.audits, 1)
			require.Equal(t, wantJoins, o.joins)
		})
	}
}

// CA166 control at the actual legacy boundary too: all published, no items,
// no commit time. Recovery closes done, then retires the unretained journal.
// This complements, not replaces, the retained-journal control above.
func TestBaseStubRecoveryAgentOnly_NoCommitTimeStillClosesDone(t *testing.T) {
	for _, count := range []int{1, 2} {
		t.Run(fmt.Sprintf("agents_%d", count), func(t *testing.T) {
			o, base, id := b8R9RecoveryFixture(t, omnpkg.JournalStarted, count, false)
			journal, err := omnpkg.ReadJournal(o.dir)
			require.NoError(t, err)
			journal.CommittedAt = nil
			require.NoError(t, omnpkg.WriteJournal(o.dir, journal))
			before, err := omnpkg.ReadJournal(o.dir)
			require.NoError(t, err)
			require.Equal(t, journal, before, "exact durable item-less, no-time B2 input")
			require.Nil(t, before.CommittedAt)
			require.Empty(t, before.Items)
			report := omnpkg.RecoverImports(context.Background(), base, o)
			require.Equal(t, omnpkg.RecoveryReport{Finished: []string{id}}, report, "CA166: legacy publication rule survives even without commit-time metadata")
			require.Empty(t, o.events, "no item or agent rollback in the unretained legacy control")
			for _, agentID := range o.ids {
				require.True(t, o.published[agentID])
				require.True(t, o.members[agentID])
			}
			message := omnpkg.RecoveryClosedMessage
			wantJoins := []string(nil)
			if count == 1 {
				message = omnpkg.RecoveryFinishedMessage
				wantJoins = []string{o.ws + ":" + o.ids[0]}
			}
			require.Equal(t, []b8R9RecoveryAudit{{string(omnpkg.JournalDone), strings.Join(o.ids, ","), id, message, nil}}, o.audits, "actual done closure is observable through the real recovery audit edge")
			require.Equal(t, wantJoins, o.joins)
			require.NoFileExists(t, filepath.Join(o.dir, omnpkg.JournalName), "the existing no-time retirement rule is preserved, not mistaken for failed completion")
			again := omnpkg.RecoverImports(context.Background(), base, o)
			require.Equal(t, omnpkg.RecoveryReport{}, again)
			require.Len(t, o.audits, 1)
			require.Equal(t, wantJoins, o.joins)
		})
	}
}
