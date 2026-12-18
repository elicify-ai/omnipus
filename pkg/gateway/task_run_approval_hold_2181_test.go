package gateway

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// #2181 F-O1D-1 (UAT O1D, CA ruling #cross-team 1583374550576664587): while
// an approval card in a task run's helper tree waits for the person, the
// parent starts NO new goal turns — no tries spent, zero model calls — and
// the run stays live. Approving lets the helper's call run and the run end.
//
// The O1D shape: the parent delegates a helper, the helper's Ask call raises
// the card, and the parent keeps ending its turns with "still waiting" and no
// claim. Before the fix each such turn spent one goal try; with the fake
// model a try takes milliseconds, so the 20 tries ran out at once and the
// executor restarted the run (a new run session).

// holdHoldTime is far longer than 20 tries' worth of turns with this fake
// model (each try is one immediate model call).
const holdHoldTime = 3 * time.Second

const holdStillWaiting = "Still waiting for the helper's approval; nothing to claim yet."

type holdRootProvider struct {
	mu       sync.Mutex
	calls    int
	pending  func() bool
	observed <-chan struct{}
}

func (p *holdRootProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *holdRootProvider) Chat(ctx context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	p.calls++
	n := p.calls
	p.mu.Unlock()
	still := &providers.LLMResponse{Content: holdStillWaiting}
	claim := &providers.LLMResponse{ToolCalls: []providers.ToolCall{l11263Claim()}}
	switch {
	case n == 1:
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{l11263Delegate(l11263Leaf)}}, nil
	case n == 2:
		// The parent's second turn ends only once the helper's card waits:
		// from here on every turn the parent ends is a "still waiting" turn.
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for !p.pending() {
			select {
			case <-tick.C:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return still, nil
	}
	select {
	case <-p.observed:
		return claim, nil
	default:
	}
	if p.pending() {
		return still, nil
	}
	select {
	case <-p.observed:
		return claim, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *holdRootProvider) GetDefaultModel() string { return "test-model" }

func l11263ModelCalls(p *l11263Provider) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.next
}

// holdGoalTriesUsed is the task goal's spent-try counter (the goal record's
// Round, which every spent goal try advances).
func holdGoalTriesUsed(t *testing.T, h *l11263Harness, taskID string) int {
	t.Helper()
	g, err := tools.GoalStoreForTasks(h.api.taskStore).GetByOwner(gen.GoalOwnerKindTask, taskID)
	require.NoError(t, err)
	return g.Round
}

func TestTaskRunApprovalHold2181_WaitingHelperCardSpendsNoTries(t *testing.T) {
	leaf := l11263Script(l11263Write())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Leaf: leaf})
	root := &holdRootProvider{
		pending:  func() bool { return len(h.reg.pendingApprovals()) > 0 },
		observed: leaf.observed,
	}
	inst, ok := h.api.agentLoop.GetRegistry().GetAgent(l11263Agent)
	require.True(t, ok)
	inst.Provider = root

	created := h.createTask(t, "")
	h.startBoard(t, created) // a person's Run now: B4 case (a), the card waits for the person
	runSession := h.awaitTaskRunSession(t, created.Id)
	entry := h.awaitOneAskApprovalFor(t, "write_file")
	require.Eventually(t, func() bool { return root.count() >= 2 }, 10*time.Second, 10*time.Millisecond,
		"SETUP: the parent ends a turn while the helper's card waits")

	// Let the executor settle the turn that just ended, then count.
	time.Sleep(200 * time.Millisecond)
	rootCalls, leafCalls := root.count(), l11263ModelCalls(leaf)
	// Every turn the parent has ended so far ended while the card waited.
	require.Equal(t, 0, holdGoalTriesUsed(t, h, created.Id),
		"F-O1D-1: a turn that ends while the helper's card waits spends no goal try")
	deadline := time.Now().Add(holdHoldTime)
	for time.Now().Before(deadline) {
		require.Equal(t, rootCalls, root.count(),
			"F-O1D-1: while the helper's card waits, the parent starts no new goal turn (zero model calls)")
		require.Equal(t, leafCalls, l11263ModelCalls(leaf), "the waiting helper makes no model call either")
		current, err := h.api.taskStore.Get(created.Id)
		require.NoError(t, err)
		require.Equal(t, task.StatusInProgress, current.Status, "F-O1D-1: the run stays live while the card waits")
		require.Equal(t, runSession, current.SessionID, "F-O1D-1: the run is not restarted in a new session")
		pending := h.reg.pendingApprovals()
		require.Len(t, pending, 1, "the card still waits for the person")
		require.Equal(t, entry.ApprovalID, pending[0].ApprovalID)
		require.Equal(t, 0, holdGoalTriesUsed(t, h, created.Id), "F-O1D-1: no goal try is spent while the card waits")
		time.Sleep(50 * time.Millisecond)
	}

	h.answerApproval(t, entry, ApprovalActionApprove)
	final := h.awaitTaskAnswered(t, created.Id)
	require.Equal(t, runSession, final.SessionID, "the approved run ends in the run it started in")
	data, err := os.ReadFile(filepath.Join(h.workDir, l11263File))
	require.NoError(t, err, "the person's approve lets the helper's write_file run")
	require.Equal(t, l11263Content, string(data))
	require.True(t, strings.HasPrefix(final.Result, "Blocked"), "the run ends through the parent's claim; got %q", final.Result)
	require.Contains(t, final.Result, "write_file approval probe finished")
	require.NotContains(t, final.Result, "within 20 tries", "no try budget ran out")
	// The exact count, derived from the run's own turns: turn 1 (delegate,
	// then "still waiting") ended while the helper's card waited, so it spends
	// no try (F-O1D-1); turn 2 ends through the blocked claim, which spends no
	// try (no Judge call, no attempt). The run therefore used 0 goal tries; a
	// try counted for the waiting, at any point, makes this 1 or more.
	require.Equal(t, 0, holdGoalTriesUsed(t, h, created.Id),
		"F-O1D-1: after Approve the run's goal shows no try spent on the waiting (expected exactly 0)")
}
