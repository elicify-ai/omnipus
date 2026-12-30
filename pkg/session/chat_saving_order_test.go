package session

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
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
	Rel       string
	IsDir     bool
	SessionID string
	InHistory bool
	DayMark   string
	Entries   []string
	Text      string
	Completed bool
	Refused   bool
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

func (c savASyncCall) inChatFolder(sessionID string) bool {
	if c.Rel == "" {
		return false
	}
	rel := filepath.Clean(c.Rel)
	return rel == sessionID || filepath.Dir(rel) == sessionID
}

func (c savASyncCall) isChatFolder(sessionID string) bool {
	return c.Rel != "" && filepath.Clean(c.Rel) == sessionID && c.IsDir
}

type savARecorder struct {
	baseDir string

	mu      sync.Mutex
	calls   []savASyncCall
	seq     int
	updated chan struct{}

	// handler runs after the call is recorded. Returning handled=true returns
	// err instead of the real sync; handled=false lets the real sync run after
	// any gating the handler did.
	handler func(savASyncCall, *os.File) (handled bool, err error)
}

// hook follows the seam contract: it records the call, lets the test hold or
// refuse it, and passes a successful call through the real sync. Completion
// is recorded only after the real sync returns nil, and a sync error is
// recorded as a refusal rather than swallowed.
func (r *savARecorder) hook(f *os.File, syncFn func() error) error {
	call := r.record(f)
	handled := false
	var err error
	if r.handler != nil {
		handled, err = r.handler(call, f)
	}
	if handled && err != nil {
		r.markReturned(call.Seq, err)
		return err
	}
	err = syncFn()
	r.markReturned(call.Seq, err)
	return err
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
		call.Rel = filepath.Clean(rel)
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

func (r *savARecorder) markReturned(seq int, err error) {
	r.mu.Lock()
	for i := range r.calls {
		if r.calls[i].Seq == seq {
			r.calls[i].Completed = err == nil
			r.calls[i].Refused = err != nil
			break
		}
	}
	if r.updated != nil {
		close(r.updated)
	}
	r.updated = make(chan struct{})
	r.mu.Unlock()
}

// refusedSeq returns the sequence number of the first confirmation of the
// chat that returned the injected refusal, or 0.
func (r *savARecorder) refusedSeq(sessionID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.calls {
		if c.SessionID == sessionID && c.Refused {
			return c.Seq
		}
	}
	return 0
}

// savAWaitRefusalRecorded waits until the chat's injected refusal has been
// recorded on its confirmation call, and returns that call's sequence number.
func savAWaitRefusalRecorded(t *testing.T, rec *savARecorder, sessionID, what string) int {
	t.Helper()
	deadline := time.Now().Add(savAGuard)
	for {
		if seq := rec.refusedSeq(sessionID); seq != 0 {
			return seq
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: the injected refusal was never recorded on a confirmation call", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// callsOfSession returns every confirmation call recorded for the chat's own
// folder, whatever the file (pages and directories included), in call order.
func (r *savARecorder) callsOfSession(sessionID string) []savASyncCall {
	var out []savASyncCall
	for _, c := range r.snapshot() {
		if c.SessionID == sessionID {
			out = append(out, c)
		}
	}
	return out
}

// callsAfter returns the chat's confirmation calls recorded after seq.
func (r *savARecorder) callsAfter(sessionID string, seq int) []savASyncCall {
	var out []savASyncCall
	for _, c := range r.callsOfSession(sessionID) {
		if c.Seq > seq {
			out = append(out, c)
		}
	}
	return out
}

// savANoCallAfterProblem checks that no confirmation of the chat's files was
// started after the injected refusal (a call that started after it has a
// later sequence number, whether it completed, failed or is still held).
func savANoCallAfterProblem(calls []savASyncCall, sessionID string, refusalSeq int) string {
	if refusalSeq == 0 {
		return "no refused confirmation of the chat was recorded, so the no-retry check has no start"
	}
	for _, c := range calls {
		if c.SessionID != sessionID {
			continue
		}
		if c.Seq > refusalSeq {
			return "a further confirmation of " + c.Base + " ran after the injected refusal"
		}
	}
	return ""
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

// savARequiredConfirmationsProblem checks the confirmations recorded for one
// chat at a boundary instant (a waiter's return or a signal's emission). The
// saving spec requires the cut's archive bytes, its order row and its window
// image to be confirmed before that boundary, in that order. Confirmations of
// later writes are not part of this cut and may still be pending.
func savARequiredConfirmationsProblem(calls []savASyncCall, sessionID, lineText string) string {
	tSeq, rSeq, wSeq, dSeq := 0, 0, 0, 0
	for _, c := range calls {
		if c.SessionID != sessionID || !c.Completed || !c.inChatFolder(sessionID) {
			continue
		}
		if tSeq == 0 && c.isTranscript() && filepath.Dir(filepath.Clean(c.Rel)) == sessionID &&
			strings.Contains(c.Text, lineText) {
			tSeq = c.Seq
		}
		if tSeq != 0 && rSeq == 0 && !c.IsDir && c.Base == "ordinal_rows.log" &&
			filepath.Dir(filepath.Clean(c.Rel)) == sessionID && c.Seq > tSeq {
			rSeq = c.Seq
		}
		if rSeq != 0 && wSeq == 0 && !c.IsDir && strings.HasPrefix(c.Base, ".tmp-") &&
			filepath.Dir(filepath.Clean(c.Rel)) == sessionID && c.Seq > rSeq {
			wSeq = c.Seq
		}
		if wSeq != 0 && dSeq == 0 && c.isChatFolder(sessionID) && c.Seq > wSeq {
			dSeq = c.Seq
		}
	}
	switch {
	case tSeq == 0:
		return "the confirmation of the transcript holding " + strconv.Quote(lineText) + " was not completed at the boundary"
	case rSeq == 0:
		return "the order row confirmation was not completed after the transcript at the boundary"
	case wSeq == 0:
		return "the window confirmation was not completed after the order row at the boundary"
	case dSeq == 0:
		return "the chat folder confirmation was not completed after the window at the boundary"
	}
	return ""
}

// savAWaitReturn is what a WaitSaved call saw when it returned: its result and
// the confirmation record sampled at that exact instant, on the returning
// goroutine, before the test waits for anything else.
type savAWaitReturn struct {
	err  error
	snap []savASyncCall
}

func savAGoWait(store *UnifiedStore, ctx context.Context, chatID string, rec *savARecorder) <-chan savAWaitReturn {
	ch := make(chan savAWaitReturn, 1)
	go func() {
		err := store.WaitSaved(ctx, chatID)
		ch <- savAWaitReturn{err: err, snap: rec.snapshot()}
	}()
	return ch
}

func savAWaitReturnWithin(t *testing.T, ch <-chan savAWaitReturn, within time.Duration, what string) savAWaitReturn {
	t.Helper()
	timer := time.NewTimer(within)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r
	case <-timer.C:
		t.Fatalf("%s: WaitSaved did not return within %s (hang guard, not a latency assertion)", what, within)
		return savAWaitReturn{}
	}
}

func savAClassifyWaitReturn(ch <-chan savAWaitReturn, window time.Duration) (string, savAWaitReturn) {
	select {
	case r := <-ch:
		return "returned", r
	case <-time.After(window):
		return "blocked", savAWaitReturn{}
	}
}

func savAClassifySlotReturn(ch <-chan savASlotReturn, window time.Duration) (string, savASlotReturn) {
	select {
	case r := <-ch:
		return "returned", r
	case <-time.After(window):
		return "blocked", savASlotReturn{}
	}
}

// savASlotReturn is a write that returns an address, with the confirmation
// record sampled at the instant it returned.
type savASlotReturn struct {
	slot ModelSlot
	err  error
	snap []savASyncCall
}

func savAGoSlotSampled(fn func() (ModelSlot, error), rec *savARecorder) <-chan savASlotReturn {
	ch := make(chan savASlotReturn, 1)
	go func() {
		s, err := fn()
		ch <- savASlotReturn{slot: s, err: err, snap: rec.snapshot()}
	}()
	return ch
}

func savAWaitSlotSampled(t *testing.T, ch <-chan savASlotReturn, what string) savASlotReturn {
	t.Helper()
	timer := time.NewTimer(savAGuard)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r
	case <-timer.C:
		t.Fatalf("%s: the call did not finish within %s (hang guard, not a latency assertion)", what, savAGuard)
		return savASlotReturn{}
	}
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
			gate1.wait()
		case 2:
			gate2.wait()
		}
		return false, nil
	}

	day, err := store.backend.store(chat.ID)
	require.NoError(t, err)

	write1 := savAGoSlotSampled(func() (ModelSlot, error) {
		return savAAppendSlot(store, TurnWaitsLater, chat.ID, "first line", "user")
	}, rec)
	call1 := savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.isTranscript()
	}, "confirmation of the first own write")
	res1 := savAWaitSlotSampled(t, write1, "an opted-in own write must return before its confirmation")
	require.NoError(t, res1.err, "the first opted-in own write returns early, not with an error")
	assert.False(t, rec.completed(call1.Seq),
		"the first own write returned while its confirmation call was still held")
	assert.NotEmpty(t, res1.slot.Addr.EntryID, "the early-returning write still reports the address it was given")
	assert.Contains(t, call1.Text, "first line", "the first confirmation confirms the first line")
	assert.NotContains(t, call1.Text, "second line", "the first confirmation must not carry the later line")

	// While the first save is still held, its returned address already
	// resolves to the complete entry (S1: readable at its final address).
	saved1, err := day.ReadAt(res1.slot.Addr)
	require.NoError(t, err, "the address returned while the first save is still held resolves to its saved record")
	assert.Equal(t, "first line", saved1.Content)

	// A waiter started now covers only the first write.
	ctx1 := &savAObservedContext{ctx: context.Background()}
	waiter1 := savAGoWait(store, ctx1, chat.ID, rec)
	ctx1.waitForDone(t, "WaitSaved did not begin waiting for the first cut (seam never reached)")
	verdict1, _ := savAClassifyWaitReturn(waiter1, savAWindow)
	require.Equal(t, "blocked", verdict1, "a waiter must not return while the write it captured is unconfirmed")

	// A second own write arrives after that waiter was captured. It returns
	// early and must not extend the earlier waiter's cut.
	write2 := savAGoSlotSampled(func() (ModelSlot, error) {
		return savAAppendSlot(store, TurnWaitsLater, chat.ID, "second line", "assistant")
	}, rec)
	res2 := savAWaitSlotSampled(t, write2, "a later opted-in own write must return while an earlier confirmation is held")
	require.NoError(t, res2.err, "the second opted-in own write returns early, not with an error")

	// Both returned addresses resolve independently while the save is still
	// held, and a reader sees both complete entries without waiting for it.
	saved2, err := day.ReadAt(res2.slot.Addr)
	require.NoError(t, err, "the address returned while the second save is still held resolves to its saved record")
	assert.Equal(t, "second line", saved2.Content)
	assert.NotEqual(t, res1.slot.Addr.ByteOffset, res2.slot.Addr.ByteOffset, "the two returned addresses are distinct")
	visible, err := store.ReadTranscript(chat.ID)
	require.NoError(t, err, "a reader sees the complete entries while their saves are still held")
	require.Len(t, visible, 2)
	assert.Equal(t, "first line", visible[0].Content)
	assert.Equal(t, "second line", visible[1].Content)

	ctx2 := &savAObservedContext{ctx: context.Background()}
	waiter2 := savAGoWait(store, ctx2, chat.ID, rec)
	ctx2.waitForDone(t, "WaitSaved did not begin waiting for the second cut (seam never reached)")

	gate1.release()
	verdictAfterRelease, resWait1 := savAClassifyWaitReturn(waiter1, savAWindow)
	if verdictAfterRelease != "returned" {
		t.Fatalf("the earlier waiter did not return once its own fixed cut was confirmed while the later write was still held; it followed the later write")
	}
	require.NoError(t, resWait1.err, "the earlier waiter must return without error once its own fixed cut is confirmed")
	assert.Empty(t, savARequiredConfirmationsProblem(resWait1.snap, chat.ID, "first line"),
		"when the earlier waiter returned, the confirmations of its exact cut (transcript, order row and window) must be complete")
	for _, c := range resWait1.snap {
		if c.SessionID == chat.ID && c.Seq > call1.Seq && c.isTranscript() {
			assert.False(t, c.Completed, "the earlier waiter's return must not require the later write's confirmation")
		}
	}

	call2 := savAWaitForCall(t, rec, call1.Seq, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.isTranscript()
	}, "confirmation of the second write")
	assert.Contains(t, call2.Text, "first line", "the second confirmation confirms the earlier line too")
	assert.Contains(t, call2.Text, "second line", "the second confirmation confirms the second line")
	assert.False(t, rec.completed(call2.Seq), "the second confirmation is still held while the later waiter waits")
	verdict2, _ := savAClassifyWaitReturn(waiter2, savAWindow)
	require.Equal(t, "blocked", verdict2, "a waiter that covers the second write must wait for its confirmation")

	gate2.release()
	resWait2 := savAWaitReturnWithin(t, waiter2, savAGuard, "the later waiter must return once the second write is confirmed")
	require.NoError(t, resWait2.err, "the later waiter must return without error once the second write is confirmed")
	assert.Empty(t, savARequiredConfirmationsProblem(resWait2.snap, chat.ID, "second line"),
		"when the later waiter returned, the confirmations of its exact cut (transcript, order row and window) must be complete")
	assert.Greater(t, call2.Seq, call1.Seq)
	assert.Greater(t, res2.slot.Ordinal, res1.slot.Ordinal,
		"the two written lines occupy successive ordered slots")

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

	strictA := savAGoSlotSampled(func() (ModelSlot, error) {
		return savAAppendSlot(store, context.Background(), chatA.ID, "strict line one", "user")
	}, rec)
	callA := savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chatA.ID && c.isTranscript()
	}, "confirmation of the strict write in the first chat")
	assert.Contains(t, callA.Text, "strict line one")
	verdictA, _ := savAClassifySlotReturn(strictA, savAWindow)
	require.Equal(t, "blocked", verdictA, "a strict write must not return before its own confirmation")

	strictB := savAGoSlotSampled(func() (ModelSlot, error) {
		return savAAppendSlot(store, context.Background(), chatB.ID, "strict line two", "user")
	}, rec)
	// The second chat's line is written now, without waiting for the first
	// chat's confirmation: its bytes reach its own file while chat A's
	// confirmation is still held. Only its confirmation has to wait.
	savAWaitRawBytes(t, filepath.Join(store.BaseDir(), chatB.ID, "transcript.jsonl"), "strict line two",
		"the other chat's line must be written without waiting for another chat's held confirmation")
	verdictB, _ := savAClassifySlotReturn(strictB, savAWindow)
	require.Equal(t, "blocked", verdictB, "a strict write to another chat must not return before its own confirmation")

	gateA.release()
	savAWaitCompleted(t, rec, callA.Seq, "after releasing the first chat's confirmation")
	resA := savAWaitSlotSampled(t, strictA, "the first strict write must finish once its confirmation is released")
	require.NoError(t, resA.err)
	assert.Empty(t, savARequiredConfirmationsProblem(resA.snap, chatA.ID, "strict line one"),
		"a strict write must return only after the confirmations of its cut (transcript, order row and window) are complete")
	callB := savAWaitForCall(t, rec, callA.Seq, func(c savASyncCall) bool {
		return c.SessionID == chatB.ID && c.isTranscript()
	}, "confirmation of the strict write in the other chat")
	assert.Contains(t, callB.Text, "strict line two", "the other chat's confirmation confirms its own line")
	verdictBAfterRelease, _ := savAClassifySlotReturn(strictB, savAWindow)
	require.Equal(t, "blocked", verdictBAfterRelease,
		"the other chat's strict write must wait for its own confirmation, not another chat's release")

	gateB.release()
	savAWaitCompleted(t, rec, callB.Seq, "after releasing the other chat's confirmation")
	resB := savAWaitSlotSampled(t, strictB, "the other chat's strict write must finish once its own confirmation is released")
	require.NoError(t, resB.err)
	assert.Empty(t, savARequiredConfirmationsProblem(resB.snap, chatB.ID, "strict line two"),
		"the other chat's strict write must return only after the confirmations of its cut are complete")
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
	// after the confirmations of its cut have completed.
	ctx := &savAObservedContext{ctx: context.Background()}
	waiter := savAGoWait(store, ctx, chat.ID, rec)
	ctx.waitForDone(t, "WaitSaved did not begin waiting for the late write (seam never reached)")
	verdict, _ := savAClassifyWaitReturn(waiter, savAWindow)
	require.Equal(t, "blocked", verdict, "WaitSaved must not report success while the late write is unconfirmed")

	gate.release()
	savAWaitCompleted(t, rec, call.Seq, "after releasing the late write's confirmation")
	res := savAWaitReturnWithin(t, waiter, savAGuard,
		"the late write must be confirmed in a later round and a later wait must cover it")
	require.NoError(t, res.err)
	assert.Empty(t, savARequiredConfirmationsProblem(res.snap, chat.ID, "late tool result"),
		"when WaitSaved returned, the confirmations of the late write's cut (transcript, order row and window) must be complete")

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
	waiterB := savAGoWait(store, ctxB, chatB.ID, rec)
	ctxB.waitForDone(t, "WaitSaved did not start waiting on the caller's cancellation signal")

	gateC.release()
	savAWaitCompleted(t, rec, callC.Seq, "after releasing the held chat's confirmation")
	resB := savAWaitReturnWithin(t, waiterB, savAGuard, "the waiting reader must be served once its line is confirmed")
	require.NoError(t, resB.err, "the waiting reader must be served once its line is confirmed")
	assert.Empty(t, savARequiredConfirmationsProblem(resB.snap, chatB.ID, "waiting reader line"),
		"when the waiting reader's WaitSaved returned, the confirmations of its exact cut (transcript, order row and window) must be complete")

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

	refusedSeq := rec.refusedSeq(chat.ID)
	require.NotZero(t, refusedSeq, "the injected refusal must be recorded on the chat's transcript confirmation")
	require.Equal(t, 1, savATranscriptCalls(rec, chat.ID),
		"exactly one confirmation of the chat's transcript may have been attempted when the disk refused")
	assert.Empty(t, savANoCallAfterProblem(rec.callsOfSession(chat.ID), chat.ID, refusedSeq),
		"from the injected refusal on, no further confirmation of any of the chat's files (page, order row or clean-up included) may run")

	// No retry and no later success: a second wait and the next save both
	// error, and none of the chat's files is confirmed again.
	require.Error(t, store.WaitSaved(context.Background(), chat.ID),
		"a later wait must still see the refused cut until restart")
	assert.Empty(t, rec.callsAfter(chat.ID, refusedSeq),
		"a refused confirmation must not be retried, by a later wait or by any of the chat's files")
	assert.Empty(t, savANoCallAfterProblem(rec.callsOfSession(chat.ID), chat.ID, refusedSeq),
		"no further confirmation of the latched chat's files, whatever the file, may run")

	nextSave := savAGo(func() error { return savAAppend(store, context.Background(), chat.ID, "later line", "user") })
	nextErr := savAWaitResult(t, nextSave, "the next save must return once the chat is latched")
	require.Error(t, nextErr, "the next save after a refusal must see the existing save error, not succeed")
	assert.Empty(t, savAGuidanceProblem(nextErr.Error(), store.BaseDir(), chat.ID, "simulated"),
		"the next save's error must carry the same repair/restart guidance, without a path or raw cause: %q", nextErr.Error())
	assert.Empty(t, rec.callsAfter(chat.ID, refusedSeq),
		"no more confirmation of any of the latched chat's files, whatever the file, may run after the next save")
	assert.Empty(t, savANoCallAfterProblem(rec.callsOfSession(chat.ID), chat.ID, refusedSeq),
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
	refusedSeq := rec.refusedSeq(chat.ID)
	require.NotZero(t, refusedSeq, "the injected refusal must be recorded on the chat's confirmation")
	assert.Empty(t, savANoCallAfterProblem(rec.callsOfSession(chat.ID), chat.ID, refusedSeq),
		"from the injected refusal on, no further confirmation of any of the chat's files may run")
	// The refused chat is latched: its refused cut is not reported as saved by
	// a later wait either, until restart.
	require.Error(t, store.WaitSaved(context.Background(), chat.ID),
		"a refused strict write must latch the chat, so waiting on it errors rather than succeeding")
	assert.Equal(t, 1, savATranscriptCalls(rec, chat.ID),
		"the wait after a refusal must not confirm the chat's transcript again")
	assert.Empty(t, rec.callsAfter(chat.ID, refusedSeq),
		"the wait after a refusal must not confirm any of the chat's files again")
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
	refusedSeq := savAWaitRefusalRecorded(t, rec, chat.ID, "after the refused confirmation call returned")
	assert.Equal(t, call.Seq, refusedSeq, "the refused call is the chat's first confirmation")
	require.Equal(t, 1, savATranscriptCalls(rec, chat.ID))

	err := savAWaitResult(t, savAGo(func() error {
		return savAAppend(store, context.Background(), chat.ID, "next save", "user")
	}), "the next save after an unwaited refusal must fail")
	require.Error(t, err, "the next save after an unwaited refusal must not succeed")
	assert.Empty(t, savAGuidanceProblem(err.Error(), store.BaseDir(), chat.ID, "simulated"),
		"the next save must carry the repair/restart guidance, without a path or raw cause: %q", err.Error())
	assert.Equal(t, 1, savATranscriptCalls(rec, chat.ID),
		"the latched chat's transcript must not be confirmed again")
	assert.Empty(t, rec.callsAfter(chat.ID, refusedSeq),
		"from the injected refusal on, no further confirmation of any of the chat's files may run")
	assert.Empty(t, savANoCallAfterProblem(rec.callsOfSession(chat.ID), chat.ID, refusedSeq),
		"from the injected refusal on, no further confirmation of any of the chat's files may run")
}

// TestRefusedOrderRowStopsAllFurtherConfirmationsOfTheChat refuses the order
// row confirmation after the transcript bytes were confirmed: the window,
// the directory and any clean-up or page work of the chat must not be
// confirmed afterwards.
func TestRefusedOrderRowStopsAllFurtherConfirmationsOfTheChat(t *testing.T) {
	store, rec := savAInstallStore(t)
	chat := savANewChat(t, store)
	refusal := errors.New("simulated order row refusal")
	rec.handler = func(call savASyncCall, f *os.File) (bool, error) {
		if call.SessionID == chat.ID && !call.IsDir && call.Base == "ordinal_rows.log" {
			return true, refusal
		}
		return false, nil
	}

	err := savAAppend(store, context.Background(), chat.ID, "line whose order row is refused", "user")
	require.Error(t, err, "a refused order row confirmation must fail the strict write, not report success")
	assert.Empty(t, savAGuidanceProblem(err.Error(), store.BaseDir(), chat.ID, "simulated"),
		"the refusal must reach the caller with repair/restart guidance: %q", err.Error())
	rowsCall := savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && !c.IsDir && c.Base == "ordinal_rows.log"
	}, "order row confirmation")
	refusedSeq := rec.refusedSeq(chat.ID)
	require.Equal(t, rowsCall.Seq, refusedSeq, "the refused call must be the order row confirmation")
	assert.Empty(t, savANoCallAfterProblem(rec.callsOfSession(chat.ID), chat.ID, refusedSeq),
		"after the refused order row no window, directory, page or clean-up confirmation of the chat may run")

	require.Error(t, store.WaitSaved(context.Background(), chat.ID),
		"a refused order row must latch the chat, so waiting on it errors")
	assert.Empty(t, rec.callsAfter(chat.ID, refusedSeq),
		"the wait after a refused order row must not confirm any of the chat's files again")

	other := savANewChat(t, store)
	require.NoError(t, savAAppend(store, context.Background(), other.ID, "healthy sibling", "user"))
	assert.Empty(t, rec.callsAfter(chat.ID, refusedSeq),
		"a healthy sibling's save must not confirm any of the latched chat's files")
}

// TestRefusedPageConfirmationLatchesChatWithoutLaterConfirmations refuses a
// page index confirmation after the chat's cut was confirmed: the page
// refusal latches the chat, and no later confirmation of the chat's files
// (a retry, clean-up or another page) may run.
func TestRefusedPageConfirmationLatchesChatWithoutLaterConfirmations(t *testing.T) {
	store, rec := savAInstallStore(t)
	chat := savANewChat(t, store)
	refusal := errors.New("simulated page disk refusal")
	rec.handler = func(call savASyncCall, f *os.File) (bool, error) {
		if call.SessionID == chat.ID && call.InHistory {
			return true, refusal
		}
		return false, nil
	}

	require.NoError(t, savAAppend(store, context.Background(), chat.ID, "line before the page refusal", "user"))
	pageCall := savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.InHistory
	}, "page index confirmation")
	refusedSeq := rec.refusedSeq(chat.ID)
	require.Equal(t, pageCall.Seq, refusedSeq, "the refused call must be the page index confirmation")
	assert.Empty(t, savANoCallAfterProblem(rec.callsOfSession(chat.ID), chat.ID, refusedSeq),
		"from the refused page confirmation on, no further confirmation of any of the chat's files may run")

	err := store.WaitSaved(context.Background(), chat.ID)
	require.Error(t, err, "a refused page confirmation latches the chat, so a later wait must not report success")
	assert.Empty(t, savAGuidanceProblem(err.Error(), store.BaseDir(), chat.ID, "simulated"),
		"the page refusal must surface the repair/restart guidance, without a path or raw cause: %q", err.Error())
	assert.Empty(t, rec.callsAfter(chat.ID, refusedSeq),
		"no retry or clean-up confirmation of the chat's files may run after a refused page confirmation")

	nextErr := savAWaitResult(t, savAGo(func() error {
		return savAAppend(store, context.Background(), chat.ID, "line after the page refusal", "user")
	}), "the next save after a page refusal must fail")
	require.Error(t, nextErr, "the next save after a page refusal must not succeed")
	assert.Empty(t, savAGuidanceProblem(nextErr.Error(), store.BaseDir(), chat.ID, "simulated"),
		"the next save after a page refusal must carry the repair/restart guidance: %q", nextErr.Error())
	assert.Empty(t, rec.callsAfter(chat.ID, refusedSeq),
		"no further confirmation of any of the chat's files may run after the next save")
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

	// The old-day line is confirmed at an opted-in call, and that confirmation
	// is held here: the old line is really not confirmed yet when midnight
	// passes and a new-day line is written.
	gate := newSavAGate()
	t.Cleanup(gate.release)
	var holdOld sync.Once
	rec.handler = func(call savASyncCall, f *os.File) (bool, error) {
		if call.SessionID == chat.ID && call.isTranscript() &&
			strings.Contains(call.Text, "before midnight") && !strings.Contains(call.Text, "after midnight") {
			holdOld.Do(func() { gate.wait() })
		}
		return false, nil
	}

	writeOld := savAGoSlotSampled(func() (ModelSlot, error) {
		return savAAppendSlot(store, TurnWaitsLater, chat.ID, "before midnight", "user")
	}, rec)
	oldCall := savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.isTranscript() && strings.Contains(c.Text, "before midnight")
	}, "confirmation of the old-day line (held across midnight)")
	resOld := savAWaitSlotSampled(t, writeOld, "the opted-in old-day write must return before its confirmation")
	require.NoError(t, resOld.err)
	require.False(t, rec.completed(oldCall.Seq), "the old-day confirmation is held, so the old line is really not confirmed")

	atDay(day, "2026-03-02")
	writeNew := savAGoSlotSampled(func() (ModelSlot, error) {
		return savAAppendSlot(store, context.Background(), chat.ID, "after midnight", "assistant")
	}, rec)
	verdictNew, _ := savAClassifySlotReturn(writeNew, savAWindow)
	require.Equal(t, "blocked", verdictNew,
		"the new-day strict write must wait: the rollover cannot complete while the old line is unconfirmed")

	// At this step nothing of the rollover may be confirmed or renamed yet:
	// the old line is still the open cut, and the spec confirms everything
	// open before the rename.
	assert.False(t, rec.completed(oldCall.Seq), "the old-day confirmation is still held")
	if _, statErr := os.Stat(filepath.Join(store.BaseDir(), chat.ID, "2026-03-01.jsonl")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("the old day file was rolled while the old line was still unconfirmed (stat error: %v)", statErr)
	}
	activeBefore, readErr := os.ReadFile(filepath.Join(store.BaseDir(), chat.ID, "transcript.jsonl"))
	require.NoError(t, readErr)
	assert.Contains(t, string(activeBefore), "before midnight", "the old line stays in the active file while it is unconfirmed")
	assert.NotContains(t, string(activeBefore), "after midnight", "no new-day bytes reach the active file before the old line is confirmed")
	for _, c := range rec.snapshot() {
		if c.SessionID != chat.ID || c.Seq <= oldCall.Seq {
			continue
		}
		assert.False(t, c.isTranscript() && strings.Contains(c.Text, "after midnight"),
			"new-day bytes were confirmed while the old line was unconfirmed (%+v)", c)
		assert.False(t, !c.IsDir && strings.HasPrefix(c.Base, ".tmp-") && strings.TrimSpace(c.Text) == "2026-03-02",
			"the new day mark was confirmed while the old line was unconfirmed (%+v)", c)
	}

	gate.release()
	savAWaitCompleted(t, rec, oldCall.Seq, "after releasing the old-day confirmation")
	resNew := savAWaitSlotSampled(t, writeNew, "the new-day strict write must finish once the overall order completes")
	require.NoError(t, resNew.err)

	calls := rec.snapshot()
	require.Greater(t, len(calls), oldCall.Seq, "disk confirmation was never reached for the new-day write")
	problem := savARolloverOrderProblem(calls, 0, chat.ID, "2026-03-01", "2026-03-02", "before midnight", "after midnight")
	assert.Empty(t, problem, "midnight rollover order is wrong: %s", problem)

	// Both reported addresses resolve to their own line, in their own day file.
	recBefore, err := day.ReadAt(resOld.slot.Addr)
	require.NoError(t, err, "the old-day address resolves after the rollover")
	assert.Equal(t, "before midnight", recBefore.Content)
	assert.Equal(t, "2026-03-01", resOld.slot.Addr.PartitionKey)
	recAfter, err := day.ReadAt(resNew.slot.Addr)
	require.NoError(t, err, "the new-day address resolves after the rollover")
	assert.Equal(t, "after midnight", recAfter.Content)
	assert.Equal(t, "2026-03-02", resNew.slot.Addr.PartitionKey)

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
// rollover against the spec order: confirm everything open (the old line's
// transcript, order row and window) → rename → confirm directory → write and
// confirm the new day mark (its temp file before replacement, then the
// directory) → write the first new-day entry in its normal mode. The earliest
// new-day transcript confirmation must come after the mark's directory
// confirmation, so an early wrong call followed by a right one is still
// noticed. It returns "" when the order is right.
func savARolloverOrderProblem(calls []savASyncCall, sinceSeq int, sessionID, oldDay, newDay, oldText, newText string) string {
	var oldSeq, oldRowsSeq, oldWindowSeq, rollDirSeq, markSeq, markDirSeq, newEntrySeq int
	for _, c := range calls {
		if c.SessionID != sessionID {
			continue
		}
		if oldSeq == 0 && c.Completed && c.isTranscript() &&
			strings.Contains(c.Text, oldText) && !strings.Contains(c.Text, newText) {
			oldSeq = c.Seq
		}
	}
	if oldSeq != 0 {
		for _, c := range calls {
			if c.SessionID != sessionID || !c.Completed || c.Seq <= oldSeq {
				continue
			}
			if oldRowsSeq == 0 && !c.IsDir && c.Base == "ordinal_rows.log" {
				oldRowsSeq = c.Seq
			}
			if oldRowsSeq != 0 && oldWindowSeq == 0 && !c.IsDir && c.Seq > oldRowsSeq &&
				(strings.HasPrefix(c.Base, ".tmp-") || c.Base == "backend_meta.json") {
				oldWindowSeq = c.Seq
			}
		}
	}
	for _, c := range calls {
		if c.SessionID != sessionID || !c.Completed || c.Seq <= sinceSeq {
			continue
		}
		if rollDirSeq == 0 && c.IsDir &&
			savAContains(c.Entries, oldDay+".jsonl") &&
			!savAContains(c.Entries, "transcript.jsonl") &&
			c.DayMark == oldDay {
			rollDirSeq = c.Seq
		}
	}
	if rollDirSeq != 0 {
		for _, c := range calls {
			if c.SessionID != sessionID || !c.Completed || c.Seq <= sinceSeq || c.Seq <= rollDirSeq {
				continue
			}
			if markSeq == 0 && !c.IsDir && strings.HasPrefix(c.Base, ".tmp-") && strings.TrimSpace(c.Text) == newDay {
				markSeq = c.Seq
				break
			}
		}
	}
	if markSeq != 0 {
		for _, c := range calls {
			if c.SessionID != sessionID || !c.Completed || c.Seq <= sinceSeq || c.Seq <= markSeq {
				continue
			}
			if markDirSeq == 0 && c.IsDir && c.DayMark == newDay &&
				savAContains(c.Entries, "transcript.day") &&
				!savAContains(c.Entries, "transcript.jsonl") {
				markDirSeq = c.Seq
				break
			}
		}
	}
	for _, c := range calls {
		if c.SessionID == sessionID && c.Completed && c.Seq > sinceSeq && c.isTranscript() && strings.Contains(c.Text, newText) {
			if newEntrySeq == 0 || c.Seq < newEntrySeq {
				newEntrySeq = c.Seq
			}
		}
	}
	switch {
	case oldSeq == 0:
		return "the old day file was not confirmed before the rollover"
	case oldRowsSeq == 0:
		return "the old line's order row was not confirmed before the rollover"
	case oldWindowSeq == 0:
		return "the old line's window was not confirmed before the rollover"
	case rollDirSeq == 0:
		return "the directory was not confirmed after the old day file was rolled"
	case rollDirSeq < oldSeq:
		return "the directory was confirmed before the old day file"
	case rollDirSeq < oldRowsSeq:
		return "the directory was confirmed before the old line's order row"
	case rollDirSeq < oldWindowSeq:
		return "the directory was confirmed before the old line's window"
	case markSeq == 0:
		return "the new day mark was not confirmed after the directory"
	case markDirSeq == 0:
		return "the directory was not confirmed after the new day mark replaced the old one"
	case newEntrySeq == 0:
		return "the first new-day entry was not confirmed after the new day mark"
	case newEntrySeq < markDirSeq:
		return "new-day bytes were confirmed before the new day mark was confirmed"
	}
	return ""
}

// savAOpenStoreAfterRelease opens a fresh store on the folder once the first
// store has actually let go of it; a compliant store may refuse the open for a
// short moment while the first owner finishes releasing.
func savAOpenStoreAfterRelease(t *testing.T, baseDir string, within time.Duration, what string) *UnifiedStore {
	t.Helper()
	deadline := time.Now().Add(within)
	var lastErr error
	for {
		s, err := NewUnifiedStore(baseDir)
		if err == nil {
			return s
		}
		lastErr = err
		if time.Now().After(deadline) {
			t.Fatalf("%s: %v", what, lastErr)
		}
		time.Sleep(10 * time.Millisecond)
	}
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
	closeErr := savAWaitResultWithin(t, closeDone, savACloseGuard,
		"closing the store must keep its five-second allowance and not wait forever for a held confirmation")
	closeElapsed := time.Since(closeStart)
	assert.Less(t, closeElapsed, 9*time.Second,
		"closing must return within its five-second save allowance (plus slack), took %s", closeElapsed)
	assert.NoError(t, closeErr,
		"a save still unconfirmed at shutdown is not a failed save: Close logs 'not confirmed' and returns no save failure")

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
	// The held transcript confirmation must finish as this same call. The same
	// cut may then confirm its remaining parts (the chat-folder names and the
	// order rows) in chatSaver.confirm; a replacement transcript confirmation
	// would be a second transcript call of this chat.
	transcriptCalls := 0
	for _, c := range rec.callsOfSession(chat.ID) {
		if c.isTranscript() {
			transcriptCalls++
		}
	}
	assert.Equal(t, 1, transcriptCalls,
		"the held confirmation must complete without a replacement transcript confirmation call")

	reopened := savAOpenStoreAfterRelease(t, store.BaseDir(), savAGuard,
		"after the first store released its worker the folder must open again")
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

// TestSecondStoreDoesNotGetTheFolderWhileTheFirstStillHoldsAHeldConfirmation:
// Close returns on its five-second allowance while the worker still owns a
// held confirmation, so the first store still holds the folder and must not
// report Closed; a shared-store registry must not replace it before that.
// Once the held confirmation completes and the first store reports Closed, a
// fresh store opens the folder and reads the saved line.
func TestSecondStoreDoesNotGetTheFolderWhileTheFirstStillHoldsAHeldConfirmation(t *testing.T) {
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

	write := savAGo(func() error {
		return savAAppend(store, TurnWaitsLater, chat.ID, "line still being confirmed", "user")
	})
	call := savAWaitForCall(t, rec, 0, func(c savASyncCall) bool {
		return c.SessionID == chat.ID && c.isTranscript()
	}, "confirmation held while the first store owns the folder")
	require.NoError(t, savAWaitResult(t, write, "the opted-in write must return before its confirmation"))
	require.False(t, rec.completed(call.Seq), "the confirmation is held")

	closed = true
	closeDone := savAGo(func() error { return store.Close() })
	closeErr := savAWaitResultWithin(t, closeDone, savACloseGuard,
		"closing the store must return once its allowance expires, not wait forever")
	require.NoError(t, closeErr, "a held confirmation at shutdown is not a failed save")

	// The first store returned from Close but its worker still owns the held
	// confirmation. Closed must stay false so a shared-store registry cannot
	// replace this store with a second worker over the still-owned folder.
	require.False(t, rec.completed(call.Seq), "the confirmation is still held after Close returned")
	require.False(t, store.Closed(),
		"a store whose worker still holds a confirmation must report not Closed, so it is not replaced before its worker returns")

	gate.release()
	savAWaitCompleted(t, rec, call.Seq, "after releasing the confirmation held during close")
	deadline := time.Now().Add(savAGuard)
	for !store.Closed() {
		if time.Now().After(deadline) {
			t.Fatalf("the first store never reported Closed after its held confirmation completed")
		}
		time.Sleep(savAWindow / 10)
	}
	reopened := savAOpenStoreAfterRelease(t, store.BaseDir(), savAGuard,
		"after the first store released the folder a fresh store must open it")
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
	waiter := savAGoWait(store, ctx, chat.ID, rec)
	ctx.waitForDone(t, "WaitSaved did not begin waiting for the pending cut (seam never reached)")
	verdict, _ := savAClassifyWaitReturn(waiter, savAWindow)
	require.Equal(t, "blocked", verdict, "WaitSaved must not return for a chat whose cut is still unconfirmed")

	gate.release()
	savAWaitCompleted(t, rec, call.Seq, "after releasing the pending line's confirmation")
	res := savAWaitReturnWithin(t, waiter, savAGuard, "WaitSaved must succeed once the pending cut is confirmed")
	require.NoError(t, res.err)
	assert.Empty(t, savARequiredConfirmationsProblem(res.snap, chat.ID, "pending line"),
		"when WaitSaved returned, the confirmations of the pending cut (transcript, order row and window) must be complete")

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
		assert.True(t, errors.Is(statErr, os.ErrNotExist), "unexpected stat error for the active transcript file: %v", statErr)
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
	oldTranscript := savASyncCall{Seq: 1, Base: "transcript.jsonl", SessionID: "chat", DayMark: oldDay, Text: oldText, Completed: true}
	oldRows := savASyncCall{Seq: 2, Base: "ordinal_rows.log", SessionID: "chat", DayMark: oldDay, Text: "row one", Completed: true}
	oldWindow := savASyncCall{Seq: 3, Base: ".tmp-window", SessionID: "chat", DayMark: oldDay, Text: "window image", Completed: true}
	rollDir := savASyncCall{Seq: 4, IsDir: true, SessionID: "chat", DayMark: oldDay,
		Entries: []string{oldDay + ".jsonl", "transcript.day"}, Completed: true}
	markTemp := savASyncCall{Seq: 5, Base: ".tmp-mark", SessionID: "chat", DayMark: oldDay, Text: newDay + "\n", Completed: true}
	markDir := savASyncCall{Seq: 6, IsDir: true, SessionID: "chat", DayMark: newDay,
		Entries: []string{oldDay + ".jsonl", "transcript.day"}, Completed: true}
	newTranscript := savASyncCall{Seq: 7, Base: "transcript.jsonl", SessionID: "chat", DayMark: newDay, Text: newText, Completed: true}

	right := []savASyncCall{oldTranscript, oldRows, oldWindow, rollDir, markTemp, markDir, newTranscript}
	require.Empty(t, savARolloverOrderProblem(right, 0, "chat", oldDay, newDay, oldText, newText),
		"instrument: a right order must pass")

	markBeforeDirectory := []savASyncCall{
		oldTranscript, oldRows, oldWindow,
		{Seq: 4, Base: ".tmp-mark", SessionID: "chat", DayMark: oldDay, Text: newDay + "\n", Completed: true},
		{Seq: 5, IsDir: true, SessionID: "chat", DayMark: oldDay,
			Entries: []string{oldDay + ".jsonl", "transcript.day"}, Completed: true},
		{Seq: 6, IsDir: true, SessionID: "chat", DayMark: newDay,
			Entries: []string{oldDay + ".jsonl", "transcript.day"}, Completed: true},
		{Seq: 7, Base: "transcript.jsonl", SessionID: "chat", DayMark: newDay, Text: newText, Completed: true},
	}
	assert.NotEmpty(t, savARolloverOrderProblem(markBeforeDirectory, 0, "chat", oldDay, newDay, oldText, newText),
		"the check must notice the new day mark confirmed before the rollover directory")

	directoryBeforeRoll := []savASyncCall{
		oldTranscript, oldRows, oldWindow,
		{Seq: 4, IsDir: true, SessionID: "chat", DayMark: oldDay,
			Entries: []string{oldDay + ".jsonl", "transcript.day", "transcript.jsonl"}, Completed: true},
		{Seq: 5, Base: ".tmp-mark", SessionID: "chat", DayMark: oldDay, Text: newDay + "\n", Completed: true},
		{Seq: 6, IsDir: true, SessionID: "chat", DayMark: newDay,
			Entries: []string{oldDay + ".jsonl", "transcript.day"}, Completed: true},
		{Seq: 7, Base: "transcript.jsonl", SessionID: "chat", DayMark: newDay, Text: newText, Completed: true},
	}
	assert.NotEmpty(t, savARolloverOrderProblem(directoryBeforeRoll, 0, "chat", oldDay, newDay, oldText, newText),
		"the check must notice a directory confirmed while both the old and the active file still exist")

	entryBeforeMark := []savASyncCall{
		oldTranscript, oldRows, oldWindow, rollDir,
		{Seq: 5, Base: "transcript.jsonl", SessionID: "chat", DayMark: newDay, Text: newText, Completed: true},
		{Seq: 6, Base: ".tmp-mark", SessionID: "chat", DayMark: oldDay, Text: newDay + "\n", Completed: true},
		{Seq: 7, IsDir: true, SessionID: "chat", DayMark: newDay,
			Entries: []string{oldDay + ".jsonl", "transcript.day"}, Completed: true},
	}
	assert.NotEmpty(t, savARolloverOrderProblem(entryBeforeMark, 0, "chat", oldDay, newDay, oldText, newText),
		"the check must notice the first new-day entry confirmed before the new day mark")

	earlyThenRight := []savASyncCall{
		oldTranscript, oldRows, oldWindow, rollDir,
		{Seq: 5, Base: "transcript.jsonl", SessionID: "chat", DayMark: newDay, Text: newText, Completed: true},
		{Seq: 6, Base: ".tmp-mark", SessionID: "chat", DayMark: oldDay, Text: newDay + "\n", Completed: true},
		{Seq: 7, IsDir: true, SessionID: "chat", DayMark: newDay,
			Entries: []string{oldDay + ".jsonl", "transcript.day"}, Completed: true},
		{Seq: 8, Base: "transcript.jsonl", SessionID: "chat", DayMark: newDay, Text: newText, Completed: true},
	}
	assert.NotEmpty(t, savARolloverOrderProblem(earlyThenRight, 0, "chat", oldDay, newDay, oldText, newText),
		"the check must notice an early new-day entry even when a correctly ordered call follows it")

	unrelatedMark := []savASyncCall{
		oldTranscript, oldRows, oldWindow, rollDir,
		{Seq: 5, Base: ".tmp-other", SessionID: "chat", DayMark: oldDay, Text: "something else", Completed: true},
		markDir, newTranscript,
	}
	assert.NotEmpty(t, savARolloverOrderProblem(unrelatedMark, 0, "chat", oldDay, newDay, oldText, newText),
		"the check must not accept an unrelated file's confirmation as the new day mark")

	noOldSync := []savASyncCall{oldRows, oldWindow, rollDir, markTemp, markDir, newTranscript}
	assert.NotEmpty(t, savARolloverOrderProblem(noOldSync, 0, "chat", oldDay, newDay, oldText, newText),
		"the check must notice the old day file was never confirmed before the rollover")

	dirBeforeOldWindow := []savASyncCall{
		oldTranscript, oldRows,
		{Seq: 3, Base: ".tmp-window", SessionID: "chat", DayMark: oldDay, Text: "window image", Completed: true},
		{Seq: 4, IsDir: true, SessionID: "chat", DayMark: oldDay,
			Entries: []string{oldDay + ".jsonl", "transcript.day"}, Completed: true},
		{Seq: 5, Base: ".tmp-mark", SessionID: "chat", DayMark: oldDay, Text: newDay + "\n", Completed: true},
		{Seq: 6, IsDir: true, SessionID: "chat", DayMark: newDay,
			Entries: []string{oldDay + ".jsonl", "transcript.day"}, Completed: true},
		{Seq: 7, Base: "transcript.jsonl", SessionID: "chat", DayMark: newDay, Text: newText, Completed: true},
	}
	// The window here is confirmed after the roll directory (seq 4): move the
	// window call after it to plant the fault.
	dirBeforeOldWindow[2].Seq = 5
	dirBeforeOldWindow[4].Seq = 3
	assert.NotEmpty(t, savARolloverOrderProblem(dirBeforeOldWindow, 0, "chat", oldDay, newDay, oldText, newText),
		"the check must notice the rollover directory confirmed before the old line's window")

	noMarkDirectory := []savASyncCall{
		oldTranscript, oldRows, oldWindow, rollDir,
		{Seq: 5, Base: ".tmp-mark", SessionID: "chat", DayMark: oldDay, Text: newDay + "\n", Completed: true},
		{Seq: 6, IsDir: true, SessionID: "chat", DayMark: newDay,
			Entries: []string{oldDay + ".jsonl", "transcript.day", "transcript.jsonl"}, Completed: true},
		{Seq: 7, Base: "transcript.jsonl", SessionID: "chat", DayMark: newDay, Text: newText, Completed: true},
	}
	assert.NotEmpty(t, savARolloverOrderProblem(noMarkDirectory, 0, "chat", oldDay, newDay, oldText, newText),
		"the check must notice the new day mark replaced without a directory confirmation")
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

	// A required-confirmation check: a complete cut at the boundary passes; a
	// missing order row, a missing window, a missing folder confirmation, an
	// incomplete transcript call and a window confirmed before the order row
	// are each noticed, and a temporary file outside this chat's folder or a
	// folder confirmation for a different folder is not accepted as this cut's.
	cut := []savASyncCall{
		{Seq: 1, SessionID: "chat", Rel: "chat/transcript.jsonl", Base: "transcript.jsonl", Text: "line one", Completed: true},
		{Seq: 2, SessionID: "chat", Rel: "chat/ordinal_rows.log", Base: "ordinal_rows.log", Completed: true},
		{Seq: 3, SessionID: "chat", Rel: "chat/.tmp-window", Base: ".tmp-window", Completed: true},
		{Seq: 4, SessionID: "chat", Rel: "chat", IsDir: true, Completed: true},
	}
	assert.Empty(t, savARequiredConfirmationsProblem(cut, "chat", "line one"),
		"instrument: a complete cut passes the required-confirmation check")
	assert.NotEmpty(t, savARequiredConfirmationsProblem(cut[:2], "chat", "line one"),
		"the check must notice a missing window confirmation at the boundary")
	assert.NotEmpty(t, savARequiredConfirmationsProblem(cut[:3], "chat", "line one"),
		"the check must notice a missing chat folder confirmation at the boundary")
	assert.NotEmpty(t, savARequiredConfirmationsProblem([]savASyncCall{cut[0], cut[2], cut[3]}, "chat", "line one"),
		"the check must notice a missing order row confirmation at the boundary")
	pendingTranscript := []savASyncCall{{Seq: 1, SessionID: "chat", Rel: "chat/transcript.jsonl", Base: "transcript.jsonl", Text: "line one"}, cut[1], cut[2], cut[3]}
	assert.NotEmpty(t, savARequiredConfirmationsProblem(pendingTranscript, "chat", "line one"),
		"the check must notice a transcript confirmation that had not completed at the boundary")
	windowBeforeRow := []savASyncCall{cut[0], cut[2], cut[1], cut[3]}
	assert.NotEmpty(t, savARequiredConfirmationsProblem(windowBeforeRow, "chat", "line one"),
		"the check must notice the window confirmed before the order row")
	nestedTemp := []savASyncCall{cut[0], cut[1],
		{Seq: 3, SessionID: "chat", Rel: "chat/.chat-history/.tmp-window", Base: ".tmp-window", Completed: true},
		{Seq: 4, SessionID: "chat", Rel: "chat", IsDir: true, Completed: true}}
	assert.NotEmpty(t, savARequiredConfirmationsProblem(nestedTemp, "chat", "line one"),
		"the check must reject a temporary file from a derived folder as the window confirmation")
	otherFolder := []savASyncCall{cut[0], cut[1],
		{Seq: 3, SessionID: "chat", Rel: "chat/.chat-history/.tmp-window", Base: ".tmp-window", Completed: true},
		{Seq: 4, SessionID: "chat", Rel: "chat/.chat-history", IsDir: true, Completed: true}}
	assert.NotEmpty(t, savARequiredConfirmationsProblem(otherFolder, "chat", "line one"),
		"the check must reject a temporary file and folder confirmation outside the chat folder")

	// A no-more-calls-after-refusal check: any confirmation of the chat's
	// files recorded after the refused call is noticed, whatever the file;
	// another chat's confirmation is not.
	refused := []savASyncCall{{Seq: 1, SessionID: "chat", Base: "transcript.jsonl", Refused: true}}
	assert.Empty(t, savANoCallAfterProblem(refused, "chat", 1),
		"instrument: no calls after the refusal passes")
	sidecarAfter := []savASyncCall{refused[0], {Seq: 2, SessionID: "chat", Base: "backend_meta.json"}}
	assert.NotEmpty(t, savANoCallAfterProblem(sidecarAfter, "chat", 1),
		"the check must notice a confirmation after the injected refusal, whatever the file")
	otherChatAfter := []savASyncCall{refused[0], {Seq: 2, SessionID: "other", Base: "transcript.jsonl"}}
	assert.Empty(t, savANoCallAfterProblem(otherChatAfter, "chat", 1),
		"instrument: another chat's confirmation after this chat's refusal is not this chat's")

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

// The recorder is an instrument: it must count a save as confirmed only after
// the real sync has returned successfully, and record a refused real sync as
// refused rather than completed.
func TestSyncRecorderCountsCompletionOnlyAfterRealSync(t *testing.T) {
	base := t.TempDir()
	chatDir := filepath.Join(base, "chat")
	require.NoError(t, os.MkdirAll(chatDir, 0o700))
	path := filepath.Join(chatDir, "transcript.jsonl")
	require.NoError(t, os.WriteFile(path, []byte("line\n"), 0o600))
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.Close() })

	rec := &savARecorder{baseDir: base, updated: make(chan struct{})}
	refusal := errors.New("planted real sync refusal")
	entered := make(chan struct{})
	release := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- rec.hook(f, func() error {
			close(entered)
			<-release
			return refusal
		})
	}()
	select {
	case <-entered:
	case <-time.After(savAGuard):
		t.Fatal("the recorder never called the real sync function")
	}
	held := rec.snapshot()[0]
	assert.Equal(t, "chat", held.SessionID)
	assert.Equal(t, filepath.Join("chat", "transcript.jsonl"), held.Rel)
	assert.False(t, held.Completed, "the recorder must not count a save as confirmed while the real sync is still running")
	assert.False(t, held.Refused, "the recorder must not call the save refused before the real sync returns")
	close(release)
	require.ErrorIs(t, <-result, refusal)
	refused := rec.snapshot()[0]
	assert.False(t, refused.Completed, "a refused real sync must not be counted as confirmed")
	assert.True(t, refused.Refused, "a refused real sync must be recorded as refused")

	enteredOK := make(chan struct{})
	releaseOK := make(chan struct{})
	resultOK := make(chan error, 1)
	go func() {
		resultOK <- rec.hook(f, func() error {
			close(enteredOK)
			<-releaseOK
			return nil
		})
	}()
	select {
	case <-enteredOK:
	case <-time.After(savAGuard):
		t.Fatal("the recorder never called the real sync function for the successful save")
	}
	pendingOK := rec.snapshot()[1]
	assert.False(t, pendingOK.Completed, "the recorder must not count the save as confirmed while the real sync is still running")
	close(releaseOK)
	require.NoError(t, <-resultOK)
	done := rec.snapshot()[1]
	assert.True(t, done.Completed, "a successful real sync must be counted as confirmed")
	assert.False(t, done.Refused)
}
