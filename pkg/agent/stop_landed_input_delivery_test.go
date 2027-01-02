package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	stopLandedAgentID = "mia"
	stopLandedChatID  = "stop-landed-chat"
	stopLandedWaitCap = 5 * time.Second
)

type stopLandedScriptedProvider struct {
	content string
	entered chan struct{}
	release chan struct{}
	calls   atomic.Int32
	enter   sync.Once
	rel     sync.Once
}

func newStopLandedScriptedProvider(content string, gated bool) *stopLandedScriptedProvider {
	p := &stopLandedScriptedProvider{
		content: content,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	if !gated {
		close(p.release)
	}
	return p
}

func (p *stopLandedScriptedProvider) Chat(
	_ context.Context,
	_ []providers.Message,
	_ []providers.ToolDefinition,
	_ string,
	_ map[string]any,
) (*providers.LLMResponse, error) {
	p.calls.Add(1)
	p.enter.Do(func() { close(p.entered) })
	<-p.release
	return &providers.LLMResponse{Content: p.content}, nil
}

func (p *stopLandedScriptedProvider) GetDefaultModel() string { return "test-model" }

func (p *stopLandedScriptedProvider) releaseNow() { p.rel.Do(func() { close(p.release) }) }

type stopLandedContinuationFailProvider struct {
	turn1Answer  string
	turn2Err     error
	calls        atomic.Int32
	call1Entered chan struct{}
	call1Release chan struct{}
	call2Entered chan struct{}
	call2Release chan struct{}
	enter1Once   sync.Once
	rel1Once     sync.Once
	enter2Once   sync.Once
	rel2Once     sync.Once
}

func newStopLandedContinuationFailProvider(turn1Answer string, turn2Err error) *stopLandedContinuationFailProvider {
	return &stopLandedContinuationFailProvider{
		turn1Answer:  turn1Answer,
		turn2Err:     turn2Err,
		call1Entered: make(chan struct{}),
		call1Release: make(chan struct{}),
		call2Entered: make(chan struct{}),
		call2Release: make(chan struct{}),
	}
}

func (p *stopLandedContinuationFailProvider) Chat(
	_ context.Context,
	_ []providers.Message,
	_ []providers.ToolDefinition,
	_ string,
	_ map[string]any,
) (*providers.LLMResponse, error) {
	callNum := p.calls.Add(1)
	if callNum == 1 {
		p.enter1Once.Do(func() { close(p.call1Entered) })
		<-p.call1Release
		return &providers.LLMResponse{Content: p.turn1Answer}, nil
	}
	p.enter2Once.Do(func() { close(p.call2Entered) })
	<-p.call2Release
	return nil, p.turn2Err
}

func (p *stopLandedContinuationFailProvider) GetDefaultModel() string { return "test-model" }

func (p *stopLandedContinuationFailProvider) releaseTurn1() {
	p.rel1Once.Do(func() { close(p.call1Release) })
}

func (p *stopLandedContinuationFailProvider) releaseTurn2() {
	p.rel2Once.Do(func() { close(p.call2Release) })
}

type stopLandedSettleCall struct {
	channel    string
	chatID     string
	turnID     string
	noFallback bool
}

type stopLandedNoticeLog struct {
	mu    sync.Mutex
	items []DiscardedInput
}

func (l *stopLandedNoticeLog) record(d DiscardedInput) {
	l.mu.Lock()
	l.items = append(l.items, d)
	l.mu.Unlock()
}

func (l *stopLandedNoticeLog) attach(t *testing.T, al *AgentLoop, sessionID string) {
	t.Helper()
	al.noteStopDiscardHook(sessionID, l.record)
}

func (l *stopLandedNoticeLog) snapshot() []DiscardedInput {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]DiscardedInput, len(l.items))
	copy(out, l.items)
	return out
}

type stopLandedSettlerDelegate struct {
	mu     sync.Mutex
	settle []stopLandedSettleCall
}

func (d *stopLandedSettlerDelegate) GetStreamer(_ context.Context, _, _, _ string) (bus.Streamer, bool) {
	return nil, false
}

func (d *stopLandedSettlerDelegate) SettleStreamedResponse(channel, chatID, turnID string, noFallback bool) bool {
	d.mu.Lock()
	d.settle = append(d.settle, stopLandedSettleCall{
		channel:    channel,
		chatID:     chatID,
		turnID:     turnID,
		noFallback: noFallback,
	})
	d.mu.Unlock()
	return false
}

func (d *stopLandedSettlerDelegate) snapshot() []stopLandedSettleCall {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]stopLandedSettleCall, len(d.settle))
	copy(out, d.settle)
	return out
}

type stopLandedHarness struct {
	al        *AgentLoop
	bus       *bus.MessageBus
	store     *session.UnifiedStore
	lifecycle *session.LifecycleStore
	provider  *stopLandedScriptedProvider
}

func newStopLandedHarness(t *testing.T, providerContent string, gatedProvider bool) *stopLandedHarness {
	t.Helper()
	provider := newStopLandedScriptedProvider(providerContent, gatedProvider)
	h := newStopLandedHarnessWithProvider(t, provider)
	h.provider = provider
	return h
}

func newStopLandedHarnessWithProvider(t *testing.T, provider providers.LLMProvider) *stopLandedHarness {
	t.Helper()
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				DefaultModel:      config.DefaultModel{Model: "test-model"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
			List: []config.AgentConfig{{ID: stopLandedAgentID, Name: "Mia"}},
		},
	}
	msgBus := bus.NewMessageBus()
	al := mustNewAgentLoop(t, cfg, msgBus, provider)
	t.Cleanup(func() { al.Close() })
	t.Cleanup(func() { msgBus.Close() })
	installTestSessionLauncher(t, al)

	store := al.GetSessionStore()
	require.NotNil(t, store, "session store must be initialized")
	lifecycle := al.GetSessionLifecycleStore()
	require.NotNil(t, lifecycle, "lifecycle store must be initialized")

	return &stopLandedHarness{
		al:        al,
		bus:       msgBus,
		store:     store,
		lifecycle: lifecycle,
	}
}

func (h *stopLandedHarness) newChatSession(t *testing.T, title string) string {
	t.Helper()
	meta, err := h.store.NewSession(session.SessionTypeChat, title, stopLandedAgentID)
	require.NoError(t, err, "create chat session")
	t.Cleanup(func() { h.cleanupSessionState(meta.ID) })
	return meta.ID
}

func (h *stopLandedHarness) cleanupSessionState(sessionID string) {
	key := h.al.waitingInputsKey(sessionID)
	waitingInputsMu.Lock()
	list := waitingInputsByChat[key]
	delete(waitingInputsByChat, key)
	waitingInputsMu.Unlock()
	if list != nil {
		for _, item := range list.items {
			if item != nil && item.pending != nil {
				item.pending.finish()
			}
		}
	}

	pendingRedirectsMu.Lock()
	delete(pendingRedirects, pendingRedirectKey{loop: h.al, sessionID: sessionID})
	pendingRedirectsMu.Unlock()

	stopDiscardHooksMu.Lock()
	delete(stopDiscardHooks, key)
	stopDiscardHooksMu.Unlock()

	if h.al.admission != nil {
		h.al.admission.mu.Lock()
		delete(h.al.admission.activeScopes, sessionID)
		h.al.admission.mu.Unlock()
	}
}

func (h *stopLandedHarness) persistUserEntry(t *testing.T, sessionID, entryID, content string) {
	t.Helper()
	err := h.store.AppendTranscript(sessionID, session.TranscriptEntry{
		ID:        entryID,
		Role:      "user",
		AgentID:   stopLandedAgentID,
		Content:   content,
		Timestamp: time.Now().UTC(),
	})
	require.NoErrorf(t, err, "append user transcript entry %q", entryID)
	ctx, cancel := context.WithTimeout(context.Background(), stopLandedWaitCap)
	defer cancel()
	require.NoError(t, h.store.WaitSavedIfPresent(ctx, sessionID), "confirm user transcript entry")
}

func (h *stopLandedHarness) persistUserEntries(t *testing.T, sessionID string, ids ...string) {
	t.Helper()
	for i, id := range ids {
		err := h.store.AppendTranscript(sessionID, session.TranscriptEntry{
			ID:        id,
			Role:      "user",
			AgentID:   stopLandedAgentID,
			Content:   fmt.Sprintf("message %d (%s)", i+1, id),
			Timestamp: time.Now().UTC(),
		})
		require.NoErrorf(t, err, "append user transcript entry %q", id)
	}
	ctx, cancel := context.WithTimeout(context.Background(), stopLandedWaitCap)
	defer cancel()
	require.NoError(t, h.store.WaitSavedIfPresent(ctx, sessionID), "confirm seeded user entries")
}

func (h *stopLandedHarness) persistLandedStop(t *testing.T, sessionID string) {
	t.Helper()
	rec := &session.LifecycleRecord{
		SessionID:      sessionID,
		Generation:     1,
		State:          session.LifecycleStopped,
		OwnerScopeKind: session.OwnerScopeHuman,
		Origin:         &session.Origin{Kind: session.OriginKindChat},
		Stop:           nil,
		StopNote: &session.StopNote{
			At:    time.Now().UTC(),
			By:    "user",
			Seq:   1,
			Cause: session.StopCauseStop,
		},
	}
	require.NoError(t, h.lifecycle.Persist(rec), "persist landed stop record")
	loaded, err := h.lifecycle.Load(sessionID)
	require.NoError(t, err, "reload landed stop record")
	require.False(t, lifecycleInFlightStopFence(loaded), "landed stop record must not carry an in-flight fence")
	require.False(t, h.al.stopDiscardHookHeld(sessionID), "landed stop must not hold a global stop discard hook")
}

func (h *stopLandedHarness) persistInFlightStop(t *testing.T, sessionID, runID string, bootSeq uint64, endSent bool) *executionDisposition {
	t.Helper()
	rec := &session.LifecycleRecord{
		SessionID:      sessionID,
		Generation:     1,
		State:          session.LifecycleRunning,
		OwnerScopeKind: session.OwnerScopeHuman,
		Origin:         &session.Origin{Kind: session.OriginKindChat},
		ExecutionID:    &session.ExecutionIdentity{RunID: runID, BootSeq: bootSeq},
		Stop: &session.Stop{
			At:         time.Now().UTC(),
			Generation: 1,
			By:         session.Principal{Kind: session.PrincipalKindHuman, ID: "user"},
		},
	}
	require.NoError(t, h.lifecycle.Persist(rec), "persist in-flight stop record")
	loaded, err := h.lifecycle.Load(sessionID)
	require.NoError(t, err, "reload in-flight stop record")
	require.True(t, lifecycleInFlightStopFence(loaded), "in-flight stop record must carry an active fence")

	claim := h.al.executionClaimFor(loaded)
	disp := newExecutionDisposition(claim)
	if endSent {
		term := &ordinaryToolSaveTerminal{}
		term.owner.Store(toolSaveTerminalExpired)
		disp.turn = &turnState{turnID: "turn-" + runID, toolSaveTerminal: term}
	}
	h.al.admission.mu.Lock()
	h.al.admission.activeScopes[sessionID] = &ordinaryAdmissionOwner{execution: disp}
	h.al.admission.mu.Unlock()
	require.Equal(t, endSent, disp.endSent(), "disposition endSent setup must match intended state")
	return disp
}

func (h *stopLandedHarness) seedWaitingList(running bool, notify func(DiscardedInput), sessionID string, count int) []string {
	key := h.al.waitingInputsKey(sessionID)
	items := make([]*waitingInput, 0, count)
	ids := make([]string, 0, count)
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("wait-%03d", i)
		ids = append(ids, id)
		items = append(items, &waitingInput{
			msg: bus.InboundMessage{
				Channel:           "webchat",
				Sender:            bus.SenderInfo{CanonicalID: "user"},
				ChatID:            stopLandedChatID,
				Content:           fmt.Sprintf("waiting %d", i),
				SessionID:         sessionID,
				UserInitiated:     true,
				OperatorPrompt:    true,
				TranscriptEntryID: id,
			},
			pending: h.al.registerPendingRedirect(sessionID),
		})
	}
	waitingInputsMu.Lock()
	waitingInputsByChat[key] = &waitingInputs{
		items:   items,
		running: running,
		notify:  notify,
	}
	waitingInputsMu.Unlock()
	return ids
}

func (h *stopLandedHarness) drainWaitingIDs(t *testing.T, sessionID string) []string {
	t.Helper()
	var drained []string
	for {
		item := h.al.nextWaitingInput(sessionID)
		if item == nil {
			return drained
		}
		drained = append(drained, item.msg.TranscriptEntryID)
		require.True(t, h.al.removeWaitingInput(sessionID, item), "draining waiting item must remove it from list")
		item.pending.finish()
	}
}

func stopLandedHumanInbound(sessionID, entryID, content string) bus.InboundMessage {
	return bus.InboundMessage{
		Channel:           "webchat",
		Sender:            bus.SenderInfo{CanonicalID: "user"},
		ChatID:            stopLandedChatID,
		Content:           content,
		SessionID:         sessionID,
		UserInitiated:     true,
		OperatorPrompt:    true,
		TranscriptEntryID: entryID,
		Metadata:          map[string]string{"agent_id": stopLandedAgentID},
	}
}

type stopLandedDispositionWatcher struct {
	mu      sync.Mutex
	gen     uint64
	changed chan struct{}
	sawDisp atomic.Bool
}

func stopLandedWatchDispositionSync(t *testing.T, store *session.UnifiedStore, sessionID string) *stopLandedDispositionWatcher {
	t.Helper()
	w := &stopLandedDispositionWatcher{changed: make(chan struct{}, 1)}
	store.SetSyncChatFileForTest(func(f *os.File, syncFn func() error) error {
		err := syncFn()
		if err == nil && f != nil {
			base := filepath.Base(f.Name())
			if st, serr := f.Stat(); serr == nil {
				if st.IsDir() {
					if base == sessionID && w.sawDisp.Swap(false) {
						w.mu.Lock()
						w.gen++
						w.mu.Unlock()
						select {
						case w.changed <- struct{}{}:
						default:
						}
					}
				} else if base == "input_dispositions.jsonl" {
					w.sawDisp.Store(true)
				}
			}
		}
		return err
	})
	t.Cleanup(func() { store.SetSyncChatFileForTest(nil) })
	return w
}

func (w *stopLandedDispositionWatcher) count() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.gen
}

func (w *stopLandedDispositionWatcher) waitCount(t *testing.T, store *session.UnifiedStore, sessionID string, wantCount uint64) {
	t.Helper()
	deadline := time.NewTimer(stopLandedWaitCap)
	defer deadline.Stop()
	for w.count() < wantCount {
		select {
		case <-w.changed:
		case <-deadline.C:
			t.Fatalf("timed out waiting for input_dispositions.jsonl sync #%d for session %q (got %d)",
				wantCount, sessionID, w.count())
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), stopLandedWaitCap)
	defer cancel()
	require.NoError(t, store.WaitSavedIfPresent(ctx, sessionID), "wait for disposition save confirmation")
}

func (w *stopLandedDispositionWatcher) waitIDs(t *testing.T, store *session.UnifiedStore, sessionID string, wantIDs ...string) {
	t.Helper()
	deadline := time.NewTimer(stopLandedWaitCap)
	defer deadline.Stop()
	for {
		seenGen := w.count()
		if seenGen > 0 {
			ctx, cancel := context.WithTimeout(context.Background(), stopLandedWaitCap)
			err := store.WaitSavedIfPresent(ctx, sessionID)
			cancel()
			require.NoError(t, err, "wait for disposition save confirmation")

			disps, err := store.InputDispositions(sessionID)
			require.NoError(t, err, "read input dispositions")
			allPresent := true
			for _, id := range wantIDs {
				d, ok := disps[id]
				if !ok || d.State != session.InputStateDiscarded {
					allPresent = false
					break
				}
			}
			if allPresent {
				return
			}
		}
		if w.count() == seenGen {
			select {
			case <-w.changed:
			default:
			}
			if w.count() == seenGen {
				select {
				case <-w.changed:
				case <-deadline.C:
					dispsNow, _ := store.InputDispositions(sessionID)
					t.Fatalf("timed out waiting for input_dispositions.jsonl confirmations %v for session %q (syncs=%d, got=%v)",
						wantIDs, sessionID, w.count(), dispsNow)
				}
			}
		}
	}
}

func (w *stopLandedDispositionWatcher) assertNoWriteStarted(t *testing.T, store *session.UnifiedStore, sessionID string) {
	t.Helper()
	assert.False(t, w.sawDisp.Load(), "no input_dispositions.jsonl sync should have started")
	assert.Equal(t, uint64(0), w.count(), "no disposition directory sync should have completed")

	ctx, cancel := context.WithTimeout(context.Background(), stopLandedWaitCap)
	defer cancel()
	require.NoError(t, store.WaitSavedIfPresent(ctx, sessionID), "flush any pending saver work for session")

	assert.False(t, w.sawDisp.Load(), "no input_dispositions.jsonl sync should have started after flush")
	assert.Equal(t, uint64(0), w.count(), "no disposition directory sync should have completed after flush")

	disps, err := store.InputDispositions(sessionID)
	require.NoError(t, err)
	assert.Empty(t, disps, "no discarded disposition may exist in saved chat")

	for _, entry := range stopLandedReloadTranscriptWithDispositionsFromDisk(t, store.BaseDir(), sessionID) {
		assert.Nilf(t, entry.InputDisposition, "entry %q on disk must carry no disposition", entry.ID)
	}
}

func stopLandedAssertNoOutbound(t *testing.T, msgBus *bus.MessageBus, contextLabel string) {
	t.Helper()
	select {
	case msg := <-msgBus.OutboundChan():
		t.Fatalf("%s: unexpected outbound message on channel=%q chat=%q session=%q content=%q; want none",
			contextLabel, msg.Channel, msg.ChatID, msg.SessionID, msg.Content)
	default:
	}
}

func stopLandedRequireSingleOutbound(t *testing.T, msgBus *bus.MessageBus, contextLabel string) bus.OutboundMessage {
	t.Helper()
	timer := time.NewTimer(stopLandedWaitCap)
	defer timer.Stop()
	select {
	case msg := <-msgBus.OutboundChan():
		return msg
	case <-timer.C:
		t.Fatalf("%s: expected exactly one outbound message, got none within %v", contextLabel, stopLandedWaitCap)
		return bus.OutboundMessage{}
	}
}

func stopLandedWaitSignal(t *testing.T, ch <-chan struct{}, desc string) {
	t.Helper()
	timer := time.NewTimer(stopLandedWaitCap)
	defer timer.Stop()
	select {
	case <-ch:
	case <-timer.C:
		t.Fatalf("timed out waiting for %s", desc)
	}
}

func stopLandedDumpAllStacks() string {
	const (
		initialSize = 1 << 20 // 1 MiB
		maxSize     = 16 << 20
	)
	buf := make([]byte, initialSize)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) || len(buf) >= maxSize {
			return string(buf[:n])
		}
		next := len(buf) * 2
		if next > maxSize {
			next = maxSize
		}
		buf = make([]byte, next)
	}
}

func stopLandedWaitBlockedInAddWaitingInput(t *testing.T, done <-chan struct{}) {
	t.Helper()
	deadline := time.NewTimer(stopLandedWaitCap)
	defer deadline.Stop()
	var lastStack string
	for {
		select {
		case <-done:
			t.Fatalf("takeStoppingInput returned before blocking inside addWaitingInput; last stack:\n%s", lastStack)
		default:
		}
		stack := stopLandedDumpAllStacks()
		lastStack = stack
		if stopLandedStackShowsAddWaitingInputBlocked(stack) {
			return
		}
		select {
		case <-done:
			t.Fatalf("takeStoppingInput returned before blocking inside addWaitingInput; last stack:\n%s", lastStack)
		case <-deadline.C:
			t.Fatalf("timed out waiting for takeStoppingInput to block on stopDiscardHooksMu inside addWaitingInput; last stack:\n%s", lastStack)
		default:
			runtime.Gosched()
		}
	}
}

func stopLandedStackShowsAddWaitingInputBlocked(stack string) bool {
	if !strings.Contains(stack, "(*AgentLoop).takeStoppingInput") {
		return false
	}
	if !strings.Contains(stack, "(*AgentLoop).addWaitingInput") {
		return false
	}
	if !strings.Contains(stack, "(*AgentLoop).stopDiscardHook") {
		return false
	}
	return strings.Contains(stack, "(*Mutex).Lock") ||
		strings.Contains(stack, "lockSlow") ||
		strings.Contains(stack, "semacquire")
}

func stopLandedReloadTranscriptFromDisk(t *testing.T, baseDir, sessionID string) []session.TranscriptEntry {
	t.Helper()
	fresh, err := session.NewUnifiedStore(baseDir)
	require.NoError(t, err, "open fresh UnifiedStore from disk")
	defer func() { require.NoError(t, fresh.Close(), "close fresh UnifiedStore") }()
	entries, err := fresh.ReadTranscript(sessionID)
	require.NoError(t, err, "read transcript from fresh UnifiedStore")
	return entries
}

func stopLandedReloadTranscriptWithDispositionsFromDisk(t *testing.T, baseDir, sessionID string) []session.TranscriptEntry {
	t.Helper()
	fresh, err := session.NewUnifiedStore(baseDir)
	require.NoError(t, err, "open fresh UnifiedStore from disk")
	defer func() { require.NoError(t, fresh.Close(), "close fresh UnifiedStore") }()
	entries, err := fresh.ReadTranscriptWithDispositions(sessionID)
	require.NoError(t, err, "read transcript with dispositions from fresh UnifiedStore")
	return entries
}

func stopLandedBindTurnContext(
	t *testing.T, sessionID, chatID, turnID, savedInputID string, startedCorrIDs []string, fireDeadline bool,
) (context.Context, *turnState, *atomic.Int32, *string) {
	t.Helper()
	term := &ordinaryToolSaveTerminal{}
	ts := &turnState{
		turnID:              turnID,
		channel:             "webchat",
		chatID:              chatID,
		transcriptSessionID: sessionID,
		toolSaveTerminal:    term,
		opts: processOptions{
			InitialSteeringCorrelationIDs: startedCorrIDs,
		},
	}
	var deadlineEnds atomic.Int32
	var boundSavedID string
	TurnStartPayload{
		SessionID:                sessionID,
		Channel:                  "webchat",
		ChatID:                   chatID,
		ordinaryToolSaveTerminal: term,
		ordinarySavedInputID:     savedInputID,
	}.BindOrdinaryToolSaveDeadline(func(gotSavedID string) func(messageID, goalID string, showError bool) {
		boundSavedID = gotSavedID
		return func(_, _ string, _ bool) {
			deadlineEnds.Add(1)
		}
	})
	if fireDeadline {
		ts.publishToolSaveDeadline(false)
		require.Equal(t, boundSavedID, savedInputID, "deadline binder must receive the saved input ID")
		require.Equal(t, int32(1), deadlineEnds.Load(), "save deadline must fire once when triggered first")
		require.Equal(t, uint32(toolSaveTerminalExpired), term.owner.Load(), "owner must be Expired after deadline fires")
	}
	ctx, entry := ordinaryExecutionContext(context.Background())
	entry.replyTurn = ts
	return ctx, ts, &deadlineEnds, &boundSavedID
}

// ---------------------------------------------------------------------------
// After Stop has landed, a message may join only a list that still exists,
// checked and added under one lock.
// ---------------------------------------------------------------------------

func TestStopLanded_G1_ListRemovedBetweenCheckAndAddNotHeld(t *testing.T) {
	h := newStopLandedHarness(t, "", false)
	sessionID := h.newChatSession(t, "list-removed-race")
	h.persistUserEntries(t, sessionID, "entry-race-removal")
	h.persistLandedStop(t, sessionID)

	key := h.al.waitingInputsKey(sessionID)
	waitingInputsMu.Lock()
	waitingInputsByChat[key] = &waitingInputs{running: true}
	waitingInputsMu.Unlock()
	require.True(t, h.al.hasWaitingInputs(sessionID), "empty running list must exist before takeStoppingInput starts")

	type callResult struct {
		taken bool
		rec   *session.LifecycleRecord
		err   error
	}
	done := make(chan callResult, 1)
	doneClosed := make(chan struct{})
	msg := stopLandedHumanInbound(sessionID, "entry-race-removal", "arrived as list emptied")

	// Holding stopDiscardHooksMu pauses takeStoppingInput inside addWaitingInput
	// at stopDiscardHook — after reading the landed lifecycle record and before
	// addWaitingInput takes waitingInputsMu to inspect or update the list.
	stopDiscardHooksMu.Lock()
	unlockHooks := sync.OnceFunc(func() { stopDiscardHooksMu.Unlock() })
	t.Cleanup(unlockHooks)

	go func() {
		taken, rec, err := h.al.takeStoppingInput(sessionID, msg)
		done <- callResult{taken: taken, rec: rec, err: err}
		close(doneClosed)
	}()

	stopLandedWaitBlockedInAddWaitingInput(t, doneClosed)

	require.Nil(t, h.al.nextWaitingInput(sessionID), "nextWaitingInput on empty list must return nil and delete entry")
	require.False(t, h.al.hasWaitingInputs(sessionID), "waiting list must be absent before addWaitingInput resumes")

	unlockHooks()

	var res callResult
	select {
	case res = <-done:
	case <-time.After(stopLandedWaitCap):
		t.Fatal("timed out waiting for takeStoppingInput to return after releasing stopDiscardHooksMu")
	}

	require.NoError(t, res.err, "takeStoppingInput must succeed without error")
	assert.False(t, res.taken, "message must NOT be held after the waiting list was removed before addWaitingInput took waitingInputsMu")
	assert.False(t, h.al.hasWaitingInputs(sessionID), "no new waiting list may be left behind when addWaitingInput finds none")
	waitingInputsMu.Lock()
	_, exists := waitingInputsByChat[key]
	waitingInputsMu.Unlock()
	assert.False(t, exists, "waitingInputsByChat must have no entry for this session")

	disps, err := h.store.InputDispositions(sessionID)
	require.NoError(t, err)
	assert.Empty(t, disps, "a message that goes the usual way must not be labelled discarded")
}

func TestStopLanded_G1_ExistingListJoinsAndNegativeControls(t *testing.T) {
	t.Run("joins_existing_list_in_order_and_leaves_no_list_after_drain", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		sessionID := h.newChatSession(t, "existing-list-join")
		h.persistUserEntries(t, sessionID, "e1", "e2", "e3", "e4")
		h.persistLandedStop(t, sessionID)
		h.seedWaitingList(true, nil, sessionID, 1)

		taken, _, err := h.al.takeStoppingInput(sessionID, stopLandedHumanInbound(sessionID, "e2", "second"))
		require.NoError(t, err)
		require.True(t, taken, "message must join an existing waiting list after Stop landed")

		require.True(t, h.al.joinWaitingInputs(stopLandedHumanInbound(sessionID, "e3", "third")),
			"joinWaitingInputs must append to an existing waiting list")

		assert.Equal(t, []string{"wait-000", "e2", "e3"}, h.drainWaitingIDs(t, sessionID),
			"waiting messages must remain in exact arrival order")
		assert.False(t, h.al.hasWaitingInputs(sessionID), "empty running list must be removed once drained")

		takenAfter, _, err := h.al.takeStoppingInput(sessionID, stopLandedHumanInbound(sessionID, "e4", "fourth"))
		require.NoError(t, err)
		assert.False(t, takenAfter, "once the list is removed, a later message must not create a new list")
		assert.False(t, h.al.hasWaitingInputs(sessionID), "no new list may exist after drain completed")
	})

	t.Run("negative_no_list_after_landed_stop_not_held", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		sessionID := h.newChatSession(t, "no-list-after-stop")
		h.persistUserEntries(t, sessionID, "e-none-1", "e-none-2")
		h.persistLandedStop(t, sessionID)

		taken, rec, err := h.al.takeStoppingInput(sessionID, stopLandedHumanInbound(sessionID, "e-none-1", "first"))
		require.NoError(t, err)
		require.NotNil(t, rec)
		assert.False(t, taken, "takeStoppingInput must not hold message when no list exists after landed Stop")
		assert.False(t, h.al.hasWaitingInputs(sessionID), "takeStoppingInput must not create a new list after landed Stop")

		assert.False(t, h.al.joinWaitingInputs(stopLandedHumanInbound(sessionID, "e-none-2", "second")),
			"joinWaitingInputs must return false when no list exists")
		assert.False(t, h.al.hasWaitingInputs(sessionID), "joinWaitingInputs must not create a new list")
	})

	t.Run("negative_in_flight_stop_before_end_drops_without_creating_list", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		sessionID := h.newChatSession(t, "inflight-before-end")
		h.persistUserEntries(t, sessionID, "e-early")
		h.persistInFlightStop(t, sessionID, "run-early", 1, false)

		var notices stopLandedNoticeLog
		notices.attach(t, h.al, sessionID)
		watcher := stopLandedWatchDispositionSync(t, h.store, sessionID)

		taken, _, err := h.al.takeStoppingInput(sessionID, stopLandedHumanInbound(sessionID, "e-early", "too early"))
		require.NoError(t, err)
		assert.True(t, taken, "message before turn end during in-flight Stop must be taken and dropped")
		assert.False(t, h.al.hasWaitingInputs(sessionID), "dropped message must not create a waiting list")
		assert.Equal(t, []DiscardedInput{{SessionID: sessionID, MessageID: "e-early"}}, notices.snapshot(),
			"Stop hook must be notified once for the dropped message")

		watcher.waitCount(t, h.store, sessionID, 1)
		disps, err := h.store.InputDispositions(sessionID)
		require.NoError(t, err)
		require.Contains(t, disps, "e-early")
		assert.Equal(t, session.InputStateDiscarded, disps["e-early"].State)
		assert.Equal(t, session.InputReasonStoppedBeforeDelivery, disps["e-early"].Reason)
	})

	t.Run("control_in_flight_stop_after_end_creates_list_and_waits", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		sessionID := h.newChatSession(t, "inflight-after-end")
		h.persistUserEntries(t, sessionID, "e-after-end")
		h.persistInFlightStop(t, sessionID, "run-after-end", 2, true)

		taken, _, err := h.al.takeStoppingInput(sessionID, stopLandedHumanInbound(sessionID, "e-after-end", "just after end"))
		require.NoError(t, err)
		assert.True(t, taken, "message after turn end while Stop is still in flight must wait in a newly created list")
		assert.True(t, h.al.hasWaitingInputs(sessionID), "a waiting list must be created while Stop is still in flight")
		assert.Equal(t, []string{"e-after-end"}, h.drainWaitingIDs(t, sessionID))

		disps, err := h.store.InputDispositions(sessionID)
		require.NoError(t, err)
		assert.Empty(t, disps, "waiting message must not be labelled discarded")
	})
}

// ---------------------------------------------------------------------------
// Stop has landed and the waiting list is full (MaxQueueSize): drop the new
// message, notify once through the list's own notice function, label it
// discarded in the saved chat, and keep waiting messages in unchanged order.
// ---------------------------------------------------------------------------

func TestStopLanded_G2_FullListDropsOverflowNotifiesOnceAndPreservesOrder(t *testing.T) {
	h := newStopLandedHarness(t, "", false)
	sessionID := h.newChatSession(t, "full-list-overflow")
	h.persistUserEntries(t, sessionID, "overflow-msg-1")
	h.persistLandedStop(t, sessionID)

	var listNotices stopLandedNoticeLog
	wantOrder := h.seedWaitingList(true, func(d DiscardedInput) { listNotices.record(d) }, sessionID, MaxQueueSize)
	require.Len(t, wantOrder, MaxQueueSize, "seeded list must hold exactly MaxQueueSize waiting messages")
	require.False(t, h.al.stopDiscardHookHeld(sessionID), "landed Stop must have no global discard hook")

	watcher := stopLandedWatchDispositionSync(t, h.store, sessionID)
	taken, rec, err := h.al.takeStoppingInput(sessionID, stopLandedHumanInbound(sessionID, "overflow-msg-1", "one too many"))
	require.NoError(t, err)
	require.NotNil(t, rec)
	assert.True(t, taken, "overflow message on full waiting list must be taken and dropped, never allowed to overtake")
	assert.Equal(t, []DiscardedInput{{SessionID: sessionID, MessageID: "overflow-msg-1"}}, listNotices.snapshot(),
		"list.notify must be called exactly once with the dropped overflow message")

	watcher.waitCount(t, h.store, sessionID, 1)

	disps, err := h.store.InputDispositions(sessionID)
	require.NoError(t, err)
	require.Len(t, disps, 1, "only the dropped overflow message may be labelled discarded")
	assert.Equal(t, session.InputDisposition{
		MessageID: "overflow-msg-1",
		State:     session.InputStateDiscarded,
		Reason:    session.InputReasonStoppedBeforeDelivery,
	}, disps["overflow-msg-1"])

	entries, err := h.store.ReadTranscriptWithDispositions(sessionID)
	require.NoError(t, err)
	var foundOverflow bool
	for _, entry := range entries {
		if entry.ID == "overflow-msg-1" {
			foundOverflow = true
			require.NotNil(t, entry.InputDisposition, "saved chat entry must carry discarded disposition")
			assert.Equal(t, session.InputStateDiscarded, entry.InputDisposition.State)
			assert.Equal(t, session.InputReasonStoppedBeforeDelivery, entry.InputDisposition.Reason)
		}
	}
	require.True(t, foundOverflow, "overflow user entry must exist in saved chat transcript")
	assert.Equal(t, wantOrder, h.drainWaitingIDs(t, sessionID),
		"waiting messages and their exact order must remain unchanged and overflow must never overtake")
	assert.False(t, h.al.hasWaitingInputs(sessionID), "list must be removed once drained")
}

func TestStopLanded_G2_BoundaryAndListOwnNotifyIsolation(t *testing.T) {
	t.Run("boundary_max_minus_one_joins_then_max_and_overflows_drop", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		sessionID := h.newChatSession(t, "full-list-boundary")
		h.persistUserEntries(t, sessionID, "at-cap", "overflow-1", "overflow-2")
		h.persistLandedStop(t, sessionID)

		var notices stopLandedNoticeLog
		h.seedWaitingList(true, func(d DiscardedInput) { notices.record(d) }, sessionID, MaxQueueSize-1)
		watcher := stopLandedWatchDispositionSync(t, h.store, sessionID)

		takenCap, _, err := h.al.takeStoppingInput(sessionID, stopLandedHumanInbound(sessionID, "at-cap", "fills to MaxQueueSize"))
		require.NoError(t, err)
		require.True(t, takenCap, "message at MaxQueueSize-1 must join the list")
		require.Empty(t, notices.snapshot(), "joining at MaxQueueSize-1 must not trigger overflow notice")
		assert.Equal(t, uint64(0), watcher.count(), "joining at MaxQueueSize-1 must not write a discarded label")

		takenOver1, _, err := h.al.takeStoppingInput(sessionID, stopLandedHumanInbound(sessionID, "overflow-1", "first overflow"))
		require.NoError(t, err)
		require.True(t, takenOver1, "first overflow past MaxQueueSize must be dropped")
		watcher.waitCount(t, h.store, sessionID, 1)

		takenOver2, _, err := h.al.takeStoppingInput(sessionID, stopLandedHumanInbound(sessionID, "overflow-2", "second overflow"))
		require.NoError(t, err)
		require.True(t, takenOver2, "second overflow past MaxQueueSize must be dropped")
		watcher.waitCount(t, h.store, sessionID, 2)

		assert.Equal(t, []DiscardedInput{
			{SessionID: sessionID, MessageID: "overflow-1"},
			{SessionID: sessionID, MessageID: "overflow-2"},
		}, notices.snapshot(), "each overflow must notify list.notify exactly once in order")

		disps, err := h.store.InputDispositions(sessionID)
		require.NoError(t, err)
		assert.Len(t, disps, 2)
		assert.Contains(t, disps, "overflow-1")
		assert.Contains(t, disps, "overflow-2")
		assert.NotContains(t, disps, "at-cap")

		drained := h.drainWaitingIDs(t, sessionID)
		require.Len(t, drained, MaxQueueSize)
		assert.Equal(t, "at-cap", drained[len(drained)-1], "last accepted item must stay at tail; overflows never overtake")
	})

	t.Run("landed_stop_uses_list_own_notify_not_nil_global_hook", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		sessionID := h.newChatSession(t, "list-own-notify")
		h.persistUserEntries(t, sessionID, "overflow-own-notify")
		h.persistLandedStop(t, sessionID)

		var listNotices stopLandedNoticeLog
		h.seedWaitingList(true, func(d DiscardedInput) { listNotices.record(d) }, sessionID, MaxQueueSize)
		require.False(t, h.al.stopDiscardHookHeld(sessionID))

		watcher := stopLandedWatchDispositionSync(t, h.store, sessionID)
		taken, _, err := h.al.takeStoppingInput(sessionID, stopLandedHumanInbound(sessionID, "overflow-own-notify", "overflow"))
		require.NoError(t, err)
		require.True(t, taken)
		assert.Equal(t, []DiscardedInput{{SessionID: sessionID, MessageID: "overflow-own-notify"}}, listNotices.snapshot(),
			"list.notify must be called once even with global hook absent")
		watcher.waitCount(t, h.store, sessionID, 1)
	})

	t.Run("negative_in_flight_stop_with_full_list_drops_overflow", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		sessionID := h.newChatSession(t, "inflight-full-list")
		h.persistUserEntries(t, sessionID, "overflow-inflight")
		h.persistInFlightStop(t, sessionID, "run-inflight-full", 1, true)

		var notices stopLandedNoticeLog
		wantOrder := h.seedWaitingList(true, func(d DiscardedInput) { notices.record(d) }, sessionID, MaxQueueSize)

		watcher := stopLandedWatchDispositionSync(t, h.store, sessionID)
		taken, _, err := h.al.takeStoppingInput(sessionID, stopLandedHumanInbound(sessionID, "overflow-inflight", "overflow in flight"))
		require.NoError(t, err)
		assert.True(t, taken, "overflow on full list during in-flight Stop must also be dropped")
		assert.Equal(t, []DiscardedInput{{SessionID: sessionID, MessageID: "overflow-inflight"}}, notices.snapshot())
		watcher.waitCount(t, h.store, sessionID, 1)
		assert.Equal(t, wantOrder, h.drainWaitingIDs(t, sessionID))
	})
}

func TestStopLanded_G2_NewerStopHookReplacesOlderOnExistingList(t *testing.T) {
	t.Run("newer_stop_hook_replaces_older_on_join_and_reports_overflow", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		sessionID := h.newChatSession(t, "newer-stop-hook-overflow")
		h.persistUserEntries(t, sessionID, "join-stop-2", "overflow-stop-2")
		h.persistInFlightStop(t, sessionID, "run-stop-2-overflow", 1, true)

		var olderNotices, newerNotices stopLandedNoticeLog
		wantPrefix := h.seedWaitingList(true, func(d DiscardedInput) { olderNotices.record(d) }, sessionID, MaxQueueSize-1)
		newerNotices.attach(t, h.al, sessionID)
		watcher := stopLandedWatchDispositionSync(t, h.store, sessionID)

		takenJoin, _, err := h.al.takeStoppingInput(sessionID, stopLandedHumanInbound(sessionID, "join-stop-2", "joins under stop 2"))
		require.NoError(t, err)
		require.True(t, takenJoin, "message must join the existing list under the newer Stop")

		takenOver, _, err := h.al.takeStoppingInput(sessionID, stopLandedHumanInbound(sessionID, "overflow-stop-2", "overflows under stop 2"))
		require.NoError(t, err)
		require.True(t, takenOver, "overflow after newer Stop took over list must be dropped")

		assert.Empty(t, olderNotices.snapshot(), "older Stop notice function must not be called once newer Stop replaced list.notify")
		assert.Equal(t, []DiscardedInput{{SessionID: sessionID, MessageID: "overflow-stop-2"}}, newerNotices.snapshot(),
			"newer Stop notice function must report the overflow")

		watcher.waitIDs(t, h.store, sessionID, "overflow-stop-2")
		disps, err := h.store.InputDispositions(sessionID)
		require.NoError(t, err)
		assert.Equal(t, map[string]session.InputDisposition{
			"overflow-stop-2": {
				MessageID: "overflow-stop-2",
				State:     session.InputStateDiscarded,
				Reason:    session.InputReasonStoppedBeforeDelivery,
			},
		}, disps)
		assert.Equal(t, append(wantPrefix, "join-stop-2"), h.drainWaitingIDs(t, sessionID))
	})

	t.Run("newer_stop_hook_replaces_older_and_reports_dropped_waiting_list", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		sessionID := h.newChatSession(t, "newer-stop-hook-drop-list")
		h.persistUserEntries(t, sessionID, "wait-000", "join-stop-2-drop")
		h.persistInFlightStop(t, sessionID, "run-stop-2-drop", 1, true)

		var olderNotices, newerNotices stopLandedNoticeLog
		h.seedWaitingList(true, func(d DiscardedInput) { olderNotices.record(d) }, sessionID, 1)
		newerNotices.attach(t, h.al, sessionID)
		watcher := stopLandedWatchDispositionSync(t, h.store, sessionID)

		takenJoin, _, err := h.al.takeStoppingInput(sessionID, stopLandedHumanInbound(sessionID, "join-stop-2-drop", "joins under stop 2"))
		require.NoError(t, err)
		require.True(t, takenJoin)

		// Clearing the global Stop window leaves list.notify holding the newer Stop's hook.
		h.al.endStopDiscardWindow(sessionID)
		h.al.dropWaitingInputs(sessionID, nil, nil)

		assert.Empty(t, olderNotices.snapshot(), "older Stop notice function must not be called when the list is dropped")
		assert.Equal(t, []DiscardedInput{
			{SessionID: sessionID, MessageID: "wait-000"},
			{SessionID: sessionID, MessageID: "join-stop-2-drop"},
		}, newerNotices.snapshot(), "newer Stop notice function must report every dropped message from the list")

		watcher.waitIDs(t, h.store, sessionID, "wait-000", "join-stop-2-drop")
	})
}

// ---------------------------------------------------------------------------
// An answer that did not stream is not sent if the save deadline already sent
// the turn's end; otherwise it is sent once; the unsent answer stays in the
// saved chat on disk once.
// ---------------------------------------------------------------------------

func TestStopLanded_G3_NonStreamingReplyNotSentWhenDeadlineExpired(t *testing.T) {
	t.Run("expired_claim_blocks_outbound_at_publish_boundary_empty_session", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		settler := &stopLandedSettlerDelegate{}
		h.bus.SetStreamDelegate(settler)
		t.Cleanup(func() { h.bus.SetStreamDelegate(nil) })

		ctx, ts, deadlineEnds, _ := stopLandedBindTurnContext(
			t, "sess-exp-empty-sid", "chat-exp-1", "turn-exp-1", "saved-exp-1", nil, true,
		)

		// Empty sessionID bypasses ordinaryReplyExpired's tuple check so the
		// publish boundary's own end-claim guard is exercised directly.
		h.al.publishResponseIfNeeded(ctx, nil, "webchat", "chat-exp-1", "final non-streamed answer", "")

		assert.Equal(t, int32(1), deadlineEnds.Load(), "deadline end count must stay 1")
		assert.Equal(t, uint32(toolSaveTerminalExpired), ts.toolSaveTerminal.owner.Load(), "owner must stay Expired")
		stopLandedAssertNoOutbound(t, h.bus, "expired claim at publish boundary (empty session)")
		assert.Equal(t, []stopLandedSettleCall{{
			channel:    "webchat",
			chatID:     "chat-exp-1",
			turnID:     "turn-exp-1",
			noFallback: true,
		}}, settler.snapshot(), "suppressing outbound must settle the streamed-response slot with noFallback=true")
	})

	t.Run("expired_claim_blocks_outbound_at_publish_boundary_different_channel", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		ctx, ts, deadlineEnds, _ := stopLandedBindTurnContext(
			t, "sess-exp-diff", "chat-exp-2", "turn-exp-2", "saved-exp-2", nil, true,
		)

		h.al.publishResponseIfNeeded(ctx, nil, "relay-channel", "chat-exp-2", "final non-streamed answer", "sess-exp-diff")

		assert.Equal(t, int32(1), deadlineEnds.Load())
		assert.Equal(t, uint32(toolSaveTerminalExpired), ts.toolSaveTerminal.owner.Load())
		stopLandedAssertNoOutbound(t, h.bus, "expired claim at publish boundary (different channel)")
	})

	t.Run("expired_claim_different_chat_id_blocks_outbound_and_settles", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		settler := &stopLandedSettlerDelegate{}
		h.bus.SetStreamDelegate(settler)
		t.Cleanup(func() { h.bus.SetStreamDelegate(nil) })

		ctx, ts, deadlineEnds, _ := stopLandedBindTurnContext(
			t, "sess-exp-diff-chat", "chat-turn-owner", "turn-exp-diff-chat", "saved-exp-diff-chat", nil, true,
		)

		// The different chat ID only stands for "the deadline came between the two checks":
		// ordinaryReplyExpired compares channel, chat, and session and lets it through;
		// the new claim must stop it.
		h.al.publishResponseIfNeeded(ctx, nil, "webchat", "chat-other-publish", "final non-streamed answer", "sess-exp-diff-chat")

		assert.Equal(t, int32(1), deadlineEnds.Load(), "deadline end count must stay 1")
		assert.Equal(t, uint32(toolSaveTerminalExpired), ts.toolSaveTerminal.owner.Load(), "owner must stay Expired")
		stopLandedAssertNoOutbound(t, h.bus, "expired claim at publish boundary (different chat ID)")
		assert.Equal(t, []stopLandedSettleCall{{
			channel:    "webchat",
			chatID:     "chat-other-publish",
			turnID:     "turn-exp-diff-chat",
			noFallback: true,
		}}, settler.snapshot(), "blocking outbound after expired claim must settle the streamed reply with noFallback=true")
	})

	t.Run("counter_check_different_chat_id_with_open_claim_sends_once", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		ctx, ts, deadlineEnds, _ := stopLandedBindTurnContext(
			t, "sess-open-diff-chat", "chat-turn-owner", "turn-open-diff-chat", "saved-open-diff-chat", nil, false,
		)

		// Same different chat ID (standing for "the deadline came between the two checks")
		// with the end still Open: the reply must be sent exactly once.
		h.al.publishResponseIfNeeded(ctx, nil, "webchat", "chat-other-publish", "answer when open", "sess-open-diff-chat")

		msg := stopLandedRequireSingleOutbound(t, h.bus, "open claim with different chat ID")
		assert.Equal(t, "webchat", msg.Channel)
		assert.Equal(t, "chat-other-publish", msg.ChatID)
		assert.Equal(t, "sess-open-diff-chat", msg.SessionID)
		assert.Equal(t, "answer when open", msg.Content)
		assert.Equal(t, uint32(toolSaveTerminalStreamed), ts.toolSaveTerminal.owner.Load(),
			"publishing with Open claim must transition claim to Streamed")
		stopLandedAssertNoOutbound(t, h.bus, "open claim with different chat ID must publish only once")

		ts.publishToolSaveDeadline(false)
		assert.Equal(t, int32(0), deadlineEnds.Load(), "deadline must not fire once open claim was taken")
	})

	t.Run("expired_claim_matching_tuple_blocks_outbound", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		ctx, ts, deadlineEnds, _ := stopLandedBindTurnContext(
			t, "sess-exp-match", "chat-exp-match", "turn-exp-match", "saved-exp-match", nil, true,
		)

		h.al.publishResponseIfNeeded(ctx, nil, "webchat", "chat-exp-match", "final non-streamed answer", "sess-exp-match")

		assert.Equal(t, int32(1), deadlineEnds.Load())
		assert.Equal(t, uint32(toolSaveTerminalExpired), ts.toolSaveTerminal.owner.Load())
		stopLandedAssertNoOutbound(t, h.bus, "expired claim with matching tuple")
	})
}

func TestStopLanded_G3_ControlsAndNegativeChecks(t *testing.T) {
	t.Run("control_open_sends_once_and_blocks_later_deadline", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		ctx, ts, deadlineEnds, _ := stopLandedBindTurnContext(
			t, "sess-open", "chat-open", "turn-open", "saved-open", nil, false,
		)

		h.al.publishResponseIfNeeded(ctx, nil, "webchat", "chat-open", "answer when open", "sess-open")

		msg := stopLandedRequireSingleOutbound(t, h.bus, "open claim control")
		assert.Equal(t, "webchat", msg.Channel)
		assert.Equal(t, "chat-open", msg.ChatID)
		assert.Equal(t, "sess-open", msg.SessionID)
		assert.Equal(t, "answer when open", msg.Content)
		assert.Equal(t, uint32(toolSaveTerminalStreamed), ts.toolSaveTerminal.owner.Load(),
			"publishing non-streamed reply must move claim from Open to Streamed")
		stopLandedAssertNoOutbound(t, h.bus, "open claim must publish only once")

		ts.publishToolSaveDeadline(false)
		assert.Equal(t, int32(0), deadlineEnds.Load(), "deadline must not fire once reply claimed the end")
		stopLandedAssertNoOutbound(t, h.bus, "no second end after late deadline attempt")
	})

	t.Run("control_streamed_sends_once_and_blocks_later_deadline", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		term := &ordinaryToolSaveTerminal{}
		var deadlineEnds atomic.Int32
		ts := &turnState{
			turnID:              "turn-streamed",
			channel:             "webchat",
			chatID:              "chat-streamed",
			transcriptSessionID: "sess-streamed",
			toolSaveTerminal:    term,
		}
		TurnStartPayload{
			SessionID:                "sess-streamed",
			Channel:                  "webchat",
			ChatID:                   "chat-streamed",
			ordinaryToolSaveTerminal: term,
			ordinarySavedInputID:     "saved-streamed",
		}.BindOrdinaryToolSaveDeadline(func(string) func(string, string, bool) {
			return func(string, string, bool) { deadlineEnds.Add(1) }
		})
		ctx, entry := ordinaryExecutionContext(context.Background())
		entry.replyTurn = ts
		// The stream finalizer finds its turn through this context value, as in a real turn.
		ctx = context.WithValue(ctx, ordinaryToolSaveFinalizeKey{}, ts)
		claim := OrdinaryToolSaveFinalizeClaim(ctx, "sess-streamed", "turn-streamed")
		require.NotNil(t, claim)
		require.True(t, claim(), "stream finalizer must claim Open -> Streamed")
		require.Equal(t, uint32(toolSaveTerminalStreamed), term.owner.Load())

		h.al.publishResponseIfNeeded(ctx, nil, "webchat", "chat-streamed", "answer after stream claim", "sess-streamed")

		msg := stopLandedRequireSingleOutbound(t, h.bus, "streamed claim control")
		assert.Equal(t, "answer after stream claim", msg.Content)
		stopLandedAssertNoOutbound(t, h.bus, "streamed claim control must publish once")

		ts.publishToolSaveDeadline(false)
		assert.Equal(t, int32(0), deadlineEnds.Load(), "deadline must not fire once stream took the claim")
	})

	t.Run("control_nil_terminal_sends_once", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		ts := &turnState{
			turnID:              "turn-noterm",
			channel:             "webchat",
			chatID:              "chat-noterm",
			transcriptSessionID: "sess-noterm",
		}
		ctx, entry := ordinaryExecutionContext(context.Background())
		entry.replyTurn = ts

		h.al.publishResponseIfNeeded(ctx, nil, "webchat", "chat-noterm", "plain reply", "sess-noterm")

		msg := stopLandedRequireSingleOutbound(t, h.bus, "nil terminal control")
		assert.Equal(t, "plain reply", msg.Content)
		stopLandedAssertNoOutbound(t, h.bus, "nil terminal must publish only once")
	})

	t.Run("negative_empty_response_never_sends_and_keeps_claim_open", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		ctx, ts, _, _ := stopLandedBindTurnContext(
			t, "sess-empty", "chat-empty", "turn-empty", "saved-empty", nil, false,
		)

		h.al.publishResponseIfNeeded(ctx, nil, "webchat", "chat-empty", "", "sess-empty")

		stopLandedAssertNoOutbound(t, h.bus, "empty response must never be sent")
		assert.Equal(t, uint32(toolSaveTerminalOpen), ts.toolSaveTerminal.owner.Load(),
			"empty response must leave the end claim Open")
	})

	t.Run("negative_empty_response_when_expired_never_sends", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		ctx, _, deadlineEnds, _ := stopLandedBindTurnContext(
			t, "sess-empty-exp", "chat-empty-exp", "turn-empty-exp", "saved-empty-exp", nil, true,
		)

		h.al.publishResponseIfNeeded(ctx, nil, "webchat", "chat-empty-exp", "", "")

		assert.Equal(t, int32(1), deadlineEnds.Load())
		stopLandedAssertNoOutbound(t, h.bus, "empty response when expired must never send")
	})
}

type stopLandedRealTurnState struct {
	mu              sync.Mutex
	ts              *turnState
	disp            *executionDisposition
	bindErr         error
	deadlineEnds    atomic.Int32
	deadlineSavedID string
	turnStarted     chan struct{}
	turnEnded       chan struct{}
	startOnce       sync.Once
	endOnce         sync.Once
}

func newStopLandedRealTurnState() *stopLandedRealTurnState {
	return &stopLandedRealTurnState{
		turnStarted: make(chan struct{}),
		turnEnded:   make(chan struct{}),
	}
}

func (s *stopLandedRealTurnState) handleEvent(h *stopLandedHarness, sessionID, userEntryID string, fireDeadline bool, evt Event) {
	switch evt.Kind {
	case EventKindTurnStart:
		payload, ok := evt.Payload.(TurnStartPayload)
		if !ok || payload.SessionID != sessionID {
			return
		}
		s.startOnce.Do(func() {
			s.bindDeadline(payload, userEntryID)
			ts := h.al.liveTurnForSession(sessionID)
			h.al.admission.mu.Lock()
			var disp *executionDisposition
			if owner := h.al.admission.activeScopes[sessionID]; owner != nil {
				disp = owner.execution
			}
			h.al.admission.mu.Unlock()
			s.mu.Lock()
			s.ts = ts
			s.disp = disp
			s.mu.Unlock()
			close(s.turnStarted)
		})
	case EventKindTurnEnd:
		if payload, ok := evt.Payload.(TurnEndPayload); !ok || payload.ChatID != stopLandedChatID {
			return
		}
		s.endOnce.Do(func() {
			s.mu.Lock()
			ts := s.ts
			s.mu.Unlock()
			if fireDeadline && ts != nil {
				// confirmBeforeTurnEnd already completed before EventKindTurnEnd,
				// while sessionWorker.processTurn has not called publishResponseIfNeeded yet.
				ts.publishToolSaveDeadline(false)
			}
			close(s.turnEnded)
		})
	}
}

func (s *stopLandedRealTurnState) bindDeadline(payload TurnStartPayload, userEntryID string) {
	if payload.ordinaryToolSaveTerminal == nil {
		s.mu.Lock()
		s.bindErr = errors.New("real webchat turn did not allocate ordinaryToolSaveTerminal")
		s.mu.Unlock()
		return
	}
	if payload.ordinarySavedInputID != userEntryID {
		s.mu.Lock()
		s.bindErr = fmt.Errorf("ordinarySavedInputID = %q; want %q", payload.ordinarySavedInputID, userEntryID)
		s.mu.Unlock()
		return
	}
	payload.BindOrdinaryToolSaveDeadline(func(savedID string) func(messageID, goalID string, showError bool) {
		s.mu.Lock()
		s.deadlineSavedID = savedID
		s.mu.Unlock()
		return func(_, _ string, _ bool) {
			s.deadlineEnds.Add(1)
		}
	})
}

func stopLandedAssertRealTurnOutcome(
	t *testing.T,
	h *stopLandedHarness,
	sessionID, userEntryID, userPrompt, answerText string,
	ts *turnState,
	deadlineEnds *atomic.Int32,
	fireDeadlineBeforePublish bool,
) {
	t.Helper()
	rec, err := h.lifecycle.Load(sessionID)
	require.NoError(t, err)
	assert.Equal(t, session.LifecycleCompleted, rec.State, "real turn must settle lifecycle to completed")

	if fireDeadlineBeforePublish {
		assert.Equal(t, int32(1), deadlineEnds.Load(), "save deadline must send the single chat end")
		assert.Equal(t, uint32(toolSaveTerminalExpired), ts.toolSaveTerminal.owner.Load(),
			"end claim must belong to the save deadline")
		stopLandedAssertNoOutbound(t, h.bus, "non-streaming answer must not send a second end after deadline won")
	} else {
		msg := stopLandedRequireSingleOutbound(t, h.bus, "control turn without deadline expiry must publish answer once")
		assert.Equal(t, "webchat", msg.Channel)
		assert.Equal(t, stopLandedChatID, msg.ChatID)
		assert.Equal(t, sessionID, msg.SessionID)
		assert.Equal(t, answerText, msg.Content)
		assert.Equal(t, uint32(toolSaveTerminalStreamed), ts.toolSaveTerminal.owner.Load(),
			"non-streaming reply must claim the end as Streamed")
		stopLandedAssertNoOutbound(t, h.bus, "control turn must send only one end")

		ts.publishToolSaveDeadline(false)
		assert.Equal(t, int32(0), deadlineEnds.Load(), "late deadline after reply must not emit a second end")
	}

	diskEntries := stopLandedReloadTranscriptFromDisk(t, h.store.BaseDir(), sessionID)
	var userMatches, assistantMatches []session.TranscriptEntry
	for _, entry := range diskEntries {
		switch entry.Role {
		case "user":
			if entry.ID == userEntryID && entry.Content == userPrompt {
				userMatches = append(userMatches, entry)
			}
		case "assistant":
			if entry.Content == answerText {
				assistantMatches = append(assistantMatches, entry)
			}
		}
	}
	assert.Len(t, userMatches, 1, "saved chat on disk must hold the user message once")
	assert.Len(t, assistantMatches, 1,
		"saved chat read fresh from disk must hold the non-streamed assistant answer exactly once")
}

func stopLandedRunRealTurn(t *testing.T, fireDeadlineBeforePublish bool) {
	const (
		userEntryID = "user-real-entry"
		userPrompt  = "How many apple trees are in the garden?"
		answerText  = "There are four apple trees in the garden."
	)

	h := newStopLandedHarness(t, answerText, false)
	sessionID := h.newChatSession(t, "real-turn-deadline-vs-reply")
	h.persistUserEntry(t, sessionID, userEntryID, userPrompt)

	state := newStopLandedRealTurnState()
	h.al.SetEventSyncTap(func(evt Event) {
		state.handleEvent(h, sessionID, userEntryID, fireDeadlineBeforePublish, evt)
	})
	t.Cleanup(func() { h.al.SetEventSyncTap(nil) })

	runDone := make(chan error, 1)
	loopCtx, loopCancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		loopCancel()
		h.bus.Close()
		select {
		case <-runDone:
		case <-time.After(stopLandedWaitCap):
			t.Errorf("AgentLoop.Run did not exit within %v", stopLandedWaitCap)
		}
	})
	go func() { runDone <- h.al.Run(loopCtx) }()

	require.NoError(t, h.bus.PublishInbound(context.Background(), stopLandedHumanInbound(sessionID, userEntryID, userPrompt)))

	stopLandedWaitSignal(t, state.turnStarted, "real turn EventKindTurnStart")
	state.mu.Lock()
	bindErr := state.bindErr
	ts := state.ts
	disp := state.disp
	savedID := state.deadlineSavedID
	state.mu.Unlock()
	require.NoError(t, bindErr, "turn start binding seam must succeed")
	require.Equal(t, userEntryID, savedID, "deadline binder must receive the saved user entry ID")
	require.NotNil(t, ts, "liveTurnForSession must expose the admitted turn")
	require.NotNil(t, disp, "ordinary execution disposition must be attached")

	stopLandedWaitSignal(t, state.turnEnded, "real turn EventKindTurnEnd")
	stopLandedWaitSignal(t, disp.done, "sessionWorker.processTurn completion after publishResponseIfNeeded")

	stopLandedAssertRealTurnOutcome(
		t, h, sessionID, userEntryID, userPrompt, answerText, ts, &state.deadlineEnds, fireDeadlineBeforePublish,
	)
}

func TestStopLanded_G3_RealTurnDeadlineFirstSavesAnswerOnceOnDisk(t *testing.T) {
	t.Run("deadline_first_one_end_and_answer_persisted_once_on_disk", func(t *testing.T) {
		stopLandedRunRealTurn(t, true)
	})

	t.Run("control_deadline_not_first_one_end_and_answer_persisted_once_on_disk", func(t *testing.T) {
		stopLandedRunRealTurn(t, false)
	})
}

// ---------------------------------------------------------------------------
// A stopped turn whose end was already sent at the save deadline empties its
// queue: queued person messages are reported and labelled undelivered,
// messages the turn started from (single or several) are not reported even
// when put back in the queue, empty queue gives no notice, and no reply follows.
// ---------------------------------------------------------------------------

func TestStopLanded_G4_ExpiredQueueAbandonReportsAndLabelsOnlyQueuedPersonInput(t *testing.T) {
	h := newStopLandedHarness(t, "", false)
	sessionID := h.newChatSession(t, "expired-abandon-single")
	h.persistUserEntries(t, sessionID, "entry-origin", "entry-queued")

	var notices stopLandedNoticeLog
	notices.attach(t, h.al, sessionID)

	_, status, err := h.al.enqueueHumanSteeringMessage(
		sessionID,
		stopLandedAgentID,
		providers.Message{Role: "user", Content: "queued follow-up"},
		"entry-queued",
	)
	require.NoError(t, err)
	require.Equal(t, EnqueueStatusNormal, status)

	ctx, _, deadlineEnds, _ := stopLandedBindTurnContext(
		t, sessionID, "chat-abandon-1", "turn-abandon-1", "entry-origin", []string{"corr-origin-other"}, true,
	)

	watcher := stopLandedWatchDispositionSync(t, h.store, sessionID)
	worker := &sessionWorker{parent: h.al, scope: sessionID}
	target := &continuationTarget{
		SessionKey: sessionID,
		SessionID:  sessionID,
		Channel:    "webchat",
		ChatID:     "chat-abandon-1",
	}

	worker.abandonQueuedSteering(ctx, target, errors.New("stopped turn cannot continue"), 1)

	assert.Equal(t, 0, h.al.pendingSteeringCountForScope(sessionID), "queue must be emptied")
	assert.False(t, worker.inTurn.Load(), "inTurn must be cleared when abandoning queue")
	assert.Equal(t, int32(1), deadlineEnds.Load(), "only the save deadline end may have been sent")
	stopLandedAssertNoOutbound(t, h.bus, "no reply may follow a turn ended by the save deadline")
	assert.Equal(t, []DiscardedInput{{SessionID: sessionID, MessageID: "entry-queued"}}, notices.snapshot(),
		"the queued person message must be reported exactly once to the Stop discard hook")

	watcher.waitIDs(t, h.store, sessionID, "entry-queued")

	disps, err := h.store.InputDispositions(sessionID)
	require.NoError(t, err)
	assert.Equal(t, map[string]session.InputDisposition{
		"entry-queued": {
			MessageID: "entry-queued",
			State:     session.InputStateDiscarded,
			Reason:    session.InputReasonStoppedBeforeDelivery,
		},
	}, disps, "only the queued undelivered person message may be labelled discarded in saved chat")
}

func TestStopLanded_G4_SingleAndMultiOriginOnlyNotReported(t *testing.T) {
	t.Run("single_origin_put_back_not_reported", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		sessionID := h.newChatSession(t, "single-origin-put-back")
		h.persistUserEntries(t, sessionID, "entry-origin-only")

		var notices stopLandedNoticeLog
		notices.attach(t, h.al, sessionID)

		corrOrigin, status, err := h.al.enqueueHumanSteeringMessage(
			sessionID,
			stopLandedAgentID,
			providers.Message{Role: "user", Content: "original prompt"},
			"entry-origin-only",
		)
		require.NoError(t, err)
		require.Equal(t, EnqueueStatusNormal, status)

		ctx, _, _, _ := stopLandedBindTurnContext(
			t, sessionID, "chat-single-origin", "turn-single-origin", "entry-origin-only", []string{corrOrigin}, true,
		)
		watcher := stopLandedWatchDispositionSync(t, h.store, sessionID)
		worker := &sessionWorker{parent: h.al, scope: sessionID}
		target := &continuationTarget{SessionKey: sessionID, SessionID: sessionID, Channel: "webchat", ChatID: "chat-single-origin"}

		worker.abandonQueuedSteering(ctx, target, errors.New("stopped"), 1)

		assert.Equal(t, 0, h.al.pendingSteeringCountForScope(sessionID))
		stopLandedAssertNoOutbound(t, h.bus, "origin put back must produce no outbound reply")
		assert.Empty(t, notices.snapshot(), "the starting origin message must not be reported when put back in queue")
		// Discard reporting notifies synchronously before spawning its background
		// saver, so zero hook calls above plus a flushed saver prove no write started.
		watcher.assertNoWriteStarted(t, h.store, sessionID)
	})

	t.Run("several_origin_messages_put_back_none_reported", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		sessionID := h.newChatSession(t, "multi-origin-only")
		h.persistUserEntries(t, sessionID, "origin-1", "origin-2", "origin-3")

		var notices stopLandedNoticeLog
		notices.attach(t, h.al, sessionID)

		var originCorrs []string
		for i, id := range []string{"origin-1", "origin-2", "origin-3"} {
			corr, status, err := h.al.enqueueHumanSteeringMessage(
				sessionID,
				stopLandedAgentID,
				providers.Message{Role: "user", Content: fmt.Sprintf("origin prompt %d", i+1)},
				id,
			)
			require.NoError(t, err)
			require.Equal(t, EnqueueStatusNormal, status)
			originCorrs = append(originCorrs, corr)
		}

		ctx, _, _, _ := stopLandedBindTurnContext(
			t, sessionID, "chat-multi-origin", "turn-multi-origin", "origin-1", originCorrs, true,
		)
		watcher := stopLandedWatchDispositionSync(t, h.store, sessionID)
		worker := &sessionWorker{parent: h.al, scope: sessionID}
		target := &continuationTarget{SessionKey: sessionID, SessionID: sessionID, Channel: "webchat", ChatID: "chat-multi-origin"}

		worker.abandonQueuedSteering(ctx, target, errors.New("stopped"), 1)

		assert.Equal(t, 0, h.al.pendingSteeringCountForScope(sessionID))
		stopLandedAssertNoOutbound(t, h.bus, "multi-origin put-back must produce no outbound reply")
		assert.Empty(t, notices.snapshot(), "none of the several starting origin messages may be reported when put back in queue")
		// Discard reporting notifies synchronously before spawning its background
		// saver, so zero hook calls above plus a flushed saver prove no write started.
		watcher.assertNoWriteStarted(t, h.store, sessionID)
	})
}

func TestStopLanded_G4_MultiOriginPlusOtherQueuedReportsOnlyNonOrigin(t *testing.T) {
	h := newStopLandedHarness(t, "", false)
	sessionID := h.newChatSession(t, "multi-origin-plus-others")
	h.persistUserEntries(t, sessionID,
		"other-before", "origin-1", "origin-2", "other-middle", "origin-3", "other-after",
	)

	var notices stopLandedNoticeLog
	notices.attach(t, h.al, sessionID)

	enqueue := func(id, text string) string {
		corr, status, err := h.al.enqueueHumanSteeringMessage(
			sessionID,
			stopLandedAgentID,
			providers.Message{Role: "user", Content: text},
			id,
		)
		require.NoError(t, err)
		require.Equal(t, EnqueueStatusNormal, status)
		return corr
	}

	_ = enqueue("other-before", "before origins")
	cOrig1 := enqueue("origin-1", "started turn 1")
	cOrig2 := enqueue("origin-2", "started turn 2")
	_ = enqueue("other-middle", "between origins")
	cOrig3 := enqueue("origin-3", "started turn 3")
	_ = enqueue("other-after", "after origins")

	ctx, _, _, _ := stopLandedBindTurnContext(
		t, sessionID, "chat-mixed-origin", "turn-mixed-origin", "origin-1", []string{cOrig1, cOrig2, cOrig3}, true,
	)

	watcher := stopLandedWatchDispositionSync(t, h.store, sessionID)
	worker := &sessionWorker{parent: h.al, scope: sessionID}
	target := &continuationTarget{SessionKey: sessionID, SessionID: sessionID, Channel: "webchat", ChatID: "chat-mixed-origin"}

	worker.abandonQueuedSteering(ctx, target, errors.New("stopped"), 1)

	assert.Equal(t, 0, h.al.pendingSteeringCountForScope(sessionID), "entire queue must be emptied")
	stopLandedAssertNoOutbound(t, h.bus, "no reply may follow the expired turn end")
	assert.Equal(t, []DiscardedInput{
		{SessionID: sessionID, MessageID: "other-before"},
		{SessionID: sessionID, MessageID: "other-middle"},
		{SessionID: sessionID, MessageID: "other-after"},
	}, notices.snapshot(),
		"none of the three starting origin messages may be reported; only the other queued person messages must be reported")

	watcher.waitIDs(t, h.store, sessionID, "other-before", "other-middle", "other-after")

	disps, err := h.store.InputDispositions(sessionID)
	require.NoError(t, err)
	assert.Equal(t, map[string]session.InputDisposition{
		"other-before": {MessageID: "other-before", State: session.InputStateDiscarded, Reason: session.InputReasonStoppedBeforeDelivery},
		"other-middle": {MessageID: "other-middle", State: session.InputStateDiscarded, Reason: session.InputReasonStoppedBeforeDelivery},
		"other-after":  {MessageID: "other-after", State: session.InputStateDiscarded, Reason: session.InputReasonStoppedBeforeDelivery},
	}, disps, "saved chat dispositions must label only the non-origin queued person messages")

	entries, err := h.store.ReadTranscriptWithDispositions(sessionID)
	require.NoError(t, err)
	originSet := map[string]bool{"origin-1": true, "origin-2": true, "origin-3": true}
	otherSet := map[string]bool{"other-before": true, "other-middle": true, "other-after": true}
	for _, entry := range entries {
		if originSet[entry.ID] {
			assert.Nilf(t, entry.InputDisposition, "origin entry %q must stay unlabelled", entry.ID)
		}
		if otherSet[entry.ID] {
			require.NotNilf(t, entry.InputDisposition, "non-origin entry %q must carry discarded disposition", entry.ID)
			assert.Equal(t, session.InputStateDiscarded, entry.InputDisposition.State)
			assert.Equal(t, session.InputReasonStoppedBeforeDelivery, entry.InputDisposition.Reason)
		}
	}
}

func TestStopLanded_G4_EmptyQueueAndNegativeControls(t *testing.T) {
	t.Run("empty_queue_no_notice_no_label_no_outbound", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		sessionID := h.newChatSession(t, "empty-queue")

		var notices stopLandedNoticeLog
		notices.attach(t, h.al, sessionID)

		ctx, _, _, _ := stopLandedBindTurnContext(
			t, sessionID, "chat-empty-q", "turn-empty-q", "saved-empty-q", nil, true,
		)
		watcher := stopLandedWatchDispositionSync(t, h.store, sessionID)
		worker := &sessionWorker{parent: h.al, scope: sessionID}
		target := &continuationTarget{SessionKey: sessionID, SessionID: sessionID, Channel: "webchat", ChatID: "chat-empty-q"}

		worker.abandonQueuedSteering(ctx, target, errors.New("stopped"), 1)

		assert.Equal(t, 0, h.al.pendingSteeringCountForScope(sessionID))
		stopLandedAssertNoOutbound(t, h.bus, "empty queue after expired end must emit no outbound message")
		assert.Empty(t, notices.snapshot(), "empty queue must produce no discard notice")
		watcher.assertNoWriteStarted(t, h.store, sessionID)
	})

	t.Run("negative_open_claim_not_expired_publishes_normal_notice_without_discard", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		sessionID := h.newChatSession(t, "open-claim-negative")
		h.persistUserEntries(t, sessionID, "entry-open-queued")

		var notices stopLandedNoticeLog
		notices.attach(t, h.al, sessionID)

		_, status, err := h.al.enqueueHumanSteeringMessage(
			sessionID,
			stopLandedAgentID,
			providers.Message{Role: "user", Content: "queued under open turn"},
			"entry-open-queued",
		)
		require.NoError(t, err)
		require.Equal(t, EnqueueStatusNormal, status)

		ctx, _, deadlineEnds, _ := stopLandedBindTurnContext(
			t, sessionID, "chat-open-q", "turn-open-q", "saved-open-q", nil, false,
		)
		watcher := stopLandedWatchDispositionSync(t, h.store, sessionID)
		worker := &sessionWorker{parent: h.al, scope: sessionID}
		target := &continuationTarget{SessionKey: sessionID, SessionID: sessionID, Channel: "webchat", ChatID: "chat-open-q"}

		worker.abandonQueuedSteering(ctx, target, errors.New("continuation failed"), 3)

		assert.Equal(t, 0, h.al.pendingSteeringCountForScope(sessionID))
		assert.Equal(t, int32(0), deadlineEnds.Load())
		msg := stopLandedRequireSingleOutbound(t, h.bus, "non-expired abandon must still send its failure notice")
		assert.Contains(t, msg.Content, "could not be processed")
		stopLandedAssertNoOutbound(t, h.bus, "non-expired abandon must send only one failure notice")
		assert.Empty(t, notices.snapshot(), "non-expired abandon must not invoke Stop discard hook")
		watcher.assertNoWriteStarted(t, h.store, sessionID)
	})

	t.Run("negative_non_transcript_steering_item_not_reported_as_discarded", func(t *testing.T) {
		h := newStopLandedHarness(t, "", false)
		sessionID := h.newChatSession(t, "non-transcript-item")

		var notices stopLandedNoticeLog
		notices.attach(t, h.al, sessionID)

		_, status, err := h.al.enqueueSteeringMessage(
			sessionID,
			stopLandedAgentID,
			providers.Message{Role: "user", Content: "internal steer without transcript id"},
			"corr-no-entry",
		)
		require.NoError(t, err)
		require.Equal(t, EnqueueStatusNormal, status)

		ctx, _, _, _ := stopLandedBindTurnContext(
			t, sessionID, "chat-no-entry", "turn-no-entry", "saved-no-entry", nil, true,
		)
		watcher := stopLandedWatchDispositionSync(t, h.store, sessionID)
		worker := &sessionWorker{parent: h.al, scope: sessionID}
		target := &continuationTarget{SessionKey: sessionID, SessionID: sessionID, Channel: "webchat", ChatID: "chat-no-entry"}

		worker.abandonQueuedSteering(ctx, target, errors.New("stopped"), 1)

		assert.Equal(t, 0, h.al.pendingSteeringCountForScope(sessionID))
		stopLandedAssertNoOutbound(t, h.bus, "non-transcript item must produce no outbound reply")
		assert.Empty(t, notices.snapshot(), "item without transcript entry ID must not be reported as discarded human input")
		watcher.assertNoWriteStarted(t, h.store, sessionID)
	})
}

func stopLandedWaitPendingSteering(t *testing.T, al *AgentLoop, scopeKey string, want int, desc string) {
	t.Helper()
	deadline := time.NewTimer(stopLandedWaitCap)
	defer deadline.Stop()
	for {
		got := al.pendingSteeringCountForScope(scopeKey)
		if got == want {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s: pending steering count = %d; want %d", desc, got, want)
		default:
			runtime.Gosched()
		}
	}
}

type stopLandedRealContinuationState struct {
	mu              sync.Mutex
	ts2             *turnState
	disp            *executionDisposition
	bindErr         error
	deadlineSavedID string
	deadlineEnds    atomic.Int32
	startCount      atomic.Int32
	turn1Ending     chan struct{}
	turn1Release    chan struct{}
	turn2Started    chan struct{}
	endOnce         sync.Once
	start2Once      sync.Once
}

func newStopLandedRealContinuationState() *stopLandedRealContinuationState {
	return &stopLandedRealContinuationState{
		turn1Ending:  make(chan struct{}),
		turn1Release: make(chan struct{}),
		turn2Started: make(chan struct{}),
	}
}

func (s *stopLandedRealContinuationState) handleEvent(ctx context.Context, h *stopLandedHarness, sessionID string, evt Event) {
	switch evt.Kind {
	case EventKindTurnStart:
		payload, ok := evt.Payload.(TurnStartPayload)
		if !ok || payload.SessionID != sessionID {
			return
		}
		if s.startCount.Add(1) != 2 {
			return
		}
		s.start2Once.Do(func() {
			s.bindTurn2Deadline(payload)
			ts := h.al.liveTurnForSession(sessionID)
			h.al.admission.mu.Lock()
			var disp *executionDisposition
			if owner := h.al.admission.activeScopes[sessionID]; owner != nil {
				disp = owner.execution
			}
			h.al.admission.mu.Unlock()
			s.mu.Lock()
			s.ts2 = ts
			s.disp = disp
			s.mu.Unlock()
			close(s.turn2Started)
		})
	case EventKindTurnEnd:
		payload, ok := evt.Payload.(TurnEndPayload)
		if !ok || payload.ChatID != stopLandedChatID {
			return
		}
		s.endOnce.Do(func() {
			close(s.turn1Ending)
			// Pause Turn 1 after its iteration loop finished its final steering poll
			// and before processTurn enters closeSteeringWhenDrained.
			select {
			case <-s.turn1Release:
			case <-ctx.Done():
			}
		})
	}
}

func (s *stopLandedRealContinuationState) bindTurn2Deadline(payload TurnStartPayload) {
	if payload.ordinaryToolSaveTerminal == nil {
		s.mu.Lock()
		s.bindErr = errors.New("continuation turn did not allocate ordinaryToolSaveTerminal")
		s.mu.Unlock()
		return
	}
	payload.BindOrdinaryToolSaveDeadline(func(savedID string) func(messageID, goalID string, showError bool) {
		s.mu.Lock()
		s.deadlineSavedID = savedID
		s.mu.Unlock()
		return func(_, _ string, _ bool) {
			s.deadlineEnds.Add(1)
		}
	})
}

func stopLandedRunRealContinuationFailure(t *testing.T) {
	const (
		turn1Answer = "first turn answer"
		meanwhileID = "entry-meanwhile"
	)
	startedIDs := []string{"entry-start-1", "entry-start-2", "entry-start-3"}

	provider := newStopLandedContinuationFailProvider(turn1Answer, errors.New("status: 403 forbidden"))
	h := newStopLandedHarnessWithProvider(t, provider)
	sessionID := h.newChatSession(t, "real-path-multi-origin-putback")
	allIDs := append([]string{"entry-turn1"}, startedIDs...)
	allIDs = append(allIDs, meanwhileID)
	h.persistUserEntries(t, sessionID, allIDs...)

	turn1Msg := stopLandedHumanInbound(sessionID, "entry-turn1", "start first turn")
	target, err := h.al.buildContinuationTarget(turn1Msg)
	require.NoError(t, err)
	require.NotNil(t, target)
	scopeKey := target.SessionKey

	var notices stopLandedNoticeLog
	notices.attach(t, h.al, sessionID)

	watcher := stopLandedWatchDispositionSync(t, h.store, sessionID)
	state := newStopLandedRealContinuationState()
	releaseTurn1 := sync.OnceFunc(func() { close(state.turn1Release) })

	loopCtx, loopCancel := context.WithCancel(context.Background())
	h.al.SetEventSyncTap(func(evt Event) {
		state.handleEvent(loopCtx, h, sessionID, evt)
	})
	runDone := make(chan error, 1)
	go func() { runDone <- h.al.Run(loopCtx) }()
	t.Cleanup(func() {
		h.al.SetEventSyncTap(nil)
		releaseTurn1()
		provider.releaseTurn1()
		provider.releaseTurn2()
		loopCancel()
		h.bus.Close()
		select {
		case <-runDone:
		case <-time.After(stopLandedWaitCap):
			t.Errorf("AgentLoop.Run did not exit within %v", stopLandedWaitCap)
		}
	})

	// Turn 1 runs cleanly through AgentLoop.Run and pauses at EventKindTurnEnd.
	require.NoError(t, h.bus.PublishInbound(context.Background(), turn1Msg))
	stopLandedWaitSignal(t, provider.call1Entered, "Turn 1 provider call")
	provider.releaseTurn1()
	stopLandedWaitSignal(t, state.turn1Ending, "Turn 1 EventKindTurnEnd")

	// Queue three real inbound messages while w.inTurn is still true so Turn 1's
	// post-turn drain continues with all three as one batch.
	for i, id := range startedIDs {
		msg := stopLandedHumanInbound(sessionID, id, fmt.Sprintf("started prompt %d", i+1))
		require.NoError(t, h.bus.PublishInbound(context.Background(), msg))
	}
	stopLandedWaitPendingSteering(t, h.al, scopeKey, len(startedIDs), "three started-from messages steered")
	releaseTurn1()

	// Turn 2 starts from all three queued messages and blocks in its provider call.
	stopLandedWaitSignal(t, state.turn2Started, "Turn 2 EventKindTurnStart")
	stopLandedWaitSignal(t, provider.call2Entered, "Turn 2 provider call")

	state.mu.Lock()
	bindErr := state.bindErr
	ts2 := state.ts2
	disp := state.disp
	savedID := state.deadlineSavedID
	state.mu.Unlock()
	require.NoError(t, bindErr, "Turn 2 deadline binding must succeed")
	require.Equal(t, "entry-start-3", savedID, "continuation turn must carry the batch's saved input ID")
	require.NotNil(t, ts2, "Turn 2 must be live")
	require.NotNil(t, disp, "execution disposition must be attached")

	// Queue another message while Turn 2 runs, then end Turn 2 via its save deadline
	// before its provider call fails and puts the three started-from messages back.
	require.NoError(t, h.bus.PublishInbound(context.Background(), stopLandedHumanInbound(sessionID, meanwhileID, "queued meanwhile")))
	stopLandedWaitPendingSteering(t, h.al, scopeKey, 1, "meanwhile message queued during Turn 2")

	ts2.publishToolSaveDeadline(false)
	require.Equal(t, int32(1), state.deadlineEnds.Load(), "save deadline must send the single end")
	require.Equal(t, uint32(toolSaveTerminalExpired), ts2.toolSaveTerminal.owner.Load(), "Turn 2 owner must be Expired")

	provider.releaseTurn2()
	stopLandedWaitSignal(t, disp.done, "processTurn completion after continuation failure and abandon")
	stopLandedAssertRealContinuationOutcome(t, h, scopeKey, sessionID, startedIDs, meanwhileID, notices.snapshot(), watcher)
}

func stopLandedAssertRealContinuationOutcome(
	t *testing.T, h *stopLandedHarness, scopeKey, sessionID string,
	startedIDs []string, meanwhileID string, gotNotices []DiscardedInput, watcher *stopLandedDispositionWatcher,
) {
	t.Helper()
	assert.Equal(t, 0, h.al.pendingSteeringCountForScope(scopeKey), "entire steering queue must be emptied")
	stopLandedAssertNoOutbound(t, h.bus, "nothing may follow the save deadline end")
	assert.Equal(t, []DiscardedInput{{SessionID: sessionID, MessageID: meanwhileID}}, gotNotices,
		"messages the continuation started from must not be reported; only the message queued meanwhile must be reported once")

	watcher.waitIDs(t, h.store, sessionID, meanwhileID)

	disps, err := h.store.InputDispositions(sessionID)
	require.NoError(t, err)
	assert.Equal(t, map[string]session.InputDisposition{
		meanwhileID: {
			MessageID: meanwhileID,
			State:     session.InputStateDiscarded,
			Reason:    session.InputReasonStoppedBeforeDelivery,
		},
	}, disps, "only the message queued meanwhile may be labelled discarded on disk")

	diskEntries := stopLandedReloadTranscriptWithDispositionsFromDisk(t, h.store.BaseDir(), sessionID)
	startedSet := make(map[string]bool, len(startedIDs))
	for _, id := range startedIDs {
		startedSet[id] = true
	}
	foundStarted := 0
	foundMeanwhile := false
	for _, entry := range diskEntries {
		if startedSet[entry.ID] {
			foundStarted++
			assert.Nilf(t, entry.InputDisposition, "started-from entry %q on disk must carry no discarded label", entry.ID)
		}
		if entry.ID == meanwhileID {
			foundMeanwhile = true
			require.NotNil(t, entry.InputDisposition, "meanwhile entry on disk must carry a discarded label")
			assert.Equal(t, session.InputStateDiscarded, entry.InputDisposition.State)
			assert.Equal(t, session.InputReasonStoppedBeforeDelivery, entry.InputDisposition.Reason)
		}
	}
	assert.Equal(t, len(startedIDs), foundStarted, "all started-from entries must be persisted unlabelled on disk")
	assert.True(t, foundMeanwhile, "meanwhile entry must be persisted on disk")
}

func TestStopLanded_G4_RealPathContinuationFailureWithSeveralQueuedMessages(t *testing.T) {
	stopLandedRunRealContinuationFailure(t)
}
