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
	"strings"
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
		capTargetChoices(kp.Rows)
		plan.Items = append(plan.Items, kp.Items...)
		plan.Rows = append(plan.Rows, kp.Rows...)
		plan.Kinds = append(plan.Kinds, KindPlanOf{Type: info.Type, Plan: kp})
	}
	return nil
}

// MaxTargetChoices is the most target_choices one row carries (D8-1,
// PackageItemRow maxItems 20, B8-S-37).
const MaxTargetChoices = 20

// capTargetChoices keeps the first MaxTargetChoices choices of every row, in
// the kind's order (D8-1: the loop collects at most 20 into the rows). The
// kind has already checked any target_id against its full candidate list, so
// a pick beyond the shown prefix stays valid.
func capTargetChoices(rows []ItemRow) {
	for i := range rows {
		if len(rows[i].TargetChoices) > MaxTargetChoices {
			rows[i].TargetChoices = rows[i].TargetChoices[:MaxTargetChoices:MaxTargetChoices]
		}
	}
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

	// person undo (import_undo_person.go)
	marks        UndoMarks
	persistMarks func(UndoMarks) error
	markErr      error             // a failed mark write: the act pass stops
	callMarks    int               // marks written during the current guarded call
	keptOwners   map[string]string // owners outside the loop kept by containment
	keptHolds    map[string]string // kept owner outside the loop -> the kept item ref it holds (team containment)
	undoAgents   map[string]string // agent bundle ref -> agent ID here, for team containment (SetUndoAgents)
	cleaned      map[string]bool   // owners whose cleaners ran
	chain        map[string]string // workspace ID -> last chain link a join recorded (W9)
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
		items: append([]JournalItem(nil), items...), targets: map[string]string{}, started: map[int]int{}, failed: -1,
		marks: UndoMarks{}, keptOwners: map[string]string{}, keptHolds: map[string]string{}, cleaned: map[string]bool{}}
	for _, k := range kinds {
		l.kinds[k.Info().Type] = k
	}
	for i := range l.items {
		it := &l.items[i]
		it.Phase = l.itemPhase(*it)
		l.targets[it.Ref] = it.Target
		if it.Kind == ElementTypeWorkspace && it.Action == ItemActionAdd {
			it.Baseline = scopeWorkspaceMemoryFolder(it.Baseline, it.Target)
			it.Approved = scopeWorkspaceMemoryFolder(it.Approved, it.Target)
		}
	}
	return l
}

// Items returns a copy of the items with their current states.
func (l *ImportLoop) Items() []JournalItem { return append([]JournalItem(nil), l.items...) }

// ItemsNewestFirst returns the current states in reverse apply order for reporting.
func (l *ImportLoop) ItemsNewestFirst() []JournalItem {
	items := make([]JournalItem, 0, len(l.items))
	for _, i := range l.newestFirst() {
		items = append(items, l.items[i])
	}
	return items
}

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
		l.passChainRevision(i)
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
			l.settleWritten(i)
			if err := l.save(); err != nil {
				return fmt.Errorf("omnpkg: checkpoint after write of %s: %w", l.items[i].Ref, err)
			}
		}
		return nil
	}
	for _, i := range idx {
		l.settleWritten(i)
	}
	if err := l.save(); err != nil {
		return fmt.Errorf("omnpkg: checkpoint after write: %w", err)
	}
	return nil
}

// passChainRevision hands a workspace's last item the last chain revision
// (B6 D6-10, D6-11, B6R-03; B8 W-03; base W9; request R5; CA rulings 162,
// 163, 164): the link last recorded for its target (RecordChainRevision, a
// join into it), otherwise the WrittenFingerprint of the same workspace's
// latest earlier completed item (phase 30, the first link). Nothing is
// filled when neither exists; the kind then refuses as before.
func (l *ImportLoop) passChainRevision(i int) {
	it := &l.items[i]
	if it.Kind != ElementTypeWorkspace || it.Phase != PhaseLast {
		return
	}
	if rev, ok := l.chain[it.Target]; ok {
		it.TargetRevision = rev
		return
	}
	if j := l.firstLink(func(e JournalItem) bool { return e.Ref == it.Ref }); j >= 0 {
		it.TargetRevision = l.items[j].WrittenFingerprint
	}
}

// firstLink is the index of the latest completed workspace item before
// phase 60 that match accepts and that has a WrittenFingerprint (the first
// chain link, phase 30), or -1.
func (l *ImportLoop) firstLink(match func(JournalItem) bool) int {
	best := -1
	for j, e := range l.items {
		if e.Kind != ElementTypeWorkspace || e.Phase >= PhaseLast || e.WrittenFingerprint == "" || !committed(e) || !match(e) {
			continue
		}
		if best < 0 || e.Phase > l.items[best].Phase {
			best = j
		}
	}
	return best
}

// LastChainRevision is the last link of the revision chain of workspace
// wsID in this import (base W9, B6 D6-11, CA ruling 164): the revision last
// recorded with RecordChainRevision, otherwise the phase-30 write's
// WrittenFingerprint. ok is false when this import has no completed
// workspace item with that target: the workspace has no chain, and a join
// into it compares nothing. A nil loop has no chain. It takes no lock; like
// every loop method it is called on the goroutine that runs the phases.
func (l *ImportLoop) LastChainRevision(wsID string) (string, bool) {
	if l == nil || wsID == "" {
		return "", false
	}
	if rev, ok := l.chain[wsID]; ok {
		return rev, true
	}
	if j := l.firstLink(func(e JournalItem) bool { return e.Target == wsID }); j >= 0 {
		return l.items[j].WrittenFingerprint, true
	}
	return "", false
}

// RecordChainRevision records rev, the combined revision a join into
// workspace wsID returned, as the chain's new last link; that workspace's
// phase-60 item compares it (passChainRevision). The chain is kept in
// memory only: a stop before committing undoes the whole import (B6 D6-13,
// base K5), so a half-built chain is never resumed. A nil loop, an empty
// wsID or an empty rev records nothing. It takes no lock (see
// LastChainRevision).
func (l *ImportLoop) RecordChainRevision(wsID, rev string) {
	if l == nil || wsID == "" || rev == "" {
		return
	}
	if l.chain == nil {
		l.chain = map[string]string{}
	}
	l.chain[wsID] = rev
}

// settleWritten marks a successfully written item written unless its kind
// already settled it in Write (unchanged: a merge with nothing to add, I22;
// or written itself): the kind's own state is never overwritten.
func (l *ImportLoop) settleWritten(i int) {
	if l.items[i].State == ItemStateApplying {
		l.items[i].State = ItemStateWritten
	}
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
// published), continuing past failures (J2, UndoAutomatic, no guard). An
// owner is undone after the items it owns and after its OwnedCleaners, which
// also run for an owner the import created with no owned item (CA ruling
// 96). An undone item is checkpointed undone; a failed one keeps its state
// and is reported as an *ItemUndoError (a failed checkpoint after an undo is
// a plain error). It is the path UndoPerson and start-up recovery share
// (undoAll).
func (l *ImportLoop) Undo(ctx context.Context, selected func(phase int) bool) []error {
	return l.undoAll(ctx, selected, false)
}

// undoCollecting calls k.Undo for item i with h.Run().KeepUnverified wired
// to item i's Unverified list (CA ruling 78); the collector is removed again
// when the call returns.
func (l *ImportLoop) undoCollecting(ctx context.Context, k ItemKind, i int) error {
	run := l.h.Run()
	prev := run.unverified
	run.unverified = func(path string) error { return l.keepUnverified(i, path) }
	defer func() { run.unverified = prev }()
	return k.Undo(ctx, l.undoHost(i), l.items[i])
}

// undoHost is the Host a kind's Undo of item i sees (CA ruling 104): its
// Checkpoint first copies the state and kept reason the kind set on its own
// item (same ref and phase) into the loop's item i, then saves through the
// real Host. A Checkpoint naming another item passes through unchanged.
// The optional CredentialInUseChecker service of the real Host stays
// visible, so the connector undo's type check answers as before.
func (l *ImportLoop) undoHost(i int) Host {
	u := undoItemHost{Host: l.h, l: l, i: i}
	if c, ok := l.h.(CredentialInUseChecker); ok {
		return undoItemCheckerHost{undoItemHost: u, CredentialInUseChecker: c}
	}
	return u
}

type undoItemHost struct {
	Host
	l *ImportLoop
	i int
}

func (h undoItemHost) Checkpoint(it *JournalItem) error {
	if cur := &h.l.items[h.i]; it != nil && it.Ref == cur.Ref && it.Phase == cur.Phase {
		cur.State, cur.KeptReason = it.State, it.KeptReason
	}
	return h.Host.Checkpoint(it)
}

type undoItemCheckerHost struct {
	undoItemHost
	CredentialInUseChecker
}

// keepUnverified adds path to item i's Unverified list (sorted, without
// repeats) and checkpoints at once; on a failed checkpoint the list is
// restored and the error returned. The journal keeps the path relative to
// the item's folder; only the entry text uses the owner form (CA ruling
// 123, unverifiedEntryBase). An item whose entry would hold a ref with "/"
// is refused and nothing is saved (CA rulings 80, 123).
func (l *ImportLoop) keepUnverified(i int, path string) error {
	if _, err := unverifiedEntryBase(l.items[i]); err != nil {
		return err
	}
	cur := l.items[i].Unverified
	n := sort.SearchStrings(cur, path)
	if n < len(cur) && cur[n] == path {
		return nil
	}
	next := make([]string, 0, len(cur)+1)
	next = append(append(append(next, cur[:n]...), path), cur[n:]...)
	l.items[i].Unverified = next
	if err := l.save(); err != nil {
		l.items[i].Unverified = cur
		return fmt.Errorf("omnpkg: checkpoint unverified addition of %s: %w", l.items[i].Ref, err)
	}
	return nil
}

// UnverifiedAdditions is every listed unverified addition of the import,
// "unverified_addition:<ref>/<path>" (owner form for an owned item, CA
// ruling 123), in journal order and each item's path order, without
// repeats (CA ruling 78). The caller puts them into the rollback's or the
// undo's leftovers; they never make an undo incomplete.
func (l *ImportLoop) UnverifiedAdditions() []string {
	var out []string
	seen := map[string]bool{}
	for _, it := range l.items {
		for _, s := range unverifiedEntries(it) {
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	return out
}

// unverifiedEntryBase is the text an item's unverified_addition entries
// start from, before "/<path>" (CA ruling 123). A ref without "/" is used
// as it is: unverified_addition:agent_memory:m1/memories/a.tmp. An owned
// item, whose ref is <kind>:<owner id>/<local folder>, is written under its
// Owner ref with the local folder in front of the path:
// work_files:ws1/work with Owner workspace:ws1 gives
// unverified_addition:workspace:ws1/work/u1.md. The ref inside an entry
// never contains "/": a ref with "/" but no Owner, an Owner with "/", or an
// empty local folder is an ErrUnverifiedRefHasSlash error, never a silent
// drop.
func unverifiedEntryBase(it JournalItem) (string, error) {
	_, local, owned := strings.Cut(it.Ref, "/")
	if !owned {
		return it.Ref, nil
	}
	switch {
	case it.Owner == "":
		return "", fmt.Errorf("%w: %q has no owner ref", ErrUnverifiedRefHasSlash, it.Ref)
	case strings.Contains(it.Owner, "/"):
		return "", fmt.Errorf("%w: owner ref %q of %q", ErrUnverifiedRefHasSlash, it.Owner, it.Ref)
	case local == "":
		return "", fmt.Errorf("%w: %q has an empty local folder", ErrUnverifiedRefHasSlash, it.Ref)
	}
	return it.Owner + "/" + local, nil
}

// unverifiedEntries is the item's unverified_addition entries, in its path
// order. keepUnverified saves no path for an item without an entry base, so
// that case only comes from a journal this code did not write; its paths
// are then still listed under the raw ref, so a kept file is never hidden.
func unverifiedEntries(it JournalItem) []string {
	if len(it.Unverified) == 0 {
		return nil
	}
	base, err := unverifiedEntryBase(it)
	if err != nil {
		base = it.Ref
	}
	out := make([]string, 0, len(it.Unverified))
	for _, p := range it.Unverified {
		out = append(out, LeftoverUnverifiedAddition+":"+base+"/"+p)
	}
	return out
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

// Warning codes of the steps after the commit point (an error there is a
// warning, never an undo).
const (
	// WarnAfterCommitFailed: a kind's best-effort step after the commit
	// point failed (AfterCommitter).
	WarnAfterCommitFailed = "after_commit_failed"
	// WarnResultUnavailable: a kind could not report what it wrote
	// (ResultReporter); the row shows the plan instead.
	WarnResultUnavailable = "result_unavailable"
)

// committed reports an item whose step completed (the states a committed
// import holds).
func committed(it JournalItem) bool {
	switch it.State {
	case ItemStateWritten, ItemStatePublished, ItemStateUnchanged:
		return true
	}
	return false
}

// AfterCommit calls AfterCommitter.AfterCommit once per completed journal
// item of every kind that has it, in kind order then plan order, after the
// reload. Every error becomes a warning (WarnAfterCommitFailed), never an
// undo; the causes are returned for the gateway log (a warning never carries
// an error text, which may name a host path).
func (l *ImportLoop) AfterCommit(ctx context.Context) ([]Warning, []error) {
	var out []Warning
	var causes []error
	for _, typ := range l.kindOrder() {
		ac, ok := l.kinds[typ].(AfterCommitter)
		if !ok {
			continue
		}
		for _, it := range l.items {
			if it.Kind != typ || !committed(it) {
				continue
			}
			if err := ac.AfterCommit(ctx, l.h, it); err != nil {
				out = append(out, Warning{Code: WarnAfterCommitFailed, Ref: it.Ref, Items: []string{it.Target},
					Message: "The import is complete, but a finishing step for this item did not run."})
				causes = append(causes, fmt.Errorf("omnpkg: after commit %s: %w", it.Ref, err))
			}
		}
	}
	return out, causes
}

// Results turns the preview rows of the planned kinds into result rows (CA
// ruling 67). For a kind with ResultReporter, Result is called once per
// completed journal item; the row of a ref's last item (highest phase)
// replaces the preview row and every warning is kept. A kind without it, or
// a Result error (warning WarnResultUnavailable), keeps the preview row in
// result form (ResultRow); its cause is returned for the gateway log. Rows
// keep the preview order.
func (l *ImportLoop) Results(ctx context.Context, preview []ItemRow) ([]ItemRow, []Warning, []error) {
	last := map[string]JournalItem{}
	for _, it := range l.items {
		if prev, ok := last[it.Ref]; !ok || it.Phase >= prev.Phase {
			last[it.Ref] = it
		}
	}
	reported := map[string]ItemRow{}
	var warnings []Warning
	var causes []error
	for _, typ := range l.kindOrder() {
		rr, ok := l.kinds[typ].(ResultReporter)
		if !ok {
			continue
		}
		for _, it := range l.items {
			if it.Kind != typ || !committed(it) {
				continue
			}
			row, ws, err := rr.Result(ctx, l.h, it)
			if err != nil {
				warnings = append(warnings, Warning{Code: WarnResultUnavailable, Ref: it.Ref, Items: []string{it.Target},
					Message: "The import is complete, but this item's result could not be read; the list shows the plan."})
				causes = append(causes, fmt.Errorf("omnpkg: result %s: %w", it.Ref, err))
				continue
			}
			warnings = append(warnings, ws...)
			if it.Phase >= last[it.Ref].Phase {
				reported[it.Ref] = row
			}
		}
	}
	out := make([]ItemRow, 0, len(preview))
	for _, r := range preview {
		if row, ok := reported[r.Ref]; ok {
			out = append(out, row)
			continue
		}
		out = append(out, ResultRow(r, last[r.Ref]))
	}
	return out, warnings, causes
}

// ResultRow is a preview row in result form: the provisional name becomes
// the final name, an added item's new ID is its journal target, and the
// review and preview only fields (proposed_name, bytes, files, file_count,
// target_choices, required_by, requires, exclude_effect) are dropped
// (contract PackageItemRow).
func ResultRow(r ItemRow, it JournalItem) ItemRow {
	if r.ProposedName != "" {
		r.FinalName = r.ProposedName
	}
	if r.NewID == "" && it.Action == ItemActionAdd {
		r.NewID = it.Target
	}
	r.ProposedName, r.Bytes, r.Files, r.FileCount, r.TargetChoices = "", 0, nil, 0, nil
	r.RequiredBy, r.Requires, r.ExcludeEffect = nil, nil, ""
	return r
}
