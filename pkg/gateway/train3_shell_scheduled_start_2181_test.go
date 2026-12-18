package gateway

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// startScheduled starts the task the way the scheduler does: the real
// dispatch entry TaskExecutor.ExecuteTask, which records RunKindScheduled
// itself (task_executor.go::ExecuteTask). The kind is pinned here, never
// faked by the test. Since #2181 B4 a scheduled task run is the case (c) root
// nobody can be asked in (spec US-4 row T1), so the three Train3Fix1 Auto
// shell refusal tests start this way (CA-ordered start change, CA 06:55Z;
// their refusal assertions are unchanged).
func (h *l11263Harness) startScheduled(t *testing.T, created gen.Task) {
	t.Helper()
	require.NoError(t, h.api.taskExecutor.ExecuteTask(context.Background(), created.Id, nil),
		"the scheduler dispatch entry must accept the task")
	var kinds []task.RunKind
	require.Eventually(t, func() bool {
		runs, err := h.api.taskStore.ListRuns(created.Id)
		if err != nil || len(runs) == 0 {
			return false
		}
		kinds = kinds[:0]
		for _, r := range runs {
			kinds = append(kinds, r.Kind)
		}
		return true
	}, 10*time.Second, 10*time.Millisecond, "the scheduled dispatch must open its run record")
	require.Equal(t, []task.RunKind{task.RunKindScheduled}, kinds,
		"a scheduled start records exactly one run, of kind scheduled (spec US-4 row T1)")
}
