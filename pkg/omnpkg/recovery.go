package omnpkg

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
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
	// DiscardPending deletes <agentID>.pending, agents/<agentID>/ and what is
	// installed for that folder.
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
// error kind, never its text (which can name a path or a value). When the
// failed step is the undo of a committing import that could not be proven
// complete, the message also names the step that caused the undo and that
// the undo failed (CA ruling 173 addendum, item 2).
func recoveryFailedMessage(err error) string {
	msg := RecoveryFailedMessage
	if errors.Is(err, ErrNeedsRunningGateway) {
		msg = RecoveryNeedsRunningMessage
	}
	var u *unprovenUndoError
	if errors.As(err, &u) && u.step != "" {
		msg += " (cause: the " + u.step + " failed; then the undo failed)"
	}
	return msg
}

// Recovery steps whose failure leaves a committing import unproven (CA
// ruling 173 rows C and D). The audit names them, never the error text.
const (
	recoveryStepPresent = "present check"
	recoveryStepRejoin  = "re-join"
)

// recoveryStepError marks an error as the failure of one named recovery
// step (recoveryStepPresent, recoveryStepRejoin).
type recoveryStepError struct {
	step string
	err  error
}

func (e *recoveryStepError) Error() string { return e.err.Error() }
func (e *recoveryStepError) Unwrap() error { return e.err }

// recoveryStep is the named step err failed in, or "" when err is not a
// named step's failure (for example no Host to ask Present).
func recoveryStep(err error) string {
	var s *recoveryStepError
	if errors.As(err, &s) {
		return s.step
	}
	return ""
}

// unprovenUndoError is a failed undo of a committing import that recovery
// could not prove complete: both the undo's failure and the cause that
// started the undo stay matchable with errors.Is (CA ruling 173 addendum,
// item 2). step names the cause's recovery step, or is "".
type unprovenUndoError struct {
	undo, cause error
	step        string
}

func (e *unprovenUndoError) Error() string {
	return e.undo.Error() + "; undo started because the import could not be proven complete: " + e.cause.Error()
}

func (e *unprovenUndoError) Unwrap() []error { return []error{e.undo, e.cause} }

// recoveryRolledBackMessage is the audit message of a rolled-back import.
// An undo started because a named step left a committing import unproven
// names that step and its error kind (CA ruling 173 addendum, item 1; CA
// ruling 119 addendum A: state and error kind only).
func recoveryRolledBackMessage(step string) string {
	if step == "" {
		return RecoveryRolledBackMessage
	}
	return RecoveryRolledBackMessage + ": a step failed (" + step + "), so the import could not be proven complete"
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
// (recoverList, B2A-16), a journal with items by its state and items
// (recoverItems, CA rulings 166, 169).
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
		leftovers := RecoveryLeftovers(j.Items)
		if errors.Is(err, environmentsetup.ErrPlacesRemain) {
			leftovers = append(leftovers, LeftoverInstalledPrograms)
		}
		ops.Audit(string(j.State), strings.Join(j.IDs(), ","), stagingID, recoveryFailedMessage(err), leftovers)
	}
	if len(j.Items) > 0 || j.UndoPolicy == UndoPerson {
		// A person undo is never finished forward: it continues through
		// recoverItems and the per-agent check of rollbackAgents, also when
		// no item of another kind was kept (CA ruling 191 item 3, S-22d).
		// spec-base "item-only journals are valid": a version-2 journal of
		// other kinds may name no agent. A journal with items is decided by
		// its state and its items, never by agent publication alone (CA
		// rulings 166, 169; K5, J3).
		if len(j.IDs()) > 0 || j.Version >= 2 {
			// &j: fail writes rollback_incomplete with the items' progress.
			recoverItems(ctx, dir, stagingID, &j, ops, rep, fail)
			return
		}
	}
	if len(j.IDs()) == 0 {
		// A journal with neither agents nor version-2 items is corrupt.
		fail(errors.New("journal names no agent"))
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
		finishJournal(dir, stagingID, j, RecoveryClosedMessage, ops, rep)
		rep.Finished = append(rep.Finished, stagingID)
		return
	}
	rollbackAgents(dir, stagingID, &j, published, RecoveryRolledBackMessage, ops, rep, fail)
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
// failures; then the journal is closed as rolled_back with the audit
// message given. recoverItems also runs it for a journal with items once the
// items are undone (CA ruling 166). For a person undo each agent first
// passes personAgentStep, the same per-agent check as the live undo (CA
// ruling 191 item 3, S-22d), which keeps it or removes a published one in
// one hold of the agent store (AgentGuardedRemover, CA ruling 196 item 3);
// never through PublishedRemover. j holds the kept agents and the marks
// written.
func rollbackAgents(dir, stagingID string, j *JournalFile, published []bool, message string, ops RecoveryOps, rep *RecoveryReport, fail func(error)) {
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
		if j.UndoPolicy == UndoPerson {
			remove, err := personAgentStep(dir, j, id, published[i], ops)
			if err != nil {
				errs = append(errs, fmt.Errorf("undo check of agent %s: %w", id, err))
				continue
			}
			if !remove {
				continue
			}
		}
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
	finishRolledBack(dir, stagingID, *j, message, ops, rep, fail)
}

// recoverItems settles a version-2 journal with items, with or without agents
// (spec-base K5, I5, J2, J3, P2, P3, W7; CA rulings 166, 168, 169).
//
// The import is kept (closed as done) only when the journal says committed,
// or says committing and every agent is published and every item is Present
// as its kind checks it (K5 line 493, I5 line 33). A kept import with one
// agent re-joins it idempotently as S1a does. A committed journal is never
// undone (K5): when its import is not complete, or its re-join fails, the
// recovery fails without touching anything and the journal stays committed
// for the next start (CA rulings 169, 173).
//
// Every other journal is undone in the same pass, a committing one that
// recovery cannot prove complete included: an item not Present, a Present
// that returns an error, or a failed re-join of its one agent (CA ruling 173
// rows C and D; K5, J4, FR-062). The undo runs the items first (undoJournalItems: reverse phase order through each
// kind's Undo, an applying item without a marker kept as unverified_item,
// P2; a planned item untouched, P3), then every agent as recoverList does
// (J2). An item of a kind this build does not register, operations that carry
// no Host when one is needed, or a failed step fail the recovery before any
// agent is undone: the journal becomes rollback_incomplete with the progress
// so far and is kept for the next start (J3). Nothing is reported as rolled
// back while an item may still be live. When the undo of an unproven
// committing journal fails, the failure names the cause that started the
// undo too; when it succeeds, its one audit line names the cause's step
// (CA ruling 173 addendum, items 1 and 2).
func recoverItems(ctx context.Context, dir, stagingID string, j *JournalFile, ops RecoveryOps, rep *RecoveryReport, fail func(error)) {
	var published []bool
	rolledBack := RecoveryRolledBackMessage
	if j.State == JournalCommitting || j.State == JournalCommitted {
		if err := itemKindsRegistered(j.Items); err != nil {
			fail(err)
			return
		}
		// unproven is why a committing journal is undone though its
		// completeness could not be decided (CA ruling 173 rows C and D).
		var unproven error
		missing, err := itemsNotComplete(ctx, dir, *j, ops)
		switch {
		case err != nil:
			// Only a committing journal asks Present, so only it can get
			// here; a committed one would still be kept (K5).
			if j.State == JournalCommitted {
				fail(err)
				return
			}
			unproven = err
		case len(missing) == 0:
			var ok bool
			if published, ok = agentsPublished(j.IDs(), ops, fail); !ok {
				return
			}
			if !slices.Contains(published, false) {
				jerr := keepRecovered(dir, stagingID, *j, ops, rep)
				if jerr == nil {
					return
				}
				if j.State == JournalCommitted {
					fail(jerr)
					return
				}
				unproven = jerr
				break
			}
			for i, id := range j.IDs() {
				if !published[i] {
					missing = append(missing, "agent "+id+" (not published)")
				}
			}
		}
		if j.State == JournalCommitted {
			fail(fmt.Errorf("journal is committed but the import is not complete: %s", strings.Join(missing, ", ")))
			return
		}
		if unproven != nil {
			step := recoveryStep(unproven)
			rolledBack = recoveryRolledBackMessage(step)
			failUndo := fail
			fail = func(err error) {
				failUndo(&unprovenUndoError{undo: err, cause: unproven, step: step})
			}
		}
	}
	if !undoJournalItems(ctx, dir, j, ops, fail) {
		return
	}
	if len(j.IDs()) == 0 {
		finishRolledBack(dir, stagingID, *j, rolledBack, ops, rep, fail)
		return
	}
	// W7: the reverse intent is durable before the first agent inverse too,
	// also when no item needed one (planned items only, P3). A journal
	// already rolling back or left rollback_incomplete keeps its state.
	if j.State != JournalRollingBack && j.State != JournalRollbackIncomplete {
		j.State = JournalRollingBack
		if err := WriteJournal(dir, *j); err != nil {
			fail(err)
			return
		}
	}
	if published == nil {
		var ok bool
		if published, ok = agentsPublished(j.IDs(), ops, fail); !ok {
			return
		}
	}
	rollbackAgents(dir, stagingID, j, published, rolledBack, ops, rep, fail)
}

// keepRecovered closes a complete import as done (K5). A journal of one agent
// re-joins it to its workspace first, the idempotent re-join of S1a. A failed
// re-join closes nothing and is returned: recoverItems then keeps a
// committed journal for the next start, since a committed import is never
// undone, and undoes a committing one in the same pass (CA ruling 173 row D;
// J4).
func keepRecovered(dir, stagingID string, j JournalFile, ops RecoveryOps, rep *RecoveryReport) error {
	message := RecoveryClosedMessage
	if ids := j.IDs(); len(ids) == 1 {
		message = RecoveryFinishedMessage
		if j.WorkspaceID != "" {
			if err := ops.Join(j.WorkspaceID, ids[0]); err != nil {
				return &recoveryStepError{step: recoveryStepRejoin, err: fmt.Errorf("re-join agent %s: %w", ids[0], err)}
			}
		}
	}
	finishJournal(dir, stagingID, j, message, ops, rep)
	rep.Finished = append(rep.Finished, stagingID)
	return nil
}

// itemsNotComplete names every item of j that is not complete. An item is
// complete when its state is one itemPresent accepts and, for a committing
// journal, its registered kind's Present confirms it (I5, K5); a committed
// journal is judged by the item states only. Present runs on the recovery
// Host with the staging folder's private store, as the undo does; operations
// that carry no Host when Present must be asked, or a failed Present, are an
// error, which recoverItems treats as not proven complete: the committing
// journal is undone in the same pass (CA ruling 173 row C).
func itemsNotComplete(ctx context.Context, dir string, j JournalFile, ops RecoveryOps) ([]string, error) {
	var missing []string
	for _, it := range j.Items {
		if !itemPresent(it.State) {
			missing = append(missing, it.Ref+" ("+it.State+")")
		}
	}
	if len(missing) > 0 || j.State != JournalCommitting {
		return missing, nil
	}
	h, ok := recoveryHost(ops, dir)
	if !ok {
		it := j.Items[0]
		return nil, fmt.Errorf("these recovery operations carry no Host to check that item %s of kind %s is present", it.Ref, it.Kind)
	}
	err := withRecoveryRun(dir, h, UndoAutomatic, func() error {
		for _, it := range j.Items {
			k, _ := KindOf(it.Kind) // itemKindsRegistered ran first
			present, err := k.Present(ctx, h, it)
			if err != nil {
				return &recoveryStepError{step: recoveryStepPresent, err: fmt.Errorf("check item %s is present: %w", it.Ref, err)}
			}
			if !present {
				missing = append(missing, it.Ref+" (not present)")
			}
		}
		return nil
	})
	return missing, err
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
// false; j then holds the progress. It runs before any agent is undone (CA
// rulings 166, 169).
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
func undoItems(ctx context.Context, dir string, j *JournalFile, h Host) error {
	policy := j.UndoPolicy
	switch policy {
	case "", UndoAutomatic:
		policy = UndoAutomatic
	case UndoPerson:
	default:
		return fmt.Errorf("journal undo policy %q is not known", j.UndoPolicy)
	}
	return withRecoveryRun(dir, h, policy, func() error {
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
		// CA rulings 104, 105: a kind that keeps an item checkpoints it
		// through the Host and returns nil, and the loop saves no new
		// checkpoint for it. The loop's items are the truth: j takes them
		// (and the journal is written when they differ), so a kept item
		// reaches the journal and the audit's leftovers (P2).
		if items := loop.Items(); !reflect.DeepEqual(items, j.Items) {
			j.Items = items
			if werr := WriteJournal(dir, *j); werr != nil {
				errs = append(errs, werr)
			}
		}
		return errors.Join(errs...)
	})
}

// withRecoveryRun runs fn with h's RunContext set for start-up recovery of
// the journal in dir: RunOpRecover, the given undo policy, no guard, and the
// staging folder's private store; the RunContext is restored and the store
// closed afterwards.
func withRecoveryRun(dir string, h Host, policy string, fn func() error) (err error) {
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
	return fn()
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
			finishJournal(dir, stagingID, j, RecoveryFinishedMessage, ops, rep)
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
	finishRolledBack(dir, stagingID, j, RecoveryRolledBackMessage, ops, rep, fail)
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

// finishJournal closes an import recovery keeps: it writes JournalDone, retires
// the staging folder, and writes the recovery audit entry. The terminal state
// is written first so the next run skips it and the upload's Sweep can retry
// the cleanup. The journal and private/ stay within the Undo window.
func finishJournal(dir, stagingID string, j JournalFile, message string, ops RecoveryOps, rep *RecoveryReport) {
	j.State = JournalDone
	if err := WriteJournal(dir, j); err != nil {
		rep.Errors = append(rep.Errors, err)
	}
	retireRecovered(dir, stagingID, rep)
	ops.Audit(string(j.State), strings.Join(j.IDs(), ","), stagingID, message, RecoveryLeftovers(j.Items))
}

// finishRolledBack closes an import recovery has undone: it writes
// JournalRolledBack, clears the staging folder (a completed person undo keeps
// its journal for readback), and only then reports the import as rolled back,
// in the audit log and in rep. When the terminal state can't be written the
// import isn't settled in this pass: the staging stays, fail reports it, and
// the next start settles it. That write can fail after its rename, with the
// terminal state already on disk, which the next start would skip; so the
// unfinished state is written back first.
func finishRolledBack(dir, stagingID string, j JournalFile, message string, ops RecoveryOps, rep *RecoveryReport, fail func(error)) {
	j.State = JournalRolledBack
	if err := WriteJournal(dir, j); err != nil {
		j.State = JournalRollbackIncomplete
		if werr := WriteJournal(dir, j); werr != nil {
			rep.Errors = append(rep.Errors, werr)
		}
		fail(fmt.Errorf("close the undone import: %w", err))
		return
	}
	if j.UndoPolicy == UndoPerson {
		retireRecovered(dir, stagingID, rep)
	} else if err := os.RemoveAll(dir); err != nil {
		rep.Errors = append(rep.Errors, fmt.Errorf("omnpkg: recovery: delete staging %s: %w", stagingID, err))
	}
	ops.Audit(string(j.State), strings.Join(j.IDs(), ","), stagingID, message, RecoveryLeftovers(j.Items))
	rep.RolledBack = append(rep.RolledBack, stagingID)
}

func retireRecovered(dir, stagingID string, rep *RecoveryReport) {
	if _, err := RetireFinishedStaging(dir, time.Now()); err != nil {
		rep.Errors = append(rep.Errors, fmt.Errorf("omnpkg: recovery: retire staging %s: %w", stagingID, err))
	}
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
