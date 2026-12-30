package session

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Saving a chat in the background: the store-side rows.
//
// Every expectation below comes from the approved saving spec (write now,
// refusal, priority, midnight and close), never from what the code does today.
// The store, its files and the daily files are real; only the disk
// confirmation is replaced, through the approved test function, so a test can
// hold one confirmation, release it by signal, or refuse it.

const (
	// savAGuard is a hang guard for a signal that must arrive; it is not a
	// latency assertion.
	savAGuard = 3 * time.Second
	// savAWindow is how long a check watches for something that must NOT
	// happen while a confirmation is held.
	savAWindow = 250 * time.Millisecond
	// savACloseGuard covers the five-second save allowance Omnipus keeps when
	// it closes while a confirmation is still held.
	savACloseGuard = 12 * time.Second
)

type savAGate struct {
	once sync.Once
	ch   chan struct{}
}

func newSavAGate() *savAGate { return &savAGate{ch: make(chan struct{})} }

func (g *savAGate) release() { g.once.Do(func() { close(g.ch) }) }

func (g *savAGate) wait() {
	select {
	case <-g.ch:
	case <-time.After(30 * time.Second):
	}
}

// savASyncCall is one disk confirmation the store asked for: a file or a
// directory, with a snapshot of what the chat's folder held at that moment.
type savASyncCall struct {
	Seq       int
	Name      string
	Base      string
	IsDir     bool
	SessionID string
	InHistory bool
	DayMark   string
	Entries   []string
}

var savADayFile = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}\.jsonl$`)

// isTranscript reports whether the call confirms the chat's transcript bytes
// (the active file or a rolled day file), not an index, window or mark file.
func (c savASyncCall) isTranscript() bool {
	if c.IsDir {
		return false
	}
	return c.Base == "transcript.jsonl" || savADayFile.MatchString(c.Base)
}

type savARecorder struct {
	baseDir string

	mu      sync.Mutex
	calls   []savASyncCall
	seq     int
	updated chan struct{}

	// handler runs after the call is recorded. Returning handled=true skips
	// the real sync and returns err; handled=false lets the real sync run
	// after any gating the handler did.
	handler func(savASyncCall, *os.File) (handled bool, err error)
}

func (r *savARecorder) hook(f *os.File) error {
	call := r.record(f)
	if r.handler != nil {
		if handled, err := r.handler(call, f); handled {
			return err
		}
	}
	if err := f.Sync(); err != nil {
		if st, statErr := f.Stat(); statErr == nil && st.IsDir() {
			return nil // a directory flush is unsupported on some platforms
		}
		return err
	}
	return nil
}

func (r *savARecorder) record(f *os.File) savASyncCall {
	name := f.Name()
	call := savASyncCall{Name: name, Base: filepath.Base(name)}
	if st, err := f.Stat(); err == nil {
		call.IsDir = st.IsDir()
	}
	rel, err := filepath.Rel(r.baseDir, name)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		parts := strings.Split(rel, string(os.PathSeparator))
		call.SessionID = parts[0]
		call.InHistory = len(parts) > 1 && parts[1] == ChatHistoryIndexDirectory
		sessionDir := filepath.Join(r.baseDir, call.SessionID)
		if mark, merr := os.ReadFile(filepath.Join(sessionDir, "transcript.day")); merr == nil {
			call.DayMark = strings.TrimSpace(string(mark))
		}
		if entries, rerr := os.ReadDir(sessionDir); rerr == nil {
			for _, e := range entries {
				call.Entries = append(call.Entries, e.Name())
			}
			sort.Strings(call.Entries)
		}
	}
	r.mu.Lock()
	r.seq++
	call.Seq = r.seq
	r.calls = append(r.calls, call)
	if r.updated != nil {
		close(r.updated)
	}
	r.updated = make(chan struct{})
	r.mu.Unlock()
	return call
}

func (r *savARecorder) snapshot() []savASyncCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]savASyncCall(nil), r.calls...)
}

func (r *savARecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

// savAInstallStore builds a real store on a temp folder and installs the
// recording confirmation hook on it.
func savAInstallStore(t *testing.T) (*UnifiedStore, *savARecorder) {
	t.Helper()
	store, err := NewUnifiedStore(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	rec := &savARecorder{baseDir: store.BaseDir(), updated: make(chan struct{})}
	store.SetSyncChatFileForTest(rec.hook)
	return store, rec
}

func savANewChat(t *testing.T, store *UnifiedStore) *UnifiedMeta {
	t.Helper()
	meta, err := store.NewSession(SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	return meta
}

// savAAppend writes one ordinary chat+model line to the chat.
func savAAppend(store *UnifiedStore, ctx context.Context, sessionID, content, role string) error {
	kind := "user"
	if role == "assistant" {
		kind = "agent"
	}
	_, _, err := store.AppendModelMessage(ctx, sessionID, ModelAppend{
		Message:        providers.Message{Role: role, Content: content},
		ViewMembership: ViewMembershipBoth,
		Source:         EntrySource{Kind: kind, Principal: "tester"},
		AgentID:        "mia",
	})
	return err
}

// savAWaitForCall waits for the first confirmation recorded after afterSeq
// that matches pred. It fails by assertion when the confirmation seam is
// never reached.
func savAWaitForCall(t *testing.T, rec *savARecorder, afterSeq int, pred func(savASyncCall) bool, want string) savASyncCall {
	t.Helper()
	deadline := time.Now().Add(savAGuard)
	for {
		rec.mu.Lock()
		for _, c := range rec.calls {
			if c.Seq > afterSeq && pred(c) {
				rec.mu.Unlock()
				return c
			}
		}
		wait := rec.updated
		seen := len(rec.calls)
		rec.mu.Unlock()
		left := time.Until(deadline)
		if left <= 0 {
			t.Fatalf("disk confirmation was never reached: %s (recorded %d confirmation calls)", want, seen)
		}
		timer := time.NewTimer(left)
		select {
		case <-wait:
			timer.Stop()
		case <-timer.C:
			t.Fatalf("disk confirmation was never reached: %s (recorded %d confirmation calls)", want, seen)
		}
	}
}

func savAGo(fn func() error) <-chan error {
	ch := make(chan error, 1)
	go func() { ch <- fn() }()
	return ch
}

func savAWaitResultWithin(t *testing.T, ch <-chan error, within time.Duration, what string) error {
	t.Helper()
	timer := time.NewTimer(within)
	defer timer.Stop()
	select {
	case err := <-ch:
		return err
	case <-timer.C:
		t.Fatalf("%s: the call did not finish within %s (hang guard, not a latency assertion)", what, within)
		return nil
	}
}

func savAWaitResult(t *testing.T, ch <-chan error, what string) error {
	t.Helper()
	return savAWaitResultWithin(t, ch, savAGuard, what)
}

// savAStillRunning asserts the call has NOT returned during a short bounded
// watch while a confirmation is held.
func savAStillRunning(t *testing.T, ch <-chan error, what string) {
	t.Helper()
	select {
	case err := <-ch:
		t.Fatalf("%s: the call returned (error: %v) while the disk had not confirmed it", what, err)
	case <-time.After(savAWindow):
	}
}

func savATranscriptCalls(rec *savARecorder, sessionID string) int {
	count := 0
	for _, c := range rec.snapshot() {
		if c.SessionID == sessionID && c.isTranscript() {
			count++
		}
	}
	return count
}

func savAContains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Fixed cut and opt-in
// ---------------------------------------------------------------------------

func TestWaiterDoesNotFollowLaterOwnWritesAndOwnWriteReturnsEarly(t *testing.T) {
	store, rec := savAInstallStore(t)
	chat := savANewChat(t, store)
	gate1 := newSavAGate()
	gate2 := newSavAGate()
	t.Cleanup(gate1.release)
	t.Cleanup(gate2.release)

	firstSeen := make(chan struct{})
	var firstOnce sync.Once
	rec.handler = func(call savASyncCall, f *os.File) (bool, error) {
		if call.SessionID != chat.ID || !call.isTranscript() {
			return false, nil
		}
		index := 0
		for _, c := range rec.snapshot() {
			if c.SessionID == chat.ID && c.isTranscript() && c.Seq <= call.Seq {
				index++
			}
		}
		switch index {
		case 1:
			firstOnce.Do(func() { close(firstSeen) })
			gate1.wait()
		case 2:
			gate2.wait()
		}
		return false, nil
	}

	write1 := savAGo(func() error { return savAAppend(store, TurnWaitsLater, chat.ID, "first line", "user") })
	call1 := savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.isTranscript()
	}, "confirmation of the first own write")
	require.NoError(t, savAWaitResult(t, write1, "an opted-in own write must return before its confirmation"))

	// A waiter started now covers only the first write.
	waiter1 := savAGo(func() error { return store.WaitSaved(context.Background(), chat.ID) })
	savAStillRunning(t, waiter1, "a waiter must not return while the write it captured is unconfirmed")

	// A second own write arrives after that waiter was captured. It returns
	// early and must not extend the earlier waiter's cut.
	write2 := savAGo(func() error { return savAAppend(store, TurnWaitsLater, chat.ID, "second line", "assistant") })
	require.NoError(t, savAWaitResult(t, write2, "a later opted-in own write must return while an earlier confirmation is held"))

	waiter2 := savAGo(func() error { return store.WaitSaved(context.Background(), chat.ID) })

	gate1.release()
	require.NoError(t, savAWaitResult(t, waiter1, "the earlier waiter must return once its own fixed cut is confirmed"))
	call2 := savAWaitForCall(t, rec, call1.Seq, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.isTranscript()
	}, "confirmation of the second write")

	// The second confirmation is still held on gate2 here: the earlier
	// waiter already returned without it, and the later waiter still waits.
	savAStillRunning(t, waiter2, "a waiter that covers the second write must wait for its confirmation")

	gate2.release()
	require.NoError(t, savAWaitResult(t, waiter2, "the later waiter must return once the second write is confirmed"))
	assert.Greater(t, call2.Seq, call1.Seq)

	entries, err := store.ReadTranscript(chat.ID)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, "first line", entries[0].Content)
	assert.Equal(t, "second line", entries[1].Content)
}

func TestStrictAndOtherChatWritesWaitForTheirOwnConfirmation(t *testing.T) {
	store, rec := savAInstallStore(t)
	chatA := savANewChat(t, store)
	chatB := savANewChat(t, store)
	gateA := newSavAGate()
	gateB := newSavAGate()
	t.Cleanup(gateA.release)
	t.Cleanup(gateB.release)

	rec.handler = func(call savASyncCall, f *os.File) (bool, error) {
		if !call.isTranscript() {
			return false, nil
		}
		switch call.SessionID {
		case chatA.ID:
			gateA.wait()
		case chatB.ID:
			gateB.wait()
		}
		return false, nil
	}

	strictA := savAGo(func() error { return savAAppend(store, context.Background(), chatA.ID, "strict line one", "user") })
	callA := savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chatA.ID && c.isTranscript()
	}, "confirmation of the strict write in the first chat")
	savAStillRunning(t, strictA, "a strict write must not return before its own confirmation")

	strictB := savAGo(func() error { return savAAppend(store, context.Background(), chatB.ID, "strict line two", "user") })
	savAStillRunning(t, strictB, "a strict write to another chat must not return before its own confirmation")

	gateA.release()
	require.NoError(t, savAWaitResult(t, strictA, "the first strict write must finish once its confirmation is released"))
	callB := savAWaitForCall(t, rec, callA.Seq, func(c savASyncCall) bool {
		return c.SessionID == chatB.ID && c.isTranscript()
	}, "confirmation of the strict write in the other chat")
	savAStillRunning(t, strictB, "the other chat's strict write must wait for its own confirmation, not another chat's release")

	gateB.release()
	require.NoError(t, savAWaitResult(t, strictB, "the other chat's strict write must finish once its own confirmation is released"))
	assert.Greater(t, callB.Seq, callA.Seq)
}

func TestLateOptedInWriteIsConfirmedWithoutAnyWaiter(t *testing.T) {
	store, rec := savAInstallStore(t)
	chat := savANewChat(t, store)
	gate := newSavAGate()
	t.Cleanup(gate.release)
	rec.handler = func(call savASyncCall, f *os.File) (bool, error) {
		if call.SessionID == chat.ID && call.isTranscript() {
			gate.wait()
		}
		return false, nil
	}

	// A late own write at an opted-in call: nobody waits for it and no tool
	// is joined; it is confirmed in a later round on its own.
	write := savAGo(func() error { return savAAppend(store, TurnWaitsLater, chat.ID, "late tool result", "assistant") })
	savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.isTranscript()
	}, "confirmation of the late opted-in write")
	require.NoError(t, savAWaitResult(t, write, "the late opted-in write must return with no waiter present"))

	gate.release()
	require.NoError(t, savAWaitResult(t, savAGo(func() error {
		return store.WaitSaved(context.Background(), chat.ID)
	}), "the late write must be confirmed in a later round and a later wait must cover it"))

	entries, err := store.ReadTranscript(chat.ID)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "late tool result", entries[0].Content)
}

// ---------------------------------------------------------------------------
// Priority and pages
// ---------------------------------------------------------------------------

func TestWaitingReaderIsServedBeforeAChatWithNoWaiter(t *testing.T) {
	store, rec := savAInstallStore(t)
	chatA := savANewChat(t, store)
	chatB := savANewChat(t, store)
	chatC := savANewChat(t, store)
	setupSeq := rec.count()
	gateC := newSavAGate()
	t.Cleanup(gateC.release)

	var heldOnce sync.Once
	rec.handler = func(call savASyncCall, f *os.File) (bool, error) {
		if call.SessionID == chatC.ID && call.isTranscript() {
			heldOnce.Do(func() { gateC.wait() })
		}
		return false, nil
	}

	writeC := savAGo(func() error { return savAAppend(store, TurnWaitsLater, chatC.ID, "held chat line", "user") })
	callC := savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chatC.ID && c.isTranscript()
	}, "confirmation held for the third chat")
	require.NoError(t, savAWaitResult(t, writeC, "the held chat's opted-in write must return before its confirmation"))

	// Two more chats now have unconfirmed own lines; neither has a waiter.
	require.NoError(t, savAWaitResult(t, savAGo(func() error {
		return savAAppend(store, TurnWaitsLater, chatA.ID, "no waiter line", "user")
	}), "opted-in write to the chat with no waiter"))
	require.NoError(t, savAWaitResult(t, savAGo(func() error {
		return savAAppend(store, TurnWaitsLater, chatB.ID, "waiting reader line", "user")
	}), "opted-in write to the chat with a waiting reader"))

	// Page index work must not be confirmed while chat lines wait unconfirmed.
	for _, c := range rec.snapshot() {
		if c.Seq <= setupSeq {
			continue
		}
		assert.False(t, c.InHistory, "page index work must not run while chat lines are waiting for confirmation (%+v)", c)
	}

	ctxB := &savAObservedContext{ctx: context.Background()}
	waiterB := savAGo(func() error { return store.WaitSaved(ctxB, chatB.ID) })
	ctxB.waitForDone(t, "WaitSaved did not start waiting on the caller's cancellation signal")

	gateC.release()
	require.NoError(t, savAWaitResult(t, waiterB, "the waiting reader must be served once its line is confirmed"))

	callB := savAWaitForCall(t, rec, callC.Seq, func(c savASyncCall) bool {
		return c.SessionID == chatB.ID && c.isTranscript()
	}, "confirmation of the chat with a waiting reader")
	callA := savAWaitForCall(t, rec, callC.Seq, func(c savASyncCall) bool {
		return c.SessionID == chatA.ID && c.isTranscript()
	}, "confirmation of the chat with no waiter")
	assert.Less(t, callB.Seq, callA.Seq,
		"a chat with a waiting reader must be served before a chat with no waiter")
}

// savAObservedContext reports when a waiter first asks for its cancellation
// signal, so a test can tell the waiter is registered before releasing a held
// confirmation.
type savAObservedContext struct {
	ctx      context.Context
	chOnce   sync.Once
	waitCh   chan struct{}
	doneOnce sync.Once
}

func (c *savAObservedContext) channel() chan struct{} {
	c.chOnce.Do(func() { c.waitCh = make(chan struct{}) })
	return c.waitCh
}

func (c *savAObservedContext) waitForDone(t *testing.T, what string) {
	t.Helper()
	timer := time.NewTimer(savAGuard)
	defer timer.Stop()
	select {
	case <-c.channel():
	case <-timer.C:
		t.Fatalf("%s (hang guard, not a latency assertion)", what)
	}
}

func (c *savAObservedContext) Deadline() (time.Time, bool) { return c.ctx.Deadline() }

func (c *savAObservedContext) Done() <-chan struct{} {
	ch := c.channel()
	c.doneOnce.Do(func() { close(ch) })
	return c.ctx.Done()
}

func (c *savAObservedContext) Err() error        { return c.ctx.Err() }
func (c *savAObservedContext) Value(key any) any { return c.ctx.Value(key) }

// ---------------------------------------------------------------------------
// Refusal and the undo
// ---------------------------------------------------------------------------

func TestRefusedConfirmationLatchesChatAndReportsTheSaveErrorWithoutRetry(t *testing.T) {
	store, rec := savAInstallStore(t)
	chat := savANewChat(t, store)
	other := savANewChat(t, store)
	gate := newSavAGate()
	t.Cleanup(gate.release)
	refusal := errors.New("simulated disk refusal")
	var refusedOnce sync.Once
	rec.handler = func(call savASyncCall, f *os.File) (bool, error) {
		if call.SessionID != chat.ID || !call.isTranscript() {
			return false, nil
		}
		refusedOnce.Do(func() {
			gate.wait()
		})
		return true, refusal
	}

	write := savAGo(func() error { return savAAppend(store, TurnWaitsLater, chat.ID, "line on a full disk", "user") })
	call1 := savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.isTranscript()
	}, "confirmation that the disk refuses")
	require.NoError(t, savAWaitResult(t, write, "the opted-in write itself returns before its confirmation"))

	// The turn waiting for this write, started before the refusal is known,
	// must see the error rather than a successful result.
	waiter := savAGo(func() error { return store.WaitSaved(context.Background(), chat.ID) })
	savAStillRunning(t, waiter, "a waiter must not return before the refused confirmation is decided")

	gate.release()
	err := savAWaitResult(t, waiter, "the waiting turn must get an answer once the confirmation is refused")
	require.Error(t, err, "a refused confirmation must not become a successful wait")
	waitText := strings.ToLower(err.Error())
	assert.Contains(t, waitText, "repair", "the save error seen by the waiting turn must tell the person to repair the storage")
	assert.Contains(t, waitText, "restart", "the save error seen by the waiting turn must tell the person to restart Omnipus")

	callsAtRefusal := savATranscriptCalls(rec, chat.ID)
	require.GreaterOrEqual(t, callsAtRefusal, 1)

	// No retry and no later success: a second wait and the next save both
	// error, and the chat's files are not confirmed again.
	require.Error(t, store.WaitSaved(context.Background(), chat.ID),
		"a later wait must still see the refused cut until restart")
	assert.Equal(t, callsAtRefusal, savATranscriptCalls(rec, chat.ID),
		"a refused confirmation must not be retried")

	nextSave := savAGo(func() error { return savAAppend(store, context.Background(), chat.ID, "later line", "user") })
	nextErr := savAWaitResult(t, nextSave, "the next save must return once the chat is latched")
	require.Error(t, nextErr, "the next save after a refusal must see the existing save error, not succeed")
	nextText := strings.ToLower(nextErr.Error())
	assert.Contains(t, nextText, "repair", "the next save's error must tell the person to repair the storage")
	assert.Contains(t, nextText, "restart", "the next save's error must tell the person to restart Omnipus")
	assert.Equal(t, callsAtRefusal, savATranscriptCalls(rec, chat.ID),
		"no more confirmation of the latched chat's files may run")

	// The latch is for this chat only; a healthy chat is unaffected.
	require.NoError(t, savAWaitResult(t, savAGo(func() error {
		return savAAppend(store, context.Background(), other.ID, "healthy other chat", "user")
	}), "a healthy chat must still save"))
	entries, rerr := store.ReadTranscript(other.ID)
	require.NoError(t, rerr)
	require.Len(t, entries, 1)
	assert.Equal(t, "healthy other chat", entries[0].Content)
	_ = call1
}

func TestRefusedSyncDoesNotRunUndoWithASecondConfirmation(t *testing.T) {
	store, rec := savAInstallStore(t)
	chat := savANewChat(t, store)
	refusal := errors.New("simulated disk refusal")
	rec.handler = func(call savASyncCall, f *os.File) (bool, error) {
		if call.SessionID == chat.ID && call.isTranscript() {
			return true, refusal
		}
		return false, nil
	}

	write := savAGo(func() error { return savAAppend(store, context.Background(), chat.ID, "line the disk refused", "user") })
	err := savAWaitResult(t, write, "a strict write must finish when the disk refuses its confirmation")
	require.Error(t, err, "a refused confirmation must fail the write, not report success")
	require.ErrorIs(t, err, refusal, "the refusal cause must reach the caller")
	require.Equal(t, 1, savATranscriptCalls(rec, chat.ID),
		"the undo after a refused confirmation must not run a second confirmation of the file")

	entries, rerr := store.ReadTranscript(chat.ID)
	require.NoError(t, rerr)
	assert.Empty(t, entries, "a refused line must not be readable as a saved entry")
}

// ---------------------------------------------------------------------------
// Midnight, close, waits on missing chats and a canceled wait
// ---------------------------------------------------------------------------

func TestMidnightRolloverConfirmsInOrderAndKeepsOldBytes(t *testing.T) {
	store, rec := savAInstallStore(t)
	chat := savANewChat(t, store)
	day, err := store.backend.store(chat.ID)
	require.NoError(t, err)
	atDay(day, "2026-03-01")
	require.NoError(t, savAAppend(store, context.Background(), chat.ID, "before midnight", "user"))
	beforeRollover := rec.count()

	atDay(day, "2026-03-02")
	write := savAGo(func() error { return savAAppend(store, context.Background(), chat.ID, "after midnight", "assistant") })
	require.NoError(t, savAWaitResult(t, write, "the new-day strict write must finish once confirmed"))

	calls := rec.snapshot()
	require.Greater(t, len(calls), beforeRollover,
		"disk confirmation was never reached for the new-day write")
	problem := savARolloverOrderProblem(calls[beforeRollover:], chat.ID, "2026-03-01", "2026-03-02")
	assert.Empty(t, problem, "midnight rollover order is wrong: %s", problem)

	entries, err := store.ReadTranscript(chat.ID)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, "before midnight", entries[0].Content)
	assert.Equal(t, "after midnight", entries[1].Content)

	rolled, err := os.ReadFile(filepath.Join(store.BaseDir(), chat.ID, "2026-03-01.jsonl"))
	require.NoError(t, err)
	assert.Contains(t, string(rolled), "before midnight")
	active, err := os.ReadFile(filepath.Join(store.BaseDir(), chat.ID, "transcript.jsonl"))
	require.NoError(t, err)
	assert.Contains(t, string(active), "after midnight")
	assert.NotContains(t, string(active), "before midnight")
}

// savARolloverOrderProblem checks the recorded confirmations of a midnight
// rollover: the directory is confirmed after the old day file was rolled and
// before the new day mark is written, and the new day mark is confirmed before
// the first new-day entry. It returns "" when the order is right.
func savARolloverOrderProblem(calls []savASyncCall, sessionID, oldDay, newDay string) string {
	var dirSeq, markSeq, newEntrySeq int
	for _, c := range calls {
		if c.SessionID != sessionID {
			continue
		}
		if dirSeq == 0 && c.IsDir &&
			savAContains(c.Entries, oldDay+".jsonl") &&
			!savAContains(c.Entries, "transcript.jsonl") &&
			c.DayMark == oldDay {
			dirSeq = c.Seq
		}
		if markSeq == 0 && !c.isTranscript() && c.DayMark == newDay {
			markSeq = c.Seq
		}
		if newEntrySeq == 0 && c.isTranscript() && c.DayMark == newDay {
			newEntrySeq = c.Seq
		}
	}
	switch {
	case dirSeq == 0:
		return "the directory was not confirmed after the old day file was rolled"
	case markSeq == 0:
		return "the new day mark was not confirmed"
	case newEntrySeq == 0:
		return "the first new-day entry was not confirmed"
	case markSeq < dirSeq:
		return "the new day mark was confirmed before the directory"
	case newEntrySeq < markSeq:
		return "the first new-day entry was confirmed before the new day mark"
	}
	return ""
}

func TestCloseLogsNotConfirmedWhenAConfirmationIsStillHeld(t *testing.T) {
	store, err := NewUnifiedStore(t.TempDir())
	require.NoError(t, err)
	closed := false
	t.Cleanup(func() {
		if !closed {
			_ = store.Close()
		}
	})
	chat := savANewChat(t, store)
	rec := &savARecorder{baseDir: store.BaseDir(), updated: make(chan struct{})}
	store.SetSyncChatFileForTest(rec.hook)
	gate := newSavAGate()
	t.Cleanup(gate.release)
	rec.handler = func(call savASyncCall, f *os.File) (bool, error) {
		if call.SessionID == chat.ID && call.isTranscript() {
			gate.wait()
		}
		return false, nil
	}

	write := savAGo(func() error { return savAAppend(store, TurnWaitsLater, chat.ID, "line still being confirmed", "user") })
	savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.isTranscript()
	}, "confirmation held while Omnipus closes")
	require.NoError(t, savAWaitResult(t, write, "the opted-in write must return before its confirmation"))

	logPath := filepath.Join(t.TempDir(), "closing.log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)
	capture := &savALogCapture{}
	prev := slog.Default()
	slog.SetDefault(slog.New(capture))
	t.Cleanup(func() { slog.SetDefault(prev) })

	closed = true // the close below runs once; never call it a second time from cleanup
	closeDone := savAGo(func() error { return store.Close() })
	_ = savAWaitResultWithin(t, closeDone, savACloseGuard,
		"closing the store must keep its five-second allowance and not wait forever for a held confirmation")

	assert.True(t, savASawNotConfirmed(capture, logPath),
		"closing with a confirmation still held must log that the save was not confirmed within its allowance")
	assert.False(t, savASawFailedSave(capture, logPath),
		"the shutdown log must say the save was not confirmed, not report a failed save")
}

func TestWaitSavedErrorsForMissingOrDeletedChat(t *testing.T) {
	store := newUnifiedStoreForTest(t)
	require.Error(t, store.WaitSaved(context.Background(), "no-such-chat-id"),
		"waiting on a chat that does not exist must fail, not report success")

	chat := savANewChat(t, store)
	require.NoError(t, store.WaitSaved(context.Background(), chat.ID),
		"a healthy empty chat has nothing to wait for and succeeds at once")
	require.NoError(t, savAAppend(store, context.Background(), chat.ID, "line", "user"))
	require.NoError(t, store.WaitSaved(context.Background(), chat.ID),
		"a healthy confirmed chat succeeds")

	require.NoError(t, store.DeleteSession(chat.ID))
	require.Error(t, store.WaitSaved(context.Background(), chat.ID),
		"waiting on a deleted chat must fail, not report success")
}

func TestCanceledWaitLeavesWithoutCancelingTheWrite(t *testing.T) {
	store, rec := savAInstallStore(t)
	chat := savANewChat(t, store)
	gate := newSavAGate()
	t.Cleanup(gate.release)
	rec.handler = func(call savASyncCall, f *os.File) (bool, error) {
		if call.SessionID == chat.ID && call.isTranscript() {
			gate.wait()
		}
		return false, nil
	}

	write := savAGo(func() error { return savAAppend(store, TurnWaitsLater, chat.ID, "slow line", "user") })
	savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.isTranscript()
	}, "confirmation of the slow write")
	require.NoError(t, savAWaitResult(t, write, "the opted-in write must return before its confirmation"))

	ctx, cancel := context.WithCancel(context.Background())
	waiter := savAGo(func() error { return store.WaitSaved(ctx, chat.ID) })
	savAStillRunning(t, waiter, "the waiter must wait while its cut is unconfirmed")
	cancel()
	err := savAWaitResult(t, waiter, "a canceled wait must leave promptly")
	require.Error(t, err, "a canceled wait must not report success")
	assert.True(t, errors.Is(err, context.Canceled), "a canceled wait returns the caller's cancellation, got %v", err)

	// The worker was not canceled by the caller leaving: the line is still
	// confirmed once the disk answers.
	gate.release()
	require.NoError(t, savAWaitResult(t, savAGo(func() error {
		return store.WaitSaved(context.Background(), chat.ID)
	}), "the write must still be confirmed after the waiting caller left"))
	entries, rerr := store.ReadTranscript(chat.ID)
	require.NoError(t, rerr)
	require.Len(t, entries, 1)
	assert.Equal(t, "slow line", entries[0].Content)
}

// ---------------------------------------------------------------------------
// Log capture for the closing test
// ---------------------------------------------------------------------------

type savALogCapture struct {
	mu      sync.Mutex
	records []savALogRecord
}

type savALogRecord struct {
	Message string
	Attrs   map[string]string
}

func (c *savALogCapture) Enabled(context.Context, slog.Level) bool { return true }

func (c *savALogCapture) Handle(_ context.Context, r slog.Record) error {
	rec := savALogRecord{Message: r.Message, Attrs: map[string]string{}}
	r.Attrs(func(a slog.Attr) bool {
		rec.Attrs[a.Key] = a.Value.String()
		return true
	})
	c.mu.Lock()
	c.records = append(c.records, rec)
	c.mu.Unlock()
	return nil
}

func (c *savALogCapture) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *savALogCapture) WithGroup(string) slog.Handler      { return c }

func (c *savALogCapture) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b strings.Builder
	for _, rec := range c.records {
		b.WriteString(rec.Message)
		for _, v := range rec.Attrs {
			b.WriteString(" ")
			b.WriteString(v)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func savALogFileText(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

func savASawNotConfirmed(capture *savALogCapture, logPath string) bool {
	text := strings.ToLower(capture.text() + "\n" + savALogFileText(logPath))
	return strings.Contains(text, "not confirmed")
}

func savASawFailedSave(capture *savALogCapture, logPath string) bool {
	text := strings.ToLower(capture.text() + "\n" + savALogFileText(logPath))
	return strings.Contains(text, "save failed") || strings.Contains(text, "failed to save")
}

// ---------------------------------------------------------------------------
// Write-only failure and planted-fault instruments
// ---------------------------------------------------------------------------

func TestWriteOnlyFailureWhileStartingADayLeavesNoEntryAndAllowsRetry(t *testing.T) {
	store := newUnifiedStoreForTest(t)
	chat := savANewChat(t, store)
	day, err := store.backend.store(chat.ID)
	require.NoError(t, err)
	atDay(day, "2026-04-01")

	fault := errors.New("simulated disk full")
	restore := fileutil.SetWriteFaultForTest(func(path string, _ []byte) error {
		if filepath.Base(path) == "transcript.day" {
			return fault
		}
		return nil
	})
	err = savAAppend(store, context.Background(), chat.ID, "must not be saved", "user")
	restore()
	require.Error(t, err, "a failed day-mark write must fail the save")
	require.ErrorIs(t, err, fault, "the write failure must reach the caller")

	entries, rerr := store.ReadTranscript(chat.ID)
	require.NoError(t, rerr)
	assert.Empty(t, entries, "a failed save must not leave a readable entry")
	info, statErr := os.Stat(filepath.Join(store.BaseDir(), chat.ID, "transcript.jsonl"))
	if statErr == nil {
		assert.Zero(t, info.Size(), "a failed first save must truncate its unpublished bytes back to the empty pre-append size")
	} else {
		assert.True(t, os.IsNotExist(statErr), "unexpected stat error for the active transcript file: %v", statErr)
	}

	require.NoError(t, savAAppend(store, context.Background(), chat.ID, "saved after the fault cleared", "user"))
	entries, rerr = store.ReadTranscript(chat.ID)
	require.NoError(t, rerr)
	require.Len(t, entries, 1)
	assert.Equal(t, "saved after the fault cleared", entries[0].Content)
}

// TestRolloverOrderCheckNoticesPlantedFault feeds the rollover order check a
// planted faulty copy of the confirmation record, so the check is shown to
// notice each wrong order it is meant to catch.
func TestRolloverOrderCheckNoticesPlantedFault(t *testing.T) {
	right := []savASyncCall{
		{Seq: 1, Base: "transcript.jsonl", SessionID: "chat", DayMark: "2026-03-01"},
		{Seq: 2, IsDir: true, SessionID: "chat", DayMark: "2026-03-01",
			Entries: []string{"2026-03-01.jsonl", "transcript.day"}},
		{Seq: 3, IsDir: true, SessionID: "chat", DayMark: "2026-03-02",
			Entries: []string{"2026-03-01.jsonl", "transcript.day"}},
		{Seq: 4, Base: "transcript.jsonl", SessionID: "chat", DayMark: "2026-03-02"},
	}
	require.Empty(t, savARolloverOrderProblem(right, "chat", "2026-03-01", "2026-03-02"),
		"instrument: a right order must pass")

	newMarkBeforeDirectory := []savASyncCall{
		{Seq: 1, Base: "transcript.jsonl", SessionID: "chat", DayMark: "2026-03-01"},
		{Seq: 2, IsDir: true, SessionID: "chat", DayMark: "2026-03-02",
			Entries: []string{"2026-03-01.jsonl", "transcript.day"}},
		{Seq: 3, IsDir: true, SessionID: "chat", DayMark: "2026-03-02",
			Entries: []string{"2026-03-01.jsonl", "transcript.day"}},
		{Seq: 4, Base: "transcript.jsonl", SessionID: "chat", DayMark: "2026-03-02"},
	}
	assert.NotEmpty(t, savARolloverOrderProblem(newMarkBeforeDirectory, "chat", "2026-03-01", "2026-03-02"),
		"the check must notice a directory confirmed only after the new day mark was already written")

	directoryBeforeRoll := []savASyncCall{
		{Seq: 1, Base: "transcript.jsonl", SessionID: "chat", DayMark: "2026-03-01"},
		{Seq: 2, IsDir: true, SessionID: "chat", DayMark: "2026-03-01",
			Entries: []string{"2026-03-01.jsonl", "transcript.day", "transcript.jsonl"}},
		{Seq: 3, IsDir: true, SessionID: "chat", DayMark: "2026-03-02",
			Entries: []string{"2026-03-01.jsonl", "transcript.day"}},
		{Seq: 4, Base: "transcript.jsonl", SessionID: "chat", DayMark: "2026-03-02"},
	}
	assert.NotEmpty(t, savARolloverOrderProblem(directoryBeforeRoll, "chat", "2026-03-01", "2026-03-02"),
		"the check must notice a directory confirmed while both the old and the active file still exist")

	entryBeforeMark := []savASyncCall{
		{Seq: 1, Base: "transcript.jsonl", SessionID: "chat", DayMark: "2026-03-01"},
		{Seq: 2, IsDir: true, SessionID: "chat", DayMark: "2026-03-01",
			Entries: []string{"2026-03-01.jsonl", "transcript.day"}},
		{Seq: 3, Base: "transcript.jsonl", SessionID: "chat", DayMark: "2026-03-02"},
		{Seq: 4, IsDir: true, SessionID: "chat", DayMark: "2026-03-02",
			Entries: []string{"2026-03-01.jsonl", "transcript.day"}},
	}
	assert.NotEmpty(t, savARolloverOrderProblem(entryBeforeMark, "chat", "2026-03-01", "2026-03-02"),
		"the check must notice the first new-day entry confirmed before the new day mark")
}

// savAClassifyWait watches a call for a short bounded window: "blocked" when
// it is still waiting, "returned" when it came back.
func savAClassifyWait(ch <-chan error, window time.Duration) (string, error) {
	select {
	case err := <-ch:
		return "returned", err
	case <-time.After(window):
		return "blocked", nil
	}
}

// TestHeldConfirmationCheckNoticesABlockedWrite plants the fault in the held
// confirmation itself: this chat's confirmation is held, so a strict write
// must be seen waiting by the same check the early-return tests use.
func TestHeldConfirmationCheckNoticesABlockedWrite(t *testing.T) {
	store, rec := savAInstallStore(t)
	chat := savANewChat(t, store)
	gate := newSavAGate()
	t.Cleanup(gate.release)
	rec.handler = func(call savASyncCall, f *os.File) (bool, error) {
		if call.SessionID == chat.ID && call.isTranscript() {
			gate.wait()
		}
		return false, nil
	}

	write := savAGo(func() error { return savAAppend(store, context.Background(), chat.ID, "waiting line", "user") })
	savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.isTranscript()
	}, "the held confirmation planted for the check")
	verdict, _ := savAClassifyWait(write, savAWindow)
	assert.Equal(t, "blocked", verdict,
		"the check must notice a strict write that is still waiting for its held confirmation")

	gate.release()
	require.NoError(t, savAWaitResult(t, write, "the strict write must finish after the confirmation is released"))
}
