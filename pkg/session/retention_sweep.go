package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// goalRetentionSweepFn is a package-level, swappable hook (GOAL-FR-043,
// C-26, wave S3) that RetentionSweep invokes as a SEPARATE pass, strictly
// AFTER its session locks have been released — never nested inside them. It receives the exact retentionDays RetentionSweep
// itself was called with ("same schedule, same retention-days argument",
// C-26's own words), so a goal record ages out under precisely the rule
// this method already applies to session transcripts.
//
// The zero value (nil) is a no-op: a build that never wires a goal store
// behaves exactly as it did before ADR-086. This package deliberately does
// NOT import pkg/goal (mirrors pkg/goal/doc.go's "this package does not
// itself import pkg/session" the other way round) — a direct
// *goal.Store-typed hook here would force pkg/session to import pkg/goal,
// and pkg/goal/retention.go's own hook contract (its sessionExists
// predicate) needs the opposite direction to stay dependency-free, which
// would be a real import cycle if both packages depended on each other.
// Keeping this hook's signature free of any pkg/goal type means the
// closure that DOES know about *goal.Store — built by whichever component
// constructs both a *session.UnifiedStore and a *goal.Store together, via
// SetGoalRetentionSweepFn — lives in that (necessarily higher-level)
// package instead, exactly the way this package's own
// retentionToolResultSweepFn/retentionTaskRunSweepFn hooks are wired in
// pkg/gateway/gateway.go today.
//
// A non-nil error from the hook is logged at Warn and does not fail
// RetentionSweep's own return value — the session-file sweep already
// completed successfully by the time the hook runs, and a goal-side sweep
// failure must not be reported as "the whole retention sweep failed" (this
// mirrors executeSweepTick's existing treatment of
// retentionToolResultSweepFn/retentionTaskRunSweepFn's own errors).
var goalRetentionSweepFn func(retentionDays int) (removed int, err error)

// SetGoalRetentionSweepFn installs (or, passed nil, uninstalls) the goal
// retention hook RetentionSweep calls after releasing its session-shard
// lock. Intended to be called once, at boot, before any concurrent sweep
// can run — mirroring this codebase's existing SetXxx hook-injection
// convention (e.g. pkg/agent's SetLiveWindowLookup, pkg/providers'
// SetDefaultCredentialStore) rather than adding a mutex no other hook of
// this shape in this codebase carries.
func SetGoalRetentionSweepFn(fn func(retentionDays int) (removed int, err error)) {
	goalRetentionSweepFn = fn
}

// RetentionSweep deletes .jsonl files inside session subdirectories whose
// mtime is older than retentionDays*24h. It returns the count of files deleted.
//
// When retentionDays <= 0 the method is a no-op and returns (0, nil) —
// goalRetentionSweepFn is not invoked either in that case, keeping the two
// stores' "retention disabled" behaviour identical (GOAL-FR-043).
// Per-file delete errors are logged at Warn and the sweep continues.
// An error is returned only if the base directory walk cannot start; on
// that path the goal hook is also skipped, since "same schedule" does not
// mean "run even when the session sweep itself never completed".
//
// After all aged .jsonl files are removed, session directories that contain
// zero remaining .jsonl files are removed entirely (sidecar metadata and
// lock files are ignored). An empty session folder is junk by definition —
// it would otherwise continue to appear in ListSessions with no transcript
// content. This semantic is independent of the folder's mtime, which kernel-
// level filesystems update to "now" the moment a child file is removed
// (making any post-deletion mtime check incorrect).
//
// Drain each chat before any of its files can expire. No other chat's shard
// is held while waiting, and the goal store is called after all locks release.
func (us *UnifiedStore) RetentionSweep(retentionDays int) (int, error) {
	if retentionDays <= 0 {
		return 0, nil
	}
	entries, err := os.ReadDir(us.baseDir)
	if err != nil {
		return 0, fmt.Errorf("session: retention_sweep: list sessions: %w", err)
	}
	cutoff := time.Now().Add(-time.Duration(retentionDays) * 24 * time.Hour)
	removed := 0
	var notices []expiryNotice
	var expiryErr error
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if entry.Name() == ".context" {
			count, contextErr := sweepAgedTranscripts(filepath.Join(us.baseDir, entry.Name()), cutoff, true)
			removed += count
			expiryErr = errors.Join(expiryErr, contextErr)
			continue
		}
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		count, note, sweepErr := us.expireArchiveSession(entry, retentionDays, cutoff)
		removed += count
		if note != "" {
			notices = append(notices, expiryNotice{sessionID: entry.Name(), note: note})
		}
		if sweepErr != nil {
			expiryErr = errors.Join(expiryErr, fmt.Errorf("session %s: %w", entry.Name(), sweepErr))
		}
	}

	// Reconcile even on a zero-removal pass, outside every session shard.
	expiryErr = errors.Join(expiryErr, us.reconcileExistingChatHistory(context.Background()))
	expiryErr = errors.Join(expiryErr, us.recordExpiryNotices(notices))
	if goalRetentionSweepFn != nil {
		goalRemoved, goalErr := goalRetentionSweepFn(retentionDays)
		if goalErr != nil {
			slog.Warn("session: retention_sweep: goal sweep failed", "error", goalErr)
		} else if goalRemoved > 0 {
			slog.Info("session: retention_sweep: goal records removed", "removed", goalRemoved, "retention_days", retentionDays)
		}
	}
	return removed, expiryErr
}

func (us *UnifiedStore) expireArchiveSession(entry os.DirEntry, retentionDays int, cutoff time.Time) (int, string, error) {
	id := entry.Name()
	dir := filepath.Join(us.baseDir, id)
	observed, err := entry.Info()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, "", nil
		}
		return 0, "", err
	}
	lock, err := us.lockDrainedChat(id)
	if errors.Is(err, os.ErrNotExist) {
		// A directory without identity cannot admit a chat write, but its
		// aged files still belong to retention. Recheck under its shard.
		lock = us.lockSession(id)
		if _, metaErr := us.readMetaLocked(id); !errors.Is(metaErr, os.ErrNotExist) {
			lock.Unlock()
			return 0, "", metaErr
		}
	} else if err != nil {
		return 0, "", err
	}
	defer lock.Unlock()
	current, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) || (err == nil && !os.SameFile(observed, current)) {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", err
	}

	notice, expiryErr := us.backend.expireSession(id, retentionDays)
	// A main chat keeps its active transcript and identity, but not aged
	// rolled content. Do not touch a directory whose identity cannot be read.
	if expiryErr != nil || us.retentionProtected(id) {
		return notice.RemovedPartitions, notice.Note, expiryErr
	}
	aged, sweepErr := sweepAgedTranscripts(dir, cutoff, false)
	if aged > 0 {
		us.DropKeptWindow(id)
	}
	removed := notice.RemovedPartitions + aged
	if removed > 0 && sweepErr == nil {
		sweepErr = us.removeEmptyRetentionChat(id, dir)
	}
	return removed, notice.Note, sweepErr
}

func sweepAgedTranscripts(dir string, cutoff time.Time, legacyContext bool) (int, error) {
	removed := 0
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			if path == dir {
				return err
			}
			slog.Warn("session: retention_sweep: walk error", "path", path, "error", err)
			return nil
		}
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") ||
			(!legacyContext && transcriptDayPattern.MatchString(entry.Name())) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			slog.Warn("session: retention_sweep: stat failed", "file", path, "error", err)
			return nil
		}
		if !info.ModTime().Before(cutoff) {
			return nil
		}
		if err := os.Remove(path); err != nil {
			slog.Warn("session: retention_sweep: delete failed", "file", path, "error", err)
			return nil
		}
		removed++
		if legacyContext {
			metaPath := strings.TrimSuffix(path, ".jsonl") + ".meta.json"
			if err := os.Remove(metaPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				slog.Warn("session: retention_sweep: delete context meta failed", "file", metaPath, "error", err)
			}
		}
		return nil
	})
	return removed, err
}

// The caller still holds the identity shard. Never evict the live identity
// or cascade to uploads unless the chat directory itself was removed.
func (us *UnifiedStore) removeEmptyRetentionChat(id, dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".jsonl") {
			return nil
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	us.cacheMu.Lock()
	delete(us.metaCache, id)
	delete(us.dirtyStats, id)
	us.cacheMu.Unlock()
	us.u4IndexEvict(id)
	return os.RemoveAll(filepath.Join(us.uploadsRoot(), id))
}

// retentionProtected reports whether retention must leave the active partition
// and identity alone. The caller holds this session's shard.
func (us *UnifiedStore) retentionProtected(sessionID string) bool {
	meta, err := us.readMetaLocked(sessionID)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false
		}
		slog.Warn("session: retention_sweep: cannot read session identity; leaving it untouched",
			"session_id", sessionID, "error", err)
		return true
	}
	return meta.Type == SessionTypeMain
}

// expiryNotice is one session's FR-007 agent expiry notice, waiting to be
// written to its transcript.
type expiryNotice struct{ sessionID, note string }

// recordExpiryNotices appends each notice to its session's chat transcript as a
// system entry (SystemSubtypeExpiryNotice). A session that no longer exists
// (its emptied directory was removed by the same sweep) has nothing to tell.
func (us *UnifiedStore) recordExpiryNotices(notices []expiryNotice) error {
	var errs error
	for _, n := range notices {
		meta, err := us.GetMeta(n.sessionID)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				errs = errors.Join(errs, fmt.Errorf("session %s: expiry notice: %w", n.sessionID, err))
			}
			continue
		}
		now := time.Now().UTC()
		if _, err := us.AppendTranscriptAddressed(n.sessionID, TranscriptEntry{
			ID:             fmt.Sprintf("expiry-%d", now.UnixNano()),
			Type:           EntryTypeSystem,
			Role:           "system",
			Content:        n.note,
			SystemSubtype:  SystemSubtypeExpiryNotice,
			AgentID:        meta.AgentID,
			Timestamp:      now,
			ViewMembership: ViewMembershipChat,
		}); err != nil {
			errs = errors.Join(errs, fmt.Errorf("session %s: expiry notice: %w", n.sessionID, err))
		}
	}
	return errs
}
