// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Helpers extracted unchanged from the v12 legacy-task-attendance patch so the
// card-owned attendance_2181_test.go wins as order 21 requires.

package agent

import (
	"encoding/json"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

// requireFinishedTaskHandBack2305 keeps these controls specific to system
// wakes of a finished task; the active checked task has its own test.
func requireFinishedTaskHandBack2305(t *testing.T, f *att2181Fixture, taskID string) {
	t.Helper()
	stored, err := f.tasks.Get(taskID)
	require.NoError(t, err)
	require.Equal(t, task.StatusDone, stored.Status, "the task is finished when the system hands back")
}

func requireCheckedAgentTask2305(t *testing.T, tk *task.Task) {
	t.Helper()
	raw, err := json.Marshal(tk)
	require.NoError(t, err)
	var fields map[string]any
	require.NoError(t, json.Unmarshal(raw, &fields))
	if _, present := fields["ask_before_approval_steps"]; !present {
		t.Fatal("BLOCKED: stored ask_before_approval_steps not implemented — required by #2305 §3, FR-012")
	}
	require.Equal(t, true, fields["ask_before_approval_steps"])
}
