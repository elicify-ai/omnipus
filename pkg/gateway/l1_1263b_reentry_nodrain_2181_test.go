package gateway

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/task"
)

// awaitTaskNoDrain is awaitTask without the TaskExecutor.Drain call
// (CA-ordered harness change, CA 07:40Z). Drain closes the executor's intake
// for good, so a later revive of the finished run session (a person's
// re-entry) is refused with ErrExecutorDraining before any turn can run.
// Only TestL11263B_Reentry_PersonIntoBoardRoot_AsksOnce_InRunChat uses it;
// awaitTask and every other caller are unchanged. The checks are awaitTask's
// own: no approval while the first run settles, and none pending after.
func (h *l11263Harness) awaitTaskNoDrain(t *testing.T, id string) *task.Task {
	t.Helper()
	deadline := time.NewTimer(15 * time.Second) // deadlock guard, never an absence oracle
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		h.forbidPrompt(t)
		current, err := h.api.taskStore.Get(id)
		require.NoError(t, err)
		if task.IsTerminal(current.Status) {
			h.requireNoApprovals(t)
			return current
		}
		select {
		case <-tick.C:
		case <-deadline.C:
			t.Fatalf("task did not settle; status=%s; no approval observed (inconclusive harness/dispatch failure, not no-prompt RED)", current.Status)
		}
	}
}
