package agent

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// #1604: cancel Run first and let the turn finish before calling AgentLoop.Stop.
// A restart is not a person's Stop, but must not hide a Stop already accepted.
func TestRestartSignalToldOnce1604(t *testing.T) {
	t.Run("restart_signal_has_no_live_or_saved_stop_notice", func(t *testing.T) {
		checkRestartSignal1604(t, false)
	})
	t.Run("person_stop_before_restart_has_one_live_and_saved_stop_notice", func(t *testing.T) {
		checkRestartSignal1604(t, true)
	})
}

func checkRestartSignal1604(t *testing.T, userStop bool) {
	t.Helper()
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	release := make(chan struct{})
	var releaseOnce sync.Once
	finishProvider := func() { releaseOnce.Do(func() { close(release) }) }
	provider := &restartCutProvider1604{
		partial: restartCutPartial1604, entered: make(chan bool, 1), release: release,
	}
	al, msgBus := newChatTargetAskUserLoop(t, provider)
	installTestSessionLauncher(t, al)
	store := al.GetSessionStore()
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", testDefaultAgentID)
	require.NoError(t, err, "create chat")
	const questionID = "hike-question"
	require.NoError(t, store.AppendTranscriptStrict(meta.ID, session.TranscriptEntry{
		ID: questionID, Type: session.EntryTypeMessage, Role: "user", Content: restartCutQuestion1604,
		AgentID: testDefaultAgentID, Timestamp: time.Now().UTC(),
	}), "save the inbound question")
	msg := bus.InboundMessage{
		Channel: "webchat", ChatID: "webchat:restart-signal-1604", SessionID: meta.ID,
		Content: restartCutQuestion1604, TranscriptEntryID: questionID,
		Provenance: joborigin.Web, Sender: bus.SenderInfo{CanonicalID: "webchat_user"},
		GatewayUserID: "fixture-account", UserInitiated: true, OperatorPrompt: true,
		Metadata: map[string]string{"agent_id": testDefaultAgentID},
	}
	stream := &restartCutStream1604{store: store, sessionID: meta.ID, chatID: msg.ChatID}
	msgBus.SetStreamDelegate(stream)

	var mu sync.Mutex
	var events []Event
	al.SetEventSyncTap(func(event Event) {
		if event.Kind == EventKindError {
			mu.Lock()
			events = append(events, event)
			mu.Unlock()
		}
	})
	t.Cleanup(func() { al.SetEventSyncTap(nil) })

	runCtx, cancelRun := context.WithCancel(t.Context())
	runDone := make(chan struct{})
	var runErr error
	go func() {
		runErr = al.Run(runCtx)
		close(runDone)
	}()
	t.Cleanup(func() {
		cancelRun()
		finishProvider()
		select {
		case <-runDone:
		case <-time.After(busWaitBudget):
			t.Error("#1604: Run did not return during cleanup")
		}
		al.Stop()
	})

	wait, cancelWait := context.WithTimeout(t.Context(), busWaitBudget)
	defer cancelWait()
	require.NoError(t, msgBus.PublishInbound(wait, msg), "publish the chat question")
	select {
	case sawQuestion := <-provider.entered:
		require.True(t, sawQuestion, "the streaming provider must see the question")
	case <-runDone:
		t.Fatalf("#1604: Run returned before the provider started: %v", runErr)
	case <-wait.Done():
		t.Fatal("#1604: turn never reached the streaming provider")
	}
	require.Equal(t, restartCutPartial1604, stream.streamedText(), "text delivered before interruption")
	scope, _, routed := al.resolveSteeringTarget(msg)
	require.True(t, routed, "resolve the running chat's worker scope")
	value, found := al.sessionWorkers.Load(scope)
	require.True(t, found, "the reply must be running in a real session worker")
	worker, ok := value.(*sessionWorker)
	require.True(t, ok && worker.inTurn.Load(), "the worker must still be in the turn")

	if userStop {
		fired, _, stopErr := al.StopSessionTurn(wait, meta.ID, msg.GatewayUserID, "web")
		require.NoError(t, stopErr, "request Stop before the restart signal")
		require.True(t, fired, "Stop must claim the live turn")
	}
	cancelRun()
	waitRestartSignal1604(t, wait, worker.ctx.Done(), "cancellation reached the session worker")
	finishProvider()
	waitRestartSignal1604(t, wait, worker.done, "the worker finished the turn")
	waitRestartSignal1604(t, wait, runDone, "Run returned")
	require.NoError(t, runErr, "Run after the signal")
	require.NoError(t, al.loopCtx.Err(), "#1604: the loop-lifetime context must still be live when the turn ends")
	al.Stop()

	reopened, err := session.NewUnifiedStore(store.BaseDir())
	require.NoError(t, err, "reopen the transcript store")
	t.Cleanup(func() { require.NoError(t, reopened.Close(), "close the reopened store") })
	entries, err := reopened.ReadTranscript(meta.ID)
	require.NoError(t, err, "read the transcript after the turn ends")
	checkRestartCutEntries1604(t, entries, restartCutPartial1604, userStop)

	mu.Lock()
	live := append([]Event(nil), events...)
	mu.Unlock()
	checkRestartCutEvents1604(t, live, meta.ID, userStop)
}

func waitRestartSignal1604(t *testing.T, ctx context.Context, done <-chan struct{}, milestone string) {
	t.Helper()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatalf("#1604: waiting until %s: %v", milestone, ctx.Err())
	}
}

// #1604: ordinary chat has no independent turn deadline. Drive the real exit
// publisher directly with the Judge's own deadline and with a local cancel.
func TestRestartTypedTurnExitDirectKeepsOtherNotices1604(t *testing.T) {
	t.Run("judge_time_limit_during_shutdown_keeps_its_own_sentence", func(t *testing.T) {
		const limit = 17
		turnCtx, cancel := context.WithDeadlineCause(t.Context(), time.Time{}, newJudgeTimeLimitCause(limit))
		defer cancel()
		require.ErrorIs(t, turnCtx.Err(), context.DeadlineExceeded, "the turn's own deadline expired")
		const want = "The Judge ran out of time (17 s) before it finished checking this work. Raise judge.timeout_sec in config.json, then check again."
		checkOtherTurnExitNotice1604(t, turnCtx, true, "judge_time_limit", want)
	})
	t.Run("cancel_without_person_stop_or_shutdown_is_told_once", func(t *testing.T) {
		turnCtx, cancel := context.WithCancel(t.Context())
		cancel()
		checkOtherTurnExitNotice1604(t, turnCtx, false, restartCutCode1604, restartCutText1604)
	})
}

func checkOtherTurnExitNotice1604(t *testing.T, turnCtx context.Context, shutdown bool, code, sentence string) {
	t.Helper()
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	al, _ := newChatTargetAskUserLoop(t, &mockProvider{})
	t.Cleanup(al.Stop)
	store := al.GetSessionStore()
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", testDefaultAgentID)
	require.NoError(t, err, "create a real transcript for the direct turn exit")
	ts := &turnState{
		agent:               &AgentInstance{ID: testDefaultAgentID},
		turnID:              "typed-exit-1604",
		transcriptSessionID: meta.ID,
		routingSessionID:    session.RoutingSessionID(meta.ID),
		transcriptStore:     store,
		causeCtx:            turnCtx,
	}
	if shutdown {
		al.Stop()
		require.ErrorIs(t, al.inboundRunContext().Err(), context.Canceled, "program shutdown is active")
	} else {
		require.NoError(t, al.inboundRunContext().Err(), "the program is not shutting down")
	}
	type notice struct{ code, sentence string }
	var mu sync.Mutex
	var events []Event
	al.SetEventSyncTap(func(event Event) {
		if event.Kind == EventKindError {
			mu.Lock()
			events = append(events, event)
			mu.Unlock()
		}
	})
	t.Cleanup(func() { al.SetEventSyncTap(nil) })
	_, _, err = al.typedTurnExit(ts, 1, "test-model", turnCtx.Err())
	require.ErrorIs(t, err, turnCtx.Err(), "the original cause is retained in the turn result")
	ts.flushExitNotice()

	mu.Lock()
	captured := append([]Event(nil), events...)
	mu.Unlock()
	live := make([]notice, 0, len(captured))
	for _, event := range captured {
		payload, ok := event.Payload.(ErrorPayload)
		require.True(t, ok, "live error payload type: %T", event.Payload)
		require.Equal(t, meta.ID, payload.SessionID, "live notice belongs to the test session")
		live = append(live, notice{payload.Code, payload.Message})
	}
	entries, err := store.ReadTranscript(meta.ID)
	require.NoError(t, err, "read the transcript after flushing the notice")
	var saved []notice
	for _, entry := range entries {
		if entry.ErrorCode != "" {
			saved = append(saved, notice{entry.ErrorCode, entry.Content})
		}
	}
	want := []notice{{code, sentence}}
	require.Equal(t, want, live, "#1604: the original exit must emit exactly one live notice")
	require.Equal(t, want, saved, "#1604: the original exit must save exactly one notice")
}
