package omnpkg_test

// import_unverified_test.go — epic #1094, B5 seam 2 (CA ruling 78): an
// undo lists what it may have created but cannot prove (B5-RM-03, L-W) as
// unverified_addition:<ref>/<path>, keeps it, and the list survives
// restarts through the journal.
//
// Developer seam tests, to be replaced or adopted by the test author.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// unverifiedKind is a loopKind whose Undo reports paths through
// h.Run().KeepUnverified and records what the call answered.
type unverifiedKind struct {
	*loopKind
	paths map[string][]string // ref → paths its Undo reports
	errs  *[]error            // KeepUnverified answers, in call order
	fail  map[string]error    // ref → error its Undo returns after reporting
}

func (k unverifiedKind) Undo(ctx context.Context, h omnpkg.Host, it omnpkg.JournalItem) error {
	for _, p := range k.paths[it.Ref] {
		*k.errs = append(*k.errs, h.Run().KeepUnverified(p))
	}
	if err := k.fail[it.Ref]; err != nil {
		return err
	}
	return k.loopKind.Undo(ctx, h, it)
}

type unverifiedFixture struct {
	log    []string
	errs   []error
	kind   unverifiedKind
	h      *fakeHost
	saved  []omnpkg.JournalItem
	saves  int
	saveOK func(n int) error
}

func newUnverifiedFixture(t *testing.T, paths map[string][]string) (*unverifiedFixture, *omnpkg.ImportLoop) {
	t.Helper()
	f := &unverifiedFixture{}
	f.kind = unverifiedKind{
		loopKind: &loopKind{info: omnpkg.KindInfo{Type: "agent_memory", Order: 40, WritePhase: 20, PublishPhase: 20}, log: &f.log},
		paths:    paths, errs: &f.errs, fail: map[string]error{},
	}
	f.h = newFakeHost(t)
	ctx := context.Background()
	kinds := []omnpkg.ItemKind{f.kind}
	plan, err := omnpkg.PlanKinds(ctx, f.h, kinds, []omnpkg.ManifestElement{loopEl("agent_memory", "m1"), loopEl("agent_memory", "m2")}, nil, false)
	require.NoError(t, err)
	loop := f.newLoop(kinds, plan.Items)
	require.NoError(t, loop.RunPhase(ctx, 20))
	f.saves = 0
	return f, loop
}

func (f *unverifiedFixture) newLoop(kinds []omnpkg.ItemKind, items []omnpkg.JournalItem) *omnpkg.ImportLoop {
	return omnpkg.NewImportLoop(f.h, kinds, nil, items, func(items []omnpkg.JournalItem) error {
		f.saves++
		if f.saveOK != nil {
			if err := f.saveOK(f.saves); err != nil {
				return err
			}
		}
		// Persist through JSON, as the journal file does.
		b, err := json.Marshal(items)
		if err != nil {
			return err
		}
		var back []omnpkg.JournalItem
		if err := json.Unmarshal(b, &back); err != nil {
			return err
		}
		f.saved = back
		return nil
	})
}

func undoAll(int) bool { return true }

func TestImportUnverified_ListedKeptAndPersisted(t *testing.T) {
	f, loop := newUnverifiedFixture(t, map[string][]string{
		"agent_memory:m1": {"memories/.import-x-2.tmp", "memories/.import-x-1.tmp", "memories/.import-x-2.tmp"},
	})
	require.Empty(t, loop.Undo(context.Background(), undoAll))
	require.Equal(t, []error{nil, nil, nil}, f.errs, "KeepUnverified accepts during an undo")
	require.Equal(t, []string{
		"unverified_addition:agent_memory:m1/memories/.import-x-1.tmp",
		"unverified_addition:agent_memory:m1/memories/.import-x-2.tmp",
	}, loop.UnverifiedAdditions(), "sorted, without repeats, with the item's ref")
	var m1 omnpkg.JournalItem
	for _, it := range f.saved {
		if it.Ref == "agent_memory:m1" {
			m1 = it
		}
	}
	require.Equal(t, omnpkg.ItemStateUndone, m1.State, "an unverified addition does not make the undo fail")
	require.Equal(t, []string{"memories/.import-x-1.tmp", "memories/.import-x-2.tmp"}, m1.Unverified, "the journal carries the list")
}

func TestImportUnverified_CheckpointedBeforeUndoReturns(t *testing.T) {
	f, loop := newUnverifiedFixture(t, map[string][]string{"agent_memory:m1": {"memories/.import-x-1.tmp"}})
	f.kind.fail["agent_memory:m1"] = errors.New("crash after the report")
	errs := loop.Undo(context.Background(), undoAll)
	require.Len(t, errs, 1)
	var m1 omnpkg.JournalItem
	for _, it := range f.saved {
		if it.Ref == "agent_memory:m1" {
			m1 = it
		}
	}
	require.Equal(t, []string{"memories/.import-x-1.tmp"}, m1.Unverified, "saved when reported, even when the undo then fails")
	require.NotEqual(t, omnpkg.ItemStateUndone, m1.State)
}

func TestImportUnverified_SurvivesTwoStarts(t *testing.T) {
	f, loop := newUnverifiedFixture(t, map[string][]string{"agent_memory:m1": {"memories/.import-x-1.tmp"}})
	f.kind.fail["agent_memory:m1"] = errors.New("crash")
	require.Len(t, loop.Undo(context.Background(), undoAll), 1)
	kinds := []omnpkg.ItemKind{f.kind}
	// Start 1: the tmp is no longer seen; the undo fails again.
	delete(f.kind.paths, "agent_memory:m1")
	start1 := f.newLoop(kinds, f.saved)
	require.Len(t, start1.Undo(context.Background(), undoAll), 1)
	require.Equal(t, []string{"unverified_addition:agent_memory:m1/memories/.import-x-1.tmp"}, start1.UnverifiedAdditions())
	// Start 2: the undo completes; the listing stays.
	delete(f.kind.fail, "agent_memory:m1")
	start2 := f.newLoop(kinds, f.saved)
	require.Empty(t, start2.Undo(context.Background(), undoAll))
	require.Equal(t, []string{"unverified_addition:agent_memory:m1/memories/.import-x-1.tmp"}, start2.UnverifiedAdditions())
}

func TestImportUnverified_RefusedOutsideUndoAndUnsafePaths(t *testing.T) {
	require.ErrorIs(t, (&omnpkg.RunContext{}).KeepUnverified("memories/a.tmp"), omnpkg.ErrNoUndoCollector, "never a silent no-op")
	f, loop := newUnverifiedFixture(t, map[string][]string{
		"agent_memory:m1": {"", "/etc/passwd", "../up.tmp", "memories/../../x", `memories\win.tmp`, "memories/ok.tmp"},
	})
	require.Empty(t, loop.Undo(context.Background(), undoAll))
	require.Len(t, f.errs, 6)
	for i := 0; i < 5; i++ {
		require.ErrorIs(t, f.errs[i], omnpkg.ErrUnsafeUnverifiedPath, "path %d", i)
	}
	require.NoError(t, f.errs[5])
	require.Equal(t, []string{"unverified_addition:agent_memory:m1/memories/ok.tmp"}, loop.UnverifiedAdditions())
	require.ErrorIs(t, f.h.Run().KeepUnverified("memories/after.tmp"), omnpkg.ErrNoUndoCollector, "the collector is gone after the call")
}

func TestImportUnverified_SaveFailureIsReported(t *testing.T) {
	f, loop := newUnverifiedFixture(t, map[string][]string{"agent_memory:m1": {"memories/a.tmp"}})
	boom := errors.New("disk full")
	f.saveOK = func(int) error { return boom }
	loop.Undo(context.Background(), undoAll)
	require.Len(t, f.errs, 1)
	require.ErrorIs(t, f.errs[0], boom, "a listing that cannot be saved is an error to the kind")
	require.Empty(t, loop.UnverifiedAdditions(), "not listed when it could not be saved")
}

// CA ruling 80: a ref never contains "/"; the loop refuses to build an
// unverified_addition:<ref>/<path> entry for one, and saves nothing.
func TestImportUnverified_RefWithSlashIsRefused(t *testing.T) {
	f, _ := newUnverifiedFixture(t, map[string][]string{})
	ref := "agent_memory:a/b"
	f.kind.paths["agent_memory:a/b"] = []string{"memories/a.tmp"}
	kinds := []omnpkg.ItemKind{f.kind}
	plan, err := omnpkg.PlanKinds(context.Background(), f.h, kinds, []omnpkg.ManifestElement{loopEl("agent_memory", "a/b")}, nil, false)
	require.NoError(t, err)
	require.Equal(t, ref, plan.Items[0].Ref)
	loop := f.newLoop(kinds, plan.Items)
	require.NoError(t, loop.RunPhase(context.Background(), 20))
	f.saved, f.saves = nil, 0
	loop.Undo(context.Background(), undoAll)
	require.Len(t, f.errs, 1)
	require.ErrorIs(t, f.errs[0], omnpkg.ErrUnverifiedRefHasSlash)
	require.Empty(t, loop.UnverifiedAdditions(), "no ambiguous entry is listed")
	for _, it := range f.saved {
		require.Empty(t, it.Unverified, "nothing saved for %s", it.Ref)
	}
}

// CA ruling 80: an answer lists at most 50 leftovers, in order, plus the
// full count.
func TestListLeftovers_CapAndCount(t *testing.T) {
	var all []string
	for i := 0; i < 60; i++ {
		all = append(all, fmt.Sprintf("unverified_addition:agent_memory:m1/memories/%02d.tmp", i))
	}
	listed, count := omnpkg.ListLeftovers(all)
	require.Equal(t, 60, count, "the full number")
	require.Equal(t, all[:50], listed, "the first 50, in order")
	listed[0] = "changed"
	require.NotEqual(t, "changed", all[0], "the list is a copy")

	listed, count = omnpkg.ListLeftovers(all[:3])
	require.Equal(t, all[:3], listed)
	require.Equal(t, 3, count)

	listed, count = omnpkg.ListLeftovers(nil)
	require.NotNil(t, listed, "no leftovers is an empty list, not null")
	require.Empty(t, listed)
	require.Zero(t, count)
}

func TestImportUnverified_PersonUndoCollectsToo(t *testing.T) {
	f, loop := newUnverifiedFixture(t, map[string][]string{"agent_memory:m1": {"memories/a.tmp"}})
	require.Empty(t, loop.UndoPerson(context.Background()))
	require.Equal(t, []error{nil}, f.errs)
	require.Equal(t, []string{"unverified_addition:agent_memory:m1/memories/a.tmp"}, loop.UnverifiedAdditions())
}
