// Ordering rows for the rule that a person's Stop and /clear both end this
// chat's checklist: a late checklist update of the stopped turn leaves nothing
// open, and a /clear that fails after its preparatory Stop closes nothing.

package agent

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/memory"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// sccStopCleanupWaitsForChatLock reports whether a goroutine running a Stop's
// checklist cleanup is blocked on the chat's checklist write lock.
func sccStopCleanupWaitsForChatLock() bool {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	for _, g := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(g, "sync.(*Mutex).Lock") &&
			strings.Contains(g, "pkg/tools.lockScratchpadWrites") &&
			strings.Contains(g, "closeStoppedScratchpads") {
			return true
		}
	}
	return false
}

// A set_todos call of the old turn has read "not stopped" and has not gone
// further when the person's Stop arrives. The call stays parked until the
// Stop's cleanup has either finished or is witnessed waiting behind the call
// for the chat's write lock. In both orders the stopped chat must end without
// an open checklist.
func TestStopClearChecklist_Order_LateCallCannotOutliveStopCleanup(t *testing.T) {
	const (
		goal = "scc order late goal 9a1a"
		item = "scc order late step 9a1b"
	)
	prov := newSccBlockingFirstProvider()
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()

	turnDone := make(chan error, 1)
	go func() {
		_, _, err := env.al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(sid, "start the work"))
		turnDone <- err
	}()
	sccAwaitEntered(t, prov)
	ts, ok := env.al.activeTurnForCancel(sid, CancelScope{SessionID: sid, TurnOnly: true}).(*turnState)
	require.True(t, ok, "SETUP: the chat must have a live turn")

	inst, ok := env.al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok)
	tool, ok := inst.Tools.Get("set_todos")
	require.True(t, ok, "SETUP: the production set_todos tool must be registered")

	checked := make(chan bool, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseCall := func() { releaseOnce.Do(func() { close(release) }) }
	var gated atomic.Bool
	// The answer is the turn's own live flag, read before the call parks.
	canceled := func() bool {
		answer := ts.cancelFired.Load()
		if gated.CompareAndSwap(false, true) {
			checked <- answer
			<-release
		}
		return answer
	}

	ctx := tools.WithAgentID(context.Background(), testDefaultAgentID)
	ctx = tools.WithWorkspaceID(ctx, "default")
	ctx = tools.WithTranscriptSessionID(ctx, sid)
	ctx = tools.WithScratchpadTurnCanceled(ctx, canceled)
	callDone := make(chan struct{})
	go func() {
		defer close(callDone)
		tool.Execute(ctx, map[string]any{
			"outcome": goal,
			"todos": []any{map[string]any{
				"text":        item,
				"active_form": "Working on " + item,
				"status":      "in_progress",
			}},
		})
	}()
	t.Cleanup(func() {
		releaseCall()
		select {
		case <-callDone:
		case <-time.After(10 * time.Second):
			t.Error("the parked set_todos call did not end")
		}
	})

	select {
	case answer := <-checked:
		require.False(t, answer, "SETUP: the call must read the turn as not stopped before the Stop")
	case <-time.After(10 * time.Second):
		t.Fatal("SETUP: the set_todos call never reached its cancellation check")
	}

	var res StopResult
	var stopErr error
	stopDone := make(chan struct{})
	go func() {
		defer close(stopDone)
		res, stopErr = env.al.StopSession(context.Background(), sccHumanStop(sid, false))
	}()

	deadline := time.Now().Add(10 * time.Second)
	for witnessed := false; !witnessed; {
		select {
		case <-stopDone:
			t.Log("order: the Stop's cleanup finished before the old call went on")
			witnessed = true
		default:
			if sccStopCleanupWaitsForChatLock() {
				t.Log("order: the Stop's cleanup is waiting behind the old call for the chat lock")
				witnessed = true
			} else {
				require.True(t, time.Now().Before(deadline), "SETUP: the Stop neither finished nor reached the chat lock")
				time.Sleep(5 * time.Millisecond)
			}
		}
	}
	require.True(t, ts.cancelFired.Load(), "SETUP: the person's Stop must have claimed the old turn")
	releaseCall()

	select {
	case <-callDone:
	case <-time.After(10 * time.Second):
		t.Fatal("the old set_todos call did not end")
	}
	select {
	case <-stopDone:
	case <-time.After(10 * time.Second):
		t.Fatal("the Stop did not return")
	}
	require.NoError(t, stopErr, "a person's Stop must be accepted")
	require.NoError(t, res.RootErr)
	require.True(t, res.rootStopAccepted(sid), "the Stop must be accepted for the requested chat")
	turnErr := sccWaitTurnDone(t, turnDone, "the stopped turn to finish")
	sccRequireTurnCanceled(t, turnErr, "person Stop")
	sccWaitNoActiveTurn(t, env.al, sid)

	require.Empty(t, sccOpenScratchpadCards(t, env.al, testDefaultAgentID, sid),
		"the stopped chat must have no open checklist card after the Stop and the old call")
	require.Empty(t, env.al.buildScratchpadNote(testDefaultAgentID, sid))
	resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "carry on", "next message after the Stop")
	require.Equal(t, "scc ok", resp)
	sccRequireNoteAbsent(t, req, goal, "next message after the Stop")
}

// sccCountedFailingStore counts the failed window commits, so the row can show
// that the injected save failure was reached.
type sccCountedFailingStore struct {
	*sccFailingCommitStore
	hits atomic.Int32
}

func (s *sccCountedFailingStore) CommitWindow(
	ctx context.Context,
	key string,
	before, after memory.WindowState,
) error {
	s.hits.Add(1)
	return s.sccFailingCommitStore.CommitWindow(ctx, key, before, after)
}

// /clear typed while the agent works: the preparatory Stop is accepted, then
// the clear fails when it is saved. The checklist stays exactly as it was.
func TestStopClearChecklist_Order_FailedBusyClearKeepsChecklist(t *testing.T) {
	const (
		goal = "scc order clear goal 9b1a"
		item = "scc order clear step 9b1b"
	)
	prov := newSccBlockingFirstProvider()
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	card := env.seedScratchpadCard(testDefaultAgentID, sid, goal, item)
	beforeCard := *card
	noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	require.NotEmpty(t, noteBefore)

	inst, ok := env.al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok)
	orig := inst.Sessions
	failing := &sccCountedFailingStore{sccFailingCommitStore: &sccFailingCommitStore{
		UnifiedStore: env.al.GetSessionStore(),
		err:          errors.New("simulated clear failure"),
	}}
	inst.Sessions = failing
	// Registered before the worker's cleanup, so it runs after the worker ended.
	t.Cleanup(func() { inst.Sessions = orig })

	w := newSessionWorker("agent:"+testDefaultAgentID+":session:"+sid, env.al, func() {})
	go w.runLoop()
	replies := make(chan string, 64)
	stopDrain := make(chan struct{})
	drainDone := make(chan struct{})
	go func() {
		defer close(drainDone)
		for {
			select {
			case m := <-env.al.bus.OutboundChan():
				select {
				case replies <- m.Content:
				default:
				}
			case <-stopDrain:
				return
			}
		}
	}()
	t.Cleanup(func() {
		w.cancel()
		select {
		case <-w.done:
		case <-time.After(10 * time.Second):
			t.Error("the session worker did not end")
		}
		close(stopDrain)
		<-drainDone
	})

	require.True(t, w.enqueue(sccHumanMessage(sid, "start the work")))
	sccAwaitEntered(t, prov)
	sccRequireRequestCarriesExactNote(t, prov.requestNumber(t, 1), noteBefore, "running turn before /clear")
	ts, ok := env.al.activeTurnForCancel(sid, CancelScope{SessionID: sid, TurnOnly: true}).(*turnState)
	require.True(t, ok, "SETUP: the chat must have a live turn")
	require.False(t, ts.cancelFired.Load(), "SETUP: the turn must not be stopped before /clear")

	require.NoError(t, env.al.GetSessionStore().AppendTranscriptStrict(sid, session.TranscriptEntry{
		ID:      "scc-order-clear-row",
		Role:    "user",
		Content: "/clear",
		AgentID: testDefaultAgentID,
	}))
	clearMsg := sccHumanMessage(sid, "/clear")
	clearMsg.TranscriptEntryID = "scc-order-clear-row"
	require.True(t, w.enqueue(clearMsg))

	var seen []string
	waitUntilClear(t, "the failed /clear to be reported and the worker to settle", 15*time.Second, func() bool {
		select {
		case reply := <-replies:
			seen = append(seen, reply)
		default:
		}
		return strings.Contains(strings.Join(seen, "\n"), "simulated clear failure") && !w.inTurn.Load()
	})
	require.True(t, ts.cancelFired.Load(), "the preparatory Stop must have been accepted for the running turn")
	require.Positive(t, failing.hits.Load(), "SETUP: the injected save failure must have been reached")
	require.Equal(t, 1, prov.callCount(), "the failed /clear must not issue a model request")
	require.Zero(t, sccClearMarkerCount(t, env.al, sid), "a failed /clear must not append a clear marker")

	sccRequireCardUnchanged(t, env.al, beforeCard,
		"a failed /clear must leave the checklist card exactly open")
	require.Equal(t, noteBefore, env.al.buildScratchpadNote(testDefaultAgentID, sid),
		"a failed /clear must leave the checklist note text exactly unchanged")

	require.True(t, w.enqueue(sccHumanMessage(sid, "carry on")))
	waitUntilClear(t, "the message after the failed /clear to reach the model", 15*time.Second, func() bool {
		return prov.callCount() >= 2 && !w.inTurn.Load()
	})
	require.Equal(t, 2, prov.callCount(), "the next message must issue exactly one new model request")
	sccRequireRequestCarriesExactNote(t, prov.requestNumber(t, 2), noteBefore, "next message after the failed /clear")
}
