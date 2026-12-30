package session

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newUnifiedStoreForTest(t *testing.T) *UnifiedStore {
	t.Helper()
	store, err := NewUnifiedStore(t.TempDir())
	require.NoError(t, err, "NewUnifiedStore must succeed")
	// See issue #634 / u2NewTestStore's doc comment (unified_api_adr057_test.go):
	// without this, the store's background stats-flusher goroutine (started
	// unconditionally by the constructor) outlives this test and can pollute
	// a later test's FR-101 lock-recorder trace.
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func createSessionFile(t *testing.T, store *UnifiedStore, sessionID, filename string, age time.Duration) string {
	t.Helper()
	sessionDir := filepath.Join(store.baseDir, sessionID)
	require.NoError(t, os.MkdirAll(sessionDir, 0o700))
	filePath := filepath.Join(sessionDir, filename)
	require.NoError(t, os.WriteFile(filePath, []byte(`{"id":"test"}`+"\n"), 0o600))
	mtime := time.Now().Add(-age)
	require.NoError(t, os.Chtimes(filePath, mtime, mtime))
	return filePath
}

// TestRetentionSweep_DeletesAgedFiles creates 3 session files aged 3/10/30 days,
// calls RetentionSweep(7), and asserts that only the 3-day file survives.
func TestRetentionSweep_DeletesAgedFiles(t *testing.T) {
	store := newUnifiedStoreForTest(t)

	recent := createSessionFile(t, store, "sess-a", "2026-04-20.jsonl", 3*24*time.Hour)
	stale1 := createSessionFile(t, store, "sess-b", "2026-04-12.jsonl", 10*24*time.Hour)
	stale2 := createSessionFile(t, store, "sess-c", "2026-03-23.jsonl", 30*24*time.Hour)

	removed, err := store.RetentionSweep(7)
	require.NoError(t, err)
	assert.Equal(t, 2, removed, "two files older than 7 days must be deleted")

	_, err = os.Stat(recent)
	assert.NoError(t, err, "recent file (3 days old) must survive RetentionSweep(7)")

	_, err = os.Stat(stale1)
	assert.True(t, errors.Is(err, os.ErrNotExist), "10-day-old file must be deleted")

	_, err = os.Stat(stale2)
	assert.True(t, errors.Is(err, os.ErrNotExist), "30-day-old file must be deleted")
}

// TestRetentionSweep_ZeroRetentionIsNoOp verifies that retentionDays <= 0
// is a no-op that returns (0, nil) without touching any file.
func TestRetentionSweep_ZeroRetentionIsNoOp(t *testing.T) {
	store := newUnifiedStoreForTest(t)

	filePath := createSessionFile(t, store, "sess-x", "2025-01-01.jsonl", 365*24*time.Hour)

	removed, err := store.RetentionSweep(0)
	require.NoError(t, err)
	assert.Equal(t, 0, removed, "RetentionSweep(0) must be a no-op")

	_, statErr := os.Stat(filePath)
	assert.NoError(t, statErr, "file must not be deleted when retentionDays == 0")
}

// TestRetentionSweep_EmptyStore verifies that sweeping an empty store returns (0, nil).
func TestRetentionSweep_EmptyStore(t *testing.T) {
	store := newUnifiedStoreForTest(t)

	removed, err := store.RetentionSweep(7)
	require.NoError(t, err)
	assert.Equal(t, 0, removed, "empty store must return 0 removed files")
}

// TestRetentionSweep_PartialDeleteFailureContinues verifies that when one file
// cannot be deleted the sweep continues and processes remaining files.
//
// We simulate an undeletable file by replacing a target .jsonl path with a
// directory of the same name (os.Remove on a non-empty directory fails).
func TestRetentionSweep_PartialDeleteFailureContinues(t *testing.T) {
	store := newUnifiedStoreForTest(t)

	// Create a stale file that can be deleted.
	deletable := createSessionFile(t, store, "sess-del", "2026-01-01.jsonl", 30*24*time.Hour)

	// Simulate an undeletable file: create a session directory, then put a
	// sub-directory where the .jsonl file would be so os.Remove fails.
	sessionDir := filepath.Join(store.baseDir, "sess-nodeleate")
	require.NoError(t, os.MkdirAll(sessionDir, 0o700))
	fakePath := filepath.Join(sessionDir, "2026-01-01.jsonl")
	require.NoError(t, os.MkdirAll(fakePath, 0o700)) // directory, not a file
	// Backdate the directory so WalkDir sees it as stale; we need its DirEntry to
	// report a .jsonl suffix — WalkDir reports the name of the entry, so this works.
	mtime := time.Now().Add(-30 * 24 * time.Hour)
	require.NoError(t, os.Chtimes(fakePath, mtime, mtime))

	// Put a child inside so os.Remove fails with "directory not empty".
	require.NoError(t, os.WriteFile(filepath.Join(fakePath, "child"), []byte("x"), 0o600))

	removed, err := store.RetentionSweep(7)
	require.NoError(t, err, "sweep must not abort on a partial delete failure")

	// The deletable file must be gone.
	_, statErr := os.Stat(deletable)
	assert.True(t, errors.Is(statErr, os.ErrNotExist), "deletable file must be removed")

	// removed may be 1 (only the file that succeeded).
	assert.Equal(t, 1, removed, "only the successfully deleted file must be counted")
}

// TestRetentionSweep_RemovesEmptySessionDir verifies that after the per-file
// sweep deletes the only .jsonl in a session directory, the now-empty session
// directory itself is removed even though Linux bumps the directory's mtime
// to "now" the moment a child file is removed (which would defeat any
// post-deletion mtime-based check).
//
// Regression coverage for the retention:201 e2e failure: an aged session with
// a backdated meta.json and a backdated transcript.jsonl had its .jsonl swept
// but the sidecar metadata stayed behind, leaving a content-less ghost session
// in the listing.
func TestRetentionSweep_RemovesEmptySessionDir(t *testing.T) {
	store := newUnifiedStoreForTest(t)

	// Aged transcript that the sweep will delete.
	transcript := createSessionFile(t, store, "sess-aged", "2026-01-01.jsonl", 100*24*time.Hour)
	sessionDir := filepath.Dir(transcript)

	// Sidecar metadata in the same dir, also backdated. Mirrors what the e2e
	// fixture in tests/e2e/fixtures/aging.ts produces (meta.json next to a
	// backdated .jsonl).
	metaPath := filepath.Join(sessionDir, "meta.json")
	require.NoError(t, os.WriteFile(metaPath, []byte(`{"id":"sess-aged"}`), 0o600))
	mtime := time.Now().Add(-100 * 24 * time.Hour)
	require.NoError(t, os.Chtimes(metaPath, mtime, mtime))

	removed, err := store.RetentionSweep(90)
	require.NoError(t, err)
	assert.Equal(t, 1, removed, "the aged .jsonl must be deleted")

	// The session directory itself must be gone — meta.json was the only
	// remaining file and there are no .jsonl transcripts left, so the dir
	// is junk by definition.
	_, statErr := os.Stat(sessionDir)
	assert.True(t, errors.Is(statErr, os.ErrNotExist), "session directory must be removed when no .jsonl files remain (got: %v)", statErr)
}

// TestRetentionSweep_KeepsDirWithLiveTranscript verifies that a session
// directory with at least one fresh (not-aged) .jsonl is retained even when
// other .jsonl files in the same dir were aged and swept.
func TestRetentionSweep_KeepsDirWithLiveTranscript(t *testing.T) {
	store := newUnifiedStoreForTest(t)

	// One aged transcript (gets swept).
	createSessionFile(t, store, "sess-mixed", "2026-01-01.jsonl", 100*24*time.Hour)
	// One fresh transcript (must survive).
	freshPath := createSessionFile(t, store, "sess-mixed", "2026-05-01.jsonl", 5*24*time.Hour)
	sessionDir := filepath.Dir(freshPath)

	removed, err := store.RetentionSweep(90)
	require.NoError(t, err)
	assert.Equal(t, 1, removed, "only the aged .jsonl must be deleted")

	// Session directory must still exist because it has a live transcript.
	_, statErr := os.Stat(sessionDir)
	assert.NoError(t, statErr, "session dir must be retained when at least one .jsonl remains")

	// The fresh transcript must still be there.
	_, statErr = os.Stat(freshPath)
	assert.NoError(t, statErr, "fresh .jsonl must not be deleted")
}

// createContextFile creates a .context/<sessionID>.jsonl file with the given
// age, mirroring what UnifiedStore writes for the context archive.
func createContextFile(t *testing.T, store *UnifiedStore, sessionID string, age time.Duration) string {
	t.Helper()
	contextDir := filepath.Join(store.baseDir, ".context")
	require.NoError(t, os.MkdirAll(contextDir, 0o700))
	filePath := filepath.Join(contextDir, sessionID+".jsonl")
	require.NoError(t, os.WriteFile(filePath, []byte(`{"role":"user","content":"hello"}`+"\n"), 0o600))
	mtime := time.Now().Add(-age)
	require.NoError(t, os.Chtimes(filePath, mtime, mtime))
	return filePath
}

// TestRetention_SweepsIdleContext_SparesActive (T20) verifies FR-012 / US-7:
//
//	(a) A session whose .context/<id>.jsonl is older than the retention cutoff IS swept.
//	(b) A session written "now" (fresh mtime) is SPARED even though it has a .context/ archive.
//
// The ModTime-based logic that spares active sessions is the same mechanism used
// for regular transcript .jsonl files — no special .context/ exemption applies.
func TestRetention_SweepsIdleContext_SparesActive(t *testing.T) {
	store := newUnifiedStoreForTest(t)

	const retentionDays = 90

	// (a) Idle session: context archive is 100 days old — beyond the 90-day window.
	// Also create a matching transcript file that is equally aged so the session dir
	// gets swept too; this exercises the full sweep including context cleanup.
	idleContextPath := createContextFile(t, store, "sess-idle", 100*24*time.Hour)
	createSessionFile(t, store, "sess-idle", "2026-01-01.jsonl", 100*24*time.Hour)

	// (b) Active session: context archive has a fresh mtime (written "now").
	activeContextPath := createContextFile(t, store, "sess-active", 0)
	// The active session also has a fresh transcript.
	createSessionFile(t, store, "sess-active", "2026-05-01.jsonl", 0)

	removed, err := store.RetentionSweep(retentionDays)
	require.NoError(t, err)

	// (a) The idle context archive must be gone.
	_, statErr := os.Stat(idleContextPath)
	assert.True(t, errors.Is(statErr, os.ErrNotExist), "idle .context/<id>.jsonl (100d old) must be swept at the %d-day retention window", retentionDays)

	// (b) The active context archive must survive.
	_, statErr = os.Stat(activeContextPath)
	assert.NoError(t, statErr,
		"active .context/<id>.jsonl (fresh mtime) must be spared by the sweep")

	// The idle session transcript was also swept; the removed count must be >= 2
	// (the transcript + context file for the idle session, at minimum).
	assert.GreaterOrEqual(t, removed, 2,
		"sweep must count both the idle transcript and idle context archive as removed")
}

// createContextMetaFile creates a .context/<sessionID>.meta.json file alongside
// a context .jsonl, mirroring the sidecar written by memory.JSONLStore.
func createContextMetaFile(t *testing.T, store *UnifiedStore, sessionID string, age time.Duration) string {
	t.Helper()
	contextDir := filepath.Join(store.baseDir, ".context")
	require.NoError(t, os.MkdirAll(contextDir, 0o700))
	metaPath := filepath.Join(contextDir, sessionID+".meta.json")
	require.NoError(t, os.WriteFile(metaPath,
		[]byte(`{"key":"`+sessionID+`","skip":0,"count":3}`+"\n"), 0o600))
	mtime := time.Now().Add(-age)
	require.NoError(t, os.Chtimes(metaPath, mtime, mtime))
	return metaPath
}

// TestRetention_ContextMetaRemovedWithJsonl (T21) verifies that when an aged
// .context/<key>.jsonl is swept, its sibling .context/<key>.meta.json (which
// holds the Skip/Count offset for memory.JSONLStore) is removed at the same
// time. Without this, a recycled session key would read a stale Skip/Count
// against a now-empty .jsonl and produce a phantom offset.
//
// Also asserts that the .meta.json of a SPARED (active) context .jsonl is
// left untouched.
func TestRetention_ContextMetaRemovedWithJsonl(t *testing.T) {
	store := newUnifiedStoreForTest(t)

	const retentionDays = 90

	// --- aged session: both .jsonl and .meta.json are old ---
	agedJSONL := createContextFile(t, store, "ctx-aged", 100*24*time.Hour)
	agedMeta := createContextMetaFile(t, store, "ctx-aged", 100*24*time.Hour)

	// --- active session: .jsonl and .meta.json are fresh ---
	activeJSONL := createContextFile(t, store, "ctx-active", 0)
	activeMeta := createContextMetaFile(t, store, "ctx-active", 0)

	removed, err := store.RetentionSweep(retentionDays)
	require.NoError(t, err)
	// Only the aged .jsonl counts toward the removed tally (meta removal is
	// a side-effect, not an independently counted file).
	assert.Equal(t, 1, removed, "only the aged .context/<key>.jsonl is counted as removed")

	// Aged .jsonl must be gone.
	_, err = os.Stat(agedJSONL)
	assert.True(t, errors.Is(err, os.ErrNotExist), "aged .context/<key>.jsonl must be swept")

	// Sibling .meta.json for the aged .jsonl must also be gone.
	_, err = os.Stat(agedMeta)
	assert.True(t, errors.Is(err, os.ErrNotExist), "aged .context/<key>.meta.json must be removed alongside its .jsonl")

	// Active .jsonl must survive.
	_, err = os.Stat(activeJSONL)
	assert.NoError(t, err, "active .context/<key>.jsonl must not be swept")

	// Active .meta.json must also survive.
	_, err = os.Stat(activeMeta)
	assert.NoError(t, err, "active .context/<key>.meta.json must not be removed")
}

// TestRetentionSweep_ActivatedChatStaysWithEverythingWritten proves the second
// look during retention clean-up. Retention may hold only one chat's lock at a
// time, so another chat can become active between the sweep's first look and
// the deletion. A chat that becomes active in that window must stay, with all
// of its written entries readable afterwards.
func TestRetentionSweep_ActivatedChatStaysWithEverythingWritten(t *testing.T) {
	store := newUnifiedStoreForTest(t)
	now := time.Now().UTC()
	old := now.AddDate(0, 0, -400)

	idA := "chat-a-retention-second-look"
	idB := "chat-b-retention-second-look"
	for u4ShardFor(idA) == u4ShardFor(idB) {
		idB += "x"
	}
	parent, err := store.NewSession(SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	_, err = store.CreateSessionWithID(idA, parent.ID, SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	_, err = store.CreateSessionWithID(idB, parent.ID, SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)

	// Chat A has an aged rolled day partition, so its clean-up runs first and
	// reaches the partition-removal step.
	day := old
	setArchiveDay(store, &day)
	_, err = store.AppendTranscriptAddressed(idA, TranscriptEntry{
		ID: "a-old", Role: "user", Content: "old day content", Timestamp: old,
	})
	require.NoError(t, err)
	day = now
	setArchiveDay(store, &day)
	_, err = store.AppendTranscriptAddressed(idA, TranscriptEntry{
		ID: "a-now", Role: "user", Content: "current content", Timestamp: now,
	})
	require.NoError(t, err)
	rolledA := filepath.Join(store.baseDir, idA, old.Format("2006-01-02")+".jsonl")
	ageFileTo(t, rolledA, old)

	// Chat B looks idle and deletable at the first look: it has only an aged
	// legacy transcript file and no live content.
	agedB := filepath.Join(store.baseDir, idB, "old.jsonl")
	require.NoError(t, os.WriteFile(agedB, []byte("{}\n"), 0o600))
	ageFileTo(t, agedB, old)

	// While A is cleaned up, B becomes active and writes two entries, and that
	// write completes before B's own deletion is attempted.
	written := []TranscriptEntry{
		{ID: "b-first", Role: "user", Content: "first entry written while another chat was cleaned", Timestamp: now},
		{ID: "b-second", Role: "assistant", Content: "second entry written while another chat was cleaned", Timestamp: now},
	}
	oldRemove := removePartitionFn
	t.Cleanup(func() { removePartitionFn = oldRemove })
	activatedDuringCleanup := false
	var activationErr error
	removePartitionFn = func(path string) error {
		if path != rolledA {
			return oldRemove(path)
		}
		done := make(chan error, 1)
		go func() {
			for _, entry := range written {
				if _, werr := store.AppendTranscriptAddressed(idB, entry); werr != nil {
					done <- werr
					return
				}
			}
			done <- nil
		}()
		select {
		case activationErr = <-done:
			activatedDuringCleanup = activationErr == nil
		case <-time.After(5 * time.Second):
			activationErr = errors.New("chat B could not be used while chat A was cleaned up: write stayed blocked")
		}
		return oldRemove(path)
	}

	_, err = store.RetentionSweep(90)
	require.NoError(t, err)
	require.True(t, activatedDuringCleanup,
		"chat B must be usable between the first look and the deletion; write error: %v", activationErr)

	_, statErr := os.Stat(filepath.Join(store.baseDir, idB))
	require.NoError(t, statErr, "an activated chat must not be deleted by the sweep")
	entries, err := store.ReadTranscript(idB)
	require.NoError(t, err)
	require.Len(t, entries, len(written))
	for i, want := range written {
		require.Equal(t, want.ID, entries[i].ID)
		require.Equal(t, want.Content, entries[i].Content)
	}
	_, removedErr := os.Stat(rolledA)
	require.True(t, errors.Is(removedErr, os.ErrNotExist), "instrument check: chat A's aged partition was swept")
}

// --- GOAL-FR-043 / C-26 / wave S3: the goalRetentionSweepFn hook ---

// installGoalRetentionSweepFn sets goalRetentionSweepFn for the duration of
// the test and restores it to nil (the production zero value) via
// t.Cleanup — mirrors this package's own withLockObserver-style hook
// swap-and-restore discipline (see pkg/goal/lock_test.go's
// withLockObserver for the sibling package's identical pattern).
func installGoalRetentionSweepFn(t *testing.T, fn func(retentionDays int) (int, error)) {
	t.Helper()
	goalRetentionSweepFn = fn
	t.Cleanup(func() { goalRetentionSweepFn = nil })
}

// TestRetentionSweep_GoalHookInvokedWithSameRetentionDays proves C-26's
// "same schedule, same retention-days argument": RetentionSweep(N) must
// call the installed goal hook exactly once, with exactly N.
func TestRetentionSweep_GoalHookInvokedWithSameRetentionDays(t *testing.T) {
	store := newUnifiedStoreForTest(t)
	createSessionFile(t, store, "sess-hook", "2025-01-01.jsonl", 30*24*time.Hour)

	var mu sync.Mutex
	var calls int
	var gotDays int
	installGoalRetentionSweepFn(t, func(days int) (int, error) {
		mu.Lock()
		calls++
		gotDays = days
		mu.Unlock()
		return 3, nil
	})

	_, err := store.RetentionSweep(11)
	require.NoError(t, err)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, 1, calls, "the goal hook must be invoked exactly once per RetentionSweep call")
	assert.Equal(t, 11, gotDays, "the goal hook must receive the SAME retentionDays RetentionSweep itself was called with")
}

// TestRetentionSweep_GoalHookSkippedWhenRetentionDisabled proves the goal
// hook is not invoked on the retentionDays<=0 no-op path — GOAL-FR-043's
// "same schedule" includes "disabled is disabled for both stores".
func TestRetentionSweep_GoalHookSkippedWhenRetentionDisabled(t *testing.T) {
	store := newUnifiedStoreForTest(t)

	var calls int
	installGoalRetentionSweepFn(t, func(days int) (int, error) {
		calls++
		return 0, nil
	})

	removed, err := store.RetentionSweep(0)
	require.NoError(t, err)
	assert.Equal(t, 0, removed)
	assert.Equal(t, 0, calls, "retentionDays<=0 must not invoke the goal hook")
}

// TestRetentionSweep_GoalHookNilIsNoOp proves the default (nil, unwired)
// hook does not change RetentionSweep's existing behaviour at all — every
// other test in this file runs with no hook installed and already relies
// on this, but this test asserts it directly rather than only implicitly.
func TestRetentionSweep_GoalHookNilIsNoOp(t *testing.T) {
	store := newUnifiedStoreForTest(t)
	stale := createSessionFile(t, store, "sess-nohook", "2025-01-01.jsonl", 30*24*time.Hour)

	require.Nil(t, goalRetentionSweepFn, "test hygiene: no earlier test in this package left the hook installed")

	removed, err := store.RetentionSweep(7)
	require.NoError(t, err)
	assert.Equal(t, 1, removed)
	_, statErr := os.Stat(stale)
	assert.True(t, errors.Is(statErr, os.ErrNotExist))
}

// TestRetentionSweep_GoalHookErrorDoesNotFailSweep proves a failing goal
// hook is logged, not propagated: the session-file sweep already succeeded
// by the time the hook runs, so its own outcome must stand regardless of
// what the goal side reports.
func TestRetentionSweep_GoalHookErrorDoesNotFailSweep(t *testing.T) {
	store := newUnifiedStoreForTest(t)
	stale := createSessionFile(t, store, "sess-hookerr", "2025-01-01.jsonl", 30*24*time.Hour)

	installGoalRetentionSweepFn(t, func(days int) (int, error) {
		return 0, fmt.Errorf("simulated goal store failure")
	})

	removed, err := store.RetentionSweep(7)
	require.NoError(t, err, "a goal-hook error must not surface as RetentionSweep's own error")
	assert.Equal(t, 1, removed, "the session-file sweep's own result must be unaffected by the goal hook's error")
	_, statErr := os.Stat(stale)
	assert.True(t, errors.Is(statErr, os.ErrNotExist))
}

// TestRetentionSweep_GoalHookRunsAfterShardsReleased is C-26's central
// safety property, restated as a runnable test rather than only a doc
// comment: the goal hook must be invoked strictly AFTER
// lockAllSessionShards's hold has been fully released, never nested inside
// it. This uses the package's own FR-101 lock-order seam
// (installLockRecorder, unified_lock_adr057_test.go) to record every real
// shard acquire/release, and has the goal hook snapshot that recorded
// history the instant it is called — then asserts every shard's MOST
// RECENT recorded event, at that instant, is a release. This is a direct,
// deterministic structural check (no timing, no goroutine, nothing that
// can flake under host load): a hook invoked while any shard is still
// acquired fails this assertion outright, rather than merely racing a
// timeout that a slow-but-still-nested implementation could accidentally
// win.
func TestRetentionSweep_GoalHookRunsAfterShardsReleased(t *testing.T) {
	store := newUnifiedStoreForTest(t)
	createSessionFile(t, store, "sess-order", "2025-01-01.jsonl", 30*24*time.Hour)

	events, restore := installLockRecorder(t)
	t.Cleanup(restore)

	var hookCalled bool
	var snapshot []lockEvent
	installGoalRetentionSweepFn(t, func(days int) (int, error) {
		hookCalled = true
		snapshot = append([]lockEvent(nil), (*events)...)
		return 0, nil
	})

	_, err := store.RetentionSweep(7)
	require.NoError(t, err)
	require.True(t, hookCalled, "test bug: the goal hook was never invoked")

	require.NotEmpty(t, snapshot,
		"positive control: RetentionSweep must acquire and release its relevant chat shard before the goal hook fires")
	lastStateByShard := map[uint32]bool{} // true = most recently ACQUIRED (still held)
	for _, ev := range snapshot {
		lastStateByShard[ev.shard] = ev.acquire
	}
	// Retention takes only the relevant chats' shards; unrelated shards must not
	// be demanded. Every shard the sweep did use must be released before the hook.
	for shard, stillAcquired := range lastStateByShard {
		require.Falsef(t, stillAcquired,
			"shard %d is still ACQUIRED at the instant the goal hook fires — the goal sweep pass is nested inside a session shard hold rather than running after it releases (C-26 violation)", shard)
	}
}
