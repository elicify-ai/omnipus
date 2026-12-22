package omnpkg_test

// CA166/168: real RecoverImports, journal IO, ImportLoop and before-image
// inverse; only kind/store, publication/membership and audit edges are doubles.
// This helper never chooses recovery policy or implements a recovery loop.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

type r13RecoveryKind struct {
	baseRecoveryKind
	t          *testing.T
	dir        string
	events     *[]string
	undoErr    error
	failTarget string
	policies   []string
	guards     []bool
}

func (k *r13RecoveryKind) Undo(ctx context.Context, h omnpkg.Host, it omnpkg.JournalItem) error {
	j, err := omnpkg.ReadJournal(k.dir)
	require.NoError(k.t, err)
	require.Equal(k.t, omnpkg.JournalRollingBack, j.State, "W7: reverse intent precedes the store inverse")
	require.Equal(k.t, omnpkg.RunOpRecover, h.Run().Op)
	*k.events = append(*k.events, "item:"+it.Target)
	k.policies = append(k.policies, h.Run().UndoPolicy)
	k.guards = append(k.guards, h.Run().Guard != nil)
	if k.undoErr != nil && (k.failTarget == "" || k.failTarget == it.Target) {
		return k.undoErr
	}
	return k.baseRecoveryKind.Undo(ctx, h, it)
}

type r13RecoveryAudit struct {
	state, agents, staging, message string
	leftovers                       []string
}

type r13AgentObservation struct {
	event   string
	journal omnpkg.JournalFile
	files   map[string]string
}

type r13RecoveryOps struct {
	*fakeHost
	t            *testing.T
	dir, ws      string
	ids          []string
	published    map[string]bool
	pending      map[string]bool
	alive        map[string]bool
	members      map[string]bool
	events       []string
	queries      []string
	observations []r13AgentObservation
	audits       []r13RecoveryAudit
	probeErr     error
	probeFailID  string
	removeErr    error
	removeFailID string
}

func (o *r13RecoveryOps) Published(id string) (bool, error) {
	_, known := o.published[id]
	require.True(o.t, known, "publication query must name an imported agent")
	o.queries = append(o.queries, id)
	if id == o.probeFailID && o.probeErr != nil {
		return false, o.probeErr
	}
	return o.published[id], nil
}

func (o *r13RecoveryOps) observe(event string) {
	o.events = append(o.events, event)
	j, err := omnpkg.ReadJournal(o.dir)
	require.NoError(o.t, err, "agent inverse must still have its durable item journal")
	files := map[string]string{}
	entries, err := os.ReadDir(filepath.Join(o.Home(), "base-recovery-live"))
	require.NoError(o.t, err)
	for _, entry := range entries {
		raw, readErr := os.ReadFile(baseRecoveryPath(o, entry.Name()))
		require.NoError(o.t, readErr)
		files[entry.Name()] = string(raw)
	}
	o.observations = append(o.observations, r13AgentObservation{event, j, files})
}

func (o *r13RecoveryOps) Leave(ws, id string) error {
	require.Equal(o.t, o.ws, ws)
	o.observe("leave:" + id)
	o.members[id] = false
	return nil
}

func (o *r13RecoveryOps) Join(ws, id string) error {
	require.Equal(o.t, o.ws, ws)
	o.events = append(o.events, "join:"+id)
	o.members[id] = true
	return nil
}

func (o *r13RecoveryOps) remove(label, id string) error {
	_, known := o.alive[id]
	require.True(o.t, known)
	o.observe(label + ":" + id)
	if id == o.removeFailID && o.removeErr != nil {
		return o.removeErr
	}
	o.published[id], o.pending[id], o.alive[id], o.members[id] = false, false, false, false
	return nil
}

func (o *r13RecoveryOps) DiscardPending(id string) error { return o.remove("pending", id) }
func (o *r13RecoveryOps) UnpublishAndDiscard(id string) error {
	return o.remove("unpublish", id)
}
func (o *r13RecoveryOps) RemovePublished(id string) error { return o.remove("published", id) }
func (o *r13RecoveryOps) RemoveImportedFiles(id string) error {
	return o.remove("files", id)
}
func (o *r13RecoveryOps) PendingIDs() ([]string, error) {
	var ids []string
	for id, pending := range o.pending {
		if pending {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids, nil
}
func (o *r13RecoveryOps) Audit(state, agents, staging, message string, leftovers []string) {
	o.audits = append(o.audits, r13RecoveryAudit{state, agents, staging, message, append([]string(nil), leftovers...)})
}

func r13RecoveryFixture(t *testing.T, state omnpkg.JournalState, count int, targets ...string) (*r13RecoveryOps, *r13RecoveryKind, string, omnpkg.JournalFile) {
	t.Helper()
	base := t.TempDir()
	const id = "r13-mixed-recovery"
	dir := filepath.Join(base, id)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	o := &r13RecoveryOps{fakeHost: newFakeHost(t), t: t, dir: dir, ws: "r13-workspace",
		ids: []string{"r13-agent-one", "r13-agent-two"}[:count], published: map[string]bool{},
		pending: map[string]bool{}, alive: map[string]bool{}, members: map[string]bool{}}
	for _, agentID := range o.ids {
		o.published[agentID], o.alive[agentID], o.members[agentID] = true, true, true
	}
	j := omnpkg.NewImportJournal(state, id, o.ws, o.ids)
	j.Version, j.Mode, j.UndoPolicy = omnpkg.JournalVersionItems, "replace", omnpkg.UndoAutomatic
	if state == omnpkg.JournalCommitting || state == omnpkg.JournalCommitted {
		// The complete control retains its closed journal in the normal Undo
		// window, so assertions can inspect the actual done mark after closing.
		at := time.Now().UTC()
		j.CommittedAt = &at
	}
	require.NoError(t, os.MkdirAll(filepath.Join(o.Home(), "base-recovery-live"), 0o700))
	private, err := omnpkg.OpenDirStore(filepath.Join(dir, "private"))
	require.NoError(t, err)
	for i, target := range targets {
		item := baseRecoveryItem(target, omnpkg.ItemStateWritten, 20+i*10)
		item.Action, item.Identity, item.Before = omnpkg.ItemActionReplace, "", target+".before"
		j.Items = append(j.Items, item)
		w, createErr := private.Create(item.Before)
		require.NoError(t, createErr)
		_, writeErr := w.Write([]byte("before:" + target))
		require.NoError(t, writeErr)
		require.NoError(t, w.Close())
		require.NoError(t, os.WriteFile(baseRecoveryPath(o, target), []byte("imported:"+target), 0o600))
	}
	require.NoError(t, private.Close())
	kind := &r13RecoveryKind{baseRecoveryKind: baseRecoveryKind{probe: &baseRecoveryProbe{}}, t: t, dir: dir, events: &o.events}
	omnpkg.BaseStubKindsForTest(t, kind)
	r13SaveJournal(t, dir, j)
	return o, kind, base, j
}

func r13SaveJournal(t *testing.T, dir string, j omnpkg.JournalFile) {
	t.Helper()
	require.NoError(t, omnpkg.WriteJournal(dir, j))
	got, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err)
	require.Equal(t, j, got, "instrument: exact real durable crash journal, not a recorder-only fixture")
}

func r13RequireNoAgents(t *testing.T, o *r13RecoveryOps) {
	t.Helper()
	for _, id := range o.ids {
		require.False(t, o.published[id], fmt.Sprintf("published agent %s survived reverse", id))
		require.False(t, o.pending[id])
		require.False(t, o.alive[id])
		require.False(t, o.members[id])
	}
}

func r13RequireItemProgress(t *testing.T, o *r13RecoveryOps, want []omnpkg.JournalItem, files map[string]string) {
	t.Helper()
	require.NotEmpty(t, o.observations, "control: at least one actual agent reverse edge was reached")
	for _, observation := range o.observations {
		require.Equal(t, omnpkg.JournalRollingBack, observation.journal.State, observation.event)
		require.Equal(t, want, observation.journal.Items, "item progress is durable BEFORE "+observation.event)
		require.Equal(t, files, observation.files, "file inverse is complete BEFORE "+observation.event)
	}
}

// W7 requires intent before the first inverse; J3 continues that same durable
// rollback_incomplete on retry when no item work is left. State expectations
// are an exact per-edge spec oracle supplied by the O7 case, not observed output.
func r13RequireItemProgressInStates(t *testing.T, o *r13RecoveryOps, states []omnpkg.JournalState, want []omnpkg.JournalItem, files map[string]string) {
	t.Helper()
	require.NotEmpty(t, states, "control: expected actual agent inverse observations")
	require.Len(t, o.observations, len(states), "exact first-attempt and retry edge count")
	for i, observation := range o.observations {
		require.Equal(t, states[i], observation.journal.State, observation.event)
		require.Equal(t, want, observation.journal.Items, "item progress is durable BEFORE "+observation.event)
		require.Equal(t, files, observation.files, "file inverse is complete BEFORE "+observation.event)
	}
}
