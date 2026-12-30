package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/runner"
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

var savADayFile = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}\.jsonl$`)

// savACall is one disk confirmation the store asked for in the agent tests:
// the file or directory, the bytes it held (for a file), the chat folder it
// belongs to, and whether the confirmation call returned (Completed) or was
// refused (Refused).
type savACall struct {
	Seq       int
	Name      string
	Base      string
	Rel       string
	SessionID string
	InHistory bool
	IsDir     bool
	Text      string
	Completed bool
	Refused   bool
}

func (c savACall) isTranscript() bool {
	if c.IsDir {
		return false
	}
	return c.Base == "transcript.jsonl" || savADayFile.MatchString(c.Base)
}

// savALedger records every confirmation call of a real store, lets a test
// hold or refuse transcript confirmations by signal, and keeps whether each
// confirmation call completed or was refused. It follows the seam contract:
// a nil handle result passes through the real sync, completion is recorded
// only after that sync succeeds, and a sync error is never swallowed.
type savALedger struct {
	baseDir string

	mu      sync.Mutex
	calls   []savACall
	seq     int
	updated chan struct{}
	perSess map[string]int

	// handle runs for each transcript confirmation of a chat folder with the
	// chat-folder transcript call number (1-based). A non-nil return refuses
	// the confirmation; nil lets the real sync run.
	handle func(call savACall, f *os.File, nth int) error
}

func newSavALedger() *savALedger {
	return &savALedger{updated: make(chan struct{}), perSess: map[string]int{}}
}

func (l *savALedger) install(store *session.UnifiedStore) {
	l.baseDir = store.BaseDir()
	store.SetSyncChatFileForTest(l.hook)
}

func (l *savALedger) hook(f *os.File, syncFn func() error) error {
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
		err = syncFn()
	}
	l.markReturned(call.Seq, err)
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
			call.Rel = filepath.Clean(rel)
			parts := strings.Split(rel, string(os.PathSeparator))
			call.SessionID = parts[0]
			call.InHistory = len(parts) > 1 && parts[1] == session.ChatHistoryIndexDirectory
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

func (l *savALedger) markReturned(seq int, err error) {
	l.mu.Lock()
	for i := range l.calls {
		if l.calls[i].Seq == seq {
			l.calls[i].Completed = err == nil
			l.calls[i].Refused = err != nil
			break
		}
	}
	l.notifyLocked()
	l.mu.Unlock()
}

// snapshot returns the recorded calls and the notification channel in one
// locked step, so a completion that arrives right after the check cannot be
// missed by a wait on a stale channel.
func (l *savALedger) snapshot() ([]savACall, <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]savACall(nil), l.calls...), l.updated
}

// calls returns the recorded calls at this instant.
func (l *savALedger) callsNow() []savACall {
	calls, _ := l.snapshot()
	return calls
}

// refusedSeq returns the sequence number of the first confirmation of the
// session that returned the injected refusal, or 0.
func (l *savALedger) refusedSeq(sessionID string) int {
	calls := l.callsNow()
	for _, c := range calls {
		if c.SessionID == sessionID && c.Refused {
			return c.Seq
		}
	}
	return 0
}

// callsAfter returns the session's confirmation calls recorded after seq,
// whatever the file (order rows, window and directory included).
func (l *savALedger) callsAfter(sessionID string, seq int) []savACall {
	var out []savACall
	for _, c := range l.callsNow() {
		if c.SessionID == sessionID && c.Seq > seq {
			out = append(out, c)
		}
	}
	return out
}

// savANoCallAfterProblem checks that no confirmation of the session's files
// was recorded after the injected refusal.
func savANoCallAfterProblem(calls []savACall, sessionID string, refusalSeq int) string {
	if refusalSeq == 0 {
		return "no refused confirmation of the session was recorded, so the no-retry check has no start"
	}
	for _, c := range calls {
		if c.SessionID == sessionID && c.Seq > refusalSeq {
			return "a further confirmation of " + c.Base + " ran after the injected refusal"
		}
	}
	return ""
}

// savARequiredCutProblem checks the confirmations recorded for one chat at a
// boundary instant (a WaitSaved return or an end signal's emission). The
// record holding lineText must be confirmed at that instant. When that record
// is a model record (it carries a model_message or model_ref payload), the
// spec's cut also confirms its order row and its window image, after the
// archive bytes, in that order. A chat-only transcript record (an error note,
// a chat answer entry, a marker) has no order row or window image of its own,
// so only its transcript confirmation belongs to the cut. Later writes are
// not part of this cut.
func savARequiredCutProblem(calls []savACall, sessionID, lineText string) string {
	tIdx := -1
	for i, c := range calls {
		if c.SessionID != sessionID || !c.isTranscript() {
			continue
		}
		if strings.Contains(c.Text, lineText) {
			tIdx = i
			break
		}
	}
	if tIdx < 0 {
		return "the confirmation of the transcript holding " + lineText + " was not recorded at the boundary"
	}
	t := calls[tIdx]
	if !t.Completed {
		return "the confirmation of the transcript holding " + lineText + " was not completed at the boundary"
	}
	if !savAModelLine(t.Text, lineText) {
		return ""
	}
	rSeq, wSeq := 0, 0
	for _, c := range calls[tIdx+1:] {
		if c.SessionID != sessionID || c.isTranscript() {
			break
		}
		// Derived page publication runs after the canonical cut and is not
		// part of the required cut checked at this boundary.
		if c.InHistory {
			continue
		}
		if !c.Completed {
			return "the " + c.Base + " confirmation of the cut holding " + lineText + " was not completed at the boundary"
		}
		if rSeq == 0 && !c.IsDir && c.Base == "ordinal_rows.log" {
			rSeq = c.Seq
		}
		if rSeq != 0 && wSeq == 0 && !c.IsDir &&
			(strings.HasPrefix(c.Base, ".tmp-") || c.Base == "backend_meta.json") {
			wSeq = c.Seq
		}
	}
	switch {
	case rSeq == 0:
		return "the order row confirmation was not completed after the transcript at the boundary"
	case wSeq == 0:
		return "the window confirmation was not completed after the order row at the boundary"
	}
	return ""
}

// savAModelLine reports whether the line in text holding lineText is a model
// record (it carries a model payload or model reference).
func savAModelLine(text, lineText string) bool {
	for _, line := range strings.Split(text, "\n") {
		if !strings.Contains(line, lineText) {
			continue
		}
		return strings.Contains(line, `"model_message"`) || strings.Contains(line, `"model_ref"`)
	}
	return false
}

// savAChatAnswerCount returns how many chat transcript lines (records with no
// model payload) in the latest transcript confirmation of the session hold
// text. A model window record of the same message is not a second chat entry.
func savAChatAnswerCount(calls []savACall, sessionID, text string) int {
	latest := ""
	latestSeq := 0
	for _, c := range calls {
		if c.SessionID == sessionID && c.isTranscript() && c.Seq > latestSeq {
			latestSeq = c.Seq
			latest = c.Text
		}
	}
	n := 0
	for _, line := range strings.Split(latest, "\n") {
		if line == "" || !strings.Contains(line, text) {
			continue
		}
		if strings.Contains(line, `"model_message"`) || strings.Contains(line, `"model_ref"`) {
			continue
		}
		n++
	}
	return n
}

func (l *savALedger) waitCompleted(t *testing.T, seq int, what string) {
	t.Helper()
	deadline := time.Now().Add(savAGuard)
	for {
		calls, wait := l.snapshot()
		for _, c := range calls {
			if c.Seq == seq && c.Completed {
				return
			}
		}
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
// full confirmation record sampled at the moment each end signal fired.
type savATurnEndTap struct {
	sessionID string

	mu       sync.Mutex
	statuses []TurnEndStatus
	errors   []string
	snaps    [][]savACall
	updated  chan struct{}
	ledger   *savALedger
}

func newSavATurnEndTap(sessionID string) *savATurnEndTap {
	return &savATurnEndTap{sessionID: sessionID, updated: make(chan struct{})}
}

func (r *savATurnEndTap) setLedger(l *savALedger) {
	r.mu.Lock()
	r.ledger = l
	r.mu.Unlock()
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
		ledger := r.ledger
		r.mu.Unlock()
		var snap []savACall
		if ledger != nil {
			snap = ledger.callsNow()
		}
		r.mu.Lock()
		r.statuses = append(r.statuses, payload.Status)
		r.snaps = append(r.snaps, snap)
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

// statusesOnly returns the recorded end-of-turn statuses at this instant.
func (r *savATurnEndTap) statusesOnly() []TurnEndStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]TurnEndStatus(nil), r.statuses...)
}

// guidanceErrors returns only the recorded error messages that read as the
// spec's save error (repair and restart guidance), so an ordinary stopped-turn
// notice is not mistaken for a save error.
func (r *savATurnEndTap) guidanceErrors() []string {
	r.mu.Lock()
	errs := append([]string(nil), r.errors...)
	r.mu.Unlock()
	var out []string
	for _, m := range errs {
		if savATextGuidanceProblem(m) == "" {
			out = append(out, m)
		}
	}
	return out
}

// snapshot returns the recorded statuses, errors, emission-time confirmation
// records and the notification channel in one locked step so an event that
// arrives right after the check cannot be lost.
func (r *savATurnEndTap) snapshot() ([]TurnEndStatus, []string, [][]savACall, <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	snaps := make([][]savACall, len(r.snaps))
	for i, s := range r.snaps {
		snaps[i] = append([]savACall(nil), s...)
	}
	return append([]TurnEndStatus(nil), r.statuses...), append([]string(nil), r.errors...), snaps, r.updated
}

// savAWaitForGuidanceError waits until a save error telling the person to
// repair the storage and restart Omnipus appears for the session and returns
// it; forbidden substrings (paths, raw causes) must not appear in it.
func savAWaitForGuidanceError(t *testing.T, tap *savATurnEndTap, within time.Duration, what string, forbidden ...string) string {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		_, errs, _, wait := tap.snapshot()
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

// savAWaitTurnEndN waits until the session has emitted its Nth root
// end-of-turn signal and returns its status and the confirmation record
// sampled at that signal's emission.
func savAWaitTurnEndN(t *testing.T, tap *savATurnEndTap, index int, within time.Duration, what string) (TurnEndStatus, []savACall) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		statuses, _, snaps, wait := tap.snapshot()
		if len(statuses) > index {
			return statuses[index], snaps[index]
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

// savAWaitTurnEnd waits until the session has emitted its root end-of-turn
// signal and returns its status and the confirmation record sampled at that
// signal's emission.
func savAWaitTurnEnd(t *testing.T, tap *savATurnEndTap, within time.Duration, what string) (TurnEndStatus, []savACall) {
	t.Helper()
	return savAWaitTurnEndN(t, tap, 0, within, what)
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
	tap.setLedger(ledger)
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
		statuses, _, _, wait := tap.snapshot()
		if len(statuses) > 0 {
			t.Fatalf("the end-of-turn signal was emitted (status %q) before the error note was confirmed on disk", statuses[0])
		}
		select {
		case <-wait:
		case <-observed.C:
			break waitHeld
		}
	}
	statuses := tap.statusesOnly()
	require.Empty(t, statuses, "no end-of-turn signal may be emitted while the error note's confirmation is held")

	releaseGate()
	status, endSnap := savAWaitTurnEnd(t, tap, 8*time.Second,
		"after the error note was confirmed the end-of-turn signal was never emitted")
	assert.Equal(t, TurnEndStatusError, status, "a turn that ended on a provider error must report status error")
	ledger.waitCompleted(t, noteCall.Seq, "after releasing the error note's confirmation")
	assert.Empty(t, savARequiredCutProblem(endSnap, sessionID, `"status":"error"`),
		"at the moment the end-of-turn signal went out, the confirmations of the required cut (transcript, order row and window) must be complete")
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

	beforeEntries, berr := store.ReadTranscript(sessionID)
	require.NoError(t, berr)
	// The spec leaves open whether any readable bytes precede the refused
	// later write; whatever was confirmed before the refusal must still be
	// there after it.
	textPath := filepath.Join(store.BaseDir(), sessionID, "transcript.jsonl")
	preData, rerr := os.ReadFile(textPath)
	if rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
		require.NoError(t, rerr, "reading the chat file before the refusal")
	}
	preText := string(preData)

	refusal := errors.New("simulated disk refusal")
	ledger := newSavALedger()
	ledger.install(store)
	tap.setLedger(ledger)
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
	// A later strict write was attempted and refused. Whether the refused
	// line itself remains readable is left open by the spec; what is required
	// is checked below: no success, no retry, the guidance error, and every
	// entry confirmed before the refusal still there.
	assert.Equal(t, sessionID, postCall.SessionID,
		"the refused post-end confirmation belongs to this chat")

	msg := savAWaitForGuidanceError(t, tap, 5*time.Second,
		"after the later save was refused, the existing save error telling the person to repair the storage and restart Omnipus did not appear",
		store.BaseDir(), sessionID, "simulated")
	assert.NotContains(t, strings.ToLower(msg), "simulated", "the raw failure cause must not reach the person")
	require.Error(t, store.WaitSaved(context.Background(), sessionID),
		"after the later save was refused the chat stays latched")

	// Demand of the spec: no false success, no later confirmation of any of
	// the chat's files after the refusal, and everything confirmed before the
	// refusal is still there. A readable refused line is not itself a failure.
	refusedSeq := ledger.refusedSeq(sessionID)
	require.NotZero(t, refusedSeq, "the injected refusal must be recorded on a confirmation of the chat")
	assert.Empty(t, savANoCallAfterProblem(ledger.callsNow(), sessionID, refusedSeq),
		"from the injected refusal on, no further confirmation of any of the chat's files may run")
	assert.Empty(t, ledger.callsAfter(sessionID, refusedSeq),
		"from the injected refusal on, no further confirmation of any of the chat's files may run")

	afterEntries, aerr := store.ReadTranscript(sessionID)
	require.NoError(t, aerr, "the chat's confirmed entries must still be readable after a refused later save")
	require.GreaterOrEqual(t, len(afterEntries), len(beforeEntries),
		"every entry confirmed before the refusal must still be there")
	for i, want := range beforeEntries {
		got := afterEntries[i]
		assert.Equal(t, want.ID, got.ID, "entry %d confirmed before the refusal must still be there at its position", i)
		assert.Equal(t, want.Role, got.Role, "entry %d confirmed before the refusal must keep its role", i)
		assert.Equal(t, want.Content, got.Content, "entry %d confirmed before the refusal must keep its content", i)
		assert.Equal(t, want.Status, got.Status, "entry %d confirmed before the refusal must keep its status", i)
	}
	raw, rerr := os.ReadFile(textPath)
	require.NoError(t, rerr)
	assert.Contains(t, string(raw), preText, "the bytes confirmed before the refusal must still be in the chat file")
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

	gate := make(chan struct{})
	var gateOnce sync.Once
	releaseGate := func() { gateOnce.Do(func() { close(gate) }) }
	t.Cleanup(releaseGate)
	heldReached := make(chan struct{})
	var heldOnce sync.Once
	ledger := newSavALedger()
	ledger.install(store)
	tap.setLedger(ledger)
	ledger.handle = func(call savACall, f *os.File, nth int) error {
		if call.SessionID == other.ID {
			heldOnce.Do(func() { close(heldReached) })
			<-gate
		}
		return nil
	}

	// Start the turn first: its own required cut (the input write) must be
	// confirmed before the other chat's confirmation starts hanging.
	savAPublishUserMessage(t, busRef, sessionID, "work until stopped")
	savAWaitChan(t, provider.entered, 10*time.Second, "timeout waiting for the turn to reach the model call")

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

	// The stopped turn's own required cut (its confirmed input) is already
	// confirmed, so its end signal must not wait for the other chat's held
	// save. It must go out while the other chat's save is still held, with no
	// save error for the other chat's slowness.
	status, endSnap := savAWaitTurnEnd(t, tap, savAGuard,
		"the stopped turn's end-of-turn signal waited for another chat's held save")
	assert.Equal(t, TurnEndStatusAborted, status, "a stopped turn must report the aborted status")
	assert.Empty(t, savARequiredCutProblem(endSnap, sessionID, "work until stopped"),
		"at the moment the stopped turn's end signal went out, the confirmations of its required cut (transcript, order row and window) must be complete")
	assert.Empty(t, tap.guidanceErrors(), "a save error must not appear merely because another chat's drive is slow")

	releaseGate()
	require.NoError(t, savARun(t, func() error {
		return store.WaitSaved(context.Background(), other.ID)
	}, 8*time.Second, "the other chat's held save must be confirmed after release"))
	require.NoError(t, savARun(t, func() error {
		return store.WaitSaved(context.Background(), sessionID)
	}, 8*time.Second, "the stopped turn's save must be confirmed after release"))
	statuses := tap.statusesOnly()
	assert.Len(t, statuses, 1, "exactly one end-of-turn signal may be emitted for the stopped turn")
	assert.Empty(t, tap.guidanceErrors(), "a save error must not appear merely because another chat's drive is slow")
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
	assert.NoError(t, first.res.RootErr, "a Stop on an idle chat must be accepted without a root failure")
	second := stopIdle("a second Stop on an idle chat")
	require.NoError(t, second.err, "a second Stop on an idle chat must be accepted")
	assert.NoError(t, second.res.RootErr, "a second Stop on an idle chat must be accepted without a root failure")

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
	statuses, errs, _, _ := tap.snapshot()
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
	tap.setLedger(ledger)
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
		statuses, errs, _, wait := tap.snapshot()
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
	status, endSnap := savAWaitTurnEnd(t, tap, 8*time.Second, "the stopped tool turn never emitted its end-of-turn signal")
	assert.Equal(t, TurnEndStatusAborted, status, "a stopped tool turn must report the aborted status")
	assert.Empty(t, savARequiredCutProblem(endSnap, sessionID, tool.name),
		"at the moment the stopped tool turn's end signal went out, the confirmations of its required cut (transcript, order row and window) must be complete")
}

// TestAgentChecksNoticePlantedFaults feeds the agent-side helper checks
// planted copies so each is shown to notice the wrong state it catches.
// savAScriptedAnswerProvider answers every model call with one fixed text and
// records the messages each call received.
type savAScriptedAnswerProvider struct {
	answer string

	mu    sync.Mutex
	turns [][]providers.Message
}

func (p *savAScriptedAnswerProvider) Chat(
	_ context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	p.mu.Lock()
	p.turns = append(p.turns, append([]providers.Message(nil), msgs...))
	p.mu.Unlock()
	return &providers.LLMResponse{Content: p.answer}, nil
}

func (p *savAScriptedAnswerProvider) GetDefaultModel() string { return "saving-scripted-answer-mock" }

func (p *savAScriptedAnswerProvider) turnMessages(turn int) []providers.Message {
	p.mu.Lock()
	defer p.mu.Unlock()
	if turn < 1 || turn > len(p.turns) {
		return nil
	}
	return append([]providers.Message(nil), p.turns[turn-1]...)
}

// ---------------------------------------------------------------------------
// Kept window at a real turn end (FR-004)
// ---------------------------------------------------------------------------

func TestKeptWindowIsDroppedAtRealTurnEndSoNextTurnSeesChatChange(t *testing.T) {
	const (
		firstAnswer   = "scripted answer"
		changedAnswer = "changed answer!"
	)
	require.Equal(t, len(firstAnswer), len(changedAnswer),
		"the edit must keep the archive line length so row offsets stay valid")
	provider := &savAScriptedAnswerProvider{answer: firstAnswer}
	al, _, sessionID := savANewAgentHarness(t, provider)
	store := al.GetSessionStore()
	require.NotNil(t, store)

	first, err := al.ProcessScheduled(context.Background(), "mia", sessionID, "first turn question", "scheduled", sessionID)
	require.NoError(t, err, "the first scripted turn must complete")
	require.Equal(t, firstAnswer, first)
	require.NotEmpty(t, provider.turnMessages(1), "instrument check: the first turn's model call must have been recorded")

	// Change the saved chat on disk after the turn really ended: a new turn
	// must read the chat as it is now, not a cached window from the first
	// turn. The edit keeps every line's byte length so offsets stay valid.
	dir := filepath.Join(store.BaseDir(), sessionID)
	changedFiles := 0
	walkErr := filepath.WalkDir(dir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if !bytes.Contains(data, []byte(firstAnswer)) {
			return nil
		}
		updated := bytes.ReplaceAll(data, []byte(firstAnswer), []byte(changedAnswer))
		if len(updated) != len(data) {
			return fmt.Errorf("edit changed the length of %s", path)
		}
		if writeErr := os.WriteFile(path, updated, 0o600); writeErr != nil {
			return writeErr
		}
		changedFiles++
		return nil
	})
	require.NoError(t, walkErr)
	require.Positive(t, changedFiles,
		"instrument check: the saved chat archive must contain the first answer so the on-disk edit reaches it")

	second, err := al.ProcessScheduled(context.Background(), "mia", sessionID, "second turn question", "scheduled", sessionID)
	require.NoError(t, err, "the second scripted turn must complete")
	require.Equal(t, firstAnswer, second)

	seenChange := false
	seenStale := false
	for _, m := range provider.turnMessages(2) {
		if strings.Contains(m.Content, changedAnswer) {
			seenChange = true
		}
		if strings.Contains(m.Content, firstAnswer) {
			seenStale = true
		}
	}
	require.True(t, seenChange,
		"the second turn's model call must see the chat as changed on disk after the first turn ended; a kept window from the first turn must be dropped at the turn's real end")
	assert.False(t, seenStale,
		"the second turn must not be served the stale kept line from the first turn")
}

// ---------------------------------------------------------------------------
// Terminal paths: background task agent, run without a chat window, external
// ---------------------------------------------------------------------------

func TestBackgroundTaskAgentEndWaitsForItsCutAndRefusalIsNotSuccess(t *testing.T) {
	const answer = "background task answer"
	type taskOutcome struct {
		reply string
		err   error
		snap  []savACall
	}
	run := func(t *testing.T, refuse bool) {
		provider := &savAScriptedAnswerProvider{answer: answer}
		al, _, _ := savANewAgentHarness(t, provider)
		store := al.GetSessionStore()
		require.NotNil(t, store)
		meta, err := store.NewScheduledSession("mia")
		require.NoError(t, err)
		sessionID := meta.ID

		tap := newSavATurnEndTap(sessionID)
		al.SetEventSyncTap(tap.tap)
		t.Cleanup(func() { al.SetEventSyncTap(nil) })

		gate := make(chan struct{})
		var gateOnce sync.Once
		release := func() { gateOnce.Do(func() { close(gate) }) }
		t.Cleanup(release)
		reached := make(chan struct{})
		var reachedOnce sync.Once
		refusal := errors.New("simulated disk refusal")
		ledger := newSavALedger()
		ledger.install(store)
		tap.setLedger(ledger)
		ledger.handle = func(call savACall, f *os.File, nth int) error {
			if call.SessionID == sessionID && call.isTranscript() && strings.Contains(call.Text, answer) {
				reachedOnce.Do(func() { close(reached) })
				if refuse {
					return refusal
				}
				<-gate
			}
			return nil
		}

		done := make(chan taskOutcome, 1)
		go func() {
			reply, runErr := al.processTaskDirect(context.Background(), "mia", "do the background task",
				"saving-bg-task-key", sessionID)
			done <- taskOutcome{reply: reply, err: runErr, snap: ledger.callsNow()}
		}()
		savAWaitChan(t, reached, 10*time.Second,
			"the answer's confirmation was never reached through the store's confirmation path (seam never reached)")
		if !refuse {
			select {
			case out := <-done:
				t.Fatalf("the background task agent returned (reply %q, err %v) before its answer was confirmed on disk", out.reply, out.err)
			case <-time.After(savAWindow):
			}
			release()
		}
		var out taskOutcome
		select {
		case out = <-done:
		case <-time.After(savAGuard):
			t.Fatalf("the background task agent did not return after its answer confirmation was decided")
		}
		status, endSnap := savAWaitTurnEnd(t, tap, savAGuard, "the background task agent never emitted its end-of-turn signal")
		if !refuse {
			require.NoError(t, out.err, "a confirmed background task run must return without error")
			assert.Equal(t, answer, out.reply, "the background task run returns the model's answer after the save wait")
			assert.Equal(t, TurnEndStatusCompleted, status, "a healthy background task run must report a completed status")
			assert.Empty(t, savARequiredCutProblem(out.snap, sessionID, answer),
				"when the background task run returned, the confirmations of its required cut (transcript, order row and window) must be complete")
			assert.Empty(t, savARequiredCutProblem(endSnap, sessionID, answer),
				"at the moment the background task agent's end signal went out, the confirmations of its required cut must be complete")
			statuses := tap.statusesOnly()
			assert.Len(t, statuses, 1, "exactly one end-of-turn signal may be emitted for the background task run")
			assert.Equal(t, 1, savAChatAnswerCount(out.snap, sessionID, answer),
				"the answer must be written and confirmed once (one wait for one cut)")
		} else {
			require.Error(t, out.err, "a refused background task run must not return as success")
			assert.Empty(t, out.reply, "a refused background task run must not hand back a successful reply")
			assert.Empty(t, savATextGuidanceProblem(out.err.Error(), store.BaseDir(), sessionID, "simulated"),
				"the refusal error must carry the repair/restart guidance without a path or raw cause: %q", out.err.Error())
			assert.Equal(t, TurnEndStatusError, status, "a refused background task run must report an error end status")
			require.Error(t, store.WaitSaved(context.Background(), sessionID), "the refused chat stays latched")
			refusedSeq := ledger.refusedSeq(sessionID)
			require.NotZero(t, refusedSeq, "the injected refusal must be recorded on a confirmation of the chat")
			assert.Empty(t, savANoCallAfterProblem(ledger.callsNow(), sessionID, refusedSeq),
				"from the injected refusal on, no further confirmation of any of the chat's files may run")
			assert.Empty(t, ledger.callsAfter(sessionID, refusedSeq),
				"from the injected refusal on, no further confirmation of any of the chat's files may run")
			statuses := tap.statusesOnly()
			assert.Len(t, statuses, 1, "exactly one end-of-turn signal may be emitted for the refused background task run")
		}
	}
	t.Run("success waits for its cut", func(t *testing.T) { run(t, false) })
	t.Run("refusal is not success", func(t *testing.T) { run(t, true) })
}

func TestRunWithoutChatWindowWaitsForItsCutAndRefusalIsNotSuccess(t *testing.T) {
	const answer = "headless answer text"
	type procOutcome struct {
		reply string
		err   error
		snap  []savACall
	}
	run := func(t *testing.T, refuse bool) {
		provider := &savAScriptedAnswerProvider{answer: answer}
		al, _, sessionID := savANewAgentHarness(t, provider)
		store := al.GetSessionStore()
		require.NotNil(t, store)

		tap := newSavATurnEndTap(sessionID)
		al.SetEventSyncTap(tap.tap)
		t.Cleanup(func() { al.SetEventSyncTap(nil) })

		gate := make(chan struct{})
		var gateOnce sync.Once
		release := func() { gateOnce.Do(func() { close(gate) }) }
		t.Cleanup(release)
		reached := make(chan struct{})
		var reachedOnce sync.Once
		refusal := errors.New("simulated disk refusal")
		ledger := newSavALedger()
		ledger.install(store)
		tap.setLedger(ledger)
		ledger.handle = func(call savACall, f *os.File, nth int) error {
			if call.SessionID == sessionID && call.isTranscript() && strings.Contains(call.Text, answer) {
				reachedOnce.Do(func() { close(reached) })
				if refuse {
					return refusal
				}
				<-gate
			}
			return nil
		}

		done := make(chan procOutcome, 1)
		go func() {
			reply, err := al.ProcessScheduled(context.Background(), "mia", sessionID, "the scheduled question", "scheduled", sessionID)
			done <- procOutcome{reply: reply, err: err, snap: ledger.callsNow()}
		}()
		savAWaitChan(t, reached, 10*time.Second,
			"the answer's confirmation was never reached through the store's confirmation path (seam never reached)")
		if !refuse {
			select {
			case out := <-done:
				t.Fatalf("ProcessScheduled returned (reply %q, err %v) before the answer was confirmed on disk", out.reply, out.err)
			case <-time.After(savAWindow):
			}
			release()
		}
		var out procOutcome
		select {
		case out = <-done:
		case <-time.After(savAGuard):
			t.Fatalf("ProcessScheduled did not return after the answer's confirmation was decided")
		}
		status, endSnap := savAWaitTurnEnd(t, tap, savAGuard, "the run without a chat window never emitted its end-of-turn signal")
		if !refuse {
			require.NoError(t, out.err, "a confirmed run without a chat window must return without error")
			assert.Equal(t, answer, out.reply, "the headless run returns the model's answer after the save wait")
			assert.Equal(t, TurnEndStatusCompleted, status, "a healthy run without a chat window must report a completed status")
			assert.Empty(t, savARequiredCutProblem(out.snap, sessionID, answer),
				"when the headless run returned, the confirmations of its required cut (transcript, order row and window) must be complete")
			assert.Empty(t, savARequiredCutProblem(endSnap, sessionID, answer),
				"at the moment the headless run's end signal went out, the confirmations of its required cut must be complete")
			statuses := tap.statusesOnly()
			assert.Len(t, statuses, 1, "exactly one end-of-turn signal may be emitted for the run without a chat window")
			assert.Equal(t, 1, savAChatAnswerCount(out.snap, sessionID, answer),
				"the answer must be written and confirmed once (one wait for one cut)")
		} else {
			require.Error(t, out.err, "a refused run without a chat window must not return as success")
			assert.Empty(t, out.reply, "a refused run without a chat window must not hand back a successful reply")
			assert.Empty(t, savATextGuidanceProblem(out.err.Error(), store.BaseDir(), sessionID, "simulated"),
				"the refusal error must carry the repair/restart guidance without a path or raw cause: %q", out.err.Error())
			assert.Equal(t, TurnEndStatusError, status, "a refused run without a chat window must report an error end status")
			require.Error(t, store.WaitSaved(context.Background(), sessionID), "the refused chat stays latched")
			refusedSeq := ledger.refusedSeq(sessionID)
			require.NotZero(t, refusedSeq, "the injected refusal must be recorded on a confirmation of the chat")
			assert.Empty(t, savANoCallAfterProblem(ledger.callsNow(), sessionID, refusedSeq),
				"from the injected refusal on, no further confirmation of any of the chat's files may run")
			assert.Empty(t, ledger.callsAfter(sessionID, refusedSeq),
				"from the injected refusal on, no further confirmation of any of the chat's files may run")
			statuses := tap.statusesOnly()
			assert.Len(t, statuses, 1, "exactly one end-of-turn signal may be emitted for the refused run without a chat window")
		}
	}
	t.Run("success waits for its cut", func(t *testing.T) { run(t, false) })
	t.Run("refusal is not success", func(t *testing.T) { run(t, true) })
}

// savAExternalAnswerDriver models an external worker: Run streams one output
// text and closes its stream.
type savAExternalAnswerDriver struct{ answer string }

func (d *savAExternalAnswerDriver) Run(_ context.Context, _ runner.RunOptions) (<-chan runner.RunEvent, error) {
	ch := make(chan runner.RunEvent, 2)
	ch <- runner.RunEvent{Kind: runner.EventKindOutput, Output: &runner.OutputEvent{Text: d.answer}}
	close(ch)
	return ch, nil
}

func (d *savAExternalAnswerDriver) Resume(context.Context, string, ...string) (<-chan runner.RunEvent, error) {
	return nil, errors.New("unexpected resume in the saving test")
}
func (d *savAExternalAnswerDriver) Decide(runner.PermissionDecision) {}
func (d *savAExternalAnswerDriver) Cancel()                          {}
func (d *savAExternalAnswerDriver) Input(string) error               { return nil }
func (d *savAExternalAnswerDriver) Test(context.Context) runner.ConnectionTestResult {
	return runner.ConnectionTestResult{OK: true}
}

func TestExternalWorkerReturnsAnswerOnlyAfterWaitAndRefusalIsNotSuccess(t *testing.T) {
	const answer = "external worker answer"
	type extOutcome struct {
		resp string
		err  error
		snap []savACall
	}
	run := func(t *testing.T, refuse bool) {
		al, agent, _ := u10bTaskFixture(t)
		store := al.GetSessionStore()
		require.NotNil(t, store)
		parent, perr := store.NewSession(session.SessionTypeChat, "webchat", u10bAgentID)
		require.NoError(t, perr)
		_, cerr := store.CreateSessionWithID(u10bTaskChat, parent.ID, session.SessionTypeChat, "webchat", u10bAgentID)
		require.NoError(t, cerr, "the task chat session must exist so its transcript can be written")
		driver := &savAExternalAnswerDriver{answer: answer}
		prev := newExternalDriver
		newExternalDriver = func(string, runner.ConsentHandler) (runner.ExternalAgentRunner, error) { return driver, nil }
		t.Cleanup(func() { newExternalDriver = prev })

		gate := make(chan struct{})
		var gateOnce sync.Once
		release := func() { gateOnce.Do(func() { close(gate) }) }
		t.Cleanup(release)
		reached := make(chan struct{})
		var reachedOnce sync.Once
		var lateMu sync.Mutex
		lateSeen := false
		firstDone := false
		refusal := errors.New("simulated disk refusal")
		ledger := newSavALedger()
		ledger.install(store)
		ledger.handle = func(call savACall, f *os.File, nth int) error {
			if call.SessionID != u10bTaskChat || !call.isTranscript() || !strings.Contains(call.Text, answer) {
				return nil
			}
			lateMu.Lock()
			already := firstDone
			firstDone = true
			if already {
				lateSeen = true
				lateMu.Unlock()
				return nil
			}
			lateMu.Unlock()
			reachedOnce.Do(func() { close(reached) })
			if refuse {
				return refusal
			}
			<-gate
			return nil
		}

		done := make(chan extOutcome, 1)
		go func() {
			resp, runErr := al.processTaskDirectExternalCLI(context.Background(), agent, u10bTaskInput, "task-key", u10bTaskChat, 0)
			done <- extOutcome{resp: resp, err: runErr, snap: ledger.callsNow()}
		}()
		savAWaitChan(t, reached, 10*time.Second,
			"the external answer's confirmation was never reached through the store's confirmation path (seam never reached)")
		if !refuse {
			select {
			case out := <-done:
				t.Fatalf("the external worker returned (resp %q, err %v) before its answer was confirmed on disk", out.resp, out.err)
			case <-time.After(savAWindow):
			}
			release()
		}
		var out extOutcome
		select {
		case out = <-done:
		case <-time.After(savAGuard):
			t.Fatalf("the external worker did not return after its answer confirmation was decided")
		}
		lateMu.Lock()
		late := lateSeen
		lateMu.Unlock()
		if !refuse {
			require.NoError(t, out.err, "a confirmed external worker must return without error")
			assert.Contains(t, out.resp, answer, "the external worker returns its answer after the save wait")
			assert.Empty(t, savARequiredCutProblem(out.snap, u10bTaskChat, answer),
				"when the external worker returned, the confirmations of its required cut (transcript, order row and window) must be complete")
			assert.False(t, late,
				"the external answer must be confirmed once: a second transcript confirmation after the first cut would be a second wait")
			assert.Equal(t, 1, savAChatAnswerCount(out.snap, u10bTaskChat, answer),
				"the external answer must be written and confirmed once (one wait for one cut)")
		} else {
			require.Error(t, out.err, "a refused external worker must not return as success")
			assert.Empty(t, out.resp, "a refused external worker must not hand back a successful reply")
			assert.Empty(t, savATextGuidanceProblem(out.err.Error(), store.BaseDir(), u10bTaskChat, "simulated"),
				"the refusal error must carry the repair/restart guidance without a path or raw cause: %q", out.err.Error())
			require.Error(t, store.WaitSaved(context.Background(), u10bTaskChat), "the refused chat stays latched")
			refusedSeq := ledger.refusedSeq(u10bTaskChat)
			require.NotZero(t, refusedSeq, "the injected refusal must be recorded on a confirmation of the chat")
			assert.Empty(t, savANoCallAfterProblem(ledger.callsNow(), u10bTaskChat, refusedSeq),
				"from the injected refusal on, no further confirmation of any of the chat's files may run")
		}
	}
	t.Run("success waits for its cut", func(t *testing.T) { run(t, false) })
	t.Run("refusal is not success", func(t *testing.T) { run(t, true) })
}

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

	// A required-cut check at an end signal's emission boundary.
	modelLine := `{"id":"m1","content":"line one","model_message":{"role":"assistant"}}`
	cut := []savACall{
		{Seq: 1, SessionID: "s1", Base: "transcript.jsonl", Text: modelLine, Completed: true},
		{Seq: 2, SessionID: "s1", Base: "ordinal_rows.log", Completed: true},
		{Seq: 3, SessionID: "s1", Base: ".tmp-window", Completed: true},
	}
	assert.Empty(t, savARequiredCutProblem(cut, "s1", "line one"),
		"instrument: a complete model cut at the emission boundary passes")
	withPendingPage := append(append([]savACall{}, cut...),
		savACall{Seq: 4, SessionID: "s1", Base: "page-node", InHistory: true})
	assert.Empty(t, savARequiredCutProblem(withPendingPage, "s1", "line one"),
		"instrument: a derived page confirmation after the canonical cut is not part of the required cut")
	assert.NotEmpty(t, savARequiredCutProblem(cut[:2], "s1", "line one"),
		"the check must notice a missing window confirmation at the boundary")
	assert.NotEmpty(t, savARequiredCutProblem([]savACall{cut[0], cut[2]}, "s1", "line one"),
		"the check must notice a missing order row confirmation at the boundary")
	pending := []savACall{{Seq: 1, SessionID: "s1", Base: "transcript.jsonl", Text: modelLine}, cut[1], cut[2]}
	assert.NotEmpty(t, savARequiredCutProblem(pending, "s1", "line one"),
		"the check must notice an uncompleted transcript confirmation at the boundary")
	chatOnly := []savACall{{Seq: 1, SessionID: "s1", Base: "transcript.jsonl",
		Text: `{"id":"c1","content":"line one"}`, Completed: true}}
	assert.Empty(t, savARequiredCutProblem(chatOnly, "s1", "line one"),
		"instrument: a chat-only transcript record's cut is its archive bytes, with no order row or window image")

	// A no-calls-after-refusal check.
	ref := []savACall{{Seq: 1, SessionID: "s1", Base: "transcript.jsonl", Refused: true}}
	assert.Empty(t, savANoCallAfterProblem(ref, "s1", 1), "instrument: no calls after refusal passes")
	assert.NotEmpty(t, savANoCallAfterProblem([]savACall{ref[0], {Seq: 2, SessionID: "s1", Base: ".tmp-cleanup"}}, "s1", 1),
		"the check must notice a later confirmation after the refusal, whatever the file")
	assert.Empty(t, savANoCallAfterProblem([]savACall{ref[0], {Seq: 2, SessionID: "other", Base: "transcript.jsonl"}}, "s1", 1),
		"instrument: another chat's confirmation after this chat's refusal is not this chat's")

	// The tap samples the ledger synchronously at the emission instant: a
	// confirmation added after the signal is not part of that emission's
	// snapshot.
	ledger := newSavALedger()
	ledger.calls = []savACall{
		{Seq: 1, SessionID: "s1", Base: "transcript.jsonl", Text: modelLine, Completed: true},
		{Seq: 2, SessionID: "s1", Base: "ordinal_rows.log", Completed: true},
		{Seq: 3, SessionID: "s1", Base: ".tmp-window", Completed: true},
	}
	tap := newSavATurnEndTap("s1")
	tap.setLedger(ledger)
	tap.tap(Event{Kind: EventKindTurnEnd, Payload: TurnEndPayload{SessionID: "s1", IsRoot: true, Status: TurnEndStatusCompleted}})
	ledger.mu.Lock()
	ledger.calls = append(ledger.calls, savACall{Seq: 4, SessionID: "s1", Base: "backend_meta.json", Completed: true})
	ledger.mu.Unlock()
	statuses, _, snaps, _ := tap.snapshot()
	require.Len(t, statuses, 1)
	require.Len(t, snaps, 1)
	assert.Empty(t, savARequiredCutProblem(snaps[0], "s1", "line one"),
		"the emission snapshot must hold the confirmations complete at the emission instant")
	assert.Len(t, snaps[0], 3,
		"the emission snapshot must be taken at the emission instant, not read later")
}
