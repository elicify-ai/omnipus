package agent

// L4 O6/O4 oracles: CA Q-A 7 Dec 12:42Z and lock clarification 13:12Z,
// /workspace/omnipus-coordination/decisions/2026-12-06-ca-l4-redirect-ends-task-goal.md.
// A waiter retires only its own id, and no held task ends while a mark remains.
// O4 sensitivity is measured by l4-gaps2: N=3 separate M04 -race processes;
// catches/3 is OPEN before that job. Even 3/3 means "caught in 3 of 3 runs",
// not "reliable". If fewer than 3/3, report "cannot be tested reliably" and
// leave O4 OPEN. This stress does not test the accepted store-write window.

import (
	"fmt"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

func l4SurvivorMarkIDs(te *TaskExecutor, sid string) []uint64 {
	redirectStopsMu.Lock()
	defer redirectStopsMu.Unlock()
	ids := make([]uint64, 0, len(redirectStops[redirectStopKey{te: te, sessionID: sid}]))
	for _, mark := range redirectStops[redirectStopKey{te: te, sessionID: sid}] {
		ids = append(ids, mark.id)
	}
	return ids
}

func TestL4OwnMark_ReviveAndAnswerHandoffRetireOnlyTheirOwnID(t *testing.T) {
	te := &TaskExecutor{}
	const sid, generation = "l4-own-id-session", 7 // generation is fixture identity, not a product limit
	id1, id2 := te.markRedirectStop(sid), te.markRedirectStop(sid)
	t.Cleanup(func() {
		te.dropRedirectAnswer(sid, generation)
		te.endRedirectStop(sid, id1)
		te.endRedirectStop(sid, id2)
	})
	require.NotZero(t, id1, "O6 arrange: a real mark has an ownership id")
	require.NotEqual(t, id1, id2, "O6 / Q-A: distinct redirects have distinct ownership ids")
	require.Equal(t, []uint64{id1, id2}, l4SurvivorMarkIDs(te, sid), "O6 arrange: exactly the two pending marks")

	// The handoff is held before revival retires id1, as in the actual revive.
	te.holdRedirectAnswer(sid, generation, id1)
	te.redirectRevived(sid, id1)
	require.Equal(t, []uint64{id2}, l4SurvivorMarkIDs(te, sid),
		"O6 / CA Q-A: redirectRevived must retire id1 only; id2 remains pending")
	answer := te.takeRedirectAnswer(sid, generation)
	require.NotNil(t, answer, "O6 / Q-A: the answering dispatch retains its own held handoff")
	require.Equal(t, id1, answer.id, "O6 / Q-A: the handoff belongs to id1, never the second redirect")
	require.Equal(t, []uint64{id2}, l4SurvivorMarkIDs(te, sid),
		"O6 / CA Q-A: taking id1's answer must not restore id1 or retire id2")
	require.Nil(t, te.takeRedirectAnswer(sid, generation), "O6: that generation's handoff is consumed exactly once")
	te.endRedirectStop(sid, id1) // the first waiter's later deferred cleanup
	require.Equal(t, []uint64{id2}, l4SurvivorMarkIDs(te, sid), "O6 / Q-A: completed first waiter leaves the second mark intact")
	te.endRedirectStop(sid, id2)
	redirectStopsMu.Lock()
	_, remains := redirectStops[redirectStopKey{te: te, sessionID: sid}]
	redirectStopsMu.Unlock()
	require.Equal(t, false, remains, "O6: no pending mark means no session map entry, not an empty retained slice")
}

func TestL4PendingMarks_ConcurrentMarkAndEndKeepTheHeldTaskPending(t *testing.T) {
	al, tk, sid, anchor, _, _ := l4OrderHeldTask(t)
	te := al.taskExecutor
	// The anchor is an ACTUAL held Stop, and stays pending until fixture cleanup.
	// Every ephemeral mark is made held at the fixture boundary, under the same
	// lock, so its real endRedirectStop reaches the pending-mark end decision.
	const goroutines, rounds = 16, 128 // bounded contention workload; not a product threshold
	start := make(chan struct{})
	failures := make(chan error, goroutines)
	var joined sync.WaitGroup
	for worker := 0; worker < goroutines; worker++ {
		joined.Add(1)
		go func(worker int) {
			defer joined.Done()
			<-start
			for round := 0; round < rounds; round++ {
				id := te.markRedirectStop(sid)
				redirectStopsMu.Lock()
				mark := redirectMarkLocked(redirectStopKey{te: te, sessionID: sid}, id)
				if mark != nil {
					mark.held, mark.taskID, mark.reason = true, tk.ID, "Stopped: L4 concurrent held-mark fixture"
				}
				redirectStopsMu.Unlock()
				if mark == nil {
					failures <- fmt.Errorf("O4 worker %d round %d: own newly set mark %d disappeared", worker, round, id)
					return
				}
				// No channel orders this end against ANY other worker's next mark.
				te.endRedirectStop(sid, id)
				current, err := al.taskStore.Get(tk.ID)
				if err != nil {
					failures <- fmt.Errorf("O4 worker %d round %d: read held task: %w", worker, round, err)
					return
				}
				if current.Status != task.StatusInProgress {
					failures <- fmt.Errorf("O4 / CA Q-A worker %d round %d: pending anchor %d, want task in_progress, got %s", worker, round, anchor, current.Status)
					return
				}
			}
		}(worker)
	}
	close(start)
	joined.Wait()
	close(failures)
	observed := []string{}
	for err := range failures {
		observed = append(observed, err.Error())
	}
	require.Equal(t, []string{}, observed, "O4 / CA Q-A: no task ends while the held anchor mark is still pending")
	require.Equal(t, []uint64{anchor}, l4SurvivorMarkIDs(te, sid),
		"O4 / CA Q-A: all concurrent owners removed only their own marks; the held anchor alone remains")
	current, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err, "O4: final real task-store read")
	require.Equal(t, task.StatusInProgress, current.Status, "O4 / CA Q-A: pending anchor still owns the live held task")
	require.Equal(t, 0, ho3GoalOutcomeCount(t, al, sid), "O4 / CA Q-A: no goal ending while any redirect is pending")
	t.Logf("O4 workload completed: goroutines=%d rounds=%d mark/end pairs=%d; pending ids=[anchor]; M04 sensitivity is measured separately over N=3 processes", goroutines, rounds, goroutines*rounds)
}
