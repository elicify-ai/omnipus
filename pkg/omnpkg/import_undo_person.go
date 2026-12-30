package omnpkg

// import_undo_person.go — the engine half of "Undo this import" (epic #1094
// landing 1, base S8 U2, U2a, U2c, U2f, U2g; S9 J2). The loop takes the
// owners' baseline after AfterCommit, decides undo or kept for every owned
// item (decide pass, read-only), and undoes the items decided undo with the
// guard set (act pass). The route, the journal state (rolling_back) and the
// agents are the caller's.

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// undoable reports a state whose side effect may have happened (the items
// an undo acts on).
func undoable(state string) bool {
	switch state {
	case ItemStateApplying, ItemStateWritten, ItemStatePublished:
		return true
	}
	return false
}

// ownerKind reports that typ owns another registered kind's items (I36).
func (l *ImportLoop) ownerKind(typ string) bool {
	for _, k := range l.kinds {
		for _, o := range k.Info().OwnerTypes {
			if o == typ {
				return true
			}
		}
	}
	return false
}

// refChains groups the positions of the undoable items by ref, refs in plan
// order of their first item; the last position of a chain is its item of
// the highest phase (the owner's last item, U2g).
func (l *ImportLoop) refChains() (refs []string, chains map[string][]int, last map[string]int) {
	chains, last = map[string][]int{}, map[string]int{}
	for i, it := range l.items {
		if !undoable(it.State) {
			continue
		}
		if _, seen := chains[it.Ref]; !seen {
			refs = append(refs, it.Ref)
		}
		chains[it.Ref] = append(chains[it.Ref], i)
		if j, ok := last[it.Ref]; !ok || it.Phase > l.items[j].Phase {
			last[it.Ref] = i
		}
	}
	return refs, chains, last
}

// TakeBaseline records, after AfterCommit and before the apply answer, the
// footprint parts of every owner item the import wrote as its last item's
// Baseline, and checkpoints them (U2g, I40). It reads the parts with the
// kind's ChangeChecker. An owner whose parts cannot be read, or a failed
// checkpoint, leaves no baseline: the decide pass then keeps that owner
// (final_state_not_recorded). A baseline is never recomputed at undo time.
//
// An owner whose own items ended unchanged still gets a baseline when it owns
// an item the decide pass judges (CA ruling 182 item 1): the same function
// reads it, on the owner's last item of any state.
func (l *ImportLoop) TakeBaseline(ctx context.Context) []error {
	var errs []error
	var set []int
	for _, i := range l.baselineOwners() {
		it := l.items[i]
		if !l.ownerKind(it.Kind) {
			continue
		}
		cc, ok := l.kinds[it.Kind].(ChangeChecker)
		if !ok {
			continue
		}
		_, _, parts, err := cc.Changed(ctx, l.h, it)
		if err != nil {
			errs = append(errs, fmt.Errorf("omnpkg: baseline %s: %w", it.Ref, err))
			continue
		}
		l.items[i].Baseline = cloneParts(parts)
		set = append(set, i)
	}
	if len(set) == 0 {
		return errs
	}
	if err := l.save(); err != nil {
		for _, i := range set {
			l.items[i].Baseline = nil
		}
		errs = append(errs, fmt.Errorf("omnpkg: checkpoint baseline: %w", err))
	}
	return errs
}

// baselineOwners lists the positions that take a baseline: the last item of
// every undoable chain, then, for an owner that is an item of this loop but
// whose own items are all not undoable (a merge that changed nothing), the
// owner's last item (highest phase, any state) when it owns an undoable item.
// TakeBaseline keeps only owner kinds.
func (l *ImportLoop) baselineOwners() []int {
	refs, _, last := l.refChains()
	out := make([]int, 0, len(refs))
	for _, ref := range refs {
		out = append(out, last[ref])
	}
	seen := map[string]bool{}
	for _, it := range l.items {
		o := it.Owner
		if !undoable(it.State) || o == "" || o == it.Ref || seen[o] {
			continue
		}
		seen[o] = true
		if _, judged := last[o]; judged {
			continue
		}
		j := -1
		for k, own := range l.items {
			if own.Ref == o && (j < 0 || own.Phase > l.items[j].Phase) {
				j = k
			}
		}
		if j >= 0 {
			out = append(out, j)
		}
	}
	return out
}

// DecidePerson is the decide pass of person undo (U2): read-only on the
// stores, it sets every undoable item to undo (Approved = the parts its
// kind's ChangeChecker saw) or kept (State kept, KeptReason). The items of
// one chain (one ref in several phases) are decided once, on the last item.
// A change, no ChangeChecker, a missing baseline of an owner or of the
// owner (an item of this loop) of an owned item, a check error
// or a part list over L-V means kept. Containment then keeps every owner
// that holds a kept item (U2c). The caller persists Items() with
// rolling_back (W7) before the act pass. The returned errors are the check
// errors (each item is kept); KeptOwners lists the owners that are not items
// of this loop (agents) that containment keeps.
func (l *ImportLoop) DecidePerson(ctx context.Context) []error {
	refs, chains, last := l.refChains()
	var errs []error
	total := 0
	for _, ref := range refs {
		it := l.items[last[ref]]
		reason, parts, err := l.decideItem(ctx, it)
		if err != nil {
			errs = append(errs, fmt.Errorf("omnpkg: decide %s: %w", ref, err))
		}
		if reason == "" {
			total += len(parts)
			if total > MaxUndoPartsPerImport {
				reason = UndoKeptTooManyParts
			}
		}
		for _, i := range chains[ref] {
			if reason != "" {
				l.items[i].State, l.items[i].KeptReason, l.items[i].Approved = ItemStateKept, reason, nil
				continue
			}
			l.items[i].Approved = cloneParts(parts)
		}
	}
	l.contain()
	return errs
}

func (l *ImportLoop) decideItem(ctx context.Context, it JournalItem) (string, UndoParts, error) {
	cc, ok := l.kinds[it.Kind].(ChangeChecker)
	if !ok {
		return UndoKeptNoChangeChecker, nil, nil
	}
	if l.ownerKind(it.Kind) && it.Baseline == nil {
		return UndoKeptFinalStateMissing, nil, nil
	}
	if it.Owner != "" && it.Owner != it.Ref && l.hasItems(it.Owner) && !l.hasBaseline(it.Owner) {
		// An owned item is compared with its owner's Baseline (I30, U2g);
		// without one it is kept like its owner, never checked (B5-28).
		return UndoKeptFinalStateMissing, nil, nil
	}
	changed, _, parts, err := cc.Changed(ctx, l.h, it)
	switch {
	case err != nil:
		return UndoKeptChangedSinceImport, nil, err
	case changed:
		return UndoKeptChangedSinceImport, nil, nil
	case len(parts) > MaxUndoPartsPerItem:
		return UndoKeptTooManyParts, nil, nil
	}
	return "", parts, nil
}

// contain keeps, transitively, every owner that holds a kept item (U2c): an
// owner that is an item of this loop and still decided undo becomes kept
// (holds_changed_item); an owner that is not (an agent) is recorded for
// KeptOwners.
func (l *ImportLoop) contain() {
	for changed := true; changed; {
		changed = false
		for _, it := range l.items {
			if it.State != ItemStateKept || it.Owner == "" || it.Owner == it.Ref {
				continue
			}
			if !l.hasItems(it.Owner) {
				if _, ok := l.keptOwners[it.Owner]; !ok {
					l.keptOwners[it.Owner] = UndoKeptHoldsChangedItem
				}
				continue
			}
			for i := range l.items {
				if l.items[i].Ref == it.Owner && undoable(l.items[i].State) {
					l.items[i].State, l.items[i].KeptReason, l.items[i].Approved = ItemStateKept, UndoKeptHoldsChangedItem, nil
					changed = true
				}
			}
		}
	}
	l.containTeams()
}

// containTeams keeps every agent of SetUndoAgents that sits on the core team
// of a kept workspace of this loop (CA ruling 186 item 2): the agent's delete
// would take its entry out of that record, and a kept workspace is kept as it
// is (U2b, U2c). The reason is holds_changed_item, holding the workspace's
// bundle ref (KeptOwnerHolds). A record that cannot be read keeps the agent.
func (l *ImportLoop) containTeams() {
	for _, it := range l.items {
		if it.Kind != ElementTypeWorkspace || it.State != ItemStateKept || it.Target == "" {
			continue
		}
		for ref, id := range l.undoAgents {
			if _, kept := l.keptOwners[ref]; kept {
				continue
			}
			if member, err := isTeamMember(l.h.Home(), it.Target, id); err == nil && !member {
				continue
			}
			l.keptOwners[ref] = UndoKeptHoldsChangedItem
			l.keptHolds[ref] = it.Ref
		}
	}
}

// SetUndoAgents gives person undo the import's agents (bundle ref, e.g.
// "agent:<source id>", to the agent's ID on this install), before
// DecidePerson, so containment can keep an agent on a kept workspace's team.
func (l *ImportLoop) SetUndoAgents(agents map[string]string) {
	l.undoAgents = make(map[string]string, len(agents))
	for ref, id := range agents {
		l.undoAgents[ref] = id
	}
}

// KeptOwnerHolds is, for each owner in KeptOwners that containment kept for
// sitting on a kept workspace's team, the bundle ref of that workspace (the
// holds of holds_changed_item). Other kept owners are not listed.
func (l *ImportLoop) KeptOwnerHolds() map[string]string {
	out := make(map[string]string, len(l.keptHolds))
	for k, v := range l.keptHolds {
		out[k] = v
	}
	return out
}

// hasBaseline reports that an item of ref carries the owner's Baseline
// (TakeBaseline puts it on the owner's last item).
func (l *ImportLoop) hasBaseline(ref string) bool {
	for _, it := range l.items {
		if it.Ref == ref && it.Baseline != nil {
			return true
		}
	}
	return false
}

func (l *ImportLoop) hasItems(ref string) bool {
	for _, it := range l.items {
		if it.Ref == ref {
			return true
		}
	}
	return false
}

// KeptOwners is the owners that are not items of this loop (agents) that
// person undo keeps because they hold a kept item (owner ref → reason
// holds_changed_item). The caller must not remove them.
func (l *ImportLoop) KeptOwners() map[string]string {
	out := make(map[string]string, len(l.keptOwners))
	for k, v := range l.keptOwners {
		out[k] = v
	}
	return out
}

// SetUndoMarks gives the loop the journal's UndoMarks (U2f; nil for a new
// undo) and the synced write of the whole map that Mark uses.
func (l *ImportLoop) SetUndoMarks(marks UndoMarks, persist func(UndoMarks) error) {
	l.marks = UndoMarks{}
	for p, ends := range marks {
		l.marks[p] = append([]string(nil), ends...)
	}
	l.persistMarks = persist
}

// UndoMarks returns a copy of the marks written so far.
func (l *ImportLoop) UndoMarks() UndoMarks {
	out := make(UndoMarks, len(l.marks))
	for p, ends := range l.marks {
		out[p] = append([]string(nil), ends...)
	}
	return out
}

// Guard is the person-undo guard over approved whose Mark writes into this
// loop's marks (U2a). The caller uses it for the agents it undoes and for
// CleanOwner of an agent.
func (l *ImportLoop) Guard(approved UndoParts) *UndoGuard {
	return &UndoGuard{Approved: approved, Marks: l.marks, Mark: l.mark}
}

// mark persists the marks plus ends, synced; only after the write succeeded
// are they added to the loop's marks (U2a step 2). A failed write stops the
// act pass (rollback_incomplete).
func (l *ImportLoop) mark(ends map[string]string) error {
	if l.persistMarks == nil {
		l.markErr = errors.New("omnpkg: undo marks have no journal write")
		return l.markErr
	}
	next := l.UndoMarks()
	for p, h := range ends {
		if !containsEnd(next[p], h) {
			next[p] = append(next[p], h)
		}
	}
	if err := l.persistMarks(next); err != nil {
		l.markErr = fmt.Errorf("omnpkg: write undo marks: %w", err)
		return l.markErr
	}
	for p, h := range ends {
		if !containsEnd(l.marks[p], h) {
			l.marks[p] = append(l.marks[p], h)
		}
	}
	l.callMarks += len(ends)
	return nil
}

func containsEnd(ends []string, h string) bool {
	for _, e := range ends {
		if e == h {
			return true
		}
	}
	return false
}

// CleanOwner runs, in kind order, the CleanOwned of every kind whose
// OwnerTypes holds owner.Type (J2, I7), with guard (nil under
// UndoAutomatic). It stops at the first error.
func (l *ImportLoop) CleanOwner(ctx context.Context, owner ElementRef, ownerTarget string, guard *UndoGuard) error {
	for _, typ := range l.kindOrder() {
		k := l.kinds[typ]
		c, ok := k.(OwnedCleaner)
		if !ok || !containsEnd(k.Info().OwnerTypes, owner.Type) {
			continue
		}
		if err := c.CleanOwned(ctx, l.h, owner, ownerTarget, guard); err != nil {
			return fmt.Errorf("omnpkg: clean %s of %s:%s: %w", typ, owner.Type, owner.ID, err)
		}
	}
	return nil
}

// errStopUndo ends the act pass (a failed mark or checkpoint write).
var errStopUndo = errors.New("omnpkg: person undo stopped")

// UndoPerson is the act pass of person undo (U2a, U2c, J2), after
// DecidePerson and the rolling_back write. Newest first, every item decided
// undo is undone with h.Run().Guard set to its guard; an owner of this loop
// is undone after the items it owns and after its OwnedCleaners, which get
// the owner's guard. An ErrChangedSinceApproval keeps the item
// (changed_during_undo, or removal_interrupted when the call had already
// marked parts), applies containment again and checkpoints before anything
// else is removed. A failed mark or checkpoint write stops the pass (the
// caller records rollback_incomplete); any other failure is an
// *ItemUndoError and the item keeps its state.
func (l *ImportLoop) UndoPerson(ctx context.Context) []error {
	return l.undoAll(ctx, func(int) bool { return true }, true)
}

// undoAll is the one undo path of the live failure rollback (Undo), "Undo
// this import" (UndoPerson) and start-up recovery (RecoverImports), CA
// rulings 93 and 96. Newest first, every undoable item of a selected phase
// is undone; an owner is undone after the items it owns and after its
// OwnedCleaners (J2), which run for every owner the import created even
// when none of its owned items travelled (I7, spec-base line 32), and only
// for such an owner: a replaced or merged owner loses only its proven
// additions, item by item (spec D8-9, CA ruling 159 Q1). person
// sets each call's guard from the item's Approved parts and ends the pass on
// a failed mark or checkpoint write; otherwise no guard is set and the pass
// continues past every failure.
func (l *ImportLoop) undoAll(ctx context.Context, selected func(phase int) bool, person bool) []error {
	order := l.newestFirst()
	done := map[int]bool{}
	var errs []error
	pick := func(i int) bool { return undoable(l.items[i].State) && selected(l.items[i].Phase) }
	var walk func(i int) error
	walk = func(i int) error {
		if done[i] {
			return nil
		}
		done[i] = true
		if !pick(i) {
			return nil
		}
		ref := l.items[i].Ref
		created := l.createdOwner(l.items[i])
		if l.ownsItems(ref) || created {
			for _, j := range order {
				if l.items[j].Owner == ref && l.items[j].Ref != ref {
					if err := walk(j); err != nil {
						return err
					}
				}
			}
		}
		if created {
			// Spec D8-9, CA ruling 159 Q1: the cleaners (memory CleanOwned
			// removes the whole room) run only for an owner the import
			// created. A replaced or merged owner keeps its room; its owned
			// items were undone above one by one, by their own evidence.
			proceed, err := l.cleanForUndo(ctx, i, person, &errs)
			if err != nil {
				return err
			}
			if !proceed { // the owner is not removed when its cleaners failed
				for j := range l.items {
					if l.items[j].Ref == ref {
						done[j] = true
					}
				}
				return nil
			}
		}
		for _, j := range order {
			if l.items[j].Ref != ref || (j != i && done[j]) {
				continue
			}
			done[j] = true
			if !pick(j) {
				continue
			}
			if err := l.undoOne(ctx, j, person, &errs); err != nil {
				return err
			}
		}
		return nil
	}
	for _, i := range order {
		if err := walk(i); err != nil {
			return append(errs, err)
		}
	}
	return errs
}

func (l *ImportLoop) ownsItems(ref string) bool {
	for _, it := range l.items {
		if it.Owner == ref && it.Ref != ref {
			return true
		}
	}
	return false
}

// createdOwner reports an item the import created (add) whose type owns
// another registered kind's items: its cleaners run before it is undone,
// even when none of its owned items travelled (CA ruling 96, I7).
func (l *ImportLoop) createdOwner(it JournalItem) bool {
	typ, _, _ := strings.Cut(it.Ref, ":")
	return it.Action == ItemActionAdd && l.ownerKind(typ)
}

// cleanForUndo runs the owner's cleaners once, before the owner's own items,
// when the owner is still to be undone; under person undo with the owner's
// guard, otherwise with none (CA ruling 96: one call path).
// proceed is false when a cleaner failed with an error other than a late
// change (the owner then keeps its state and is reported).
func (l *ImportLoop) cleanForUndo(ctx context.Context, i int, person bool, errs *[]error) (proceed bool, stop error) {
	it := l.items[i]
	if l.cleaned[it.Ref] || !undoable(it.State) {
		return true, nil
	}
	l.cleaned[it.Ref] = true
	typ, id, _ := strings.Cut(it.Ref, ":")
	var guard *UndoGuard
	if person {
		guard = l.Guard(it.Approved)
	}
	l.callMarks = 0
	// A cleaner lists what it keeps on the owner's own item.
	run := l.h.Run()
	prev := run.unverified
	run.unverified = func(path string) error { return l.keepUnverified(i, path) }
	err := l.CleanOwner(ctx, ElementRef{Type: typ, ID: id}, it.Target, guard)
	run.unverified = prev
	if l.settleUndo(i, err, false, errs) && person {
		return false, errStopUndo
	}
	return err == nil || errors.Is(err, ErrChangedSinceApproval), nil
}

// undoOne calls item i's kind Undo: under person undo with h.Run().Guard
// set to the item's guard, otherwise with no guard. Only person undo ends
// the pass on a failed mark or checkpoint write (errStopUndo); the automatic
// undo reports it and continues (J2).
func (l *ImportLoop) undoOne(ctx context.Context, i int, person bool, errs *[]error) error {
	it := l.items[i]
	k, ok := l.kinds[it.Kind]
	if !ok {
		*errs = append(*errs, &ItemUndoError{Item: it, Err: fmt.Errorf("kind %q is not registered", it.Kind)})
		return nil
	}
	if unprovableInPlaceMerge(it) {
		// P2 (spec-base line 450), CA ruling 169 item 5 and ruling 173
		// addenda 2 and 3: no undo, automatic or person, calls the inverse
		// of an in-place merge left applying. No marker can prove who wrote
		// it, so it is kept as it is and reported as unverified_item:<ref>.
		l.items[i].State, l.items[i].KeptReason = ItemStateKept, UndoKeptUnverifiedItem
		if serr := l.save(); serr != nil {
			*errs = append(*errs, fmt.Errorf("omnpkg: checkpoint kept %s: %w", it.Ref, serr))
			if person {
				return errStopUndo
			}
		}
		return nil
	}
	run := l.h.Run()
	prev := run.Guard
	run.Guard = nil
	if person {
		run.Guard = l.Guard(it.Approved)
	}
	l.callMarks = 0
	err := l.undoCollecting(ctx, k, i)
	run.Guard = prev
	if l.settleUndo(i, err, true, errs) && person {
		return errStopUndo
	}
	return nil
}

// unprovableInPlaceMerge reports an in-place merge (one with a before-image,
// W3) left applying: P2 never owns it, whatever its kind (spec-base line
// 450: "a replace, and an in-place merge" carry no marker). A merge of a
// list or files (W5) has no before-image; its kind removes only the
// recorded done additions (P4).
func unprovableInPlaceMerge(it JournalItem) bool {
	return it.State == ItemStateApplying && it.Action == ItemActionMerge && it.Before != ""
}

// settleUndo applies the outcome of one guarded call on item i (its undo,
// or its owner's cleaners when undone is false). Every failure is appended
// to errs; stop reports that the act pass must end (a failed mark or
// checkpoint write).
func (l *ImportLoop) settleUndo(i int, err error, undone bool, errs *[]error) (stop bool) {
	it := l.items[i]
	if l.markErr != nil {
		*errs = append(*errs, &ItemUndoError{Item: it, Err: l.markErr})
		return true
	}
	switch {
	case errors.Is(err, ErrChangedSinceApproval):
		reason := UndoKeptChangedDuringUndo
		if l.callMarks > 0 {
			reason = UndoKeptRemovalInterrupted
		}
		for j := range l.items {
			if l.items[j].Ref == it.Ref && undoable(l.items[j].State) {
				l.items[j].State, l.items[j].KeptReason, l.items[j].Approved = ItemStateKept, reason, nil
			}
		}
		l.contain()
		if serr := l.save(); serr != nil {
			*errs = append(*errs, fmt.Errorf("omnpkg: checkpoint kept %s: %w", it.Ref, serr))
			return true
		}
		return false
	case err != nil:
		*errs = append(*errs, &ItemUndoError{Item: it, Err: err})
		return false
	case !undone:
		return false
	case l.items[i].State == ItemStateKept:
		// CA ruling 104: the kind kept the item and checkpointed that
		// itself (undoHost); a nil Undo is success, never an undo.
		return false
	}
	l.items[i].State = ItemStateUndone
	if serr := l.save(); serr != nil {
		*errs = append(*errs, fmt.Errorf("omnpkg: checkpoint after undo of %s: %w", it.Ref, serr))
		return true
	}
	return false
}

func cloneParts(p UndoParts) UndoParts {
	if p == nil {
		return nil
	}
	out := make(UndoParts, len(p))
	for k, v := range p {
		out[k] = v
	}
	return out
}
