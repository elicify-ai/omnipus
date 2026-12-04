package omnpkg_test

// import_undo_person_test.go — epic #1094 landing 1, the engine half of
// "Undo this import" (base S8 U2, U2a, U2c, U2e, U2f, U2g; S9 J2).
//
// Oracle: spec-base S8 U2 (decide: a change, no ChangeChecker, a missing
// baseline of an owner, a check error or a part list over L-V means kept;
// otherwise undo with Approved = the parts seen; a chain is decided once,
// on its last item; containment keeps every owner that holds a kept item),
// U2a (guard, mark, call; a failed mark removes nothing and stops the undo),
// U2c (a late ErrChangedSinceApproval keeps the item, containment again, a
// checkpoint before anything else is removed; a half-removed item is
// removal_interrupted), U2g (the baseline is taken after AfterCommit onto the
// owner's last item; a failed write leaves none) and J2 (the owned items and
// the owner's cleaners before the owner). The fake kinds keep their parts in
// one map and run the real CheckUndoParts through the guard.

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// guardKind is a loop kind with ChangeChecker, OwnedCleaner and a guarded
// Undo over a shared part store ("x:<ref>/<name>" → hash).
type guardKind struct {
	*loopKind
	store      omnpkg.UndoParts
	changed    map[string]bool
	changedErr map[string]error
	beforeUndo map[string]func()
	afterFirst map[string]func() // runs after the first part of ref is removed
	cleanErr   error
	guards     *[]bool // was h.Run().Guard set during each Undo
}

func partPrefix(ref string) string { return "x:" + ref + "/" }

func (k guardKind) live(ref string) omnpkg.UndoParts {
	out := omnpkg.UndoParts{}
	for p, h := range k.store {
		if strings.HasPrefix(p, partPrefix(ref)) {
			out[p] = h
		}
	}
	return out
}

func (k guardKind) Changed(_ context.Context, _ omnpkg.Host, it omnpkg.JournalItem) (bool, string, omnpkg.UndoParts, error) {
	*k.log = append(*k.log, fmt.Sprintf("changed %s %d baseline=%d", it.Ref, it.Phase, len(it.Baseline)))
	if err := k.changedErr[it.Ref]; err != nil {
		return true, "", nil, err
	}
	return k.changed[it.Ref], "", k.live(it.Ref), nil
}

func (k guardKind) Undo(_ context.Context, h omnpkg.Host, it omnpkg.JournalItem) error {
	g := h.Run().Guard
	*k.log = append(*k.log, fmt.Sprintf("undo %s %d", it.Ref, it.Phase))
	if k.guards != nil {
		*k.guards = append(*k.guards, g != nil)
	}
	if f := k.beforeUndo[it.Ref]; f != nil {
		f()
	}
	return k.removeGuarded(g, it.Ref)
}

func (k guardKind) removeGuarded(g *omnpkg.UndoGuard, ref string) error {
	live := k.live(ref)
	names := make([]string, 0, len(live))
	for p := range live {
		names = append(names, p)
	}
	sort.Strings(names)
	for n, p := range names {
		if g != nil {
			if err := omnpkg.CheckUndoParts(g.Approved, g.Marks, k.live(ref), []string{partPrefix(ref)}); err != nil {
				return err
			}
			if err := g.Mark(map[string]string{p: omnpkg.UndoEndAbsent}); err != nil {
				return err
			}
		}
		delete(k.store, p)
		if f := k.afterFirst[ref]; n == 0 && f != nil {
			f()
		}
	}
	return nil
}

func (k guardKind) CleanOwned(_ context.Context, _ omnpkg.Host, owner omnpkg.ElementRef, target string, g *omnpkg.UndoGuard) error {
	*k.log = append(*k.log, fmt.Sprintf("clean %s %s:%s %s guard=%v", k.info.Type, owner.Type, owner.ID, target, g != nil))
	return k.cleanErr
}

type personFixture struct {
	log     []string
	store   omnpkg.UndoParts
	guards  []bool
	ws      *guardKind // workspace, phases 30 and 60, owner
	files   *guardKind // work_files, owned by workspace
	mem     *guardKind // agent_memory, owned by agent
	skill   *guardKind
	conn    *loopKind // no ChangeChecker
	kinds   []omnpkg.ItemKind
	h       omnpkg.Host
	loop    *omnpkg.ImportLoop
	saveErr error
	markErr error
}

func newPersonFixture() *personFixture {
	f := &personFixture{store: omnpkg.UndoParts{}}
	mk := func(info omnpkg.KindInfo) *guardKind {
		return &guardKind{loopKind: &loopKind{info: info, log: &f.log}, store: f.store, changed: map[string]bool{},
			changedErr: map[string]error{}, beforeUndo: map[string]func(){}, afterFirst: map[string]func(){}, guards: &f.guards}
	}
	f.ws = mk(omnpkg.KindInfo{Type: "workspace", Order: 30, WritePhase: 30, Phases: []int{30, 60}, PublishPhase: 60})
	f.files = mk(omnpkg.KindInfo{Type: "work_files", Order: 50, WritePhase: 10, PublishPhase: 10, OwnerTypes: []string{"workspace"}})
	f.mem = mk(omnpkg.KindInfo{Type: "agent_memory", Order: 40, WritePhase: 20, PublishPhase: 20, OwnerTypes: []string{"agent", "workspace"}})
	f.skill = mk(omnpkg.KindInfo{Type: "skill", Order: 10, WritePhase: 10, PublishPhase: 10})
	f.conn = &loopKind{info: omnpkg.KindInfo{Type: "connector", Order: 20, WritePhase: 10, PublishPhase: 10}, log: &f.log}
	f.kinds = []omnpkg.ItemKind{f.ws, f.files, f.mem, f.skill, f.conn}
	return f
}

// run plans and writes els (owners: ref → owner ref), fills two parts per
// item into the store and returns the loop with marks wired to the log.
func (f *personFixture) run(t *testing.T, els []omnpkg.ManifestElement, owners map[string]string) {
	t.Helper()
	ctx := context.Background()
	h := newFakeHost(t)
	f.h = h
	plan, err := omnpkg.PlanKinds(ctx, h, f.kinds, els, nil, false)
	require.NoError(t, err)
	for i := range plan.Items {
		plan.Items[i].Owner = owners[plan.Items[i].Ref]
	}
	f.loop = omnpkg.NewImportLoop(h, f.kinds, nil, plan.Items, func(items []omnpkg.JournalItem) error {
		if f.saveErr != nil {
			return f.saveErr
		}
		s := "ckpt"
		for _, it := range items {
			if it.State == omnpkg.ItemStateKept {
				s += fmt.Sprintf(" %s/%d=kept:%s", it.Ref, it.Phase, it.KeptReason)
			}
		}
		f.log = append(f.log, s)
		return nil
	})
	f.loop.SetTarget("agent:a1", "new-a1")
	for _, ph := range []int{10, 20, 30, 60} {
		require.NoError(t, f.loop.RunPhase(ctx, ph))
	}
	for _, el := range els {
		ref := el.Type + ":" + el.SourceID
		f.store[partPrefix(ref)+"a"] = "h-a"
		f.store[partPrefix(ref)+"b"] = "h-b"
	}
	f.loop.SetUndoMarks(nil, func(m omnpkg.UndoMarks) error {
		if f.markErr != nil {
			return f.markErr
		}
		keys := make([]string, 0, len(m))
		for p := range m {
			keys = append(keys, p)
		}
		sort.Strings(keys)
		f.log = append(f.log, "marks "+strings.Join(keys, ","))
		return nil
	})
	f.log = nil
}

func (f *personFixture) item(t *testing.T, ref string, phase int) omnpkg.JournalItem {
	t.Helper()
	for _, it := range f.loop.Items() {
		if it.Ref == ref && it.Phase == phase {
			return it
		}
	}
	t.Fatalf("no item %s/%d", ref, phase)
	return omnpkg.JournalItem{}
}

func personEls() []omnpkg.ManifestElement {
	return []omnpkg.ManifestElement{loopEl("workspace", "w1"), loopEl("work_files", "f1"), loopEl("skill", "s1")}
}

var personOwners = map[string]string{"work_files:f1": "workspace:w1"}

func TestImportUndoPerson_BaselineOnTheOwnersLastItem(t *testing.T) {
	f := newPersonFixture()
	f.run(t, personEls(), personOwners)
	require.Empty(t, f.loop.TakeBaseline(context.Background()))
	want := omnpkg.UndoParts{"x:workspace:w1/a": "h-a", "x:workspace:w1/b": "h-b"}
	require.Equal(t, want, f.item(t, "workspace:w1", 60).Baseline, "U2g: the owner's parts on its last item")
	require.Nil(t, f.item(t, "workspace:w1", 30).Baseline, "only the last item of the chain")
	require.Nil(t, f.item(t, "work_files:f1", 10).Baseline, "not an owner kind")
	require.Nil(t, f.item(t, "skill:s1", 10).Baseline, "not an owner kind")
	require.Equal(t, []string{"changed workspace:w1 60 baseline=0", "ckpt"}, f.log, "read with the kind's own function, then one checkpoint")
}

func TestImportUndoPerson_BaselineNotWrittenLeavesNone(t *testing.T) {
	t.Run("checkpoint fails", func(t *testing.T) {
		f := newPersonFixture()
		f.run(t, personEls(), personOwners)
		f.saveErr = errors.New("disk full")
		errs := f.loop.TakeBaseline(context.Background())
		require.Len(t, errs, 1)
		require.ErrorContains(t, errs[0], "disk full")
		require.Nil(t, f.item(t, "workspace:w1", 60).Baseline, "a baseline that was not written is not kept in memory either")
	})
	t.Run("parts cannot be read", func(t *testing.T) {
		f := newPersonFixture()
		f.run(t, personEls(), personOwners)
		f.ws.changedErr["workspace:w1"] = errors.New("unreadable")
		errs := f.loop.TakeBaseline(context.Background())
		require.Len(t, errs, 1)
		require.ErrorContains(t, errs[0], "unreadable")
		require.Nil(t, f.item(t, "workspace:w1", 60).Baseline)
		require.NotContains(t, f.log, "ckpt", "nothing to write")
	})
}

func TestImportUndoPerson_DecideUndoAndApproved(t *testing.T) {
	f := newPersonFixture()
	f.run(t, personEls(), personOwners)
	ctx := context.Background()
	require.Empty(t, f.loop.TakeBaseline(ctx))
	f.log = nil
	before := f.loop.Items()
	require.Empty(t, f.loop.DecidePerson(ctx))
	require.ElementsMatch(t, []string{"changed skill:s1 10 baseline=0", "changed workspace:w1 60 baseline=2", "changed work_files:f1 10 baseline=0"},
		f.log, "read-only: one check per ref, on the chain's last item, with its baseline")
	for n, it := range f.loop.Items() {
		require.Equal(t, before[n].State, it.State, "%s/%d: decided undo keeps its state", it.Ref, it.Phase)
		require.Equal(t, omnpkg.UndoParts{partPrefix(it.Ref) + "a": "h-a", partPrefix(it.Ref) + "b": "h-b"}, it.Approved,
			"%s/%d: Approved is the parts seen, on every chain item", it.Ref, it.Phase)
		require.Empty(t, it.KeptReason)
	}
	require.Empty(t, f.loop.KeptOwners())
}

func TestImportUndoPerson_DecideKeepsAndContains(t *testing.T) {
	f := newPersonFixture()
	els := append(personEls(), loopEl("connector", "c1"), loopEl("agent_memory", "m1"), loopEl("skill", "s2"))
	owners := map[string]string{"work_files:f1": "workspace:w1", "agent_memory:m1": "agent:a1"}
	f.run(t, els, owners)
	ctx := context.Background()
	require.Empty(t, f.loop.TakeBaseline(ctx))
	f.files.changed["work_files:f1"] = true
	f.mem.changed["agent_memory:m1"] = true
	f.skill.changedErr["skill:s2"] = errors.New("unreadable")
	errs := f.loop.DecidePerson(ctx)
	require.Len(t, errs, 1, "a check error is returned")
	require.ErrorContains(t, errs[0], "unreadable")
	kept := map[string]string{}
	for _, it := range f.loop.Items() {
		key := fmt.Sprintf("%s/%d", it.Ref, it.Phase)
		if it.State == omnpkg.ItemStateKept {
			kept[key] = it.KeptReason
			require.Nil(t, it.Approved, key)
		}
	}
	require.Equal(t, map[string]string{
		"work_files:f1/10":   omnpkg.UndoKeptChangedSinceImport,
		"workspace:w1/30":    omnpkg.UndoKeptHoldsChangedItem,
		"workspace:w1/60":    omnpkg.UndoKeptHoldsChangedItem,
		"connector:c1/10":    omnpkg.UndoKeptNoChangeChecker,
		"agent_memory:m1/20": omnpkg.UndoKeptChangedSinceImport,
		"skill:s2/10":        omnpkg.UndoKeptChangedSinceImport,
	}, kept)
	require.Equal(t, omnpkg.ItemStatePublished, f.item(t, "skill:s1", 10).State, "an unchanged item is still undone")
	require.Equal(t, map[string]string{"agent:a1": omnpkg.UndoKeptHoldsChangedItem}, f.loop.KeptOwners(),
		"an owner outside the loop is reported to the caller")
}

func TestImportUndoPerson_DecideOwnerWithoutBaselineIsKept(t *testing.T) {
	f := newPersonFixture()
	f.run(t, personEls(), personOwners)
	require.Empty(t, f.loop.DecidePerson(context.Background()))
	for _, ph := range []int{30, 60} {
		it := f.item(t, "workspace:w1", ph)
		require.Equal(t, omnpkg.ItemStateKept, it.State)
		require.Equal(t, omnpkg.UndoKeptFinalStateMissing, it.KeptReason, "never recomputed at undo time")
	}
	require.NotContains(t, f.log, "changed workspace:w1 60 baseline=0", "no check without a baseline")
	require.Equal(t, omnpkg.ItemStatePublished, f.item(t, "skill:s1", 10).State)
}

func TestImportUndoPerson_DecidePartCaps(t *testing.T) {
	fill := func(f *personFixture, ref string, n int) {
		for i := 0; i < n; i++ {
			f.store[fmt.Sprintf("%sp%05d", partPrefix(ref), i)] = "h"
		}
	}
	t.Run("per item", func(t *testing.T) {
		f := newPersonFixture()
		f.run(t, []omnpkg.ManifestElement{loopEl("skill", "big"), loopEl("skill", "ok")}, nil)
		fill(f, "skill:big", omnpkg.MaxUndoPartsPerItem-1) // plus a and b: one over
		require.Empty(t, f.loop.DecidePerson(context.Background()))
		require.Equal(t, omnpkg.UndoKeptTooManyParts, f.item(t, "skill:big", 10).KeptReason)
		require.Equal(t, omnpkg.ItemStatePublished, f.item(t, "skill:ok", 10).State)
	})
	t.Run("per import", func(t *testing.T) {
		f := newPersonFixture()
		var els []omnpkg.ManifestElement
		for i := 0; i < 5; i++ {
			els = append(els, loopEl("skill", fmt.Sprintf("s%d", i)))
		}
		f.run(t, els, nil)
		for i := 0; i < 5; i++ {
			fill(f, fmt.Sprintf("skill:s%d", i), omnpkg.MaxUndoPartsPerImport/4-2-1) // 4999 parts each: 4 items fit (19996), the 5th does not
		}
		require.Empty(t, f.loop.DecidePerson(context.Background()))
		for i := 0; i < 4; i++ {
			require.Equal(t, omnpkg.ItemStatePublished, f.item(t, fmt.Sprintf("skill:s%d", i), 10).State, i)
		}
		require.Equal(t, omnpkg.UndoKeptTooManyParts, f.item(t, "skill:s4", 10).KeptReason, "the rest over the import cap is kept")
	})
}

func decided(t *testing.T, f *personFixture, els []omnpkg.ManifestElement, owners map[string]string) {
	t.Helper()
	f.run(t, els, owners)
	ctx := context.Background()
	require.Empty(t, f.loop.TakeBaseline(ctx))
	require.Empty(t, f.loop.DecidePerson(ctx))
	f.log, f.guards = nil, nil
}

func TestImportUndoPerson_ActOrderGuardAndMarks(t *testing.T) {
	f := newPersonFixture()
	decided(t, f, personEls(), personOwners)
	require.Empty(t, f.loop.UndoPerson(context.Background()))
	require.Equal(t, []string{
		"undo work_files:f1 10", "marks x:work_files:f1/a", "marks x:work_files:f1/a,x:work_files:f1/b", "ckpt",
		"clean agent_memory workspace:w1 t-w1 guard=true", "clean work_files workspace:w1 t-w1 guard=true",
		"undo workspace:w1 60", "marks x:work_files:f1/a,x:work_files:f1/b,x:workspace:w1/a",
		"marks x:work_files:f1/a,x:work_files:f1/b,x:workspace:w1/a,x:workspace:w1/b", "ckpt",
		"undo workspace:w1 30", "ckpt",
		"undo skill:s1 10", "marks x:skill:s1/a,x:work_files:f1/a,x:work_files:f1/b,x:workspace:w1/a,x:workspace:w1/b",
		"marks x:skill:s1/a,x:skill:s1/b,x:work_files:f1/a,x:work_files:f1/b,x:workspace:w1/a,x:workspace:w1/b", "ckpt",
	}, f.log, "J2: owned items, then the owner's cleaners, then the owner newest first; each removal marked before it (U2a)")
	require.Equal(t, []bool{true, true, true, true}, f.guards, "every Undo ran with h.Run().Guard set")
	require.Nil(t, f.h.Run().Guard, "the guard is cleared after the call")
	for _, it := range f.loop.Items() {
		require.Equal(t, omnpkg.ItemStateUndone, it.State, "%s/%d", it.Ref, it.Phase)
	}
	require.Empty(t, f.store)
	marks := f.loop.UndoMarks()
	require.Len(t, marks, 6)
	require.Equal(t, []string{omnpkg.UndoEndAbsent}, marks["x:skill:s1/b"])
}

func TestImportUndoPerson_LateChangeKeepsAndCheckpointsFirst(t *testing.T) {
	f := newPersonFixture()
	decided(t, f, personEls(), personOwners)
	f.files.beforeUndo["work_files:f1"] = func() { f.store["x:work_files:f1/a"] = "edited" }
	require.Empty(t, f.loop.UndoPerson(context.Background()))
	require.Equal(t, []string{
		"undo work_files:f1 10",
		"ckpt workspace:w1/30=kept:holds_changed_item workspace:w1/60=kept:holds_changed_item work_files:f1/10=kept:changed_during_undo",
		"undo skill:s1 10", "marks x:skill:s1/a", "marks x:skill:s1/a,x:skill:s1/b", "ckpt workspace:w1/30=kept:holds_changed_item workspace:w1/60=kept:holds_changed_item work_files:f1/10=kept:changed_during_undo",
	}, f.log, "U2c: kept, containment, checkpoint before anything else is removed; no cleaner and no removal of the owner")
	require.Equal(t, "edited", f.store["x:work_files:f1/a"], "the edit survives")
	require.Contains(t, f.store, "x:workspace:w1/a")
	require.Equal(t, omnpkg.ItemStateUndone, f.item(t, "skill:s1", 10).State, "the rest of the import is undone")
}

func TestImportUndoPerson_HalfRemovedItemIsRemovalInterrupted(t *testing.T) {
	f := newPersonFixture()
	decided(t, f, personEls(), personOwners)
	f.skill.afterFirst["skill:s1"] = func() { f.store["x:skill:s1/b"] = "edited" }
	require.Empty(t, f.loop.UndoPerson(context.Background()))
	it := f.item(t, "skill:s1", 10)
	require.Equal(t, omnpkg.ItemStateKept, it.State)
	require.Equal(t, omnpkg.UndoKeptRemovalInterrupted, it.KeptReason, "the call had marked a part: the rest is kept")
	require.Equal(t, "edited", f.store["x:skill:s1/b"])
	require.Equal(t, omnpkg.ItemStateUndone, f.item(t, "workspace:w1", 30).State, "an earlier late change does not reach other items")
}

func TestImportUndoPerson_CleanerRefusalKeepsOwner(t *testing.T) {
	f := newPersonFixture()
	decided(t, f, personEls(), personOwners)
	f.mem.cleanErr = &omnpkg.PartChangedError{Part: "memory:w1/note"}
	require.Empty(t, f.loop.UndoPerson(context.Background()))
	for _, ph := range []int{30, 60} {
		it := f.item(t, "workspace:w1", ph)
		require.Equal(t, omnpkg.ItemStateKept, it.State)
		require.Equal(t, omnpkg.UndoKeptChangedDuringUndo, it.KeptReason)
	}
	require.NotContains(t, f.log, "undo workspace:w1 60", "the owner is not removed")
	require.Equal(t, omnpkg.ItemStateUndone, f.item(t, "work_files:f1", 10).State, "its children already undone stay undone")
	require.Equal(t, omnpkg.ItemStateUndone, f.item(t, "skill:s1", 10).State)
}

func TestImportUndoPerson_CleanerFailureLeavesOwner(t *testing.T) {
	f := newPersonFixture()
	decided(t, f, personEls(), personOwners)
	f.mem.cleanErr = errors.New("locked")
	errs := f.loop.UndoPerson(context.Background())
	require.Len(t, errs, 1)
	var ue *omnpkg.ItemUndoError
	require.ErrorAs(t, errs[0], &ue)
	require.Equal(t, "workspace:w1", ue.Item.Ref)
	require.NotContains(t, f.log, "undo workspace:w1 60")
	require.NotContains(t, f.log, "undo workspace:w1 30")
	require.Equal(t, omnpkg.ItemStatePublished, f.item(t, "workspace:w1", 60).State, "keeps its state for the next attempt")
	require.Equal(t, omnpkg.ItemStateWritten, f.item(t, "workspace:w1", 30).State, "keeps its state for the next attempt")
	require.Equal(t, omnpkg.ItemStateUndone, f.item(t, "skill:s1", 10).State)
}

func TestImportUndoPerson_MarkWriteFailureStops(t *testing.T) {
	f := newPersonFixture()
	decided(t, f, personEls(), personOwners)
	f.markErr = errors.New("disk full")
	before := f.loop.Items()
	errs := f.loop.UndoPerson(context.Background())
	require.Len(t, errs, 2, "the item and the stop")
	require.ErrorContains(t, errs[0], "disk full")
	require.Equal(t, []string{"undo work_files:f1 10"}, f.log, "nothing removed, nothing else called")
	require.Len(t, f.store, 6)
	require.Equal(t, before, f.loop.Items(), "every item keeps its state")
	require.Empty(t, f.loop.UndoMarks())
}

func TestImportUndoPerson_CleanOwnerRunsEveryCleanerOfTheType(t *testing.T) {
	f := newPersonFixture()
	f.run(t, personEls(), personOwners)
	g := f.loop.Guard(omnpkg.UndoParts{"x:agent:a1/a": "h"})
	require.NoError(t, f.loop.CleanOwner(context.Background(), omnpkg.ElementRef{Type: "agent", ID: "a1"}, "new-a1", g))
	require.Equal(t, []string{"clean agent_memory agent:a1 new-a1 guard=true"}, f.log, "only kinds owned by agents")
	require.NoError(t, g.Mark(map[string]string{"x:agent:a1/a": omnpkg.UndoEndAbsent}))
	require.Equal(t, omnpkg.UndoMarks{"x:agent:a1/a": {omnpkg.UndoEndAbsent}}, f.loop.UndoMarks(), "the guard marks into the loop's journal marks")
}

// An owned item is compared with its owner's Baseline (base I30, U2g); an
// owner of this loop with no Baseline keeps the owner and every item it owns,
// all final_state_not_recorded (base U2: "a missing baseline ... means
// kept"; B5-28). Nothing of theirs is checked, removed or cleaned, and no
// Baseline is made up at undo time. Other items are still undone.
func TestImportUndoPerson_OwnedItemsOfOwnerWithoutBaselineAreKept(t *testing.T) {
	f := newPersonFixture()
	els := append(personEls(), loopEl("agent_memory", "m1"))
	owners := map[string]string{"work_files:f1": "workspace:w1", "agent_memory:m1": "workspace:w1"}
	f.run(t, els, owners)
	ctx := context.Background()
	// No TakeBaseline: the owner's baseline was never recorded.
	require.Empty(t, f.loop.DecidePerson(ctx))
	require.Equal(t, []string{"changed skill:s1 10 baseline=0"}, f.log, "only the item outside the owner is checked")
	kept := []struct {
		ref   string
		phase int
	}{{"workspace:w1", 30}, {"workspace:w1", 60}, {"work_files:f1", 10}, {"agent_memory:m1", 20}}
	for _, k := range kept {
		it := f.item(t, k.ref, k.phase)
		require.Equal(t, omnpkg.ItemStateKept, it.State, "%s/%d", k.ref, k.phase)
		require.Equal(t, omnpkg.UndoKeptFinalStateMissing, it.KeptReason, "%s/%d", k.ref, k.phase)
		require.Nil(t, it.Approved, "%s/%d: a kept item has no Approved", k.ref, k.phase)
	}
	require.Equal(t, omnpkg.ItemStatePublished, f.item(t, "skill:s1", 10).State, "an item outside the owner is still undone")
	require.Empty(t, f.loop.KeptOwners(), "the owner is an item of this loop")

	f.log = nil
	require.Empty(t, f.loop.UndoPerson(ctx))
	require.Equal(t, []string{"undo skill:s1 10"}, filterLog(f.log, "undo ", "clean "), "only the skill is undone; no cleaner runs")
	for _, ref := range []string{"workspace:w1", "work_files:f1", "agent_memory:m1"} {
		require.Len(t, f.ws.live(ref), 2, "%s: nothing removed", ref)
	}
	require.Empty(t, f.ws.live("skill:s1"), "the skill was removed")
	for _, it := range f.loop.Items() {
		require.Nil(t, it.Baseline, "%s/%d: no baseline is made up at undo time", it.Ref, it.Phase)
	}
}

func filterLog(log []string, prefixes ...string) []string {
	out := []string{}
	for _, l := range log {
		for _, p := range prefixes {
			if strings.HasPrefix(l, p) {
				out = append(out, l)
				break
			}
		}
	}
	return out
}
