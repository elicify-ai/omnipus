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

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Saving a chat in the background: end-of-turn signals and Stop.
//
// The real agent loop runs on a real store with real files. Only the model is
// scripted and the disk confirmation may be held or refused through the
// store's approved test function. All expectations come from the approved
// saving spec: the first final signal waits for the work written before it,
// later writes stay strict, Stop interrupts compute at once and its
// acknowledgement never waits for a save, and no save error appears merely
// because the drive is slow.

const (
	savAGuard     = 4 * time.Second
	savAStopGuard = 3 * time.Second
	savAWindow    = 250 * time.Millisecond
)

// savAFailingProvider waits for its gate and then fails with an authentication
// error, so the turn ends early with an error note to write.
type savAFailingProvider struct {
	entered chan struct{}
	release chan struct{}
	enter   sync.Once
	rel     sync.Once
}

func newSavAFailingProvider() *savAFailingProvider {
	return &savAFailingProvider{entered: make(chan struct{}), release: make(chan struct{})}
}

func (p *savAFailingProvider) Chat(
	_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	p.enter.Do(func() { close(p.entered) })
	<-p.release
	return nil, &common.ProviderError{Status: 401, Body: `{"error":{"message":"unauthorized"}}`}
}

func (p *savAFailingProvider) GetDefaultModel() string { return "saving-failing-mock" }

func (p *savAFailingProvider) releaseNow() { p.rel.Do(func() { close(p.release) }) }

// savACancellableProvider waits until its call context is canceled, so a Stop
// interrupts it at once.
type savACancellableProvider struct {
	entered chan struct{}
	ctxDone chan struct{}
	enter   sync.Once
	done    sync.Once
}

func newSavACancellableProvider() *savACancellableProvider {
	return &savACancellableProvider{entered: make(chan struct{}), ctxDone: make(chan struct{})}
}

func (p *savACancellableProvider) Chat(
	ctx context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	p.enter.Do(func() { close(p.entered) })
	<-ctx.Done()
	p.done.Do(func() { close(p.ctxDone) })
	return nil, ctx.Err()
}

func (p *savACancellableProvider) GetDefaultModel() string { return "saving-cancellable-mock" }

// savANewAgentHarness builds the real loop on its own home and store, installs
// the real lifecycle and inbox stores, and starts the loop.
func savANewAgentHarness(t *testing.T, provider providers.LLMProvider) (*AgentLoop, *bus.MessageBus, string) {
	t.Helper()
	tmpDirOuter, err := os.MkdirTemp("", "agent-saving-*")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(tmpDirOuter) })
	tmpDir := filepath.Join(tmpDirOuter, "home")
	require.NoError(t, os.MkdirAll(tmpDir, 0o700))

	const agentID = "mia"
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              tmpDir,
				DefaultModel:      config.DefaultModel{Model: "test-model"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
			List: []config.AgentConfig{{ID: agentID, Name: "Mia"}},
		},
	}
	busRef := bus.NewMessageBus()
	t.Cleanup(func() { busRef.Close() })
	al := mustNewAgentLoop(t, cfg, busRef, provider)
	t.Cleanup(func() { al.Close() })
	installTestSessionLauncher(t, al)

	store := al.GetSessionStore()
	require.NotNil(t, store)
	meta, err := store.NewSession(session.SessionTypeChat, "test-saving-chat", agentID)
	require.NoError(t, err)

	runDone := make(chan error, 1)
	t.Cleanup(func() {
		select {
		case <-runDone:
		case <-time.After(5 * time.Second):
		}
	})
	loopCtx, loopCancel := context.WithCancel(context.Background())
	t.Cleanup(loopCancel)
	go func() { runDone <- al.Run(loopCtx) }()
	return al, busRef, meta.ID
}

func savAPublishUserMessage(t *testing.T, busRef *bus.MessageBus, sessionID, content string) {
	t.Helper()
	require.NoError(t, busRef.PublishInbound(context.Background(), bus.InboundMessage{
		Channel:       "webchat",
		Sender:        bus.SenderInfo{CanonicalID: "saving-test-user"},
		ChatID:        "saving-chat",
		Content:       content,
		SessionID:     sessionID,
		UserInitiated: true,
		Metadata:      map[string]string{"agent_id": "mia"},
	}))
}

func savAWaitChan(t *testing.T, ch <-chan struct{}, within time.Duration, what string) {
	t.Helper()
	timer := time.NewTimer(within)
	defer timer.Stop()
	select {
	case <-ch:
	case <-timer.C:
		t.Fatalf("%s (hang guard, not a latency assertion)", what)
	}
}

func savARun(t *testing.T, fn func() error, within time.Duration, what string) error {
	t.Helper()
	ch := make(chan error, 1)
	go func() { ch <- fn() }()
	timer := time.NewTimer(within)
	defer timer.Stop()
	select {
	case err := <-ch:
		return err
	case <-timer.C:
		t.Fatalf("%s (hang guard, not a latency assertion)", what)
		return nil
	}
}

func savAIsTranscriptFile(f *os.File, sessionID string) bool {
	if f == nil || f.Name() == "" {
		return false
	}
	if filepath.Base(f.Name()) != "transcript.jsonl" {
		return false
	}
	return filepath.Base(filepath.Dir(f.Name())) == sessionID
}

// savASyncHook builds a confirmation function that holds or refuses the chat's
// transcript confirmation by signal and otherwise lets the real sync run.
func savASyncHook(t *testing.T, sessionID string, decide func(call int) (hold <-chan struct{}, refuse error)) func(*os.File) error {
	t.Helper()
	var calls atomic.Int32
	return func(f *os.File) error {
		if savAIsTranscriptFile(f, sessionID) {
			n := int(calls.Add(1))
			hold, refuse := decide(n)
			if hold != nil {
				<-hold
			}
			if refuse != nil {
				return refuse
			}
		}
		if err := f.Sync(); err != nil {
			if st, serr := f.Stat(); serr == nil && st.IsDir() {
				return nil
			}
			return err
		}
		return nil
	}
}

// savATurnEndTap records the root end-of-turn signal and every error message
// for the session, synchronously on the emitting goroutine.
type savATurnEndTap struct {
	sessionID string

	mu       sync.Mutex
	statuses []TurnEndStatus
	errors   []string
	updated  chan struct{}
}

func newSavATurnEndTap(sessionID string) *savATurnEndTap {
	return &savATurnEndTap{sessionID: sessionID, updated: make(chan struct{})}
}

func (r *savATurnEndTap) notifyLocked() {
	if r.updated != nil {
		close(r.updated)
	}
	r.updated = make(chan struct{})
}

func (r *savATurnEndTap) tap(evt Event) {
	switch evt.Kind {
	case EventKindTurnEnd:
		payload, ok := evt.Payload.(TurnEndPayload)
		if !ok || payload.SessionID != r.sessionID || !payload.IsRoot {
			return
		}
		r.mu.Lock()
		r.statuses = append(r.statuses, payload.Status)
		r.notifyLocked()
		r.mu.Unlock()
	case EventKindError:
		payload, ok := evt.Payload.(ErrorPayload)
		if !ok || payload.SessionID != r.sessionID {
			return
		}
		r.mu.Lock()
		r.errors = append(r.errors, payload.Message)
		r.notifyLocked()
		r.mu.Unlock()
	}
}

func (r *savATurnEndTap) endCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.statuses)
}

func (r *savATurnEndTap) firstStatus() (TurnEndStatus, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.statuses) == 0 {
		return "", false
	}
	return r.statuses[0], true
}

func (r *savATurnEndTap) messages() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.errors...)
}

func savAGuidanceError(msgs []string) (string, bool) {
	for _, m := range msgs {
		lower := strings.ToLower(m)
		if strings.Contains(lower, "repair") && strings.Contains(lower, "restart") {
			return m, true
		}
	}
	return "", false
}

// savAWaitForGuidanceError waits until a save error telling the person to
// repair the storage and restart Omnipus appears for the session.
func savAWaitForGuidanceError(t *testing.T, tap *savATurnEndTap, within time.Duration, what string) string {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		tap.mu.Lock()
		msg, ok := savAGuidanceError(tap.errors)
		seen := append([]string(nil), tap.errors...)
		wait := tap.updated
		tap.mu.Unlock()
		if ok {
			return msg
		}
		left := time.Until(deadline)
		if left <= 0 {
			t.Fatalf("%s (errors seen: %q)", what, seen)
		}
		timer := time.NewTimer(left)
		select {
		case <-wait:
			timer.Stop()
		case <-timer.C:
			t.Fatalf("%s (errors seen: %q)", what, seen)
		}
	}
}

// savAWaitTurnEnd waits until the session has emitted its root end-of-turn
// signal and returns its status.
func savAWaitTurnEnd(t *testing.T, tap *savATurnEndTap, within time.Duration, what string) TurnEndStatus {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		tap.mu.Lock()
		status, ok := TurnEndStatus(""), false
		if len(tap.statuses) > 0 {
			status, ok = tap.statuses[0], true
		}
		wait := tap.updated
		tap.mu.Unlock()
		if ok {
			return status
		}
		left := time.Until(deadline)
		if left <= 0 {
			t.Fatalf("%s (hang guard, not a latency assertion)", what)
		}
		timer := time.NewTimer(left)
		select {
		case <-wait:
			timer.Stop()
		case <-timer.C:
			t.Fatalf("%s (hang guard, not a latency assertion)", what)
		}
	}
}

func (r *savATurnEndTap) updatedChan() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.updated
}

// ---------------------------------------------------------------------------
// Early-ended turn: the end signal waits for the error note written before it
// ---------------------------------------------------------------------------

func TestEarlyEndedTurnWaitsForWrittenErrorBeforeEndSignal(t *testing.T) {
	provider := newSavAFailingProvider()
	t.Cleanup(provider.releaseNow)
	al, busRef, sessionID := savANewAgentHarness(t, provider)
	store := al.GetSessionStore()
	require.NotNil(t, store)

	tap := newSavATurnEndTap(sessionID)
	al.SetEventSyncTap(tap.tap)
	t.Cleanup(func() { al.SetEventSyncTap(nil) })

	savAPublishUserMessage(t, busRef, sessionID, "please fail")
	savAWaitChan(t, provider.entered, 10*time.Second, "timeout waiting for the turn to reach the model call")

	gate := make(chan struct{})
	var gateOnce sync.Once
	releaseGate := func() { gateOnce.Do(func() { close(gate) }) }
	t.Cleanup(releaseGate)
	entered := make(chan struct{})
	var enteredOnce sync.Once
	store.SetSyncChatFileForTest(savASyncHook(t, sessionID, func(int) (<-chan struct{}, error) {
		enteredOnce.Do(func() { close(entered) })
		return gate, nil
	}))

	provider.releaseNow()

	held := false
	deadline := time.After(8 * time.Second)
	for !held {
		if status, ok := tap.firstStatus(); ok {
			t.Fatalf("the end-of-turn signal was emitted (status %q) before the error note was confirmed on disk", status)
		}
		select {
		case <-entered:
			held = true
		case <-tap.updatedChan():
		case <-deadline:
			t.Fatalf("disk confirmation of the error note was never reached (end signal seen: %v)", tap.endCount() > 0)
		}
	}

	observed := time.After(savAWindow)
observeHeld:
	for {
		select {
		case <-tap.updatedChan():
			if status, ok := tap.firstStatus(); ok {
				t.Fatalf("the end-of-turn signal (status %q) was emitted while the error note was still unconfirmed on disk", status)
			}
		case <-observed:
			break observeHeld
		}
	}

	releaseGate()
	status := savAWaitTurnEnd(t, tap, 8*time.Second, "after the error note was confirmed the end-of-turn signal was never emitted")
	assert.Equal(t, TurnEndStatusError, status, "a turn that ended on a provider error must report status error")
	require.NoError(t, savARun(t, func() error {
		return store.WaitSaved(context.Background(), sessionID)
	}, savAGuard, "waiting for the saved error note must finish"))

	entries, err := store.ReadTranscript(sessionID)
	require.NoError(t, err)
	savedError := false
	for _, e := range entries {
		if e.Status == "error" {
			savedError = true
		}
	}
	assert.True(t, savedError, "the error note confirmed before the end signal must be saved in the chat transcript")
}

// ---------------------------------------------------------------------------
// A later strict write after the end signal stays strict; its refusal shows
// the existing save error
// ---------------------------------------------------------------------------

func TestRefusedLaterSaveAfterEndSignalShowsExistingSaveError(t *testing.T) {
	provider := newSavACancellableProvider()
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

	savAPublishUserMessage(t, busRef, sessionID, "please wait until stopped")
	savAWaitChan(t, provider.entered, 10*time.Second, "timeout waiting for the turn to reach the model call")

	refusal := errors.New("simulated disk refusal")
	postAttempt := make(chan struct{})
	var postOnce sync.Once
	store.SetSyncChatFileForTest(func(f *os.File) error {
		if endSeen.Load() && savAIsTranscriptFile(f, sessionID) {
			postOnce.Do(func() { close(postAttempt) })
			return refusal
		}
		if err := f.Sync(); err != nil {
			if st, serr := f.Stat(); serr == nil && st.IsDir() {
				return nil
			}
			return err
		}
		return nil
	})

	type stopOutcome struct {
		res StopResult
		err error
	}
	stopped := make(chan stopOutcome, 1)
	go func() {
		res, err := al.StopSession(context.Background(), StopRequest{
			SessionID: sessionID,
			By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "saving-test-user"},
			Channel:   "web",
		})
		stopped <- stopOutcome{res, err}
	}()
	select {
	case out := <-stopped:
		require.NoError(t, out.err, "Stop must be accepted")
	case <-time.After(savAStopGuard):
		t.Fatalf("Stop was not acknowledged within %s", savAStopGuard)
	}

	status := savAWaitTurnEnd(t, tap, 10*time.Second, "the stopped turn never emitted its end-of-turn signal")
	assert.NotEqual(t, TurnEndStatusCompleted, status, "a stopped turn must not report a completed status")

	savAWaitChan(t, postAttempt, savAGuard,
		"the write after the end-of-turn signal was never confirmed through the store's confirmation path (seam never reached)")

	msg := savAWaitForGuidanceError(t, tap, 5*time.Second,
		"after the later save was refused, the existing save error telling the person to repair the storage and restart Omnipus did not appear")
	assert.NotContains(t, strings.ToLower(msg), "simulated", "the raw failure cause must not reach the person")

	entries, err := store.ReadTranscript(sessionID)
	require.NoError(t, err)
	for _, e := range entries {
		assert.NotEqual(t, "error", e.Status, "a refused note after the end signal must not be recorded as saved")
		assert.NotEqual(t, session.EntryTypeTurnCancelled, e.Type, "a refused stopping marker must not be recorded as saved")
	}
}

// ---------------------------------------------------------------------------
// Stop while another chat's save hangs: acknowledged, second Stop accepted,
// compute interrupted at once, no save error for slowness
// ---------------------------------------------------------------------------

func TestStopAcknowledgedAndRepeatedWhileASaveHangsInAnotherChat(t *testing.T) {
	provider := newSavACancellableProvider()
	al, busRef, sessionID := savANewAgentHarness(t, provider)
	store := al.GetSessionStore()
	require.NotNil(t, store)

	tap := newSavATurnEndTap(sessionID)
	al.SetEventSyncTap(tap.tap)
	t.Cleanup(func() { al.SetEventSyncTap(nil) })

	other, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)

	// Start the turn first: its own input write must be confirmed before the
	// other chat's confirmation starts hanging.
	savAPublishUserMessage(t, busRef, sessionID, "work until stopped")
	savAWaitChan(t, provider.entered, 10*time.Second, "timeout waiting for the turn to reach the model call")

	gate := make(chan struct{})
	var gateOnce sync.Once
	releaseGate := func() { gateOnce.Do(func() { close(gate) }) }
	t.Cleanup(releaseGate)
	heldReached := make(chan struct{})
	var heldOnce sync.Once
	store.SetSyncChatFileForTest(func(f *os.File) error {
		if savAIsTranscriptFile(f, other.ID) {
			heldOnce.Do(func() { close(heldReached) })
			<-gate
		}
		if err := f.Sync(); err != nil {
			if st, serr := f.Stat(); serr == nil && st.IsDir() {
				return nil
			}
			return err
		}
		return nil
	})

	writeOther := make(chan error, 1)
	go func() {
		_, _, werr := store.AppendModelMessage(session.TurnWaitsLater, other.ID, session.ModelAppend{
			Message:        providers.Message{Role: "user", Content: "line in the other chat"},
			ViewMembership: session.ViewMembershipBoth,
			Source:         session.EntrySource{Kind: "user", Principal: "tester"},
			AgentID:        "mia",
		})
		writeOther <- werr
	}()
	savAWaitChan(t, heldReached, savAGuard,
		"the held save in the other chat was never reached through the store's confirmation path (seam never reached)")
	select {
	case werr := <-writeOther:
		require.NoError(t, werr, "the other chat's opted-in write must return before its confirmation")
	case <-time.After(savAGuard):
		t.Fatalf("the other chat's opted-in write did not return while its confirmation was held")
	}

	type stopOutcome struct {
		res StopResult
		err error
	}
	stop := func(what string) stopOutcome {
		ch := make(chan stopOutcome, 1)
		go func() {
			res, serr := al.StopSession(context.Background(), StopRequest{
				SessionID: sessionID,
				By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "saving-test-user"},
				Channel:   "web",
			})
			ch <- stopOutcome{res, serr}
		}()
		select {
		case out := <-ch:
			return out
		case <-time.After(savAStopGuard):
			t.Fatalf("%s was not acknowledged while a save hung in another chat", what)
			return stopOutcome{}
		}
	}
	first := stop("Stop")
	require.NoError(t, first.err, "Stop must be accepted while a save hangs in another chat")
	assert.True(t, first.res.Fired || first.res.Armed, "the running turn must be selected by the Stop")
	second := stop("a second Stop")
	require.NoError(t, second.err, "a second Stop must be accepted while a save hangs in another chat")

	savAWaitChan(t, provider.ctxDone, 5*time.Second,
		"the running model call was not interrupted immediately while a save hung in another chat")

	// While the drive is slow: no save error and no successful end signal.
	observed := time.After(savAWindow)
observeSlowDrive:
	for {
		if status, ok := tap.firstStatus(); ok && status == TurnEndStatusCompleted {
			t.Fatalf("a successful end-of-turn signal was emitted while the turn's save was still unconfirmed")
		}
		if msg, ok := savAGuidanceError(tap.messages()); ok {
			t.Fatalf("a save error (%q) appeared merely because the drive was slow", msg)
		}
		select {
		case <-tap.updatedChan():
		case <-observed:
			break observeSlowDrive
		}
	}

	releaseGate()
	require.NoError(t, savARun(t, func() error {
		return store.WaitSaved(context.Background(), other.ID)
	}, 8*time.Second, "the other chat's held save must be confirmed after release"))
	require.NoError(t, savARun(t, func() error {
		return store.WaitSaved(context.Background(), sessionID)
	}, 8*time.Second, "the stopped turn's save must be confirmed after release"))
	status := savAWaitTurnEnd(t, tap, 8*time.Second, "the stopped turn never emitted its end-of-turn signal after the save confirmed")
	assert.NotEqual(t, TurnEndStatusCompleted, status, "a stopped turn must not report a completed status")
}

// ---------------------------------------------------------------------------
// Stop on an idle chat: no extra wait and accepted while a save hangs in
// another chat
// ---------------------------------------------------------------------------

func TestStopOnIdleChatIsAcceptedWhileASaveHangsInAnotherChat(t *testing.T) {
	provider := newSavACancellableProvider()
	al, _, sessionID := savANewAgentHarness(t, provider)
	store := al.GetSessionStore()
	require.NotNil(t, store)

	other, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)

	gate := make(chan struct{})
	var gateOnce sync.Once
	releaseGate := func() { gateOnce.Do(func() { close(gate) }) }
	t.Cleanup(releaseGate)
	heldReached := make(chan struct{})
	var heldOnce sync.Once
	store.SetSyncChatFileForTest(func(f *os.File) error {
		if savAIsTranscriptFile(f, other.ID) {
			heldOnce.Do(func() { close(heldReached) })
			<-gate
		}
		if err := f.Sync(); err != nil {
			if st, serr := f.Stat(); serr == nil && st.IsDir() {
				return nil
			}
			return err
		}
		return nil
	})

	writeOther := make(chan error, 1)
	go func() {
		_, _, werr := store.AppendModelMessage(session.TurnWaitsLater, other.ID, session.ModelAppend{
			Message:        providers.Message{Role: "user", Content: "line in the other chat"},
			ViewMembership: session.ViewMembershipBoth,
			Source:         session.EntrySource{Kind: "user", Principal: "tester"},
			AgentID:        "mia",
		})
		writeOther <- werr
	}()
	savAWaitChan(t, heldReached, savAGuard,
		"the held save in the other chat was never reached through the store's confirmation path (seam never reached)")
	select {
	case werr := <-writeOther:
		require.NoError(t, werr, "the other chat's opted-in write must return before its confirmation")
	case <-time.After(savAGuard):
		t.Fatalf("the other chat's opted-in write did not return while its confirmation was held")
	}

	type stopOutcome struct {
		res StopResult
		err error
	}
	stopIdle := func(what string) {
		ch := make(chan stopOutcome, 1)
		go func() {
			res, serr := al.StopSession(context.Background(), StopRequest{
				SessionID: sessionID,
				By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "saving-test-user"},
				Channel:   "web",
			})
			ch <- stopOutcome{res, serr}
		}()
		select {
		case out := <-ch:
			require.NoError(t, out.err, "%s on an idle chat must be accepted", what)
		case <-time.After(savAStopGuard):
			t.Fatalf("%s on an idle chat was not acknowledged while a save hung in another chat", what)
		}
	}
	stopIdle("a Stop on an idle chat")
	stopIdle("a second Stop on an idle chat")

	releaseGate()
	require.NoError(t, savARun(t, func() error {
		return store.WaitSaved(context.Background(), other.ID)
	}, 8*time.Second, "the other chat's held save must be confirmed after release"))
	require.NoError(t, savARun(t, func() error {
		return store.WaitSaved(context.Background(), sessionID)
	}, 8*time.Second, "the idle chat must have nothing left to wait for"))
}
