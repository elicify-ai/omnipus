// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"fmt"
	"testing"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/goal"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// TestA4Guard2181_MetAndClearedGoalsNeverGetTheBlockedTaskLine pins the #2181 A4
// requirement (fix brief 2026-12-10, gate item: "Task-owned met/cleared goal
// must not produce stopped/Blocked, including misleading terminal-reason
// input"). Oracle: the CA-ruled line `Routine "<name>" stopped: Blocked:
// <reason>` (A4 test above) may be produced ONLY for a goal that did not end
// met or cleared. A goal that ended met (the work was done) or cleared (the
// person stopped it) must not be told to the owner as "stopped: Blocked", even
// when its recorded terminal reason carries a "Blocked: ..." text. A goal in
// any other state with the same blocked task still gets the ruled line.
func TestA4Guard2181_MetAndClearedGoalsNeverGetTheBlockedTaskLine(t *testing.T) {
	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	const reason = "the supplier portal is down"
	tk := &task.Task{
		Title: "Routine: renewal-burn-sweep", Prompt: "audit renewals", Action: task.ActionLLM,
		Status: task.StatusNext, AgentID: "native-agent", WorkspaceID: "default",
	}
	if err := al.taskStore.Create(tk); err != nil {
		t.Fatalf("BLOCKED: create task: %v", err)
	}
	const status = task.StatusFailed
	ended := func(state generated.GoalState) *goal.Goal {
		return &goal.Goal{
			State:          state,
			OwnerID:        tk.ID,
			TerminalReason: fmt.Sprintf("owning task reached %s: Blocked: %s", status, reason),
		}
	}
	for _, state := range []generated.GoalState{generated.GoalStateMet, generated.GoalStateCleared} {
		t.Run(string(state), func(t *testing.T) {
			if line, ok := al.blockedTaskOutcomeLine(ended(state), status); ok || line != "" {
				t.Errorf("a %s goal got the blocked-task line %q (ok=%v); it must get none", state, line, ok)
			}
		})
	}
	t.Run("exhausted_still_gets_the_ruled_line", func(t *testing.T) {
		want := fmt.Sprintf("Routine %q stopped: Blocked: %s", "renewal-burn-sweep", reason)
		line, ok := al.blockedTaskOutcomeLine(ended(generated.GoalStateExhausted), status)
		if !ok || line != want {
			t.Errorf("an exhausted goal with a blocked task gave %q (ok=%v), want exactly %q", line, ok, want)
		}
	})
}
