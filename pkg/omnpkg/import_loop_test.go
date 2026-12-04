package omnpkg_test

// import_loop_test.go — epic #1094 landing 1, base S9 (loops and phases) and
// S8 (journal items, write-ahead): the kind-agnostic import loop.
//
// Oracle: spec-base S9 allocation order (each kind's Plan in Order; renames
// merged), the phase table (10 before agents, 20 owned, 30, 40 agents, 60
// last; Publish in the kind's PublishPhase; one item per phase of
// KindInfo.Phases), J1 (a refusal by the first item's own create rule with
// nothing written is element_not_creatable) and J2 (a later failure undoes
// newest first), and S8 W2 (the item is checkpointed applying before its side
// effect and written after it). The fake kinds record every call; no real
// kind is registered or touched.

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// loopKind is a fake ItemKind that records calls into a shared log.
type loopKind struct {
	info     omnpkg.KindInfo
	log      *[]string
	renames  omnpkg.ImportRenames
	join     map[string]string
	writeErr map[string]error // ref → error from Write
	undoErr  map[string]error
	lookup   []string // refs whose target Plan reads through h.Run().Targets
}

func (k *loopKind) Info() omnpkg.KindInfo                             { return k.info }
func (k *loopKind) Catalog(omnpkg.Host) ([]omnpkg.CatalogItem, error) { return nil, nil }
func (k *loopKind) Dependencies(omnpkg.Host, []omnpkg.ElementRef) ([]omnpkg.ElementRef, error) {
	return nil, nil
}
func (k *loopKind) Owned(omnpkg.Host, omnpkg.ElementRef, []string) ([]omnpkg.ElementRef, error) {
	return nil, nil
}
func (k *loopKind) Collect(context.Context, omnpkg.Host, []omnpkg.ElementRef) (omnpkg.KindCapture, error) {
	return omnpkg.KindCapture{}, nil
}
func (k *loopKind) Check(omnpkg.ManifestElement, *omnpkg.Manifest, omnpkg.PayloadSource) error {
	return nil
}

func (k *loopKind) Plan(_ context.Context, h omnpkg.Host, els []omnpkg.ManifestElement, _ omnpkg.PayloadSource, preview bool) (omnpkg.KindPlan, error) {
	*k.log = append(*k.log, fmt.Sprintf("plan %s %d preview=%v", k.info.Type, len(els), preview))
	for _, ref := range k.lookup {
		id, ok := h.Run().Targets.TargetOf(ref)
		*k.log = append(*k.log, fmt.Sprintf("lookup %s=%s %v", ref, id, ok))
	}
	var kp omnpkg.KindPlan
	phases := k.info.Phases
	if len(phases) == 0 {
		phases = []int{k.info.WritePhase}
	}
	for _, el := range els {
		ref := el.Type + ":" + el.SourceID
		for _, ph := range phases {
			kp.Items = append(kp.Items, omnpkg.JournalItem{Ref: ref, Kind: el.Type, Target: "t-" + el.SourceID,
				Action: omnpkg.ItemActionAdd, State: omnpkg.ItemStatePlanned, Phase: ph})
		}
		kp.Rows = append(kp.Rows, omnpkg.ItemRow{Ref: ref, Kind: el.Type, SourceID: el.SourceID, Name: el.SourceID, Action: "add"})
	}
	kp.Renames = k.renames
	kp.JoinTargets = k.join
	return kp, nil
}

func (k *loopKind) Write(_ context.Context, _ omnpkg.Host, it *omnpkg.JournalItem, _ omnpkg.PayloadSource) error {
	*k.log = append(*k.log, fmt.Sprintf("write %s %d state=%s", it.Ref, it.Phase, it.State))
	return k.writeErr[it.Ref]
}

func (k *loopKind) Publish(_ context.Context, _ omnpkg.Host, it *omnpkg.JournalItem) error {
	*k.log = append(*k.log, fmt.Sprintf("publish %s %d", it.Ref, it.Phase))
	return nil
}

func (k *loopKind) Undo(_ context.Context, _ omnpkg.Host, it omnpkg.JournalItem) error {
	*k.log = append(*k.log, fmt.Sprintf("undo %s %d", it.Ref, it.Phase))
	return k.undoErr[it.Ref]
}

func (k *loopKind) Present(context.Context, omnpkg.Host, omnpkg.JournalItem) (bool, error) {
	return true, nil
}

// batchKind adds WriteBatch (r3 I6).
type batchKind struct{ *loopKind }

func (k batchKind) WriteBatch(_ context.Context, _ omnpkg.Host, items []*omnpkg.JournalItem, _ omnpkg.PayloadSource) error {
	refs := ""
	for _, it := range items {
		refs += it.Ref + ","
	}
	*k.log = append(*k.log, fmt.Sprintf("batch %s %s", k.info.Type, refs))
	return nil
}

func loopEl(typ, id string) omnpkg.ManifestElement {
	return omnpkg.ManifestElement{Type: typ, SourceID: id}
}

type loopFixture struct {
	log   []string
	skill *loopKind
	conn  *loopKind
	ws    *loopKind
	kinds []omnpkg.ItemKind
}

func newLoopFixture() *loopFixture {
	f := &loopFixture{}
	f.skill = &loopKind{info: omnpkg.KindInfo{Type: "skill", Order: 20, WritePhase: 10, PublishPhase: 10}, log: &f.log,
		renames: omnpkg.ImportRenames{Skills: map[string]string{"notes": "notes-imported"}}}
	f.conn = &loopKind{info: omnpkg.KindInfo{Type: "connector", Order: 30, WritePhase: 10, PublishPhase: 10}, log: &f.log,
		renames: omnpkg.ImportRenames{Connectors: map[string]string{"github": "github-2"}}}
	f.ws = &loopKind{info: omnpkg.KindInfo{Type: "workspace", Order: 10, WritePhase: 30, Phases: []int{30, 60}, PublishPhase: 60},
		log: &f.log, join: map[string]string{"agent:a1": "t-w1"}}
	f.kinds = []omnpkg.ItemKind{f.ws, f.skill, batchKind{f.conn}}
	return f
}

func TestImportLoop_PlanKinds(t *testing.T) {
	f := newLoopFixture()
	h := newFakeHost(t)
	els := []omnpkg.ManifestElement{loopEl("agent", "a1"), loopEl("skill", "notes"), loopEl("connector", "github"),
		loopEl("workspace", "w1"), loopEl("unknown_kind", "x")}
	plan, err := omnpkg.PlanKinds(context.Background(), h, f.kinds, els, nil, true)
	require.NoError(t, err)
	require.Equal(t, []string{"plan workspace 1 preview=true", "plan skill 1 preview=true", "plan connector 1 preview=true"}, f.log,
		"each kind with elements plans once, in the given (Order) sequence; agents and unregistered types are not a kind's")
	require.Equal(t, map[string]string{"notes": "notes-imported"}, plan.Renames.Skills, "S9 step 3: renames merged")
	require.Equal(t, map[string]string{"github": "github-2"}, plan.Renames.Connectors)
	require.Equal(t, map[string]string{"agent:a1": "t-w1"}, plan.JoinTargets, "S9 step 5: join targets merged")
	require.Len(t, plan.Items, 4, "one item per phase: workspace 30 and 60, skill 10, connector 10")
	require.Equal(t, []string{"workspace:w1", "skill:notes", "connector:github"}, refsOfRows(plan.Rows))
	tgt, ok := plan.TargetOf("skill:notes")
	require.True(t, ok)
	require.Equal(t, "t-notes", tgt, "every planned item is in the target lookup")
	_, ok = plan.TargetOf("agent:a1")
	require.False(t, ok, "agents are added by the caller after their IDs are minted")
}

// S9 allocation order: the agents' IDs are minted first and every kind's Plan
// sees them and the targets of the kinds planned before it.
func TestImportLoop_PlanKindsIntoSeesSeededAndEarlierTargets(t *testing.T) {
	f := newLoopFixture()
	f.skill.lookup = []string{"agent:a1", "workspace:w1", "connector:github"}
	h := newFakeHost(t)
	plan := &omnpkg.ImportPlan{}
	plan.SetTarget("agent:a1", "new-a1")
	h.RunCtx.Targets = plan
	require.NoError(t, omnpkg.PlanKindsInto(context.Background(), h, plan, f.kinds,
		[]omnpkg.ManifestElement{loopEl("workspace", "w1"), loopEl("skill", "notes"), loopEl("connector", "github")}, nil, false))
	require.Equal(t, []string{"plan workspace 1 preview=false", "plan skill 1 preview=false",
		"lookup agent:a1=new-a1 true", "lookup workspace:w1=t-w1 true", "lookup connector:github= false",
		"plan connector 1 preview=false"}, f.log, "seeded agent and earlier kind visible; a later kind is not planned yet")
	id, ok := plan.TargetOf("agent:a1")
	require.True(t, ok)
	require.Equal(t, "new-a1", id, "the seed is kept")
}

func refsOfRows(rows []omnpkg.ItemRow) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Ref)
	}
	return out
}

func TestImportLoop_PlanKindsConflictingRename(t *testing.T) {
	f := newLoopFixture()
	other := &loopKind{info: omnpkg.KindInfo{Type: "skill2", Order: 25, WritePhase: 10, PublishPhase: 10}, log: &f.log,
		renames: omnpkg.ImportRenames{Skills: map[string]string{"notes": "something-else"}}}
	_, err := omnpkg.PlanKinds(context.Background(), newFakeHost(t), []omnpkg.ItemKind{f.skill, other},
		[]omnpkg.ManifestElement{loopEl("skill", "notes"), loopEl("skill2", "n2")}, nil, false)
	require.Error(t, err, "two kinds renaming one key differently is an engine defect, never a silent pick")
}

func runLoop(t *testing.T, f *loopFixture, els []omnpkg.ManifestElement) (*omnpkg.ImportLoop, *[]string) {
	t.Helper()
	h := newFakeHost(t)
	plan, err := omnpkg.PlanKinds(context.Background(), h, f.kinds, els, nil, false)
	require.NoError(t, err)
	var checkpoints []string
	loop := omnpkg.NewImportLoop(h, f.kinds, nil, plan.Items, func(items []omnpkg.JournalItem) error {
		s := ""
		for _, it := range items {
			s += fmt.Sprintf("%s/%d=%s ", it.Ref, it.Phase, it.State)
		}
		checkpoints = append(checkpoints, s)
		return nil
	})
	return loop, &checkpoints
}

func TestImportLoop_PhasesWriteAheadAndPublish(t *testing.T) {
	f := newLoopFixture()
	els := []omnpkg.ManifestElement{loopEl("skill", "notes"), loopEl("connector", "github"), loopEl("workspace", "w1")}
	loop, checkpoints := runLoop(t, f, els)
	f.log = nil
	ctx := context.Background()
	for _, ph := range []int{10, 20, 30, 40, 50, 60} {
		require.NoError(t, loop.RunPhase(ctx, ph))
	}
	require.Equal(t, []string{
		"write skill:notes 10 state=applying",
		"publish skill:notes 10",
		"batch connector connector:github,",
		"publish connector:github 10",
		"write workspace:w1 30 state=applying",
		"write workspace:w1 60 state=applying",
		"publish workspace:w1 60",
	}, f.log, "phase order; Write sees the item already applying (W2); WriteBatch once per kind and phase; Publish in PublishPhase")
	require.NotEmpty(t, *checkpoints)
	require.Contains(t, (*checkpoints)[0], "skill:notes/10=applying", "the first checkpoint is before the first side effect")
	for _, it := range loop.Items() {
		want := omnpkg.ItemStatePublished
		if it.Ref == "workspace:w1" && it.Phase == 30 {
			want = omnpkg.ItemStateWritten // published once, in its last phase (60)
		}
		require.Equal(t, want, it.State, "%s/%d", it.Ref, it.Phase)
	}
	require.True(t, loop.Wrote(), "something was written")
}

func TestImportLoop_FirstItemRefusedWritesNothing(t *testing.T) {
	f := newLoopFixture()
	f.skill.writeErr = map[string]error{"skill:notes": &omnpkg.PackageError{Code: omnpkg.CodeElementNotCreatable}}
	loop, _ := runLoop(t, f, []omnpkg.ManifestElement{loopEl("skill", "notes"), loopEl("connector", "github")})
	err := loop.RunPhase(context.Background(), 10)
	require.Error(t, err)
	require.True(t, omnpkg.IsFirstItemRefusal(err), "J1: the first item refused by its own rule")
	require.False(t, loop.Wrote(), "nothing was written")
	require.Equal(t, omnpkg.ItemStateRefused, loop.Items()[0].State)
	var pe *omnpkg.PackageError
	require.ErrorAs(t, err, &pe, "the kind's own refusal is the answer")
	require.Equal(t, omnpkg.CodeElementNotCreatable, pe.Code)
}

func TestImportLoop_LaterFailureUndoesNewestFirst(t *testing.T) {
	f := newLoopFixture()
	f.ws.writeErr = map[string]error{"workspace:w1": errors.New("disk full")}
	loop, _ := runLoop(t, f, []omnpkg.ManifestElement{loopEl("skill", "notes"), loopEl("connector", "github"), loopEl("workspace", "w1")})
	ctx := context.Background()
	require.NoError(t, loop.RunPhase(ctx, 10))
	err := loop.RunPhase(ctx, 30)
	require.Error(t, err)
	require.False(t, omnpkg.IsFirstItemRefusal(err), "not the first item: a later failure")
	failed, ok := loop.Failed()
	require.True(t, ok)
	require.Equal(t, "workspace:w1", failed.Ref, "the failed_ref of the undone answer")
	f.log = nil
	errs := loop.Undo(ctx, func(phase int) bool { return true })
	require.Empty(t, errs)
	require.Equal(t, []string{"undo workspace:w1 30", "undo connector:github 10", "undo skill:notes 10"}, f.log,
		"J2: newest first; the failed (applying) item is undone too; planned items are not touched")
	for _, it := range loop.Items() {
		if it.Phase == 60 {
			require.Equal(t, omnpkg.ItemStatePlanned, it.State)
			continue
		}
		require.Equal(t, omnpkg.ItemStateUndone, it.State, it.Ref)
	}
}

func TestImportLoop_UndoContinuesPastFailure(t *testing.T) {
	f := newLoopFixture()
	f.conn.undoErr = map[string]error{"connector:github": errors.New("locked")}
	loop, _ := runLoop(t, f, []omnpkg.ManifestElement{loopEl("skill", "notes"), loopEl("connector", "github")})
	ctx := context.Background()
	require.NoError(t, loop.RunPhase(ctx, 10))
	f.log = nil
	errs := loop.Undo(ctx, func(int) bool { return true })
	require.Len(t, errs, 1)
	var ue *omnpkg.ItemUndoError
	require.ErrorAs(t, errs[0], &ue, "the failed item is named")
	require.Equal(t, "connector:github", ue.Item.Ref)
	require.EqualError(t, ue.Err, "locked")
	for _, it := range loop.Items() {
		if it.Ref == "connector:github" {
			require.Equal(t, omnpkg.ItemStatePublished, it.State, "a failed undo keeps the state")
		}
	}
	require.Equal(t, []string{"undo connector:github 10", "undo skill:notes 10"}, f.log, "a failed undo step does not stop the others")
}

func TestImportLoop_UndoSelectsPhases(t *testing.T) {
	f := newLoopFixture()
	loop, _ := runLoop(t, f, []omnpkg.ManifestElement{loopEl("skill", "notes"), loopEl("workspace", "w1")})
	ctx := context.Background()
	for _, ph := range []int{10, 30} {
		require.NoError(t, loop.RunPhase(ctx, ph))
	}
	f.log = nil
	require.Empty(t, loop.Undo(ctx, func(ph int) bool { return ph > 20 }))
	require.Equal(t, []string{"undo workspace:w1 30"}, f.log, "only the selected phases")
	require.Empty(t, loop.Undo(ctx, func(ph int) bool { return ph <= 20 }))
	require.Equal(t, []string{"undo workspace:w1 30", "undo skill:notes 10"}, f.log, "an undone item is not undone twice")
}

func TestImportLoop_OwnerTargetFilled(t *testing.T) {
	f := newLoopFixture()
	owned := &loopKind{info: omnpkg.KindInfo{Type: "agent_memory", Order: 40, WritePhase: 20, PublishPhase: 20, OwnerTypes: []string{"agent"}}, log: &f.log}
	h := newFakeHost(t)
	plan, err := omnpkg.PlanKinds(context.Background(), h, []omnpkg.ItemKind{owned}, []omnpkg.ManifestElement{loopEl("agent_memory", "a1")}, nil, false)
	require.NoError(t, err)
	plan.Items[0].Owner = "agent:a1"
	loop := omnpkg.NewImportLoop(h, []omnpkg.ItemKind{owned}, nil, plan.Items, func([]omnpkg.JournalItem) error { return nil })
	loop.SetTarget("agent:a1", "new-a1")
	require.NoError(t, loop.RunPhase(context.Background(), 20))
	require.Equal(t, "new-a1", loop.Items()[0].OwnerTarget, "B6 R4: the loop fills OwnerTarget before Write")
}

func TestImportLoop_CheckpointFailureStopsBeforeSideEffect(t *testing.T) {
	f := newLoopFixture()
	h := newFakeHost(t)
	plan, err := omnpkg.PlanKinds(context.Background(), h, f.kinds, []omnpkg.ManifestElement{loopEl("skill", "notes")}, nil, false)
	require.NoError(t, err)
	loop := omnpkg.NewImportLoop(h, f.kinds, nil, plan.Items, func([]omnpkg.JournalItem) error { return errors.New("journal") })
	f.log = nil
	require.Error(t, loop.RunPhase(context.Background(), 10))
	require.Empty(t, f.log, "no Write without a durable applying checkpoint (W2)")
	require.False(t, loop.Wrote())
}
