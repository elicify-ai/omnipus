// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package session

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// s1ReopenStore reopens a UnifiedStore over the same home — the restart
// axis of S-137/S-143 (a revived session reads the same records).
func s1ReopenStore(t *testing.T, home string) *UnifiedStore {
	t.Helper()
	reopened, err := NewUnifiedStore(home)
	require.NoError(t, err, "instrument: the store reopens over the same home")
	t.Cleanup(func() { _ = reopened.Close() })
	return reopened
}

func TestProgramProvenance_RootLineage(t *testing.T) {
	t.Run("S137_main_identity_survives_restart", func(t *testing.T) {

		home := filepath.Join(t.TempDir(), "sessions")
		store, err := NewUnifiedStore(home)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		// Given: Dev's standing main session.
		main, err := store.GetOrCreateMainSession("sales", "dev")
		require.NoError(t, err, "instrument: the main session exists")
		require.Equal(t, SessionTypeMain, main.Type, "identity evidence: origin kind main")
		require.Empty(t, main.ParentSessionID, "identity evidence: no parent")

		// Restart: the reopened store reads the same record.
		reopened := s1ReopenStore(t, home)
		after, err := reopened.GetMeta(main.ID)
		require.NoError(t, err, "the record survives the restart")
		require.Equal(t, SessionTypeMain, after.Type, "identity evidence survives")

	})

	t.Run("S138_child_parent_and_main_identity_survive_restart", func(t *testing.T) {

		home := filepath.Join(t.TempDir(), "sessions")
		store, err := NewUnifiedStore(home)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		// Given: a delegated child of Dev.
		child, err := store.NewSession(SessionTypeDelegate, "telegram", "ops")
		require.NoError(t, err, "instrument: the delegated child exists")
		parent := "parent-session"
		require.NoError(t, store.SetMeta(child.ID, MetaPatch{ParentSessionID: &parent}),
			"instrument: the child carries its parent")

		// And a top-level main session.
		main, err := store.GetOrCreateMainSession("sales", "dev")
		require.NoError(t, err, "instrument: the main record exists")

		// Restart: read both records from disk.
		reopened := s1ReopenStore(t, home)
		childAfter, err := reopened.GetMeta(child.ID)
		require.NoError(t, err)
		require.Equal(t, parent, childAfter.ParentSessionID, "identity evidence survives")
		mainAfter, err := reopened.GetMeta(main.ID)
		require.NoError(t, err)
		require.Equal(t, SessionTypeMain, mainAfter.Type, "identity evidence survives")

	})

	t.Run("S143_parentless_task_session_keeps_identity_after_restart", func(t *testing.T) {

		home := filepath.Join(t.TempDir(), "sessions")
		store, err := NewUnifiedStore(home)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		// Given: T's own task session — no parent, TaskID set (S-143).
		task, err := store.NewSession(SessionTypeTask, "", "ops")
		require.NoError(t, err, "instrument: the task session exists")
		taskID := "task-tele-1"
		require.NoError(t, store.SetMeta(task.ID, MetaPatch{TaskID: &taskID}),
			"instrument: the task evidence is stamped")
		meta, err := store.GetMeta(task.ID)
		require.NoError(t, err)
		require.Empty(t, meta.ParentSessionID, "identity evidence: parentless")
		require.Equal(t, taskID, meta.TaskID, "identity evidence: task evidence set")

		// Restart: the task session is revived from the same records.
		reopened := s1ReopenStore(t, home)
		after, err := reopened.GetMeta(task.ID)
		require.NoError(t, err, "the task session revives after the restart")
		require.Equal(t, taskID, after.TaskID, "task evidence survives")
		require.Empty(t, after.ParentSessionID, "parentlessness survives")

	})

	t.Run("S144_work_kinds_survive_restart", s1RootLineageS144WorkKinds)
}

// s1RootLineageS144WorkKinds is the S144 subtest of TestProgramProvenance_RootLineage,
// a named function so the parent test stays under the function size budget.
func s1RootLineageS144WorkKinds(t *testing.T) {

	home := filepath.Join(t.TempDir(), "sessions")
	store, err := NewUnifiedStore(home)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	// Given: scheduled, heartbeat, verifier, parentless task and main sessions.
	kindEvidence := map[string]UnifiedSessionType{
		"isolated scheduled": SessionTypeScheduled,
		"heartbeat":          SessionTypeHeartbeat,
		"verifier":           SessionTypeVerifier,
	}
	for name, kind := range kindEvidence {
		s, newErr := store.NewSession(kind, "", "dev")
		require.NoError(t, newErr, "instrument: the %s session exists", name)
		meta, metaErr := store.GetMeta(s.ID)
		require.NoError(t, metaErr)
		require.Equal(t, kind, meta.Type, "%s: identity evidence", name)
	}
	legacyTask, err := store.NewSession(SessionTypeTask, "", "dev")
	require.NoError(t, err, "instrument: the legacy parentless task session exists")
	oldMain, err := store.GetOrCreateMainSession("sales", "dev")
	require.NoError(t, err, "instrument: the old main session exists")

	// Restart: the work kinds can still be read from storage.
	reopened := s1ReopenStore(t, home)
	for _, kind := range kindEvidence {
		found := false
		sessions, lerr := reopened.ListSessions()
		require.NoError(t, lerr, "instrument: the reopened store lists")
		for _, m := range sessions {
			if m.Type == kind {
				found = true
			}
		}
		require.True(t, found, "the %s record survives the restart", kind)
	}
	legacyAfter, err := reopened.GetMeta(legacyTask.ID)
	require.NoError(t, err)
	require.Empty(t, legacyAfter.ParentSessionID, "the legacy task record stays parentless")
	mainAfter, err := reopened.GetMeta(oldMain.ID)
	require.NoError(t, err)
	require.Equal(t, SessionTypeMain, mainAfter.Type, "identity evidence survives")

}
