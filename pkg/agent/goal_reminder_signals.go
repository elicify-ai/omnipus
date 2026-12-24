package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/goal"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// collectGoalReminderProgress observes the current window while work.mu is held.
// Busy is separate from progress: unchanged running presence never resets the
// streak, and unknown sources never become an unproductive assessment.
func (al *AgentLoop) collectGoalReminderProgress(sessionID string, rec *goal.Goal, work *goalReminderWork, since, observedAt time.Time) (goalReminderProgress, bool, error) {
	var progress goalReminderProgress
	work.busyLabels = work.busyLabels[:0]
	work.busyLabelCount = 0
	if since.IsZero() {
		since = goalReminderInitialBoundary(rec)
		if since.IsZero() {
			return progress, false, errors.New("goal reminder: no persisted activity boundary")
		}
	}
	scope, err := al.reminderScope(sessionID)
	if err != nil {
		return progress, false, err
	}
	busy, processProgress := al.reminderBackgroundProcesses(scope, work, since)
	busy = busy || al.goalAdjudicationInFlight(sessionID)
	progress.background = processProgress
	jobsBusy, jobsProgress, err := al.reminderOwnedJobs(sessionID, scope, work, since)
	if err != nil {
		return progress, false, err
	}
	busy, progress.background = busy || jobsBusy, progress.background || jobsProgress
	progress.tool = !since.IsZero() && work.toolActivityAt.After(since)
	progress.evidence, err = al.reminderEvidence(rec, scope, work, since)
	if err != nil {
		return progress, false, err
	}
	progress.descendant, err = al.reminderDescendantOutput(sessionID, rec, scope, work, since)
	if err != nil {
		return progress, false, err
	}
	store := al.ResolveSessionStore(sessionID)
	if store == nil {
		return progress, false, errors.New("goal reminder: session store is unavailable")
	}
	meta, err := store.GetMeta(sessionID)
	if err != nil {
		return progress, false, fmt.Errorf("goal reminder: read workspace association: %w", err)
	}
	if meta == nil {
		return progress, false, errors.New("goal reminder: workspace association is unavailable")
	}
	progress.files, err = al.reminderScopedDiff(sessionID, meta.WorkspaceID)
	if err != nil {
		return progress, false, err
	}
	observeGoalBusyStall(work, busy, progress, observedAt)
	if goalReminderMadeProgress(progress) {
		work.observedProgress = true
	}
	// Return fresh activity separately from the retained outcome latch. A busy
	// reset may consume this window without manufacturing new activity later.
	return progress, busy, nil
}

// goalReminderInitialBoundary bootstraps only a missing RAM watermark from
// existing goal clocks. It never treats earlier goals' old work as new activity.
func goalReminderInitialBoundary(rec *goal.Goal) time.Time {
	at := effectiveGoalActivity(rec)
	if rec != nil && rec.StartedAt != nil && rec.StartedAt.After(at) {
		at = *rec.StartedAt
	}
	return at
}

func (al *AgentLoop) reminderEvidence(rec *goal.Goal, scope *goalReminderScope, work *goalReminderWork, since time.Time) (bool, error) {
	taskIDs := make(map[string]bool)
	if rec.OwnerKind == generated.GoalOwnerKindTask {
		taskIDs[rec.OwnerID] = true
	}
	for _, record := range scope.records {
		if scope.sessions[record.SessionID] && record.Origin != nil && record.Origin.TaskID != "" {
			taskIDs[record.Origin.TaskID] = true
		}
	}
	progress := false
	for taskID := range taskIDs {
		records, err := al.evidenceStore().List(taskID)
		if err != nil {
			return false, fmt.Errorf("goal reminder: read check evidence: %w", err)
		}
		entries, err := os.ReadDir(filepath.Join(config.OmnipusHomeDir(), "tasks_evidence", taskID))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("goal reminder: inspect check evidence: %w", err)
		}
		files := 0
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
				files++
			}
		}
		if files != len(records) {
			return false, errors.New("goal reminder: check evidence is partially unreadable")
		}
		if len(records) == 0 {
			continue
		}
		// Read every retained run before any record can latch progress.
		// Task id alone does not say which execution wrote the check.
		store := GetTaskStore(al)
		if store == nil {
			return false, errors.New("goal reminder: check evidence run store is unavailable")
		}
		runs, err := reminderTaskRuns(store, taskID)
		if err != nil {
			return false, fmt.Errorf("goal reminder: read check execution ownership: %w", err)
		}
		for _, record := range records {
			if record.ID == "" || record.TaskID != taskID || record.PolicyDenied || record.TimedOut || record.ExitCode < 0 {
				continue
			}
			at, err := parseReminderTime(record.RecordedAt)
			if err != nil {
				return false, err
			}
			owned, err := reminderEvidenceOwned(scope, taskID, runs, at)
			if err != nil {
				return false, fmt.Errorf("goal reminder: resolve check execution window: %w", err)
			}
			if !owned {
				continue
			}
			progress = reminderEvent(work, "evidence:"+record.ID, at, since) || progress
		}
	}
	return progress, nil
}

// goalReminderHelperWindowStart is when the goal started (Activate and
// Reactivate stamp StartedAt). It is not the moving activity watermark: a
// helper active at any moment since the goal started belongs to the goal
// (issue #1852). A record without StartedAt falls back to its creation.
func goalReminderHelperWindowStart(rec *goal.Goal) time.Time {
	if rec == nil {
		return time.Time{}
	}
	if rec.StartedAt != nil {
		return *rec.StartedAt
	}
	return rec.CreatedAt
}

// goalReminderHelperInWindow reports whether a helper was active since the
// goal started: created at or after the start, last active at or after it,
// or still running (a running turn's activity is stamped only at admission
// and at its end). A session without a lifecycle record cannot be proven
// old, so it stays in.
func goalReminderHelperInWindow(record *session.LifecycleRecord, start time.Time) bool {
	if record == nil || start.IsZero() {
		return true
	}
	return !record.CreatedAt.Before(start) || !record.LastActivityAt.Before(start) ||
		record.State == session.LifecycleRunning
}

func (al *AgentLoop) reminderDescendantOutput(root string, rec *goal.Goal, scope *goalReminderScope, work *goalReminderWork, since time.Time) (bool, error) {
	progress := false
	start := goalReminderHelperWindowStart(rec)
	records := make(map[string]*session.LifecycleRecord, len(scope.records))
	for i := range scope.records {
		records[scope.records[i].SessionID] = &scope.records[i]
	}
	skipped := make(map[string]bool)
	for id := range scope.sessions {
		if id == root {
			continue // root text/claim-only replies are deliberately not progress
		}
		if !goalReminderHelperInWindow(records[id], start) {
			continue // helpers from before the goal never affect its reminder
		}
		store := al.ResolveSessionStore(id)
		if store == nil {
			// Deleted or archived during the goal: skip visibly, never as progress.
			skipped[id] = true
			noteGoalReminderUnavailableHelper(work, rec.GoalID, id)
			continue
		}
		delete(work.unavailableWarned, id) // back again: a later loss is logged anew
		entries, err := store.ReadTranscript(id)
		if err != nil {
			return false, fmt.Errorf("goal reminder: read descendant activity: %w", err)
		}
		for _, entry := range entries {
			if entry.Role == "assistant" && strings.TrimSpace(entry.Content) != "" {
				progress = reminderEvent(work, "child-output:"+id+":"+entry.ID, entry.Timestamp, since) || progress
			}
		}
	}
	for i := range scope.records {
		record := &scope.records[i]
		if record.SessionID == root || !scope.sessions[record.SessionID] || record.FinalDelivery == nil || record.FinalDelivery.CommitID == "" {
			continue
		}
		if skipped[record.SessionID] || !goalReminderHelperInWindow(record, start) {
			continue // a skipped or pre-goal helper's final delivery is not progress either
		}
		progress = reminderEvent(work, "child-final:"+record.FinalDelivery.CommitID, record.LastActivityAt, since) || progress
	}
	return progress, nil
}

// noteGoalReminderUnavailableHelper writes the skip WARN once per goal and
// helper. Every assessment sweep sees the same lost helper; repeating the
// line would bury other warnings. The caller holds work.mu.
func noteGoalReminderUnavailableHelper(work *goalReminderWork, goalID, id string) {
	if work.unavailableWarned[id] {
		return
	}
	if work.unavailableWarned == nil {
		work.unavailableWarned = make(map[string]bool)
	}
	work.unavailableWarned[id] = true
	logger.WarnCF("agent", "goal reminder: skipped a helper session whose transcript cannot be opened; it does not count as progress",
		map[string]any{"session_id": id, "goal_id": goalID, "reason": "the helper's session store is unavailable (deleted or archived)"})
}

// reminderScopedDiff reuses the existing guarded HEAD-range boundary. Unlike
// the legacy Boolean helper, failed reads preserve the last usable boundary.
func (al *AgentLoop) reminderScopedDiff(sessionID, workspaceID string) (bool, error) {
	if changed, applies, err := al.goalCopyLook(sessionID); applies {
		if err != nil {
			return false, fmt.Errorf("goal reminder: %w: %w", errGoalCopyUnread, err)
		}
		return changed, nil
	}
	if strings.TrimSpace(workspaceID) == "" {
		return false, nil
	}
	dir, err := workspace.SafeWorkDir(config.OmnipusHomeDir(), workspaceID)
	if err != nil {
		return false, err
	}
	repo, err := gitevidence.Open(dir, gitevidence.WithSecretScanner(al.verifierEvidenceScanner()))
	if errors.Is(err, gitevidence.ErrNestedRepo) {
		return false, nil // existing supported no-evidence-layer posture
	}
	if err != nil {
		return false, fmt.Errorf("goal reminder: open scoped evidence: %w", err)
	}
	head, err := repo.Head()
	if err != nil {
		return false, fmt.Errorf("goal reminder: read scoped boundary: %w", err)
	}
	s := goalTriggers()
	s.mu.Lock()
	boundary, known := s.diffBoundaryHash[sessionID]
	s.mu.Unlock()
	changed := false
	if known && boundary != head && head != "" {
		var diff *gitevidence.DiffEvidence
		if boundary == "" {
			// We observed this repo while unborn. The new boundary is
			// necessarily inside this window, including a root commit's
			// real inserted files; it is not an old workspace-wide diff.
			diff, err = repo.AttemptDiff(nil)
		} else {
			diff, err = repo.Diff(boundary, head, nil)
		}
		if err != nil {
			return false, fmt.Errorf("goal reminder: read scoped diff: %w", err)
		}
		changed = diff != nil && len(diff.Files) != 0
	}
	s.mu.Lock()
	s.diffBoundaryHash[sessionID] = head
	s.mu.Unlock()
	return changed, nil
}

// goalCopyDiff is the diff of the isolated copy a goal's session works in,
// its own or the nearest ancestor's, against the commit the copy was made
// from (#1979 FR-032). applies false means no copy applies and the caller
// keeps today's shared-folder evidence. With applies true, an error means
// the copy cannot be read: the caller never falls back to the shared folder.
// It carries the patches, so it is the verifier's read; the reminder and the
// zero-output check need only the marker (goalCopyLook).
func (al *AgentLoop) goalCopyDiff(sessionID string) (diff gitevidence.CopyDiff, applies bool, err error) {
	applies, err = al.readGoalCopy(sessionID, func(ctx context.Context, c *session.IsolationCopy) error {
		var derr error
		diff, derr = gitevidence.DiffCopySinceBase(ctx, c.SourceRepo, c.Path, c.BaseCommit, al.copyDiffSecretCheck())
		return derr
	})
	if err != nil {
		return gitevidence.CopyDiff{}, applies, err
	}
	return diff, applies, nil
}

// goalCopyMarker is the marker of goalCopyDiff without the patches: no file
// content is read for a patch and no secret check runs, so the look stays
// cheap when a helper changed many files (#1979 FR-032).
func (al *AgentLoop) goalCopyMarker(sessionID string) (marker string, applies bool, err error) {
	applies, err = al.readGoalCopy(sessionID, func(ctx context.Context, c *session.IsolationCopy) error {
		var merr error
		marker, merr = gitevidence.CopyDiffMarker(ctx, c.SourceRepo, c.Path, c.BaseCommit)
		return merr
	})
	if err != nil {
		return "", applies, err
	}
	return marker, applies, nil
}

// readGoalCopy finds the isolated copy a goal's session works in and runs
// read on it within goalCopyLookTimeout. applies false means no copy
// applies; with applies true, an error means the copy could not be read.
func (al *AgentLoop) readGoalCopy(sessionID string, read func(context.Context, *session.IsolationCopy) error) (bool, error) {
	rec, found, err := al.nearestIsolationRecord(sessionID)
	if err != nil {
		return true, err
	}
	if !found {
		return false, nil
	}
	c := rec.Isolation
	switch {
	case c == nil:
		return true, fmt.Errorf("%w: the isolated copy of session %s was removed at its final end", errIsolationCopyUnusable, rec.SessionID)
	case !c.Bound() || c.BaseCommit == "" || c.SourceRepo == "":
		return true, fmt.Errorf("%w: the isolated copy of session %s has not been created", errIsolationCopyUnusable, rec.SessionID)
	case c.Survivor():
		return true, fmt.Errorf("%w: only part of the isolated copy of session %s is left", errIsolationCopyUnusable, rec.SessionID)
	}
	ctx, cancel := context.WithTimeout(context.Background(), goalCopyLookTimeout)
	defer cancel()
	if err = read(ctx, c); err != nil {
		if ctx.Err() != nil {
			return true, fmt.Errorf("read the isolated copy of session %s: git did not finish within %s and was stopped", rec.SessionID, goalCopyLookTimeout)
		}
		return true, fmt.Errorf("read the isolated copy of session %s: %w", rec.SessionID, err)
	}
	return true, nil
}

// goalCopyLookTimeout is the longest one read of a goal's isolated copy may
// take; then git is stopped and the copy counts as not read, never as
// unchanged (#1979 FR-032). One look takes about 1 s on a project of 16,500
// files; on a project of 5,000 files the marker look takes under 0.4 s and
// the verifier diff about 1.1 s even with all 5,000 changed. A variable so
// a test can shorten it.
var goalCopyLookTimeout = 10 * time.Second //nolint:gochecknoglobals // test seam for the time limit above

// goalCopyUnreadWarned holds the goal sessions whose copy read failure is
// already logged: one line per goal, not one per sweep. A good read clears
// the entry, so a later failure is logged again.
var goalCopyUnreadWarned sync.Map //nolint:gochecknoglobals // process-wide log dedup, see above

// noteGoalCopyRead logs a failed read of a goal's isolated copy once per goal
// session and clears the mark after a good read.
func noteGoalCopyRead(sessionID string, err error) {
	if err == nil {
		goalCopyUnreadWarned.Delete(sessionID)
		return
	}
	if _, already := goalCopyUnreadWarned.LoadOrStore(sessionID, true); already {
		return
	}
	logger.WarnCF("agent", "goal: the isolated copy could not be read; it does not count as unchanged",
		map[string]any{"session_id": sessionID, "error": err.Error()})
}

// errGoalCopyUnread marks a reminder assessment that stopped because the
// goal's isolated copy could not be read. goalCopyLook has already logged it
// once for the goal; the assessment is retried on the next sweep and is not
// reported again (#1979 FR-032).
var errGoalCopyUnread = errors.New("the goal's isolated copy could not be read")

// goalCopyMarkerPrefix marks a copy-diff marker in the per-session look
// boundary, so it is never compared with a commit id.
const goalCopyMarkerPrefix = "copy:"

// goalCopyLook is the one "has this goal's work changed anything since the
// last look" check for a goal whose session works in an isolated copy
// (#1979 FR-032), shared by the reminder (reminderScopedDiff) and the
// zero-output triple (resolveGoalScopedDiffEmpty). A helper in a copy does
// not have to commit, so the look compares the marker of the copy's full
// diff against its saved base (only the marker is read, no patch), kept in
// memory only; nothing is written into
// the project's git data. The first look sets the boundary and reports no
// change, as the shared-folder look does. A failed read, a stopped one
// included, keeps the last boundary, is logged once per goal, and is never
// reported as no change.
func (al *AgentLoop) goalCopyLook(sessionID string) (changed, applies bool, err error) {
	copyMarker, applies, err := al.goalCopyMarker(sessionID)
	if !applies {
		return false, false, nil
	}
	noteGoalCopyRead(sessionID, err)
	if err != nil {
		return false, true, err
	}
	marker := goalCopyMarkerPrefix + copyMarker
	s := goalTriggers()
	s.mu.Lock()
	boundary, known := s.diffBoundaryHash[sessionID]
	s.diffBoundaryHash[sessionID] = marker
	s.mu.Unlock()
	return known && boundary != marker, true, nil
}

// copyDiffSecretCheck is the mandatory secret check of a copy diff, built
// from the verifier's evidence scanner. nil when that scanner cannot be
// built: the copy diff then refuses instead of running unguarded.
func (al *AgentLoop) copyDiffSecretCheck() gitevidence.SecretCheck {
	scanner := al.verifierEvidenceScanner()
	if scanner == nil {
		return nil
	}
	return func(path string, data []byte) (bool, string) {
		if findings := scanner.ScanBytes(path, data); len(findings) > 0 {
			return true, findings[0].Detail
		}
		return false, ""
	}
}
