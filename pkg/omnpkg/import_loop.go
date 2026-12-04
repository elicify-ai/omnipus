package omnpkg

// import_loop.go — epic #1094 landing 1, base S9 (loops and phases) with S8
// write-ahead (W2): the kind-agnostic part of the import loop. The gateway
// drives the phases and runs the agents itself (phases 20 and 40, landed B2
// path); this file plans every other kind and writes, publishes and undoes
// their journal items. It names no kind.

import (
	"context"
	"errors"
	"fmt"
	"sort"
)

// ImportPlan is the merged plan of every non-agent kind of a bundle (S9
// allocation order, steps 2, 3 and 5).
type ImportPlan struct {
	Kinds       []KindPlanOf
	Items       []JournalItem // every kind's items, in kind order then plan order
	Rows        []ItemRow     // preview rows, in kind order
	Renames     ImportRenames
	JoinTargets map[string]string
	targets     map[string]string
}

// KindPlanOf is one kind's plan with its type.
type KindPlanOf struct {
	Type string
	Plan KindPlan
}

// TargetOf answers the planned target of a bundle ref (TargetLookup).
func (p *ImportPlan) TargetOf(ref string) (string, bool) {
	id, ok := p.targets[ref]
	return id, ok
}

// SetTarget adds or replaces the target of ref (the caller adds the agents
// after their IDs are minted).
func (p *ImportPlan) SetTarget(ref, id string) {
	if p.targets == nil {
		p.targets = map[string]string{}
	}
	p.targets[ref] = id
}

// PlanKinds runs Plan of every kind in kinds (nil means Kinds()) that has
// elements in els, in the given order, and merges the renames and the join
// targets. Agent elements and elements of a type no kind registers are left
// out (the caller plans agents; unknown types are skipped by the reader).
// The targets each kind returns are visible to later kinds through
// h.Run().Targets when the caller wires it to the returned plan.
func PlanKinds(ctx context.Context, h Host, kinds []ItemKind, els []ManifestElement, payload PayloadSource, preview bool) (*ImportPlan, error) {
	plan := &ImportPlan{}
	if err := PlanKindsInto(ctx, h, plan, kinds, els, payload, preview); err != nil {
		return nil, err
	}
	return plan, nil
}

// PlanKindsInto is PlanKinds into a plan the caller made first, so the
// targets it already holds (the agents' minted IDs, S9 step 1) and those of
// the kinds planned earlier are visible to every Plan when the caller sets
// h.Run().Targets to plan.
func PlanKindsInto(ctx context.Context, h Host, plan *ImportPlan, kinds []ItemKind, els []ManifestElement, payload PayloadSource, preview bool) error {
	if kinds == nil {
		kinds = Kinds()
	}
	if plan.targets == nil {
		plan.targets = map[string]string{}
	}
	for _, k := range kinds {
		info := k.Info()
		var mine []ManifestElement
		for _, el := range els {
			if el.Type == info.Type {
				mine = append(mine, el)
			}
		}
		if len(mine) == 0 {
			continue
		}
		kp, err := k.Plan(ctx, h, mine, payload, preview)
		if err != nil {
			return err
		}
		for _, it := range kp.Items {
			plan.targets[it.Ref] = it.Target
		}
		if err := mergeRenames(&plan.Renames, kp.Renames); err != nil {
			return fmt.Errorf("omnpkg: kind %s: %w", info.Type, err)
		}
		for ref, ws := range kp.JoinTargets {
			if plan.JoinTargets == nil {
				plan.JoinTargets = map[string]string{}
			}
			if prev, dup := plan.JoinTargets[ref]; dup && prev != ws {
				return fmt.Errorf("omnpkg: kind %s: join target of %s planned twice", info.Type, ref)
			}
			plan.JoinTargets[ref] = ws
		}
		plan.Items = append(plan.Items, kp.Items...)
		plan.Rows = append(plan.Rows, kp.Rows...)
		plan.Kinds = append(plan.Kinds, KindPlanOf{Type: info.Type, Plan: kp})
	}
	return nil
}

func mergeRenames(dst *ImportRenames, src ImportRenames) error {
	var err error
	if dst.Skills, err = mergeRenameMap(dst.Skills, src.Skills); err != nil {
		return err
	}
	dst.Connectors, err = mergeRenameMap(dst.Connectors, src.Connectors)
	return err
}

func mergeRenameMap(dst, src map[string]string) (map[string]string, error) {
	for k, v := range src {
		if dst == nil {
			dst = map[string]string{}
		}
		if prev, dup := dst[k]; dup && prev != v {
			return nil, fmt.Errorf("rename of %q planned twice (%q and %q)", k, prev, v)
		}
		dst[k] = v
	}
	return dst, nil
}

// ImportLoop writes, publishes and undoes the journal items of the non-agent
// kinds of one apply. Checkpoint persists the whole item list (the journal)
// and is called before every side effect and after it (S8 W2).
type ImportLoop struct {
	h          Host
	kinds      map[string]ItemKind
	payload    PayloadSource
	items      []JournalItem
	checkpoint func([]JournalItem) error
	targets    map[string]string
	wrote      bool
	started    map[int]int // item position → start sequence (1, 2, …)
	seq        int
	failed     int // position of the item whose step failed; -1 none
}

// errFirstItemRefused marks J1: the first item of the first non-empty phase
// was refused by its kind's own create rule and nothing was written.
var errFirstItemRefused = errors.New("omnpkg: first item refused")

// IsFirstItemRefusal reports J1 (answer 422 element_not_creatable, nothing
// written, the staging stays usable).
func IsFirstItemRefusal(err error) bool { return errors.Is(err, errFirstItemRefused) }

// NewImportLoop returns the loop over items (copied). kinds nil means Kinds().
func NewImportLoop(h Host, kinds []ItemKind, payload PayloadSource, items []JournalItem, checkpoint func([]JournalItem) error) *ImportLoop {
	if kinds == nil {
		kinds = Kinds()
	}
	l := &ImportLoop{h: h, kinds: map[string]ItemKind{}, payload: payload, checkpoint: checkpoint,
		items: append([]JournalItem(nil), items...), targets: map[string]string{}, started: map[int]int{}, failed: -1}
	for _, k := range kinds {
		l.kinds[k.Info().Type] = k
	}
	for i := range l.items {
		l.items[i].Phase = l.itemPhase(l.items[i])
		l.targets[l.items[i].Ref] = l.items[i].Target
	}
	return l
}

// Items returns a copy of the items with their current states.
func (l *ImportLoop) Items() []JournalItem { return append([]JournalItem(nil), l.items...) }

// Wrote reports that a side effect was started (an item reached applying
// with its Write called).
func (l *ImportLoop) Wrote() bool { return l.wrote }

// Failed returns the item whose Write or Publish failed (the failed_ref of
// the undone answer); ok is false when no step failed.
func (l *ImportLoop) Failed() (JournalItem, bool) {
	if l.failed < 0 {
		return JournalItem{}, false
	}
	return l.items[l.failed], true
}

// SetTarget records the target of an owner ref the loop does not plan
// (agents), so OwnerTarget can be filled before Write (B6 R4).
func (l *ImportLoop) SetTarget(ref, id string) { l.targets[ref] = id }

func (l *ImportLoop) itemPhase(it JournalItem) int {
	if it.Phase != 0 {
		return it.Phase
	}
	if k, ok := l.kinds[it.Kind]; ok {
		return k.Info().WritePhase
	}
	return 0
}

func (l *ImportLoop) save() error { return l.checkpoint(l.Items()) }

// RunPhase handles phase kind by kind (KindInfo.Order, then Type): it writes
// the kind's items of the phase (plan order), then, when the phase is the
// kind's PublishPhase, publishes them. A failure stops at once with the
// failing item applying (or refused for J1); the caller undoes.
func (l *ImportLoop) RunPhase(ctx context.Context, phase int) error {
	for _, typ := range l.kindOrder() {
		k := l.kinds[typ]
		if idx := l.indexes(typ, phase, ItemStatePlanned); len(idx) > 0 {
			if err := l.writeKind(ctx, k, idx); err != nil {
				return err
			}
		}
		if k.Info().PublishPhase == phase {
			if err := l.publishKind(ctx, k, typ); err != nil {
				return err
			}
		}
	}
	return nil
}

// publishKind publishes, per ref, the item written last (highest phase):
// a kind with items in several phases (workspace 30 and 60) publishes once.
func (l *ImportLoop) publishKind(ctx context.Context, k ItemKind, typ string) error {
	last := map[string]int{}
	var order []string
	for _, i := range l.indexes(typ, 0, ItemStateWritten) {
		ref := l.items[i].Ref
		j, seen := last[ref]
		if !seen {
			order = append(order, ref)
		}
		if !seen || l.items[i].Phase > l.items[j].Phase {
			last[ref] = i
		}
	}
	for _, ref := range order {
		i := last[ref]
		if err := k.Publish(ctx, l.h, &l.items[i]); err != nil {
			l.failed = i
			return fmt.Errorf("omnpkg: publish %s: %w", ref, err)
		}
		l.items[i].State = ItemStatePublished
		if err := l.save(); err != nil {
			return fmt.Errorf("omnpkg: checkpoint after publish of %s: %w", ref, err)
		}
	}
	return nil
}

func (l *ImportLoop) writeKind(ctx context.Context, k ItemKind, idx []int) error {
	for _, i := range idx {
		if owner := l.items[i].Owner; owner != "" {
			if id, ok := l.targets[owner]; ok {
				l.items[i].OwnerTarget = id
			}
		}
		l.items[i].State = ItemStateApplying
		l.seq++
		l.started[i] = l.seq
	}
	if err := l.save(); err != nil { // W2: applying is durable before the side effect
		for _, i := range idx {
			l.items[i].State = ItemStatePlanned
		}
		return fmt.Errorf("omnpkg: checkpoint before write: %w", err)
	}
	if bw, ok := k.(BatchWriter); ok {
		ptrs := make([]*JournalItem, 0, len(idx))
		for _, i := range idx {
			ptrs = append(ptrs, &l.items[i])
		}
		first := !l.wrote
		l.wrote = true
		if err := bw.WriteBatch(ctx, l.h, ptrs, l.payload); err != nil {
			return l.writeFailed(first, idx, err)
		}
	} else {
		for _, i := range idx {
			first := !l.wrote
			l.wrote = true
			if err := k.Write(ctx, l.h, &l.items[i], l.payload); err != nil {
				return l.writeFailed(first, []int{i}, err)
			}
			l.items[i].State = ItemStateWritten
			if err := l.save(); err != nil {
				return fmt.Errorf("omnpkg: checkpoint after write of %s: %w", l.items[i].Ref, err)
			}
		}
		return nil
	}
	for _, i := range idx {
		l.items[i].State = ItemStateWritten
	}
	if err := l.save(); err != nil {
		return fmt.Errorf("omnpkg: checkpoint after write: %w", err)
	}
	return nil
}

// writeFailed classifies a Write error: the kind's own create-rule refusal
// with nothing written (element_not_creatable) on the very first side effect
// is J1; anything else may have written and is undone by the caller.
func (l *ImportLoop) writeFailed(first bool, idx []int, err error) error {
	l.failed = idx[0]
	err = fmt.Errorf("omnpkg: write %s: %w", l.items[idx[0]].Ref, err)
	var pe *PackageError
	if !errors.As(err, &pe) || pe.Code != CodeElementNotCreatable {
		return err
	}
	for _, i := range idx {
		l.items[i].State = ItemStateRefused
	}
	if first {
		// J1: nothing was written; the caller drops the journal entirely.
		l.wrote = false
		return fmt.Errorf("%w: %w", errFirstItemRefused, err)
	}
	if cerr := l.save(); cerr != nil {
		return errors.Join(err, fmt.Errorf("omnpkg: checkpoint after refusal: %w", cerr))
	}
	return err
}

// ItemUndoError is one item whose undo failed; the item keeps its state.
type ItemUndoError struct {
	Item JournalItem
	Err  error
}

func (e *ItemUndoError) Error() string { return fmt.Sprintf("omnpkg: undo %s: %v", e.Item.Ref, e.Err) }
func (e *ItemUndoError) Unwrap() error { return e.Err }

// Undo undoes, newest first, every item whose phase is selected and whose
// state shows a side effect may have happened (applying, written,
// published), continuing past failures (J2, UndoAutomatic). An undone item
// is checkpointed undone; a failed one keeps its state and is reported as
// an *ItemUndoError (a failed checkpoint after an undo is a plain error).
func (l *ImportLoop) Undo(ctx context.Context, selected func(phase int) bool) []error {
	var errs []error
	for _, i := range l.newestFirst() {
		it := l.items[i]
		switch it.State {
		case ItemStateApplying, ItemStateWritten, ItemStatePublished:
		default:
			continue
		}
		if !selected(it.Phase) {
			continue
		}
		k, ok := l.kinds[it.Kind]
		if !ok {
			errs = append(errs, &ItemUndoError{Item: it, Err: fmt.Errorf("kind %q is not registered", it.Kind)})
			continue
		}
		if err := k.Undo(ctx, l.h, it); err != nil {
			errs = append(errs, &ItemUndoError{Item: it, Err: err})
			continue
		}
		l.items[i].State = ItemStateUndone
		if err := l.save(); err != nil {
			errs = append(errs, fmt.Errorf("omnpkg: checkpoint after undo of %s: %w", it.Ref, err))
		}
	}
	return errs
}

// newestFirst is the item positions in J2 undo order: reverse phase order,
// and inside a phase the item started last first (start order recorded by
// writeKind; items loaded without it fall back to reverse plan order).
func (l *ImportLoop) newestFirst() []int {
	out := make([]int, len(l.items))
	for i := range out {
		out[i] = i
	}
	sort.SliceStable(out, func(a, b int) bool {
		ia, ib := l.items[out[a]], l.items[out[b]]
		if ia.Phase != ib.Phase {
			return ia.Phase > ib.Phase
		}
		sa, sb := l.started[out[a]], l.started[out[b]]
		if sa != sb {
			return sa > sb
		}
		return out[a] > out[b]
	})
	return out
}

// kindOrder is the item kinds in KindInfo.Order, then Type.
func (l *ImportLoop) kindOrder() []string {
	out := make([]string, 0, len(l.kinds))
	for t := range l.kinds {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := l.kinds[out[i]].Info(), l.kinds[out[j]].Info()
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		return a.Type < b.Type
	})
	return out
}

// indexes are the positions of typ's items in state (phase 0 = any phase).
func (l *ImportLoop) indexes(typ string, phase int, state string) []int {
	var out []int
	for i, it := range l.items {
		if it.Kind == typ && it.State == state && (phase == 0 || it.Phase == phase) {
			out = append(out, i)
		}
	}
	return out
}
