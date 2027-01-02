// Chat-saving review tests: one failing test for each fault the code and
// silent-failure reviews found in the saving change, written from
// docs/internal/specs/chat-saving-spec.md (FR-002 S3/S4, the wait table and
// the retake checklist) — not from a repair.

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// savAReviewHoldChatFile replaces the store's sync hook so that the first
// confirmation of baseName inside sessionID's folder blocks on gate. Every
// other confirmation still runs through the ledger. entered closes when the
// held confirmation is reached.
func savAReviewHoldChatFile(store *session.UnifiedStore, ledger *savALedger, sessionID, baseName string, entered chan struct{}, gate <-chan struct{}) {
	ledger.install(store)
	var once sync.Once
	store.SetSyncChatFileForTest(func(f *os.File, syncFn func() error) error {
		name := f.Name()
		if filepath.Base(name) == baseName {
			if rel, err := filepath.Rel(store.BaseDir(), name); err == nil {
				parts := strings.Split(rel, string(os.PathSeparator))
				if len(parts) > 0 && parts[0] == sessionID {
					call := ledger.record(f)
					once.Do(func() { close(entered) })
					<-gate
					err = syncFn()
					ledger.markReturned(call.Seq, err)
					return err
				}
			}
		}
		return ledger.hook(f, syncFn)
	})
}

// savAReviewDispositionWaits polls the chat's discarded-input labels until id
// is recorded as discarded before delivery.
func savAReviewDispositionWaits(t *testing.T, store *session.UnifiedStore, sessionID, id string) {
	t.Helper()
	deadline := time.Now().Add(savAGuard)
	for {
		labels, err := store.InputDispositions(sessionID)
		if err == nil {
			if got, ok := labels[id]; ok && got.State == session.InputStateDiscarded && got.Reason == session.InputReasonStoppedBeforeDelivery {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the message %q discarded by the Stop was never labelled discarded before delivery (labels=%v, err=%v)", id, labels, err)
		}
		time.Sleep(savAWindow / 10)
	}
}

func TestStopInterruptsRunningToolWhenDiscardLabelSaveHangs(t *testing.T) {
	tool := &savAInterruptibleTool{name: "saving_review_stop_tool", started: make(chan struct{}), ctxDone: make(chan struct{})}
	provider := &savAToolCallProvider{toolName: tool.name}
	al, busRef, sessionID := savANewToolAgentHarness(t, provider, tool)
	store := al.GetSessionStore()
	require.NotNil(t, store)

	tap := newSavATurnEndTap(sessionID)
	al.SetEventSyncTap(tap.tap)
	t.Cleanup(func() { al.SetEventSyncTap(nil) })

	gate := make(chan struct{})
	var gateOnce sync.Once
	releaseGate := func() { gateOnce.Do(func() { close(gate) }) }
	t.Cleanup(releaseGate)

	ledger := newSavALedger()
	entered := make(chan struct{})
	savAReviewHoldChatFile(store, ledger, sessionID, "input_dispositions.jsonl", entered, gate)
	tap.setLedger(ledger)

	savAPublishUserMessage(t, busRef, sessionID, "run the waiting tool")
	savAWaitChan(t, tool.started, 10*time.Second, "the running tool did not start")

	// A typed follow-up waits in the session's queue while the tool runs, so
	// the Stop has a message to discard and label.
	live := al.liveTurnForSession(sessionID)
	require.NotNil(t, live, "SETUP: the running tool's turn must be live")
	scope := live.sessionKey
	if scope == "" {
		scope = "agent:mia:session:" + sessionID
	}
	_, _, eerr := al.enqueueHumanSteeringMessage(scope, "mia",
		providers.Message{Role: "user", Content: "typed while the tool runs"}, "typed-queued-1")
	require.NoError(t, eerr, "SETUP: the typed message must wait in the session's queue")

	type stopOutcome struct {
		res StopResult
		err error
	}
	stopped := make(chan stopOutcome, 1)
	go func() {
		res, serr := al.StopSession(context.Background(), StopRequest{
			SessionID: sessionID,
			By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "saving-review-user"},
			Channel:   "web",
		})
		stopped <- stopOutcome{res, serr}
	}()

	savAWaitChan(t, entered, savAGuard,
		"the discarded-input label's confirmation was never reached through the store's confirmation path (seam never reached)")

	select {
	case out := <-stopped:
		require.NoError(t, out.err, "Stop must be accepted while the label's save hangs")
	case <-time.After(savAStopGuard):
		t.Fatalf("Stop was not answered within %s while the discarded-input label's save hung: the Stop waits for the label before it interrupts the running tool", savAStopGuard)
	}
	savAWaitChan(t, tool.ctxDone, 5*time.Second,
		"the running tool was not interrupted at once while the discarded-input label's save hung")

	releaseGate()
	savAReviewDispositionWaits(t, store, sessionID, "typed-queued-1")
	status, _ := savAWaitTurnEnd(t, tap, 10*time.Second, "the stopped turn never emitted its end-of-turn signal")
	assert.NotEqual(t, TurnEndStatusCompleted, status, "a stopped turn must not report a completed status")
	assert.Empty(t, tap.guidanceErrors(), "the label's slow save must not show a save error")
}

func TestStopAllStopsNextChatWhenRootDiscardLabelSaveHangs(t *testing.T) {
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	al, _ := newSteerAL(t)
	wireSteerCompletionDeps(t, al)
	al.GetConfig().Performance.MaxParallelAgents = 2
	al.GetConfig().Performance.MaxDelegationDepth = 1
	provider := &u15OwnerTailProvider{}
	for i := 0; i < 2; i++ {
		gate := &originalGraceProvider{entered: make(chan struct{}), softCancelled: make(chan struct{}), release: make(chan struct{})}
		provider.gates = append(provider.gates, gate)
		t.Cleanup(gate.open)
	}
	instance, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok, "SETUP: the fixture's agent must be registered")
	instance.Provider = provider
	root := rootLaunchWithGoal(t, al)
	dispatchChild(t, al, root.SessionID, root.Generation, true)
	childID := ""
	for i, gate := range provider.gates {
		if i > 0 {
			child := launchGoalBearingChild(t, al, root.SessionID, "review-stopall-helper", goalChildLaunchOptions{live: true})
			childID = child.SessionID
		}
		select {
		case <-gate.entered:
		case <-time.After(5 * time.Second):
			t.Fatalf("SETUP: owner %d never entered its provider", i)
		}
	}
	rootTS := al.getActiveTurnState(root.SessionID)
	childTS := al.getActiveTurnState(childID)
	require.NotNil(t, rootTS, "SETUP: the root must have a live turn")
	require.NotNil(t, childTS, "SETUP: the helper must have a live turn")

	store := al.GetSessionStore()
	require.NotNil(t, store)

	scope := rootTS.sessionKey
	if scope == "" {
		scope = root.SessionID
	}
	if _, _, eerr := al.enqueueHumanSteeringMessage(scope, testDefaultAgentID,
		providers.Message{Role: "user", Content: "typed while both chats are busy"}, "typed-stopall-1"); eerr != nil {
		t.Fatalf("SETUP: enqueue typed message: %v", eerr)
	}

	gate := make(chan struct{})
	var gateOnce sync.Once
	releaseGate := func() { gateOnce.Do(func() { close(gate) }) }
	t.Cleanup(releaseGate)
	entered := make(chan struct{})
	var enteredOnce sync.Once
	store.SetSyncChatFileForTest(func(f *os.File, syncFn func() error) error {
		name := f.Name()
		if filepath.Base(name) == "input_dispositions.jsonl" {
			if rel, err := filepath.Rel(store.BaseDir(), name); err == nil {
				parts := strings.Split(rel, string(os.PathSeparator))
				if len(parts) > 0 && parts[0] == root.SessionID {
					enteredOnce.Do(func() { close(entered) })
					<-gate
				}
			}
		}
		return syncFn()
	})

	stopErr := make(chan error, 1)
	go func() {
		_, serr := al.StopSession(context.Background(), StopRequest{
			SessionID: root.SessionID, Tree: true, Channel: "web",
			By: steer.Principal{Kind: steer.PrincipalKindHuman, ID: "saving-review-user"},
		})
		stopErr <- serr
	}()

	savAWaitChan(t, entered, savAGuard,
		"the root chat's discarded-input label confirmation was never reached through the store's confirmation path (seam never reached)")

	select {
	case serr := <-stopErr:
		require.NoError(t, serr, "Stop all must be accepted while the label's save hangs")
	case <-time.After(savAStopGuard):
		t.Fatalf("Stop all was not answered within %s while the root chat's discard label save hung", savAStopGuard)
	}
	for i, g := range provider.gates {
		select {
		case <-g.softCancelled:
		case <-time.After(2 * time.Second):
			t.Fatalf("Stop all did not stop reached chat %d while the root chat's discard label save hung", i)
		}
	}

	releaseGate()
	savAReviewDispositionWaits(t, store, root.SessionID, "typed-stopall-1")
	for _, g := range provider.gates {
		g.open()
	}
	joinGoalFixtureRuns(t, al)
}

func TestHardAbortAndAbandonReturnWhileToolRecordWriteHangs(t *testing.T) {
	for _, tc := range []struct {
		name string
		act  func(*turnState)
	}{
		{"hard_stop_returns", func(ts *turnState) { ts.requestHardAbort() }},
		{"abandoned_returns", func(ts *turnState) { ts.MarkAbandoned() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newUAT6cTranscriptFixture(t)
			// Every real turn is marked like this before it is registered and
			// can be stopped; without it the cut waits for the write.
			f.ts.nativeChatWrites.Store(true)
			ledger := newSavALedger()
			ledger.install(f.store)
			gate := make(chan struct{})
			var gateOnce sync.Once
			releaseGate := func() { gateOnce.Do(func() { close(gate) }) }
			t.Cleanup(releaseGate)
			entered := make(chan struct{})
			var enteredOnce sync.Once
			ledger.handle = func(call savACall, _ *os.File, _ int) error {
				if strings.Contains(call.Text, string(uat6cCall)) {
					enteredOnce.Do(func() { close(entered) })
					<-gate
				}
				return nil
			}

			ex := f.execution()
			beginDone := make(chan struct{})
			go func() {
				defer close(beginDone)
				ex.beginStartedTool(providers.ToolCall{ID: string(uat6cCall), Name: "bash"}, time.Now())
			}()
			savAWaitChan(t, entered, savAGuard,
				"the running tool record's confirmation was never reached through the store's confirmation path (seam never reached)")

			returned := make(chan struct{})
			go func() {
				tc.act(f.ts)
				close(returned)
			}()
			select {
			case <-returned:
			case <-time.After(savAStopGuard):
				t.Fatalf("%s did not return within %s while the tool record's write waited on the drive", tc.name, savAStopGuard)
			}

			releaseGate()
			savAWaitChan(t, beginDone, savAGuard, "the tool record's write did not finish after the drive was released")

			// The call must have exactly one record, settled as cancelled.
			deadline := time.Now().Add(savAGuard)
			for {
				calls := toolCallsFor(t, f.store, f.sid, uat6cCall)
				if len(calls) == 1 && calls[0].Status == "cancelled" {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("after %s returned and the drive was released, the call's records = %+v, want exactly one record settled as cancelled", tc.name, calls)
				}
				time.Sleep(savAWindow / 10)
			}
			assert.Equal(t, 1, f.rawCallCount(t), "one record per tool call")
		})
	}
}

func TestTaskRunWithRefusedSaveStopsWithAgreedSentenceAndOneAttempt(t *testing.T) {
	const answerText = "I have claimed completion."
	worker := newClaimingWorker(turnClaimMet("wrote report.md"))
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	judge := &b6ScriptedJudge{metFromCall: 1}
	judgeInst.Provider = judge
	tk := newRunLoopTask(t, al, nil)

	store := al.GetSessionStore()
	require.NotNil(t, store)
	ledger := newSavALedger()
	ledger.install(store)
	refusal := errors.New("simulated disk refusal")
	ledger.handle = func(call savACall, _ *os.File, _ int) error {
		if strings.Contains(call.Text, answerText) {
			return refusal
		}
		return nil
	}

	final := runTaskUntilTerminal(t, al, tk.ID, 1)

	assert.Equal(t, task.StatusFailed, final.Status, "a task run whose chat save is refused must end Failed")
	assert.Equal(t, 0, final.AttemptCount, "a refused save is terminal until restart: no attempt may be spent on a retry")
	assert.Equal(t, 1, worker.turnsStarted(), "a refused save is not retried: the worker runs one attempt only")
	assert.Contains(t, final.Result, "This chat couldn't be saved. Repair the storage and restart Omnipus, then try again.",
		"the task result must carry the agreed sentence telling the person to repair the storage and restart Omnipus")
	assert.NotContains(t, final.Result, "The run finished, but its final state could not be saved",
		"a refused save must not be reported as the neutral recent-messages-may-be-missing sentence")
	refused := 0
	for _, call := range ledger.callsNow() {
		if call.Refused {
			refused++
		}
	}
	assert.NotZero(t, refused, "the injected refusal must have been reached on a confirmation of the chat")
}

// savATimedOutProvider ends every model call with context.Canceled: a typed
// exit that queues its exit notice for writing after the end-of-turn signal
// and writes no cancel marker (nothing claimed a Stop).
type savAReviewTypedExitProvider struct {
	entered chan struct{}
	once    sync.Once
}

func (p *savAReviewTypedExitProvider) Chat(_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.once.Do(func() { close(p.entered) })
	return nil, context.Canceled
}

func (p *savAReviewTypedExitProvider) GetDefaultModel() string {
	return "saving-review-typed-exit-mock"
}

func TestRefusalOnExitNoticeAfterEndSignalShowsSaveError(t *testing.T) {
	provider := &savAReviewTypedExitProvider{entered: make(chan struct{})}
	al, busRef, sessionID := savANewAgentHarness(t, provider)
	store := al.GetSessionStore()
	require.NotNil(t, store)

	tap := newSavATurnEndTap(sessionID)
	var endSeen atomic.Bool
	al.SetEventSyncTap(func(evt Event) {
		if evt.Kind == EventKindTurnEnd {
			if p, ok := evt.Payload.(TurnEndPayload); ok && p.SessionID == sessionID && p.IsRoot {
				endSeen.Store(true)
			}
		}
		tap.tap(evt)
	})
	t.Cleanup(func() { al.SetEventSyncTap(nil) })

	ledger := newSavALedger()
	ledger.install(store)
	tap.setLedger(ledger)
	refusal := errors.New("simulated disk refusal")
	ledger.handle = func(call savACall, _ *os.File, _ int) error {
		if endSeen.Load() {
			return refusal
		}
		return nil
	}

	savAPublishUserMessage(t, busRef, sessionID, "wait until the turn exits")
	savAWaitChan(t, provider.entered, 10*time.Second, "the turn never reached the model call")

	status, _ := savAWaitTurnEnd(t, tap, 10*time.Second, "the typed-exit turn never emitted its end-of-turn signal")
	assert.NotEqual(t, TurnEndStatusCompleted, status, "a typed-exit turn must not report a completed status")

	msg := savAWaitForGuidanceError(t, tap, savAGuard,
		"after the end signal, the exit notice's refused save did not show the existing save error telling the person to repair the storage and restart Omnipus",
		store.BaseDir(), sessionID, "simulated")
	assert.NotContains(t, strings.ToLower(msg), "simulated", "the raw failure cause must not reach the person")
	require.NotZero(t, ledger.refusedSeq(sessionID),
		"the exit notice's write after the end signal was never refused through the store's confirmation path (seam never reached)")
}
