package agent

// B13 (#2486 saving boundary, spec S2.4/R6,
// docs/internal/specs/2486-tool-calls-together.md).
//
// The spec says #2486 adds no hook or stub: whichever epic lands second adds
// the calls to WaitSaved and proves B13. The agreed seam (issue #2487) is
// session.UnifiedStore.WaitSaved(ctx, sessionID) error and the per-instance
// SetSyncChatFileForTest(func(*os.File) error) that holds or fails the disk
// confirmation. On a build without that seam this test compiles and fails
// loudly as BLOCKED instead of skipping; on the second landing it runs the
// real turn:
//
//   - hold confirmation after the writes: the next model request and the live
//     result still progress, but turn completion, "done" and final delivery
//     wait until confirmation is released;
//   - release confirmation: the turn completes and delivers its final answer;
//   - inject a confirmation error: one visible save error, failed turn, no
//     turn retry and no successful final delivery;
//   - ordinary Stop after the last tool end: Stop completion waits for the
//     held confirmation.
//
// Expected values come from the spec, never from the implementation. The
// gates live on the real store confirmation (the seam) and in the real fetch
// body; only the model provider and the local HTTP server are scripted.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const (
	savingFinalAnswer = "TOGETHER-B13-FINAL-ANSWER-2486"
	savingBodyMarker  = "TOGETHER-B13-BODY-RESULT-2486"
	savingCallID      = "t2486-b13-call-1"
)

// savingConfirmationSeam resolves the two agreed #2487 methods by reflection
// so this file compiles on the #2486-only build. It fails loudly as BLOCKED
// when the seam is absent.
func savingConfirmationSeam(t *testing.T, store *session.UnifiedStore) reflect.Value {
	t.Helper()
	require.NotNil(t, store, "SETUP: the loop must have its shared session store")
	waitType := reflect.TypeOf(func(context.Context, string) error { return nil })
	hookType := reflect.TypeOf(func(*os.File) error { return nil })
	setType := reflect.TypeOf(func(func(*os.File) error) {})

	value := reflect.ValueOf(store)
	wait := value.MethodByName("WaitSaved")
	set := value.MethodByName("SetSyncChatFileForTest")

	var missing []string
	if !wait.IsValid() {
		missing = append(missing, "session.UnifiedStore.WaitSaved")
	} else if wait.Type() != waitType {
		t.Fatalf("BLOCKED: session.UnifiedStore.WaitSaved has signature %s, expected %s — required by spec B13 (S2.4/R6, saving boundary on the second landing with #2487)",
			wait.Type(), waitType)
	}
	if !set.IsValid() {
		missing = append(missing, "session.UnifiedStore.SetSyncChatFileForTest")
	} else if set.Type() != setType {
		t.Fatalf("BLOCKED: session.UnifiedStore.SetSyncChatFileForTest has signature %s, expected %s — required by spec B13 (S2.4/R6, saving boundary on the second landing with #2487)",
			set.Type(), setType)
	}
	if len(missing) > 0 {
		t.Fatalf("BLOCKED: %s not implemented — required by spec B13 (S2.4/R6, saving boundary on the second landing with #2487); the #2486 build adds no hook or stub",
			strings.Join(missing, ", "))
	}
	return set
}

// savingConfirmationGate is the installed per-store confirmation hook. The
// first call signals reached and then blocks until release; every call made
// after release returns the injected error when refuse is set.
type savingConfirmationGate struct {
	calls       atomic.Int32
	reached     chan struct{}
	release     chan struct{}
	releaseOnce sync.Once
	reachOnce   sync.Once
	refuse      atomic.Bool
}

func newSavingConfirmationGate() *savingConfirmationGate {
	return &savingConfirmationGate{reached: make(chan struct{}), release: make(chan struct{})}
}

func (g *savingConfirmationGate) hook(_ *os.File) error {
	g.calls.Add(1)
	g.reachOnce.Do(func() { close(g.reached) })
	<-g.release
	if g.refuse.Load() {
		return errors.New("injected disk confirmation failure (B13)")
	}
	return nil
}

func (g *savingConfirmationGate) install(t *testing.T, setSync reflect.Value) {
	t.Helper()
	setSync.Call([]reflect.Value{reflect.ValueOf(g.hook)})
}

func (g *savingConfirmationGate) releaseAll() {
	g.releaseOnce.Do(func() { close(g.release) })
}

func (g *savingConfirmationGate) waitReached(t *testing.T, what string) {
	t.Helper()
	select {
	case <-g.reached:
	case <-time.After(togetherSettleWait):
		t.Fatalf("the disk confirmation hook was never reached while waiting for %s (hook calls=%d) — spec B13 requires the real turn to confirm its writes through the store seam",
			what, g.calls.Load())
	}
}

// savingOutbound records what the loop publishes on its outbound bus channel.
type savingOutbound struct {
	mu   sync.Mutex
	msgs []string
}

func observeSavingOutbound(t *testing.T, al *AgentLoop) *savingOutbound {
	t.Helper()
	o := &savingOutbound{}
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		for {
			select {
			case m := <-al.bus.OutboundChan():
				o.mu.Lock()
				o.msgs = append(o.msgs, m.Content)
				o.mu.Unlock()
			case <-stop:
				return
			}
		}
	}()
	return o
}

func (o *savingOutbound) snapshot() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.msgs...)
}

func (o *savingOutbound) hasContent(needle string) bool {
	for _, content := range o.snapshot() {
		if strings.Contains(content, needle) {
			return true
		}
	}
	return false
}

func (o *savingOutbound) waitContent(t *testing.T, what, needle string) {
	t.Helper()
	deadline := time.Now().Add(togetherSettleWait)
	for {
		if o.hasContent(needle) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s: no outbound message contains %q; outbound=%v", what, needle, o.snapshot())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// startSavingBoundaryTurn starts a real turn that delivers its final reply to
// the webchat channel, wired to the loop's shared store. It mirrors
// startTogetherTranscriptTurn and additionally sets SendResponse so the final
// chat-app delivery is observable on the bus.
func startSavingBoundaryTurn(t *testing.T, al *AgentLoop, onReady func(*togetherTurn)) *togetherTurn {
	t.Helper()
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "SETUP: the test agent must be registered")
	store := al.GetSessionStore()
	require.NotNil(t, store, "SETUP: the loop must have its shared session store")
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err, "SETUP: create the transcript session")
	run := &togetherTurn{al: al, inst: inst, store: store, sid: meta.ID, done: make(chan struct{})}
	if onReady != nil {
		onReady(run)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	go func() {
		defer close(run.done)
		run.resp, run.err = al.runAgentLoop(ctx, inst, processOptions{
			SessionKey:          "saving-" + meta.ID,
			Channel:             "webchat",
			ChatID:              meta.ID,
			UserMessage:         "run the scripted tool call",
			DefaultResponse:     defaultResponse,
			TranscriptSessionID: meta.ID,
			TranscriptStore:     store,
			SendResponse:        true,
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-run.done:
		case <-time.After(15 * time.Second):
			t.Errorf("turn %s did not finish within 15s of cleanup", meta.ID)
		}
	})
	return run
}

// waitSavingProgress waits until, with confirmation still held, the scripted
// tool has ended and the turn has sent its next (second) model request.
func waitSavingProgress(t *testing.T, gate *savingConfirmationGate, evCap *togetherExitCapture, provider *testutil.ScenarioProvider, callID string) {
	t.Helper()
	gate.waitReached(t, "next model request and live result progress")
	deadline := time.Now().Add(togetherSettleWait)
	for {
		if provider.CallCount() >= 2 && evCap.has(EventKindToolExecEnd, callID) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("with disk confirmation held after the writes (hook calls=%d), the next model request and live result progress did not happen within %s: model calls=%d, tool end observed=%v — spec B13 requires written results to reach the next model request and live chat without waiting for confirmation",
				gate.calls.Load(), togetherSettleWait, provider.CallCount(), evCap.has(EventKindToolExecEnd, callID))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// savingBoundaryFixture builds one scripted single-call turn with a real
// fetch body, a real event capture and the confirmation hook installed.
func savingBoundaryFixture(t *testing.T) (al *AgentLoop, provider *testutil.ScenarioProvider, turn *togetherTurn, gate *savingConfirmationGate, evCap *togetherExitCapture, out *savingOutbound) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(savingBodyMarker))
	}))
	t.Cleanup(server.Close)

	provider = testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(savingCallID, server.URL+"/b13"),
	}).WithText(savingFinalAnswer)
	al = newRepeatStopLoop(t, provider)
	registerTogetherFetchTool(t, al)
	evCap = newTogetherExitCapture(t, al)
	out = observeSavingOutbound(t, al)
	gate = newSavingConfirmationGate()
	t.Cleanup(gate.releaseAll)
	setSync := savingConfirmationSeam(t, al.GetSessionStore())
	turn = startSavingBoundaryTurn(t, al, func(*togetherTurn) {
		gate.install(t, setSync)
	})
	return al, provider, turn, gate, evCap, out
}

func TestToolCallsTogether_SavingBoundary(t *testing.T) {
	// Fail loudly when the second-landing seam is not in this build.
	store := newRepeatStopLoop(t, testutil.NewScenario().WithText("seam probe")).GetSessionStore()
	savingConfirmationSeam(t, store)

	t.Run("held confirmation keeps live progress and holds completion", func(t *testing.T) {
		_, provider, turn, gate, evCap, out := savingBoundaryFixture(t)

		waitSavingProgress(t, gate, evCap, provider, savingCallID)

		// Completion, turn end and final chat delivery must all wait for the
		// held confirmation.
		select {
		case <-turn.done:
			t.Fatalf("the turn completed while disk confirmation was still held (hook calls=%d) — spec B13 requires done and final delivery to wait after WaitSaved",
				gate.calls.Load())
		case <-time.After(togetherAbsenceWindow):
		}
		if evCap.has(EventKindTurnEnd, "") {
			t.Fatalf("the turn end event fired while disk confirmation was still held — spec B13 requires the turn not to report completion before WaitSaved")
		}
		assert.False(t, out.hasContent(savingFinalAnswer), "final chat delivery must wait for disk confirmation; outbound=%v", out.snapshot())

		gate.releaseAll()
		require.True(t, turn.wait(togetherSettleWait), "the turn completes once disk confirmation is released")
		require.NoError(t, turn.err, "a confirmed turn finishes without error")
		assert.Equal(t, savingFinalAnswer, turn.resp, "the final answer is returned after confirmation")
		out.waitContent(t, "the final chat delivery after released confirmation", savingFinalAnswer)

		events := evCap.snapshot()
		endIdx := togetherExitIndex(events, EventKindToolExecEnd, savingCallID)
		turnEndIdx := togetherExitIndex(events, EventKindTurnEnd, "")
		require.GreaterOrEqual(t, endIdx, 0, "the tool call must settle with an end event; events: %s", togetherExitEventsString(events))
		require.Greater(t, turnEndIdx, endIdx, "the turn end comes after the last tool end; events: %s", togetherExitEventsString(events))
		status, count := togetherSavedStatus(t, turn.store, turn.sid, savingCallID)
		assert.Equal(t, 1, count, "exactly one saved end receipt for the started call")
		assert.Equal(t, "success", status, "the confirmed call is saved as success")
	})

	t.Run("injected confirmation error is one visible save error and a failed turn", func(t *testing.T) {
		_, provider, turn, gate, evCap, out := savingBoundaryFixture(t)

		waitSavingProgress(t, gate, evCap, provider, savingCallID)
		gate.refuse.Store(true)
		gate.releaseAll()
		require.True(t, turn.wait(togetherSettleWait), "an injected confirmation error ends the turn")
		require.Error(t, turn.err, "a failed disk confirmation must make the turn fail, not report success")
		assert.Empty(t, turn.resp, "no successful final reply is returned after a confirmation failure")
		assert.Equal(t, 2, provider.CallCount(), "the failed turn is not retried with another model request")
		assert.False(t, out.hasContent(savingFinalAnswer), "no final chat delivery after a confirmation failure; outbound=%v", out.snapshot())

		events := evCap.snapshot()
		saveErrors := 0
		for _, e := range events {
			if e.kind == EventKindError && e.errPayload.Stage == "session_save" {
				saveErrors++
				assert.NotEmpty(t, e.errPayload.Message, "the visible save error carries user-facing copy")
			}
		}
		assert.Equal(t, 1, saveErrors, "exactly one visible save error for the failed confirmation; events: %s", togetherExitEventsString(events))
		require.Equal(t, 1, togetherExitCount(events, EventKindTurnEnd, ""), "exactly one turn end for the failed turn; events: %s", togetherExitEventsString(events))
		turnStatuses := make([]TurnEndStatus, 0, 1)
		for _, e := range events {
			if e.kind == EventKindTurnEnd {
				turnStatuses = append(turnStatuses, e.turnStatus)
			}
		}
		assert.Equal(t, []TurnEndStatus{TurnEndStatusError}, turnStatuses, "the turn ends as failed, never completed")
	})

	t.Run("Stop completion waits for held confirmation after the last tool end", func(t *testing.T) {
		lateHardCut(t)
		bodyGate := newTogetherGate("/b13-stop")
		t.Cleanup(bodyGate.releaseAll)
		server := togetherFetchGateServer(t, bodyGate, map[string]string{"/b13-stop": savingBodyMarker}, nil)
		provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
			togetherFetchCall(savingCallID, server.URL+"/b13-stop"),
		}).WithText(savingFinalAnswer)
		al := newRepeatStopLoop(t, provider)
		registerTogetherFetchTool(t, al)
		evCap := newTogetherExitCapture(t, al)
		gate := newSavingConfirmationGate()
		t.Cleanup(gate.releaseAll)
		setSync := savingConfirmationSeam(t, al.GetSessionStore())
		turn := startSavingBoundaryTurn(t, al, func(*togetherTurn) {
			gate.install(t, setSync)
		})

		entered, ok := waitTogetherPaths(bodyGate, []string{"/b13-stop"}, togetherSettleWait)
		if !ok {
			bodyGate.releaseAll()
			turn.wait(togetherSettleWait)
			t.Fatalf("the tool body did not enter before Stop; entered=%v", entered)
		}
		gate.waitReached(t, "Stop after the last tool end")
		require.True(t, pressStop(al), "Stop is accepted while the tool body is running")
		bodyGate.releaseOne("/b13-stop")
		evCap.waitFor(t, "end of the tool body while confirmation is held", func(e togetherExitEvent) bool {
			return e.kind == EventKindToolExecEnd && e.id == savingCallID
		}, togetherSettleWait)

		// The last tool end is already recorded, but the held confirmation
		// must keep Stop from completing.
		select {
		case <-turn.done:
			t.Fatalf("Stop completed while disk confirmation was still held (hook calls=%d) — spec B13 requires Stop completion to wait after the last tool end",
				gate.calls.Load())
		case <-time.After(togetherAbsenceWindow):
		}

		gate.releaseAll()
		require.True(t, turn.wait(togetherSettleWait), "Stop completes once disk confirmation is released")
		events := evCap.snapshot()
		endIdx := togetherExitIndex(events, EventKindToolExecEnd, savingCallID)
		turnEndIdx := togetherExitIndex(events, EventKindTurnEnd, "")
		require.GreaterOrEqual(t, endIdx, 0, "the tool body end is recorded; events: %s", togetherExitEventsString(events))
		require.Greater(t, turnEndIdx, endIdx, "Stop completion comes after the last tool end; events: %s", togetherExitEventsString(events))
		status, count := togetherSavedStatus(t, turn.store, turn.sid, savingCallID)
		assert.Equal(t, 1, count, "the entered call keeps one saved receipt across Stop")
		assert.NotEmpty(t, status, "the entered call's saved status is recorded")
	})
}
