package agent

// B6–B9 (#2486): exits, terminal receipts, sibling faults, saving guards and
// browser_steps barriers. Expected values come from
// docs/internal/specs/2486-tool-calls-together.md, sections "Exits and terminal
// receipts" and "Saving", and BDD rows B6–B9. Real tools, real dispatch,
// policy, receipts, transcript saving and replay; only the model answer and
// the HTTP server outside the machine are scripted.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// ---------------------------------------------------------------------------
// Event capture for exits (start, end, error and turn end in one ordered list)
// ---------------------------------------------------------------------------

type togetherExitEvent struct {
	kind       EventKind
	id         string
	tool       string
	result     string
	isError    bool
	cancelled  bool
	errPayload ErrorPayload
	turnStatus TurnEndStatus
}

type togetherExitCapture struct {
	mu     sync.Mutex
	events []togetherExitEvent
	notify chan struct{}
}

func newTogetherExitCapture(t *testing.T, al *AgentLoop) *togetherExitCapture {
	t.Helper()
	c := &togetherExitCapture{notify: make(chan struct{}, 1)}
	al.SetEventSyncTap(func(evt Event) {
		var row togetherExitEvent
		row.kind = evt.Kind
		switch p := evt.Payload.(type) {
		case ToolExecStartPayload:
			row.id, row.tool = string(p.ToolCallID), p.Tool
		case ToolExecEndPayload:
			row.id, row.tool, row.result = string(p.ToolCallID), p.Tool, p.Result
			row.isError, row.cancelled = p.IsError, p.Cancelled
		case ErrorPayload:
			row.errPayload = p
		case TurnEndPayload:
			row.turnStatus = p.Status
		}
		c.mu.Lock()
		c.events = append(c.events, row)
		c.mu.Unlock()
		select {
		case c.notify <- struct{}{}:
		default:
		}
	})
	t.Cleanup(func() { al.SetEventSyncTap(nil) })
	return c
}

func (c *togetherExitCapture) snapshot() []togetherExitEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]togetherExitEvent(nil), c.events...)
}

func (c *togetherExitCapture) waitFor(t *testing.T, what string, pred func(togetherExitEvent) bool, timeout time.Duration) togetherExitEvent {
	t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		for _, e := range c.snapshot() {
			if pred(e) {
				return e
			}
		}
		select {
		case <-c.notify:
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s; events: %s", what, togetherExitEventsString(c.snapshot()))
		}
	}
}

func (c *togetherExitCapture) has(kind EventKind, id string) bool {
	for _, e := range c.snapshot() {
		if e.kind == kind && e.id == id {
			return true
		}
	}
	return false
}

func togetherExitIndex(events []togetherExitEvent, kind EventKind, id string) int {
	for i, e := range events {
		if e.kind == kind && e.id == id {
			return i
		}
	}
	return -1
}

func togetherExitCount(events []togetherExitEvent, kind EventKind, id string) int {
	n := 0
	for _, e := range events {
		if e.kind == kind && e.id == id {
			n++
		}
	}
	return n
}

func togetherExitEventsString(events []togetherExitEvent) string {
	parts := make([]string, 0, len(events))
	for _, e := range events {
		switch e.kind {
		case EventKindToolExecStart:
			parts = append(parts, "start:"+e.id)
		case EventKindToolExecEnd:
			parts = append(parts, "end:"+e.id)
		case EventKindError:
			parts = append(parts, "error:"+e.errPayload.Stage)
		case EventKindTurnEnd:
			parts = append(parts, "turn-end:"+string(e.turnStatus))
		default:
			parts = append(parts, e.kind.String())
		}
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// ---------------------------------------------------------------------------
// HTTP gate server and transcript blocker for these rows
// ---------------------------------------------------------------------------

// togetherFetchGateServer serves each path through the gate. A path listed in
// ignoreCancel waits only for its release channel, so a hard cut cannot end
// the body — that is the stuck body the exit rows need. A path mapped to an
// empty marker closes the connection without a response after its release, so
// the real fetch body returns its own request error.
func togetherFetchGateServer(t *testing.T, gate *togetherGate, markers map[string]string, ignoreCancel map[string]bool) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	for path, marker := range markers {
		p, m := path, marker
		mux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) {
			gate.arrive(p)
			defer gate.leave(p)
			if ignoreCancel[p] {
				<-gate.release[p]
			} else {
				gate.holdContext(r.Context(), p)
			}
			if m == "" {
				if hj, ok := w.(http.Hijacker); ok {
					if conn, _, err := hj.Hijack(); err == nil {
						_ = conn.Close()
					}
				}
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = io.WriteString(w, m)
		})
	}
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

// togetherBlockTranscript replaces the session transcript file with a
// directory so every write against it fails, preserving the real bytes by
// rename and restoring them in cleanup. It works whether or not a transcript
// file existed yet.
func togetherBlockTranscript(t *testing.T, store *session.UnifiedStore, sid string) (string, func()) {
	t.Helper()
	// The obstruction is meant to fail the next write. An earlier write that
	// is still waiting for its confirmation would be refused by it as well.
	ctx, cancel := context.WithTimeout(context.Background(), togetherSettleWait)
	defer cancel()
	require.NoError(t, store.WaitSaved(ctx, sid), "SETUP: the earlier writes are confirmed before the obstruction")
	path := filepath.Join(store.BaseDir(), sid, "transcript.jsonl")
	backupDir := t.TempDir()
	backup := filepath.Join(backupDir, "saved-transcript")
	existed := true
	if err := os.Rename(path, backup); err != nil {
		existed = false
	}
	require.NoError(t, os.Mkdir(path, 0o700))
	var once sync.Once
	restore := func() {
		once.Do(func() {
			require.NoError(t, os.Rename(path, filepath.Join(backupDir, "blocked-directory")))
			if existed {
				require.NoError(t, os.Rename(backup, path))
			}
		})
	}
	t.Cleanup(restore)
	return path, restore
}

func togetherWaitError(t *testing.T, c *togetherExitCapture, stage string, timeout time.Duration) ErrorPayload {
	t.Helper()
	e := c.waitFor(t, "visible save error with stage "+stage, func(ev togetherExitEvent) bool {
		return ev.kind == EventKindError && ev.errPayload.Stage == stage
	}, timeout)
	return e.errPayload
}

func togetherSavedCallCounts(t *testing.T, store *session.UnifiedStore, sid string) map[string]int {
	t.Helper()
	calls, err := readTogetherToolCalls(store, sid)
	require.NoError(t, err, "saved transcript must be readable")
	counts := map[string]int{}
	for _, c := range calls {
		counts[string(c.ID)]++
	}
	return counts
}

func togetherSavedStatus(t *testing.T, store *session.UnifiedStore, sid, id string) (string, int) {
	t.Helper()
	calls, err := readTogetherToolCalls(store, sid)
	require.NoError(t, err, "saved transcript must be readable")
	var statuses []string
	for _, c := range calls {
		if string(c.ID) == id {
			statuses = append(statuses, c.Status)
		}
	}
	if len(statuses) == 0 {
		return "", 0
	}
	return statuses[len(statuses)-1], len(statuses)
}

func togetherIDInList(id string, ids []string) bool {
	for _, candidate := range ids {
		if id == candidate {
			return true
		}
	}
	return false
}

// togetherAssertOrderedSuccessCalls asserts that each named call has exactly
// one saved record, settled as success, in reply order (spec Exits and
// terminal receipts: one saved end per started ID, updated in place).
func togetherAssertOrderedSuccessCalls(t *testing.T, calls []session.ToolCall, what string, ids ...string) {
	t.Helper()
	counts := map[string]int{}
	var order []string
	for _, c := range calls {
		id := string(c.ID)
		if !togetherIDInList(id, ids) {
			continue
		}
		counts[id]++
		order = append(order, id)
		assert.Equal(t, "success", c.Status, "%s: saved call %s must settle as success", what, id)
	}
	for _, id := range ids {
		assert.Equal(t, 1, counts[id], "%s: saved transcript must hold exactly one record for started call %s", what, id)
	}
	assert.Equal(t, ids, order, "%s: saved started calls keep reply order", what)
}

func togetherAssertSavedOrderedSuccess(t *testing.T, store *session.UnifiedStore, sid, what string, ids ...string) {
	t.Helper()
	calls, err := readTogetherToolCalls(store, sid)
	require.NoError(t, err, "saved transcript must be readable")
	togetherAssertOrderedSuccessCalls(t, calls, what, ids...)
}

// togetherAssertUntouchedCall checks the spec rule for an untouched position:
// no body and no started-call end, with at most one non-started refusal/skip
// record where required.
func togetherAssertUntouchedCall(t *testing.T, evCap *togetherExitCapture, store *session.UnifiedStore, sid, id, what string) {
	t.Helper()
	events := evCap.snapshot()
	assert.Zero(t, togetherExitCount(events, EventKindToolExecStart, id),
		"%s: untouched call %s must not show a start; events: %s", what, id, togetherExitEventsString(events))
	assert.Zero(t, togetherExitCount(events, EventKindToolExecEnd, id),
		"%s: untouched call %s must have no started-call end; events: %s", what, id, togetherExitEventsString(events))
	status, count := togetherSavedStatus(t, store, sid, id)
	assert.LessOrEqual(t, count, 1, "%s: untouched call %s has at most one non-started refusal/skip record", what, id)
	if count > 0 {
		switch status {
		case "success", "error", "cancelled", "running", "interrupted":
			t.Errorf("%s: untouched call %s must not save started status %q (no body or started-call end; spec Exits and terminal receipts)", what, id, status)
		}
	}
}

// ---------------------------------------------------------------------------
// B6 — new message or polite Stop while two bodies meet (RED)
// ---------------------------------------------------------------------------

// TestToolCallsTogether_SteerAndPoliteStop covers B6: two admitted bodies
// meet, a new message or polite Stop arrives, no new body starts, admitted
// results settle, reserved-only slots close, steering resumes after
// settlement, and Stop completes only after the last tool end.
func TestToolCallsTogether_SteerAndPoliteStop(t *testing.T) {
	t.Run("a new message skips reserved slots and resumes after settlement", func(t *testing.T) {
		togetherSteerOrPoliteStop(t, false)
	})
	t.Run("a polite Stop closes reserved slots and ends after the last tool end", func(t *testing.T) {
		togetherSteerOrPoliteStop(t, true)
	})
}

func togetherSteerOrPoliteStop(t *testing.T, stop bool) {
	stopTest := stop
	if stopTest {
		lateHardCut(t)
	}
	const (
		callA     = "exit-b6-a"
		callB     = "exit-b6-b"
		callC     = "exit-b6-c"
		pathA     = "/b6-a"
		pathB     = "/b6-b"
		markerA   = "B6-BODY-A-2486"
		markerB   = "B6-BODY-B-2486"
		steerText = "TOGETHER-B6-NEW-MESSAGE-2486"
	)
	gate := newTogetherGate(pathA, pathB)
	server := togetherFetchGateServer(t, gate, map[string]string{pathA: markerA, pathB: markerB}, nil)
	// Registered after the server cleanup so a failed assertion releases the
	// held handlers before the server closes (cleanup runs last-in first-out).
	t.Cleanup(gate.releaseAll)

	probe := newTogetherProbeTool("together_b6_ordered_2486", nil)
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(callA, server.URL+pathA),
		togetherFetchCall(callB, server.URL+pathB),
		autoToolCall(callC, probe.Name(), `{}`),
	}).WithText("turn done after the tools")
	capture := &togetherCapture{}
	var loopProvider providers.LLMProvider = provider
	if !stopTest {
		loopProvider = &togetherProvider{ScenarioProvider: provider, capture: capture}
	}
	al := newRepeatStopLoop(t, loopProvider)
	registerTogetherFetchTool(t, al)
	al.RegisterTool(probe)
	allowToolsForAllAgents(t, al, "fetch_url", probe.Name())
	evCap := newTogetherExitCapture(t, al)

	turn := startTogetherTranscriptTurn(t, al, capture, nil)
	entered, ok := waitTogetherPaths(gate, []string{pathA, pathB}, togetherOverlapWait)
	if !ok {
		gate.releaseAll()
		turn.wait(togetherSettleWait)
		require.Failf(t, "two bodies must meet before steering or Stop",
			"expected fetch bodies %s and %s open at once at the HTTP server; bodies entered before the wait expired: %v (a serial turn never starts the second body while the first is held)",
			pathA, pathB, entered)
		return
	}
	held := evCap.snapshot()
	require.Zero(t, togetherExitCount(held, EventKindToolExecEnd, callA), "the first held body has not ended: %s", togetherExitEventsString(held))
	require.Zero(t, togetherExitCount(held, EventKindToolExecEnd, callB), "the second held body has not ended: %s", togetherExitEventsString(held))

	if !stopTest {
		require.NoError(t, al.Steer(providers.Message{Role: "user", Content: steerText}),
			"enqueue the new message while both bodies are held")
		gate.releaseOne(pathA)
		gate.releaseOne(pathB)
		require.True(t, turn.wait(togetherSettleWait), "the turn completes after the bodies settle and the message is handled")
		require.NoError(t, turn.err, "steering resumes the turn without failing it")
	} else {
		require.True(t, pressStop(al), "Stop is accepted while both bodies are held")
		select {
		case <-turn.done:
			t.Fatalf("the turn ended while both bodies were still held; Stop must complete only after the last tool end")
		case <-time.After(togetherAbsenceWindow):
		}
		gate.releaseOne(pathA)
		evCap.waitFor(t, "end of the first body", func(e togetherExitEvent) bool {
			return e.kind == EventKindToolExecEnd && e.id == callA
		}, togetherSettleWait)
		select {
		case <-turn.done:
			t.Fatalf("the turn ended after the first body while the second body was still held")
		case <-time.After(togetherAbsenceWindow):
		}
		require.False(t, evCap.has(EventKindToolExecEnd, callB), "the second held body has not ended yet")
		gate.releaseOne(pathB)
		require.True(t, turn.wait(togetherSettleWait), "the turn completes after the last body settles")
	}

	bodyCalls, _, _ := probe.snapshot()
	assert.Zero(t, bodyCalls, "no new body starts after the new message or Stop: the ordered call behind the held bodies never enters its body")

	events := evCap.snapshot()
	endA := togetherExitIndex(events, EventKindToolExecEnd, callA)
	endB := togetherExitIndex(events, EventKindToolExecEnd, callB)
	require.GreaterOrEqual(t, endA, 0, "the first admitted body must settle with an end receipt; events: %s", togetherExitEventsString(events))
	require.GreaterOrEqual(t, endB, 0, "the second admitted body must settle with an end receipt; events: %s", togetherExitEventsString(events))
	assert.Less(t, endA, endB, "admitted bodies settle in reply order; events: %s", togetherExitEventsString(events))
	assert.Equal(t, 1, togetherExitCount(events, EventKindToolExecEnd, callA), "one end receipt for the first admitted call; events: %s", togetherExitEventsString(events))
	assert.Equal(t, 1, togetherExitCount(events, EventKindToolExecEnd, callB), "one end receipt for the second admitted call; events: %s", togetherExitEventsString(events))
	endEventA := events[endA]
	endEventB := events[endB]
	assert.False(t, endEventA.isError, "the first body settled without error: %s", endEventA.result)
	assert.False(t, endEventB.isError, "the second body settled without error: %s", endEventB.result)
	assert.Contains(t, endEventA.result, markerA, "the first body's own result is kept")
	assert.Contains(t, endEventB.result, markerB, "the second body's own result is kept")
	turnEnd := togetherExitIndex(events, EventKindTurnEnd, "")
	assert.Greater(t, turnEnd, endB, "the turn end comes after the last tool end; events: %s", togetherExitEventsString(events))

	// C was never reserved: both earlier bodies were still held at the trigger
	// and C is an ordered position behind them. It has no body and no
	// started-call end.
	togetherAssertUntouchedCall(t, evCap, turn.store, turn.sid, callC, "B6 untouched ordered suffix")

	if stopTest {
		assert.Equal(t, 1, provider.CallCount(), "a stopped turn makes no further model request")
		togetherAssertSavedOrderedSuccess(t, turn.store, turn.sid, "B6 Stop saved ends", callA, callB)
	} else {
		require.Equal(t, 2, provider.CallCount(), "the turn asks the model once more after settlement with the new message")
		chatCalls, secondCalls, secondMessages, secondErr := capture.snapshot()
		require.Equal(t, 2, chatCalls, "B6 steering capture observes the initial model request and the request after settlement")
		require.NoError(t, secondErr, "the saved transcript at the next model request must be readable")
		togetherAssertOrderedSuccessCalls(t, secondCalls,
			"B6 steering: both admitted saved ends exist before the next model request", callA, callB)

		toolCounts := map[string]int{}
		hasSteer, hasSkip, hasA, hasB := false, false, false, false
		for _, m := range secondMessages {
			if m.Role == "user" && strings.Contains(m.Content, steerText) {
				hasSteer = true
			}
			if m.Role == "tool" {
				toolCounts[m.ToolCallID]++
				switch m.ToolCallID {
				case callC:
					hasSkip = m.Content == "Skipped due to queued user message."
				case callA:
					hasA = strings.Contains(m.Content, markerA)
				case callB:
					hasB = strings.Contains(m.Content, markerB)
				}
			}
		}
		assert.Equal(t, 1, toolCounts[callA], "the model receives one result for the first admitted call")
		assert.Equal(t, 1, toolCounts[callB], "the model receives one result for the second admitted call")
		assert.Equal(t, 1, toolCounts[callC], "the model receives one protocol skip result for the untouched suffix call")
		assert.True(t, hasSteer, "the new message reaches the model after settlement")
		assert.True(t, hasSkip, "the untouched suffix call gets one protocol skip result, never a body or started end")
		assert.True(t, hasA, "the model sees the first settled result")
		assert.True(t, hasB, "the model sees the second settled result")
		togetherAssertSavedOrderedSuccess(t, turn.store, turn.sid, "B6 steering saved ends", callA, callB)
	}
}

// ---------------------------------------------------------------------------
// B7 — hard cut, late result and failed claimed write (RED)
// ---------------------------------------------------------------------------

// TestToolCallsTogether_HardCutAndLateResult covers B7: settlement and the
// hard cut race in both winner orders; one saved end per started ID in reply
// order; no late output; Stop completes without waiting on a stuck body; a
// failed claimed write gives a visible save error.
func TestToolCallsTogether_HardCutAndLateResult(t *testing.T) {
	t.Run("settlement wins before the hard cut", func(t *testing.T) {
		togetherHardCutCase(t, true)
	})
	t.Run("hard cut wins while a body sticks", func(t *testing.T) {
		togetherHardCutCase(t, false)
	})
	t.Run("a held claimed end write joins the hard cut and ends once in order", func(t *testing.T) {
		t.Run("settlement claims the end first", func(t *testing.T) { togetherHeldClaimedEndWrite(t, true) })
		t.Run("the hard cut claims the end first", func(t *testing.T) { togetherHeldClaimedEndWrite(t, false) })
	})
	t.Run("a failed claimed end write ends Stop with a visible save error", togetherFailedClaimedEndWrite)
}

// togetherHeldClaimedEndWrite holds the first call's end inside the real
// archive append while the hard cut is on. The cut has to wait for that write
// and may not overtake it with the second call's end.
func togetherHeldClaimedEndWrite(t *testing.T, settleFirst bool) {
	oldHard, oldDetach := cancelHardAbortDelay, cancelDetachDelay
	cancelHardAbortDelay, cancelDetachDelay = 150*time.Millisecond, 200*time.Millisecond
	wantA := "cancelled"
	if settleFirst {
		// Leave the first body time to return and claim its end before the cut.
		cancelHardAbortDelay, wantA = 2*time.Second, "success"
	}
	t.Cleanup(func() { cancelHardAbortDelay, cancelDetachDelay = oldHard, oldDetach })

	const (
		callA = "exit-b7-held-a"
		callB = "exit-b7-held-b"
		pathA = "/b7-held-a"
		pathB = "/b7-held-b"
	)
	gate := newTogetherGate(pathA, pathB)
	t.Cleanup(gate.releaseAll)
	server := togetherFetchGateServer(t, gate, map[string]string{pathA: "B7-HELD-A-2486", pathB: "B7-HELD-B-2486"},
		map[string]bool{pathA: true, pathB: true})
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(callA, server.URL+pathA),
		togetherFetchCall(callB, server.URL+pathB),
	}).WithText("late model answer that must not be requested")
	al := newRepeatStopLoop(t, provider)
	registerTogetherFetchTool(t, al)
	evCap := newTogetherExitCapture(t, al)

	atAppend, proceed := make(chan string, 4), make(chan struct{})
	release := sync.OnceFunc(func() { close(proceed) })
	t.Cleanup(func() { release(); session.SetToolCallSettleHoldForTest(nil) })
	turn := startTogetherTranscriptTurn(t, al, nil, func(run *togetherTurn) {
		store, sid := run.store, run.sid
		session.SetToolCallSettleHoldForTest(func(s *session.UnifiedStore, chat string, _ session.ArchiveAddress, id session.ToolCallID, status string) {
			if s != store || chat != sid || id != callA {
				return
			}
			atAppend <- status
			<-proceed
		})
	})
	entered, ok := waitTogetherPaths(gate, []string{pathA, pathB}, togetherOverlapWait)
	require.True(t, ok, "both bodies must meet before Stop; entered %v", entered)
	require.True(t, pressStop(al), "Stop is accepted while both bodies are held")
	if settleFirst {
		gate.releaseOne(pathA)
	}
	select {
	case status := <-atAppend:
		require.Equal(t, wantA, status, "fixture: the intended side claimed the first call's end")
	case <-time.After(togetherSettleWait):
		t.Fatal("the first call's end never reached the archive append")
	}
	require.Eventually(t, func() bool { return togetherHardCutRunning(al) }, togetherSettleWait, 5*time.Millisecond,
		"the hard cut must be on while the claimed write is held")
	if !settleFirst {
		// The losing side: the body returns after the cut has claimed its end.
		gate.releaseOne(pathA)
		_, finished := waitTogetherFinishedPath(gate, pathA, togetherSettleWait)
		require.True(t, finished, "the late first body returned")
	}
	for _, id := range []string{callA, callB} {
		require.Zero(t, togetherExitCount(evCap.snapshot(), EventKindToolExecEnd, id), "no live end for %s while the claimed write is held", id)
	}
	select {
	case <-turn.done:
		t.Fatal("Stop completed although the claimed end write was still held")
	default:
	}
	release()
	require.True(t, turn.wait(togetherSettleWait), "Stop completes after the held write")

	events := evCap.snapshot()
	var ends []string
	for _, event := range events {
		if event.kind == EventKindToolExecEnd {
			ends = append(ends, event.id)
		}
	}
	assert.Equal(t, []string{callA, callB}, ends, "one live end per started call, in reply order: %s", togetherExitEventsString(events))
	assert.Equal(t, []string{callA + " " + wantA, callB + " cancelled"}, togetherSavedEnds(t, turn),
		"one saved end per started call, in reply order")
	assert.Zero(t, togetherExitCount(events, EventKindError, ""), "a write released in time is no save error")
	assert.Equal(t, 1, provider.CallCount(), "no model request follows the stopped calls")

	gate.releaseAll()
	_, finished := waitTogetherFinishedPath(gate, pathB, togetherSettleWait)
	require.True(t, finished, "cleanup: the second body returned")
	<-time.After(togetherAbsenceWindow)
	assert.Len(t, togetherSavedEnds(t, turn), 2, "the late second body writes no further end")
	assert.Len(t, evCap.snapshot(), len(events), "the late second body shows no further event")
}

func togetherHardCutRunning(al *AgentLoop) bool {
	running := false
	al.activeTurnStates.Range(func(_, value any) bool {
		if ts, ok := value.(*turnState); ok {
			ts.mu.RLock()
			running = running || ts.toolCut != nil
			ts.mu.RUnlock()
		}
		return true
	})
	return running
}

// togetherSavedEnds lists every end written to the archive, in file order.
func togetherSavedEnds(t *testing.T, turn *togetherTurn) []string {
	t.Helper()
	archive, err := session.NewArchiveDayStore(turn.store.BaseDir(), turn.sid)
	require.NoError(t, err)
	var ends []string
	require.NoError(t, archive.ScanAll(func(_ session.ArchiveAddress, record session.ArchiveRecord) bool {
		if effect := record.ToolCallEffect; effect != nil && effect.Settle != nil {
			ends = append(ends, string(effect.Settle.ToolCall.ID)+" "+effect.Settle.ToolCall.Status)
		}
		return true
	}))
	return ends
}

func togetherHardCutCase(t *testing.T, settleWins bool) {
	oldHard, oldDetach := cancelHardAbortDelay, cancelDetachDelay
	cancelDetachDelay = 200 * time.Millisecond
	if settleWins {
		cancelHardAbortDelay = 2 * time.Second
	} else {
		cancelHardAbortDelay = 150 * time.Millisecond
	}
	t.Cleanup(func() {
		cancelHardAbortDelay, cancelDetachDelay = oldHard, oldDetach
	})

	const (
		callA   = "exit-b7-a"
		callB   = "exit-b7-b"
		pathA   = "/b7-a"
		pathB   = "/b7-b"
		markerA = "B7-BODY-A-2486"
		markerB = "B7-BODY-B-2486"
	)
	gate := newTogetherGate(pathA, pathB)
	t.Cleanup(gate.releaseAll)
	server := togetherFetchGateServer(t, gate, map[string]string{pathA: markerA, pathB: markerB},
		map[string]bool{pathA: true, pathB: true})

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(callA, server.URL+pathA),
		togetherFetchCall(callB, server.URL+pathB),
	}).WithText("late model answer that must not be requested")
	al := newRepeatStopLoop(t, provider)
	registerTogetherFetchTool(t, al)
	evCap := newTogetherExitCapture(t, al)

	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	entered, ok := waitTogetherPaths(gate, []string{pathA, pathB}, togetherOverlapWait)
	if !ok {
		gate.releaseAll()
		turn.wait(togetherSettleWait)
		require.Failf(t, "two bodies must meet before the hard cut",
			"expected fetch bodies %s and %s open at once at the HTTP server; bodies entered before the wait expired: %v (a serial turn never starts the second body while the first is held)",
			pathA, pathB, entered)
		return
	}
	require.True(t, pressStop(al), "Stop is accepted while both bodies are held")

	if settleWins {
		gate.releaseOne(pathA)
		gate.releaseOne(pathB)
		require.True(t, turn.wait(togetherSettleWait), "both bodies settle inside the grace period and the turn ends")
		events := evCap.snapshot()
		endA := togetherExitIndex(events, EventKindToolExecEnd, callA)
		endB := togetherExitIndex(events, EventKindToolExecEnd, callB)
		require.GreaterOrEqual(t, endA, 0, "first body has one end: %s", togetherExitEventsString(events))
		require.GreaterOrEqual(t, endB, 0, "second body has one end: %s", togetherExitEventsString(events))
		assert.Less(t, endA, endB, "ends stay in reply order: %s", togetherExitEventsString(events))
		assert.Equal(t, 1, togetherExitCount(events, EventKindToolExecEnd, callA), "one saved end for the first started ID")
		assert.Equal(t, 1, togetherExitCount(events, EventKindToolExecEnd, callB), "one saved end for the second started ID")
		assert.Equal(t, 1, provider.CallCount(), "no model request follows the stopped tool results")
		assert.Equal(t, 1, togetherSavedCallCounts(t, turn.store, turn.sid)[callA], "saved transcript keeps one record per started ID")
		assert.Equal(t, 1, togetherSavedCallCounts(t, turn.store, turn.sid)[callB], "saved transcript keeps one record per started ID")
		return
	}

	// Hard cut wins: neither body is released; Stop must finish without them.
	require.True(t, turn.wait(togetherSettleWait), "Stop completes after the hard cut without waiting for the two stuck bodies")
	enteredNow, finishedNow, active, maxActive := gate.snapshot()
	assert.Len(t, enteredNow, 2, "both bodies entered the HTTP server")
	assert.Len(t, finishedNow, 0, "neither stuck body has returned")
	assert.Equal(t, 2, active, "both stuck bodies are still open inside the HTTP server when Stop completes")
	assert.Equal(t, 2, maxActive, "both bodies were open at once before the hard cut")
	events := evCap.snapshot()
	endA := togetherExitIndex(events, EventKindToolExecEnd, callA)
	endB := togetherExitIndex(events, EventKindToolExecEnd, callB)
	require.GreaterOrEqual(t, endA, 0, "the first started ID gets an end after the hard cut: %s", togetherExitEventsString(events))
	require.GreaterOrEqual(t, endB, 0, "the second started ID gets an end after the hard cut: %s", togetherExitEventsString(events))
	assert.Less(t, endA, endB, "unclaimed ends are written in reply order: %s", togetherExitEventsString(events))
	assert.Equal(t, 1, togetherExitCount(events, EventKindToolExecEnd, callA), "exactly one end for the first ID")
	assert.Equal(t, 1, togetherExitCount(events, EventKindToolExecEnd, callB), "exactly one end for the second ID")
	assert.Equal(t, 1, provider.CallCount(), "no model request after the hard cut")
	for _, id := range []string{callA, callB} {
		status, n := togetherSavedStatus(t, turn.store, turn.sid, id)
		assert.Equal(t, 1, n, "one saved end for %s", id)
		assert.NotEqual(t, "running", status, "the saved end for %s is terminal", id)
	}
	beforeEvents := len(events)
	path := filepath.Join(turn.store.BaseDir(), turn.sid, "transcript.jsonl")
	beforeBytes, err := os.ReadFile(path)
	require.NoError(t, err)

	// Release the late bodies: their results must not publish or be saved.
	gate.releaseAll()
	for _, p := range []string{pathA, pathB} {
		_, finished := waitTogetherFinishedPath(gate, p, togetherSettleWait)
		require.True(t, finished, "cleanup: late body %s returned after release", p)
	}
	<-time.After(togetherAbsenceWindow)
	afterBytes, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(beforeBytes), string(afterBytes), "a late body result must not change the saved transcript")
	assert.Equal(t, beforeEvents, len(evCap.snapshot()), "a late body result must not publish an event")
	assert.Equal(t, 1, provider.CallCount(), "a late body result must not request the model")
}

func togetherFailedClaimedEndWrite(t *testing.T) {
	oldHard, oldDetach := cancelHardAbortDelay, cancelDetachDelay
	cancelHardAbortDelay, cancelDetachDelay = 400*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { cancelHardAbortDelay, cancelDetachDelay = oldHard, oldDetach })

	const (
		callA   = "exit-b7-fail-a"
		callB   = "exit-b7-fail-b"
		pathA   = "/b7-fail-a"
		pathB   = "/b7-fail-b"
		markerA = "B7-CLAIM-A-2486"
		markerB = "B7-CLAIM-B-2486"
	)
	gate := newTogetherGate(pathA, pathB)
	t.Cleanup(gate.releaseAll)
	server := togetherFetchGateServer(t, gate, map[string]string{pathA: markerA, pathB: markerB},
		map[string]bool{pathA: true, pathB: true})

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(callA, server.URL+pathA),
		togetherFetchCall(callB, server.URL+pathB),
	}).WithText("late model answer")
	al := newRepeatStopLoop(t, provider)
	registerTogetherFetchTool(t, al)
	evCap := newTogetherExitCapture(t, al)

	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	entered, ok := waitTogetherPaths(gate, []string{pathA, pathB}, togetherOverlapWait)
	if !ok {
		gate.releaseAll()
		turn.wait(togetherSettleWait)
		require.Failf(t, "two bodies must meet before the failed claimed write",
			"expected fetch bodies %s and %s open at once at the HTTP server; bodies entered before the wait expired: %v",
			pathA, pathB, entered)
		return
	}

	path := filepath.Join(turn.store.BaseDir(), turn.sid, "transcript.jsonl")
	beforeBytes, err := os.ReadFile(path)
	require.NoError(t, err, "SETUP: both start receipts are written before the bodies entered")
	_, restore := togetherBlockTranscript(t, turn.store, turn.sid)

	require.True(t, pressStop(al), "Stop is accepted while both bodies are held")
	gate.releaseOne(pathA)
	_ = togetherWaitError(t, evCap, "session_save", togetherSettleWait)
	require.True(t, turn.wait(togetherSettleWait), "Stop ends with the visible save error without waiting forever")
	restore()

	afterBytes, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(beforeBytes), string(afterBytes),
		"the failed claimed end write leaves the saved prefix unchanged: no missing or duplicate end claim")
	assert.Equal(t, 1, provider.CallCount(), "no model request after the failed claimed write")
	events := evCap.snapshot()
	assert.Equal(t, 0, togetherExitCount(events, EventKindToolExecEnd, callA),
		"no fabricated end was published for the write that failed; events: %s", togetherExitEventsString(events))
	gate.releaseAll()
}

// ---------------------------------------------------------------------------
// B8 — exit-table outcomes: sibling faults (RED) and save/exit guards
// ---------------------------------------------------------------------------

type togetherBeforeAbortHook struct {
	tool    string
	fired   chan struct{}
	matches atomic.Int32
	// proceed, when set, blocks the hook after fired closes until the test
	// releases it, so the test can inspect the drained prefixes first.
	proceed     chan struct{}
	once        sync.Once
	proceedOnce sync.Once
}

func (h *togetherBeforeAbortHook) releaseProceed() {
	if h.proceed == nil {
		return
	}
	h.proceedOnce.Do(func() { close(h.proceed) })
}

func (h *togetherBeforeAbortHook) BeforeTool(_ context.Context, call *ToolCallHookRequest) (*ToolCallHookRequest, HookDecision, error) {
	if call.Tool == h.tool {
		h.matches.Add(1)
		h.once.Do(func() { close(h.fired) })
		if h.proceed != nil {
			<-h.proceed
		}
		return call, HookDecision{Action: HookActionAbortTurn, Reason: "together before-hook abort"}, nil
	}
	return call, HookDecision{Action: HookActionContinue}, nil
}

func (h *togetherBeforeAbortHook) AfterTool(_ context.Context, result *ToolResultHookResponse) (*ToolResultHookResponse, HookDecision, error) {
	return result, HookDecision{Action: HookActionContinue}, nil
}

type togetherAfterAbortHook struct {
	url   string
	fired chan struct{}
	once  sync.Once
	mu    sync.Mutex
	seen  []string
}

func (h *togetherAfterAbortHook) observedURLs() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.seen...)
}

func (h *togetherAfterAbortHook) BeforeTool(_ context.Context, call *ToolCallHookRequest) (*ToolCallHookRequest, HookDecision, error) {
	return call, HookDecision{Action: HookActionContinue}, nil
}

func (h *togetherAfterAbortHook) AfterTool(_ context.Context, result *ToolResultHookResponse) (*ToolResultHookResponse, HookDecision, error) {
	if result.Tool == "fetch_url" {
		u, _ := result.Arguments["url"].(string)
		h.mu.Lock()
		h.seen = append(h.seen, u)
		h.mu.Unlock()
		if u == h.url {
			h.once.Do(func() { close(h.fired) })
			return result, HookDecision{Action: HookActionAbortTurn, Reason: "together after-hook abort"}, nil
		}
	}
	return result, HookDecision{Action: HookActionContinue}, nil
}

type togetherBlockBeforeStartHook struct {
	tool        string
	argPart     string
	reached     chan struct{}
	proceed     chan struct{}
	once        sync.Once
	proceedOnce sync.Once
}

func (h *togetherBlockBeforeStartHook) release() {
	h.proceedOnce.Do(func() { close(h.proceed) })
}

func (h *togetherBlockBeforeStartHook) BeforeTool(_ context.Context, call *ToolCallHookRequest) (*ToolCallHookRequest, HookDecision, error) {
	if call.Tool == h.tool {
		if u, _ := call.Arguments["url"].(string); strings.Contains(u, h.argPart) {
			h.once.Do(func() { close(h.reached) })
			<-h.proceed
		}
	}
	return call, HookDecision{Action: HookActionContinue}, nil
}

func (h *togetherBlockBeforeStartHook) AfterTool(_ context.Context, result *ToolResultHookResponse) (*ToolResultHookResponse, HookDecision, error) {
	return result, HookDecision{Action: HookActionContinue}, nil
}

type togetherParkTool struct{ tools.BaseTool }

func (p *togetherParkTool) Name() string           { return "together_park_2486" }
func (p *togetherParkTool) Description() string    { return "park test tool for #2486 exit rows" }
func (p *togetherParkTool) Scope() tools.ToolScope { return tools.ScopeGeneral }
func (p *togetherParkTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (p *togetherParkTool) Execute(_ context.Context, _ map[string]any) *tools.ToolResult {
	return &tools.ToolResult{ForLLM: "parked question for the person", ParksTurn: true}
}

// TestToolCallsTogether_ExitOutcomes covers B8.
func TestToolCallsTogether_ExitOutcomes(t *testing.T) {
	t.Run("sibling body error runs while the other body is held", togetherSiblingBodyError)
	t.Run("sibling body panic runs while the other body is held", togetherSiblingBodyPanic)
	t.Run("before-hook abort fires while the other body is held", togetherSiblingBeforeHookAbort)
	t.Run("after-hook abort fires while the other body is held", togetherSiblingAfterHookAbort)
	t.Run("after-hook installed at entry keeps sibling untouched", func(t *testing.T) {
		togetherAfterHookAbortCase(t, true)
	})
	t.Run("full-window exit cancels the held sibling", togetherSiblingFullWindowExit)
	t.Run("checkpoint fault off admits both fetch results", func(t *testing.T) {
		togetherCheckpointExitCase(t, false)
	})
	t.Run("ordinary completion sends TurnEnd after the last tool end", togetherOrdinaryCompletionOrder)
	t.Run("parked tool ends the turn after its end and starts no later call", togetherParkedCompletionOrder)
	t.Run("failed start write shows a save error and still runs the call", togetherFailedStartWriteStillRuns)
	t.Run("failed end write keeps the saved prefix unchanged", togetherFailedEndWriteKeepsPrefix)
	t.Run("orphan start after restart reloads interrupted without rerun", togetherOrphanStartInterrupted)
}

func togetherSiblingBodyError(t *testing.T) {
	const (
		callA = "exit-b8-err-a"
		callB = "exit-b8-err-b"
		pathA = "/b8-err-a"
		pathB = "/b8-err-b"
	)
	gate := newTogetherGate(pathA, pathB)
	// A is held; B's connection closes without a response after release, so
	// the real fetch body returns its own request error.
	server := togetherFetchGateServer(t, gate, map[string]string{pathA: "B8-ERR-A-2486", pathB: ""}, nil)
	t.Cleanup(gate.releaseAll)

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(callA, server.URL+pathA),
		togetherFetchCall(callB, server.URL+pathB),
	}).WithText("turn done after the error")
	al := newRepeatStopLoop(t, provider)
	registerTogetherFetchTool(t, al)
	evCap := newTogetherExitCapture(t, al)

	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	entered, ok := waitTogetherPaths(gate, []string{pathA, pathB}, togetherOverlapWait)
	if !ok {
		gate.releaseAll()
		turn.wait(togetherSettleWait)
		require.Failf(t, "sibling bodies must meet before the error",
			"expected fetch bodies %s and %s open at once; bodies entered before the wait expired: %v", pathA, pathB, entered)
		return
	}
	held := evCap.snapshot()
	require.Zero(t, togetherExitCount(held, EventKindToolExecEnd, callA), "the held body has not ended while both bodies are inside: %s", togetherExitEventsString(held))
	require.Zero(t, togetherExitCount(held, EventKindToolExecEnd, callB), "the closing body has not ended while both bodies are inside: %s", togetherExitEventsString(held))

	// Release B only: its real body receives the closed connection and errors
	// while A is still held open at the server.
	gate.releaseOne(pathB)
	finished, finishedOK := waitTogetherFinishedPath(gate, pathB, togetherSettleWait)
	if !finishedOK {
		gate.releaseAll()
		turn.wait(togetherSettleWait)
		require.Failf(t, "the erroring sibling body must return while the other body is held",
			"expected the real fetch body for %s to return its request error after release; finished paths: %v", pathB, finished)
		return
	}
	// Correct ordered settlement cannot publish B's end before A settles; A
	// is still held, so no end may be published yet.
	mid := evCap.snapshot()
	require.Zero(t, togetherExitCount(mid, EventKindToolExecEnd, callB), "ordered settlement does not publish the later call's end while the first is still open: %s", togetherExitEventsString(mid))

	gate.releaseOne(pathA)
	require.True(t, turn.wait(togetherSettleWait), "the independent held call still finishes after the sibling error")
	require.NoError(t, turn.err)

	events := evCap.snapshot()
	endA := togetherExitIndex(events, EventKindToolExecEnd, callA)
	endB := togetherExitIndex(events, EventKindToolExecEnd, callB)
	require.GreaterOrEqual(t, endA, 0, "the held call has an end: %s", togetherExitEventsString(events))
	require.GreaterOrEqual(t, endB, 0, "the failed sibling has an end: %s", togetherExitEventsString(events))
	assert.Equal(t, 1, togetherExitCount(events, EventKindToolExecEnd, callB), "the failed sibling gets one end receipt: %s", togetherExitEventsString(events))
	assert.Less(t, endA, endB, "terminal results publish in reply order: %s", togetherExitEventsString(events))
	assert.False(t, events[endA].isError, "the held call succeeds independently: %s", events[endA].result)
	assert.Contains(t, events[endA].result, "B8-ERR-A-2486", "the held call keeps its own result")
	assert.True(t, events[endB].isError, "the failing sibling ends as an error: %s", events[endB].result)
	assert.Contains(t, events[endB].result, "request failed", "the failed sibling reports its own real body error")
	turnEnd := togetherExitIndex(events, EventKindTurnEnd, "")
	assert.Greater(t, turnEnd, endB, "TurnEnd follows the last tool end: %s", togetherExitEventsString(events))

	togetherAssertSavedOrderedSuccess(t, turn.store, turn.sid, "B8 error: first call", callA)
	statusB, countB := togetherSavedStatus(t, turn.store, turn.sid, callB)
	assert.Equal(t, 1, countB, "the failed sibling keeps one saved record")
	assert.Equal(t, "error", statusB, "the failed sibling saves as an error")
	assert.Equal(t, 2, provider.CallCount(), "independent calls continue to the model after the sibling error")
	toolCounts := map[string]int{}
	hasA, hasB := false, false
	for _, m := range togetherToolMessages(provider.LastMessages()) {
		toolCounts[m.ToolCallID]++
		switch m.ToolCallID {
		case callA:
			hasA = strings.Contains(m.Content, "B8-ERR-A-2486")
		case callB:
			hasB = strings.Contains(m.Content, "request failed")
		}
	}
	assert.Equal(t, 1, toolCounts[callA], "the model receives one result for the held call")
	assert.Equal(t, 1, toolCounts[callB], "the model receives one result for the failed sibling")
	assert.True(t, hasA, "the model sees the held call's own result")
	assert.True(t, hasB, "the model sees the failed sibling's own error")
}

func togetherSiblingBodyPanic(t *testing.T) {
	const (
		callA  = "exit-b8-panic-a"
		callB  = "exit-b8-panic-b"
		pathA  = "/b8-panic-a"
		panicV = "together B8 sibling body panic 2486"
	)
	gate := newTogetherGate(pathA)
	server := togetherFetchGateServer(t, gate, map[string]string{pathA: "B8-PANIC-A-2486"}, nil)
	t.Cleanup(gate.releaseAll)

	panicEntered := make(chan struct{})
	panicProceed := make(chan struct{})
	panicked := make(chan struct{})
	var enteredOnce, proceedOnce, panickedOnce sync.Once
	releasePanic := func() { proceedOnce.Do(func() { close(panicProceed) }) }
	defer releasePanic()
	t.Cleanup(releasePanic)

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(callA, server.URL+pathA),
		autoToolCall(callB, "run_doctor", `{}`),
	}).WithText("turn done after the panic")
	al := newRepeatStopLoop(t, provider)
	registerTogetherFetchTool(t, al)
	al.RegisterTool(systools.NewDoctorRunTool(&systools.Deps{GetCfg: func() *config.Config {
		enteredOnce.Do(func() { close(panicEntered) })
		<-panicProceed
		defer panickedOnce.Do(func() { close(panicked) })
		panic(panicV)
	}}))
	allowToolsForAllAgents(t, al, "fetch_url", "run_doctor")
	evCap := newTogetherExitCapture(t, al)

	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	entered, ok := waitTogetherPaths(gate, []string{pathA}, togetherOverlapWait)
	if !ok {
		releasePanic()
		gate.releaseAll()
		turn.wait(togetherSettleWait)
		require.Failf(t, "panicking sibling must meet the held fetch body",
			"expected fetch body %s to enter at the HTTP server; bodies entered: %v", pathA, entered)
		return
	}
	// The panicking body enters its real Execute and blocks inside GetCfg while
	// the fetch body is held at the server: both bodies are inside at once.
	select {
	case <-panicEntered:
	case <-time.After(togetherOverlapWait):
		releasePanic()
		gate.releaseAll()
		turn.wait(togetherSettleWait)
		require.Failf(t, "panicking sibling must meet the held fetch body",
			"expected the panicking sibling %s to enter its body while fetch body %s was held open; it did not enter within %s (a serial turn reaches the panic only after the held body finishes)",
			callB, pathA, togetherOverlapWait)
		return
	}
	active := gate.activeCount()
	require.Equal(t, 1, active, "the fetch body is still held at the server while the panicking body runs")
	require.Equal(t, 1, gate.countEntered(pathA), "SETUP: the fetch body entered once")

	// Let the panic happen while A is still held; the real body panics and the
	// registry catches it as one failed call.
	releasePanic()
	select {
	case <-panicked:
	case <-time.After(togetherSettleWait):
		gate.releaseAll()
		turn.wait(togetherSettleWait)
		require.Fail(t, "the panicking sibling body did not reach its panic")
		return
	}
	mid := evCap.snapshot()
	require.Zero(t, togetherExitCount(mid, EventKindToolExecEnd, callB),
		"ordered settlement does not publish the panicking call's end while the first call is still open: %s", togetherExitEventsString(mid))
	require.Zero(t, togetherExitCount(mid, EventKindToolExecEnd, callA), "the held call has not ended: %s", togetherExitEventsString(mid))

	gate.releaseOne(pathA)
	require.True(t, turn.wait(togetherSettleWait), "the independent call still finishes after the sibling panic")
	require.NoError(t, turn.err)

	events := evCap.snapshot()
	endA := togetherExitIndex(events, EventKindToolExecEnd, callA)
	endB := togetherExitIndex(events, EventKindToolExecEnd, callB)
	require.GreaterOrEqual(t, endA, 0, "the held call has an end: %s", togetherExitEventsString(events))
	require.GreaterOrEqual(t, endB, 0, "the panicking sibling has an end: %s", togetherExitEventsString(events))
	assert.Equal(t, 1, togetherExitCount(events, EventKindToolExecEnd, callB), "the panicking sibling gets one end receipt: %s", togetherExitEventsString(events))
	assert.Less(t, endA, endB, "terminal results publish in reply order: %s", togetherExitEventsString(events))
	assert.False(t, events[endA].isError, "the held call succeeds independently: %s", events[endA].result)
	assert.Contains(t, events[endA].result, "B8-PANIC-A-2486", "the held call keeps its own result")
	assert.True(t, events[endB].isError, "a body panic is caught and reported as one failed call: %s", events[endB].result)
	assert.Contains(t, events[endB].result, panicV, "the failed call reports its own body panic")
	turnEnd := togetherExitIndex(events, EventKindTurnEnd, "")
	assert.Greater(t, turnEnd, endB, "TurnEnd follows the last tool end: %s", togetherExitEventsString(events))

	togetherAssertSavedOrderedSuccess(t, turn.store, turn.sid, "B8 panic: first call", callA)
	statusB, countB := togetherSavedStatus(t, turn.store, turn.sid, callB)
	assert.Equal(t, 1, countB, "the panicking sibling keeps one saved record")
	assert.Equal(t, "error", statusB, "the panicking sibling saves as an error")
	assert.Equal(t, 2, provider.CallCount(), "independent calls continue to the model after the sibling panic")
	toolCounts := map[string]int{}
	hasA, hasB := false, false
	for _, m := range togetherToolMessages(provider.LastMessages()) {
		toolCounts[m.ToolCallID]++
		switch m.ToolCallID {
		case callA:
			hasA = strings.Contains(m.Content, "B8-PANIC-A-2486")
		case callB:
			hasB = strings.Contains(m.Content, panicV)
		}
	}
	assert.Equal(t, 1, toolCounts[callA], "the model receives one result for the held call")
	assert.Equal(t, 1, toolCounts[callB], "the model receives one result for the panicking sibling")
	assert.True(t, hasA, "the model sees the held call's own result")
	assert.True(t, hasB, "the model sees the panicking sibling's own error")
}

func togetherSiblingBeforeHookAbort(t *testing.T) {
	const (
		callA = "exit-b8-before-a"
		callB = "exit-b8-before-b"
		callC = "exit-b8-before-c"
		callD = "exit-b8-before-d"
		pathA = "/b8-before-a"
		pathB = "/b8-before-b"
	)
	gate := newTogetherGate(pathA, pathB)
	server := togetherFetchGateServer(t, gate, map[string]string{
		pathA: "B8-BEFORE-A-2486",
		pathB: "B8-BEFORE-B-2486",
	}, nil)
	t.Cleanup(gate.releaseAll)
	defer gate.releaseAll()

	// B8 (#2486): C is a registered, unclassified probe. Its real in-loop
	// admission must drain A/B before getting the before-tool hook snapshot.
	trigger := newTogetherProbeTool("together_b8_before_trigger_2486", nil)
	probe := newTogetherProbeTool("together_b8_before_suffix_2486", nil)
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(callA, server.URL+pathA),
		togetherFetchCall(callB, server.URL+pathB),
		autoToolCall(callC, trigger.Name(), `{}`),
		autoToolCall(callD, probe.Name(), `{}`),
	}).WithText("must not be requested after the abort")
	al := newRepeatStopLoop(t, provider)
	registerTogetherFetchTool(t, al)
	al.RegisterTool(trigger)
	al.RegisterTool(probe)
	allowToolsForAllAgents(t, al, "fetch_url", trigger.Name(), probe.Name())
	evCap := newTogetherExitCapture(t, al)
	hook := &togetherBeforeAbortHook{tool: trigger.Name(), fired: make(chan struct{}), proceed: make(chan struct{})}
	defer hook.releaseProceed()

	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	entered, ok := waitTogetherPaths(gate, []string{pathA, pathB}, togetherOverlapWait)
	if !ok {
		gate.releaseAll()
		hook.releaseProceed()
		turn.wait(togetherSettleWait)
		require.Failf(t, "earlier sibling bodies must meet before the before-hook abort",
			"expected fetch bodies %s and %s open at once; bodies entered before the wait expired: %v (a serial turn never starts the second body while the first is held)",
			pathA, pathB, entered)
		return
	}
	active := gate.activeCount()
	require.Equal(t, 2, active, "both actual fetch requests are still held before mounting the hook")
	togetherRequireStartedPair(t, evCap, callA, callB)

	// Mount the aborting hook while the two earlier bodies are held open. The
	// hook targets the third call; the test drives it only through that call,
	// after the earlier bodies drain.
	require.NoError(t, al.MountHook(NamedHook("together-before-abort", hook)))
	gate.releaseOne(pathA)
	gate.releaseOne(pathB)
	select {
	case <-hook.fired:
	case <-time.After(togetherSettleWait):
		gate.releaseAll()
		hook.releaseProceed()
		turn.wait(togetherSettleWait)
		require.Failf(t, "before-hook abort must fire after the earlier bodies drain",
			"expected the before-hook abort for %s to fire after fetch bodies %s and %s settled; it did not fire within %s",
			callC, pathA, pathB, togetherSettleWait)
		return
	}
	// The hook is paused before it returns abort. Both earlier eligible bodies
	// must have drained and published their own ordered ends before this hook
	// runs; the refused position and its ordered suffix never start.
	drained := evCap.snapshot()
	endA := togetherExitIndex(drained, EventKindToolExecEnd, callA)
	endB := togetherExitIndex(drained, EventKindToolExecEnd, callB)
	require.GreaterOrEqual(t, endA, 0, "the first earlier body settles before the aborting hook runs: %s", togetherExitEventsString(drained))
	require.GreaterOrEqual(t, endB, 0, "the second earlier body settles before the aborting hook runs: %s", togetherExitEventsString(drained))
	assert.Equal(t, 1, togetherExitCount(drained, EventKindToolExecEnd, callA), "one end for the first earlier body")
	assert.Equal(t, 1, togetherExitCount(drained, EventKindToolExecEnd, callB), "one end for the second earlier body")
	assert.Less(t, endA, endB, "earlier bodies settle in reply order: %s", togetherExitEventsString(drained))
	assert.False(t, drained[endA].isError, "the first earlier body succeeded: %s", drained[endA].result)
	assert.False(t, drained[endB].isError, "the second earlier body succeeded: %s", drained[endB].result)
	assert.Contains(t, drained[endA].result, "B8-BEFORE-A-2486", "the first earlier body keeps its own result")
	assert.Contains(t, drained[endB].result, "B8-BEFORE-B-2486", "the second earlier body keeps its own result")
	triggerBodies, _, _ := trigger.snapshot()
	assert.Zero(t, triggerBodies, "the refused position never enters its ordered probe body")
	assert.Zero(t, togetherExitCount(drained, EventKindToolExecStart, callC), "the refused position has no start event before the abort")
	assert.Zero(t, togetherExitCount(drained, EventKindToolExecStart, callD), "the untouched suffix has no start event before the abort")
	togetherBodies, _, _ := probe.snapshot()
	assert.Zero(t, togetherBodies, "the untouched suffix never enters its body")

	hook.releaseProceed()
	require.True(t, turn.wait(togetherSettleWait), "the turn ends after the before-hook abort drains the entered calls")
	require.EqualError(t, turn.err, "hook aborted turn during before_tool: together before-hook abort")
	assert.EqualValues(t, 1, hook.matches.Load(), "only the ordered C call matched the aborting before-hook")

	events := evCap.snapshot()
	turnEnd := togetherExitIndex(events, EventKindTurnEnd, "")
	require.GreaterOrEqual(t, turnEnd, 0, "the turn ends with a terminal event: %s", togetherExitEventsString(events))
	assert.Greater(t, turnEnd, endB, "TurnEnd follows the drained earlier tool ends: %s", togetherExitEventsString(events))
	assert.Equal(t, TurnEndStatusError, events[turnEnd].turnStatus, "the before-hook abort ends the turn as error")
	errPayload := togetherWaitError(t, evCap, "hook.before_tool", togetherSettleWait)
	assert.Equal(t, "hook aborted turn during before_tool: together before-hook abort", errPayload.Message)
	assert.Equal(t, 1, togetherExitCount(events, EventKindError, ""), "one terminal hook error")
	assert.Equal(t, 1, togetherExitCount(events, EventKindTurnEnd, ""), "one terminal turn event")
	assert.Zero(t, togetherExitCount(events, EventKindToolExecEnd, callC), "the refused position has no end event: %s", togetherExitEventsString(events))
	assert.Zero(t, togetherExitCount(events, EventKindToolExecStart, callD), "the untouched suffix has no start event: %s", togetherExitEventsString(events))
	assert.Zero(t, togetherExitCount(events, EventKindToolExecEnd, callD), "the untouched suffix has no end event: %s", togetherExitEventsString(events))
	triggerBodies, _, _ = trigger.snapshot()
	assert.Zero(t, triggerBodies, "the refused position never enters its ordered probe body")
	togetherBodies, _, _ = probe.snapshot()
	assert.Zero(t, togetherBodies, "the untouched suffix never enters its body")
	assert.Equal(t, 1, provider.CallCount(), "no further model request after the before-hook abort")

	togetherAssertSavedOrderedSuccess(t, turn.store, turn.sid, "B8 before-hook abort: earlier bodies", callA, callB)
	togetherAssertSavedFetch(t, turn, callA, server.URL+pathA, "B8-BEFORE-A-2486")
	togetherAssertSavedFetch(t, turn, callB, server.URL+pathB, "B8-BEFORE-B-2486")
	togetherAssertUntouchedCall(t, evCap, turn.store, turn.sid, callC, "B8 before-hook refused position")
	togetherAssertUntouchedCall(t, evCap, turn.store, turn.sid, callD, "B8 before-hook untouched suffix")
}

func togetherSiblingAfterHookAbort(t *testing.T) {
	togetherAfterHookAbortCase(t, false)
}

func togetherAfterHookAbortCase(t *testing.T, installedAtEntry bool) {
	const (
		trigger = "exit-b8-after-first"
		sibling = "exit-b8-after-second"
		first   = "/b8-after-first"
		second  = "/b8-after-second"
	)
	gate := newTogetherGate(first, second)
	server, siblingCancelled := togetherObservedCancellationServer(t, gate, first, "B8-AFTER-FIRST-2486", second, "B8-AFTER-SECOND-2486")
	defer gate.releaseAll()
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(trigger, server.URL+first),
		togetherFetchCall(sibling, server.URL+second),
	}).WithText("must not be requested after the abort")
	al := newRepeatStopLoop(t, provider)
	registerTogetherFetchTool(t, al)
	evCap := newTogetherExitCapture(t, al)
	hook := &togetherAfterAbortHook{url: server.URL + first, fired: make(chan struct{})}
	wanted := []string{first, second}
	if installedAtEntry {
		require.NoError(t, al.MountHook(NamedHook("together-after-abort", hook)))
		wanted = []string{first}
	}

	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	entered, ok := waitTogetherPaths(gate, wanted, togetherOverlapWait)
	require.True(t, ok, "B8: required HTTP bodies must be held before the abort; wanted %v, got %v", wanted, entered)
	if !installedAtEntry {
		active := gate.activeCount()
		require.Equal(t, 2, active, "both actual fetch requests are still held before mounting the hook")
		togetherRequireStartedPair(t, evCap, trigger, sibling)
		// B8 (#2486): mount at settlement, after both real fetches have entered.
		require.NoError(t, al.MountHook(NamedHook("together-after-abort", hook)))
	}
	gate.releaseOne(first)
	select {
	case <-hook.fired:
	case <-time.After(togetherOverlapWait):
		t.Fatal("the after-hook did not reject the first fetch while its sibling gate was held")
	}
	require.True(t, turn.wait(togetherSettleWait), "the turn ends after the after-hook abort")
	require.EqualError(t, turn.err, "hook aborted turn during after_tool: together after-hook abort")
	assert.Equal(t, []string{server.URL + first}, hook.observedURLs(), "only the exact trigger reaches the settlement hook")
	assert.Equal(t, turn.err.Error(), togetherWaitError(t, evCap, "hook.after_tool", togetherSettleWait).Message)
	assert.Equal(t, 1, provider.CallCount(), "no further model request after the after-hook abort")
	if installedAtEntry {
		assert.Zero(t, gate.countEntered(second), "a preinstalled interceptor keeps the sibling out of its HTTP body")
		togetherAssertUntouchedCall(t, evCap, turn.store, turn.sid, sibling, "B8 installed interceptor")
	} else {
		togetherRequireRequestCancellation(t, siblingCancelled, second)
	}
	togetherAssertFailedB8Turn(t, evCap, turn, trigger, sibling, !installedAtEntry,
		"hook requested turn abort: together after-hook abort")
}

func togetherSiblingFullWindowExit(t *testing.T) {
	togetherCheckpointExitCase(t, true)
}

var errTogetherCheckpoint = errors.New("fixture 2486: post-append checkpoint read refused")

// togetherCheckpointFaultStore forwards every operation to the real store
// except the first checked view of this turn after the trigger's real append.
// The transcript writer and end receipts remain on the original store.
type togetherCheckpointFaultStore struct {
	*session.UnifiedStore
	key, trigger    string
	inject          bool
	appends, faults atomic.Int32
}

func (s *togetherCheckpointFaultStore) AppendModelMessage(ctx context.Context, key string, in session.ModelAppend) (session.ModelSlot, session.WindowView, error) {
	slot, view, err := s.UnifiedStore.AppendModelMessage(ctx, key, in)
	if err == nil && key == s.key && in.Message.Role == "tool" && in.Message.ToolCallID == s.trigger {
		s.appends.Add(1)
	}
	return slot, view, err
}

func (s *togetherCheckpointFaultStore) WindowView(ctx context.Context, key string) (session.WindowView, error) {
	if s.inject && key == s.key && s.appends.Load() != 0 && s.faults.CompareAndSwap(0, 1) {
		return session.WindowView{}, errTogetherCheckpoint
	}
	return s.UnifiedStore.WindowView(ctx, key)
}

func togetherCheckpointExitCase(t *testing.T, inject bool) {
	const (
		trigger    = "exit-b8-huge" // retain the original checked-in call identity
		sibling    = "exit-b8-full-a"
		first      = "/b8-huge"
		second     = "/b8-full-a"
		firstBody  = "B8-CHECKPOINT-TRIGGER-2486"
		secondBody = "B8-FULL-A-2486"
	)
	gate := newTogetherGate(first, second)
	server, siblingCancelled := togetherObservedCancellationServer(t, gate, first, firstBody, second, secondBody)
	defer gate.releaseAll()
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(trigger, server.URL+first),
		togetherFetchCall(sibling, server.URL+second),
	}).WithText("continued after checkpoint")
	al := newRepeatStopLoop(t, provider)
	registerTogetherFetchTool(t, al)
	evCap := newTogetherExitCapture(t, al)
	var fault *togetherCheckpointFaultStore
	turn := startTogetherTranscriptTurn(t, al, nil, func(run *togetherTurn) {
		realStore, ok := run.inst.Sessions.(*session.UnifiedStore)
		require.True(t, ok, "SETUP: model window must wrap the real session store")
		fault = &togetherCheckpointFaultStore{UnifiedStore: realStore, key: "together-" + run.sid, trigger: trigger, inject: inject}
		run.inst.Sessions = fault
	})
	entered, ok := waitTogetherPaths(gate, []string{first, second}, togetherOverlapWait)
	require.True(t, ok, "B8: both checkpoint-case HTTP requests must enter before the trigger is released; entered %v", entered)
	active := gate.activeCount()
	require.Equal(t, 2, active, "both actual fetch requests are still held before releasing the trigger")
	togetherRequireStartedPair(t, evCap, trigger, sibling)
	assert.Zero(t, fault.appends.Load(), "the trigger's actual model append has not happened while its body is held")
	assert.Zero(t, fault.faults.Load(), "the fault cannot fire before that append")
	gate.releaseOne(first)
	if !inject {
		end := evCap.waitFor(t, "trigger result through the healthy checkpoint", func(e togetherExitEvent) bool {
			return e.kind == EventKindToolExecEnd && e.id == trigger
		}, togetherSettleWait)
		require.False(t, end.isError)
		require.False(t, end.cancelled)
		require.Zero(t, togetherExitCount(evCap.snapshot(), EventKindToolExecEnd, sibling), "same sibling still held when the healthy trigger settles")
		gate.releaseOne(second)
	}
	require.True(t, turn.wait(togetherSettleWait), "the context-window checkpoint case ends without fixture teardown")
	require.EqualValues(t, 1, fault.appends.Load(), "one successful real trigger append")
	if !inject {
		require.NoError(t, turn.err)
		assert.Zero(t, fault.faults.Load())
		assert.Equal(t, 2, provider.CallCount(), "same inputs continue when the checkpoint fault is off")
		togetherAssertSavedOrderedSuccess(t, turn.store, turn.sid, "B8 fault-off", trigger, sibling)
		togetherAssertSavedFetch(t, turn, trigger, server.URL+first, firstBody)
		togetherAssertSavedFetch(t, turn, sibling, server.URL+second, secondBody)
		return
	}
	require.ErrorIs(t, turn.err, errTogetherCheckpoint, "B8: a real post-append checkpoint failure, not model capacity exhaustion")
	assert.EqualValues(t, 1, fault.faults.Load(), "the distinct scoped checkpoint fault is consumed exactly once")
	failure := togetherWaitError(t, evCap, "context_window", togetherSettleWait)
	require.NotEmpty(t, failure.Message, "checkpoint failure is visible on the terminal error frame")
	togetherRequireRequestCancellation(t, siblingCancelled, second)
	togetherAssertFailedB8Turn(t, evCap, turn, trigger, sibling, true, failure.Message)
	assert.Equal(t, 1, provider.CallCount(), "no invented model admission after the checkpoint exit")
}

// togetherObservedCancellationServer holds each real HTTP handler at its
// response boundary. Releasing a gate is not accepted as cancellation proof.
func togetherObservedCancellationServer(t *testing.T, gate *togetherGate, first, firstBody, second, secondBody string) (*httptest.Server, <-chan error) {
	t.Helper()
	cancelled := make(chan error, 1)
	mux := http.NewServeMux()
	for path, body := range map[string]string{first: firstBody, second: secondBody} {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			gate.arrive(path)
			defer gate.leave(path)
			select {
			case <-r.Context().Done():
				if path == second {
					select {
					case cancelled <- r.Context().Err():
					default:
					}
				}
			case <-gate.release[path]:
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				_, _ = io.WriteString(w, body)
			}
		})
	}
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	t.Cleanup(gate.releaseAll)
	return server, cancelled
}

func togetherRequireRequestCancellation(t *testing.T, cancelled <-chan error, path string) {
	t.Helper()
	select {
	case err := <-cancelled:
		require.ErrorIs(t, err, context.Canceled, "request %s cancelled before test cleanup", path)
	case <-time.After(togetherSettleWait):
		t.Fatalf("held request %s did not cancel before fixture cleanup", path)
	}
}

func togetherRequireStartedPair(t *testing.T, evCap *togetherExitCapture, first, second string) {
	t.Helper()
	events := evCap.snapshot()
	for _, id := range []string{first, second} {
		require.Equal(t, 1, togetherExitCount(events, EventKindToolExecStart, id), "one started receipt for %s", id)
		require.Zero(t, togetherExitCount(events, EventKindToolExecEnd, id), "%s still has no end while held", id)
	}
}

func togetherAssertFailedB8Turn(t *testing.T, evCap *togetherExitCapture, turn *togetherTurn, trigger, sibling string, siblingStarted bool, failureText string) {
	t.Helper()
	events := evCap.snapshot()
	end := togetherExitIndex(events, EventKindToolExecEnd, trigger)
	require.GreaterOrEqual(t, end, 0, "trigger ends once with error: %s", togetherExitEventsString(events))
	assert.Equal(t, 1, togetherExitCount(events, EventKindToolExecEnd, trigger))
	assert.True(t, events[end].isError, "trigger never publishes success")
	assert.False(t, events[end].cancelled, "trigger failed; only the sibling is cancelled")
	assert.Equal(t, failureText, events[end].result, "failed trigger's live receipt carries the reason")
	wantIDs, wantStatuses := []string{trigger}, []string{"error"}
	last := end
	if siblingStarted {
		last = togetherExitIndex(events, EventKindToolExecEnd, sibling)
		require.Greater(t, last, end, "cancelled sibling ends after the failed trigger, in reply order")
		assert.Equal(t, 1, togetherExitCount(events, EventKindToolExecEnd, sibling))
		assert.True(t, events[last].isError)
		assert.True(t, events[last].cancelled, "already-started sibling closes as cancelled, not as ordinary error")
		assert.Empty(t, events[last].result, "a cancelled sibling publishes no body result")
		wantIDs = append(wantIDs, sibling)
		wantStatuses = append(wantStatuses, "cancelled")
	}
	terminal := togetherExitIndex(events, EventKindTurnEnd, "")
	require.Greater(t, terminal, last, "terminal event follows all started ends")
	assert.Equal(t, TurnEndStatusError, events[terminal].turnStatus)
	assert.Equal(t, 1, togetherExitCount(events, EventKindTurnEnd, ""))
	assert.Equal(t, 1, togetherExitCount(events, EventKindError, ""), "one terminal error")
	notice := togetherExitIndex(events, EventKindError, "")
	assert.Greater(t, notice, end, "terminal error notice follows the trigger's failed end")
	assert.Less(t, notice, terminal, "terminal error notice precedes TurnEnd")
	calls, err := readTogetherToolCalls(turn.store, turn.sid)
	require.NoError(t, err)
	var ids, statuses []string
	for _, c := range calls {
		if id := string(c.ID); togetherIDInList(id, wantIDs) {
			ids, statuses = append(ids, id), append(statuses, c.Status)
			assert.Empty(t, c.Result, "failed or cancelled %s has no saved success result", id)
			if id == trigger {
				assert.Equal(t, failureText, c.Error, "saved trigger failure keeps the visible reason")
			}
		}
	}
	assert.Equal(t, wantIDs, ids, "exactly one saved terminal record per started call in reply order")
	assert.Equal(t, wantStatuses, statuses)
}

func togetherAssertSavedFetch(t *testing.T, turn *togetherTurn, id, url, body string) {
	t.Helper()
	calls, err := readTogetherToolCalls(turn.store, turn.sid)
	require.NoError(t, err)
	for _, c := range calls {
		if string(c.ID) == id {
			text, ok := c.Result["text"].(string)
			require.True(t, ok, "saved result text for %s", id)
			// The saved fetch text carries the prompt guard's single outer wrapper.
			inner, opened := strings.CutPrefix(text, "[UNTRUSTED_CONTENT]\n")
			require.True(t, opened, "saved fetch %s starts with the complete untrusted-content opening", id)
			inner, closed := strings.CutSuffix(inner, "\n[/UNTRUSTED_CONTENT]")
			require.True(t, closed, "saved fetch %s ends with the complete untrusted-content closing", id)
			var fetched struct {
				URL    string `json:"url"`
				Status int    `json:"status"`
				Text   string `json:"text"`
			}
			require.NoError(t, json.Unmarshal([]byte(inner), &fetched), "saved fetch JSON inside the untrusted-content wrapper for %s", id)
			assert.Equal(t, url, fetched.URL)
			assert.Equal(t, http.StatusOK, fetched.Status)
			assert.Equal(t, body, fetched.Text, "exact individual saved response body for %s", id)
			return
		}
	}
	t.Fatalf("missing saved fetch call %s", id)
}

func togetherOrdinaryCompletionOrder(t *testing.T) {
	const (
		callA = "exit-b8-ordinary-a"
		callB = "exit-b8-ordinary-b"
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if strings.HasSuffix(r.URL.Path, "-a") {
			_, _ = io.WriteString(w, "B8-ORDINARY-A-2486")
			return
		}
		_, _ = io.WriteString(w, "B8-ORDINARY-B-2486")
	}))
	t.Cleanup(server.Close)
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(callA, server.URL+"/ordinary-a"),
		togetherFetchCall(callB, server.URL+"/ordinary-b"),
	}).WithText("ordinary answer")
	al := newRepeatStopLoop(t, provider)
	registerTogetherFetchTool(t, al)
	evCap := newTogetherExitCapture(t, al)
	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	require.True(t, turn.wait(togetherSettleWait), "the ordinary turn completes")
	require.NoError(t, turn.err)
	events := evCap.snapshot()
	endA := togetherExitIndex(events, EventKindToolExecEnd, callA)
	endB := togetherExitIndex(events, EventKindToolExecEnd, callB)
	turnEnd := togetherExitIndex(events, EventKindTurnEnd, "")
	require.GreaterOrEqual(t, endA, 0, "first tool ends: %s", togetherExitEventsString(events))
	require.GreaterOrEqual(t, endB, 0, "second tool ends: %s", togetherExitEventsString(events))
	assert.Less(t, endA, endB, "ends follow reply order: %s", togetherExitEventsString(events))
	assert.Greater(t, turnEnd, endB, "TurnEnd comes after the last tool end: %s", togetherExitEventsString(events))
	assert.Equal(t, TurnEndStatusCompleted, events[turnEnd].turnStatus, "ordinary completion is completed")
}

func togetherParkedCompletionOrder(t *testing.T) {
	const callPark, callLater = "exit-b8-park", "exit-b8-after-park"
	park := &togetherParkTool{}
	probe := newTogetherProbeTool("together_b8_after_park_2486", nil)
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall(callPark, park.Name(), `{}`),
		autoToolCall(callLater, probe.Name(), `{}`),
	}).WithText("must not be requested after the park")
	al := newRepeatStopLoop(t, provider)
	al.RegisterTool(park)
	al.RegisterTool(probe)
	allowToolsForAllAgents(t, al, park.Name(), probe.Name())
	evCap := newTogetherExitCapture(t, al)
	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	require.True(t, turn.wait(togetherSettleWait), "the parked turn ends")
	require.NoError(t, turn.err)
	calls, _, _ := probe.snapshot()
	assert.Zero(t, calls, "the call after the parked tool never starts")
	events := evCap.snapshot()
	endPark := togetherExitIndex(events, EventKindToolExecEnd, callPark)
	turnEnd := togetherExitIndex(events, EventKindTurnEnd, "")
	require.GreaterOrEqual(t, endPark, 0, "the parked call ends: %s", togetherExitEventsString(events))
	assert.Greater(t, turnEnd, endPark, "TurnEnd comes after the parked call's end: %s", togetherExitEventsString(events))
	assert.Equal(t, TurnEndStatusParked, events[turnEnd].turnStatus, "the turn ends parked")
	assert.False(t, evCap.has(EventKindToolExecStart, callLater), "no start event for the call after the park")
	assert.Equal(t, 1, provider.CallCount(), "no further model request on the parked turn")
}

func togetherFailedStartWriteStillRuns(t *testing.T) {
	const (
		callA  = "exit-b8-startfail-a"
		marker = "B8-STARTFAIL-BODY-2486"
	)
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, marker)
	}))
	t.Cleanup(server.Close)
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(callA, server.URL+"/startfail"),
	}).WithText("done")
	al := newRepeatStopLoop(t, provider)
	registerTogetherFetchTool(t, al)
	evCap := newTogetherExitCapture(t, al)
	hook := &togetherBlockBeforeStartHook{
		tool: "fetch_url", argPart: "/startfail",
		reached: make(chan struct{}), proceed: make(chan struct{}),
	}
	defer hook.release()
	require.NoError(t, al.MountHook(NamedHook("together-start-write-fail", hook)))

	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	select {
	case <-hook.reached:
	case <-time.After(togetherSettleWait):
		hook.release()
		turn.wait(togetherSettleWait)
		require.Fail(t, "SETUP: the normal BeforeTool hook must run before the start write")
		return
	}
	_, restore := togetherBlockTranscript(t, turn.store, turn.sid)
	hook.release()
	require.True(t, turn.wait(togetherSettleWait), "the turn with a failed start write ends")
	restore()
	assert.Equal(t, int32(1), hits.Load(), "the call body still runs after its start write failed")
	_ = togetherWaitError(t, evCap, "session_save", togetherSettleWait)
}

func togetherFailedEndWriteKeepsPrefix(t *testing.T) {
	const (
		callA  = "exit-b8-endfail-a"
		pathA  = "/endfail-a"
		marker = "B8-ENDFAIL-BODY-2486"
	)
	gate := newTogetherGate(pathA)
	t.Cleanup(gate.releaseAll)
	server := togetherFetchGateServer(t, gate, map[string]string{pathA: marker}, nil)
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(callA, server.URL+pathA),
	}).WithText("done")
	al := newRepeatStopLoop(t, provider)
	registerTogetherFetchTool(t, al)
	evCap := newTogetherExitCapture(t, al)
	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	entered, ok := waitTogetherPaths(gate, []string{pathA}, togetherSettleWait)
	require.True(t, ok, "the body enters: %v", entered)

	path := filepath.Join(turn.store.BaseDir(), turn.sid, "transcript.jsonl")
	beforeBytes, err := os.ReadFile(path)
	require.NoError(t, err, "SETUP: the start receipt is saved before the body entered")
	status, n := togetherSavedStatus(t, turn.store, turn.sid, callA)
	require.Equal(t, 1, n, "SETUP: one saved start receipt")
	require.Equal(t, "running", status, "SETUP: the saved start is running")

	_, restore := togetherBlockTranscript(t, turn.store, turn.sid)
	gate.releaseOne(pathA)
	require.True(t, turn.wait(togetherSettleWait), "the turn ends after the failed end write")
	restore()

	events := evCap.snapshot()
	turnEnd := togetherExitIndex(events, EventKindTurnEnd, "")
	require.GreaterOrEqual(t, turnEnd, 0, "the turn ends with a terminal receipt: %s", togetherExitEventsString(events))
	assert.Equal(t, TurnEndStatusError, events[turnEnd].turnStatus,
		"a failed end write ends the turn as failed, never as completed: %s", togetherExitEventsString(events))
	visibleError := false
	for _, ev := range events {
		if ev.kind == EventKindError && strings.TrimSpace(ev.errPayload.Message) != "" {
			visibleError = true
		}
	}
	assert.True(t, visibleError, "the failed end write shows a visible error, not silent completion: %s", togetherExitEventsString(events))

	afterBytes, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(beforeBytes), string(afterBytes), "the saved start is unchanged after the failed end write")
	status, n = togetherSavedStatus(t, turn.store, turn.sid, callA)
	assert.Equal(t, 1, n, "no second record was appended")
	assert.Equal(t, "running", status, "the saved start stays without an end and is never claimed")
}

func togetherOrphanStartInterrupted(t *testing.T) {
	f := newUAT6cTranscriptFixture(t)
	f.begin(t)
	beforeStatus, beforeN := togetherSavedStatus(t, f.store, f.sid, string(uat6cCall))
	require.Equal(t, 1, beforeN, "SETUP: one saved start record")
	require.Equal(t, "running", beforeStatus, "SETUP: the saved start is running")
	f.reopen(t)

	var notices []string
	rec := &SteerBootRecovery{Sessions: f.store}
	require.NoError(t, rec.interruptRunningToolCalls(f.sid, func(key, text string) {
		notices = append(notices, key+": "+text)
	}), "the real boot recovery call settles the orphan start")
	assert.Empty(t, notices, "the boot interrupt succeeds without a notice")

	status, n := togetherSavedStatus(t, f.store, f.sid, string(uat6cCall))
	assert.Equal(t, 1, n, "the orphan start keeps exactly one call record")
	assert.Equal(t, "interrupted", status, "after restart the saved start without an end reloads as interrupted")

	// A second reload sees the same interrupted record; a second boot call has
	// nothing left to settle and never reruns or duplicates the call.
	f.reopen(t)
	status, n = togetherSavedStatus(t, f.store, f.sid, string(uat6cCall))
	assert.Equal(t, 1, n, "reload does not duplicate the call")
	assert.Equal(t, "interrupted", status, "reload keeps the interrupted status")
	rec = &SteerBootRecovery{Sessions: f.store}
	require.NoError(t, rec.interruptRunningToolCalls(f.sid, func(key, text string) {
		notices = append(notices, key+": "+text)
	}))
	assert.Empty(t, notices, "no second interrupt notice")
	status, n = togetherSavedStatus(t, f.store, f.sid, string(uat6cCall))
	assert.Equal(t, 1, n, "the tool is never rerun or written twice")
	assert.Equal(t, "interrupted", status, "the terminal interrupted status stays")
}

// ---------------------------------------------------------------------------
// B9 — browser_steps between lookups (guard)
// ---------------------------------------------------------------------------

// TestToolCallsTogether_BrowserStepsStayOrdered covers B9: browser_steps
// between lookups runs alone, and a Stop or new input inside its steps keeps
// one outer receipt and no crossed barrier.
func TestToolCallsTogether_BrowserStepsStayOrdered(t *testing.T) {
	t.Run("steps between lookups block the later lookup", togetherBrowserStepsBarrier)
	t.Run("Stop inside steps keeps one outer receipt and blocks the later lookup", togetherBrowserStepsStopInside)
}

func togetherBrowserStepsBarrier(t *testing.T) {
	const (
		callBefore = "b9-before"
		callSteps  = "b9-steps"
		callAfter  = "b9-after"
	)
	gate := newTogetherGate("/b9-after")
	t.Cleanup(gate.releaseAll)
	b9mux := http.NewServeMux()
	b9mux.HandleFunc("/b9-before", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "B9-BEFORE-2486")
	})
	b9mux.HandleFunc("/b9-after", func(w http.ResponseWriter, r *http.Request) {
		gate.arrive("/b9-after")
		defer gate.leave("/b9-after")
		gate.holdContext(r.Context(), "/b9-after")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "B9-AFTER-2486")
	})
	server := httptest.NewServer(b9mux)
	t.Cleanup(server.Close)

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(callBefore, server.URL+"/b9-before"),
		autoToolCall(callSteps, "browser_steps", parityS022StepsJSON(
			stepJSON("browser_navigate", `{"url":"https://shop.example"}`),
			stepJSON("browser_click", `{"text":"Add"}`),
		)),
		togetherFetchCall(callAfter, server.URL+"/b9-after"),
	}).WithText("done after steps")
	al, _ := parityS022Loop(t, provider, true, false, nil)
	fetchTool, err := tools.NewWebFetchToolWithConfig(50_000, "", "", 0, []string{"127.0.0.0/8"})
	require.NoError(t, err)
	al.RegisterTool(fetchTool)
	stepsEntered := make(chan struct{})
	stepsRelease := make(chan struct{})
	var once sync.Once
	releaseSteps := func() { once.Do(func() { close(stepsRelease) }) }
	t.Cleanup(releaseSteps)
	stubs := parityS022StubSteps(t, al, []string{"browser_navigate", "browser_click"}, map[string]string{
		"browser_steps": "allow", "browser_navigate": "allow", "browser_click": "allow", "fetch_url": "allow",
	})
	var enteredOnce sync.Once
	stubs["browser_navigate"].fn = func(ctx context.Context, _ map[string]any) *tools.ToolResult {
		enteredOnce.Do(func() { close(stepsEntered) })
		select {
		case <-stepsRelease:
		case <-ctx.Done():
		}
		return &tools.ToolResult{ForLLM: "browser_navigate done"}
	}

	evCap := newTogetherExitCapture(t, al)
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, err := al.processDirectPrimaryForTest(ctx, "look up, then steps, then look up again", "together-b9-barrier")
		done <- err
	}()
	select {
	case <-stepsEntered:
	case <-time.After(togetherSettleWait):
		releaseSteps()
		<-done
		t.Fatalf("SETUP: the browser_steps call never entered its first step")
	}
	<-time.After(togetherAbsenceWindow)
	assert.Equal(t, 0, gate.countEntered("/b9-after"),
		"a lookup sent after browser_steps must not enter while steps are running (no crossed barrier)")
	events := evCap.snapshot()
	endBefore := togetherExitIndex(events, EventKindToolExecEnd, callBefore)
	startSteps := togetherExitIndex(events, EventKindToolExecStart, callSteps)
	require.GreaterOrEqual(t, endBefore, 0, "the earlier lookup ends: %s", togetherExitEventsString(events))
	require.GreaterOrEqual(t, startSteps, 0, "browser_steps starts: %s", togetherExitEventsString(events))
	assert.Less(t, endBefore, startSteps, "the earlier lookup settles before browser_steps starts: %s", togetherExitEventsString(events))
	assert.Equal(t, 0, togetherExitCount(events, EventKindToolExecStart, callAfter), "the later lookup has not started")

	releaseSteps()
	enteredAfter, ok := waitTogetherPaths(gate, []string{"/b9-after"}, togetherSettleWait)
	require.True(t, ok, "the later lookup enters its body after the steps are released: %v", enteredAfter)
	gate.releaseOne("/b9-after")
	select {
	case err := <-done:
		require.NoError(t, err, "the turn completes after the steps are released")
	case <-time.After(togetherSettleWait):
		t.Fatalf("the turn did not finish after the steps were released")
	}
	events = evCap.snapshot()
	endSteps := togetherExitIndex(events, EventKindToolExecEnd, callSteps)
	startAfter := togetherExitIndex(events, EventKindToolExecStart, callAfter)
	require.GreaterOrEqual(t, endSteps, 0, "browser_steps has one outer end: %s", togetherExitEventsString(events))
	require.GreaterOrEqual(t, startAfter, 0, "the later lookup starts after the steps: %s", togetherExitEventsString(events))
	assert.Less(t, endSteps, startAfter, "the later lookup waits for the outer browser_steps outcome: %s", togetherExitEventsString(events))
	assert.Equal(t, 1, togetherExitCount(events, EventKindToolExecStart, callSteps), "one outer start receipt for browser_steps")
	assert.Equal(t, 1, togetherExitCount(events, EventKindToolExecEnd, callSteps), "one outer end receipt for browser_steps")
}

func togetherBrowserStepsStopInside(t *testing.T) {
	lateHardCut(t)
	const (
		callBefore = "b9-stop-before"
		callSteps  = "b9-stop-steps"
		callAfter  = "b9-stop-after"
	)
	gate := newTogetherGate("/b9-stop-after")
	t.Cleanup(gate.releaseAll)
	b9mux := http.NewServeMux()
	b9mux.HandleFunc("/b9-stop-before", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "B9-STOP-BEFORE-2486")
	})
	b9mux.HandleFunc("/b9-stop-after", func(w http.ResponseWriter, r *http.Request) {
		gate.arrive("/b9-stop-after")
		defer gate.leave("/b9-stop-after")
		gate.holdContext(r.Context(), "/b9-stop-after")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "B9-STOP-AFTER-2486")
	})
	server := httptest.NewServer(b9mux)
	t.Cleanup(server.Close)

	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(callBefore, server.URL+"/b9-stop-before"),
		autoToolCall(callSteps, "browser_steps", parityS022StepsJSON(
			stepJSON("browser_navigate", `{"url":"https://shop.example"}`),
			stepJSON("browser_click", `{"text":"Add"}`),
		)),
		togetherFetchCall(callAfter, server.URL+"/b9-stop-after"),
	}).WithText("done")
	al, _ := parityS022Loop(t, provider, true, false, nil)
	fetchTool, err := tools.NewWebFetchToolWithConfig(50_000, "", "", 0, []string{"127.0.0.0/8"})
	require.NoError(t, err)
	al.RegisterTool(fetchTool)
	stubs := parityS022StubSteps(t, al, []string{"browser_navigate", "browser_click"}, map[string]string{
		"browser_steps": "allow", "browser_navigate": "allow", "browser_click": "allow", "fetch_url": "allow",
	})
	var accepted atomic.Bool
	stubs["browser_navigate"].fn = func(ctx context.Context, _ map[string]any) *tools.ToolResult {
		accepted.Store(pressStop(al))
		return &tools.ToolResult{ForLLM: "browser_navigate done"}
	}
	evCap := newTogetherExitCapture(t, al)
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, err := al.processDirectPrimaryForTest(ctx, "look up, stop inside steps", "together-b9-stop")
		done <- err
	}()
	select {
	case err := <-done:
		require.NoError(t, err, "the stopped turn ends cleanly")
	case <-time.After(togetherSettleWait):
		t.Fatalf("the stopped turn did not finish; accepted Stop=%v", accepted.Load())
	}
	require.True(t, accepted.Load(), "Stop inside the steps is accepted")
	assert.Equal(t, int32(1), stubs["browser_navigate"].callCount(), "the running step ran once")
	assert.Equal(t, int32(0), stubs["browser_click"].callCount(), "no later step starts after the Stop")
	assert.Equal(t, 0, gate.countEntered("/b9-stop-after"), "a lookup after the stopped steps never enters")
	events := evCap.snapshot()
	assert.Equal(t, 1, togetherExitCount(events, EventKindToolExecStart, callSteps), "one outer start receipt for browser_steps")
	assert.Equal(t, 1, togetherExitCount(events, EventKindToolExecEnd, callSteps), "one outer end receipt for browser_steps, not one per step; events: %s", togetherExitEventsString(events))
	assert.Equal(t, 0, togetherExitCount(events, EventKindToolExecStart, callAfter), "the later lookup has no start receipt on the stopped turn")
	assert.Equal(t, 1, provider.CallCount(), "no further model request after the Stop inside steps")
}
