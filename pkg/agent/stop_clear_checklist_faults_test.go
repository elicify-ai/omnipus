// New test file: a model/provider error, a restart, an in-flight set_todos at
// Stop, and a failing card close. The first two leave the checklist open; an
// in-flight set_todos must leave no open card; a closing failure must not fail
// the Stop or /clear and logs exactly one warning without checklist text.

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"
	_ "unsafe" // Required for the test-only alias to the task store's writer seam.

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// The task store's existing atomic-writer seam, aliased in this test binary
// (the same pattern the gateway fault fixture uses). It lets a test pause or
// reject one task file write without adding a production hook.
//
//go:linkname sccTaskAtomicWriter github.com/elicify-ai/omnipus/pkg/task.writeFileAtomicFn
var sccTaskAtomicWriter func(string, []byte, os.FileMode) error

// A model/provider error is not a person's Stop and closes nothing: the card
// stays open and the next message still carries the note.
func TestStopClearChecklist_ModelErrorLeavesChecklistOpen(t *testing.T) {
	const (
		goal = "scc model error goal 8a1a"
		item = "scc model error step 8a1b"
	)
	prov := &sccProvider{}
	var failMu sync.Mutex
	failing := true
	prov.onCall = func(_ context.Context, _ int, _ []providers.Message) (*providers.LLMResponse, error) {
		failMu.Lock()
		f := failing
		failMu.Unlock()
		if f {
			return nil, errors.New("scripted model failure")
		}
		return &providers.LLMResponse{Content: "scc ok"}, nil
	}
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	card := env.seedScratchpadCard(testDefaultAgentID, sid, goal, item)
	beforeCard := *card
	noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	require.NotEmpty(t, noteBefore)

	_, _, firstErr := env.al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(sid, "hello"))
	require.ErrorContains(t, firstErr, "scripted model failure", "the failing turn must return the provider error")
	require.GreaterOrEqual(t, prov.callCount(), 1, "SETUP: the failing turn must have reached the model")
	prov.mu.Lock()
	requests := append([][]providers.Message(nil), prov.requests...)
	prov.mu.Unlock()
	for _, req := range requests {
		sccRequireRequestCarriesExactNote(t, req, noteBefore, "failing turn request")
	}
	sccRequireCardUnchanged(t, env.al, beforeCard, "a model/provider error must leave the checklist unchanged and open")
	require.Equal(t, noteBefore, env.al.buildScratchpadNote(testDefaultAgentID, sid),
		"a model/provider error must leave the note text unchanged")

	failMu.Lock()
	failing = false
	failMu.Unlock()
	resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "carry on", "next message after a model error")
	require.Equal(t, "scc ok", resp)
	sccRequireRequestCarriesExactNote(t, req, noteBefore, "next message after a model error")
	sccRequireCardUnchanged(t, env.al, beforeCard, "card after the next message")
}

// A restart is not a Stop or /clear: the chat's card stays open and the first
// message on the new loop still carries the note.
func TestStopClearChecklist_RestartLeavesChecklistOpen(t *testing.T) {
	const (
		goal = "scc restart goal 8b1a"
		item = "scc restart step 8b1b"
	)
	prov1 := &sccProvider{}
	env := newSccEnvWithProvider(t, prov1)
	sid := env.newChatSession()
	card := env.seedScratchpadCard(testDefaultAgentID, sid, goal, item)
	beforeCard := *card
	noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	require.NotEmpty(t, noteBefore)

	resp, req := sccSendExpectOneModelRequest(t, env.al, prov1, sid, "before restart", "turn before the restart")
	require.Equal(t, "scc ok", resp)
	sccRequireRequestCarriesExactNote(t, req, noteBefore, "turn before the restart")

	prov2 := &sccProvider{}
	env.restart(prov2)
	sccRequireCardUnchanged(t, env.al, beforeCard, "a restart must leave the checklist open and unchanged")
	require.Equal(t, noteBefore, env.al.buildScratchpadNote(testDefaultAgentID, sid),
		"a restart must leave the scratchpad note text unchanged")

	resp, req = sccSendExpectOneModelRequest(t, env.al, prov2, sid, "after restart", "first message after the restart")
	require.Equal(t, "scc ok", resp)
	sccRequireRequestCarriesExactNote(t, req, noteBefore, "first message after the restart")
}

// Real boot recovery settles an interrupted prior-boot ordinary run with a
// restart stop (no person's Stop) and leaves the checklist open. A previously
// persisted non-person Stop also leaves the card open.
func TestStopClearChecklist_BootRecoveryLeavesChecklistOpen(t *testing.T) {
	t.Run("interrupted_run_without_person_stop", func(t *testing.T) {
		const (
			goal = "scc recovery goal 8c0a"
			item = "scc recovery step 8c0b"
		)
		env := newSccEnvWithProvider(t, &sccProvider{})
		sid := env.newChatSession()
		card := env.seedScratchpadCard(testDefaultAgentID, sid, goal, item)
		beforeCard := *card
		noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
		require.NotEmpty(t, noteBefore)
		oldBoot := env.boot.Current()
		require.NotZero(t, oldBoot)

		rec := &session.LifecycleRecord{
			SessionID:      sid,
			Generation:     1,
			State:          session.LifecycleRunning,
			AgentID:        testDefaultAgentID,
			WorkspaceID:    "default",
			OwnerScopeKind: session.OwnerScopeHuman,
			Origin:         &session.Origin{Kind: session.OriginKindChat},
			ExecutionID:    &session.ExecutionIdentity{RunID: "scc-interrupted-run", BootSeq: oldBoot},
		}
		require.NoError(t, env.lifecycle.Persist(rec))
		loaded, err := env.lifecycle.Load(sid)
		require.NoError(t, err)
		require.Equal(t, session.LifecycleRunning, loaded.State)
		require.Nil(t, loaded.Stop, "SETUP: no person Stop was accepted")
		require.Nil(t, loaded.StopNote, "SETUP: no person Stop note exists")

		provNext := &sccProvider{}
		env.restart(provNext)
		currentBoot := env.boot.Current()
		require.Greater(t, currentBoot, oldBoot, "SETUP: a new boot epoch must be minted")
		recovery := &SteerBootRecovery{
			Lifecycle:  env.lifecycle,
			Sessions:   env.al.GetSessionStore(),
			Inbox:      env.inbox,
			Classifier: NewSteerRecordClassifier(env.lifecycle, env.al.GetSessionStore()),
			Deliverer:  env.al.getUpwardDeliverer(),
			BootEpoch:  env.boot,
		}
		require.NoError(t, recovery.Run(context.Background()))
		require.NoError(t, env.al.FinishUnfinishedStopIntents(context.Background()))

		reopened := session.NewLifecycleStore(env.lifecycle.Dir())
		got, err := reopened.Load(sid)
		require.NoError(t, err)
		require.Equal(t, session.LifecycleStopped, got.State, "real boot recovery must land the interrupted run stopped")
		require.Nil(t, got.Stop, "the settled restart stop must leave no current Stop fence")
		require.NotNil(t, got.StopNote, "real boot recovery must retain its restart stop note")
		require.Equal(t, session.StopActorRestart, got.StopNote.By)
		require.Equal(t, session.StopCauseRestart, got.StopNote.Cause)
		require.Equal(t, currentBoot, got.StopNote.BootSeq)

		sccRequireCardUnchanged(t, env.al, beforeCard, "real boot recovery without a person Stop must leave the checklist open")
		require.Equal(t, noteBefore, env.al.buildScratchpadNote(testDefaultAgentID, sid),
			"real boot recovery must leave the note text unchanged")
		resp, req := sccSendExpectOneModelRequest(t, env.al, provNext, sid, "after recovery", "first message after real boot recovery")
		require.Equal(t, "scc ok", resp)
		sccRequireRequestCarriesExactNote(t, req, noteBefore, "first message after real boot recovery")
	})

	t.Run("persisted_agent_stop_leaves_card_open", func(t *testing.T) {
		const (
			goal = "scc agent stopped goal 8c1a"
			item = "scc agent stopped step 8c1b"
		)
		env := newSccEnvWithProvider(t, &sccProvider{})
		sid := env.newChatSession()
		card := env.seedScratchpadCard(testDefaultAgentID, sid, goal, item)
		beforeCard := *card
		noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
		require.NotEmpty(t, noteBefore)
		oldBoot := env.boot.Current()
		require.NotZero(t, oldBoot)

		rec := &session.LifecycleRecord{
			SessionID:      sid,
			Generation:     1,
			State:          session.LifecycleStopped,
			AgentID:        testDefaultAgentID,
			WorkspaceID:    "default",
			OwnerScopeKind: session.OwnerScopeHuman,
			Origin:         &session.Origin{Kind: session.OriginKindChat},
			StopNote: &session.StopNote{
				At:    time.Now().UTC(),
				By:    session.StopActorAgent("scc-other-agent"),
				Seq:   1,
				Cause: session.StopCauseStop,
			},
		}
		require.NoError(t, env.lifecycle.Persist(rec))

		provNext := &sccProvider{}
		env.restart(provNext)
		recovery := &SteerBootRecovery{
			Lifecycle:  env.lifecycle,
			Sessions:   env.al.GetSessionStore(),
			Inbox:      env.inbox,
			Classifier: NewSteerRecordClassifier(env.lifecycle, env.al.GetSessionStore()),
			Deliverer:  env.al.getUpwardDeliverer(),
			BootEpoch:  env.boot,
		}
		require.NoError(t, recovery.Run(context.Background()))
		require.NoError(t, env.al.FinishUnfinishedStopIntents(context.Background()))

		reopened := session.NewLifecycleStore(env.lifecycle.Dir())
		got, err := reopened.Load(sid)
		require.NoError(t, err)
		require.Equal(t, session.LifecycleStopped, got.State)
		require.Nil(t, got.Stop)
		require.NotNil(t, got.StopNote)
		require.Equal(t, session.StopActorAgent("scc-other-agent"), got.StopNote.By)
		require.Equal(t, session.StopCauseStop, got.StopNote.Cause)

		sccRequireCardUnchanged(t, env.al, beforeCard, "boot recovery must not close a card for a persisted non-person Stop")
		resp, req := sccSendExpectOneModelRequest(t, env.al, provNext, sid, "after agent stop", "message after persisted agent stop")
		require.Equal(t, "scc ok", resp)
		sccRequireRequestCarriesExactNote(t, req, noteBefore, "message after persisted agent stop")
	})
}

// A set_todos call still running when a person's Stop is accepted must not
// leave a fresh open checklist card behind. The parked writer has an
// unconditional, once-only release; the test observes durable Stop acceptance
// independently, releases, then joins both operations.
func TestStopClearChecklist_SetTodosInFlightAtStopLeavesNoOpenCard(t *testing.T) {
	const (
		goal = "scc inflight goal 8c1a"
		item = "scc inflight step 8c1b"
	)
	prov := newSccSetTodosProvider(goal, item)
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	allowToolsForAllAgents(t, env.al, "set_todos")

	original := sccTaskAtomicWriter
	require.NotNil(t, original, "BLOCKED: the task atomic-writer seam is unavailable — required by the in-flight set_todos case")

	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseWriter := func() { releaseOnce.Do(func() { close(release) }) }

	var candidateMu sync.Mutex
	var candidateID string
	var candidateWriteErr error
	writeReached := make(chan struct{})
	sccTaskAtomicWriter = func(path string, data []byte, perm os.FileMode) error {
		var tk task.Task
		if json.Unmarshal(data, &tk) == nil && tk.Scratchpad && tk.Title == goal &&
			tk.OriginSessionID == sid && tk.Status == task.StatusInProgress {
			candidateMu.Lock()
			if candidateID == "" {
				candidateID = tk.ID
				close(writeReached)
			}
			candidateMu.Unlock()
			<-release
			err := original(path, data, perm)
			candidateMu.Lock()
			if err != nil && candidateWriteErr == nil {
				candidateWriteErr = err
			}
			candidateMu.Unlock()
			return err
		}
		return original(path, data, perm)
	}
	t.Cleanup(func() {
		releaseWriter()
		sccTaskAtomicWriter = original
	})

	turnDone := make(chan error, 1)
	go func() {
		_, _, err := env.al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(sid, "please make a checklist"))
		turnDone <- err
	}()
	sccAwaitEntered(t, prov) // the model issued the set_todos call
	select {
	case <-writeReached: // the checklist write is now in flight, held until released
	case err := <-turnDone:
		t.Fatalf("SETUP: the turn ended (%v) before the set_todos write was reached", err)
	case <-time.After(10 * time.Second):
		t.Fatal("SETUP: the set_todos write was never reached")
	}

	type sccStopOutcome struct {
		res StopResult
		err error
	}
	stopDone := make(chan sccStopOutcome, 1)
	go func() {
		res, err := env.al.StopSession(context.Background(), sccHumanStop(sid, false))
		stopDone <- sccStopOutcome{res: res, err: err}
	}()
	sccWaitTurnCancelClaimed(t, env.al, sid, 10*time.Second)
	releaseWriter()

	var stopOut sccStopOutcome
	select {
	case stopOut = <-stopDone:
	case <-time.After(10 * time.Second):
		t.Fatal("the Stop did not return after the pending set_todos write was released")
	}
	turnErr := sccWaitTurnDone(t, turnDone, "the stopped set_todos turn to finish")
	if turnErr != nil && !errors.Is(turnErr, context.Canceled) && !errors.Is(turnErr, ErrTurnCanceled) {
		require.FailNowf(t, "unexpected turn outcome after Stop", "the set_todos turn ended with %v", turnErr)
	}
	sccWaitNoActiveTurn(t, env.al, sid)

	require.NoError(t, stopOut.err, "a person's Stop must be accepted while set_todos is in flight")
	require.NoError(t, stopOut.res.RootErr)
	require.True(t, stopOut.res.rootStopAccepted(sid), "the person's Stop must target the requested chat")

	candidateMu.Lock()
	cardID := candidateID
	writeErr := candidateWriteErr
	candidateMu.Unlock()
	cards := sccScratchpadCardsByOrigin(t, env.al, sid)
	require.NotEmpty(t, cardID, "the in-flight card write must have been captured")
	require.NoError(t, writeErr, "the released set_todos card write must succeed")
	require.Len(t, cards, 1, "the stopped chat must hold exactly the one candidate checklist card")
	require.Equal(t, cardID, cards[0].ID, "the persisted card must be the captured candidate")
	sccWaitCardStatus(t, env.al, cardID, task.StatusDone, 3*time.Second)
	sccRequireDoneCard(t, env.al, cardID, testDefaultAgentID, sid, goal)
	finalCards := sccScratchpadCardsByOrigin(t, env.al, sid)
	require.Len(t, finalCards, 1, "the stopped chat must hold exactly one persisted checklist card")
	require.Equal(t, task.StatusDone, finalCards[0].Status, "the persisted in-flight card must be closed with status done")
	require.Empty(t, env.al.buildScratchpadNote(testDefaultAgentID, sid),
		"the stopped chat must carry no checklist note for the next model request")
	resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "what is next", "next model request after in-flight Stop")
	require.Equal(t, "scc ok", resp)
	sccRequireNoteAbsent(t, req, goal, "next model request after in-flight Stop")
}

// sccCloseFailureTracker records that the injected close-write failure was
// actually reached.
type sccCloseFailureTracker struct {
	mu       sync.Mutex
	hits     int
	sentinel error
}

func (f *sccCloseFailureTracker) hitCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits
}

func (f *sccCloseFailureTracker) waitHit(t *testing.T, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for f.hitCount() == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("the checklist close write was never reached (injected close failure did not fire)")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func sccInstallCloseFailure(t *testing.T, cardID string) *sccCloseFailureTracker {
	t.Helper()
	original := sccTaskAtomicWriter
	require.NotNil(t, original, "BLOCKED: the task atomic-writer seam is unavailable — required by the close-failure case")
	tracker := &sccCloseFailureTracker{sentinel: errors.New("simulated checklist close write failure")}
	sccTaskAtomicWriter = func(path string, data []byte, perm os.FileMode) error {
		var tk task.Task
		if json.Unmarshal(data, &tk) == nil && tk.ID == cardID && tk.Scratchpad && tk.Status == task.StatusDone {
			tracker.mu.Lock()
			tracker.hits++
			tracker.mu.Unlock()
			return tracker.sentinel
		}
		return original(path, data, perm)
	}
	t.Cleanup(func() { sccTaskAtomicWriter = original })
	return tracker
}

func sccRequireOneCleanWarning(t *testing.T, sink *sccWarningSink, goal, item, settlePoint string) {
	t.Helper()
	records := sink.waitForCloseFailureRecords(3 * time.Second)
	require.Len(t, records, 1,
		"%s: a closing failure must emit exactly one warning log line, got: %v", settlePoint, records)
	rec := records[0]
	for _, forbidden := range []string{goal, item, "# Current scratchpad"} {
		require.NotContains(t, rec.raw, forbidden,
			"%s: the warning log line must not contain checklist text: %q", settlePoint, rec.raw)
		require.NotContains(t, rec.message, forbidden,
			"%s: the warning message must not contain checklist text: %q", settlePoint, rec.message)
		for key, val := range rec.fields {
			require.NotContains(t, key, forbidden,
				"%s: a warning field name must not contain checklist text: %q", settlePoint, key)
			require.NotContains(t, val, forbidden,
				"%s: warning field %q must not contain checklist text", settlePoint, key)
		}
	}
}

// When closing the checklist fails, the person's Stop itself still succeeds,
// the failed close write was reached, exactly one warning is logged without
// checklist text, and the card stays open with the note unchanged.
func TestStopClearChecklist_CloseFailureStopStillSucceeds(t *testing.T) {
	const (
		goal = "scc close fail stop goal 8d1a"
		item = "scc close fail stop step 8d1b"
	)
	prov := newSccBlockingFirstProvider()
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	card := env.seedScratchpadCard(testDefaultAgentID, sid, goal, item)
	beforeCard := *card
	noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	require.NotEmpty(t, noteBefore)
	tracker := sccInstallCloseFailure(t, card.ID)

	done := make(chan error, 1)
	go func() {
		_, _, err := env.al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(sid, "start the work"))
		done <- err
	}()
	sccAwaitEntered(t, prov)
	sccRequireRequestCarriesExactNote(t, prov.requestNumber(t, 1), noteBefore, "turn before the Stop")

	sink := sccCaptureWarnings(t, env.root, sid)
	res, err := env.al.StopSession(context.Background(), sccHumanStop(sid, false))
	require.NoError(t, err, "the person's Stop itself must still succeed when closing the checklist fails")
	require.NoError(t, res.RootErr, "the Stop must not report a root error because closing the checklist failed")
	require.True(t, res.rootStopAccepted(sid), "the Stop must be accepted for the requested chat")
	require.True(t, res.Fired, "the accepted Stop must stop the live turn")
	turnErr := sccWaitTurnDone(t, done, "the stopped turn to finish")
	sccRequireTurnCanceled(t, turnErr, "close-failure Stop")
	sccWaitNoActiveTurn(t, env.al, sid)

	tracker.waitHit(t, 3*time.Second)
	require.GreaterOrEqual(t, tracker.hitCount(), 1, "the close write attempt must reach the failing writer")
	sccRequireOneCleanWarning(t, sink, goal, item, "explicit Stop settle point")

	sccRequireCardUnchanged(t, env.al, beforeCard, "the checklist card stays open when its close write failed")
	require.Equal(t, noteBefore, env.al.buildScratchpadNote(testDefaultAgentID, sid),
		"the preserved checklist note text must stay identical after a close failure")

	resp, req := sccSendExpectOneModelRequest(t, env.al, prov, sid, "carry on", "next message after a close-failure Stop")
	require.Equal(t, "scc ok", resp)
	sccRequireRequestCarriesExactNote(t, req, noteBefore, "next message after a close-failure Stop")
	sccRequireOneCleanWarning(t, sink, goal, item, "final settle point after the next turn")
}

// When closing the checklist fails, /clear itself still succeeds (the marker
// is appended), the failed close write was reached, exactly one warning is
// logged without checklist text, and the card stays open with the note
// unchanged.
func TestStopClearChecklist_CloseFailureClearStillSucceeds(t *testing.T) {
	const (
		goal = "scc close fail clear goal 8e1a"
		item = "scc close fail clear step 8e1b"
	)
	prov := &sccProvider{}
	env := newSccEnvWithProvider(t, prov)
	sid := env.newChatSession()
	card := env.seedScratchpadCard(testDefaultAgentID, sid, goal, item)
	beforeCard := *card
	noteBefore := env.al.buildScratchpadNote(testDefaultAgentID, sid)
	require.NotEmpty(t, noteBefore)

	respBefore, reqBefore := sccSendExpectOneModelRequest(t, env.al, prov, sid, "hello", "turn before /clear")
	require.Equal(t, "scc ok", respBefore)
	sccRequireRequestCarriesExactNote(t, reqBefore, noteBefore, "turn before /clear")
	tracker := sccInstallCloseFailure(t, card.ID)

	sink := sccCaptureWarnings(t, env.root, sid)
	reply, clearErr := sccSendExpectNoModelRequest(t, env.al, prov, sid, "/clear", "/clear with a failing close")
	require.NoError(t, clearErr)
	require.Contains(t, reply, "Context cleared", "/clear itself must still succeed when closing the checklist fails")
	require.Equal(t, 1, sccClearMarkerCount(t, env.al, sid), "/clear itself must still append its marker")

	tracker.waitHit(t, 3*time.Second)
	require.GreaterOrEqual(t, tracker.hitCount(), 1, "the clear's close write attempt must reach the failing writer")
	sccRequireOneCleanWarning(t, sink, goal, item, "explicit /clear settle point")

	sccRequireCardUnchanged(t, env.al, beforeCard, "the checklist card stays open when its close write failed")
	require.Equal(t, noteBefore, env.al.buildScratchpadNote(testDefaultAgentID, sid),
		"the preserved checklist note text must stay identical after a close failure")

	respNext, reqNext := sccSendExpectOneModelRequest(t, env.al, prov, sid, "carry on", "next message after a close-failure /clear")
	require.Equal(t, "scc ok", respNext)
	sccRequireRequestCarriesExactNote(t, reqNext, noteBefore, "next message after a close-failure /clear")
	sccRequireOneCleanWarning(t, sink, goal, item, "final settle point after the next turn")
}
