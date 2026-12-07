package agent

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestEventBus_SubscribeEmitUnsubscribeClose(t *testing.T) {
	eventBus := NewEventBus()
	sub := eventBus.Subscribe(1)

	eventBus.Emit(Event{
		Kind: EventKindTurnStart,
		Meta: EventMeta{TurnID: "turn-1"},
	})

	select {
	case evt := <-sub.C:
		if evt.Kind != EventKindTurnStart {
			t.Fatalf("expected %v, got %v", EventKindTurnStart, evt.Kind)
		}
		if evt.Meta.TurnID != "turn-1" {
			t.Fatalf("expected turn id turn-1, got %q", evt.Meta.TurnID)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for event")
	}

	eventBus.Unsubscribe(sub.ID)
	if _, ok := <-sub.C; ok {
		t.Fatal("expected subscriber channel to be closed after unsubscribe")
	}

	eventBus.Close()
	closedSub := eventBus.Subscribe(1)
	if _, ok := <-closedSub.C; ok {
		t.Fatal("expected closed bus to return a closed subscriber channel")
	}
}

// TestIsStateCriticalEventKind asserts the drop-warning policy (M1/#283): a
// dropped EventKindNotification is WARN-class (state-critical), alongside the
// WhatsApp pairing frame, while high-frequency kinds remain DEBUG-class.
func TestIsStateCriticalEventKind(t *testing.T) {
	if !isStateCriticalEventKind(EventKindNotification) {
		t.Fatal("EventKindNotification must be warn-on-drop (M1): a dropped schedule_failed alert is state-critical")
	}
	if !isStateCriticalEventKind(EventKindWhatsAppPairing) {
		t.Fatal("EventKindWhatsAppPairing must stay warn-on-drop (#283)")
	}
	for _, k := range []EventKind{EventKindLLMRequest, EventKindToolExecStart, EventKindTurnStart} {
		if isStateCriticalEventKind(k) {
			t.Fatalf("high-frequency kind %v must NOT be warn-on-drop", k)
		}
	}
}

// TestEventBus_NotificationDrop_CountsAndIsCritical drives a real drop of an
// EventKindNotification through Emit (subscriber buffer full) and asserts it is
// counted and classified state-critical (so it logs at WARN, not DEBUG).
func TestEventBus_NotificationDrop_CountsAndIsCritical(t *testing.T) {
	eb := NewEventBus()
	sub := eb.Subscribe(1)
	defer eb.Unsubscribe(sub.ID)

	// Fill the 1-slot buffer, then overflow with notification events.
	for i := 0; i < 5; i++ {
		eb.Emit(Event{Kind: EventKindNotification})
	}
	if got := eb.Dropped(EventKindNotification); got == 0 {
		t.Fatal("expected dropped notification events to be counted")
	}
	if !isStateCriticalEventKind(EventKindNotification) {
		t.Fatal("dropped notification must be classified state-critical (WARN)")
	}
}

func TestEventBus_DropsWhenSubscriberIsFull(t *testing.T) {
	eventBus := NewEventBus()
	sub := eventBus.Subscribe(1)
	defer eventBus.Unsubscribe(sub.ID)

	start := time.Now()
	for i := 0; i < 1000; i++ {
		eventBus.Emit(Event{Kind: EventKindLLMRequest})
	}

	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("Emit took too long with a blocked subscriber: %s", elapsed)
	}

	if got := eventBus.Dropped(EventKindLLMRequest); got != 999 {
		t.Fatalf("expected 999 dropped events, got %d", got)
	}
}

// TestEventBus_MustNotDropEventKind_DeliversWithinRetryWindow proves the
// 2026-07-31 burst-drop fix: a SubTurnSpawn/SubTurnEnd event that hits a
// momentarily-full subscriber buffer is NOT dropped immediately (unlike
// ordinary best-effort events) as long as the subscriber drains in time to
// make room within mustNotDropEventKindTimeout.
func TestEventBus_MustNotDropEventKind_DeliversWithinRetryWindow(t *testing.T) {
	eb := NewEventBus()
	sub := eb.Subscribe(1)
	defer eb.Unsubscribe(sub.ID)

	eb.Emit(Event{Kind: EventKindLLMRequest}) // fills the 1-slot buffer

	drained := make(chan struct{})
	go func() {
		time.Sleep(30 * time.Millisecond)
		<-sub.C // frees the slot well within mustNotDropEventKindTimeout (250ms)
		close(drained)
	}()

	start := time.Now()
	eb.Emit(Event{Kind: EventKindSubTurnSpawn})
	elapsed := time.Since(start)

	<-drained

	if elapsed >= mustNotDropEventKindTimeout {
		t.Fatalf("expected Emit to succeed as soon as the subscriber drained, well under the %s retry window; took %s",
			mustNotDropEventKindTimeout, elapsed)
	}
	if got := eb.Dropped(EventKindSubTurnSpawn); got != 0 {
		t.Fatalf("expected the spawn event to be delivered via the bounded retry, not dropped; got %d drops", got)
	}

	select {
	case evt := <-sub.C:
		if evt.Kind != EventKindSubTurnSpawn {
			t.Fatalf("expected the delivered event to be EventKindSubTurnSpawn, got %v", evt.Kind)
		}
	case <-time.After(time.Second):
		t.Fatal("expected the spawn event to be sitting in the subscriber buffer after Emit returned")
	}
}

// TestEventBus_DelegatedTaskLimit_DeliversWithinRetryWindow proves the
// operator's single identified limit notice gets the same bounded delivery
// protection as sub-turn span boundaries, without making ordinary error
// frames non-lossy.
func TestEventBus_DelegatedTaskLimit_DeliversWithinRetryWindow(t *testing.T) {
	eb := NewEventBus()
	sub := eb.Subscribe(1)
	defer eb.Unsubscribe(sub.ID)

	eb.Emit(Event{Kind: EventKindLLMRequest}) // fills the 1-slot buffer

	drained := make(chan struct{})
	go func() {
		time.Sleep(30 * time.Millisecond)
		<-sub.C
		close(drained)
	}()

	identified := Event{
		Kind: EventKindError,
		Payload: ErrorPayload{
			Code: string(CodeDelegatedTaskLimit),
		},
	}
	eb.Emit(identified)
	<-drained

	if got := eb.Dropped(EventKindError); got != 0 {
		t.Fatalf("expected delegated-task limit notice to use the bounded retry, got %d drops", got)
	}
	select {
	case evt := <-sub.C:
		payload, ok := evt.Payload.(ErrorPayload)
		if !ok || payload.Code != string(CodeDelegatedTaskLimit) {
			t.Fatalf("expected identified delegated-task limit event, got %#v", evt.Payload)
		}
	case <-time.After(time.Second):
		t.Fatal("expected delegated-task limit notice after subscriber drained")
	}
}

func TestEventBus_OrdinaryError_RemainsBestEffort(t *testing.T) {
	eb := NewEventBus()
	sub := eb.Subscribe(1)
	defer eb.Unsubscribe(sub.ID)

	eb.Emit(Event{Kind: EventKindLLMRequest}) // fills the 1-slot buffer
	start := time.Now()
	eb.Emit(Event{Kind: EventKindError, Payload: ErrorPayload{Code: string(CodeTurnTimedOut)}})

	if elapsed := time.Since(start); elapsed >= mustNotDropEventKindTimeout {
		t.Fatalf("ordinary error unexpectedly used bounded retry; took %s", elapsed)
	}
	if got := eb.Dropped(EventKindError); got != 1 {
		t.Fatalf("expected ordinary full-buffer error to be dropped immediately, got %d drops", got)
	}
}

// TestEventBus_MustNotDropEventKind_BoundedThenDropped proves the other half
// of the fix's contract: when the subscriber never drains, Emit still gives
// up and drops the event — it must NOT block the calling (agent turn)
// goroutine indefinitely just because one subscriber is stuck. The wait is
// bounded to approximately mustNotDropEventKindTimeout, and the drop is still
// counted so it's observable (Dropped()/WARN log).
func TestEventBus_MustNotDropEventKind_BoundedThenDropped(t *testing.T) {
	eb := NewEventBus()
	sub := eb.Subscribe(1)
	defer eb.Unsubscribe(sub.ID)

	eb.Emit(Event{Kind: EventKindLLMRequest}) // fills the 1-slot buffer; never drained

	start := time.Now()
	eb.Emit(Event{Kind: EventKindSubTurnEnd})
	elapsed := time.Since(start)

	if elapsed < mustNotDropEventKindTimeout {
		t.Fatalf("expected Emit to wait out the full %s retry window before giving up, only waited %s",
			mustNotDropEventKindTimeout, elapsed)
	}
	if elapsed > mustNotDropEventKindTimeout+500*time.Millisecond {
		t.Fatalf("expected Emit's blocking retry to stay bounded (~%s), took %s — this would stall the calling turn goroutine",
			mustNotDropEventKindTimeout, elapsed)
	}
	if got := eb.Dropped(EventKindSubTurnEnd); got != 1 {
		t.Fatalf("expected the timed-out spawn/end event to still be counted as dropped, got %d", got)
	}
}

// TestEventBus_MustNotDropEventKind_ClosedBusStillCounts proves the 2026-07-31
// review's Finding 1: Emit on an already-closed bus used to hit `if b.closed {
// return }` with zero counter increment and zero log, for ANY event kind —
// including a must-not-drop one arriving from a straggling sub-turn's
// deferred cleanup racing AgentLoop.Close (subturns are not waited on by the
// shutdown drain, per cancel_prearm.go). A dropped spawn/end during shutdown
// must still be observable via Dropped(), the same invariant every other
// drop path already honors.
func TestEventBus_MustNotDropEventKind_ClosedBusStillCounts(t *testing.T) {
	eb := NewEventBus()
	eb.Close()

	eb.Emit(Event{Kind: EventKindSubTurnEnd})

	if got := eb.Dropped(EventKindSubTurnEnd); got != 1 {
		t.Fatalf("expected a must-not-drop event emitted on a closed bus to still be counted, got %d", got)
	}
	eb.Emit(Event{
		Kind:    EventKindError,
		Payload: ErrorPayload{Code: string(CodeDelegatedTaskLimit)},
	})
	if got := eb.Dropped(EventKindError); got != 1 {
		t.Fatalf("expected a delegated-task limit notice emitted on a closed bus to still be counted, got %d", got)
	}
	// A non-must-not-drop kind on a closed bus stays silent-drop (unchanged,
	// high-frequency kinds are lossy by design even when live).
	eb.Emit(Event{Kind: EventKindLLMRequest})
	if got := eb.Dropped(EventKindLLMRequest); got != 0 {
		t.Fatalf("expected an ordinary event kind on a closed bus to stay uncounted (lossy by design), got %d", got)
	}
}

// TestEventBus_MustNotDropEventKind_SharedDeadlineNotMultipliedAndDoesNotBlockOthers
// proves the 2026-07-31 review's Findings 2 and 3 together:
//   - Finding 3: N full subscribers must cost ONE mustNotDropEventKindTimeout
//     total on the emitting goroutine, not N*timeout (the retry budget is a
//     single shared deadline, not per-subscriber).
//   - Finding 2: the retry must not hold EventBus.mu, so a concurrent
//     Subscribe/Unsubscribe/Emit from another goroutine is never blocked
//     behind one stuck subscriber's retry window.
func TestEventBus_MustNotDropEventKind_SharedDeadlineNotMultipliedAndDoesNotBlockOthers(t *testing.T) {
	eb := NewEventBus()
	subA := eb.Subscribe(1)
	subB := eb.Subscribe(1)
	defer eb.Unsubscribe(subA.ID)
	defer eb.Unsubscribe(subB.ID)

	// Fill both subscribers' single-slot buffers; neither is ever drained, so
	// both will need the full retry window.
	eb.Emit(Event{Kind: EventKindLLMRequest})
	eb.Emit(Event{Kind: EventKindLLMRequest})

	// A third, unrelated subscriber must be able to Subscribe/Unsubscribe, and
	// an unrelated Emit for it must complete immediately, WHILE the retry
	// above is still in flight — proving the lock isn't held across the wait.
	unblocked := make(chan time.Duration, 1)
	go func() {
		time.Sleep(20 * time.Millisecond) // let the retry above start first
		start := time.Now()
		subC := eb.Subscribe(1)
		eb.Emit(Event{Kind: EventKindLLMRequest})
		eb.Unsubscribe(subC.ID)
		unblocked <- time.Since(start)
	}()

	start := time.Now()
	eb.Emit(Event{Kind: EventKindSubTurnEnd})
	elapsed := time.Since(start)

	if elapsed > mustNotDropEventKindTimeout+500*time.Millisecond {
		t.Fatalf("expected two full subscribers to cost ONE shared %s retry window, not one per subscriber; took %s",
			mustNotDropEventKindTimeout, elapsed)
	}
	// The counter is per-subscriber-missed, not per-Emit-call (unchanged from
	// the pre-fix design) — both subA and subB timed out, so 2, not 1.
	if got := eb.Dropped(EventKindSubTurnEnd); got != 2 {
		t.Fatalf("expected one drop counted per subscriber that missed the event (2 subscribers), got %d", got)
	}

	select {
	case d := <-unblocked:
		if d >= mustNotDropEventKindTimeout {
			t.Fatalf("expected the concurrent Subscribe/Emit/Unsubscribe to complete near-instantly, "+
				"not be blocked behind the other goroutine's retry; took %s", d)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("concurrent Subscribe/Emit/Unsubscribe never completed — likely blocked behind the retry's lock, " +
			"which is exactly the writer-starvation stall this fix must avoid")
	}
}

// TestEventBus_SyncTapSeesEveryEventUnderBackpressure proves the #823
// catch-up-redesign design's core lossless-numbering guarantee (§1.3):
// EventBus.SetSyncTap's callback sees every single Emit call, even when a
// subscriber's channel is saturated and best-effort delivery drops the
// event for every subscriber. The gateway's per-session numbering hub (Lane
// A) taps here, never subscribes, for exactly this reason: a Subscribe
// channel is deliberately lossy (see Emit's own best-effort/mustNotDropEvent
// split above), but the frame numbering that answers "what happened, in
// what order" must never have a hole a live subscriber's backpressure could
// have caused.
func TestEventBus_SyncTapSeesEveryEventUnderBackpressure(t *testing.T) {
	eb := NewEventBus()
	// A single-slot subscriber that is never drained: every Emit call below
	// drops for this subscriber under the pre-existing best-effort semantics.
	sub := eb.Subscribe(1)
	defer eb.Unsubscribe(sub.ID)
	eb.Emit(Event{Kind: EventKindLLMRequest}) // fills the 1-slot buffer

	var mu sync.Mutex
	var tapped []EventKind
	eb.SetSyncTap(func(evt Event) {
		mu.Lock()
		tapped = append(tapped, evt.Kind)
		mu.Unlock()
	})

	const n = 500
	for i := 0; i < n; i++ {
		eb.Emit(Event{Kind: EventKindToolExecStart})
	}

	mu.Lock()
	defer mu.Unlock()
	if len(tapped) != n {
		t.Fatalf("expected the sync tap to observe all %d events despite a permanently "+
			"saturated subscriber, got %d — a tap that can miss an event under backpressure "+
			"defeats the whole point of numbering ahead of subscriber fan-out", n, len(tapped))
	}
	for i, k := range tapped {
		if k != EventKindToolExecStart {
			t.Fatalf("tap event %d: expected EventKindToolExecStart, got %v", i, k)
		}
	}
	// The lossy subscriber path must be completely unaffected by the tap's
	// existence: it still drops under backpressure exactly as before
	// SetSyncTap existed.
	if dropped := eb.Dropped(EventKindToolExecStart); dropped == 0 {
		t.Fatal("expected the saturated subscriber to still record drops — SetSyncTap must not " +
			"change ordinary subscriber backpressure semantics")
	}
}

// TestEventBus_SyncTapSeesEventsEmittedAfterClose proves the tap's
// "sees everything" guarantee extends past Close, mirroring the existing
// must-not-drop-event guarantee for a straggling sub-turn's deferred cleanup
// racing AgentLoop.Close (TestEventBus_MustNotDropEventKind_ClosedBusStillCounts
// above) — the gateway's numbering hub needs the SAME guarantee for every
// event kind, not just the must-not-drop ones, so a shutdown race can never
// silently vanish a frame that should have been numbered.
func TestEventBus_SyncTapSeesEventsEmittedAfterClose(t *testing.T) {
	eb := NewEventBus()

	var mu sync.Mutex
	var tapped int
	eb.SetSyncTap(func(Event) {
		mu.Lock()
		tapped++
		mu.Unlock()
	})

	eb.Close()
	eb.Emit(Event{Kind: EventKindToolExecStart})

	mu.Lock()
	defer mu.Unlock()
	if tapped != 1 {
		t.Fatalf("expected the sync tap to observe an event emitted after Close, got %d calls", tapped)
	}
}

// TestEventBus_SetSyncTap_NilClearsTap proves SetSyncTap(nil) is a valid,
// safe way to remove a previously installed tap (e.g. gateway shutdown) —
// Emit must not panic and must simply stop calling it.
func TestEventBus_SetSyncTap_NilClearsTap(t *testing.T) {
	eb := NewEventBus()
	calls := 0
	eb.SetSyncTap(func(Event) { calls++ })
	eb.Emit(Event{Kind: EventKindLLMRequest})
	if calls != 1 {
		t.Fatalf("expected 1 tap call before clearing, got %d", calls)
	}

	eb.SetSyncTap(nil)
	eb.Emit(Event{Kind: EventKindLLMRequest})
	if calls != 1 {
		t.Fatalf("expected no further tap calls after SetSyncTap(nil), got %d total", calls)
	}
}

type scriptedToolProvider struct {
	calls int
}

func (m *scriptedToolProvider) Chat(
	ctx context.Context,
	messages []providers.Message,
	toolDefs []providers.ToolDefinition,
	model string,
	opts map[string]any,
) (*providers.LLMResponse, error) {
	m.calls++
	if m.calls == 1 {
		return &providers.LLMResponse{
			ToolCalls: []providers.ToolCall{
				{
					ID:        "call-1",
					Name:      "mock_custom",
					Arguments: map[string]any{"task": "ping"},
				},
			},
		}, nil
	}

	return &providers.LLMResponse{
		Content: "done",
	}, nil
}

func (m *scriptedToolProvider) GetDefaultModel() string {
	return "scripted-tool-model"
}

func TestAgentLoop_EmitsMinimalTurnEvents(t *testing.T) {
	tmpDirOuter, err := os.MkdirTemp("", "agent-eventbus-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDirOuter)
	// Nested one level below the freshly-made outer container so
	// filepath.Dir(tmpDir) (what NewAgentLoop roots the shared
	// session/task store at) is THIS test's own private tmpDirOuter,
	// never the shared OS temp root — see loop_test.go's
	// newTestAgentLoop doc comment for the leak this closes.
	tmpDir := filepath.Join(tmpDirOuter, "home")
	if err = os.MkdirAll(tmpDir, 0o700); err != nil {
		t.Fatalf("Failed to create nested home dir: %v", err)
	}

	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              tmpDir,
				DefaultModel:      config.DefaultModel{Model: "test-model"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
			List: []config.AgentConfig{{ID: "mia", Home: tmpDir}},
		},
	}

	msgBus := bus.NewMessageBus()
	provider := &scriptedToolProvider{}
	al := mustNewAgentLoop(t, cfg, msgBus, provider)
	al.RegisterTool(&mockCustomTool{})
	// Skills & Tools C-6 (D7 row 9): offered on turn 1, not a discovery subject.
	offerToolLevels(al.GetConfig(), "mock_custom")
	defaultAgent := al.registry.primaryChatAgentForTest()
	if defaultAgent == nil {
		t.Fatal("expected default agent")
	}
	// No-default-policy model (CLAUDE.md hard constraint 6): an unlisted tool
	// now fails closed to "deny" instead of the old implicit "allow", so this
	// test's own exercised tool needs an explicit agent-level grant to run.
	defaultAgent.StoreToolPolicy(&tools.ToolPolicyCfg{
		Policies: map[string]config.ToolPolicy{"mock_custom": "allow"},
	})

	sub := al.SubscribeEvents(16)
	defer al.UnsubscribeEvents(sub.ID)

	response, err := al.runAgentLoop(context.Background(), defaultAgent, processOptions{
		SessionKey:      "session-1",
		Channel:         "cli",
		ChatID:          "direct",
		UserMessage:     "run tool",
		DefaultResponse: defaultResponse,
		SendResponse:    false,
	})
	if err != nil {
		t.Fatalf("runAgentLoop failed: %v", err)
	}
	if response != "done" {
		t.Fatalf("expected final response 'done', got %q", response)
	}

	events := collectEventStream(sub.C)
	if len(events) != 8 {
		t.Fatalf("expected 8 events, got %d", len(events))
	}

	kinds := make([]EventKind, 0, len(events))
	for _, evt := range events {
		kinds = append(kinds, evt.Kind)
	}

	expectedKinds := []EventKind{
		EventKindTurnStart,
		EventKindLLMRequest,
		EventKindLLMResponse,
		EventKindToolExecStart,
		EventKindToolExecEnd,
		EventKindLLMRequest,
		EventKindLLMResponse,
		EventKindTurnEnd,
	}
	if !slices.Equal(kinds, expectedKinds) {
		t.Fatalf("unexpected event sequence: got %v want %v", kinds, expectedKinds)
	}

	turnID := events[0].Meta.TurnID
	for i, evt := range events {
		if evt.Meta.TurnID != turnID {
			t.Fatalf("event %d has mismatched turn id %q, want %q", i, evt.Meta.TurnID, turnID)
		}
		if evt.Meta.SessionKey != "session-1" {
			t.Fatalf("event %d has session key %q, want session-1", i, evt.Meta.SessionKey)
		}
	}

	startPayload, ok := events[0].Payload.(TurnStartPayload)
	if !ok {
		t.Fatalf("expected TurnStartPayload, got %T", events[0].Payload)
	}
	if startPayload.UserMessage != "run tool" {
		t.Fatalf("expected user message 'run tool', got %q", startPayload.UserMessage)
	}

	toolStartPayload, ok := events[3].Payload.(ToolExecStartPayload)
	if !ok {
		t.Fatalf("expected ToolExecStartPayload, got %T", events[3].Payload)
	}
	if toolStartPayload.Tool != "mock_custom" {
		t.Fatalf("expected tool name mock_custom, got %q", toolStartPayload.Tool)
	}

	toolEndPayload, ok := events[4].Payload.(ToolExecEndPayload)
	if !ok {
		t.Fatalf("expected ToolExecEndPayload, got %T", events[4].Payload)
	}
	if toolEndPayload.Tool != "mock_custom" {
		t.Fatalf("expected tool end payload for mock_custom, got %q", toolEndPayload.Tool)
	}
	if toolEndPayload.IsError {
		t.Fatal("expected mock_custom tool to succeed")
	}

	turnEndPayload, ok := events[len(events)-1].Payload.(TurnEndPayload)
	if !ok {
		t.Fatalf("expected TurnEndPayload, got %T", events[len(events)-1].Payload)
	}
	if turnEndPayload.Status != TurnEndStatusCompleted {
		t.Fatalf("expected completed turn, got %q", turnEndPayload.Status)
	}
	if turnEndPayload.Iterations != 2 {
		t.Fatalf("expected 2 iterations, got %d", turnEndPayload.Iterations)
	}
}

func TestAgentLoop_EmitsSteeringAndSkippedToolEvents(t *testing.T) {
	tmpDirOuter, err := os.MkdirTemp("", "agent-eventbus-steering-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDirOuter)
	// Nested one level below the freshly-made outer container so
	// filepath.Dir(tmpDir) (what NewAgentLoop roots the shared
	// session/task store at) is THIS test's own private tmpDirOuter,
	// never the shared OS temp root — see loop_test.go's
	// newTestAgentLoop doc comment for the leak this closes.
	tmpDir := filepath.Join(tmpDirOuter, "home")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		t.Fatalf("Failed to create nested home dir: %v", err)
	}

	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              tmpDir,
				DefaultModel:      config.DefaultModel{Model: "test-model"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
			List: []config.AgentConfig{{ID: "mia", Home: tmpDir}},
		},
	}

	tool1ExecCh := make(chan struct{})
	tool1 := &slowTool{name: "tool_one", duration: 50 * time.Millisecond, execCh: tool1ExecCh}
	tool2 := &slowTool{name: "tool_two", duration: 50 * time.Millisecond}

	provider := &toolCallProvider{
		toolCalls: []providers.ToolCall{
			{
				ID:   "call_1",
				Type: "function",
				Name: "tool_one",
				Function: &providers.FunctionCall{
					Name:      "tool_one",
					Arguments: "{}",
				},
				Arguments: map[string]any{},
			},
			{
				ID:   "call_2",
				Type: "function",
				Name: "tool_two",
				Function: &providers.FunctionCall{
					Name:      "tool_two",
					Arguments: "{}",
				},
				Arguments: map[string]any{},
			},
		},
		finalResp: "steered response",
	}

	msgBus := bus.NewMessageBus()
	al := mustNewAgentLoop(t, cfg, msgBus, provider)
	al.RegisterTool(tool1)
	offerToolLevels(al.GetConfig(), tool1.Name())
	al.RegisterTool(tool2)
	offerToolLevels(al.GetConfig(), tool2.Name())
	defaultAgent := al.registry.primaryChatAgentForTest()
	if defaultAgent == nil {
		t.Fatal("expected default agent")
	}
	// No-default-policy model (CLAUDE.md hard constraint 6): both exercised
	// tools need an explicit agent-level grant, or they fail closed to "deny"
	// before the steering/skip behavior under test ever gets a chance to run.
	defaultAgent.StoreToolPolicy(&tools.ToolPolicyCfg{
		Policies: map[string]config.ToolPolicy{"tool_one": "allow", "tool_two": "allow"},
	})

	sub := al.SubscribeEvents(32)
	defer al.UnsubscribeEvents(sub.ID)

	resultCh := make(chan string, 1)
	go func() {
		resp, _ := al.processDirectWithChannelPrimaryForTest(context.Background(), "do something", "test-session", "test", "chat1")
		resultCh <- resp
	}()

	select {
	case <-tool1ExecCh:
	// 30s, not 2s. This is a LIVENESS wait — "has the first tool started
	// yet" — not a performance assertion, so the deadline only needs to be
	// long enough that a slow or contended runner cannot be mistaken for a
	// hang. At 2s it tipped over on the CI worker under a full-package run
	// (observed twice at 2.31s and 2.74s) while passing in isolation there
	// in 0.297s, i.e. it was reporting scheduler contention as a product
	// failure. Nothing about the behaviour under test is time-bounded: the
	// tools are mock 50ms sleeps and the provider is in-memory.
	case <-time.After(30 * time.Second):
		t.Fatal("timeout waiting for tool_one to start")
	}

	if err := al.Steer(providers.Message{Role: "user", Content: "change course"}); err != nil {
		t.Fatalf("Steer failed: %v", err)
	}

	select {
	case resp := <-resultCh:
		if resp != "steered response" {
			t.Fatalf("expected steered response, got %q", resp)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for steered response")
	}

	events := collectEventStream(sub.C)
	steeringEvt, ok := findEvent(events, EventKindSteeringInjected)
	if !ok {
		t.Fatal("expected steering injected event")
	}
	steeringPayload, ok := steeringEvt.Payload.(SteeringInjectedPayload)
	if !ok {
		t.Fatalf("expected SteeringInjectedPayload, got %T", steeringEvt.Payload)
	}
	if steeringPayload.Count != 1 {
		t.Fatalf("expected 1 steering message, got %d", steeringPayload.Count)
	}

	skippedEvt, ok := findEvent(events, EventKindToolExecSkipped)
	if !ok {
		t.Fatal("expected skipped tool event")
	}
	skippedPayload, ok := skippedEvt.Payload.(ToolExecSkippedPayload)
	if !ok {
		t.Fatalf("expected ToolExecSkippedPayload, got %T", skippedEvt.Payload)
	}
	if skippedPayload.Tool != "tool_two" {
		t.Fatalf("expected skipped tool_two, got %q", skippedPayload.Tool)
	}

	interruptEvt, ok := findEvent(events, EventKindInterruptReceived)
	if !ok {
		t.Fatal("expected interrupt received event")
	}
	interruptPayload, ok := interruptEvt.Payload.(InterruptReceivedPayload)
	if !ok {
		t.Fatalf("expected InterruptReceivedPayload, got %T", interruptEvt.Payload)
	}
	if interruptPayload.Role != "user" {
		t.Fatalf("expected interrupt role user, got %q", interruptPayload.Role)
	}
	if interruptPayload.Kind != InterruptKindSteering {
		t.Fatalf("expected steering interrupt kind, got %q", interruptPayload.Kind)
	}
	if interruptPayload.ContentLen != len("change course") {
		t.Fatalf("expected interrupt content len %d, got %d", len("change course"), interruptPayload.ContentLen)
	}
}

// recordingFailFirstProvider records EVERY request it receives (copied per
// call, so later in-place mutation of the loop's slice cannot rewrite what
// was observed) and fails the first N calls with failError before answering
// with successResp. The serialization instrument for the plain-history
// recovery repairs (ruling §3 row 3): the strictly-smaller-retry proof needs
// the actual bytes of attempt 1 and attempt 2, not just call counts. Test-
// local to this file; loop_test.go is size-pinned and must not grow.
type recordingFailFirstProvider struct {
	mu          sync.Mutex
	requests    [][]providers.Message
	failures    int
	failError   error
	successResp string
}

func (p *recordingFailFirstProvider) Chat(
	ctx context.Context,
	messages []providers.Message,
	tools []providers.ToolDefinition,
	model string,
	opts map[string]any,
) (*providers.LLMResponse, error) {
	p.mu.Lock()
	snap := make([]providers.Message, len(messages))
	copy(snap, messages)
	p.requests = append(p.requests, snap)
	call := len(p.requests)
	p.mu.Unlock()
	if call <= p.failures {
		return nil, p.failError
	}
	return &providers.LLMResponse{
		Content:   p.successResp,
		ToolCalls: []providers.ToolCall{},
	}, nil
}

func (p *recordingFailFirstProvider) GetDefaultModel() string {
	return "mock-fail-model"
}

func (p *recordingFailFirstProvider) request(n int) []providers.Message {
	p.mu.Lock()
	defer p.mu.Unlock()
	if n < 1 || n > len(p.requests) {
		return nil
	}
	return p.requests[n-1]
}

func (p *recordingFailFirstProvider) calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

func TestAgentLoop_EmitsContextCompressEventOnRetry(t *testing.T) {
	tmpDirOuter, err := os.MkdirTemp("", "agent-eventbus-compress-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDirOuter)
	// Nested one level below the freshly-made outer container so
	// filepath.Dir(tmpDir) (what NewAgentLoop roots the shared
	// session/task store at) is THIS test's own private tmpDirOuter,
	// never the shared OS temp root — see loop_test.go's
	// newTestAgentLoop doc comment for the leak this closes.
	tmpDir := filepath.Join(tmpDirOuter, "home")
	if err = os.MkdirAll(tmpDir, 0o700); err != nil {
		t.Fatalf("Failed to create nested home dir: %v", err)
	}

	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              tmpDir,
				DefaultModel:      config.DefaultModel{Model: "test-model"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
			List: []config.AgentConfig{{ID: "mia", Home: tmpDir}},
		},
	}
	// Pin the window (ADR-066 D2 rung 3, the global default) so the
	// proactive pre-call check (docs/internal/agent-refactor/context.md
	// §"Compression paths") does NOT pre-empt the first LLM call and the
	// mockProvider's context-limit error instead drives the REACTIVE
	// retry-compress path — the documented fallback for when the estimate
	// undershoots reality. 131072, not 32768: a since-fixed bug in
	// sentToolSurfaceTokens (ADR-071 D3's manifest-bucket-key readers)
	// used to silently undercount a ToolSearch-loaded tool's cost as its
	// preview-line size rather than its full schema — once that was
	// corrected the tool surface counts for genuinely more, and 32768 no
	// longer left this test's small seeded history comfortably under
	// budget (the proactive check started firing first, defeating the
	// point of this test). A wider window restores the original margin
	// against the now-accurate estimate.
	cfg.Context.DefaultContextWindow = intPtr(131072)

	contextErr := stringError("InvalidParameter: Total tokens of image and text exceed max message tokens")
	provider := &recordingFailFirstProvider{
		failures:    1,
		failError:   contextErr,
		successResp: "Recovered from context error",
	}
	msgBus := bus.NewMessageBus()
	al := mustNewAgentLoop(t, cfg, msgBus, provider)
	defaultAgent := al.registry.primaryChatAgentForTest()
	if defaultAgent == nil {
		t.Fatal("expected default agent")
	}

	// Plain-history recovery fixture, repaired per the 2026-10-01 ruling §3
	// row 1 and its E14 caveat: the seed must carry genuinely NET-removable
	// text. The old ~90-byte pair could never overcome the ≥254 bytes of
	// required breadcrumb framing (header installed in system content AND
	// system parts), so the force path correctly stopped with the actual
	// rejection — a fixture defect, not a production one. Two completed old
	// plain exchanges with multi-KB deterministic text are seeded in THIS
	// test's exact active scope ("session-1" is both the seed key and the
	// runAgentLoop invocation key), each with a unique marker the assertions
	// trace through the recorded requests. Only exchange 1 is older than the
	// newest plain assistant (exchange 2's assistant is the floor, ruling
	// §1), so exactly one eligible eviction endpoint exists and the strict
	// shrink is attributable to it.
	const (
		seedMark1 = "SEEDMARK-ALPHA-7f3a"
		seedMark2 = "SEEDMARK-BETA-7f3a"
	)
	seedExchange := func(mark, word string) []providers.Message {
		filler := strings.Repeat(word, 240) // ~2.6KB deterministic removable text per message
		return []providers.Message{
			// The marker sits AFTER the filler, beyond rune 80: the eviction
			// breadcrumb quotes the 80-rune HEAD snippet of every evicted
			// line (breadcrumb_archive.go::archiveBreadcrumbEntry), and a
			// head-positioned marker would ride that snippet into the retry
			// request even after its exchange legitimately slid away.
			{Role: "user", Content: filler + " " + mark},
			{Role: "assistant", Content: filler},
		}
	}
	seed := append(seedExchange(seedMark1, "alpha lore "), seedExchange(seedMark2, "beta lore ")...)
	seed = append(seed, providers.Message{Role: "user", Content: "Trigger message"})
	seedWindowHistory(defaultAgent.Sessions, "session-1", seed)

	sub := al.SubscribeEvents(16)
	defer al.UnsubscribeEvents(sub.ID)

	resp, err := al.runAgentLoop(context.Background(), defaultAgent, processOptions{
		SessionKey:      "session-1",
		Channel:         "cli",
		ChatID:          "direct",
		UserMessage:     "Trigger message",
		DefaultResponse: defaultResponse,
		SendResponse:    false,
	})
	if err != nil {
		t.Fatalf("runAgentLoop failed: %v", err)
	}
	if resp != "Recovered from context error" {
		t.Fatalf("expected retry success, got %q", resp)
	}

	// Positive control (ruling §3 row 1): the FIRST recorded provider request
	// must actually contain both seed markers — the seed sat in the active
	// scope and was really sent, so the retry's shrink is attributable to the
	// seeded history and not to unrelated framing churn.
	req1 := provider.request(1)
	if !requestContains(req1, seedMark1) || !requestContains(req1, seedMark2) {
		t.Fatalf("fixture positive control failed: the first provider request must carry both seed markers")
	}
	// MAJ-CW-012's serialization instrument: the retry's normalized retained
	// payload — the exact measure the forced pass itself is guarded by
	// (retainedPayloadSize: breadcrumbs and marks in, transient model-only
	// notice out) — must be STRICTLY smaller than the rejected one, and only
	// the eligible prefix may leave: exchange 1's marker is gone, exchange
	// 2's marker is still there because exchange 2's assistant is the floor.
	req2 := provider.request(2)
	size1, sizeErr := retainedPayloadSize(nil, req1)
	if sizeErr != nil {
		t.Fatalf("normalize request 1: %v", sizeErr)
	}
	size2, sizeErr := retainedPayloadSize(nil, req2)
	if sizeErr != nil {
		t.Fatalf("normalize request 2: %v", sizeErr)
	}
	if size2 >= size1 {
		t.Fatalf("FR-032/MAJ-CW-012: the retry's retained payload must shrink strictly; req1=%d req2=%d normalized bytes", size1, size2)
	}
	if requestContains(req2, seedMark1) {
		t.Fatal("the eligible oldest prefix (exchange 1) must be gone from the retry request")
	}
	if !requestContains(req2, seedMark2) {
		t.Fatal("exchange 2 must survive the relief: only the eligible prefix leaves (newest plain assistant is the floor)")
	}

	events := collectEventStream(sub.C)
	retryEvt, ok := findEvent(events, EventKindLLMRetry)
	if !ok {
		t.Fatal("expected llm retry event")
	}
	retryPayload, ok := retryEvt.Payload.(LLMRetryPayload)
	if !ok {
		t.Fatalf("expected LLMRetryPayload, got %T", retryEvt.Payload)
	}
	if retryPayload.Reason != "context_limit" {
		t.Fatalf("expected context_limit retry reason, got %q", retryPayload.Reason)
	}
	if retryPayload.Attempt != 1 {
		t.Fatalf("expected retry attempt 1, got %d", retryPayload.Attempt)
	}

	compressEvt, ok := findEvent(events, EventKindContextCompress)
	if !ok {
		t.Fatal("expected context compress event")
	}
	payload, ok := compressEvt.Payload.(ContextCompressPayload)
	if !ok {
		t.Fatalf("expected ContextCompressPayload, got %T", compressEvt.Payload)
	}
	if payload.Reason != ContextCompressReasonRetry {
		t.Fatalf("expected retry compress reason, got %q", payload.Reason)
	}
	if payload.DroppedMessages == 0 {
		t.Fatal("expected dropped messages to be recorded")
	}
}

func TestAgentLoop_EmitsFollowUpQueuedEvent(t *testing.T) {
	tmpDirOuter, err := os.MkdirTemp("", "agent-eventbus-followup-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDirOuter)
	// Nested one level below the freshly-made outer container so
	// filepath.Dir(tmpDir) (what NewAgentLoop roots the shared
	// session/task store at) is THIS test's own private tmpDirOuter,
	// never the shared OS temp root — see loop_test.go's
	// newTestAgentLoop doc comment for the leak this closes.
	tmpDir := filepath.Join(tmpDirOuter, "home")
	if err = os.MkdirAll(tmpDir, 0o700); err != nil {
		t.Fatalf("Failed to create nested home dir: %v", err)
	}

	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              tmpDir,
				DefaultModel:      config.DefaultModel{Model: "test-model"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
			List: []config.AgentConfig{{ID: "mia", Home: tmpDir}},
		},
	}

	provider := &toolCallProvider{
		toolCalls: []providers.ToolCall{
			{
				ID:   "call_async_1",
				Type: "function",
				Name: "async_followup",
				Function: &providers.FunctionCall{
					Name:      "async_followup",
					Arguments: "{}",
				},
				Arguments: map[string]any{},
			},
		},
		finalResp: "async launched",
	}

	msgBus := bus.NewMessageBus()
	al := mustNewAgentLoop(t, cfg, msgBus, provider)
	doneCh := make(chan struct{})
	al.RegisterTool(&asyncFollowUpTool{
		name:          "async_followup",
		followUpText:  "background result",
		completionSig: doneCh,
	})
	defaultAgent := al.registry.primaryChatAgentForTest()
	offerToolLevels(al.GetConfig(), "async_followup")
	if defaultAgent == nil {
		t.Fatal("expected default agent")
	}
	// No-default-policy model (CLAUDE.md hard constraint 6): the async tool
	// under test needs an explicit agent-level grant, or it fails closed to
	// "deny" and the follow-up-queued behavior never fires.
	defaultAgent.StoreToolPolicy(&tools.ToolPolicyCfg{
		Policies: map[string]config.ToolPolicy{"async_followup": "allow"},
	})

	sub := al.SubscribeEvents(32)
	defer al.UnsubscribeEvents(sub.ID)

	resp, err := al.runAgentLoop(context.Background(), defaultAgent, processOptions{
		SessionKey:      "session-1",
		Channel:         "cli",
		ChatID:          "direct",
		UserMessage:     "run async tool",
		DefaultResponse: defaultResponse,
		SendResponse:    false,
	})
	if err != nil {
		t.Fatalf("runAgentLoop failed: %v", err)
	}
	if resp != "async launched" {
		t.Fatalf("expected final response 'async launched', got %q", resp)
	}

	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for async tool completion")
	}

	followUpEvt := waitForEvent(t, sub.C, 2*time.Second, func(evt Event) bool {
		return evt.Kind == EventKindFollowUpQueued
	})
	payload, ok := followUpEvt.Payload.(FollowUpQueuedPayload)
	if !ok {
		t.Fatalf("expected FollowUpQueuedPayload, got %T", followUpEvt.Payload)
	}
	if payload.SourceTool != "async_followup" {
		t.Fatalf("expected source tool async_followup, got %q", payload.SourceTool)
	}
	if payload.Channel != "cli" {
		t.Fatalf("expected channel cli, got %q", payload.Channel)
	}
	if payload.ChatID != "direct" {
		t.Fatalf("expected chat id direct, got %q", payload.ChatID)
	}
	if payload.ContentLen != len("background result") {
		t.Fatalf("expected content len %d, got %d", len("background result"), payload.ContentLen)
	}
	if followUpEvt.Meta.SessionKey != "session-1" {
		t.Fatalf("expected session key session-1, got %q", followUpEvt.Meta.SessionKey)
	}
	if followUpEvt.Meta.TurnID == "" {
		t.Fatal("expected follow-up event to include turn id")
	}
}

func collectEventStream(ch <-chan Event) []Event {
	var events []Event
	for {
		select {
		case evt, ok := <-ch:
			if !ok {
				return events
			}
			events = append(events, evt)
		default:
			return events
		}
	}
}

func waitForEvent(t *testing.T, ch <-chan Event, timeout time.Duration, match func(Event) bool) Event {
	t.Helper()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	for {
		select {
		case evt, ok := <-ch:
			if !ok {
				t.Fatal("event stream closed before expected event arrived")
			}
			if match(evt) {
				return evt
			}
		case <-timer.C:
			t.Fatal("timed out waiting for expected event")
		}
	}
}

func findEvent(events []Event, kind EventKind) (Event, bool) {
	for _, evt := range events {
		if evt.Kind == kind {
			return evt, true
		}
	}
	return Event{}, false
}

type stringError string

func (e stringError) Error() string {
	return string(e)
}

type asyncFollowUpTool struct {
	name          string
	followUpText  string
	completionSig chan struct{}
}

func (t *asyncFollowUpTool) Name() string {
	return t.name
}

func (t *asyncFollowUpTool) Description() string {
	return "async follow-up tool for testing"
}

func (t *asyncFollowUpTool) Parameters() map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": map[string]any{},
	}
}

func (t *asyncFollowUpTool) Scope() tools.ToolScope       { return tools.ScopeGeneral }
func (t *asyncFollowUpTool) Category() tools.ToolCategory { return tools.CategoryCore }

func (t *asyncFollowUpTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	return tools.AsyncResult("async follow-up scheduled")
}

func (t *asyncFollowUpTool) ExecuteAsync(
	ctx context.Context,
	args map[string]any,
	cb tools.AsyncCallback,
) *tools.ToolResult {
	go func() {
		cb(ctx, &tools.ToolResult{ForLLM: t.followUpText})
		if t.completionSig != nil {
			close(t.completionSig)
		}
	}()
	return tools.AsyncResult("async follow-up scheduled")
}

var (
	_ tools.Tool          = (*mockCustomTool)(nil)
	_ tools.AsyncExecutor = (*asyncFollowUpTool)(nil)
)

// TestEventBus_HookObserverBuffer_FastConsumer_NoDrops verifies the production
// hookObserverBufferSize=64 is adequate for a consumer that drains at or
// faster than the producer's rate. Regression guard for #165.
//
// A subprocess hook observer that processes events quickly (typical case)
// should never see drops at typical agent-loop emission rates.
func TestEventBus_HookObserverBuffer_FastConsumer_NoDrops(t *testing.T) {
	bus := NewEventBus()
	sub := bus.Subscribe(hookObserverBufferSize) // 64
	defer bus.Unsubscribe(sub.ID)

	// Drain in a goroutine — no sleep, immediate recv.
	done := make(chan struct{})
	received := 0
	go func() {
		defer close(done)
		for range sub.C {
			received++
		}
	}()

	// Emit 200 events — burst exceeds buffer size but consumer keeps up.
	for i := 0; i < 200; i++ {
		bus.Emit(Event{Kind: EventKindToolExecStart})
	}

	// Close the bus to terminate the consumer goroutine.
	bus.Unsubscribe(sub.ID)
	<-done

	if dropped := bus.Dropped(EventKindToolExecStart); dropped != 0 {
		t.Fatalf("fast consumer must see zero drops; got %d (received %d/200)",
			dropped, received)
	}
}

// TestEventBus_HookObserverBuffer_SlowConsumer_BoundedDrops verifies the
// drop-counter mechanism actually fires when a subprocess hook observer
// lags behind the producer. This is the operational warning signal: a
// non-zero drop count in production should prompt the operator to either
// drain faster or raise the buffer. Regression guard for #165.
//
// The test simulates a sustained burst against a deliberately-slow
// observer to make drops measurable and verifiable.
func TestEventBus_HookObserverBuffer_SlowConsumer_BoundedDrops(t *testing.T) {
	bus := NewEventBus()
	sub := bus.Subscribe(hookObserverBufferSize) // 64

	// Slow consumer — drain rate matched to the burst length so the buffer
	// fills and excess drops. 200µs per event vs. instant emit means each
	// emit lap fills the buffer before the consumer drains 1 event.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range sub.C {
			time.Sleep(200 * time.Microsecond)
		}
	}()

	// Burst large enough that even buffer=1024 fills before the slow consumer
	// drains: 5000 events × 200µs drain = 1s of consumer work behind. Producer
	// is instant, so ~4000 drops are expected.
	const burst = 5000
	for i := 0; i < burst; i++ {
		bus.Emit(Event{Kind: EventKindToolExecStart})
	}

	bus.Unsubscribe(sub.ID)
	<-done

	dropped := bus.Dropped(EventKindToolExecStart)
	if dropped == 0 {
		t.Fatalf("slow consumer must see drops on a %d-event burst with 200µs/recv drain — "+
			"the drop counter is the operator's only warning signal; "+
			"if drops aren't being reported, the back-pressure path is broken", burst)
	}
	if dropped > int64(burst) {
		t.Fatalf("dropped count (%d) exceeded events emitted (%d) — counter logic broken",
			dropped, burst)
	}
	t.Logf("buffer=%d slow consumer dropped %d/%d events under sustained burst — "+
		"this is the expected behavior; operators should monitor Dropped() in production",
		hookObserverBufferSize, dropped, burst)
}
