// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// task_logins_test.go — the run gate of the approved website logins
// (pkg/tools/task_logins.go::LoginUseForRun), the decision the spec gives to
// exactly one place: "This is the one place that decides it, apart from the
// tool's own permission." Rows (spec FR-051, S-051.3, S-051.8, S-051.14,
// S-051.19):
//
//   - while a person can answer, no approval is needed;
//   - in a run nobody can answer, the approval decides — the task's own
//     approved login types, everything else refuses;
//   - an approval whose reference is no longer current (replaced, deleted,
//     tick taken away) refuses: S-051.3 and S-051.14's gate half;
//   - a task a plan created has no approval: S-051.8's gate half;
//   - a helper types no login even when the task's login is approved:
//     S-051.19's gate half (the refusal text itself is the browser pack's
//     M-76 row).
//
// Expected values come from the spec and the gate's contract, never from the
// function.

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/task"
)

// j3TaskStoreWith builds a task store with one task whose approved logins are
// the given references, and returns the store and a taskOf that names it for
// the session the rows use.
func j3TaskStoreWith(t *testing.T, refs ...string) (*task.Store, func(string) (string, error)) {
	t.Helper()
	store := task.New(filepath.Join(t.TempDir(), "tasks"))
	tk := &task.Task{ID: "j3-gate-task", AgentID: "task-agent", WorkspaceID: "ws-j3", Title: "gate", Status: task.StatusNext}
	for _, ref := range refs {
		tk.ApprovedLogins = append(tk.ApprovedLogins, task.ApprovedLogin{Reference: ref, Site: "https://shop.example", Label: "Main account"})
	}
	require.NoError(t, store.Create(tk), "fixture: the task exists")
	return store, func(sessionID string) (string, error) {
		if sessionID == "sess-j3-task" {
			return "j3-gate-task", nil
		}
		return "", nil
	}
}

// TestLoginUseForRun_Gate — the five decisions of the one gate.
func TestLoginUseForRun_Gate(t *testing.T) {
	const ref = "shop.v1"

	t.Run("a_person_who_can_answer_needs_no_approval", func(t *testing.T) {
		store, taskOf := j3TaskStoreWith(t) // no approvals at all
		ctx := WithTranscriptSessionID(context.Background(), "sess-j3-task")
		require.Equal(t, LoginUsable, LoginUseForRun(ctx, store, taskOf, ref),
			"while a person can answer, no approval is needed (spec FR-051)")
	})

	t.Run("nobody_to_ask_and_no_task_store_counts_not_approved", func(t *testing.T) {
		ctx := WithScheduledRun(WithTranscriptSessionID(context.Background(), "sess-j3-task"), true)
		require.Equal(t, LoginNotApproved, LoginUseForRun(ctx, nil, nil, ref),
			"what can't be checked counts as not approved (fail closed)")
	})

	t.Run("nobody_to_ask_and_no_task_on_the_session_counts_not_approved", func(t *testing.T) {
		store, taskOf := j3TaskStoreWith(t, ref)
		ctx := WithScheduledRun(WithTranscriptSessionID(context.Background(), "sess-other"), true)
		require.Equal(t, LoginNotApproved, LoginUseForRun(ctx, store, taskOf, ref),
			"a session that runs no task has no approval")
	})

	t.Run("the_tasks_own_approved_login_is_usable", func(t *testing.T) {
		store, taskOf := j3TaskStoreWith(t, ref)
		ctx := WithScheduledRun(WithTranscriptSessionID(context.Background(), "sess-j3-task"), true)
		require.Equal(t, LoginUsable, LoginUseForRun(ctx, store, taskOf, ref),
			"the task's approved login types in a run nobody can answer (S-051.1's gate)")
	})

	t.Run("a_reference_that_is_no_longer_current_refuses", func(t *testing.T) {
		// S-051.3's gate half (the login was replaced or deleted) and
		// S-051.14's (the tick was taken away): the task's approval list no
		// longer carries the reference, so the gate refuses.
		store, taskOf := j3TaskStoreWith(t) // the approval was taken away
		ctx := WithScheduledRun(WithTranscriptSessionID(context.Background(), "sess-j3-task"), true)
		require.Equal(t, LoginNotApproved, LoginUseForRun(ctx, store, taskOf, ref),
			"the gate reads the task anew on every call: a taken tick refuses")
	})

	t.Run("a_task_a_plan_created_has_no_approval", func(t *testing.T) {
		// S-051.8: a plan creates a task and starts it — no person ticked a
		// login, so the gate refuses.
		store, taskOf := j3TaskStoreWith(t)
		ctx := WithScheduledRun(WithTranscriptSessionID(context.Background(), "sess-j3-task"), true)
		require.Equal(t, LoginNotApproved, LoginUseForRun(ctx, store, taskOf, ref))
	})

	t.Run("a_helper_types_no_login_even_when_approved", func(t *testing.T) {
		// S-051.19: the task's agent started a helper. The helper's session
		// carries no task id (only the task's own session names its task), so
		// the gate answers LoginNotForHelper — the M-76 decision.
		store, taskOf := j3TaskStoreWith(t, ref)
		taskID, err := taskOf("sess-j3-helper")
		require.NoError(t, err, "fixture: the helper's session resolves")
		require.Empty(t, taskID, "fixture: a helper's own session names no task")
		ctx := WithScheduledRun(WithTranscriptSessionID(context.Background(), "sess-j3-helper"), true)
		ctx = WithDelegateSessionID(ctx, "sess-j3-helper")
		require.Equal(t, LoginNotForHelper, LoginUseForRun(ctx, store, taskOf, ref),
			"a helper of a run nobody can answer is refused even with the task's approval")
	})

	t.Run("the_tasks_own_session_in_the_same_run_stays_usable", func(t *testing.T) {
		// S-051.20's gate half: after the helper reports back, the task's OWN
		// agent types — the same decision path, without the delegate marker.
		store, taskOf := j3TaskStoreWith(t, ref)
		ctx := WithScheduledRun(WithTranscriptSessionID(context.Background(), "sess-j3-task"), true)
		require.Equal(t, LoginUsable, LoginUseForRun(ctx, store, taskOf, ref))
	})
}
