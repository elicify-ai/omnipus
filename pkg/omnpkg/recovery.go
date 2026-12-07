package omnpkg

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// RecoveryOps is the store edge start-up recovery works through (FR-062,
// Rollback contract revision 7 "Start-up recovery"). The gateway fills it with
// the agent store, the shared workspace join/leave and the audit log; the
// engine itself only reads and writes the staging journals.
type RecoveryOps interface {
	// Published reports whether entities/agents/<agentID>.json exists.
	Published(agentID string) (bool, error)
	// Leave removes agentID from workspace wsID's team and every edge
	// involving it. A missing workspace is not a failure (sign-off C-7).
	Leave(wsID, agentID string) error
	// Join is the idempotent JoinWorkspaceTeam (team entry plus self-row).
	Join(wsID, agentID string) error
	// DiscardPending deletes <agentID>.pending and agents/<agentID>/.
	DiscardPending(agentID string) error
	// UnpublishAndDiscard deletes a published record and its folder. Only
	// called when a committed import cannot be re-joined (FR-062).
	UnpublishAndDiscard(agentID string) error
	// PendingIDs lists the agent IDs that have an entities/agents/*.pending.
	PendingIDs() ([]string, error)
	// Audit writes one audit entry for a recovered import. A failure is the
	// caller's to log; it never changes the recovery outcome. leftovers is
	// every named leftover of the journal (RecoveryLeftovers, uncapped); the
	// entry lists them with the ListLeftovers cap (CA rulings 105, 109).
	Audit(outcome, agentID, stagingID, message string, leftovers []string)
}

// PublishedRemover is the store edge that removes an agent an unfinished
// import of slice B2 already published (B2A-16, B2A-18): the landed agent
// delete cascade through the one shared session store (its chats, task
// assignments, team entries and delegation lines go with it), then the
// import's own files. A missing record counts as removed. The gateway's
// RecoveryOps implements it; recovery of a published B2 agent through ops that
// do not is a failed step, kept for the next start.
type PublishedRemover interface {
	RemovePublished(agentID string) error
}

// RecoveryHosts is the store edge that gives start-up recovery one Host per
// journal (CA ruling 116): HostFor(dir) is the Host for the undo of the
// unfinished import whose staging folder is dir; its Checkpoint writes that
// folder's journal and its Run is that import's one RunContext. The
// gateway's RecoveryOps implements it. Operations that do not are used as
// the Host themselves when they implement Host (test fakes); otherwise an
// item that may be live fails the recovery and is kept for the next start.
type RecoveryHosts interface {
	HostFor(dir string) Host
}

// ImportedFilesRemover is the store edge that undoes an agent an unfinished
// import of slice B2 published and that is already deleted again: its record
// is gone and no pending record is left (the live undo's delete cascade
// removed the record, but the import's own files never went). It removes only
// the import's own files and the folder when it is then empty, the rule the
// live undo applies: files a person put in the folder stay (B2A-18; docs
// "Files you put in an agent's folder are kept"). Recovery through ops that
// do not implement it keeps S1a's whole-folder discard.
type ImportedFilesRemover interface {
	RemoveImportedFiles(agentID string) error
}

// Recovery audit messages (FR-062: one audit entry per recovered import).
const (
	RecoveryFinishedMessage   = "import completed at start-up"
	RecoveryRolledBackMessage = "import rolled back at start-up"
	RecoveryClosedMessage     = "import found complete at start-up; journal closed"
	// A journal recovery could not settle (CA ruling 119 addendum A): the
	// entry names the error kind only, never the raw error text.
	RecoveryNeedsRunningMessage = "import not settled at start-up: a step needs the running gateway; tried again"
	RecoveryFailedMessage       = "import not settled at start-up: a step failed; tried again at the next start"
)

// recoveryFailedMessage is the audit message for a failed recovery: the
// error kind, never its text (which can name a path or a value).
func recoveryFailedMessage(err error) string {
	if errors.Is(err, ErrNeedsRunningGateway) {
		return RecoveryNeedsRunningMessage
	}
	return RecoveryFailedMessage
}

// RecoveryReport is what one RecoverImports run did. Failed holds the staging
// IDs whose recovery step failed (kept for the next start, FR-044); Errors
// holds the step errors in the order they happened.
type RecoveryReport struct {
	Finished       []string
	RolledBack     []string
	Failed         []string
	OrphansRemoved []string
	Errors         []error
}

// RecoverImports settles every unfinished import under
// stagingBase ($OMNIPUS_HOME/backups/.staging), deciding from the disk and not
// from the journal state, then removes orphan pending records no unfinished
// journal names (FR-062). It never stops at a failed step: the failure is
// recorded, the journal stays unfinished (the staging keeps its slot and the
// next upload warns, FR-044) and the next start tries again. It is idempotent:
// finished journals (done, rolled_back) are left as they are.
//
// A recovered staging folder is deleted, journal included.
func RecoverImports(ctx context.Context, stagingBase string, ops RecoveryOps) RecoveryReport {
	var rep RecoveryReport
	keep := map[string]bool{} // agent IDs whose recovery failed: their pending record stays
	entries, err := os.ReadDir(stagingBase)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		rep.Errors = append(rep.Errors, fmt.Errorf("omnpkg: recovery: list staging: %w", err))
	}
	for _, de := range entries {
		if ctx.Err() != nil {
			rep.Errors = append(rep.Errors, ctx.Err())
			return rep
		}
		if !de.IsDir() {
			continue
		}
		dir := filepath.Join(stagingBase, de.Name())
		j, jerr := ReadJournal(dir)
		if jerr != nil {
			if !errors.Is(jerr, os.ErrNotExist) {
				rep.Failed = append(rep.Failed, de.Name())
				rep.Errors = append(rep.Errors, jerr)
			}
			continue
		}
		if j.State.Terminal() {
			continue
		}
		recoverOne(ctx, dir, de.Name(), j, ops, &rep, keep)
	}
	removeOrphanPending(ops, keep, &rep)
	return rep
}

// recoverOne applies the start-up recovery table to one unfinished journal: a
// pre-B2 journal as S1a does (recoverLegacy), a B2 journal by its list
// (recoverList, B2A-16).
func recoverOne(ctx context.Context, dir, stagingID string, j JournalFile, ops RecoveryOps, rep *RecoveryReport, keep map[string]bool) {
	fail := func(err error) {
		rep.Failed = append(rep.Failed, stagingID)
		rep.Errors = append(rep.Errors, fmt.Errorf("omnpkg: recovery of staging %s: %w", stagingID, err))
		for _, id := range j.IDs() {
			keep[id] = true
		}
		if j.State != JournalRollbackIncomplete && j.State != JournalCommitted {
			j.State = JournalRollbackIncomplete
			if werr := WriteJournal(dir, j); werr != nil {
				rep.Errors = append(rep.Errors, werr)
			}
		}
		// CA ruling 119 addendum A: one audit entry per failed journal per
		// pass, with the journal state (rollback_incomplete, or committed for
		// a done import whose closing failed) and the error kind only.
		ops.Audit(string(j.State), strings.Join(j.IDs(), ","), stagingID, recoveryFailedMessage(err), RecoveryLeftovers(j.Items))
	}
	if len(j.IDs()) == 0 {
		// spec-base "item-only journals are valid": a version-2 journal of
		// other kinds names no agent. A journal with neither is corrupt.
		if j.Version >= 2 && len(j.Items) > 0 {
			// &j: fail writes rollback_incomplete with the items' progress.
			recoverItems(ctx, dir, stagingID, &j, ops, rep, fail)
			return
		}
		fail(errors.New("journal names no agent"))
		return
	}
	// CA ruling 166: a journal with items is decided by its state, never by
	// agent publication ("every agent published" does not mean phases 40
	// and 60 finished). Committing or committed closes as below, as today.
	// Any other state (started, rolling_back, rollback_incomplete, or one
	// this build does not know) undoes the items first through the same
	// path as recoverItems, then rolls every agent back as recoverList does.
	if len(j.Items) > 0 && j.State != JournalCommitting && j.State != JournalCommitted {
		if !undoJournalItems(ctx, dir, &j, ops, fail) {
			return
		}
		published, ok := agentsPublished(j.IDs(), ops, fail)
		if !ok {
			return
		}
		rollbackAgents(dir, stagingID, j, published, ops, rep, fail)
		return
	}
	// B2A-16: for one agent S1a's outcome is kept (DB2-1, C6), whether the
	// journal is pre-B2 or a B2 list of one.
	if ids := j.IDs(); j.Legacy() || len(ids) == 1 {
		j.AgentID = ids[0]
		recoverLegacy(dir, stagingID, j, ops, rep, fail)
		return
	}
	recoverList(dir, stagingID, j, ops, rep, fail)
}

// recoverList settles a B2 journal (B2A-16, CA change 2): when every listed
// agent is published the import was committed and the journal is only closed
// as done, nothing else changes; otherwise the whole import is undone in
// reverse order, continuing past failures: a published agent through
// PublishedRemover, a pending one through the leave of the journal's workspace
// and S1a's discard, and one with neither record (published, then deleted
// again: B2A-18 "counts as removed") through the leave and
// ImportedFilesRemover, so a person's files in its folder are kept. A failed
// step leaves the journal rollback_incomplete for the next start.
func recoverList(dir, stagingID string, j JournalFile, ops RecoveryOps, rep *RecoveryReport, fail func(error)) {
	published, ok := agentsPublished(j.IDs(), ops, fail)
	if !ok {
		return
	}
	if !slices.Contains(published, false) {
		finishJournal(dir, stagingID, j, JournalDone, RecoveryClosedMessage, ops, rep)
		rep.Finished = append(rep.Finished, stagingID)
		return
	}
	rollbackAgents(dir, stagingID, j, published, ops, rep, fail)
}

// agentsPublished asks the store, for each agent ID in order, whether it is
// published. A failed query calls fail and returns ok false.
func agentsPublished(ids []string, ops RecoveryOps, fail func(error)) (published []bool, ok bool) {
	published = make([]bool, len(ids))
	for i, id := range ids {
		pub, err := ops.Published(id)
		if err != nil {
			fail(err)
			return nil, false
		}
		published[i] = pub
	}
	return published, true
}

// rollbackAgents is recoverList's undo of every listed agent in reverse
// order (published[i] says whether ids[i] is published), continuing past
// failures; then the journal is closed as rolled_back. recoverOne also
// runs it for a journal with items once the items are undone (CA ruling
// 166).
func rollbackAgents(dir, stagingID string, j JournalFile, published []bool, ops RecoveryOps, rep *RecoveryReport, fail func(error)) {
	ids := j.IDs()
	pendingIDs, err := ops.PendingIDs()
	if err != nil {
		fail(fmt.Errorf("list pending records: %w", err))
		return
	}
	pending := make(map[string]bool, len(pendingIDs))
	for _, id := range pendingIDs {
		pending[id] = true
	}
	var errs []error
	for i := len(ids) - 1; i >= 0; i-- {
		id := ids[i]
		if published[i] {
			remover, ok := ops.(PublishedRemover)
			if !ok {
				errs = append(errs, fmt.Errorf("agent %s is published and these recovery operations cannot remove it", id))
				continue
			}
			if err := remover.RemovePublished(id); err != nil {
				errs = append(errs, fmt.Errorf("remove published agent %s: %w", id, err))
			}
			continue
		}
		discard := ops.DiscardPending
		if remover, ok := ops.(ImportedFilesRemover); ok && !pending[id] {
			discard = remover.RemoveImportedFiles
		}
		if err := rollbackRecovered(j.WorkspaceID, id, ops, discard); err != nil {
			errs = append(errs, fmt.Errorf("undo pending agent %s: %w", id, err))
		}
	}
	if len(errs) > 0 {
		fail(errors.Join(errs...))
		return
	}
	finishJournal(dir, stagingID, j, JournalRolledBack, RecoveryRolledBackMessage, ops, rep)
	rep.RolledBack = append(rep.RolledBack, stagingID)
}

// recoverItems settles a version-2 journal that names no agent, only items of
// other kinds (spec-base J3, W1-W8). Forward completion is allowed only from
// committing or committed, and only when every item is present (W8, GBR2-03);
// such an import is closed as done. Every other journal is undone: an item
// that never had an effect (planned, refused, unchanged) or is already settled
// backwards (undone, kept) needs no step; an item whose effect started
// (applying, written, published) is undone through its kind's Undo on the
// Host the recovery operations carry (undoItems, CA ruling 93). An item of a
// kind this build does not register, operations that carry no Host while an
// item may be live, or a failed undo fail the recovery: the journal becomes
// rollback_incomplete with the progress so far and is kept for the next start
// (J3). Nothing is reported as rolled back while an item may still be live.
func recoverItems(ctx context.Context, dir, stagingID string, j *JournalFile, ops RecoveryOps, rep *RecoveryReport, fail func(error)) {
	if j.State == JournalCommitting || j.State == JournalCommitted {
		if err := itemKindsRegistered(j.Items); err != nil {
			fail(err)
			return
		}
		var missing []string
		for _, it := range j.Items {
			if !itemPresent(it.State) {
				missing = append(missing, it.Ref+" ("+it.State+")")
			}
		}
		if len(missing) > 0 {
			fail(fmt.Errorf("journal is %s but items are not complete: %s", j.State, strings.Join(missing, ", ")))
			return
		}
		finishJournal(dir, stagingID, *j, JournalDone, RecoveryClosedMessage, ops, rep)
		rep.Finished = append(rep.Finished, stagingID)
		return
	}
	if !undoJournalItems(ctx, dir, j, ops, fail) {
		return
	}
	finishJournal(dir, stagingID, *j, JournalRolledBack, RecoveryRolledBackMessage, ops, rep)
	rep.RolledBack = append(rep.RolledBack, stagingID)
}

// itemKindsRegistered fails when an item's kind is not registered in this
// build.
func itemKindsRegistered(items []JournalItem) error {
	var errs []error
	for _, it := range items {
		if _, ok := KindOf(it.Kind); !ok {
			errs = append(errs, fmt.Errorf("item %s: kind %q is not registered in this build", it.Ref, it.Kind))
		}
	}
	return errors.Join(errs...)
}

// undoJournalItems is recoverItems' undo of every item that may still be
// live (applying, written, published) through its kind's Undo on the Host
// the recovery operations carry (undoItems, reverse phase order, the
// journal rolling_back first and every step checkpointed in it). Items
// without a live effect need no step. An unregistered kind, operations with
// no Host while an item may be live, or a failed undo call fail and return
// false; j then holds the progress. recoverOne runs it, before the agents'
// rollback, for an uncommitted journal with items too (CA ruling 166).
func undoJournalItems(ctx context.Context, dir string, j *JournalFile, ops RecoveryOps, fail func(error)) bool {
	if err := itemKindsRegistered(j.Items); err != nil {
		fail(err)
		return false
	}
	var errs []error
	for i := len(j.Items) - 1; i >= 0; i-- {
		it := j.Items[i]
		if !itemWithoutLiveEffect(it.State) {
			errs = append(errs, fmt.Errorf("item %s is %s and these recovery operations carry no Host for the undo of kind %s", it.Ref, it.State, it.Kind))
		}
	}
	if len(errs) == 0 {
		return true
	}
	h, ok := recoveryHost(ops, dir)
	if !ok {
		fail(errors.Join(errs...))
		return false
	}
	if err := undoItems(ctx, dir, j, h); err != nil {
		fail(err)
		return false
	}
	return true
}

// recoveryHost is the Host for the undo of the journal in dir: the ops'
// HostFor when they implement RecoveryHosts, else the ops themselves when
// they implement Host.
func recoveryHost(ops RecoveryOps, dir string) (Host, bool) {
	if rh, ok := ops.(RecoveryHosts); ok {
		if h := rh.HostFor(dir); h != nil {
			return h, true
		}
		return nil, false
	}
	h, ok := ops.(Host)
	return h, ok
}

// undoItems undoes the items of j that may still be live through their
// kinds' Undo on h, on the same ImportLoop path as the live failure rollback
// and the person undo (CA rulings 93, 96): reverse order, the cleaners of
// every created owner, and the journal's persisted undo policy, person
// decisions (Approved, kept) and UndoMarks; nothing is decided again. The
// run is RunOpRecover with the staging folder's private store. The journal is
// rolling_back before the first inverse (W7) and every step is checkpointed
// in it (W6), so a later start repeats no finished step. j holds the
// progress when it returns.
func undoItems(ctx context.Context, dir string, j *JournalFile, h Host) (err error) {
	policy := j.UndoPolicy
	switch policy {
	case "", UndoAutomatic:
		policy = UndoAutomatic
	case UndoPerson:
	default:
		return fmt.Errorf("journal undo policy %q is not known", j.UndoPolicy)
	}
	private, err := OpenDirStore(filepath.Join(dir, "private"))
	if err != nil {
		return err
	}
	defer func() {
		if cerr := private.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("omnpkg: close private folder: %w", cerr))
		}
	}()
	run := h.Run()
	saved := *run
	run.Op, run.UndoPolicy, run.Private, run.Guard = RunOpRecover, policy, private, nil
	defer func() { *run = saved }()
	if j.State != JournalRollingBack {
		j.State = JournalRollingBack
		if werr := WriteJournal(dir, *j); werr != nil {
			return werr
		}
	}
	loop := NewImportLoop(h, nil, nil, j.Items, func(items []JournalItem) error {
		j.Items = items
		return WriteJournal(dir, *j)
	})
	var errs []error
	if policy == UndoPerson {
		loop.SetUndoMarks(j.UndoMarks, func(marks UndoMarks) error {
			next := *j
			next.UndoMarks = marks
			if werr := WriteJournal(dir, next); werr != nil {
				return werr
			}
			j.UndoMarks = marks
			return nil
		})
		errs = loop.UndoPerson(ctx)
	} else {
		errs = loop.Undo(ctx, func(int) bool { return true })
	}
	return errors.Join(errs...)
}

// itemPresent reports an item state that counts as complete for forward
// completion (I5 Present): written, published, or a merge with nothing to add.
func itemPresent(state string) bool {
	switch state {
	case ItemStateWritten, ItemStatePublished, ItemStateUnchanged:
		return true
	}
	return false
}

// itemWithoutLiveEffect reports an item state that leaves nothing to reverse:
// never started (planned), refused with no effect, a merge that added
// nothing, or already settled by an undo (undone, kept by a person undo).
func itemWithoutLiveEffect(state string) bool {
	switch state {
	case ItemStatePlanned, ItemStateRefused, ItemStateUnchanged, ItemStateUndone, ItemStateKept:
		return true
	}
	return false
}

// recoverLegacy is S1a's start-up recovery of a pre-B2 journal (one agent):
// finished forward by an idempotent re-join when the agent is published,
// otherwise rolled back.
func recoverLegacy(dir, stagingID string, j JournalFile, ops RecoveryOps, rep *RecoveryReport, fail func(error)) {
	published, err := ops.Published(j.AgentID)
	if err != nil {
		fail(err)
		return
	}
	if published {
		joinErr := errors.New("journal names no workspace")
		if j.WorkspaceID != "" {
			joinErr = ops.Join(j.WorkspaceID, j.AgentID)
		}
		if joinErr == nil {
			finishJournal(dir, stagingID, j, JournalDone, RecoveryFinishedMessage, ops, rep)
			rep.Finished = append(rep.Finished, stagingID)
			return
		}
		// FR-062: the re-join failed, so the published record is rolled back
		// too (nothing has loaded it yet; no success answer was ever sent).
		if err := rollbackRecovered(j.WorkspaceID, j.AgentID, ops, ops.UnpublishAndDiscard); err != nil {
			fail(errors.Join(joinErr, err))
			return
		}
	} else if err := rollbackRecovered(j.WorkspaceID, j.AgentID, ops, ops.DiscardPending); err != nil {
		fail(err)
		return
	}
	finishJournal(dir, stagingID, j, JournalRolledBack, RecoveryRolledBackMessage, ops, rep)
	rep.RolledBack = append(rep.RolledBack, stagingID)
}

// rollbackRecovered runs the leave (when the journal names a workspace) and
// then the discard, always both (revision 7: a C1 failure does not stop C2).
func rollbackRecovered(wsID, agentID string, ops RecoveryOps, discard func(string) error) error {
	var leaveErr error
	if wsID != "" {
		leaveErr = ops.Leave(wsID, agentID)
	}
	return errors.Join(leaveErr, discard(agentID))
}

// finishJournal writes the terminal journal state, deletes the staging folder
// (spec "Start-up recovery": staging folder deleted) and writes the recovery
// audit entry. The terminal state is written first so that a folder the
// delete leaves behind is skipped by the next run and removed by the next
// upload's Sweep.
func finishJournal(dir, stagingID string, j JournalFile, state JournalState, message string, ops RecoveryOps, rep *RecoveryReport) {
	j.State = state
	if err := WriteJournal(dir, j); err != nil {
		rep.Errors = append(rep.Errors, err)
	}
	// A committed import closed as done keeps its journal and private/ for
	// the undo window (spec B8 D8-14, B8R-30), as FinishApply does; a
	// rolled-back import is removed whole.
	if state == JournalDone {
		if _, err := RetireFinishedStaging(dir, time.Now()); err != nil {
			rep.Errors = append(rep.Errors, fmt.Errorf("omnpkg: recovery: retire staging %s: %w", stagingID, err))
		}
	} else if err := os.RemoveAll(dir); err != nil {
		rep.Errors = append(rep.Errors, fmt.Errorf("omnpkg: recovery: delete staging %s: %w", stagingID, err))
	}
	ops.Audit(string(state), strings.Join(j.IDs(), ","), stagingID, message, RecoveryLeftovers(j.Items))
}

// RecoveryLeftovers is the named leftovers a recovered journal leaves, in
// journal order (CA ruling 105, the strings of PackageImportUndoneDetails
// leftovers): "<kept_reason>:<ref>" for a kept item (for example
// unverified_item:<ref>, P2), then that item's unverified additions
// ("unverified_addition:<ref>/<path>", CA ruling 78; owner form for an
// owned item, CA ruling 123), without repeats.
func RecoveryLeftovers(items []JournalItem) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, it := range items {
		if it.State == ItemStateKept && it.KeptReason != "" {
			add(it.KeptReason + ":" + it.Ref)
		}
		for _, s := range unverifiedEntries(it) {
			add(s)
		}
	}
	return out
}

// removeOrphanPending discards every pending record that no kept journal
// names (FR-062: orphan *.pending, for example restored from a backup).
func removeOrphanPending(ops RecoveryOps, keep map[string]bool, rep *RecoveryReport) {
	ids, err := ops.PendingIDs()
	if err != nil {
		rep.Errors = append(rep.Errors, fmt.Errorf("omnpkg: recovery: list pending records: %w", err))
		return
	}
	sort.Strings(ids)
	for _, id := range ids {
		if keep[id] {
			continue
		}
		if err := ops.DiscardPending(id); err != nil {
			rep.Errors = append(rep.Errors, fmt.Errorf("omnpkg: recovery: discard orphan pending %s: %w", id, err))
			continue
		}
		rep.OrphansRemoved = append(rep.OrphansRemoved, id)
	}
}
