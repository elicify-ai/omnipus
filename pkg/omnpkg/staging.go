package omnpkg

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// Staging lifecycle states (Staging lifecycle table; FR-022, FR-039).
type StagingState string

const (
	StagingReceiving    StagingState = "receiving"
	StagingReady        StagingState = "ready"
	StagingApplying     StagingState = "applying"
	StagingDone         StagingState = "done"
	StagingNeedsCleanup StagingState = "needs-cleanup"

	// StagingCancelled (B1 cancel lifecycle; spec "Cancel lifecycle"): a ready
	// staging whose folder could not be removed. It can never be applied, does
	// not count as a slot, and its folder removal is attempted again by the
	// next upload's Sweep or a repeated cancel — never on a timer or at boot.
	StagingCancelled StagingState = "cancelled"
)

// UnfinishedImport names a kept orphan staging for the unfinished_import_found
// warning (FR-044): agent ID and staging folder.
//
// AgentIDs lists every agent the journal names (B2A-15); AgentID is the first
// of them (the one agent of a pre-B2 or one-agent journal).
type UnfinishedImport struct {
	StagingID string
	AgentID   string
	AgentIDs  []string
}

type stagingEntry struct {
	state   StagingState
	readyAt time.Time
}

// StagingRegistry is the in-memory staging registry guarded by one lock
// (Staging lifecycle). now is the clock (fake in tests); base is the staging
// root folder ($OMNIPUS_HOME/backups/.staging) for orphan handling.
type StagingRegistry struct {
	mu      sync.Mutex
	base    string
	now     func() time.Time
	entries map[string]*stagingEntry
	orphans map[string]UnfinishedImport // kept orphan folders with an unfinished journal

	// RemoveDir is nil in production. A test sets it to make folder removal
	// fail (the B1 cancel spec's "test seam makes the removal fail"): when
	// set, it replaces os.RemoveAll for the cancel removals only, that is
	// Cancel's removal and Sweep's retry for a cancelled staging.
	RemoveDir func(dir string) error

	// AfterBeginApply is nil in production. A test sets it to pause an apply
	// right after BeginApply moved the staging to applying (the B1
	// cancel/apply interleaving checkpoint). Called with the registry lock
	// RELEASED, so the test's concurrent cancel can take the lock; the apply
	// resumes when the function returns (a channel handshake, never a sleep).
	AfterBeginApply func(id string)
}

// NewStagingRegistry builds a registry over base with the given clock.
func NewStagingRegistry(base string, now func() time.Time) *StagingRegistry {
	return &StagingRegistry{
		base:    base,
		now:     now,
		entries: map[string]*stagingEntry{},
		orphans: map[string]UnfinishedImport{},
	}
}

// Dir returns the folder of a registered staging.
func (r *StagingRegistry) Dir(id string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.entries[id]; !ok {
		return "", newErr(CodeStagingNotFound)
	}
	return r.stagingPath(id)
}

// stagingPath is the folder of staging id under the staging root. Only a
// canonical staging UUID (the form Reserve issues) names a folder, so an ID
// can never point outside the root; anything else is staging_not_found.
func (r *StagingRegistry) stagingPath(id string) (string, error) {
	u, err := uuid.Parse(id)
	if err != nil || u.String() != id {
		return "", newErr(CodeStagingNotFound)
	}
	if !filepath.IsLocal(id) {
		return "", newErr(CodeStagingNotFound)
	}
	return filepath.Join(r.base, id), nil
}

// expiredLocked reports a ready staging at or past its 30-minute expiry.
func (r *StagingRegistry) expiredLocked(e *stagingEntry) bool {
	return e.state == StagingReady && !r.now().Before(e.readyAt.Add(StagingReadyTTL))
}

// slotsUsedLocked counts receiving, unexpired ready, applying, needs-cleanup
// and kept orphans.
func (r *StagingRegistry) slotsUsedLocked() int {
	used := len(r.orphans)
	for _, e := range r.entries {
		switch e.state {
		case StagingReceiving, StagingApplying, StagingNeedsCleanup:
			used++
		case StagingReady:
			if !r.expiredLocked(e) {
				used++
			}
		}
	}
	return used
}

// Reserve claims a slot (counting every live state plus kept orphans; at most
// MaxStagedImports) before decoding (FR-022) and creates the staging folder.
func (r *StagingRegistry) Reserve() (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.slotsUsedLocked() >= MaxStagedImports {
		return "", newErr(CodeTooManyStagedImports, "limit", fmt.Sprint(MaxStagedImports))
	}
	u, err := uuid.NewRandom()
	if err != nil {
		return "", fmt.Errorf("omnpkg: generate staging ID: %w", err)
	}
	id := u.String()
	dir := filepath.Join(r.base, id)
	if err := mkdirAllSynced(dir); err != nil {
		if rmErr := os.Remove(dir); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("remove staging folder: %w", rmErr))
		}
		return "", fmt.Errorf("omnpkg: create staging folder: %w", err)
	}
	r.entries[id] = &stagingEntry{state: StagingReceiving}
	return id, nil
}

// mkdirAllSynced creates dir and any missing ancestors, then syncs the parent
// of every folder it created, so each new folder's entry is durable. The
// journal written inside the staging folder later syncs only that folder, so
// without this a power cut can lose the folder, journal included.
func mkdirAllSynced(dir string) error {
	var created []string
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(d); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		created = append(created, d)
		if filepath.Dir(d) == d {
			break
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for _, d := range created {
		if err := fileutil.SyncDir(filepath.Dir(d)); err != nil {
			return err
		}
	}
	return nil
}

// MarkReady moves a receiving staging to ready; the expiry clock starts here.
func (r *StagingRegistry) MarkReady(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[id]
	if !ok {
		return newErr(CodeStagingNotFound)
	}
	if e.state != StagingReceiving {
		return fmt.Errorf("omnpkg: staging %s is %s, not %s", id, e.state, StagingReceiving)
	}
	e.state = StagingReady
	e.readyAt = r.now()
	return nil
}

// State reports the staging's current state.
func (r *StagingRegistry) State(id string) (StagingState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[id]
	if !ok {
		return "", newErr(CodeStagingNotFound)
	}
	return e.state, nil
}

// BeginApply atomically moves ready → applying (404 staging_not_found for any
// other state or an expired staging; 409 import_in_progress when an apply is
// already running anywhere, FR-038).
func (r *StagingRegistry) BeginApply(id string) error {
	r.mu.Lock()
	e, ok := r.entries[id]
	if !ok || e.state != StagingReady || r.expiredLocked(e) {
		r.mu.Unlock()
		return newErr(CodeStagingNotFound)
	}
	for _, other := range r.entries {
		if other.state == StagingApplying {
			r.mu.Unlock()
			return newErr(CodeImportInProgress)
		}
	}
	e.state = StagingApplying
	hook := r.AfterBeginApply
	r.mu.Unlock()
	// Test seam (nil in production): pauses the apply at the B1 interleaving
	// checkpoint — the state change is visible, the lock is released, so a
	// concurrent cancel observes "applying" (spec "Cancel and apply at the
	// same moment"). Behaviour with the hook nil is unchanged.
	if hook != nil {
		hook(id)
	}
	return nil
}

// Cancel is the B1 ready-only cancel (spec "Cancel lifecycle"): one registry
// operation under the single lock, with no separate state check before it.
// A ready staging (expired or not) has its folder removed and its entry
// dropped (nil, 204). When the removal fails the entry moves to cancelled
// (never applicable, not a slot) and staging_cleanup_failed is returned with
// the removal error joined; a repeated cancel of a cancelled entry retries
// the removal the same way. receiving, applying and needs-cleanup answer
// staging_busy and change nothing; done and unknown IDs answer
// staging_not_found. It is not Release, which frees any state.
func (r *StagingRegistry) Cancel(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[id]
	if !ok || e.state == StagingDone {
		return newErr(CodeStagingNotFound)
	}
	switch e.state {
	case StagingReady, StagingCancelled:
	default:
		return newErr(CodeStagingBusy)
	}
	if err := r.removeDirLocked(id); err != nil {
		e.state = StagingCancelled
		return errors.Join(newErr(CodeStagingCleanupFailed), fmt.Errorf("omnpkg: remove cancelled staging folder: %w", err))
	}
	delete(r.entries, id)
	return nil
}

// removeDirLocked removes a cancelled or cancelling staging's folder through
// the RemoveDir seam when a test set it, else os.RemoveAll.
func (r *StagingRegistry) removeDirLocked(id string) error {
	dir, err := r.stagingPath(id)
	if err != nil {
		return err
	}
	if r.RemoveDir != nil {
		return r.RemoveDir(dir)
	}
	return os.RemoveAll(dir)
}

// AbortApply returns an applying staging to ready after a refusal that wrote
// nothing, with the expiry clock unchanged (Staging lifecycle "End").
func (r *StagingRegistry) AbortApply(id string) error {
	return r.transition(id, StagingApplying, func(e *stagingEntry) { e.state = StagingReady })
}

// FinishApply completes an apply: done, ID consumed, the folder retired by
// RetireFinishedStaging (a committed import keeps its journal and private/
// for UndoWindow; anything else is deleted). The state is done even when the
// folder work fails (the error is returned; the next sweep retries it
// through the finished journal). A done staging holds no upload slot.
func (r *StagingRegistry) FinishApply(id string) error {
	if err := r.transition(id, StagingApplying, func(e *stagingEntry) { e.state = StagingDone }); err != nil {
		return err
	}
	dir, err := r.stagingPath(id)
	if err != nil {
		return err
	}
	if _, err := RetireFinishedStaging(dir, r.now()); err != nil {
		return fmt.Errorf("omnpkg: retire finished staging folder: %w", err)
	}
	return nil
}

// StagingPrivateDir is the import run's private folder inside its staging
// folder (before-images and receipts, base S4, I23); person undo reads it.
const StagingPrivateDir = "private"

// StagingAgentBaselineName is the agents' undo baseline file at the staging
// folder root, next to the journal (U2g for the agents; CA ruling 124). It
// holds revisions, part names and hashes only (BASE-20) and is retained
// exactly as long as private/ is.
const StagingAgentBaselineName = "agent-undo-baseline.json"

// RetireFinishedStaging applies the retention rule to the staging folder dir
// of a finished import (spec B8 D8-14, B8R-30, B8-R3-10; Q139 A). An import
// that ListUndoableImports would list (committed, with a commit time less
// than UndoWindow before now) keeps its journal and, until a person undo has
// completed, its private/ folder; every other entry (the package, payload/)
// is removed and kept reports true. Anything else (no or unreadable journal,
// no commit time, an automatic rollback, the window ended) removes the whole
// folder and kept reports false. FinishApply, Sweep and start-up recovery
// share it.
func RetireFinishedStaging(dir string, now time.Time) (kept bool, err error) {
	j, jerr := ReadJournal(dir)
	if jerr != nil {
		return false, removeStagingFolder(dir)
	}
	state, listed := importListState(j)
	if !listed || j.CommittedAt == nil || !now.Before(j.CommittedAt.UTC().Add(UndoWindow)) {
		return false, removeStagingFolder(dir)
	}
	notUndone := state != ImportListUndone
	keep := map[string]bool{JournalName: true, StagingPrivateDir: notUndone, StagingAgentBaselineName: notUndone}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return true, fmt.Errorf("omnpkg: read retained staging folder: %w", err)
	}
	var errs []error
	for _, de := range entries {
		if keep[de.Name()] {
			continue
		}
		if rerr := os.RemoveAll(filepath.Join(dir, de.Name())); rerr != nil {
			errs = append(errs, rerr)
		}
	}
	if len(errs) > 0 {
		return true, fmt.Errorf("omnpkg: trim retained staging folder: %w", errors.Join(errs...))
	}
	return true, nil
}

func removeStagingFolder(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("omnpkg: delete finished staging folder: %w", err)
	}
	return nil
}

// NeedsCleanup moves a live staging to needs-cleanup (incomplete rollback):
// kept, never expires, counts in the slots (FR-022).
func (r *StagingRegistry) NeedsCleanup(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[id]
	if !ok || e.state == StagingDone {
		return newErr(CodeStagingNotFound)
	}
	e.state = StagingNeedsCleanup
	return nil
}

// Release drops a failed upload's slot and folder. The slot is freed even when
// the folder delete fails (the error is returned; the next sweep removes the
// journal-less folder).
func (r *StagingRegistry) Release(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.entries[id]; !ok {
		return newErr(CodeStagingNotFound)
	}
	delete(r.entries, id)
	dir, err := r.stagingPath(id)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("omnpkg: delete released staging folder: %w", err)
	}
	return nil
}

func (r *StagingRegistry) transition(id string, from StagingState, apply func(*stagingEntry)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[id]
	if !ok {
		return newErr(CodeStagingNotFound)
	}
	if e.state != from {
		return fmt.Errorf("omnpkg: staging %s is %s, not %s", id, e.state, from)
	}
	apply(e)
	return nil
}

// Sweep is the per-upload maintenance: drop needs-cleanup entries whose folder
// is gone, retry the folder removal of cancelled stagings (dropping each one
// whose removal succeeds), delete expired ready stagings and orphan folders
// whose journal is absent, retire orphan folders whose journal is terminal
// (done / rolled_back) by RetireFinishedStaging (a committed import is kept
// for UndoWindow without a slot, then deleted), keep unfinished-journal orphans
// (started / committed / rollback_incomplete — they hold a slot and are
// returned for the unfinished_import_found warning, FR-044). A folder that
// cannot be deleted stays and is retried by the next sweep.
func (r *StagingRegistry) Sweep() []UnfinishedImport {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, e := range r.entries {
		switch {
		case e.state == StagingNeedsCleanup && !r.folderExists(id):
			delete(r.entries, id)
		case e.state == StagingCancelled:
			// B1: a cancel whose folder removal failed is retried here, at
			// the next upload; the entry goes once the removal succeeds.
			if r.removeDirLocked(id) == nil {
				delete(r.entries, id)
			}
		case r.expiredLocked(e):
			if dir, err := r.stagingPath(id); err == nil && os.RemoveAll(dir) == nil {
				delete(r.entries, id)
			}
		}
	}
	r.orphans = r.scanOrphansLocked()
	kept := make([]UnfinishedImport, 0, len(r.orphans))
	for _, u := range r.orphans {
		kept = append(kept, u)
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].StagingID < kept[j].StagingID })
	return kept
}

// scanOrphansLocked walks the staging root for folders the registry does not
// hold (left by a restart) and the done ones: journal-less ones are deleted,
// finished ones are retired (RetireFinishedStaging), unfinished ones are kept. A journal that exists but cannot be read is kept
// as unfinished (never delete what recovery may still need).
func (r *StagingRegistry) scanOrphansLocked() map[string]UnfinishedImport {
	kept := map[string]UnfinishedImport{}
	dirEntries, err := os.ReadDir(r.base)
	if err != nil {
		return kept
	}
	for _, de := range dirEntries {
		id := de.Name()
		if !de.IsDir() {
			continue
		}
		if e, live := r.entries[id]; live && e.state != StagingDone {
			continue
		}
		dir := filepath.Join(r.base, id)
		j, jerr := ReadJournal(dir)
		switch {
		case jerr == nil && !j.State.Terminal():
			ids := j.IDs()
			first := ""
			if len(ids) > 0 {
				first = ids[0]
			}
			kept[id] = UnfinishedImport{StagingID: id, AgentID: first, AgentIDs: ids}
		case jerr == nil:
			// A finished import: kept for UndoWindow (holding no slot) or
			// removed. A failure is retried by the next sweep.
			_, _ = RetireFinishedStaging(dir, r.now())
		case errors.Is(jerr, fs.ErrNotExist):
			_ = os.RemoveAll(dir) // retried by the next sweep when it fails
		default:
			kept[id] = UnfinishedImport{StagingID: id}
		}
	}
	return kept
}

func (r *StagingRegistry) folderExists(id string) bool {
	dir, err := r.stagingPath(id)
	if err != nil {
		return false
	}
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}
