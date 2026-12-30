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
// directory, with a snapshot of what the chat's folder held at that moment
// and, for a file, the bytes the file held when the confirmation was asked
// for. Completed records whether the confirmation call itself has returned.
type savASyncCall struct {
	Seq       int
	Name      string
	Base      string
	IsDir     bool
	SessionID string
	InHistory bool
	DayMark   string
	Entries   []string
	Text      string
	Completed bool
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
	var err error
	if r.handler != nil {
		var handled bool
		if handled, err = r.handler(call, f); handled {
			r.markCompleted(call.Seq)
			return err
		}
	}
	serr := f.Sync()
	if serr != nil {
		if st, statErr := f.Stat(); statErr == nil && st.IsDir() {
			serr = nil // a directory flush is unsupported on some platforms
		}
	}
	r.markCompleted(call.Seq)
	return serr
}

func (r *savARecorder) record(f *os.File) savASyncCall {
	name := f.Name()
	call := savASyncCall{Name: name, Base: filepath.Base(name)}
	if st, err := f.Stat(); err == nil {
		call.IsDir = st.IsDir()
	}
	if !call.IsDir {
		if data, rerr := os.ReadFile(name); rerr == nil {
			call.Text = string(data)
		}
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

func (r *savARecorder) markCompleted(seq int) {
	r.mu.Lock()
	for i := range r.calls {
		if r.calls[i].Seq == seq {
			r.calls[i].Completed = true
			break
		}
	}
	if r.updated != nil {
		close(r.updated)
	}
	r.updated = make(chan struct{})
	r.mu.Unlock()
}

// completed reports whether the confirmation call seq has returned.
func (r *savARecorder) completed(seq int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.calls {
		if c.Seq == seq {
			return c.Completed
		}
	}
	return false
}

// savAWaitCompleted waits until the confirmation call seq itself has returned.
func savAWaitCompleted(t *testing.T, rec *savARecorder, seq int, what string) {
	t.Helper()
	deadline := time.Now().Add(savAGuard)
	for {
		rec.mu.Lock()
		done := false
		for _, c := range rec.calls {
			if c.Seq == seq && c.Completed {
				done = true
			}
		}
		wait := rec.updated
		rec.mu.Unlock()
		if done {
			return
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
	_, err := savAAppendSlot(store, ctx, sessionID, content, role)
	return err
}

// savAAppendSlot writes one ordinary chat+model line to the chat and returns
// the address the store gave the written line.
func savAAppendSlot(store *UnifiedStore, ctx context.Context, sessionID, content, role string) (ModelSlot, error) {
	kind := "user"
	if role == "assistant" {
		kind = "agent"
	}
	slot, _, err := store.AppendModelMessage(ctx, sessionID, ModelAppend{
		Message:        providers.Message{Role: role, Content: content},
		ViewMembership: ViewMembershipBoth,
		Source:         EntrySource{Kind: kind, Principal: "tester"},
		AgentID:        "mia",
	})
	return slot, err
}

type savASlotResult struct {
	slot ModelSlot
	err  error
}

func savAGoSlot(fn func() (ModelSlot, error)) <-chan savASlotResult {
	ch := make(chan savASlotResult, 1)
	go func() {
		s, err := fn()
		ch <- savASlotResult{slot: s, err: err}
	}()
	return ch
}

// savAWaitSlot waits for a write that returns an address and an error.
func savAWaitSlot(t *testing.T, ch <-chan savASlotResult, what string) savASlotResult {
	t.Helper()
	timer := time.NewTimer(savAGuard)
	defer timer.Stop()
	select {
	case res := <-ch:
		return res
	case <-timer.C:
		t.Fatalf("%s: the call did not finish within %s (hang guard, not a latency assertion)", what, savAGuard)
		return savASlotResult{}
	}
}

// savASessionCalls counts every recorded confirmation call belonging to the
// chat's own folder, whatever the file.
func savASessionCalls(rec *savARecorder, sessionID string) int {
	count := 0
	for _, c := range rec.snapshot() {
		if c.SessionID == sessionID {
			count++
		}
	}
	return count
}

// savANegatedBefore reports whether the word occurs preceded by a negation.
// savANegatedBefore reports whether word appears in a clause that negates it,
// so "do not repair" never counts as the required guidance while "could not
// be saved. Please repair" still does.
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

// savAGuidanceProblem checks one message against the spec's save error: it
// must tell the person to repair the storage and restart Omnipus, not negate
// it, and must not leak any of the forbidden strings (paths, raw causes).
func savAGuidanceProblem(msg string, forbidden ...string) string {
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

// savAReturnBeforeConfirmationProblem checks a waiter that returned for a cut
// whose confirmation call had not completed yet.
func savAReturnBeforeConfirmationProblem(call savASyncCall, completedAtReturn bool) string {
	if completedAtReturn {
		if !call.Completed {
			return "the call's completion was not recorded; check the completion ledger itself"
		}
		return ""
	}
	return "the waiter returned before the confirmation of its cut completed"
}

// savAPageBeforeLinesProblem checks confirmation records: page index work
// must not be confirmed while chat line confirmations are still pending.
func savAPageBeforeLinesProblem(calls []savASyncCall, setupSeq, lastLineSeq int) string {
	for _, c := range calls {
		if c.Seq > setupSeq && c.InHistory && c.Seq < lastLineSeq {
			return "page index work was confirmed before the waiting chat lines were confirmed"
		}
	}
	return ""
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

	write1 := savAGoSlot(func() (ModelSlot, error) {
		return savAAppendSlot(store, TurnWaitsLater, chat.ID, "first line", "user")
	})
	call1 := savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.isTranscript()
	}, "confirmation of the first own write")
	res1 := savAWaitSlot(t, write1, "an opted-in own write must return before its confirmation")
	require.NoError(t, res1.err, "the first opted-in own write returns early, not with an error")
	assert.False(t, rec.completed(call1.Seq),
		"the first own write returned while its confirmation call was still held")
	assert.NotEmpty(t, res1.slot.Addr.EntryID, "the early-returning write still reports the address it was given")
	assert.Contains(t, call1.Text, "first line", "the first confirmation confirms the first line")
	assert.NotContains(t, call1.Text, "second line", "the first confirmation must not carry the later line")

	// A waiter started now covers only the first write. Its request is only
	// acted on once the caller's cancellation signal has been asked for.
	ctx1 := &savAObservedContext{ctx: context.Background()}
	waiter1 := savAGo(func() error { return store.WaitSaved(ctx1, chat.ID) })
	ctx1.waitForDone(t, "WaitSaved did not begin waiting for the first cut (seam never reached)")
	savAStillRunning(t, waiter1, "a waiter must not return while the write it captured is unconfirmed")

	// A second own write arrives after that waiter was captured. It returns
	// early and must not extend the earlier waiter's cut.
	write2 := savAGoSlot(func() (ModelSlot, error) {
		return savAAppendSlot(store, TurnWaitsLater, chat.ID, "second line", "assistant")
	})
	res2 := savAWaitSlot(t, write2, "a later opted-in own write must return while an earlier confirmation is held")
	require.NoError(t, res2.err, "the second opted-in own write returns early, not with an error")

	ctx2 := &savAObservedContext{ctx: context.Background()}
	waiter2 := savAGo(func() error { return store.WaitSaved(ctx2, chat.ID) })
	ctx2.waitForDone(t, "WaitSaved did not begin waiting for the second cut (seam never reached)")

	gate1.release()
	savAWaitCompleted(t, rec, call1.Seq, "after releasing the first confirmation")
	require.NoError(t, savAWaitResult(t, waiter1, "the earlier waiter must return once its own fixed cut is confirmed"))
	assert.Empty(t, savAReturnBeforeConfirmationProblem(call1, rec.completed(call1.Seq)),
		"the earlier waiter must return only after its cut's confirmation completed")

	call2 := savAWaitForCall(t, rec, call1.Seq, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.isTranscript()
	}, "confirmation of the second write")
	assert.Contains(t, call2.Text, "first line", "the second confirmation confirms the earlier line too")
	assert.Contains(t, call2.Text, "second line", "the second confirmation confirms the second line")

	// The second confirmation is still held on gate2 here: the earlier
	// waiter already returned without it, and the later waiter still waits.
	savAStillRunning(t, waiter2, "a waiter that covers the second write must wait for its confirmation")
	assert.False(t, rec.completed(call2.Seq), "the second confirmation was still held while the later waiter waited")

	gate2.release()
	savAWaitCompleted(t, rec, call2.Seq, "after releasing the second confirmation")
	require.NoError(t, savAWaitResult(t, waiter2, "the later waiter must return once the second write is confirmed"))
	assert.Empty(t, savAReturnBeforeConfirmationProblem(call2, rec.completed(call2.Seq)),
		"the later waiter must return only after its cut's confirmation completed")
	assert.Greater(t, call2.Seq, call1.Seq)
	assert.Greater(t, res2.slot.Ordinal, res1.slot.Ordinal,
		"the two written lines occupy successive ordered slots")

	// Independent read-back: the reported address of the second line holds
	// that line's content.
	day, err := store.backend.store(chat.ID)
	require.NoError(t, err)
	saved, err := day.ReadAt(res2.slot.Addr)
	require.NoError(t, err, "the address returned while the write was pending resolves to a saved record")
	assert.Equal(t, "second line", saved.Content)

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
	assert.Contains(t, callA.Text, "strict line one")
	savAStillRunning(t, strictA, "a strict write must not return before its own confirmation")

	strictB := savAGo(func() error { return savAAppend(store, context.Background(), chatB.ID, "strict line two", "user") })
	// The second chat's line is written now, without waiting for the first
	// chat's confirmation: its bytes reach its own file while chat A's
	// confirmation is still held. Only its confirmation has to wait.
	savAWaitRawBytes(t, filepath.Join(store.BaseDir(), chatB.ID, "transcript.jsonl"), "strict line two",
		"the other chat's line must be written without waiting for another chat's held confirmation")
	savAStillRunning(t, strictB, "a strict write to another chat must not return before its own confirmation")

	gateA.release()
	savAWaitCompleted(t, rec, callA.Seq, "after releasing the first chat's confirmation")
	require.NoError(t, savAWaitResult(t, strictA, "the first strict write must finish once its confirmation is released"))
	callB := savAWaitForCall(t, rec, callA.Seq, func(c savASyncCall) bool {
		return c.SessionID == chatB.ID && c.isTranscript()
	}, "confirmation of the strict write in the other chat")
	assert.Contains(t, callB.Text, "strict line two", "the other chat's confirmation confirms its own line")
	savAStillRunning(t, strictB, "the other chat's strict write must wait for its own confirmation, not another chat's release")

	gateB.release()
	savAWaitCompleted(t, rec, callB.Seq, "after releasing the other chat's confirmation")
	require.NoError(t, savAWaitResult(t, strictB, "the other chat's strict write must finish once its own confirmation is released"))
	assert.Greater(t, callB.Seq, callA.Seq)

	entriesA, err := store.ReadTranscript(chatA.ID)
	require.NoError(t, err)
	require.Len(t, entriesA, 1)
	assert.Equal(t, "strict line one", entriesA[0].Content)
	entriesB, err := store.ReadTranscript(chatB.ID)
	require.NoError(t, err)
	require.Len(t, entriesB, 1)
	assert.Equal(t, "strict line two", entriesB[0].Content)
}

// savAWaitRawBytes waits until the file at path holds want, without relying on
// the store's reader: the admission of a write is observed in the raw file.
func savAWaitRawBytes(t *testing.T, path, want, what string) {
	t.Helper()
	deadline := time.Now().Add(savAGuard)
	for {
		if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %q never reached %s", what, want, filepath.Base(path))
		}
		time.Sleep(5 * time.Millisecond)
	}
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
	call := savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.isTranscript()
	}, "confirmation of the late opted-in write")
	assert.Contains(t, call.Text, "late tool result")
	require.NoError(t, savAWaitResult(t, write, "the late opted-in write must return with no waiter present"))
	assert.False(t, rec.completed(call.Seq), "the late write returned while its confirmation was still held")

	// A later wait must actually wait for and cover this write: it does not
	// return while the confirmation is held, and its success arrives only
	// after the confirmation call has completed.
	ctx := &savAObservedContext{ctx: context.Background()}
	waiter := savAGo(func() error { return store.WaitSaved(ctx, chat.ID) })
	ctx.waitForDone(t, "WaitSaved did not begin waiting for the late write (seam never reached)")
	savAStillRunning(t, waiter, "WaitSaved must not report success while the late write is unconfirmed")

	gate.release()
	savAWaitCompleted(t, rec, call.Seq, "after releasing the late write's confirmation")
	require.NoError(t, savAWaitResult(t, waiter, "the late write must be confirmed in a later round and a later wait must cover it"))
	assert.Empty(t, savAReturnBeforeConfirmationProblem(call, rec.completed(call.Seq)),
		"WaitSaved must return only after the late write's confirmation completed")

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
	savAWaitCompleted(t, rec, callC.Seq, "after releasing the held chat's confirmation")
	require.NoError(t, savAWaitResult(t, waiterB, "the waiting reader must be served once its line is confirmed"))

	callB := savAWaitForCall(t, rec, callC.Seq, func(c savASyncCall) bool {
		return c.SessionID == chatB.ID && c.isTranscript()
	}, "confirmation of the chat with a waiting reader")
	callA := savAWaitForCall(t, rec, callC.Seq, func(c savASyncCall) bool {
		return c.SessionID == chatA.ID && c.isTranscript()
	}, "confirmation of the chat with no waiter")
	assert.Less(t, callB.Seq, callA.Seq,
		"a chat with a waiting reader must be served before a chat with no waiter")

	lastLine := callB.Seq
	if callA.Seq > lastLine {
		lastLine = callA.Seq
	}
	assert.Empty(t, savAPageBeforeLinesProblem(rec.snapshot(), setupSeq, lastLine),
		"page index work must not be confirmed until every waiting chat line is confirmed")
	assert.Contains(t, callB.Text, "waiting reader line")
	assert.Contains(t, callA.Text, "no waiter line")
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
	assert.Empty(t, savAGuidanceProblem(err.Error(), store.BaseDir(), chat.ID, "simulated"),
		"the save error seen by the waiting turn must tell the person to repair the storage and restart Omnipus, without a path or raw cause: %q", err.Error())

	callsAtRefusal := savATranscriptCalls(rec, chat.ID)
	require.Equal(t, 1, callsAtRefusal,
		"exactly one confirmation of the chat's transcript may have been attempted when the disk refused")
	allFilesAtRefusal := savASessionCalls(rec, chat.ID)

	// No retry and no later success: a second wait and the next save both
	// error, and none of the chat's files is confirmed again.
	require.Error(t, store.WaitSaved(context.Background(), chat.ID),
		"a later wait must still see the refused cut until restart")
	assert.Equal(t, callsAtRefusal, savATranscriptCalls(rec, chat.ID),
		"a refused confirmation must not be retried")
	assert.Equal(t, allFilesAtRefusal, savASessionCalls(rec, chat.ID),
		"no further confirmation of the latched chat's files, whatever the file, may run")

	nextSave := savAGo(func() error { return savAAppend(store, context.Background(), chat.ID, "later line", "user") })
	nextErr := savAWaitResult(t, nextSave, "the next save must return once the chat is latched")
	require.Error(t, nextErr, "the next save after a refusal must see the existing save error, not succeed")
	assert.Empty(t, savAGuidanceProblem(nextErr.Error(), store.BaseDir(), chat.ID, "simulated"),
		"the next save's error must carry the same repair/restart guidance, without a path or raw cause: %q", nextErr.Error())
	assert.Equal(t, callsAtRefusal, savATranscriptCalls(rec, chat.ID),
		"no more confirmation of the latched chat's files may run")
	assert.Equal(t, allFilesAtRefusal, savASessionCalls(rec, chat.ID),
		"no more confirmation of any of the latched chat's files may run after the next save")

	// The latch is for this chat only; a healthy chat is unaffected.
	require.NoError(t, savAWaitResult(t, savAGo(func() error {
		return savAAppend(store, context.Background(), other.ID, "healthy other chat", "user")
	}), "a healthy chat must still save"))
	entries, rerr := store.ReadTranscript(other.ID)
	require.NoError(t, rerr)
	require.Len(t, entries, 1)
	assert.Equal(t, "healthy other chat", entries[0].Content)

	// The latch lasts until restart: a fresh store over the same folder is a
	// restart and accepts a new save for the same chat again.
	restarted, err := NewUnifiedStore(store.BaseDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = restarted.Close() })
	restartRec := &savARecorder{baseDir: restarted.BaseDir(), updated: make(chan struct{})}
	restarted.SetSyncChatFileForTest(restartRec.hook)
	require.NoError(t, savAAppend(restarted, context.Background(), chat.ID, "after restart", "user"),
		"a restart must clear the chat's refused state")
	require.GreaterOrEqual(t, savATranscriptCalls(restartRec, chat.ID), 1,
		"the post-restart save must be confirmed through the store's confirmation path")
	restartEntries, err := restarted.ReadTranscript(chat.ID)
	require.NoError(t, err)
	savedAfter := false
	for _, e := range restartEntries {
		if e.Content == "after restart" {
			savedAfter = true
		}
	}
	assert.True(t, savedAfter, "the save after restart must be readable")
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
	// The refused chat is latched: its refused cut is not reported as saved by
	// a later wait either, until restart.
	require.Error(t, store.WaitSaved(context.Background(), chat.ID),
		"a refused strict write must latch the chat, so waiting on it errors rather than succeeding")
	assert.Equal(t, 1, savATranscriptCalls(rec, chat.ID),
		"the wait after a refusal must not confirm the chat's transcript again")
}

// TestRefusedConfirmationWithNoWaiterReportsOnNextSave covers the case where
// nobody is waiting when the disk refuses: the refusal latches the chat and
// the next save sees the save error with repair/restart guidance.
func TestRefusedConfirmationWithNoWaiterReportsOnNextSave(t *testing.T) {
	store, rec := savAInstallStore(t)
	chat := savANewChat(t, store)
	refusal := errors.New("simulated disk refusal")
	rec.handler = func(call savASyncCall, f *os.File) (bool, error) {
		if call.SessionID == chat.ID && call.isTranscript() {
			return true, refusal
		}
		return false, nil
	}

	require.NoError(t, savAWaitResult(t, savAGo(func() error {
		return savAAppend(store, TurnWaitsLater, chat.ID, "line nobody waits for", "user")
	}), "the opted-in write returns before its confirmation is refused"))
	call := savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.isTranscript()
	}, "the refused confirmation of the unwaited line")
	savAWaitCompleted(t, rec, call.Seq, "after the refused confirmation call returned")
	require.Equal(t, 1, savATranscriptCalls(rec, chat.ID))

	err := savAWaitResult(t, savAGo(func() error {
		return savAAppend(store, context.Background(), chat.ID, "next save", "user")
	}), "the next save after an unwaited refusal must fail")
	require.Error(t, err, "the next save after an unwaited refusal must not succeed")
	assert.Empty(t, savAGuidanceProblem(err.Error(), store.BaseDir(), chat.ID, "simulated"),
		"the next save must carry the repair/restart guidance, without a path or raw cause: %q", err.Error())
	assert.Equal(t, 1, savATranscriptCalls(rec, chat.ID),
		"the latched chat's transcript must not be confirmed again")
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
	first, err := savAAppendSlot(store, context.Background(), chat.ID, "before midnight", "user")
	require.NoError(t, err)
	beforeRollover := rec.count()

	atDay(day, "2026-03-02")
	write := savAGoSlot(func() (ModelSlot, error) {
		return savAAppendSlot(store, context.Background(), chat.ID, "after midnight", "assistant")
	})
	res := savAWaitSlot(t, write, "the new-day strict write must finish once confirmed")
	require.NoError(t, res.err)

	calls := rec.snapshot()
	require.Greater(t, len(calls), beforeRollover,
		"disk confirmation was never reached for the new-day write")
	problem := savARolloverOrderProblem(calls, beforeRollover, chat.ID, "2026-03-01", "2026-03-02", "before midnight", "after midnight")
	assert.Empty(t, problem, "midnight rollover order is wrong: %s", problem)

	// Both reported addresses resolve to their own line, in their own day file.
	recBefore, err := day.ReadAt(first.Addr)
	require.NoError(t, err, "the old-day address resolves after the rollover")
	assert.Equal(t, "before midnight", recBefore.Content)
	assert.Equal(t, "2026-03-01", first.Addr.PartitionKey)
	recAfter, err := day.ReadAt(res.slot.Addr)
	require.NoError(t, err, "the new-day address resolves after the rollover")
	assert.Equal(t, "after midnight", recAfter.Content)
	assert.Equal(t, "2026-03-02", res.slot.Addr.PartitionKey)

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
// rollover: the old day file was confirmed before the rename, the directory is
// confirmed after the old day file was rolled and before the new day mark is
// written, the day mark file itself (holding the new day) is confirmed, and no
// new-day bytes are confirmed before that mark. It returns "" when the order
// is right.
func savARolloverOrderProblem(calls []savASyncCall, sinceSeq int, sessionID, oldDay, newDay, oldText, newText string) string {
	var oldSeq, dirSeq, markSeq, newEntrySeq int
	for _, c := range calls {
		if c.SessionID != sessionID {
			continue
		}
		if c.Seq > sinceSeq {
			if dirSeq == 0 && c.IsDir &&
				savAContains(c.Entries, oldDay+".jsonl") &&
				!savAContains(c.Entries, "transcript.jsonl") &&
				c.DayMark == oldDay {
				dirSeq = c.Seq
			}
			if markSeq == 0 && !c.IsDir && c.Base == "transcript.day" &&
				strings.TrimSpace(c.Text) == newDay && (dirSeq == 0 || c.Seq > dirSeq) {
				markSeq = c.Seq
			}
			if newEntrySeq == 0 && c.isTranscript() && strings.Contains(c.Text, newText) && (markSeq == 0 || c.Seq > markSeq) {
				newEntrySeq = c.Seq
			}
		}
		if oldSeq == 0 && c.isTranscript() && strings.Contains(c.Text, oldText) && !strings.Contains(c.Text, newText) {
			oldSeq = c.Seq
		}
	}
	if newEntrySeq == 0 {
		for _, c := range calls {
			if c.SessionID == sessionID && c.Seq > sinceSeq && c.isTranscript() && strings.Contains(c.Text, newText) {
				return "new-day bytes were confirmed before the new day mark was confirmed"
			}
		}
	}
	switch {
	case oldSeq == 0:
		return "the old day file was not confirmed before the rollover"
	case dirSeq == 0:
		return "the directory was not confirmed after the old day file was rolled"
	case markSeq == 0:
		return "the new day mark file was not confirmed after the directory"
	case newEntrySeq == 0:
		return "the first new-day entry was not confirmed after the new day mark"
	case dirSeq < oldSeq:
		return "the directory was confirmed before the old day file"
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
	call := savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.isTranscript()
	}, "confirmation held while Omnipus closes")
	assert.Contains(t, call.Text, "line still being confirmed")
	require.NoError(t, savAWaitResult(t, write, "the opted-in write must return before its confirmation"))

	logPath := filepath.Join(t.TempDir(), "closing.log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)
	capture := &savALogCapture{}
	prev := slog.Default()
	slog.SetDefault(slog.New(capture))
	t.Cleanup(func() { slog.SetDefault(prev) })

	closed = true // the close below runs once; never call it a second time from cleanup
	callsBeforeClose := savASessionCalls(rec, chat.ID)
	closeStart := time.Now()
	closeDone := savAGo(func() error { return store.Close() })
	_ = savAWaitResultWithin(t, closeDone, savACloseGuard,
		"closing the store must keep its five-second allowance and not wait forever for a held confirmation")
	closeElapsed := time.Since(closeStart)
	assert.Less(t, closeElapsed, 9*time.Second,
		"closing must return within its five-second save allowance (plus slack), took %s", closeElapsed)

	assert.True(t, savASawNotConfirmed(capture, logPath),
		"closing with a confirmation still held must log that the save was not confirmed within its allowance")
	assert.False(t, savASawFailedSave(capture, logPath),
		"the shutdown log must say the save was not confirmed, not report a failed save")
	assert.Equal(t, callsBeforeClose, savASessionCalls(rec, chat.ID),
		"closing must not start another confirmation of the held chat while the held one is still pending")

	// The store kept its worker and its ownership of the held confirmation:
	// releasing the disk lets that same confirmation finish, and the line is
	// on disk afterwards — the close did not discard it or start a new worker.
	gate.release()
	savAWaitCompleted(t, rec, call.Seq, "after releasing the confirmation held during close")
	assert.Equal(t, callsBeforeClose, savASessionCalls(rec, chat.ID),
		"the held confirmation must complete without a replacement confirmation call")

	reopened, err := NewUnifiedStore(store.BaseDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = reopened.Close() })
	entries, err := reopened.ReadTranscript(chat.ID)
	require.NoError(t, err)
	found := false
	for _, e := range entries {
		if e.Content == "line still being confirmed" {
			found = true
		}
	}
	assert.True(t, found, "the line held during close must be saved once its confirmation completes")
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

	// A chat whose real cut is still pending is not answered from a lookup:
	// WaitSaved waits for the held confirmation and only then succeeds.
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
	require.NoError(t, savAWaitResult(t, savAGo(func() error {
		return savAAppend(store, TurnWaitsLater, chat.ID, "pending line", "user")
	}), "the opted-in write returns while its confirmation is held"))
	call := savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.isTranscript()
	}, "confirmation of the pending line")
	ctx := &savAObservedContext{ctx: context.Background()}
	waiter := savAGo(func() error { return store.WaitSaved(ctx, chat.ID) })
	ctx.waitForDone(t, "WaitSaved did not begin waiting for the pending cut (seam never reached)")
	savAStillRunning(t, waiter, "WaitSaved must not return for a chat whose cut is still unconfirmed")

	gate.release()
	savAWaitCompleted(t, rec, call.Seq, "after releasing the pending line's confirmation")
	require.NoError(t, savAWaitResult(t, waiter, "WaitSaved must succeed once the pending cut is confirmed"))
	assert.Empty(t, savAReturnBeforeConfirmationProblem(call, rec.completed(call.Seq)),
		"WaitSaved must return only after the pending cut's confirmation completed")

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
	call := savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.isTranscript()
	}, "confirmation of the slow write")
	require.NoError(t, savAWaitResult(t, write, "the opted-in write must return before its confirmation"))

	ctx, cancel := context.WithCancel(context.Background())
	observed := &savAObservedContext{ctx: ctx}
	waiter := savAGo(func() error { return store.WaitSaved(observed, chat.ID) })
	observed.waitForDone(t, "WaitSaved did not begin waiting for the slow write (seam never reached)")
	savAStillRunning(t, waiter, "the waiter must wait while its cut is unconfirmed")
	cancel()
	err := savAWaitResult(t, waiter, "a canceled wait must leave promptly")
	require.Error(t, err, "a canceled wait must not report success")
	assert.True(t, errors.Is(err, context.Canceled), "a canceled wait returns the caller's cancellation, got %v", err)

	// The worker was not canceled by the caller leaving: the same confirmation
	// call completes once the disk answers, and the line is saved.
	assert.False(t, rec.completed(call.Seq), "the confirmation call was still held when the caller left")
	gate.release()
	savAWaitCompleted(t, rec, call.Seq, "after releasing the slow write's confirmation")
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

// TestRolloverOrderCheckNoticesPlantedFault feeds the rollover order check
// planted copies of a confirmation record, so the check is shown to notice
// each wrong order it means to catch and to accept the right one.
func TestRolloverOrderCheckNoticesPlantedFault(t *testing.T) {
	const (
		oldDay  = "2026-03-01"
		newDay  = "2026-03-02"
		oldText = "before midnight"
		newText = "after midnight"
	)
	right := []savASyncCall{
		{Seq: 1, Base: "transcript.jsonl", SessionID: "chat", DayMark: oldDay, Text: oldText, Completed: true},
		{Seq: 2, IsDir: true, SessionID: "chat", DayMark: oldDay,
			Entries: []string{oldDay + ".jsonl", "transcript.day"}, Completed: true},
		{Seq: 3, Base: "transcript.day", SessionID: "chat", DayMark: newDay, Text: newDay + "\n", Completed: true},
		{Seq: 4, Base: "transcript.jsonl", SessionID: "chat", DayMark: newDay, Text: oldText + newText, Completed: true},
	}
	require.Empty(t, savARolloverOrderProblem(right, 0, "chat", oldDay, newDay, oldText, newText),
		"instrument: a right order must pass")

	markBeforeDirectory := []savASyncCall{
		right[0],
		{Seq: 3, Base: "transcript.day", SessionID: "chat", DayMark: newDay, Text: newDay + "\n", Completed: true},
		{Seq: 2, IsDir: true, SessionID: "chat", DayMark: newDay,
			Entries: []string{oldDay + ".jsonl", "transcript.day"}, Completed: true},
		{Seq: 4, Base: "transcript.jsonl", SessionID: "chat", DayMark: newDay, Text: oldText + newText, Completed: true},
	}
	assert.NotEmpty(t, savARolloverOrderProblem(markBeforeDirectory, 0, "chat", oldDay, newDay, oldText, newText),
		"the check must notice the new day mark confirmed before the directory")

	directoryBeforeRoll := []savASyncCall{
		right[0],
		{Seq: 2, IsDir: true, SessionID: "chat", DayMark: oldDay,
			Entries: []string{oldDay + ".jsonl", "transcript.day", "transcript.jsonl"}, Completed: true},
		right[2], right[3],
	}
	assert.NotEmpty(t, savARolloverOrderProblem(directoryBeforeRoll, 0, "chat", oldDay, newDay, oldText, newText),
		"the check must notice a directory confirmed while both the old and the active file still exist")

	entryBeforeMark := []savASyncCall{
		right[0], right[1],
		{Seq: 3, Base: "transcript.jsonl", SessionID: "chat", DayMark: newDay, Text: oldText + newText, Completed: true},
		{Seq: 4, Base: "transcript.day", SessionID: "chat", DayMark: newDay, Text: newDay + "\n", Completed: true},
	}
	assert.NotEmpty(t, savARolloverOrderProblem(entryBeforeMark, 0, "chat", oldDay, newDay, oldText, newText),
		"the check must notice the first new-day entry confirmed before the new day mark")

	unrelatedMark := []savASyncCall{
		right[0], right[1],
		{Seq: 3, Base: "window.json", SessionID: "chat", DayMark: newDay, Text: newDay, Completed: true},
		right[3],
	}
	assert.NotEmpty(t, savARolloverOrderProblem(unrelatedMark, 0, "chat", oldDay, newDay, oldText, newText),
		"the check must not accept an unrelated file's confirmation as the new day mark")

	noOldSync := []savASyncCall{right[1], right[2], right[3]}
	assert.NotEmpty(t, savARolloverOrderProblem(noOldSync, 0, "chat", oldDay, newDay, oldText, newText),
		"the check must notice the old day file was never confirmed before the rollover")

	newBytesEarly := []savASyncCall{
		right[0], right[1],
		{Seq: 3, Base: "transcript.jsonl", SessionID: "chat", DayMark: oldDay, Text: oldText + newText, Completed: true},
		{Seq: 4, Base: "transcript.day", SessionID: "chat", DayMark: newDay, Text: newDay + "\n", Completed: true},
	}
	assert.NotEmpty(t, savARolloverOrderProblem(newBytesEarly, 0, "chat", oldDay, newDay, oldText, newText),
		"the check must notice new-day bytes confirmed before the new day mark")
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

// TestChecksNoticePlantedFaultsInCopies feeds the helper checks copies that
// hold a planted fault, so each check is shown to notice the wrong state it is
// meant to catch — and to pass the right one.
func TestChecksNoticePlantedFaultsInCopies(t *testing.T) {
	// A save error message check: right wording passes; negated wording, old
	// wording, missing guidance and a leaked path are each rejected.
	good := "The chat could not be saved. Please repair the storage and restart Omnipus."
	require.Empty(t, savAGuidanceProblem(good, "/tmp/private-store", "chat-123", "simulated"),
		"instrument: the right guidance passes")
	assert.NotEmpty(t, savAGuidanceProblem("Do not repair the storage; do not restart Omnipus.", ""),
		"the check must notice guidance that tells the person not to repair or restart")
	assert.NotEmpty(t, savAGuidanceProblem("Sorry, I couldn't save your message — please try again later.", ""),
		"the check must notice the old save wording without repair/restart guidance")
	assert.NotEmpty(t, savAGuidanceProblem("Please repair the storage.", ""),
		"the check must notice a message that does not mention restarting")
	assert.NotEmpty(t, savAGuidanceProblem("repair the storage at /tmp/private-store/chat-123 and restart Omnipus", "/tmp/private-store", "chat-123"),
		"the check must notice a message that leaks a path")

	// A completion-order check: a waiter that returned before its confirmation
	// call completed is noticed; the completed call passes.
	done := savASyncCall{Seq: 7, Completed: true}
	pending := savASyncCall{Seq: 8, Completed: false}
	assert.Empty(t, savAReturnBeforeConfirmationProblem(done, true),
		"instrument: a waiter returning after the confirmation completed passes")
	assert.NotEmpty(t, savAReturnBeforeConfirmationProblem(pending, false),
		"the check must notice a waiter that returned before its confirmation completed")

	// A page-order check: a page confirmation between the pending chat lines
	// is noticed; a page confirmation after all of them passes.
	lines := []savASyncCall{
		{Seq: 11, SessionID: "a", Base: "transcript.jsonl", Text: "one"},
		{Seq: 13, SessionID: "b", Base: "transcript.jsonl", Text: "two"},
	}
	bad := []savASyncCall{
		lines[0],
		{Seq: 12, SessionID: "b", InHistory: true, IsDir: true},
		lines[1],
	}
	assert.NotEmpty(t, savAPageBeforeLinesProblem(bad, 0, 13),
		"the check must notice page index work confirmed while chat lines are still unconfirmed")
	goodPages := []savASyncCall{
		lines[0],
		lines[1],
		{Seq: 14, SessionID: "a", InHistory: true, IsDir: true},
	}
	assert.Empty(t, savAPageBeforeLinesProblem(goodPages, 0, 13),
		"instrument: a page confirmation after every chat line passes")
}
