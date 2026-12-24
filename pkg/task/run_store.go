// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package task

// Per-task run history (ADR-050, docs/internal/specs/task-run-history-spec.md).
// Runs are a purely additive record layer — Task.status/result/session_id
// keep their exact current behavior and writers (RD2); this file adds the
// append-only, day-partitioned TaskRun store the calendar occurrence overlay
// and task-detail run-history list read from.

import (
	"bytes"
	crand "crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// RunKind classifies how a TaskRun started (spec §2.1).
type RunKind string

const (
	// RunKindScheduled marks a run opened by an automatic trigger fire
	// (once/recurring dispatch).
	RunKindScheduled RunKind = "scheduled"
	// RunKindManual marks a run opened by a user-initiated Run-now — either a
	// specific recurring occurrence, or a fresh attempt on a normal task.
	RunKindManual RunKind = "manual"
)

// IsValidRunKind reports whether k is a known RunKind.
func IsValidRunKind(k RunKind) bool {
	return k == RunKindScheduled || k == RunKindManual
}

// StatusSkipped marks a TaskRun (never a Task) whose scheduled fire was
// skipped entirely by the overlap guard (pkg/agent/task_trigger.go's
// RunScheduled, on task.ErrAlreadyRunning) because the task's previous run
// was still in_progress at the next occurrence's fire time — no
// session/agent ever started for this occurrence. This is deliberately a
// TaskRun-only concept: it must NEVER be added to Task.Status's seven-state
// lifecycle (task.go) or to IsTerminal — see RecordSkippedOccurrence.
const StatusSkipped Status = "skipped"

// StatusMissed records a scheduled fire that came due while the process was
// down and could therefore never run (founder decision 2026-10-29, Q1 A: a
// missed Calendar run stays skipped, never replayed — this record exists so
// the Calendar can show the miss). Written in one shot by
// RecordMissedOccurrence at boot, exactly like StatusSkipped is written by
// RecordSkippedOccurrence: no session ever started, nothing is replayed, and
// OpenRun/CloseRun never produce it.
const StatusMissed Status = "missed"

// IsValidRunStatus reports whether s is one of the five statuses a TaskRun
// may carry (in_progress, done, failed, skipped, missed) — a narrower subset
// of the Task Status vocabulary (StatusSkipped/StatusMissed are not even
// members of that vocabulary — they exist only here). ADR-050 RD10
// deliberately excludes `canceled`/`queued` from v1: no cancel producer
// exists anywhere in the codebase today. Consumed by CloseRun as a
// belt-and-suspenders guard alongside IsTerminal (H4): IsTerminal is the
// broader Task-status terminal set (done/failed today), while
// IsValidRunStatus is the TaskRun-specific vocabulary — should Task ever
// grow a new terminal status IsTerminal would accept but v1 TaskRun does not
// (e.g. a future `canceled`), CloseRun must still reject it here rather than
// silently widening what a run can close to. skipped and missed are accepted
// here (a run CAN carry either) but are never produced by CloseRun/OpenRun —
// RecordSkippedOccurrence (overlap guard) and RecordMissedOccurrence (boot
// sweep) write each, as fully-closed records in one shot.
func IsValidRunStatus(s Status) bool {
	return s == StatusInProgress || s == StatusDone || s == StatusFailed ||
		s == StatusSkipped || s == StatusMissed
}

// maxRunResultChars is the TaskRun.result contract cap (TaskRun.yaml,
// task-run-history-spec.md §2.1). CloseRun truncates rather than rejects a
// result over this cap (H9) — with no stuck-run reaper, a rejected close
// would strand the run in_progress forever with no path to a terminal state.
const maxRunResultChars = 50000

// runResultTruncationMarker is appended to a truncated CloseRun result so
// readers (run-history list, calendar slide-over) can tell the stored result
// is not the full original output.
const runResultTruncationMarker = "\n\n[... result truncated: exceeded the 50000-character run-history cap ...]"

// truncateRunResult trims result to fit within maxRunResultChars (including
// runResultTruncationMarker), cutting on a valid UTF-8 boundary so a
// multi-byte rune straddling the cut point is dropped whole rather than
// corrupted into invalid UTF-8.
func truncateRunResult(result string) string {
	if len(result) <= maxRunResultChars {
		return result
	}
	limit := maxRunResultChars - len(runResultTruncationMarker)
	if limit < 0 {
		limit = 0
	}
	if limit > len(result) {
		limit = len(result)
	}
	truncated := result[:limit]
	for len(truncated) > 0 && !utf8.ValidString(truncated) {
		truncated = truncated[:len(truncated)-1]
	}
	return truncated + runResultTruncationMarker
}

// ErrRunNotFound is returned by CloseRun when runID does not match any
// currently-known run for the task (folded across its day files).
var ErrRunNotFound = errors.New("task: run not found")

// ErrRunAlreadyClosed is returned by CloseRun when the run's current folded
// state already carries a terminal status — a duplicate completion signal
// for the same run_id.
var ErrRunAlreadyClosed = errors.New("task: run already closed")

// errNoOpenRun is findOpenRunLocked's internal "no match" sentinel: either
// the task has no runs dir yet, or none of its day files have a currently-
// open run matching the requested occurrence. It never escapes this file —
// OpenRun (the sole caller) translates it into existing == nil.
var errNoOpenRun = errors.New("task: no open run found")

// TaskRun is one execution record for a task (ADR-050, additive run-history
// layer). Event-sourced: OpenRun appends an "open" record (Status:
// StatusInProgress, EndedAt: nil) to the task's runs/<day>.jsonl file;
// CloseRun appends a "close" record carrying the SAME RunID with a terminal
// Status + Result + EndedAt. Both records carry the FULL set of fields — the
// close record is a complete copy of the open record's identity fields
// (TaskID/OccurrenceMs/Kind/StartedAt/SessionID) plus the terminal outcome —
// so folding is a simple "last record for this RunID wins", no field-level
// merge logic, and a run's identity survives even if its original
// open-record day file is later pruned (RD9).
//
// Task.status/result/session_id keep their existing behavior completely
// unchanged (RD2) — TaskRun is purely additive, read by the calendar
// occurrence overlay and the task-detail run-history list.
//
// not-wire-format: internal disk/domain struct; mapped to gen.TaskRun at the
// REST layer.
type TaskRun struct { //nolint:revive // exported name matches package purpose
	RunID  string `json:"run_id"`
	TaskID string `json:"task_id"`
	// OccurrenceMs is the scheduled RRULE instant this run realizes — the
	// calendar join key. nil for an ad-hoc/once/manual run.
	OccurrenceMs *int64 `json:"occurrence_ms"`
	Status       Status `json:"status"`
	// Result is the terminal-run output; empty (and omitted on disk) until
	// the run closes — mirrors Task.Result's own "absent while running"
	// convention.
	Result    string  `json:"result,omitempty"`
	SessionID string  `json:"session_id"`
	Kind      RunKind `json:"kind"`
	// StartedAt is the open time, RFC 3339 UTC.
	StartedAt string `json:"started_at"`
	// EndedAt is the close time, RFC 3339 UTC; nil while in_progress.
	EndedAt *string `json:"ended_at"`
	// RecipientSessionIDs are the sessions captured when the run actually
	// started (FR-019): the starting agent's main and the assignee's main,
	// deduplicated, never the creator. Fixed by the FIRST open of the run and
	// carried unchanged by its close record; empty/absent when there is none.
	RecipientSessionIDs []string `json:"recipient_session_ids,omitempty"`
}

// IsOpen reports whether r has not yet been closed (EndedAt is nil).
func (r *TaskRun) IsOpen() bool { return r.EndedAt == nil }

// sameOccurrence reports whether a and b denote the same occurrence key: both
// nil (an ad-hoc/manual run's key), or both non-nil with equal values.
func sameOccurrence(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// runsDir returns the directory holding taskID's day-partitioned run files:
// <tasksDir>/<taskID>/runs/. This is distinct from the flat
// <tasksDir>/<taskID>.json task file — a directory and a same-stem file never
// collide on disk.
func (s *Store) runsDir(taskID string) string {
	return filepath.Join(s.dir, taskID, "runs")
}

// runsDayFilePath returns the day file path for taskID's runs directory on
// the UTC calendar day of at.
func (s *Store) runsDayFilePath(taskID string, at time.Time) string {
	return filepath.Join(s.runsDir(taskID), at.UTC().Format("2006-01-02")+".jsonl")
}

// runIDEntropy is the monotonic ULID entropy source for newRunID. ListRuns
// breaks a StartedAt tie (RFC 3339 has second resolution) on RunID, so run IDs
// must sort in mint order even when two are minted in the same millisecond: a
// fresh random suffix per call only orders IDs across milliseconds. The
// monotonic reader increments the suffix inside one millisecond; the mutex
// is held for a single small read, so concurrent run creation does not queue
// behind anything slow.
var (
	runIDMu      sync.Mutex
	runIDEntropy = ulid.Monotonic(crand.Reader, 0)
)

// newRunID mints a ULID-based run identifier (lexically sortable, time-ordered,
// and strictly increasing in mint order within this process).
func newRunID() (string, error) {
	runIDMu.Lock()
	defer runIDMu.Unlock()
	id, err := ulid.New(ulid.Timestamp(time.Now()), runIDEntropy)
	if err != nil {
		return "", fmt.Errorf("task: generate run id: %w", err)
	}
	return id.String(), nil
}

// foldRunsLocked reads every day file under taskID's runs directory and folds
// records by RunID, last record wins. Callers that need the task's FULL run
// history for correctness (ListRuns, CloseRun — a run's open record can live
// in an arbitrarily old day file, e.g. the one floor-of-one guarantees
// survival of) must use this, not foldRunsLockedFrom's filtered variant.
//
// Caller must hold the per-task lock (s.lock.Get(taskID)).
func (s *Store) foldRunsLocked(taskID string) (map[string]TaskRun, error) {
	return s.foldRunsLockedFrom(taskID, "")
}

// foldRunsLockedFrom reads day files under taskID's runs directory whose
// filename (YYYY-MM-DD.jsonl) is >= minDay (lexical string compare ==
// chronological compare for this fixed-width ISO date format), folding
// records by RunID, last record wins. minDay == "" means no lower bound —
// every day file is read (equivalent to foldRunsLocked).
//
// os.ReadDir returns entries sorted by filename ascending, so this is also
// chronological order; within a file, lines are read top-to-bottom in append
// order. A single forward pass where each record overwrites any prior
// same-RunID entry therefore yields "last (most recent) record wins" with no
// timestamp comparison needed.
//
// A missing runs directory (a task with zero runs) is not an error — it
// folds to an empty map. Unreadable files and malformed lines are logged at
// Warn and skipped (mirrors Store.ListWithUnreadable / session.readPartition).
//
// L1 perf fix (spec §3.5): RunsInRange uses a non-empty minDay to skip
// parsing day files that provably cannot contain a match — see RunsInRange's
// own doc comment for the "StartedAt's calendar day is never before the
// realized occurrence's calendar day" argument this depends on, and the
// accepted edge case it does not cover.
//
// Caller must hold the per-task lock (s.lock.Get(taskID)).
func (s *Store) foldRunsLockedFrom(taskID, minDay string) (map[string]TaskRun, error) {
	dir := s.runsDir(taskID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]TaskRun{}, nil
		}
		return nil, fmt.Errorf("task: list runs dir %q: %w", dir, err)
	}

	var minName string
	if minDay != "" {
		minName = minDay + ".jsonl"
	}

	folded := make(map[string]TaskRun)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		if minName != "" && e.Name() < minName {
			continue
		}
		path := filepath.Join(dir, e.Name())
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			slog.Warn("task: skip unreadable run day file", "task_id", taskID, "file", path, "error", readErr)
			continue
		}
		for _, line := range bytes.Split(data, []byte{'\n'}) {
			line = bytes.TrimSpace(line)
			if len(line) == 0 {
				continue
			}
			var rec TaskRun
			if unmarshalErr := json.Unmarshal(line, &rec); unmarshalErr != nil {
				slog.Warn("task: skip malformed run record", "task_id", taskID, "file", path, "error", unmarshalErr)
				continue
			}
			folded[rec.RunID] = rec
		}
	}
	return folded, nil
}

// findOpenRunLocked scans taskID's day files NEWEST-FIRST looking for a
// currently-open (EndedAt == nil) run matching occurrenceMs, returning as
// soon as one is found (L1 perf fix, spec §3.5). OpenRun's idempotency guard
// (RD7) exists to catch a near-simultaneous DUPLICATE dispatch for a run
// that was just opened — exactly the case this finds without reading the
// task's entire history, since the match sits in the newest (typically
// today's) file.
//
// When no match is found, every day file must still be read to conclusively
// answer "no open run exists for this key" — a run may, per the operator's
// 2026-07-20 no-reaper decision, legitimately stay in_progress for days, so
// an older file can never be assumed irrelevant just because it is old. This
// path is therefore no worse than the previous full-fold-then-scan
// implementation; only the found/duplicate-dispatch path gets faster.
//
// Newest-first correctness argument: a CloseRun record's day file is never
// older than its OpenRun record's day file (a run cannot be closed before it
// is opened), so walking files newest-to-oldest and keeping only the FIRST
// (i.e. newest) record seen per run_id yields each run's true latest state —
// equivalent to foldRunsLocked's ascending "last record wins", walked in the
// opposite direction so a fresh match can be found without visiting any
// older file at all. Within a single file, lines are folded exactly like
// foldRunsLockedFrom (last line in the file wins) before being merged into
// the cross-file "first (newest) file wins" resolution.
//
// Caller must hold the per-task lock (s.lock.Get(taskID)).
func (s *Store) findOpenRunLocked(taskID string, occurrenceMs *int64) (*TaskRun, error) {
	dir := s.runsDir(taskID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errNoOpenRun
		}
		return nil, fmt.Errorf("task: list runs dir %q: %w", dir, err)
	}
	var dayFiles []os.DirEntry
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
			dayFiles = append(dayFiles, e)
		}
	}

	resolved := make(map[string]bool) // run_id -> final state already known from a newer file
	for i := len(dayFiles) - 1; i >= 0; i-- {
		name := dayFiles[i].Name()
		path := filepath.Join(dir, name)
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			slog.Warn("task: skip unreadable run day file", "task_id", taskID, "file", path, "error", readErr)
			continue
		}
		perFile := make(map[string]TaskRun)
		for _, line := range bytes.Split(data, []byte{'\n'}) {
			line = bytes.TrimSpace(line)
			if len(line) == 0 {
				continue
			}
			var rec TaskRun
			if unmarshalErr := json.Unmarshal(line, &rec); unmarshalErr != nil {
				slog.Warn("task: skip malformed run record", "task_id", taskID, "file", path, "error", unmarshalErr)
				continue
			}
			perFile[rec.RunID] = rec // last line in THIS file wins
		}
		for runID, rec := range perFile {
			if resolved[runID] {
				continue // a newer file already determined this run's final state
			}
			resolved[runID] = true
			if rec.IsOpen() && sameOccurrence(rec.OccurrenceMs, occurrenceMs) {
				recCopy := rec
				return &recCopy, nil
			}
		}
	}
	return nil, errNoOpenRun
}

// appendRunRecord appends rec as one JSONL line to taskID's run day file for
// the UTC calendar day of at, under an OS-level advisory flock guarding a
// read-modify-write cycle: read the existing day file (if any), append rec's
// line, and rewrite it atomically via fileutil.WriteFileAtomic. Day files are
// bounded in size — one calendar day's worth of runs for one task (spec
// §2.2) — so a whole-file read-modify-write per record is acceptable here,
// unlike an unbounded append-only log; this also gives the read-modify-write
// cycle the same crash-safety (temp file + rename) every other task-store
// write already has, plus cross-process mutual exclusion via WithFlock
// (defense-in-depth alongside the caller's in-process StripedLock).
func (s *Store) appendRunRecord(taskID string, rec TaskRun, at time.Time) error {
	path := s.runsDayFilePath(taskID, at)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("task: create runs dir: %w", err)
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("task: marshal run record %q: %w", rec.RunID, err)
	}
	// Lock the day file's sidecar, never the day file this write renames over
	// (see fileutil.SidecarLockPath). Every runs-dir lister selects *.jsonl, so
	// the sidecar is never read as a day file.
	return fileutil.WithFlock(fileutil.SidecarLockPath(path), func() error {
		existing, readErr := os.ReadFile(path)
		if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
			return fmt.Errorf("task: read run day file %q: %w", path, readErr)
		}
		var buf bytes.Buffer
		if len(existing) > 0 {
			buf.Write(existing)
			if existing[len(existing)-1] != '\n' {
				buf.WriteByte('\n')
			}
		}
		buf.Write(line)
		buf.WriteByte('\n')
		return writeFileAtomicFn(path, buf.Bytes(), 0o600)
	})
}

// OpenRun atomically creates-or-returns the currently-open (EndedAt == nil)
// run for (taskID, occurrenceMs), under the same per-task StripedLock domain
// (s.lock, i.e. TaskFileLock) every other task read-modify-write uses — the
// same lock domain ClaimForRun/SpawnReset already gate exactly-once dispatch
// under. This is the missing per-occurrence idempotency guard (RD7): a
// second caller racing for the same (taskID, occurrenceMs) key — e.g. a
// scheduler fire and a concurrent Run-now for the same occurrence — finds
// the first caller's still-open run and returns it with created=false rather
// than opening a duplicate.
//
// occurrenceMs == nil keys an ad-hoc/once/manual run — idempotency there is
// "does any run with a nil occurrence_ms already have EndedAt == nil", which
// naturally excludes any PRIOR run that has already been closed: a failed
// once-task re-run via Run-now always opens a genuinely new run, and the
// prior failed run is preserved (RD7's "normal / once task re-run"
// behavior).
//
// sessionID is expected to always be non-empty (TaskRun.yaml's contract
// doc), but is not rejected when empty — the executor's session-creation
// degrade path (pkg/agent/task_executor.go's openRun) intentionally still
// records a run with a best-effort blank session_id rather than losing run
// history entirely; a distinct Warn log makes that anomaly visible instead
// of silently persisting.
//
// recipients are the run's captured recipient sessions (FR-019). The FIRST open
// fixes them; a later idempotent re-open returns the stored run unchanged, so a
// recipient reassigned or removed after the run started cannot alter them.
func (s *Store) OpenRun(taskID string, occurrenceMs *int64, kind RunKind, sessionID string, recipients []string) (*TaskRun, bool, error) {
	if err := validateID(taskID); err != nil {
		return nil, false, err
	}
	if !IsValidRunKind(kind) {
		return nil, false, fmt.Errorf("task: invalid run kind %q", kind)
	}
	if sessionID == "" {
		occLog := "nil"
		if occurrenceMs != nil {
			occLog = fmt.Sprintf("%d", *occurrenceMs)
		}
		slog.Warn(
			"task: OpenRun called with empty session_id — TaskRun.session_id is documented as always non-empty; recording the run anyway rather than losing run history",
			"task_id",
			taskID,
			"occurrence_ms",
			occLog,
			"kind",
			string(kind),
		)
	}

	mu := s.lock.Get(taskID)
	mu.Lock()
	defer mu.Unlock()

	existing, err := s.findOpenRunLocked(taskID, occurrenceMs)
	if err != nil && !errors.Is(err, errNoOpenRun) {
		return nil, false, err
	}
	if existing != nil {
		return existing, false, nil
	}

	runID, err := newRunID()
	if err != nil {
		return nil, false, err
	}
	var occCopy *int64
	if occurrenceMs != nil {
		v := *occurrenceMs
		occCopy = &v
	}
	now := time.Now().UTC()
	run := TaskRun{
		RunID:        runID,
		TaskID:       taskID,
		OccurrenceMs: occCopy,
		Status:       StatusInProgress,
		SessionID:    sessionID,
		Kind:         kind,
		StartedAt:    now.Format(time.RFC3339),
		EndedAt:      nil,
	}
	if len(recipients) > 0 {
		run.RecipientSessionIDs = append([]string(nil), recipients...)
	}
	if err := s.appendRunRecord(taskID, run, now); err != nil {
		return nil, false, err
	}
	return &run, true, nil
}

// OpenRunForSession returns the currently-open run of taskID bound to
// sessionID, so a run-loop entry can pick up the run its dispatcher already
// opened (with its captured recipients) instead of opening a second one. It
// returns an error when there is none.
func (s *Store) OpenRunForSession(taskID, sessionID string) (*TaskRun, error) {
	if err := validateID(taskID); err != nil {
		return nil, err
	}
	if sessionID == "" {
		return nil, fmt.Errorf("task: session id must not be empty")
	}
	mu := s.lock.Get(taskID)
	mu.Lock()
	defer mu.Unlock()
	folded, err := s.foldRunsLocked(taskID)
	if err != nil {
		return nil, err
	}
	var found *TaskRun
	for _, r := range folded {
		if r.SessionID != sessionID || !r.IsOpen() {
			continue
		}
		if found == nil || r.StartedAt > found.StartedAt {
			found = &r
		}
	}
	if found == nil {
		return nil, fmt.Errorf("%w: no open run of task %q is bound to session %q", ErrRunNotFound, taskID, sessionID)
	}
	return found, nil
}

// RebindOpenRun moves the open run of taskID bound to fromSession onto
// toSession and returns the run as rebound (#1261, FR-022: the automatic
// retry of a run continues that same run in the retry's session, so the
// attendance router, the redirect stop and the screens find the run by the
// session that is running now). Only SessionID changes: run id, start time,
// kind, occurrence and recipients are carried forward, and the record is a
// full copy, as CloseRun writes it.
//
// It runs under the per-task lock. A run bound to fromSession that is
// already closed is refused with ErrRunAlreadyClosed; no run bound to
// fromSession at all is ErrRunNotFound.
func (s *Store) RebindOpenRun(taskID, fromSession, toSession string) (*TaskRun, error) {
	if err := validateID(taskID); err != nil {
		return nil, err
	}
	if fromSession == "" || toSession == "" {
		return nil, fmt.Errorf("task: rebind run of task %q: session ids must not be empty", taskID)
	}
	mu := s.lock.Get(taskID)
	mu.Lock()
	defer mu.Unlock()
	folded, err := s.foldRunsLocked(taskID)
	if err != nil {
		return nil, err
	}
	var open *TaskRun
	closed := false
	for _, r := range folded {
		if r.SessionID != fromSession {
			continue
		}
		if !r.IsOpen() {
			closed = true
			continue
		}
		if open == nil || r.StartedAt > open.StartedAt {
			open = &r
		}
	}
	if open == nil {
		if closed {
			return nil, fmt.Errorf("task: rebind run of task %q from session %q: %w", taskID, fromSession, ErrRunAlreadyClosed)
		}
		return nil, fmt.Errorf("task: rebind run of task %q from session %q: %w", taskID, fromSession, ErrRunNotFound)
	}
	rebound := *open
	rebound.SessionID = toSession
	if err := s.appendRunRecord(taskID, rebound, time.Now().UTC()); err != nil {
		return nil, err
	}
	return &rebound, nil
}

// CloseRun appends the terminal record for runID: the SAME RunID with status
// (must be StatusDone or StatusFailed — IsTerminal and IsValidRunStatus,
// H4), result, and EndedAt stamped to now. The close record is a full copy
// of the run's current folded state (TaskID/OccurrenceMs/Kind/StartedAt/
// SessionID all carried forward) so that later folding needs no field-level
// merge and the run's identity survives even if the original open record's
// day file is pruned later (RD9).
//
// A result over maxRunResultChars is TRUNCATED, not rejected (H9): with no
// stuck-run reaper (operator decision 2026-07-20), a rejected close would
// strand the run in_progress forever — a terminal close must always
// succeed. The full untruncated length is logged at Warn so the anomaly is
// visible.
//
// Returns ErrRunNotFound when runID has no known record for taskID, and
// ErrRunAlreadyClosed when the run's current folded state is already
// terminal (a duplicate completion signal for the same run).
func (s *Store) CloseRun(taskID, runID string, status Status, result string) error {
	if err := validateID(taskID); err != nil {
		return err
	}
	if runID == "" {
		return fmt.Errorf("task: run id must not be empty")
	}
	if !IsValidRunStatus(status) {
		return fmt.Errorf("task: CloseRun status %q is not a valid run status", status)
	}
	if !IsTerminal(status) {
		return fmt.Errorf("task: CloseRun status %q must be a terminal status (done or failed)", status)
	}
	if len(result) > maxRunResultChars {
		originalLen := len(result)
		result = truncateRunResult(result)
		slog.Warn("task: run result exceeded the retention cap, truncated so the run still closes",
			"task_id", taskID, "run_id", runID, "original_len", originalLen, "cap", maxRunResultChars)
	}

	mu := s.lock.Get(taskID)
	mu.Lock()
	defer mu.Unlock()

	folded, err := s.foldRunsLocked(taskID)
	if err != nil {
		return err
	}
	existing, ok := folded[runID]
	if !ok {
		return fmt.Errorf("task: close run %q: %w", runID, ErrRunNotFound)
	}
	if !existing.IsOpen() {
		return fmt.Errorf("task: close run %q: %w", runID, ErrRunAlreadyClosed)
	}

	now := time.Now().UTC()
	endedAt := now.Format(time.RFC3339)
	closeRec := existing
	closeRec.Status = status
	closeRec.Result = result
	closeRec.EndedAt = &endedAt
	return s.appendRunRecord(taskID, closeRec, now)
}

// occurrenceAlreadyHasRunLocked reports whether ANY run (open OR closed —
// i.e. any record at all, regardless of its current fold state) already
// exists for taskID with the exact same non-nil OccurrenceMs. It folds every
// day file under taskID's runs directory (foldRunsLocked, not a single
// day's file) because a manually Run-now'd future occurrence (RD8) opens its
// record on the calendar day it was DISPATCHED, which can be an arbitrary
// number of days before the occurrence's own natural scheduled-fire day —
// appendRunRecord/runsDayFilePath partitions by write time, not by
// OccurrenceMs — so only a full fold can conclusively answer "does this
// occurrence already have a run" (mirrors findOpenRunLocked's own doc
// comment on why a stale-looking file can never be assumed irrelevant).
//
// occurrenceMs == nil always reports false: a nil key denotes an ad-hoc/
// manual/non-rrule-trigger run (TaskRun.OccurrenceMs's own contract), so
// every such run shares the same nil key and "already has a run" would be
// true unconditionally and meaninglessly — this guard exists specifically
// for RD8's real, non-nil occurrence identity collision, not the ad-hoc case.
//
// Caller must hold the per-task lock (s.lock.Get(taskID)).
func (s *Store) occurrenceAlreadyHasRunLocked(taskID string, occurrenceMs *int64) (bool, error) {
	if occurrenceMs == nil {
		return false, nil
	}
	folded, err := s.foldRunsLocked(taskID)
	if err != nil {
		return false, err
	}
	for _, r := range folded {
		if r.OccurrenceMs != nil && *r.OccurrenceMs == *occurrenceMs {
			return true, nil
		}
	}
	return false, nil
}

// RecordSkippedOccurrence records a run-history entry for an occurrence whose
// scheduled fire never ran at all: the overlap guard (pkg/agent/
// task_trigger.go's RunScheduled, on task.ErrAlreadyRunning) found the
// task's previous run still in_progress and skipped the fire before any
// session/agent started. Unlike a normal run, there is no open→close pair
// here to thread through OpenRun/CloseRun (CloseRun requires an existing
// open record for runID, and a skip never opens one) — this writes a single,
// ALREADY-CLOSED TaskRun record in one shot: StartedAt == EndedAt == now,
// SessionID == "" (no session ever ran), Status == StatusSkipped, Kind ==
// RunKindScheduled (this occurrence WAS the scheduled fire; it just never
// got to run).
//
// occurrenceMs is the calendar join key — nil for a skip on a non-rrule
// trigger (once), mirroring TaskRun.OccurrenceMs's own "nil for an
// ad-hoc/once/manual run" contract; the caller (RunScheduled) only ever has
// a non-nil occurrenceMs on the RRULE branch.
//
// Suppression guard (confirmed concurrency-review finding, 2026-07-20): RD8
// allows a user to Run-now a FUTURE occurrence ahead of its natural
// schedule. If that manual run is still in_progress when the SAME
// occurrence's natural scheduled fire arrives, the overlap guard fires here
// too — but the occurrence genuinely WAS handled (via Run-now), just not via
// its own scheduled fire, so recording a SECOND "skipped" record for the
// same OccurrenceMs would be actively wrong, not just redundant: both the
// server (task_occurrences.go's runIsNewer) and the client
// (eventMapping.ts's isRunNewer) resolve multiple runs per occurrence by
// latest StartedAt wins, and a skip recorded at the natural fire time is BY
// CONSTRUCTION always later than the early manual run's StartedAt — so the
// skip would permanently out-rank the real (possibly successful) manual run
// once it closes. Before writing anything, this checks whether a run for the
// EXACT same OccurrenceMs already exists (open or closed) and no-ops if so —
// returning recorded=false, not an error, since "correctly declining to
// record a misleading duplicate" is success, not failure.
//
// Returns the TaskRun that was written when recorded is true; run is nil when
// the skip was suppressed.
//
// Uses the same per-task StripedLock domain and appendRunRecord write path
// as OpenRun/CloseRun (s.lock, one appendRunRecord call), so this skip record
// is crash-safe and cross-process-safe exactly like every other run write —
// and the suppression check above runs inside the SAME locked section as the
// write, so the check-then-write is atomic with respect to any concurrent
// OpenRun/CloseRun/RecordSkippedOccurrence call for this task.
func (s *Store) RecordSkippedOccurrence(taskID string, occurrenceMs *int64) (run *TaskRun, recorded bool, err error) {
	if idErr := validateID(taskID); idErr != nil {
		return nil, false, idErr
	}

	mu := s.lock.Get(taskID)
	mu.Lock()
	defer mu.Unlock()

	alreadyRecorded, err := s.occurrenceAlreadyHasRunLocked(taskID, occurrenceMs)
	if err != nil {
		return nil, false, err
	}
	if alreadyRecorded {
		slog.Info("task: suppressing skipped-occurrence record — a run already exists for this exact occurrence "+
			"(e.g. manually Run-now'd ahead of its natural schedule, RD8); recording a skip here would mislabel a "+
			"real run",
			"task_id", taskID, "occurrence_ms", *occurrenceMs)
		return nil, false, nil
	}

	runID, err := newRunID()
	if err != nil {
		return nil, false, err
	}
	var occCopy *int64
	if occurrenceMs != nil {
		v := *occurrenceMs
		occCopy = &v
	}
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)
	newRun := TaskRun{
		RunID:        runID,
		TaskID:       taskID,
		OccurrenceMs: occCopy,
		Status:       StatusSkipped,
		SessionID:    "",
		Kind:         RunKindScheduled,
		StartedAt:    ts,
		EndedAt:      &ts,
	}
	if err := s.appendRunRecord(taskID, newRun, now); err != nil {
		return nil, false, err
	}
	return &newRun, true, nil
}

// RecordMissedOccurrence records a run-history entry for a scheduled fire
// that came due while the process was DOWN and could therefore never run
// (founder decision 2026-10-29, Q1 A: a missed Calendar run stays skipped,
// never replayed — the record exists so the Calendar can show the miss).
// Written by the task-trigger scheduler's boot sweep (pkg/agent
// task_trigger.go, markMissedFires) BEFORE the engine recompute nils the
// past-due pending instant; the run itself is never replayed.
//
// The record shape mirrors RecordSkippedOccurrence: a single ALREADY-CLOSED
// TaskRun in one shot — StartedAt == EndedAt == now (now is when the miss
// was OBSERVED, i.e. the boot after the downtime), SessionID == "" (no
// session ever ran), Status == StatusMissed, Kind == RunKindScheduled.
//
// occurrenceMs is the calendar join key and decides the suppression rule:
//
//   - non-nil (a recurring/rrule occurrence): suppressed when ANY run —
//     open or closed — already exists for that exact instant
//     (occurrenceAlreadyHasRunLocked). That both dedupes re-boots (the
//     recorded miss must stay exactly one record per missed instant) and
//     never out-ranks a real run for the same occurrence: the runs resolver
//     (latest-StartedAt-wins per occurrence, ADR-050 RD7) would otherwise
//     let this boot-time record shadow a run that actually happened.
//   - nil (a once trigger, whose runs carry no occurrence key per the
//     TaskRun contract): suppressed when the task already has ANY missed
//     record — a once job persists at most one pending at-time, so the
//     never-due job would otherwise be re-detected (and re-recorded) on
//     every later boot. Consequence, accepted for simplicity: a once
//     trigger edited to a new at-time while a previous miss is already on
//     record shares the one record. Returns recorded=false, not an error,
//     when suppressed — "correctly declining to duplicate" is success.
//
// Uses the same per-task StripedLock domain and appendRunRecord write path
// as every other run write, so the record is crash-safe and
// cross-process-safe, and the suppression check runs inside the SAME locked
// section as the write.
func (s *Store) RecordMissedOccurrence(taskID string, occurrenceMs *int64) (run *TaskRun, recorded bool, err error) {
	if idErr := validateID(taskID); idErr != nil {
		return nil, false, idErr
	}

	mu := s.lock.Get(taskID)
	mu.Lock()
	defer mu.Unlock()

	if occurrenceMs != nil {
		alreadyRecorded, supErr := s.occurrenceAlreadyHasRunLocked(taskID, occurrenceMs)
		if supErr != nil {
			return nil, false, supErr
		}
		if alreadyRecorded {
			return nil, false, nil
		}
	} else {
		folded, foldErr := s.foldRunsLocked(taskID)
		if foldErr != nil {
			return nil, false, foldErr
		}
		for _, r := range folded {
			if r.Status == StatusMissed {
				return nil, false, nil
			}
		}
	}

	runID, err := newRunID()
	if err != nil {
		return nil, false, err
	}
	var occCopy *int64
	if occurrenceMs != nil {
		v := *occurrenceMs
		occCopy = &v
	}
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)
	newRun := TaskRun{
		RunID:        runID,
		TaskID:       taskID,
		OccurrenceMs: occCopy,
		Status:       StatusMissed,
		SessionID:    "",
		Kind:         RunKindScheduled,
		StartedAt:    ts,
		EndedAt:      &ts,
	}
	if err := s.appendRunRecord(taskID, newRun, now); err != nil {
		return nil, false, err
	}
	return &newRun, true, nil
}

// parseRunTime parses an RFC 3339 timestamp, falling back to the zero time on
// a parse error (mirrors Task.CreatedTime's tolerant-parse convention).
func parseRunTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// ListRuns folds every run recorded for taskID (across all its day files —
// PruneRuns, not ListRuns, is what enforces the retention window on disk)
// and returns them newest-first by StartedAt. Malformed/unparseable
// StartedAt values sort last (treated as the zero time).
func (s *Store) ListRuns(taskID string) ([]TaskRun, error) {
	if err := validateID(taskID); err != nil {
		return nil, err
	}
	mu := s.lock.Get(taskID)
	mu.Lock()
	defer mu.Unlock()

	folded, err := s.foldRunsLocked(taskID)
	if err != nil {
		return nil, err
	}
	runs := make([]TaskRun, 0, len(folded))
	for _, r := range folded {
		runs = append(runs, r)
	}
	sort.Slice(runs, func(i, j int) bool {
		ti, tj := parseRunTime(runs[i].StartedAt), parseRunTime(runs[j].StartedAt)
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return runs[i].RunID > runs[j].RunID
	})
	return runs, nil
}

// RunsInRange folds runs recorded for taskID and returns those with a
// non-nil OccurrenceMs in the half-open range [fromMs, toMs) — matching the
// half-open convention GET /tasks/occurrences already uses — ascending by
// OccurrenceMs. This is the calendar occurrence-overlay join (RD6): the
// caller matches each returned run to the occurrence instant it realizes.
// Ad-hoc/manual runs (OccurrenceMs == nil) are never returned — they have no
// occurrence to join to.
//
// L1 perf fix (spec §3.5): day files named strictly before fromMs's UTC
// calendar day (minus one day of slack for boundary safety) are skipped
// without being parsed, via foldRunsLockedFrom. This is sound because a run
// is never dispatched (StartedAt) before the occurrence instant it realizes
// — the earliest a day file relevant to occurrence_ms >= fromMs can be named
// is fromMs's own calendar day — and a CloseRun record's day is never older
// than its OpenRun record's day, so no file that could hold either an open
// or a close record for an in-range occurrence is excluded. No upper-bound
// filter is applied: a past occurrence can legitimately be re-run (RD7) an
// arbitrary number of days after it fired, so today's file must always stay
// in scope regardless of toMs.
//
// Accepted edge case: RD8 documents that a FUTURE occurrence can be
// Run-now'd ahead of its schedule. If that manual dispatch starts more than
// one day before the occurrence's own calendar day, its record lands in a
// day file older than this filter's floor and would be missed by a query
// whose fromMs sits at or after that occurrence's instant — mirroring
// ADR-050's own accepted DST-join-precision limitation, this is an accepted,
// documented limitation rather than a full scan on every call.
func (s *Store) RunsInRange(taskID string, fromMs, toMs int64) ([]TaskRun, error) {
	if err := validateID(taskID); err != nil {
		return nil, err
	}
	mu := s.lock.Get(taskID)
	mu.Lock()
	defer mu.Unlock()

	var minDay string
	if fromMs > 0 {
		minDay = time.UnixMilli(fromMs).UTC().AddDate(0, 0, -1).Format("2006-01-02")
	}
	folded, err := s.foldRunsLockedFrom(taskID, minDay)
	if err != nil {
		return nil, err
	}
	runs := make([]TaskRun, 0)
	for _, r := range folded {
		if r.OccurrenceMs == nil {
			continue
		}
		if *r.OccurrenceMs < fromMs || *r.OccurrenceMs >= toMs {
			continue
		}
		runs = append(runs, r)
	}
	sort.Slice(runs, func(i, j int) bool {
		if *runs[i].OccurrenceMs != *runs[j].OccurrenceMs {
			return *runs[i].OccurrenceMs < *runs[j].OccurrenceMs
		}
		return runs[i].RunID < runs[j].RunID
	})
	return runs, nil
}

// openRunSourceFiles reads every day file under taskID's runs directory and
// folds records by RunID exactly like foldRunsLockedFrom (files processed in
// os.ReadDir's ascending-filename order, last record per RunID wins), but
// additionally remembers which file produced each run's WINNING (final,
// folded) record. It returns the subset of file names whose winning record
// is still open (TaskRun.IsOpen — EndedAt == nil).
//
// PruneRuns (delta-review Fix 1, 2026-07-20) uses this to decide whether a
// day file is safe to delete: fold-awareness must be GLOBAL, not per-file.
// CloseRun always appends the close record to the day file matching the
// CLOSE time (appendRunRecord's own doc comment), not the file holding the
// original open record — so a run that opened on one calendar day and closed
// on a later one has its open record and close record in two DIFFERENT
// files, and the older (open-record) file is safe to delete once the close
// record lands in a newer file: the run's identity survives via the close
// record's full field copy (RD9). Only when a run's true cross-file-folded
// state is STILL open — no close record exists anywhere, e.g. a
// crashed/orphaned execution with no reaper to close it (operator's
// 2026-07-20 no-reaper decision) — must its file be protected: deleting it
// would make the run vanish from history entirely, which is worse than the
// intended "stays in_progress forever".
//
// Caller must hold the per-task lock (s.lock.Get(taskID)).
func (s *Store) openRunSourceFiles(taskID string) (map[string]bool, error) {
	dir := s.runsDir(taskID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]bool{}, nil
		}
		return nil, fmt.Errorf("task: list runs dir %q: %w", dir, err)
	}

	type winningRecord struct {
		rec  TaskRun
		file string
	}
	winners := make(map[string]winningRecord)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			slog.Warn("task: skip unreadable run day file", "task_id", taskID, "file", path, "error", readErr)
			continue
		}
		for _, line := range bytes.Split(data, []byte{'\n'}) {
			line = bytes.TrimSpace(line)
			if len(line) == 0 {
				continue
			}
			var rec TaskRun
			if unmarshalErr := json.Unmarshal(line, &rec); unmarshalErr != nil {
				slog.Warn("task: skip malformed run record", "task_id", taskID, "file", path, "error", unmarshalErr)
				continue
			}
			winners[rec.RunID] = winningRecord{rec: rec, file: e.Name()}
		}
	}

	openFiles := make(map[string]bool)
	for _, w := range winners {
		if w.rec.IsOpen() {
			openFiles[w.file] = true
		}
	}
	return openFiles, nil
}

// PruneRuns enforces the run-history retention window for taskID (RD9):
// every day file under taskID's runs directory whose mtime is strictly
// before cutoff is deleted — EXCEPT the single most-recently-named file,
// which is always retained (the floor-of-one: a long-idle task never loses
// its last run), AND except any file that is the sole surviving record of a
// still-open run (delta-review Fix 1, 2026-07-20, see openRunSourceFiles):
// with no stuck-run reaper, a run whose open record lives ONLY in an old day
// file must keep that file until its own execution eventually closes it —
// otherwise the run would vanish from history entirely rather than staying
// visible as in_progress.
//
// No stuck-run reaper: a run stays in_progress until its own execution
// closes it (operator decision 2026-07-20). A liveness-aware reaper is a
// planned follow-up requiring careful design (ADR-050 follow-up).
//
// A missing runs directory (a task with zero runs) is a no-op success.
func (s *Store) PruneRuns(taskID string, cutoff time.Time) error {
	if err := validateID(taskID); err != nil {
		return err
	}
	mu := s.lock.Get(taskID)
	mu.Lock()
	defer mu.Unlock()

	// Day-file retention sweep with a keep-newest-day floor.
	dir := s.runsDir(taskID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("task: list runs dir %q: %w", dir, err)
	}
	var dayFiles []os.DirEntry
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
			dayFiles = append(dayFiles, e)
		}
	}
	if len(dayFiles) <= 1 {
		return nil // floor-of-one: nothing eligible for deletion.
	}
	openFiles, err := s.openRunSourceFiles(taskID)
	if err != nil {
		return err
	}
	// os.ReadDir sorts by filename ascending; day files are named
	// YYYY-MM-DD.jsonl, so the last entry is the newest day — always retained.
	newestIdx := len(dayFiles) - 1
	for i, e := range dayFiles {
		if i == newestIdx {
			continue
		}
		path := filepath.Join(dir, e.Name())
		info, statErr := e.Info()
		if statErr != nil {
			slog.Warn("task: prune runs: stat failed", "task_id", taskID, "file", path, "error", statErr)
			continue
		}
		if !info.ModTime().Before(cutoff) {
			continue // not old enough yet
		}
		if openFiles[e.Name()] {
			// This file holds the ONLY surviving record of a run whose
			// cross-file-folded state is still in_progress — deleting it
			// would make the run vanish from history entirely rather than
			// staying visible as in_progress until something closes it.
			slog.Info("task: prune runs: retaining stale day file holding an open run",
				"task_id", taskID, "file", path)
			continue
		}
		// Under the day file's sidecar lock, the lock appendRunRecord takes; the
		// sidecar goes with the day file so a pruned day leaves no lock file.
		if rmErr := fileutil.RemoveLocked(path); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			slog.Warn("task: prune runs: delete failed", "task_id", taskID, "file", path, "error", rmErr)
		}
	}
	return nil
}
