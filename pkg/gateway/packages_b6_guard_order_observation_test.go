package gateway

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// oracle: CA108/110/120; B6T-12: observe the real hard-delete calls and one
// real LockID hold, not a test-owned mutex, a timer, or source-token order.
func b6ObserveWorkspaceGuardOrder(t *testing.T) {
	t.Helper()
	t.Log("oracle: CA108/110/120 + B6T-12: lock, accepted guard, tasks, unbind, record, unlock")
	t.Run("ordinary_control_real_cascade", func(t *testing.T) {
		f := newB6DeleteFixture(t, 1)
		b6ObserveHardDelete(t, f, nil)
	})
	t.Run("unchanged_person_guard_before_every_hard_step", func(t *testing.T) {
		f := newB6DeleteFixture(t, 1)
		// Use the existing production footprint collector. Its explicit BLOCKED
		// failure stays loud if the real workspace ChangeChecker is absent.
		approved := b6ApprovedWorkspaceParts(t, f)
		guard := &omnpkg.UndoGuard{Approved: approved, Marks: omnpkg.UndoMarks{}}
		b6ObserveHardDelete(t, f, guard)
	})
}

// The four wrappers delegate to their captured production functions. Mark is
// the guard's public journal-write boundary; it is observed, not a fake guard
// check. No test in this file runs in parallel, and every seam is restored.
func b6ObserveHardDelete(t *testing.T, f *b6DeleteFixture, guard *omnpkg.UndoGuard) {
	t.Helper()
	oldLock, oldTasks := workspaceDeleteLockFn, deleteWorkspaceTasksFn
	oldUnbind, oldRemove := unbindWorkspaceChannelsFn, removeWorkspaceRecordFn
	var events []string
	held, marked := false, false
	var release func()
	t.Cleanup(func() {
		workspaceDeleteLockFn, deleteWorkspaceTasksFn = oldLock, oldTasks
		unbindWorkspaceChannelsFn, removeWorkspaceRecordFn = oldUnbind, oldRemove
		if held && release != nil {
			t.Error("oracle: B6T-12: removeRecord leaked the real LockID hold")
			release()
		}
	})
	workspaceDeleteLockFn = func(id string) func() {
		assert.Equal(t, f.id, id, "lock must protect the deleted workspace")
		release = oldLock(id)
		held = true
		events = append(events, "lock")
		return func() {
			assert.True(t, held, "unlock must end the same real lock hold")
			held = false
			events = append(events, "unlock")
			release()
		}
	}
	observe := func(stage string) {
		assert.True(t, held, "%s must occur inside the real LockID hold", stage)
		if guard != nil {
			assert.True(t, marked, "%s must follow the accepted guard and durable mark boundary", stage)
		}
		events = append(events, stage)
	}
	if guard != nil {
		guard.Mark = func(ends map[string]string) error {
			assert.True(t, held, "guard mark must be inside removeRecord's real lock")
			assert.NotEmpty(t, ends, "a successful empty mark cannot certify destructive calls")
			for part, end := range ends {
				assert.Contains(t, guard.Approved, part, "guard must mark an approved footprint part")
				assert.Equal(t, omnpkg.UndoEndAbsent, end, "delete marks the absent end state of %s", part)
			}
			if !marked {
				events = append(events, "guard")
			}
			marked = true
			return nil
		}
	}
	deleteWorkspaceTasksFn = func(home, id string) error {
		observe("tasks")
		assert.Equal(t, f.api.homePath, home, "tasks must use this installation")
		assert.Equal(t, f.id, id, "tasks must use the lock's workspace")
		return oldTasks(home, id)
	}
	unbindWorkspaceChannelsFn = func(api *restAPI, id string) ([]string, error) {
		observe("unbind")
		assert.Same(t, f.api, api, "unbind must use the original running gateway")
		assert.Equal(t, f.id, id, "unbind must use the lock's workspace")
		return oldUnbind(api, id)
	}
	removeWorkspaceRecordFn = func(path string) error {
		observe("record")
		assert.Equal(t, f.files["record"], path, "remove exactly the locked workspace record")
		return oldRemove(path)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodDelete,
		"/api/v1/workspaces/"+f.id+"?revision="+url.QueryEscape(f.stateRev), nil)
	require.NoError(t, err, "build a valid request for the unchanged real state")
	rd := &restAPIHandleWorkspaceDelete{a: f.api, id: f.id, r: req, w: newDeleteRecorder(), actor: "alice", expectedRevision: f.combinedRev}
	stopped := rd.removeRecord(guard)
	want := []string{"lock", "tasks", "unbind", "record", "unlock"}
	if guard != nil {
		want = []string{"lock", "guard", "tasks", "unbind", "record", "unlock"}
	}
	assert.Equal(t, want, events, "oracle: B6T-12 exact hard-step and lock order")
	assert.False(t, stopped, "unchanged control must complete the real hard cascade, not refuse before observing it")
	assert.NoError(t, rd.guardErr, "unchanged control must pass the real guard/revision check")
	assert.False(t, held, "record removal must release its real LockID hold")
	for _, key := range []string{"record", "tasks"} {
		_, err := os.Stat(f.files[key])
		assert.ErrorIs(t, err, os.ErrNotExist, "real %s removal must accompany the observed call", key)
		_, err = os.Stat(f.otherFiles[key])
		assert.NoError(t, err, "unrelated workspace's %s must survive", key)
	}
	binding := f.api.agentLoop.GetConfig().Channels["telegram."+f.id]
	assert.Empty(t, binding.WorkspaceID, "real unbind clears the workspace")
	assert.Nil(t, binding.Identity, "real unbind clears routing identity")
	assert.False(t, binding.Enabled, "real enabled binding must become disabled")
}

// oracle: CA120 point 2: an ordinary nil-guard/empty-revision delete must
// return nil before any read or write, even with no API or unreadable state.
func TestB6CheckBeforeRemovalOrdinaryDeleteNeedsNoIO(t *testing.T) {
	t.Log("oracle: CA120.2: nil guard and empty expectedRevision short-circuit before I/O")
	t.Run("nil_api_cannot_be_dereferenced", func(t *testing.T) {
		rd := &restAPIHandleWorkspaceDelete{id: "ordinary-no-api"}
		require.NotPanics(t, func() {
			require.NoError(t, rd.checkBeforeRemoval(nil), "ordinary delete cannot require gateway/state reads here")
		})
	})
	t.Run("malformed_state_and_config_are_untouched", func(t *testing.T) {
		home := t.TempDir()
		b6Write(t, filepath.Join(home, "config.json"), []byte("not valid config JSON"))
		b6Write(t, filepath.Join(home, "workspaces", "ordinary.json"), []byte("not valid workspace JSON"))
		before := b6TreeBytes(t, home)
		rd := &restAPIHandleWorkspaceDelete{a: &restAPI{homePath: home}, id: "ordinary"}
		require.NoError(t, rd.checkBeforeRemoval(nil), "ordinary check must ignore malformed read inputs")
		require.Equal(t, before, b6TreeBytes(t, home), "ordinary check must not write or create a lock artifact")
	})
	t.Run("nonempty_revision_control_does_read_state", func(t *testing.T) {
		home := t.TempDir()
		rd := &restAPIHandleWorkspaceDelete{a: &restAPI{homePath: home}, id: "missing", expectedRevision: "approved-revision"}
		require.ErrorIs(t, rd.checkBeforeRemoval(nil), os.ErrNotExist,
			"instrument: the same path with an expected revision must really try the missing state read")
	})
}
