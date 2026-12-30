package agent

// Tests for #2486 "tool calls sent together run together".
//
// B1 and B2 prove that tool calls sent in one model answer overlap, settle and
// report in reply order (spec R1/S1.1, BDD rows B1 and B2). Expected values
// come from docs/internal/specs/2486-tool-calls-together.md, never from the
// code's current output. The gates live inside real tool bodies; only what
// leaves the machine (the model provider and the local HTTP server) is
// replaced.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const (
	// togetherOverlapWait bounds how long a test holds tool bodies waiting for
	// a sibling body to enter the same window. Machine load can delay a
	// correct sibling; the wait is at least five seconds so the overlap
	// assertion does not lose a race with a slow runner.
	togetherOverlapWait = 5 * time.Second
	// togetherSettleWait bounds waits that follow a deliberate release. A
	// healthy turn settles promptly; a hung one fails cleanly after this.
	togetherSettleWait = 15 * time.Second
	// togetherAbsenceWindow is how long a serial guard watches for a body that
	// must never enter while an earlier ordered body is still held. This is a
	// machine-dependent wait, so it is at least five seconds.
	togetherAbsenceWindow = 5 * time.Second
)

// ---------------------------------------------------------------------------
// Transcript reader
// ---------------------------------------------------------------------------

// readTogetherToolCalls returns every saved tool-call record of the session in
// transcript order.
func readTogetherToolCalls(store *session.UnifiedStore, sid string) ([]session.ToolCall, error) {
	entries, err := store.ReadTranscript(sid)
	if err != nil {
		return nil, err
	}
	var out []session.ToolCall
	for _, e := range entries {
		if e.Type != session.EntryTypeToolCall {
			continue
		}
		out = append(out, e.ToolCalls...)
	}
	return out, nil
}

func togetherCallStatus(calls []session.ToolCall, id string) (string, bool) {
	for _, c := range calls {
		if string(c.ID) == id {
			return c.Status, true
		}
	}
	return "", false
}

func togetherCallIDs(calls []session.ToolCall) []string {
	ids := make([]string, 0, len(calls))
	for _, c := range calls {
		ids = append(ids, string(c.ID))
	}
	return ids
}

func togetherStatuses(calls []session.ToolCall) []string {
	out := make([]string, 0, len(calls))
	for _, c := range calls {
		out = append(out, c.Status)
	}
	return out
}

// ---------------------------------------------------------------------------
// Action gate inside real tool bodies
// ---------------------------------------------------------------------------

// togetherGate holds real tool bodies on per-path channels. arrive runs when a
// body has entered; hold blocks until the test releases that path (or the
// request context ends); leave runs after the body returned. maxActive is the
// measured overlap: 2 means two bodies were open at the same time.
type togetherGate struct {
	mu        sync.Mutex
	release   map[string]chan struct{}
	released  map[string]bool
	active    int
	maxActive int
	live      map[string]int
	entered   []string
	finished  []string
	enteredC  chan string
	finishedC chan string
}

func newTogetherGate(paths ...string) *togetherGate {
	g := &togetherGate{
		release:   make(map[string]chan struct{}, len(paths)),
		released:  make(map[string]bool, len(paths)),
		live:      make(map[string]int, len(paths)),
		enteredC:  make(chan string, 16),
		finishedC: make(chan string, 16),
	}
	for _, p := range paths {
		g.release[p] = make(chan struct{})
	}
	return g
}

func (g *togetherGate) arrive(path string) {
	g.mu.Lock()
	g.active++
	if g.active > g.maxActive {
		g.maxActive = g.active
	}
	g.live[path]++
	g.entered = append(g.entered, path)
	g.mu.Unlock()
	select {
	case g.enteredC <- path:
	default:
	}
}

func (g *togetherGate) holdContext(ctx context.Context, path string) {
	g.mu.Lock()
	ch := g.release[path]
	g.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case <-ch:
	case <-ctx.Done():
	}
}

func (g *togetherGate) leave(path string) {
	g.mu.Lock()
	if g.active > 0 {
		g.active--
	}
	if g.live[path] > 0 {
		g.live[path]--
	}
	g.finished = append(g.finished, path)
	g.mu.Unlock()
	select {
	case g.finishedC <- path:
	default:
	}
}

func (g *togetherGate) releaseOne(path string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.released[path] {
		return
	}
	g.released[path] = true
	if ch := g.release[path]; ch != nil {
		close(ch)
	}
}

func (g *togetherGate) releaseAll() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for p, ch := range g.release {
		if g.released[p] {
			continue
		}
		g.released[p] = true
		close(ch)
	}
}

func (g *togetherGate) snapshot() (entered, finished []string, active, maxActive int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.entered...), append([]string(nil), g.finished...), g.active, g.maxActive
}

func (g *togetherGate) enteredPaths() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.entered...)
}

func (g *togetherGate) finishedPaths() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.finished...)
}

func (g *togetherGate) countEntered(path string) int {
	n := 0
	for _, p := range g.enteredPaths() {
		if p == path {
			n++
		}
	}
	return n
}

func (g *togetherGate) firstFinished() string {
	finished := g.finishedPaths()
	if len(finished) == 0 {
		return ""
	}
	return finished[0]
}

// waitTogetherPaths waits until every wanted path is inside its body in one
// atomic snapshot. Earlier arrival that already left does not count: a body
// that entered and exited before its sibling is not an overlap.
func waitTogetherPaths(g *togetherGate, wanted []string, timeout time.Duration) ([]string, bool) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	allLive := func() ([]string, bool) {
		g.mu.Lock()
		defer g.mu.Unlock()
		entered := append([]string(nil), g.entered...)
		for _, w := range wanted {
			if g.live[w] == 0 {
				return entered, false
			}
		}
		return entered, true
	}
	for {
		if entered, ok := allLive(); ok {
			return entered, true
		}
		select {
		case <-g.enteredC:
		case <-g.finishedC:
		case <-deadline.C:
			entered, ok := allLive()
			return entered, ok
		}
	}
}

func waitTogetherFinishedPath(g *togetherGate, path string, timeout time.Duration) ([]string, bool) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		_, finished, _, _ := g.snapshot()
		for _, f := range finished {
			if f == path {
				return finished, true
			}
		}
		select {
		case <-g.finishedC:
		case <-deadline.C:
			_, finished, _, _ = g.snapshot()
			for _, f := range finished {
				if f == path {
					return finished, true
				}
			}
			return finished, false
		}
	}
}

// ---------------------------------------------------------------------------
// Event log (synchronous tap, see AgentLoop.SetEventSyncTap)
// ---------------------------------------------------------------------------

type togetherEvent struct {
	kind    EventKind
	id      string
	tool    string
	result  string
	isError bool
}

type togetherEventLog struct {
	mu     sync.Mutex
	events []togetherEvent
	notify chan struct{}
}

func newTogetherEventLog(t *testing.T, al *AgentLoop, onEnd func(ToolExecEndPayload)) *togetherEventLog {
	t.Helper()
	l := &togetherEventLog{notify: make(chan struct{}, 1)}
	al.SetEventSyncTap(func(evt Event) {
		switch p := evt.Payload.(type) {
		case ToolExecStartPayload:
			l.append(togetherEvent{kind: evt.Kind, id: string(p.ToolCallID), tool: p.Tool})
		case ToolExecEndPayload:
			l.append(togetherEvent{kind: evt.Kind, id: string(p.ToolCallID), tool: p.Tool, result: p.Result, isError: p.IsError})
			if onEnd != nil {
				onEnd(p)
			}
		}
	})
	t.Cleanup(func() { al.SetEventSyncTap(nil) })
	return l
}

func (l *togetherEventLog) append(e togetherEvent) {
	l.mu.Lock()
	l.events = append(l.events, e)
	l.mu.Unlock()
	select {
	case l.notify <- struct{}{}:
	default:
	}
}

func (l *togetherEventLog) snapshot() []togetherEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]togetherEvent(nil), l.events...)
}

func togetherEventIDs(events []togetherEvent, kind EventKind, wanted map[string]bool) []string {
	var ids []string
	for _, e := range events {
		if e.kind == kind && wanted[e.id] {
			ids = append(ids, e.id)
		}
	}
	return ids
}

func togetherEventIndex(events []togetherEvent, kind EventKind, id string) int {
	for i, e := range events {
		if e.kind == kind && e.id == id {
			return i
		}
	}
	return -1
}

func togetherEndEvent(events []togetherEvent, id string) (togetherEvent, bool) {
	for _, e := range events {
		if e.kind == EventKindToolExecEnd && e.id == id {
			return e, true
		}
	}
	return togetherEvent{}, false
}

func waitTogetherEndEvent(l *togetherEventLog, id string, timeout time.Duration) (togetherEvent, bool) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		if e, ok := togetherEndEvent(l.snapshot(), id); ok {
			return e, true
		}
		select {
		case <-l.notify:
		case <-deadline.C:
			return togetherEndEvent(l.snapshot(), id)
		}
	}
}

func togetherEventsString(events []togetherEvent) string {
	parts := make([]string, 0, len(events))
	for _, e := range events {
		kind := "start"
		if e.kind == EventKindToolExecEnd {
			kind = "end"
		}
		parts = append(parts, kind+":"+e.id)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// assertTogetherSerialEvents fails unless each ordered call starts only after
// the previous one ended: start(1) < end(1) < start(2) < end(2) ...
func assertTogetherSerialEvents(t *testing.T, events []togetherEvent, callIDs []string) {
	t.Helper()
	for _, id := range callIDs {
		starts, ends := 0, 0
		firstStart, firstEnd := -1, -1
		for i, e := range events {
			if e.id != id {
				continue
			}
			switch e.kind {
			case EventKindToolExecStart:
				starts++
				if firstStart < 0 {
					firstStart = i
				}
			case EventKindToolExecEnd:
				ends++
				if firstEnd < 0 {
					firstEnd = i
				}
			}
		}
		if starts != 1 || ends != 1 {
			t.Fatalf("ordered call %s must produce exactly one start and one end event, got %d starts and %d ends in %s",
				id, starts, ends, togetherEventsString(events))
		}
		if firstStart >= firstEnd {
			t.Fatalf("ordered call %s must start before its own end, start=%d end=%d in %s",
				id, firstStart, firstEnd, togetherEventsString(events))
		}
	}
	for i, id := range callIDs {
		s := togetherEventIndex(events, EventKindToolExecStart, id)
		e := togetherEventIndex(events, EventKindToolExecEnd, id)
		if s < 0 || e < 0 {
			t.Fatalf("ordered call %s must produce one start and one end event, got %s", id, togetherEventsString(events))
		}
		if i > 0 {
			prevEnd := togetherEventIndex(events, EventKindToolExecEnd, callIDs[i-1])
			if s < prevEnd {
				t.Fatalf("ordered call %s started (event %d) before earlier ordered call %s ended (event %d); spec B2 requires ordered calls to run alone, got %s",
					id, s, callIDs[i-1], prevEnd, togetherEventsString(events))
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Scripted provider wrapper (captures the request sent after the tool batch)
// ---------------------------------------------------------------------------

type togetherCapture struct {
	mu             sync.Mutex
	store          *session.UnifiedStore
	sid            string
	chatCalls      int
	secondCalls    []session.ToolCall
	secondErr      error
	secondMessages []providers.Message
}

func (c *togetherCapture) attach(store *session.UnifiedStore, sid string) {
	c.mu.Lock()
	c.store = store
	c.sid = sid
	c.mu.Unlock()
}

func (c *togetherCapture) snapshot() (int, []session.ToolCall, []providers.Message, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.chatCalls, append([]session.ToolCall(nil), c.secondCalls...), append([]providers.Message(nil), c.secondMessages...), c.secondErr
}

type togetherProvider struct {
	*testutil.ScenarioProvider
	capture *togetherCapture
}

func (p *togetherProvider) Chat(ctx context.Context, messages []providers.Message, toolDefs []providers.ToolDefinition, model string, options map[string]any) (*providers.LLMResponse, error) {
	p.capture.mu.Lock()
	p.capture.chatCalls++
	n := p.capture.chatCalls
	store, sid := p.capture.store, p.capture.sid
	p.capture.mu.Unlock()
	if n == 2 && store != nil && sid != "" {
		calls, err := readTogetherToolCalls(store, sid)
		p.capture.mu.Lock()
		p.capture.secondCalls = calls
		p.capture.secondErr = err
		p.capture.secondMessages = append([]providers.Message(nil), messages...)
		p.capture.mu.Unlock()
	}
	return p.ScenarioProvider.Chat(ctx, messages, toolDefs, model, options)
}

// ---------------------------------------------------------------------------
// Real turn with transcript saving
// ---------------------------------------------------------------------------

type togetherTurn struct {
	al    *AgentLoop
	inst  *AgentInstance
	store *session.UnifiedStore
	sid   string
	done  chan struct{}
	resp  string
	err   error
}

type togetherTurnRef struct {
	mu   sync.Mutex
	turn *togetherTurn
}

func (r *togetherTurnRef) set(t *togetherTurn) {
	r.mu.Lock()
	r.turn = t
	r.mu.Unlock()
}

func (r *togetherTurnRef) get() *togetherTurn {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.turn
}

// startTogetherTranscriptTurn starts one real turn on a fresh chat session,
// wired to the loop's shared session store so start/settle receipts are saved.
func startTogetherTranscriptTurn(t *testing.T, al *AgentLoop, capture *togetherCapture, onReady func(*togetherTurn)) *togetherTurn {
	t.Helper()
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "SETUP: the test agent must be registered")
	store := al.GetSessionStore()
	require.NotNil(t, store, "SETUP: the loop must have its shared session store")
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err, "SETUP: create the transcript session")
	run := &togetherTurn{al: al, inst: inst, store: store, sid: meta.ID, done: make(chan struct{})}
	if capture != nil {
		capture.attach(store, meta.ID)
	}
	if onReady != nil {
		onReady(run)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	go func() {
		defer close(run.done)
		run.resp, run.err = al.runAgentLoop(ctx, inst, processOptions{
			SessionKey:          "together-" + meta.ID,
			Channel:             "webchat",
			ChatID:              meta.ID,
			UserMessage:         "run the scripted tool calls",
			DefaultResponse:     defaultResponse,
			TranscriptSessionID: meta.ID,
			TranscriptStore:     store,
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

func (r *togetherTurn) wait(timeout time.Duration) bool {
	select {
	case <-r.done:
		return true
	case <-time.After(timeout):
		return false
	}
}

func togetherTurnErr(r *togetherTurn, done bool) string {
	if !done || r.err == nil {
		return ""
	}
	return r.err.Error()
}

func runTogetherDirect(t *testing.T, al *AgentLoop, sessionKey string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := al.processDirectPrimaryForTest(ctx, "run the scripted tool calls", sessionKey)
	require.NoError(t, err, "the scripted turn must finish with its final answer")
	return resp
}

// togetherTurnWorkDir resolves the working directory a real turn roots at for
// agent "mia" in this test harness (the workspace work dir, not the config
// home), so a shell gate written by the test and read by the bash tool agree.
func togetherTurnWorkDir(t *testing.T) string {
	t.Helper()
	home := omnipusHome()
	wsID, found := workspace.FindForAgent(home, "mia")
	require.True(t, found, "SETUP: the test agent must be a member of a workspace")
	dir, err := workspace.EnsureWorkDir(home, wsID)
	require.NoError(t, err, "SETUP: resolve the turn workspace work dir")
	return dir
}

// togetherToolMessages returns the tool-role messages of a model request.
func togetherToolMessages(messages []providers.Message) []providers.Message {
	var out []providers.Message
	for _, m := range messages {
		if m.Role == "tool" {
			out = append(out, m)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Real fetch tool registration
// ---------------------------------------------------------------------------

func registerTogetherFetchTool(t *testing.T, al *AgentLoop) {
	t.Helper()
	fetchTool, err := tools.NewWebFetchToolWithConfig(50_000, "", "", 0, []string{"127.0.0.0/8"})
	require.NoError(t, err, "SETUP: build the real fetch tool with a loopback whitelist for this test's own server")
	al.RegisterTool(fetchTool)
	allowToolsForAllAgents(t, al, "fetch_url")
}

func togetherFetchCall(id, url string) providers.ToolCall {
	return autoToolCall(id, "fetch_url", fmt.Sprintf(`{"url":%q}`, url))
}

// ---------------------------------------------------------------------------
// Shell body gate (a real bash command that reports entry and waits for a file)
// ---------------------------------------------------------------------------

type togetherBashGate struct {
	entered string
	release string

	mu      sync.Mutex
	written bool
}

func newTogetherBashGate(t *testing.T, workspaceDir, unique string) *togetherBashGate {
	t.Helper()
	// The workspace is shared across runs of the same test, so every gate
	// instance gets fresh file names and never sees an earlier run's files.
	suffix := fmt.Sprintf("%s-%d-%d", unique, os.Getpid(), time.Now().UnixNano())
	return &togetherBashGate{
		entered: filepath.Join(workspaceDir, "t2486-bash-entered-"+suffix+".txt"),
		release: filepath.Join(workspaceDir, "t2486-bash-release-"+suffix+".txt"),
	}
}

func (g *togetherBashGate) command() string {
	enteredName := filepath.Base(g.entered)
	releaseName := filepath.Base(g.release)
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("New-Item -ItemType File -Path '%s' -Force | Out-Null; while (-not (Test-Path '%s')) { Start-Sleep -Milliseconds 20 }; Write-Output 't2486-bash-body-released'",
			enteredName, releaseName)
	}
	return fmt.Sprintf("touch %s; while [ ! -f %s ]; do sleep 0.02; done; echo t2486-bash-body-released", enteredName, releaseName)
}

func (g *togetherBashGate) releaseBody() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.written {
		return nil
	}
	if err := os.WriteFile(g.release, []byte("release\n"), 0o600); err != nil {
		return err
	}
	g.written = true
	return nil
}

func (g *togetherBashGate) waitEntered(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat(g.entered); err == nil {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// ---------------------------------------------------------------------------
// Custom probe tool for fallback guards
// ---------------------------------------------------------------------------

// togetherProbeTool is a registered tool with no known execution-order class.
// Its first body blocks until released and it records how many bodies were
// open at once, so a scheduler that treats an unlisted or replaced tool as
// together is caught by an overlap of 2.
type togetherProbeTool struct {
	tools.BaseTool
	name      string
	block     <-chan struct{}
	entered   chan int
	mu        sync.Mutex
	calls     int
	active    int
	maxActive int
	order     []string
}

func newTogetherProbeTool(name string, block <-chan struct{}) *togetherProbeTool {
	return &togetherProbeTool{name: name, block: block, entered: make(chan int, 4)}
}

func (p *togetherProbeTool) Name() string { return p.name }
func (p *togetherProbeTool) Description() string {
	return "probe tool for tool-call ordering tests (#2486)"
}
func (p *togetherProbeTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (p *togetherProbeTool) Scope() tools.ToolScope { return tools.ScopeGeneral }

func (p *togetherProbeTool) Execute(ctx context.Context, _ map[string]any) *tools.ToolResult {
	p.mu.Lock()
	p.calls++
	n := p.calls
	p.active++
	if p.active > p.maxActive {
		p.maxActive = p.active
	}
	p.order = append(p.order, fmt.Sprintf("enter-%d", n))
	p.mu.Unlock()
	select {
	case p.entered <- n:
	default:
	}
	if n == 1 && p.block != nil {
		select {
		case <-p.block:
		case <-ctx.Done():
		}
	}
	p.mu.Lock()
	p.active--
	p.order = append(p.order, fmt.Sprintf("exit-%d", n))
	p.mu.Unlock()
	return &tools.ToolResult{ForLLM: fmt.Sprintf("t2486-probe-result-%d", n)}
}

func (p *togetherProbeTool) snapshot() (calls, maxActive int, order []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls, p.maxActive, append([]string(nil), p.order...)
}

// runHeldFirstProbe runs two calls to probe in one answer, holding the first
// body until the test releases it or a sibling enters (a scheduler error). It
// returns the measured peak number of open bodies and the entry/exit order.
func runHeldFirstProbe(t *testing.T, al *AgentLoop, p *togetherProbeTool, callID1, callID2, sessionKey string) (int, []string, bool) {
	t.Helper()
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	p.block = releaseCh
	t.Cleanup(release)

	done := make(chan struct{})
	var err error
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, err = al.processDirectPrimaryForTest(ctx, "run the scripted probe calls", sessionKey)
	}()

	select {
	case <-p.entered:
	case <-time.After(togetherSettleWait):
		release()
		<-done
		t.Fatalf("the first probe body never entered within %s", togetherSettleWait)
	}
	// Watch whether the second body enters while the first is still held.
	overlapped := false
	select {
	case <-p.entered:
		overlapped = true
	case <-time.After(togetherAbsenceWindow):
	}
	release()
	select {
	case <-done:
	case <-time.After(togetherSettleWait):
		t.Fatalf("the scripted probe turn did not finish within %s after release", togetherSettleWait)
	}
	require.NoError(t, err, "the scripted probe turn must finish with its final answer")
	calls, maxActive, order := p.snapshot()
	if calls != 2 {
		t.Fatalf("expected the two probe calls to both run, got calls=%d order=%v", calls, order)
	}
	if overlapped {
		// A sibling entered while the first body was still held: report the
		// observed overlap even if the active counter raced with release.
		return 2, order, true
	}
	return maxActive, order, overlapped
}

// ===========================================================================
// B1 — overlap and ordered receipts (RED)
// ===========================================================================

func TestToolCallsTogether_OverlapAndOrderedReceipts(t *testing.T) {
	const (
		callOne     = "t2486-b1-call-one"
		callTwo     = "t2486-b1-call-two"
		callThree   = "t2486-b1-call-three"
		markerOne   = "TOGETHER-B1-ONE-7a1"
		markerTwo   = "TOGETHER-B1-TWO-7a2"
		markerThree = "TOGETHER-B1-THREE-7a3"
	)
	paths := []string{"/one", "/two", "/three"}
	callForPath := map[string]string{"/one": callOne, "/two": callTwo, "/three": callThree}
	markerForPath := map[string]string{"/one": markerOne, "/two": markerTwo, "/three": markerThree}
	wanted := map[string]bool{callOne: true, callTwo: true, callThree: true}
	wantOrder := []string{callOne, callTwo, callThree}

	var stateMu sync.Mutex
	statusAtBody := map[string]string{}
	bodyErr := map[string]string{}
	statusAtEnd := map[string]string{}
	endErr := map[string]string{}

	readStatus := func(store *session.UnifiedStore, sid, callID string) (string, string) {
		calls, err := readTogetherToolCalls(store, sid)
		if err != nil {
			return "", err.Error()
		}
		status, ok := togetherCallStatus(calls, callID)
		if !ok {
			return "missing", "no saved record for call " + callID
		}
		return status, ""
	}

	gate := newTogetherGate(paths...)
	ref := &togetherTurnRef{}
	mux := http.NewServeMux()
	for _, p := range paths {
		path := p
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			gate.arrive(path)
			defer gate.leave(path)
			tr := ref.get()
			status, errText := readStatus(tr.store, tr.sid, callForPath[path])
			stateMu.Lock()
			statusAtBody[path] = status
			bodyErr[path] = errText
			stateMu.Unlock()
			gate.holdContext(r.Context(), path)
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = io.WriteString(w, markerForPath[path])
		})
	}
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	capture := &togetherCapture{}
	provider := &togetherProvider{
		ScenarioProvider: testutil.NewScenario().WithToolCalls([]providers.ToolCall{
			togetherFetchCall(callOne, server.URL+"/one"),
			togetherFetchCall(callTwo, server.URL+"/two"),
			togetherFetchCall(callThree, server.URL+"/three"),
		}).WithText("all three together done"),
		capture: capture,
	}
	al := newRepeatStopLoop(t, provider)
	registerTogetherFetchTool(t, al)

	eventLog := newTogetherEventLog(t, al, func(p ToolExecEndPayload) {
		id := string(p.ToolCallID)
		if !wanted[id] {
			return
		}
		tr := ref.get()
		if tr == nil {
			return
		}
		status, errText := readStatus(tr.store, tr.sid, id)
		stateMu.Lock()
		statusAtEnd[id] = status
		endErr[id] = errText
		stateMu.Unlock()
	})

	turn := startTogetherTranscriptTurn(t, al, capture, func(r *togetherTurn) { ref.set(r) })
	t.Cleanup(gate.releaseAll)

	// Step 1: two bodies must be open at the same time from one answer. On a
	// serial loop only the first body enters and this wait expires.
	entered, overlapped := waitTogetherPaths(gate, []string{"/one", "/two"}, togetherOverlapWait)
	if !overlapped {
		gate.releaseAll()
		done := turn.wait(togetherSettleWait)
		_, _, active, maxActive := gate.snapshot()
		t.Fatalf("expected calls 1 and 2 from one model answer to run together with both bodies open at once (spec R1/S1.1, B1): got entered=%v active=%d maxOpen=%d turnFinished=%v turnErr=%q — a serial loop ran one call at a time",
			entered, active, maxActive, done, togetherTurnErr(turn, done))
	}
	_, _, activeNow, maxNow := gate.snapshot()
	if activeNow < 2 {
		gate.releaseAll()
		done := turn.wait(togetherSettleWait)
		t.Fatalf("expected 2 tool bodies open at the same time (spec B1): got entered=%v active=%d maxOpen=%d turnFinished=%v",
			entered, activeNow, maxNow, done)
	}

	// Step 2: release only the middle call; it must finish while calls 1 and 3
	// are still held. Its completion must not wait for the earlier call.
	gate.releaseOne("/two")
	finished, twoFinished := waitTogetherFinishedPath(gate, "/two", togetherSettleWait)
	if !twoFinished {
		gate.releaseAll()
		done := turn.wait(togetherSettleWait)
		t.Fatalf("the middle tool body did not finish within %s after being released while calls 1 and 3 were still held (spec B1): finished=%v entered=%v turnFinished=%v turnErr=%q",
			togetherSettleWait, finished, entered, done, togetherTurnErr(turn, done))
	}
	if first := gate.firstFinished(); first != "/two" {
		gate.releaseAll()
		turn.wait(togetherSettleWait)
		t.Fatalf("expected the middle call to finish first (spec B1: middle one finishes first): first finished body was %q, all finished=%v", first, finished)
	}

	// The middle body returned while call 1 is still held. Settlement and its
	// end write follow reply order, so call 2 must not be settled or published
	// while call 1 has not settled yet (spec Settle: reply order; wired ends
	// precede live results). Polling here catches an end 2 written early even
	// when live events are batched in order later.
	func() {
		deadline := time.Now().Add(togetherAbsenceWindow)
		for time.Now().Before(deadline) {
			savedNow, errNow := readTogetherToolCalls(turn.store, turn.sid)
			require.NoError(t, errNow, "read the transcript while call 1 is held")
			if st, ok := togetherCallStatus(savedNow, callTwo); ok && st != "running" {
				gate.releaseAll()
				turn.wait(togetherSettleWait)
				t.Fatalf("call 2 was settled as %q while earlier call 1 was still held (spec Settle: reply order; ordered end writes): saved=%v events=%s",
					st, togetherStatuses(savedNow), togetherEventsString(eventLog.snapshot()))
			}
			if _, done := togetherEndEvent(eventLog.snapshot(), callTwo); done {
				gate.releaseAll()
				turn.wait(togetherSettleWait)
				t.Fatalf("call 2's live end was published while earlier call 1 was still held (spec Settle: reply order): events=%s",
					togetherEventsString(eventLog.snapshot()))
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()

	// Step 3: release call 1 while call 3 stays held. Calls 1 and 2 settle in
	// reply order and their write-return is visible before publication; call 3
	// stays running until its own body returns.
	gate.releaseOne("/one")
	endOne, okOne := waitTogetherEndEvent(eventLog, callOne, togetherSettleWait)
	if !okOne {
		gate.releaseAll()
		done := turn.wait(togetherSettleWait)
		t.Fatalf("call 1's live end did not arrive after its body was released while call 3 stayed held: finished=%v events=%s turnFinished=%v turnErr=%q",
			gate.finishedPaths(), togetherEventsString(eventLog.snapshot()), done, togetherTurnErr(turn, done))
	}
	assert.False(t, endOne.isError, "call 1 must finish without error; result=%q", endOne.result)
	endTwo, okTwo := waitTogetherEndEvent(eventLog, callTwo, togetherSettleWait)
	if !okTwo {
		gate.releaseAll()
		done := turn.wait(togetherSettleWait)
		t.Fatalf("call 2's live end did not arrive in reply order after call 1 settled while call 3 stayed held: events=%s turnFinished=%v turnErr=%q",
			togetherEventsString(eventLog.snapshot()), done, togetherTurnErr(turn, done))
	}
	assert.False(t, endTwo.isError, "call 2 must finish without error; result=%q", endTwo.result)
	midSaved, errMid := readTogetherToolCalls(turn.store, turn.sid)
	require.NoError(t, errMid, "read the transcript while call 3 is held")
	midOne, _ := togetherCallStatus(midSaved, callOne)
	midTwo, _ := togetherCallStatus(midSaved, callTwo)
	midThree, _ := togetherCallStatus(midSaved, callThree)
	assert.Equal(t, "success", midOne, "call 1's end write must return before its live end publishes")
	assert.Equal(t, "success", midTwo, "call 2's end write must return before its live end publishes")
	assert.Equal(t, "running", midThree, "call 3 must stay running while its body is held (spec Settle: reply order)")
	if _, earlyThree := togetherEndEvent(eventLog.snapshot(), callThree); earlyThree {
		gate.releaseAll()
		turn.wait(togetherSettleWait)
		t.Fatalf("call 3's live end appeared while its body was still held: events=%s", togetherEventsString(eventLog.snapshot()))
	}
	gate.releaseOne("/three")
	done := turn.wait(togetherSettleWait)
	if !done {
		gate.releaseAll()
		t.Fatalf("the turn did not finish within %s after all tool bodies were released", togetherSettleWait)
	}
	require.NoError(t, turn.err, "the turn must finish cleanly")
	assert.Equal(t, "all three together done", strings.TrimSpace(turn.resp), "the final model answer must reach the caller")

	// Overlap was real: two or more bodies were open at the same time, and
	// the bodies returned in the order the gate released them (2, then 1,
	// then 3), independently from the ordered publication.
	_, gateFinished, active, maxActive := gate.snapshot()
	assert.GreaterOrEqual(t, maxActive, 2, "two tool bodies must have been open at the same time (spec B1): entered=%v finished=%v active=%d maxOpen=%d", entered, gateFinished, active, maxActive)
	assert.Equal(t, "/two", gate.firstFinished(), "the middle body must be the first one that returned (spec B1): finished=%v", gateFinished)
	assert.ElementsMatch(t, paths, gateFinished, "each tool body must return once (spec B1): finished=%v", gateFinished)

	// Start write precedes the body for every call.
	for _, p := range paths {
		stateMu.Lock()
		got, errText := statusAtBody[p], bodyErr[p]
		stateMu.Unlock()
		assert.Equal(t, "running", got, "call %s: its start write must be saved before its body runs (spec Goal: the tool starts after its start write is attempted); read error=%q", callForPath[p], errText)
	}

	// Start order, live end order and result ownership: exactly 1, 2, 3.
	events := eventLog.snapshot()
	starts := togetherEventIDs(events, EventKindToolExecStart, wanted)
	ends := togetherEventIDs(events, EventKindToolExecEnd, wanted)
	assert.Equal(t, wantOrder, starts, "tool start events must arrive in reply order 1, 2, 3 (spec B1); all events: %s", togetherEventsString(events))
	assert.Equal(t, wantOrder, ends, "live tool end events must arrive in reply order 1, 2, 3 even though the middle body finished first (spec B1); all events: %s", togetherEventsString(events))

	markers := map[string]string{callOne: markerOne, callTwo: markerTwo, callThree: markerThree}
	for _, id := range wantOrder {
		e, ok := togetherEndEvent(events, id)
		if !ok {
			continue
		}
		assert.False(t, e.isError, "call %s must finish without error; result=%q", id, e.result)
		assert.Contains(t, e.result, markers[id], "live end frame for call %s must carry its own result", id)
	}

	// End write returns before the result reaches live chat.
	for _, id := range wantOrder {
		stateMu.Lock()
		got, errText := statusAtEnd[id], endErr[id]
		stateMu.Unlock()
		assert.Equal(t, "success", got, "call %s: its end must be saved before its result reaches live chat (spec Saving / R6, B1); read error=%q", id, errText)
	}

	// Saved transcript: one settled record per call, in reply order.
	saved, err := readTogetherToolCalls(turn.store, turn.sid)
	require.NoError(t, err, "read the saved transcript")
	assert.Equal(t, wantOrder, togetherCallIDs(saved), "the saved transcript must hold the three tool calls in reply order 1, 2, 3 (spec B1)")
	assert.Equal(t, []string{"success", "success", "success"}, togetherStatuses(saved), "every saved call must settle as success (spec B1)")

	// Model request after the batch: saved calls are settled and the tool
	// result messages are in reply order with each call's own content.
	chatCalls, secondCalls, secondMessages, secondErr := capture.snapshot()
	require.Equal(t, 2, chatCalls, "the scripted answer makes one request for the batch and one after it")
	require.NoError(t, secondErr, "read the saved transcript at the second model request")
	assert.Equal(t, wantOrder, togetherCallIDs(secondCalls), "all three calls must be saved in reply order before the results reach the model (spec B1)")
	assert.Equal(t, []string{"success", "success", "success"}, togetherStatuses(secondCalls), "all three calls must be settled before the results reach the model (spec B1)")

	toolMsgs := togetherToolMessages(secondMessages)
	require.Len(t, toolMsgs, 3, "the second model request must carry three tool-result messages; got %d", len(toolMsgs))
	for i, wantID := range wantOrder {
		assert.Equal(t, wantID, toolMsgs[i].ToolCallID, "tool-result message %d must belong to call %s in reply order (spec B1)", i+1, wantID)
		assert.Contains(t, toolMsgs[i].Content, markers[wantID], "tool-result message %d must carry the result of call %s", i+1, wantID)
	}
}

// ===========================================================================
// B2 — barriers, classification and fallback guards (RED for overlap)
// ===========================================================================

func TestToolCallsTogether_BarriersAndFallback(t *testing.T) {
	t.Run("ordered call is a barrier and later calls wait", togetherBarrierAndLaterWait)
	t.Run("ordered tool classes run one at a time", togetherOrderedToolClassGuards)
	t.Run("empty batch makes no tool calls", togetherEmptyBatchNoToolCalls)
	t.Run("single call still saves and reports", togetherSingleCallSavesAndReports)
	t.Run("unlisted registered tool runs in order, never together", togetherUnlistedToolSerial)
	t.Run("replaced builtin tool runs in order, never together", togetherReplacedBuiltinSerial)
	t.Run("unknown tool name in a batch does not break the turn", togetherUnknownToolDoesNotBreakTurn)
	t.Run("empty and duplicate call IDs route the whole answer serially", togetherEmptyAndDuplicateIDsSerial)
}

func togetherBarrierAndLaterWait(t *testing.T) {
	const (
		callA    = "t2486-b2-read-a"
		callB    = "t2486-b2-read-b"
		callBash = "t2486-b2-ordered-bash"
		callC    = "t2486-b2-read-c"
		markerA  = "TOGETHER-B2-A-91c"
		markerB  = "TOGETHER-B2-B-92c"
		markerC  = "TOGETHER-B2-C-93c"
	)
	paths := []string{"/a", "/b", "/c"}
	markerForPath := map[string]string{"/a": markerA, "/b": markerB, "/c": markerC}
	wantIDs := map[string]bool{callA: true, callB: true, callBash: true, callC: true}
	wantOrder := []string{callA, callB, callBash, callC}

	gate := newTogetherGate(paths...)
	var bMu sync.Mutex
	cSawBashEnd := false
	var eventLogRef *togetherEventLog
	mux := http.NewServeMux()
	for _, p := range paths {
		path := p
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			gate.arrive(path)
			defer gate.leave(path)
			if path == "/c" {
				bMu.Lock()
				if eventLogRef != nil {
					cSawBashEnd = togetherEventIndex(eventLogRef.snapshot(), EventKindToolExecEnd, callBash) >= 0
				}
				bMu.Unlock()
			}
			gate.holdContext(r.Context(), path)
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = io.WriteString(w, markerForPath[path])
		})
	}
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	// The bash command runs inside the loop's workspace, so the loop is
	// built first and the scripted answer is attached once its home is
	// known.
	capture := &togetherCapture{}
	provider := &togetherProvider{ScenarioProvider: testutil.NewScenario(), capture: capture}
	al := newRepeatStopLoop(t, provider)
	registerTogetherFetchTool(t, al)
	allowToolsForAllAgents(t, al, "fetch_url", "bash")
	workspaceDir := togetherTurnWorkDir(t)
	bashGate := newTogetherBashGate(t, workspaceDir, "b2-barrier")
	provider.ScenarioProvider = testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(callA, server.URL+"/a"),
		togetherFetchCall(callB, server.URL+"/b"),
		autoToolCall(callBash, "bash", fmt.Sprintf(`{"command":%q}`, bashGate.command())),
		togetherFetchCall(callC, server.URL+"/c"),
	}).WithText("barrier turn done")

	eventLog := newTogetherEventLog(t, al, nil)
	bMu.Lock()
	eventLogRef = eventLog
	bMu.Unlock()
	turn := startTogetherTranscriptTurn(t, al, capture, nil)
	releaseBash := func() {
		if err := bashGate.releaseBody(); err != nil {
			t.Errorf("release bash body: %v", err)
		}
	}
	t.Cleanup(func() {
		releaseBash()
		gate.releaseAll()
	})
	releaseAll := func() {
		releaseBash()
		gate.releaseAll()
	}

	// Two overlapping reads must meet first (RED on a serial loop).
	entered, overlapped := waitTogetherPaths(gate, []string{"/a", "/b"}, togetherOverlapWait)
	if !overlapped {
		releaseAll()
		done := turn.wait(togetherSettleWait)
		_, _, active, maxActive := gate.snapshot()
		t.Fatalf("expected reads A and B from one model answer to run together with both bodies open at once (spec R1/S1.1, B2): got entered=%v active=%d maxOpen=%d turnFinished=%v turnErr=%q",
			entered, active, maxActive, done, togetherTurnErr(turn, done))
	}

	// Release both reads; the ordered call must wait for their settlement.
	gate.releaseOne("/a")
	gate.releaseOne("/b")
	if !bashGate.waitEntered(togetherSettleWait) {
		releaseAll()
		done := turn.wait(togetherSettleWait)
		t.Fatalf("the ordered bash body never entered within %s after reads A and B were released: entered=%v turnFinished=%v turnErr=%q",
			togetherSettleWait, entered, done, togetherTurnErr(turn, done))
	}

	// While the ordered bash body is held: both reads must be settled, no
	// read body may still be open, and call C must not have started.
	eva := eventLog.snapshot()
	_, _, activeAtBarrier, _ := gate.snapshot()
	var problems []string
	if togetherEventIndex(eva, EventKindToolExecEnd, callA) < 0 || togetherEventIndex(eva, EventKindToolExecEnd, callB) < 0 {
		problems = append(problems, fmt.Sprintf("ordered bash started before reads A and B both settled (spec B2 barrier): events=%s", togetherEventsString(eva)))
	}
	if activeAtBarrier != 0 {
		problems = append(problems, fmt.Sprintf("%d read body/bodies were still open when the ordered bash body entered (spec B2: ordered call runs alone): active=%d", activeAtBarrier, activeAtBarrier))
	}
	if gate.countEntered("/c") != 0 || togetherEventIndex(eva, EventKindToolExecStart, callC) >= 0 {
		problems = append(problems, fmt.Sprintf("call C started before the ordered bash body ended (spec B2: later calls wait for settlement): cEntered=%d events=%s", gate.countEntered("/c"), togetherEventsString(eva)))
	}
	if len(problems) > 0 {
		releaseAll()
		done := turn.wait(togetherSettleWait)
		t.Fatalf("%s; turnFinished=%v turnErr=%q", strings.Join(problems, "; "), done, togetherTurnErr(turn, done))
	}

	// Release the ordered call; only after its end may call C start.
	releaseBash()
	var cEntered bool
	deadline := time.Now().Add(togetherSettleWait)
	for time.Now().Before(deadline) {
		if gate.countEntered("/c") > 0 {
			cEntered = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !cEntered {
		releaseAll()
		done := turn.wait(togetherSettleWait)
		t.Fatalf("call C never entered within %s after the ordered bash body was released: events=%s turnFinished=%v turnErr=%q",
			togetherSettleWait, togetherEventsString(eventLog.snapshot()), done, togetherTurnErr(turn, done))
	}
	evb := eventLog.snapshot()
	if togetherEventIndex(evb, EventKindToolExecEnd, callBash) < 0 {
		releaseAll()
		turn.wait(togetherSettleWait)
		t.Fatalf("call C entered before the ordered bash call ended (spec B2: later calls wait for settlement): events=%s", togetherEventsString(evb))
	}
	bMu.Lock()
	sawEnd := cSawBashEnd
	bMu.Unlock()
	if !sawEnd {
		releaseAll()
		turn.wait(togetherSettleWait)
		t.Fatalf("call C's own body entry did not observe the bash end event already present (spec B2: later calls wait for settlement): events=%s", togetherEventsString(evb))
	}
	gate.releaseOne("/c")

	done := turn.wait(20 * time.Second)
	if !done {
		releaseAll()
		t.Fatalf("the barrier turn did not finish within 20s after all bodies were released")
	}
	require.NoError(t, turn.err, "the barrier turn must finish cleanly")

	events := eventLog.snapshot()
	starts := togetherEventIDs(events, EventKindToolExecStart, wantIDs)
	ends := togetherEventIDs(events, EventKindToolExecEnd, wantIDs)
	assert.Equal(t, wantOrder, starts, "start events must be in reply order A, B, bash, C (spec B2); events=%s", togetherEventsString(events))
	assert.Equal(t, wantOrder, ends, "end events must be in reply order A, B, bash, C (spec B2); events=%s", togetherEventsString(events))

	checks := map[string]string{callA: markerA, callB: markerB, callC: markerC, callBash: "t2486-bash-body-released"}
	for _, id := range wantOrder {
		e, ok := togetherEndEvent(events, id)
		if !ok {
			continue
		}
		assert.False(t, e.isError, "call %s must finish without error; result=%q", id, e.result)
		assert.Contains(t, e.result, checks[id], "call %s must carry its own result", id)
	}

	_, _, _, maxActive := gate.snapshot()
	assert.GreaterOrEqual(t, maxActive, 2, "reads A and B must have been open at the same time (spec B2): maxOpen=%d", maxActive)
}

func togetherOrderedToolClassGuards(t *testing.T) {
	t.Run("bash", func(t *testing.T) {
		const (
			id1 = "t2486-guard-bash-1"
			id2 = "t2486-guard-bash-2"
		)
		p := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
			autoToolCall(id1, "bash", `{"command":"echo t2486-bash-one"}`),
			autoToolCall(id2, "bash", `{"command":"echo t2486-bash-two"}`),
		}).WithText("bash guard done")
		al := newRepeatStopLoop(t, p)
		allowToolsForAllAgents(t, al, "bash")
		eventLog := newTogetherEventLog(t, al, nil)
		resp := runTogetherDirect(t, al, "t2486-bash-guard")
		assert.Equal(t, "bash guard done", strings.TrimSpace(resp))
		assertTogetherSerialEvents(t, eventLog.snapshot(), []string{id1, id2})
		assert.Contains(t, toolResultText(t, p, id1), "t2486-bash-one")
		assert.Contains(t, toolResultText(t, p, id2), "t2486-bash-two")
	})

	t.Run("browser calls on different tabs stay ordered", func(t *testing.T) {
		const (
			idNav     = "t2486-guard-browser-nav"
			idReadA   = "t2486-guard-browser-read-a"
			idTab     = "t2486-guard-browser-tab"
			idSwitch  = "t2486-guard-browser-switch"
			idReadB   = "t2486-guard-browser-read-b"
			markerA   = "TOGETHER-BROWSER-PAGE-A-2486"
			markerB   = "TOGETHER-BROWSER-PAGE-B-2486"
			browserOK = "browser guard done"
		)
		pages := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			marker := markerA
			if r.URL.Path == "/two" {
				marker = markerB
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprintf(w, `<!doctype html><p id="marker">%s</p>`, marker)
		}))
		t.Cleanup(pages.Close)
		p := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
			autoToolCall(idNav, "browser_navigate", fmt.Sprintf(`{"url":%q}`, pages.URL+"/one")),
			autoToolCall(idReadA, "browser_get_text", `{"selector":"#marker"}`),
			autoToolCall(idTab, "browser_open_tab", fmt.Sprintf(`{"url":%q}`, pages.URL+"/two")),
			autoToolCall(idSwitch, "browser_switch_tab", `{"index":1}`),
			autoToolCall(idReadB, "browser_get_text", `{"selector":"#marker"}`),
		}).WithText(browserOK)
		al, _ := parityS022Loop(t, p, false, true, nil)
		offerToolLevels(al.GetConfig(), "browser_open_tab", "browser_switch_tab")
		allowToolsForAllAgents(t, al, "browser_navigate", "browser_open_tab", "browser_switch_tab", "browser_get_text")
		eventLog := newTogetherEventLog(t, al, nil)
		resp := runTogetherDirect(t, al, "t2486-browser-guard")
		assert.Equal(t, browserOK, strings.TrimSpace(resp))
		ids := []string{idNav, idReadA, idTab, idSwitch, idReadB}
		assertTogetherSerialEvents(t, eventLog.snapshot(), ids)
		resultA := toolResultText(t, p, idReadA)
		assert.NotContains(t, strings.ToLower(resultA), "connection refused", "the first page read must reach the real page, not a dead browser fixture")
		assert.Contains(t, resultA, markerA, "the first page read must return the real page text it read")
		resultB := toolResultText(t, p, idReadB)
		assert.Contains(t, resultB, markerB, "the second-tab page read must return that tab's real page text")
	})

	t.Run("knowledge edit link op", func(t *testing.T) {
		const (
			id1 = "t2486-guard-knowledge-1"
			id2 = "t2486-guard-knowledge-2"
			kb  = "TogetherLinkKB2486"
		)
		p := testutil.NewScenario()
		al, home := togetherHomeLoop(t, p)
		col, err := knowledge.CreateInWorkspace(home, testHarnessWorkspaceMembershipID, kb,
			knowledge.Marker{DisplayName: kb})
		require.NoError(t, err, "SETUP: create the test knowledge base")
		vA := togetherSeedNote(t, col, "notes/a-2486.md", "Note A 2486", "# Note A 2486\n\nbody-a-2486\n")
		vC := togetherSeedNote(t, col, "notes/c-2486.md", "Note C 2486", "# Note C 2486\n\nbody-c-2486\n")
		togetherSeedNote(t, col, "notes/b-2486.md", "Note B 2486", "# Note B 2486\n\nbody-b-2486\n")
		togetherSeedNote(t, col, "notes/d-2486.md", "Note D 2486", "# Note D 2486\n\nbody-d-2486\n")
		p.WithToolCalls([]providers.ToolCall{
			autoToolCall(id1, "knowledge_edit", fmt.Sprintf(
				`{"op":"link","collection":%q,"path":"notes/a-2486.md","target":"notes/b-2486.md","expect_version":%q}`, kb, vA)),
			autoToolCall(id2, "knowledge_edit", fmt.Sprintf(
				`{"op":"link","collection":%q,"path":"notes/c-2486.md","target":"notes/d-2486.md","expect_version":%q}`, kb, vC)),
		}).WithText("knowledge guard done")
		allowToolsForAllAgents(t, al, "knowledge_edit")
		eventLog := newTogetherEventLog(t, al, nil)
		resp := runTogetherDirect(t, al, "t2486-knowledge-guard")
		assert.Equal(t, "knowledge guard done", strings.TrimSpace(resp))
		assertTogetherSerialEvents(t, eventLog.snapshot(), []string{id1, id2})
		for _, tc := range []struct {
			id, note, target string
		}{
			{id1, "notes/a-2486.md", "notes/b-2486.md"},
			{id2, "notes/c-2486.md", "notes/d-2486.md"},
		} {
			res := toolResultText(t, p, tc.id)
			assert.NotEmpty(t, res, "call %s must carry a real result", tc.id)
			assert.NotContains(t, strings.ToLower(res), "error", "call %s must complete successfully, got %q", tc.id, res)
			body, readErr := os.ReadFile(filepath.Join(col.Root(), filepath.FromSlash(tc.note)))
			require.NoError(t, readErr, "read the linked note %s", tc.note)
			assert.Contains(t, string(body), "[["+strings.TrimSuffix(tc.target, ".md")+"]]",
				"call %s must write its own wikilink into %s, got %q", tc.id, tc.note, string(body))
		}
	})
}

func togetherEmptyBatchNoToolCalls(t *testing.T) {
	p := testutil.NewScenario().WithText("empty-batch-done")
	al := newRepeatStopLoop(t, p)
	eventLog := newTogetherEventLog(t, al, nil)
	resp := runTogetherDirect(t, al, "t2486-empty-batch")
	assert.Equal(t, "empty-batch-done", strings.TrimSpace(resp))
	assert.Empty(t, eventLog.snapshot(), "an answer with no tool calls must emit no tool start or end events")
}

func togetherSingleCallSavesAndReports(t *testing.T) {
	const (
		callID = "t2486-single-call"
		marker = "TOGETHER-SINGLE-5d4"
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, marker)
	}))
	t.Cleanup(server.Close)
	p := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall(callID, server.URL+"/single"),
	}).WithText("single-call-done")
	al := newRepeatStopLoop(t, p)
	registerTogetherFetchTool(t, al)
	eventLog := newTogetherEventLog(t, al, nil)
	resp := runTogetherDirect(t, al, "t2486-single")
	assert.Equal(t, "single-call-done", strings.TrimSpace(resp))
	events := eventLog.snapshot()
	assert.Equal(t, []string{callID}, togetherEventIDs(events, EventKindToolExecStart, map[string]bool{callID: true}), "a single call must start once; events=%s", togetherEventsString(events))
	assert.Equal(t, []string{callID}, togetherEventIDs(events, EventKindToolExecEnd, map[string]bool{callID: true}), "a single call must end once; events=%s", togetherEventsString(events))
	assert.Contains(t, toolResultText(t, p, callID), marker)
}

func togetherUnlistedToolSerial(t *testing.T) {
	const (
		probeName = "t2486_unlisted_probe"
		id1       = "t2486-unlisted-1"
		id2       = "t2486-unlisted-2"
	)
	p := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall(id1, probeName, `{}`),
		autoToolCall(id2, probeName, `{}`),
	}).WithText("unlisted done")
	al := newRepeatStopLoop(t, p)
	probe := newTogetherProbeTool(probeName, nil)
	al.RegisterTool(probe)
	allowToolsForAllAgents(t, al, probeName)
	eventLog := newTogetherEventLog(t, al, nil)
	maxActive, order, overlapped := runHeldFirstProbe(t, al, probe, id1, id2, "t2486-unlisted")
	if overlapped || maxActive > 1 {
		t.Fatalf("an unlisted registered tool must be O: the second body entered while the first was held (spec Built-in decisions: unlisted tools are O): maxOpen=%d order=%v", maxActive, order)
	}
	if !slices.Equal(order, []string{"enter-1", "exit-1", "enter-2", "exit-2"}) {
		t.Fatalf("an unlisted registered tool must run one at a time in reply order (spec Built-in decisions): order=%v", order)
	}
	assertTogetherSerialEvents(t, eventLog.snapshot(), []string{id1, id2})
	assert.Contains(t, toolResultText(t, p, id1), "t2486-probe-result-1")
	assert.Contains(t, toolResultText(t, p, id2), "t2486-probe-result-2")
}

func togetherReplacedBuiltinSerial(t *testing.T) {
	const (
		id1 = "t2486-replaced-1"
		id2 = "t2486-replaced-2"
	)
	p := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall(id1, "fetch_url", `{}`),
		autoToolCall(id2, "fetch_url", `{}`),
	}).WithText("replaced done")
	al := newRepeatStopLoop(t, p)
	probe := newTogetherProbeTool("fetch_url", nil)
	al.RegisterTool(probe)
	allowToolsForAllAgents(t, al, "fetch_url")
	eventLog := newTogetherEventLog(t, al, nil)
	maxActive, order, overlapped := runHeldFirstProbe(t, al, probe, id1, id2, "t2486-replaced")
	if overlapped || maxActive > 1 {
		t.Fatalf("a replaced-by-unknown tool must be O even when its name has a T class in the table (spec Built-in decisions): the second body entered while the first was held: maxOpen=%d order=%v", maxActive, order)
	}
	if !slices.Equal(order, []string{"enter-1", "exit-1", "enter-2", "exit-2"}) {
		t.Fatalf("a replaced builtin tool must run one at a time in reply order (spec Built-in decisions): order=%v", order)
	}
	assertTogetherSerialEvents(t, eventLog.snapshot(), []string{id1, id2})
}

func togetherUnknownToolDoesNotBreakTurn(t *testing.T) {
	const (
		unknownID = "t2486-unknown-call"
		fetchID   = "t2486-unknown-batch-fetch"
		marker    = "TOGETHER-UNKNOWN-1e7"
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, marker)
	}))
	t.Cleanup(server.Close)
	p := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall(unknownID, "t2486_no_such_tool_name", `{}`),
		togetherFetchCall(fetchID, server.URL+"/after-unknown"),
	}).WithText("unknown-batch-done")
	al := newRepeatStopLoop(t, p)
	registerTogetherFetchTool(t, al)
	eventLog := newTogetherEventLog(t, al, nil)
	resp := runTogetherDirect(t, al, "t2486-unknown")
	assert.Equal(t, "unknown-batch-done", strings.TrimSpace(resp))
	assert.Contains(t, toolResultText(t, p, fetchID), marker, "the known call after an unknown name must still run and return its result")
	unknownMsg := toolResultText(t, p, unknownID)
	assert.NotEmpty(t, unknownMsg, "the unknown call must receive a tool result message without crashing the turn")
	events := eventLog.snapshot()
	assert.Equal(t, []string{fetchID}, togetherEventIDs(events, EventKindToolExecEnd, map[string]bool{fetchID: true}), "the fetch call must run once after the unknown name; events=%s", togetherEventsString(events))
}

func togetherEmptyAndDuplicateIDsSerial(t *testing.T) {
	cases := []struct {
		name       string
		id1        string
		id2        string
		wantPaths  []string
		wantStarts []string
		wantEnds   []string
		wantErrSub string
		secondRuns bool
	}{
		{
			name:       "empty ids",
			id1:        "",
			id2:        "",
			wantPaths:  []string{"/f1"},
			wantStarts: []string{""},
			// Release behavior: the context checkpoint refuses the empty-ID
			// result, so the turn ends before an end frame is published and
			// the start stays without an end (never claiming a missing end).
			wantEnds:   nil,
			wantErrSub: "has no recorded issuing assistant",
			secondRuns: false,
		},
		{
			name:       "duplicate ids",
			id1:        "t2486-dup-id",
			id2:        "t2486-dup-id",
			wantPaths:  []string{"/f1", "/f2"},
			wantStarts: []string{"t2486-dup-id", "t2486-dup-id"},
			wantEnds:   []string{"t2486-dup-id", "t2486-dup-id"},
			wantErrSub: "incomplete or invalid tool-result group",
			secondRuns: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const (
				marker1 = "TOGETHER-FALLBACK-ONE-3f1"
				marker2 = "TOGETHER-FALLBACK-TWO-3f2"
			)
			paths := []string{"/f1", "/f2"}
			markers := map[string]string{"/f1": marker1, "/f2": marker2}
			gate := newTogetherGate(paths...)
			var reqMu sync.Mutex
			var reqPaths []string
			mux := http.NewServeMux()
			for _, p := range paths {
				path := p
				mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
					reqMu.Lock()
					reqPaths = append(reqPaths, path)
					reqMu.Unlock()
					gate.arrive(path)
					defer gate.leave(path)
					gate.holdContext(r.Context(), path)
					w.Header().Set("Content-Type", "text/plain; charset=utf-8")
					_, _ = io.WriteString(w, markers[path])
				})
			}
			server := httptest.NewServer(mux)
			t.Cleanup(server.Close)

			capture := &togetherCapture{}
			provider := &togetherProvider{
				ScenarioProvider: testutil.NewScenario().WithToolCalls([]providers.ToolCall{
					togetherFetchCall(tc.id1, server.URL+"/f1"),
					togetherFetchCall(tc.id2, server.URL+"/f2"),
				}).WithText("fallback " + tc.name + " done"),
				capture: capture,
			}
			al := newRepeatStopLoop(t, provider)
			registerTogetherFetchTool(t, al)
			eventLog := newTogetherEventLog(t, al, nil)
			turn := startTogetherTranscriptTurn(t, al, capture, nil)
			t.Cleanup(gate.releaseAll)

			// The first body must enter; the second must not enter while the
			// first is held (whole answer serial fallback, spec Barriers).
			entered, ok := waitTogetherPaths(gate, []string{"/f1"}, togetherOverlapWait)
			if !ok {
				gate.releaseAll()
				done := turn.wait(togetherSettleWait)
				t.Fatalf("fallback %s: first call body never entered within %s: entered=%v turnFinished=%v turnErr=%q",
					tc.name, togetherOverlapWait, entered, done, togetherTurnErr(turn, done))
			}
			overlapDeadline := time.Now().Add(togetherAbsenceWindow)
			for time.Now().Before(overlapDeadline) {
				if gate.countEntered("/f2") > 0 {
					gate.releaseAll()
					done := turn.wait(togetherSettleWait)
					t.Fatalf("fallback %s: the second call body entered while the first was still held; spec Barriers requires an answer with empty or repeated call IDs to take the serial path: entered=%v turnFinished=%v turnErr=%q",
						tc.name, entered, done, togetherTurnErr(turn, done))
				}
				time.Sleep(5 * time.Millisecond)
			}
			gate.releaseOne("/f1")
			if tc.secondRuns {
				// The second call must enter only after the first settled.
				var secondEntered bool
				deadline := time.Now().Add(togetherSettleWait)
				for time.Now().Before(deadline) {
					if gate.countEntered("/f2") > 0 {
						secondEntered = true
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
				if !secondEntered {
					gate.releaseAll()
					done := turn.wait(togetherSettleWait)
					t.Fatalf("fallback %s: second call body never entered after the first was released: entered=%v turnFinished=%v turnErr=%q",
						tc.name, entered, done, togetherTurnErr(turn, done))
				}
				gate.releaseOne("/f2")
			}
			done := turn.wait(20 * time.Second)
			if !done {
				gate.releaseAll()
				t.Fatalf("fallback %s: turn did not finish within 20s after release", tc.name)
			}

			// Whole answer on the serial path: never two bodies open at once.
			_, _, _, maxActive := gate.snapshot()
			assert.Equal(t, 1, maxActive, "fallback %s: the whole answer must run on the serial path with one body open at a time (spec Barriers)", tc.name)

			reqMu.Lock()
			gotPaths := append([]string(nil), reqPaths...)
			reqMu.Unlock()
			assert.Equal(t, tc.wantPaths, gotPaths, "fallback %s: calls run in reply order and release behavior is kept (spec Barriers: keep the legacy receipt behavior)", tc.name)
			if !tc.secondRuns {
				assert.Zero(t, gate.countEntered("/f2"), "fallback %s: the second call must not run once the release admission path stops the answer", tc.name)
			}

			// No ID repair and no refusal injected: the recorded call IDs are
			// exactly the ones the model sent, unchanged.
			wanted := map[string]bool{}
			for _, id := range tc.wantStarts {
				wanted[id] = true
			}
			for _, id := range tc.wantEnds {
				wanted[id] = true
			}
			events := eventLog.snapshot()
			assert.Equal(t, tc.wantStarts, togetherEventIDs(events, EventKindToolExecStart, wanted), "fallback %s: start events keep the sent call IDs, unrepaired", tc.name)
			assert.Equal(t, tc.wantEnds, togetherEventIDs(events, EventKindToolExecEnd, wanted), "fallback %s: end events keep the sent call IDs, unrepaired (release behavior for an unrepairable ID group)", tc.name)

			// Release behavior for an unrepairable ID group: the turn ends on
			// the release's own context-admission error, not on a new refusal.
			require.Error(t, turn.err, "fallback %s: release behavior keeps the context-admission failure for empty or repeated call IDs", tc.name)
			assert.Contains(t, turn.err.Error(), tc.wantErrSub, "fallback %s: the turn must keep the release context-admission error", tc.name)
		})
	}
}

// TestToolCallsTogether_FileOrderAndOverlap covers B3 (#2486): same-key order
// and version visibility, changes on distinct stripes meeting, and the rule
// that every change and search or list run in the order sent.
func TestToolCallsTogether_FileOrderAndOverlap(t *testing.T) {
	runTogetherFileOrderAndOverlap(t)
}

// TestToolCallsTogether_ApprovalAndLimits covers B10 (#2486): approvals,
// verifier and local quota limits, exact repeat, oscillation and same-round
// goal.
func TestToolCallsTogether_ApprovalAndLimits(t *testing.T) {
	runTogetherApprovalAndLimits(t)
}

// TestToolCallsTogether_BuiltinPairs covers B11 (#2486): every together and
// keyed builtin tool pair, the common-gate result-only list, cold-index
// knowledge_find, and connected-server cancel and shared-failure cases.
func TestToolCallsTogether_BuiltinPairs(t *testing.T) {
	runTogetherBuiltinPairs(t)
}
