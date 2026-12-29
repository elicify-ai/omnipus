package gateway

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// #2181 round 8d, row 2(b) (CA ruling #cross-team 1583405945487368196): a
// person's message that lands while a task run is ending revives the run,
// exactly as a slightly later message does (re-entry follows the root). It is
// never silently swallowed.
//
// The window is real production order, not a seam: completeTaskWithResult
// writes the task's terminal status, then delivers the run's notice upward
// (which asks the main-session resolver whether the recipient is still
// visible), and only then makes the run session's lifecycle terminal. The
// run's turn has already ended. The test's resolver holds that one
// visibility question open while the person's message arrives through the
// real WebSocket intake and the real inbound pump, then lets the run finish.

const runEndPersonText = "Run the approval probe again"

// runEndHoldResolver is taskMainResolver with one hold: the first visibility
// question asked after the task is terminal waits until release is closed.
// Questions asked while the run is still going (the run-start recipient
// capture) pass straight through.
type runEndHoldResolver struct {
	inner   taskMainResolver
	api     *restAPI
	mu      sync.Mutex
	taskID  string
	held    bool
	entered chan struct{}
	release chan struct{}
}

func (r *runEndHoldResolver) EligibleMain(workspaceID, agentID string) (string, bool, error) {
	r.mu.Lock()
	id := r.taskID
	hold := false
	if id != "" && !r.held {
		if cur, err := r.api.taskStore.Get(id); err == nil && task.IsTerminal(cur.Status) {
			r.held = true
			hold = true
		}
	}
	r.mu.Unlock()
	if hold {
		close(r.entered)
		<-r.release
	}
	return r.inner.EligibleMain(workspaceID, agentID)
}

func TestTaskRunEnd2181_PersonMessageWhileRunEnds_RunIsRevived(t *testing.T) {
	readLog := runEndLogFile(t)
	initial := l11263Script(l11263Claim())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: initial})
	res := &runEndHoldResolver{
		inner: taskMainResolver{api: h.api}, api: h.api,
		entered: make(chan struct{}), release: make(chan struct{}),
	}
	released := false
	releaseOnce := func() {
		if !released {
			released = true
			close(res.release)
		}
	}
	t.Cleanup(releaseOnce)
	h.api.taskExecutor.SetMainSessionResolver(res)

	created := h.createCheckedTask2305(t)
	res.mu.Lock()
	res.taskID = created.Id
	res.mu.Unlock()
	h.startBoard(t, created)
	runSession := h.awaitTaskRunSession(t, created.Id)

	select {
	case <-res.entered:
	case <-time.After(15 * time.Second):
		t.Fatal("SETUP: the run never reached its ending (terminal task, notice delivery)")
	}
	cur, err := h.api.taskStore.Get(created.Id)
	require.NoError(t, err)
	require.True(t, task.IsTerminal(cur.Status), "SETUP: the task is already terminal inside the window")
	rec, err := h.api.agentLoop.GetSessionLifecycleStore().Load(runSession)
	require.NoError(t, err)
	require.False(t, rec.Terminal(), "SETUP: the run session's lifecycle is not terminal yet inside the window")
	require.Nil(t, h.api.agentLoop.GetActiveTurnHookForSession(runSession), "SETUP: the run's turn has already ended")

	probe := l11263Script(l11263Write())
	inst, ok := h.api.agentLoop.GetRegistry().GetAgent(l11263Agent)
	require.True(t, ok)
	inst.Provider = probe
	h.startPump(t)
	h.reenter(t, "human", runSession, l11263Agent)

	personRow := -1
	require.Eventually(t, func() bool {
		entries, rerr := h.api.agentLoop.GetSessionStore().ReadTranscript(runSession)
		if rerr != nil {
			return false
		}
		for i, e := range entries {
			if e.Role == "user" && strings.Contains(e.Content, runEndPersonText) {
				personRow = i
				return true
			}
		}
		return false
	}, 10*time.Second, 10*time.Millisecond, "SETUP: the person's message is saved in the run chat")
	// Give the inbound pump time to take the message while the run is still
	// ending (the race window the row is about), then let the run finish.
	time.Sleep(500 * time.Millisecond)
	releaseOnce()

	// CA (#cross-team 1583405945487368196): the message revives the run,
	// exactly as a slightly later message does (re-entry follows the root):
	// the probe's ask-policy write raises its card in the run chat.
	var entry *approvalEntry
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if pending := h.reg.pendingApprovals(); len(pending) > 0 {
			entry = pending[0]
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if entry == nil {
		probe.mu.Lock()
		calls := probe.next
		probe.mu.Unlock()
		entries, _ := h.api.agentLoop.GetSessionStore().ReadTranscript(runSession)
		after := make([]string, 0, len(entries)-(personRow+1))
		for _, e := range entries[personRow+1:] {
			after = append(after, fmt.Sprintf("%s: %.120s", e.Role, e.Content))
		}
		t.Fatalf("2(b): the person's message sent while the run was ending was swallowed: the run was not revived "+
			"(model calls %d, no card) and nothing followed the person's row (entries after it: %v)", calls, after)
	}
	h.requireApprovalFrameTargets(t, entry, runSession,
		"2(b): the revived turn asks in the run chat the person wrote in")
	h.requireOneApprovalEntryTotal(t)
	// CHECK F1: the revive came from the hand-on of the queued message (the
	// window was hit), not from the message's own later revive path.
	require.Contains(t, readLog(), runEndRevivedLog,
		"2(b): the message was taken inside the ending window and handed on by the run's end")
}
