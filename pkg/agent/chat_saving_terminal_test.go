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
	"github.com/elicify-ai/omnipus/pkg/tools"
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

// savACall is one disk confirmation the store asked for in the agent tests:
// the file or directory, the bytes it held (for a file), the chat folder it
// belongs to, and whether the confirmation call has returned.
type savACall struct {
	Seq       int
	Name      string
	Base      string
	SessionID string
	IsDir     bool
	Text      string
	Completed bool
}

// savALedger records every confirmation call of a real store, lets a test
// hold or refuse transcript confirmations by signal, and keeps whether each
// confirmation call has completed.
type savALedger struct {
	baseDir string

	mu      sync.Mutex
	calls   []savACall
	seq     int
	updated chan struct{}
	perSess map[string]int

	// handle runs for each transcript confirmation of a chat folder with the
	// chat-folder transcript call number (1-based). A non-nil return refuses
	// the confirmation; nil runs the real sync after any wait it did.
	handle func(call savACall, f *os.File, nth int) error
}

func newSavALedger() *savALedger {
	return &savALedger{updated: make(chan struct{}), perSess: map[string]int{}}
}

func (l *savALedger) install(store *session.UnifiedStore) {
	l.baseDir = store.BaseDir()
	store.SetSyncChatFileForTest(l.hook)
}

func (l *savALedger) hook(f *os.File) error {
	call := l.record(f)
	var err error
	if l.handle != nil && call.Base == "transcript.jsonl" {
		l.mu.Lock()
		l.perSess[call.SessionID]++
		nth := l.perSess[call.SessionID]
		l.mu.Unlock()
		err = l.handle(call, f, nth)
	}
	if err == nil {
		err = f.Sync()
		if err != nil {
			if st, serr := f.Stat(); serr == nil && st.IsDir() {
				err = nil
			}
		}
	}
	l.markCompleted(call.Seq)
	return err
}

func (l *savALedger) record(f *os.File) savACall {
	name := f.Name()
	call := savACall{Name: name, Base: filepath.Base(name)}
	if st, err := f.Stat(); err == nil {
		call.IsDir = st.IsDir()
	}
	if !call.IsDir {
		if data, rerr := os.ReadFile(name); rerr == nil {
			call.Text = string(data)
		}
	}
	if l.baseDir != "" {
		if rel, err := filepath.Rel(l.baseDir, name); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			parts := strings.Split(rel, string(os.PathSeparator))
			call.SessionID = parts[0]
		}
	}
	l.mu.Lock()
	l.seq++
	call.Seq = l.seq
	l.calls = append(l.calls, call)
	l.notifyLocked()
	l.mu.Unlock()
	return call
}

func (l *savALedger) notifyLocked() {
	if l.updated != nil {
		close(l.updated)
	}
	l.updated = make(chan struct{})
}

func (l *savALedger) markCompleted(seq int) {
	l.mu.Lock()
	for i := range l.calls {
		if l.calls[i].Seq == seq {
			l.calls[i].Completed = true
			break
		}
	}
	l.notifyLocked()
	l.mu.Unlock()
}

func (l *savALedger) completed(seq int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range l.calls {
		if c.Seq == seq {
			return c.Completed
		}
	}
	return false
}

// completionCount counts the confirmation calls that have returned so far.
func (l *savALedger) completionCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, c := range l.calls {
		if c.Completed {
			n++
		}
	}
	return n
}

func (l *savALedger) snapshot() ([]savACall, <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]savACall(nil), l.calls...), l.updated
}

func (l *savALedger) transcriptCalls(sessionID string) int {
	calls, _ := l.snapshot()
	count := 0
	for _, c := range calls {
		if c.SessionID == sessionID && c.Base == "transcript.jsonl" {
			count++
		}
	}
	return count
}

// waitForCall waits until a transcript confirmation of sessionID after
// afterSeq whose text contains want (when want is non-empty) has been reached.
func savAWaitForTranscriptCall(t *testing.T, l *savALedger, afterSeq int, sessionID, want, what string) savACall {
	t.Helper()
	deadline := time.Now().Add(savAGuard)
	for {
		calls, wait := l.snapshot()
		for _, c := range calls {
			if c.Seq > afterSeq && c.SessionID == sessionID && c.Base == "transcript.jsonl" &&
				(want == "" || strings.Contains(c.Text, want)) {
				return c
			}
		}
		left := time.Until(deadline)
		if left <= 0 {
			t.Fatalf("disk confirmation was never reached: %s (seam never reached)", what)
		}
		timer := time.NewTimer(left)
		select {
		case <-wait:
			timer.Stop()
		case <-timer.C:
			t.Fatalf("disk confirmation was never reached: %s (seam never reached)", what)
		}
	}
}

func (l *savALedger) waitCompleted(t *testing.T, seq int, what string) {
	t.Helper()
	deadline := time.Now().Add(savAGuard)
	for {
		if l.completed(seq) {
			return
		}
		_, wait := l.snapshot()
		left := time.Until(deadline)
		if left <= 0 {
			t.Fatalf("%s: the disk confirmation call %d never returned", what, seq)
		}
		timer := time.NewTimer(left)
		select {
		case <-wait:
			timer.Stop()
		case <-timer.C:
			t.Fatalf("%s: the disk confirmation call %d never returned", what, seq)
		}
	}
}

// savATextGuidanceProblem checks one message against the spec's save error: it
// must tell the person to repair the storage and restart Omnipus without
// negating it, and must not contain any of the forbidden strings.
func savATextGuidanceProblem(msg string, forbidden ...string) string {
	lower := strings.ToLower(msg)
	for _, word := range []string{"repair", "restart"} {
		if !strings.Contains(lower, word) {
			return "the message does not mention " + word
		}
		if savANegatedBefore(lower, word) {
			return "the message negates " + word
		}
	}
	for _, f := range forbidden {
		if f != "" && strings.Contains(msg, f) {
			return "the message leaks " + f
		}
	}
	return ""
}

// savANegatedBefore reports whether word appears in a clause that negates it,
// so "do not repair" never counts as the required guidance while "could not be
// saved. Please repair" still does.
func savANegatedBefore(text, word string) bool {
	lower := strings.ToLower(text)
	const breaks = ".;,!?\u2014\n"
	for from := 0; ; {
		i := strings.Index(lower[from:], word)
		if i < 0 {
			return false
		}
		pos := from + i
		start := pos
		for start > 0 && !strings.ContainsRune(breaks, rune(lower[start-1])) {
			start--
		}
		end := pos + len(word)
		for end < len(lower) && !strings.ContainsRune(breaks, rune(lower[end])) {
			end++
		}
		clause := lower[start:end]
		for _, neg := range []string{"not ", "never ", "don't ", "dont "} {
			if strings.Contains(clause, neg) {
				return true
			}
		}
		from = pos + len(word)
	}
}

// savATurnEndTap records the root end-of-turn signal and every error message
// for the session, synchronously on the emitting goroutine, together with the
// number of completed disk confirmations at the moment each end signal fired.
type savATurnEndTap struct {
	sessionID string

	mu       sync.Mutex
	statuses []TurnEndStatus
	errors   []string
	comps    []int
	updated  chan struct{}
	count    func() int
}

func newSavATurnEndTap(sessionID string) *savATurnEndTap {
	return &savATurnEndTap{sessionID: sessionID, updated: make(chan struct{})}
}

func (r *savATurnEndTap) setCompletionCounter(fn func() int) {
	r.mu.Lock()
	r.count = fn
	r.mu.Unlock()
}

func (r *savATurnEndTap) completions() int {
	r.mu.Lock()
	fn := r.count
	r.mu.Unlock()
	if fn == nil {
		return -1
	}
	return fn()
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
		r.comps = append(r.comps, r.completionsLocked())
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

func (r *savATurnEndTap) completionsLocked() int {
	if r.count == nil {
		return -1
	}
	return r.count()
}

// snapshot returns the recorded statuses, errors and the notification channel
// in one locked step so an event that arrives right after the check cannot be
// lost.
func (r *savATurnEndTap) snapshot() ([]TurnEndStatus, []string, <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]TurnEndStatus(nil), r.statuses...), append([]string(nil), r.errors...), r.updated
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

func (r *savATurnEndTap) completionsAtEnd() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]int(nil), r.comps...)
}

func (r *savATurnEndTap) messages() []string {
	_, errs, _ := r.snapshot()
	return errs
}

// savAWaitForGuidanceError waits until a save error telling the person to
// repair the storage and restart Omnipus appears for the session and returns
// it; forbidden substrings (paths, raw causes) must not appear in it.
func savAWaitForGuidanceError(t *testing.T, tap *savATurnEndTap, within time.Duration, what string, forbidden ...string) string {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		_, errs, wait := tap.snapshot()
		for _, m := range errs {
			if savATextGuidanceProblem(m, forbidden...) == "" {
				return m
			}
		}
		left := time.Until(deadline)
		if left <= 0 {
			t.Fatalf("%s (errors seen: %q)", what, errs)
		}
		timer := time.NewTimer(left)
		select {
		case <-wait:
			timer.Stop()
		case <-timer.C:
			t.Fatalf("%s (errors seen: %q)", what, errs)
		}
	}
}

// savAWaitTurnEnd waits until the session has emitted its root end-of-turn
// signal and returns its status and the completed-confirmation count at that
// moment.
func savAWaitTurnEnd(t *testing.T, tap *savATurnEndTap, within time.Duration, what string) (TurnEndStatus, int) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		statuses, _, wait := tap.snapshot()
		if len(statuses) > 0 {
			comps := tap.completionsAtEnd()
			return statuses[0], comps[0]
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
	ledger := newSavALedger()
	ledger.install(store)
	tap.setCompletionCounter(ledger.completionCount)
	held := make(chan savACall, 1)
	entered := make(chan struct{})
	var enteredOnce sync.Once
	ledger.handle = func(call savACall, f *os.File, nth int) error {
		if call.SessionID == sessionID && strings.Contains(call.Text, `"status":"error"`) {
			select {
			case held <- call:
			default:
			}
			enteredOnce.Do(func() { close(entered) })
			<-gate
		}
		return nil
	}

	provider.releaseNow()
	savAWaitChan(t, entered, 8*time.Second,
		"disk confirmation of the error note was never reached through the store's confirmation path (seam never reached)")
	noteCall := <-held
	assert.Contains(t, noteCall.Text, `"status":"error"`, "the held confirmation is the error note's own line")

	// While the error note's confirmation is held, no end-of-turn signal of
	// any status may be emitted.
	observed := time.NewTimer(savAWindow)
	defer observed.Stop()
waitHeld:
	for {
		statuses, _, wait := tap.snapshot()
		if len(statuses) > 0 {
			t.Fatalf("the end-of-turn signal was emitted (status %q) before the error note was confirmed on disk", statuses[0])
		}
		select {
		case <-wait:
		case <-observed.C:
			break waitHeld
		}
	}
	statuses, _, _ := tap.snapshot()
	require.Empty(t, statuses, "no end-of-turn signal may be emitted while the error note's confirmation is held")

	releaseGate()
	status, compsAtEnd := savAWaitTurnEnd(t, tap, 8*time.Second,
		"after the error note was confirmed the end-of-turn signal was never emitted")
	assert.Equal(t, TurnEndStatusError, status, "a turn that ended on a provider error must report status error")
	ledger.waitCompleted(t, noteCall.Seq, "after releasing the error note's confirmation")
	assert.GreaterOrEqual(t, compsAtEnd, 1,
		"the end-of-turn signal must be emitted only after the error note's confirmation completed")
	assert.False(t, noteCall.Completed, "the error note's confirmation was still held when its call was recorded")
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

	preText := ""
	textPath := filepath.Join(store.BaseDir(), sessionID, "transcript.jsonl")
	if data, rerr := os.ReadFile(textPath); rerr == nil {
		preText = string(data)
	}

	refusal := errors.New("simulated disk refusal")
	ledger := newSavALedger()
	ledger.install(store)
	tap.setCompletionCounter(ledger.completionCount)
	postAttempt := make(chan savACall, 1)
	var postOnce sync.Once
	ledger.handle = func(call savACall, f *os.File, nth int) error {
		if endSeen.Load() {
			postOnce.Do(func() { postAttempt <- call })
			return refusal
		}
		return nil
	}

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

	status, _ := savAWaitTurnEnd(t, tap, 10*time.Second, "the stopped turn never emitted its end-of-turn signal")
	assert.NotEqual(t, TurnEndStatusCompleted, status, "a stopped turn must not report a completed status")

	var postCall savACall
	select {
	case postCall = <-postAttempt:
	case <-time.After(savAGuard):
		t.Fatalf("the write after the end-of-turn signal was never confirmed through the store's confirmation path (seam never reached)")
	}
	// The refused write is a strict post-end write: it appended a new entry to
	// the transcript that was not there before the Stop.
	assert.Contains(t, postCall.Text, preText, "the refused write appends to the transcript, keeping the earlier entries")
	newBytes := strings.TrimPrefix(postCall.Text, preText)
	assert.NotEmpty(t, strings.TrimSpace(newBytes),
		"the refused post-end write must have appended a new transcript entry")

	msg := savAWaitForGuidanceError(t, tap, 5*time.Second,
		"after the later save was refused, the existing save error telling the person to repair the storage and restart Omnipus did not appear",
		store.BaseDir(), sessionID, "simulated")
	assert.NotContains(t, strings.ToLower(msg), "simulated", "the raw failure cause must not reach the person")
	require.Error(t, store.WaitSaved(context.Background(), sessionID),
		"after the later save was refused the chat stays latched")

	raw, rerr := os.ReadFile(textPath)
	require.NoError(t, rerr)
	assert.NotContains(t, string(raw), newBytes,
		"a refused write must be truncated back and must not stay in the chat file")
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
	ledger := newSavALedger()
	ledger.install(store)
	tap.setCompletionCounter(ledger.completionCount)
	ledger.handle = func(call savACall, f *os.File, nth int) error {
		if call.SessionID == other.ID {
			heldOnce.Do(func() { close(heldReached) })
			<-gate
		}
		return nil
	}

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

	// While the drive is slow: no end-of-turn signal of any status and no
	// save error at all.
	observed := time.NewTimer(savAWindow)
	defer observed.Stop()
waitSlow:
	for {
		statuses, errs, wait := tap.snapshot()
		if len(statuses) > 0 {
			t.Fatalf("an end-of-turn signal (status %q) was emitted while the stopped turn's save was still unconfirmed", statuses[0])
		}
		if len(errs) > 0 {
			t.Fatalf("a save error (%q) appeared merely because the drive was slow", errs[0])
		}
		select {
		case <-wait:
		case <-observed.C:
			break waitSlow
		}
	}

	releaseGate()
	require.NoError(t, savARun(t, func() error {
		return store.WaitSaved(context.Background(), other.ID)
	}, 8*time.Second, "the other chat's held save must be confirmed after release"))
	require.NoError(t, savARun(t, func() error {
		return store.WaitSaved(context.Background(), sessionID)
	}, 8*time.Second, "the stopped turn's save must be confirmed after release"))
	status, compsAtEnd := savAWaitTurnEnd(t, tap, 8*time.Second, "the stopped turn never emitted its end-of-turn signal after the save confirmed")
	assert.Equal(t, TurnEndStatusAborted, status, "a stopped turn must report the aborted status")
	assert.GreaterOrEqual(t, compsAtEnd, 1,
		"the stopped turn's end signal must be emitted only after its save confirmation completed")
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

	tap := newSavATurnEndTap(sessionID)
	al.SetEventSyncTap(tap.tap)
	t.Cleanup(func() { al.SetEventSyncTap(nil) })

	other, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)

	gate := make(chan struct{})
	var gateOnce sync.Once
	releaseGate := func() { gateOnce.Do(func() { close(gate) }) }
	t.Cleanup(releaseGate)
	heldReached := make(chan struct{})
	var heldOnce sync.Once
	ledger := newSavALedger()
	ledger.install(store)
	ledger.handle = func(call savACall, f *os.File, nth int) error {
		if call.SessionID == other.ID {
			heldOnce.Do(func() { close(heldReached) })
			<-gate
		}
		return nil
	}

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
	stopIdle := func(what string) stopOutcome {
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
			t.Fatalf("%s on an idle chat was not acknowledged while a save hung in another chat", what)
			return stopOutcome{}
		}
	}
	first := stopIdle("a Stop on an idle chat")
	require.NoError(t, first.err, "a Stop on an idle chat must be accepted")
	assert.True(t, first.res.Fired || first.res.Armed, "the idle Stop must land as an accepted stop")
	second := stopIdle("a second Stop on an idle chat")
	require.NoError(t, second.err, "a second Stop on an idle chat must be accepted")

	// The idle chat has no pending turn or save work: waiting on it succeeds
	// at once, while the other chat's held save is still pending.
	idleWait := make(chan error, 1)
	go func() { idleWait <- store.WaitSaved(context.Background(), sessionID) }()
	select {
	case werr := <-idleWait:
		require.NoError(t, werr, "an idle chat Stop must not leave pending save work to wait for")
	case <-time.After(savAStopGuard):
		t.Fatalf("WaitSaved on the idle chat blocked while another chat's save hung")
	}
	otherWait := make(chan error, 1)
	go func() { otherWait <- store.WaitSaved(context.Background(), other.ID) }()
	select {
	case werr := <-otherWait:
		t.Fatalf("WaitSaved for the other chat returned (%v) while its confirmation was still held", werr)
	case <-time.After(savAWindow):
	}
	statuses, errs, _ := tap.snapshot()
	assert.Empty(t, statuses, "an idle Stop must not emit an end-of-turn signal")
	assert.Empty(t, errs, "an idle Stop must not emit a save error")

	releaseGate()
	require.NoError(t, savARun(t, func() error {
		return store.WaitSaved(context.Background(), other.ID)
	}, 8*time.Second, "the other chat's held save must be confirmed after release"))
	select {
	case werr := <-otherWait:
		require.NoError(t, werr, "the other chat's waiting call must succeed once its save is confirmed")
	case <-time.After(savAGuard):
		t.Fatalf("the other chat's waiting call did not finish after release")
	}
	require.NoError(t, savARun(t, func() error {
		return store.WaitSaved(context.Background(), sessionID)
	}, 8*time.Second, "the idle chat must have nothing left to wait for"))
}

// ---------------------------------------------------------------------------
// A real running tool interrupted while its own receipt's confirmation is held
// ---------------------------------------------------------------------------

type savAInterruptibleTool struct {
	name      string
	started   chan struct{}
	ctxDone   chan struct{}
	startOnce sync.Once
	doneOnce  sync.Once
}

func (t *savAInterruptibleTool) Name() string        { return t.name }
func (t *savAInterruptibleTool) Description() string { return "a tool that waits to be stopped" }
func (t *savAInterruptibleTool) Scope() tools.ToolScope {
	return tools.ScopeGeneral
}
func (t *savAInterruptibleTool) Category() tools.ToolCategory { return tools.CategoryCore }
func (t *savAInterruptibleTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (t *savAInterruptibleTool) Execute(ctx context.Context, _ map[string]any) *tools.ToolResult {
	t.startOnce.Do(func() { close(t.started) })
	<-ctx.Done()
	t.doneOnce.Do(func() { close(t.ctxDone) })
	return tools.ErrorResult(ctx.Err().Error()).WithError(ctx.Err())
}

// savAToolCallProvider asks for one tool call, then waits until stopped.
type savAToolCallProvider struct {
	toolName string
	calls    atomic.Int32
}

func (p *savAToolCallProvider) Chat(
	ctx context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	if p.calls.Add(1) == 1 {
		fc := providers.FunctionCall{Name: p.toolName, Arguments: "{}"}
		return &providers.LLMResponse{
			ToolCalls: []providers.ToolCall{{ID: "saving_tool_call_1", Type: "function", Name: p.toolName, Function: &fc}},
		}, nil
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func (p *savAToolCallProvider) GetDefaultModel() string { return "saving-tool-mock" }

// savANewToolAgentHarness builds the real loop with one allowed, registered
// tool offered to the agent.
func savANewToolAgentHarness(t *testing.T, provider providers.LLMProvider, tool tools.Tool) (*AgentLoop, *bus.MessageBus, string) {
	t.Helper()
	tmpDirOuter, err := os.MkdirTemp("", "agent-saving-tool-*")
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
		Sandbox: config.OmnipusSandboxConfig{ToolPolicies: map[string]string{tool.Name(): "allow"}},
	}
	offerToolLevels(cfg, tool.Name())
	busRef := bus.NewMessageBus()
	t.Cleanup(func() { busRef.Close() })
	al := mustNewAgentLoop(t, cfg, busRef, provider)
	t.Cleanup(func() { al.Close() })
	installTestSessionLauncher(t, al)
	al.RegisterTool(tool)
	inst := al.registry.primaryChatAgentForTest()
	require.NotNil(t, inst, "expected default agent")
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{
		Policies: map[string]config.ToolPolicy{tool.Name(): "allow"},
	})

	store := al.GetSessionStore()
	require.NotNil(t, store)
	meta, err := store.NewSession(session.SessionTypeChat, "test-saving-tool-chat", agentID)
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

func TestStopInterruptsARunningToolWhileItsReceiptIsUnconfirmed(t *testing.T) {
	tool := &savAInterruptibleTool{name: "saving_stop_tool", started: make(chan struct{}), ctxDone: make(chan struct{})}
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
	ledger.install(store)
	tap.setCompletionCounter(ledger.completionCount)
	held := make(chan savACall, 1)
	entered := make(chan struct{})
	var enteredOnce sync.Once
	ledger.handle = func(call savACall, f *os.File, nth int) error {
		if call.SessionID == sessionID && strings.Contains(call.Text, tool.name) {
			select {
			case held <- call:
			default:
			}
			enteredOnce.Do(func() { close(entered) })
			<-gate
		}
		return nil
	}

	savAPublishUserMessage(t, busRef, sessionID, "run the waiting tool")
	savAWaitChan(t, entered, 10*time.Second,
		"the tool receipt's disk confirmation was never reached through the store's confirmation path (seam never reached)")
	receiptCall := <-held
	assert.Contains(t, receiptCall.Text, tool.name, "the held confirmation is the tool receipt's own line")
	savAWaitChan(t, tool.started, 10*time.Second,
		"the running tool did not start while its receipt's confirmation was held; the opted-in receipt write must return early")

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
			t.Fatalf("%s was not acknowledged while a tool's save was still unconfirmed", what)
			return stopOutcome{}
		}
	}
	first := stop("Stop")
	require.NoError(t, first.err, "Stop must be accepted while a tool runs with an unconfirmed receipt")
	assert.True(t, first.res.Fired || first.res.Armed, "the running turn must be selected by the Stop")
	second := stop("a second Stop")
	require.NoError(t, second.err, "a second Stop must be accepted while a tool runs with an unconfirmed receipt")

	savAWaitChan(t, tool.ctxDone, 5*time.Second,
		"the running tool was not interrupted immediately while its receipt's confirmation was held")

	observed := time.NewTimer(savAWindow)
	defer observed.Stop()
waitTool:
	for {
		statuses, errs, wait := tap.snapshot()
		if len(statuses) > 0 {
			t.Fatalf("an end-of-turn signal (status %q) was emitted while the stopped tool's save was still unconfirmed", statuses[0])
		}
		if len(errs) > 0 {
			t.Fatalf("a save error (%q) appeared merely because the drive was slow", errs[0])
		}
		select {
		case <-wait:
		case <-observed.C:
			break waitTool
		}
	}

	releaseGate()
	ledger.waitCompleted(t, receiptCall.Seq, "after releasing the tool receipt's confirmation")
	require.NoError(t, savARun(t, func() error {
		return store.WaitSaved(context.Background(), sessionID)
	}, 8*time.Second, "the stopped tool turn's save must be confirmed after release"))
	status, compsAtEnd := savAWaitTurnEnd(t, tap, 8*time.Second, "the stopped tool turn never emitted its end-of-turn signal")
	assert.Equal(t, TurnEndStatusAborted, status, "a stopped tool turn must report the aborted status")
	assert.GreaterOrEqual(t, compsAtEnd, 1,
		"the stopped tool turn's end signal must be emitted only after its save confirmation completed")
}

// TestAgentChecksNoticePlantedFaults feeds the agent-side helper checks
// planted copies so each is shown to notice the wrong state it catches.
func TestAgentChecksNoticePlantedFaults(t *testing.T) {
	good := "The chat could not be saved. Please repair the storage and restart Omnipus."
	require.Empty(t, savATextGuidanceProblem(good, "/tmp/private-store", "chat-123", "simulated"),
		"instrument: the right guidance passes")
	assert.NotEmpty(t, savATextGuidanceProblem("Do not repair the storage; never restart Omnipus.", ""),
		"the check must notice guidance that negates repair or restart")
	assert.NotEmpty(t, savATextGuidanceProblem("Sorry, I couldn't save your message — please try again later.", ""),
		"the check must notice the old message without repair/restart guidance")
	assert.NotEmpty(t, savATextGuidanceProblem("Please repair the storage at /tmp/private-store and restart Omnipus", "/tmp/private-store"),
		"the check must notice a leaked path")

	// The end-signal completion counter: a signal recorded with zero
	// completed confirmations is noticed; one recorded after a completion is
	// accepted.
	counter := 0
	tap := newSavATurnEndTap("s1")
	tap.setCompletionCounter(func() int { return counter })
	tap.tap(Event{Kind: EventKindTurnEnd, Payload: TurnEndPayload{SessionID: "s1", IsRoot: true, Status: TurnEndStatusCompleted}})
	comps := tap.completionsAtEnd()
	require.Len(t, comps, 1)
	assert.Equal(t, 0, comps[0], "the planted fault: an end signal with no completed confirmation is recorded as zero")
	counter = 1
	tap.tap(Event{Kind: EventKindTurnEnd, Payload: TurnEndPayload{SessionID: "s1", IsRoot: true, Status: TurnEndStatusAborted}})
	comps = tap.completionsAtEnd()
	require.Len(t, comps, 2)
	assert.Equal(t, 1, comps[1], "an end signal recorded after a completed confirmation records one completion")
}
