package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Saving a chat in the background: what the wire shows for turn completion.
//
// The real gateway streamer, hub and store run over a real temp store; only
// the socket edge is the existing buffered connection fixture and the disk
// confirmation is replaced through the store's approved test function. The
// expectations come from the approved saving spec: no successful done before
// the final answer is confirmed, a slow drive is not a save error, and a
// refused confirmation gives one save error and a failed done — never a
// client replay terminator, and never a second confirmation attempt.

const (
	savADoneGuard = 4 * time.Second
	// The spec's forbidden grace for a terminal signal is five seconds: a
	// healthy slow drive must still show no done or save error past it.
	savASlowDriveWindow = 5500 * time.Millisecond
	// Bounded watch for a late second done after a publisher barrier.
	savAGwObserveWindow = 250 * time.Millisecond
)

func savAGwFrameType(t *testing.T, raw []byte) string {
	t.Helper()
	var head struct {
		Type string `json:"type"`
	}
	require.NoError(t, json.Unmarshal(raw, &head))
	return head.Type
}

func savAGwRawType(raw []byte) string {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return ""
	}
	return head.Type
}

// savAGwFrameType keeps the existing call sites' name.
func savAFrameType(t *testing.T, raw []byte) string { return savAGwFrameType(t, raw) }

var savAGwDayFile = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}\.jsonl$`)

// savAGatewayNegatedBefore reports whether the first occurrence of word in
// lower is preceded by a negation, so "do not repair" never counts as the
// required guidance.
func savAGatewayNegatedBefore(lower, word string) bool {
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

// savAGatewayGuidanceProblem returns "" when msg is the save error the spec
// requires: it tells the person to repair the storage and restart Omnipus,
// not negated, and leaks none of the forbidden strings (paths, raw causes).
func savAGatewayGuidanceProblem(msg string, forbidden ...string) string {
	lower := strings.ToLower(msg)
	for _, word := range []string{"repair", "restart"} {
		if !strings.Contains(lower, word) {
			return "the save error does not tell the person to " + word + " the storage"
		}
		if savAGatewayNegatedBefore(lower, word) {
			return "the save error negates the " + word + " guidance"
		}
	}
	if !strings.Contains(lower, "omnipus") {
		return "the save error does not name Omnipus"
	}
	for _, f := range forbidden {
		if f != "" && strings.Contains(lower, strings.ToLower(f)) {
			return "the save error leaks " + f
		}
	}
	return ""
}

// savAGwCall is one disk confirmation the gateway asked the store for: the
// file or directory, the bytes a file held at confirmation entry, the chat
// folder it belongs to, and whether the confirmation call returned (Completed)
// or was refused (Refused).
type savAGwCall struct {
	Seq       int
	Path      string
	Rel       string
	Text      string
	IsDir     bool
	SessionID string
	Completed bool
	Refused   bool
}

// savAGatewayLedger is the fake-disk trace: it records every confirmation call
// with the bytes in the file at that moment, lets a test hold or refuse one
// (the handle function), and tracks completion. It follows the approved seam
// contract: it never runs a sync of its own and never swallows an error; a
// nil handler result lets the store run its own real sync.
type savAGatewayLedger struct {
	storageBase string
	mu          sync.Mutex
	calls       []savAGwCall
	seq         int
	updated     chan struct{}
	handle      func(call savAGwCall, f *os.File) error
}

func newSavAGatewayLedger() *savAGatewayLedger {
	return &savAGatewayLedger{updated: make(chan struct{})}
}

func (l *savAGatewayLedger) install(store *session.UnifiedStore) {
	l.storageBase = store.BaseDir()
	store.SetSyncChatFileForTest(l.hook)
}

func (l *savAGatewayLedger) hook(f *os.File, syncFn func() error) error {
	if l == nil {
		return syncFn()
	}
	l.mu.Lock()
	l.seq++
	seq := l.seq
	path, rel, text, isDir, sid := "", "", "", false, ""
	if f != nil {
		path = f.Name()
		if st, err := f.Stat(); err == nil {
			isDir = st.IsDir()
			if !isDir {
				if data, rerr := os.ReadFile(path); rerr == nil {
					text = string(data)
				}
			}
		}
		if l.storageBase != "" {
			if r, err := filepath.Rel(l.storageBase, path); err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(os.PathSeparator)) {
				rel = r
				sid = strings.Split(rel, string(os.PathSeparator))[0]
			}
		}
	}
	call := savAGwCall{Seq: seq, Path: path, Rel: rel, Text: text, IsDir: isDir, SessionID: sid}
	l.calls = append(l.calls, call)
	l.notifyLocked()
	handle := l.handle
	l.mu.Unlock()

	var err error
	if handle != nil {
		err = handle(call, f)
	}
	if err == nil {
		err = syncFn()
	}
	l.markReturned(seq, err)
	return err
}

func (l *savAGatewayLedger) markReturned(seq int, err error) {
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

func (l *savAGatewayLedger) notifyLocked() {
	close(l.updated)
	l.updated = make(chan struct{})
}

func (l *savAGatewayLedger) completed(seq int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range l.calls {
		if c.Seq == seq {
			return c.Completed
		}
	}
	return false
}

func (l *savAGatewayLedger) snapshot() []savAGwCall {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]savAGwCall(nil), l.calls...)
}

// refusedSeq returns the sequence number of the first confirmation of the
// session that returned the injected refusal, or 0.
func (l *savAGatewayLedger) refusedSeq(sessionID string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range l.calls {
		if c.SessionID == sessionID && c.Refused {
			return c.Seq
		}
	}
	return 0
}

// callsAfter returns the session's confirmation calls recorded after seq,
// whatever the file (order rows, window and directory included).
func (l *savAGatewayLedger) callsAfter(sessionID string, seq int) []savAGwCall {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []savAGwCall
	for _, c := range l.calls {
		if c.SessionID == sessionID && c.Seq > seq {
			out = append(out, c)
		}
	}
	return out
}

// savAGwNoCallAfterProblem checks that no confirmation of the session's files
// was recorded after the injected refusal.
func savAGwNoCallAfterProblem(calls []savAGwCall, sessionID string, refusalSeq int) string {
	if refusalSeq == 0 {
		return "no refused confirmation of the session was recorded, so the no-retry check has no start"
	}
	for _, c := range calls {
		if c.SessionID == sessionID && c.Seq > refusalSeq {
			return "a further confirmation of " + filepath.Base(c.Path) + " ran after the injected refusal"
		}
	}
	return ""
}

// savAGwRequiredCutProblem checks the confirmations recorded for one chat at a
// boundary instant (the publication of the final done frame). The record
// holding lineText must be confirmed at that instant, and it must be this
// chat's own file or folder (a direct child of this chat's folder, never a
// nested index path or another chat's folder). When that record is a model
// record (it carries a model_message or model_ref payload), the spec's cut
// also confirms its order row and its window image, in that order, then the
// chat folder itself after the window. A window confirmation is the temporary
// `.tmp-*` file written in this chat's folder; the renamed published name is
// not a confirmation of the window save. A chat-only transcript record (the
// streamed assistant answer entry) has no order row or window image of its
// own, so only its transcript confirmation belongs to the cut. Later
// confirmations are not part of this cut.
func savAGwRequiredCutProblem(calls []savAGwCall, sessionID, lineText string) string {
	tIdx := -1
	for i, c := range calls {
		if c.SessionID != sessionID || c.IsDir || !savAGwCallInChatFolder(c, sessionID) {
			continue
		}
		base := filepath.Base(c.Path)
		if base != "transcript.jsonl" && !savAGwDayFile.MatchString(base) {
			continue
		}
		if strings.Contains(c.Text, lineText) {
			tIdx = i
			break
		}
	}
	if tIdx < 0 {
		return "the confirmation of this chat's transcript holding " + lineText + " was not recorded at the boundary"
	}
	t := calls[tIdx]
	if !t.Completed {
		return "the confirmation of the transcript holding " + lineText + " was not completed at the boundary"
	}
	if !savAGwModelLine(t.Text, lineText) {
		return ""
	}
	step := func(c savAGwCall, sessionID string) savAGwStep {
		if savAGwCallIsChatFolder(c, sessionID) {
			return savAGwStepDir
		}
		if c.IsDir || !savAGwCallInChatFolder(c, sessionID) {
			return savAGwStepOther
		}
		base := filepath.Base(c.Path)
		switch {
		case base == "ordinal_rows.log":
			return savAGwStepRows
		case strings.HasPrefix(base, ".tmp-"):
			return savAGwStepWindow
		}
		return savAGwStepOther
	}
	rSeq, wSeq, dSeq := 0, 0, 0
	for _, c := range calls[tIdx+1:] {
		if c.SessionID != sessionID {
			break
		}
		base := filepath.Base(c.Path)
		if !c.IsDir && savAGwCallInChatFolder(c, sessionID) &&
			(base == "transcript.jsonl" || savAGwDayFile.MatchString(base)) {
			break
		}
		st := step(c, sessionID)
		if st == savAGwStepOther {
			continue
		}
		if !c.Completed {
			return "the " + base + " confirmation of the cut holding " + lineText + " was not completed at the boundary"
		}
		switch st {
		case savAGwStepRows:
			if rSeq == 0 && c.Seq > t.Seq {
				rSeq = c.Seq
			}
		case savAGwStepWindow:
			if rSeq != 0 && wSeq == 0 && c.Seq > rSeq {
				wSeq = c.Seq
			}
		case savAGwStepDir:
			if wSeq != 0 && dSeq == 0 && c.Seq > wSeq {
				dSeq = c.Seq
			}
		}
	}
	switch {
	case rSeq == 0:
		return "the order row confirmation in this chat's folder was not completed after the transcript at the boundary"
	case wSeq == 0:
		return "this chat's .tmp-* window confirmation was not completed after the order row at the boundary"
	case dSeq == 0:
		return "this chat's folder confirmation was not completed after the window at the boundary"
	}
	return ""
}

// savAGwCallInChatFolder reports whether the recorded call is a direct child
// of this chat's own folder, never a nested path such as .chat-history.
func savAGwCallInChatFolder(c savAGwCall, sessionID string) bool {
	if c.Rel == "" || sessionID == "" {
		return false
	}
	return filepath.Dir(filepath.Clean(c.Rel)) == sessionID
}

// savAGwCallIsChatFolder reports whether the recorded directory confirmation
// is this chat's own folder.
func savAGwCallIsChatFolder(c savAGwCall, sessionID string) bool {
	return c.IsDir && c.Rel != "" && sessionID != "" && filepath.Clean(c.Rel) == sessionID
}

type savAGwStep int

const (
	savAGwStepOther savAGwStep = iota
	savAGwStepDir
	savAGwStepRows
	savAGwStepWindow
)

// savAGwModelLine reports whether the line holding lineText that the cut wrote
// is a model record (it carries a model payload or model reference). The file
// can already hold an earlier line with the same text (a hidden model record
// of an earlier append), so the cut's own record is the LAST matching line.
func savAGwModelLine(text, lineText string) bool {
	last := ""
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, lineText) {
			last = line
		}
	}
	if last == "" {
		return false
	}
	return strings.Contains(last, `"model_message"`) || strings.Contains(last, `"model_ref"`)
}

// savAGwObserver is a hub connection that captures every frame published to
// the session's hub, and samples the ledger in the same call that receives the
// frame — that is, at the moment the frame goes out, inside the publisher.
type savAGwObserver struct {
	ledger *savAGatewayLedger
	mu     sync.Mutex
	frames [][]byte
	types  []string
	snaps  [][]savAGwCall
	ch     chan string
}

func newSavAGwObserver(l *savAGatewayLedger) *savAGwObserver {
	return &savAGwObserver{ledger: l, ch: make(chan string, 256)}
}

func (o *savAGwObserver) enqueue(frame []byte) bool {
	typ := savAGwRawType(frame)
	var snap []savAGwCall
	if o.ledger != nil {
		snap = o.ledger.snapshot()
	}
	o.mu.Lock()
	o.frames = append(o.frames, append([]byte(nil), frame...))
	o.types = append(o.types, typ)
	o.snaps = append(o.snaps, snap)
	o.mu.Unlock()
	select {
	case o.ch <- typ:
	default:
	}
	return true
}

func (o *savAGwObserver) waitType(t *testing.T, want, what string) {
	t.Helper()
	timer := time.NewTimer(savADoneGuard)
	defer timer.Stop()
	for {
		select {
		case typ := <-o.ch:
			if typ == want {
				return
			}
		case <-timer.C:
			t.Fatalf("%s: frame %q never reached the bound hub connection", what, want)
		}
	}
}

func (o *savAGwObserver) snapshot() ([][]byte, []string, [][]savAGwCall) {
	o.mu.Lock()
	defer o.mu.Unlock()
	frames := make([][]byte, len(o.frames))
	for i, f := range o.frames {
		frames[i] = append([]byte(nil), f...)
	}
	snaps := make([][]savAGwCall, len(o.snaps))
	for i, s := range o.snaps {
		snaps[i] = append([]savAGwCall(nil), s...)
	}
	return frames, append([]string(nil), o.types...), snaps
}

func (o *savAGwObserver) firstSnapOf(frameType string) []savAGwCall {
	_, types, snaps := o.snapshot()
	for i, typ := range types {
		if typ == frameType && i < len(snaps) {
			return snaps[i]
		}
	}
	return nil
}

func savAGwCountType(frames [][]byte, frameType string) int {
	n := 0
	for _, raw := range frames {
		if savAGwRawType(raw) == frameType {
			n++
		}
	}
	return n
}

// transcriptCalls counts every confirmation attempt on this chat's
// transcript file, refused or completed.
func (l *savAGatewayLedger) transcriptCalls(sessionID string) int {
	want := filepath.Join(l.storageBase, sessionID, "transcript.jsonl")
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, c := range l.calls {
		if c.Path == want {
			n++
		}
	}
	return n
}

// savAFinalTranscriptPath is the path of the chat's user-facing transcript
// file the final answer is appended to.
func savAFinalTranscriptPath(h *wu22GatewayFinalizeHarness) string {
	return filepath.Join(h.store.BaseDir(), h.sid, "transcript.jsonl")
}

// savAWatchHeldCompletion watches the bound user's frames while the final
// answer's confirmation is held: a done or a save error must not appear.
func savAWatchHeldCompletion(t *testing.T, h *wu22GatewayFinalizeHarness, held time.Duration) {
	t.Helper()
	until := time.NewTimer(held)
	defer until.Stop()
	for {
		select {
		case raw := <-h.conn.sendCh:
			switch savAFrameType(t, raw) {
			case "done":
				t.Fatalf("a done frame was published before the final answer was confirmed on disk")
			case "error":
				t.Fatalf("a save error was shown during a slow drive: %s", string(raw))
			}
		case <-until.C:
			return
		}
	}
}

// savADoneFramesOf returns the done frames among the given raw frames.
func savADoneFramesOf(t *testing.T, frames [][]byte) []generated.DoneFrame {
	t.Helper()
	var out []generated.DoneFrame
	for _, raw := range frames {
		if savAFrameType(t, raw) != "done" {
			continue
		}
		var f generated.DoneFrame
		require.NoError(t, json.Unmarshal(raw, &f))
		out = append(out, f)
	}
	return out
}

func savAFrameIndexes(t *testing.T, frames [][]byte, frameType string) []int {
	t.Helper()
	var out []int
	for i, raw := range frames {
		if savAFrameType(t, raw) == frameType {
			out = append(out, i)
		}
	}
	return out
}

func TestDoneWaitsForTheFinalAnswerConfirmation(t *testing.T) {
	h := wu22GatewayFinalizeFixture(t)

	gate := make(chan struct{})
	var gateOnce sync.Once
	release := func() { gateOnce.Do(func() { close(gate) }) }
	t.Cleanup(release)
	reached := make(chan struct{})
	var reachedOnce sync.Once
	held := make(chan savAGwCall, 1)
	ledger := newSavAGatewayLedger()
	finalPath := savAFinalTranscriptPath(h)
	ledger.handle = func(call savAGwCall, _ *os.File) error {
		if call.Path == finalPath {
			select {
			case held <- call:
			default:
			}
			reachedOnce.Do(func() { close(reached) })
			<-gate
		}
		return nil
	}
	ledger.install(h.store)

	hub := h.handler.hubs.lookup(h.sid)
	require.NotNil(t, hub, "the published session must have its real hub")
	liveObs := newSavAGwObserver(ledger)
	_, boundLive := hub.bindLive(liveObs)
	require.True(t, boundLive, "the live observer must bind to the real hub")
	cursorBefore := int64(hub.snapshotHead())

	final := make(chan error, 1)
	go func() {
		final <- h.streamer.Finalize(context.Background(), wu22GatewayFinalAnswer)
	}()

	// Wait until the final answer's confirmation is reached, or until a done
	// (or a save error) proves the gateway finished without it.
	waitDone := time.After(savADoneGuard)
	for waiting := true; waiting; {
		select {
		case <-reached:
			waiting = false
		case raw := <-h.conn.sendCh:
			switch savAFrameType(t, raw) {
			case "done":
				t.Fatalf("a done frame was published before the final answer was confirmed on disk")
			case "error":
				t.Fatalf("a save error was shown before the final answer was confirmed on disk: %s", string(raw))
			}
		case <-waitDone:
			t.Fatalf("disk confirmation of the final answer was never reached through the store's confirmation path (seam never reached)")
		}
	}
	heldCall := <-held
	assert.Contains(t, heldCall.Text, wu22GatewayFinalAnswer,
		"the held confirmation must be the write of the final answer's own entry")
	assert.False(t, ledger.completed(heldCall.Seq),
		"the confirmation was still held when the gateway reached it")

	// Even past five seconds a slow drive shows no done, no save error, and
	// Finalize has not returned.
	savAWatchHeldCompletion(t, h, savASlowDriveWindow)
	select {
	case err := <-final:
		t.Fatalf("Finalize returned (error: %v) before the final answer was confirmed on disk", err)
	default:
	}

	release()
	select {
	case err := <-final:
		require.NoError(t, err, "the final answer's confirmation succeeded, so Finalize must succeed")
	case <-time.After(savADoneGuard):
		t.Fatalf("Finalize did not return after the final answer was confirmed")
	}
	assert.True(t, ledger.completed(heldCall.Seq),
		"Finalize must not return before the final answer's confirmation has completed")
	assert.Equal(t, 1, ledger.transcriptCalls(h.sid),
		"the final answer's transcript write is confirmed exactly once")

	// The done frame's own publication instant: the observer sampled the
	// ledger while the publisher handed the done out. The required cut's
	// confirmations (transcript, order row and window) must already be
	// complete at that instant — not merely a count of calls.
	liveObs.waitType(t, "done", "the done frame must reach a bound connection")
	doneSnap := liveObs.firstSnapOf("done")
	require.NotNil(t, doneSnap, "the done frame's ledger snapshot was not captured at publication")
	assert.Empty(t, savAGwRequiredCutProblem(doneSnap, h.sid, wu22GatewayFinalAnswer),
		"at the moment the done frame went out, the confirmations of the required cut must be complete")

	// Publisher barrier: after the first done, read on through a sentinel
	// published in the same hub. No second done or success may follow.
	h.handler.hubPublishFrame(h.sid, "test_sentinel", map[string]any{"type": "test_sentinel", "n": 1}, nil)
	liveObs.waitType(t, "test_sentinel", "live publisher barrier")
	time.Sleep(savAGwObserveWindow) // bounded watch for a late-second done published asynchronously
	obsFrames, _, _ := liveObs.snapshot()
	assert.Equal(t, 1, savAGwCountType(obsFrames, "done"),
		"after the first done no second done may reach a live connection")
	assert.Empty(t, framesOfType(t, obsFrames, "error"),
		"no save error may follow the healthy done")

	// A real reconnect from a cursor before the turn reads the retained
	// journal and then the live stream through a second barrier: still
	// exactly one done, never a second success.
	reconn := newSavAGwObserver(nil)
	res := hub.bind(reconn, &cursorBefore, hubStrp(h.handler.hubs.bootID), h.handler.hubs.bootID)
	require.True(t, res.Servable, "a reconnect after the done must be servable from the retained journal")
	reFrames, _, _ := reconn.snapshot()
	joined := append(append([][]byte(nil), res.Tail...), reFrames...)
	assert.Equal(t, 1, savAGwCountType(joined, "done"),
		"a reconnect from before the turn sees exactly one done, never a second success")
	assert.Empty(t, framesOfType(t, joined, "error"),
		"a reconnect after the healthy done sees no save error")
	h.handler.hubPublishFrame(h.sid, "test_sentinel", map[string]any{"type": "test_sentinel", "n": 2}, nil)
	reconn.waitType(t, "test_sentinel", "reconnect publisher barrier")
	time.Sleep(savAGwObserveWindow) // bounded watch for a late second done after the reconnect
	reFrames, _, _ = reconn.snapshot()
	joined = append(append([][]byte(nil), res.Tail...), reFrames...)
	assert.Equal(t, 1, savAGwCountType(joined, "done"),
		"after the reconnect barrier still exactly one done")
	assert.Empty(t, framesOfType(t, joined, "error"),
		"no save error may follow the reconnect barrier")

	// Read every frame through the retained journal, not just up to the first
	// done: a later second done or error is visible.
	live, retained := wu22GatewayFinalFrames(t, h)
	for _, frames := range [][][]byte{live, retained} {
		done := savADoneFramesOf(t, frames)
		require.Len(t, done, 1, "one completion after the confirmation, live and in the journal")
		require.NotNil(t, done[0].Stats)
		if done[0].Stats.TurnFailed != nil {
			assert.False(t, *done[0].Stats.TurnFailed, "a healthy turn kept waiting for its save must not report a failed turn")
		}
		assert.Empty(t, savAFrameIndexes(t, frames, "error"),
			"a healthy slow drive must not show a save error")
	}

	// The person saw the final answer streamed before the done: progress is
	// visible while the write is slow.
	tokenIdx, doneIdx := -1, -1
	for i, raw := range live {
		switch savAFrameType(t, raw) {
		case "token":
			var tf generated.TokenFrame
			require.NoError(t, json.Unmarshal(raw, &tf))
			if tf.Content == wu22GatewayFinalAnswer && tokenIdx == -1 {
				tokenIdx = i
			}
		case "done":
			if doneIdx == -1 {
				doneIdx = i
			}
		}
	}
	require.NotEqual(t, -1, tokenIdx, "the streamed final answer must reach the bound user before the done")
	require.NotEqual(t, -1, doneIdx)
	assert.Less(t, tokenIdx, doneIdx, "the final answer's progress frame must arrive before its done")

	entries, err := h.store.ReadTranscript(h.sid)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, wu22GatewayFinalAnswer, entries[0].Content)
}

func TestRefusedConfirmationGivesOneSaveErrorAndFailedDone(t *testing.T) {
	h := wu22GatewayFinalizeFixture(t)

	refusal := errors.New("simulated disk refusal")
	ledger := newSavAGatewayLedger()
	finalPath := savAFinalTranscriptPath(h)
	ledger.handle = func(call savAGwCall, _ *os.File) error {
		if call.Path == finalPath {
			return refusal
		}
		return nil
	}
	ledger.install(h.store)

	final := make(chan error, 1)
	go func() {
		final <- h.streamer.Finalize(context.Background(), wu22GatewayFinalAnswer)
	}()
	var finalErr error
	select {
	case finalErr = <-final:
	case <-time.After(savADoneGuard):
		t.Fatalf("Finalize did not return after the disk refused the final answer's confirmation")
	}
	calls := ledger.transcriptCalls(h.sid)
	require.GreaterOrEqual(t, calls, 1,
		"disk confirmation of the final answer was never reached through the store's confirmation path (seam never reached)")
	require.Error(t, finalErr, "a refused confirmation must make Finalize return an error")
	assert.Equal(t, 1, calls, "a refused confirmation must not be retried")
	refusedSeq := ledger.refusedSeq(h.sid)
	require.NotZero(t, refusedSeq, "the injected refusal must be recorded on a confirmation of the chat")
	assert.Empty(t, ledger.callsAfter(h.sid, refusedSeq),
		"from the injected refusal on, no further confirmation of any of the chat's files may run")
	assert.Empty(t, savAGwNoCallAfterProblem(ledger.snapshot(), h.sid, refusedSeq),
		"from the injected refusal on, no further confirmation of any of the chat's files may run")

	// Read every frame through the retained journal, not only up to the first
	// done: a later false success or a repeated error is visible.
	live, retained := wu22GatewayFinalFrames(t, h)
	for _, frames := range [][][]byte{live, retained} {
		done := savADoneFramesOf(t, frames)
		require.Len(t, done, 1, "the stream closes with exactly one done frame, live and in the journal")
		require.NotNil(t, done[0].Stats)
		if assert.NotNil(t, done[0].Stats.TurnFailed, "a refused save must not close with an apparently successful done") {
			assert.True(t, *done[0].Stats.TurnFailed, "the done frame must report a failed turn")
		}

		errorRaws := framesOfType(t, frames, "error")
		require.Len(t, errorRaws, 1, "the person sees the save error exactly once")
		var errFrame generated.ErrorFrame
		require.NoError(t, json.Unmarshal(errorRaws[0], &errFrame))
		assert.Empty(t, savAGatewayGuidanceProblem(errFrame.Message, h.store.BaseDir(), h.sid, "simulated"),
			"the save error must tell the person to repair the storage and restart Omnipus, leaking nothing: %q", errFrame.Message)

		// One error before the done, and no invented replay terminator.
		errIdx := savAFrameIndexes(t, frames, "error")
		doneIdx := savAFrameIndexes(t, frames, "done")
		require.NotEmpty(t, errIdx)
		require.NotEmpty(t, doneIdx)
		assert.Less(t, errIdx[0], doneIdx[0], "the save error must arrive before the failed done")
		assert.Empty(t, framesOfType(t, frames, "replay_message"), "a refused save must not add a replay terminator")
		assert.Empty(t, framesOfType(t, frames, "replay_done"), "a refused save must not add a replay terminator")
	}

	waitErr := h.store.WaitSaved(context.Background(), h.sid)
	require.Error(t, waitErr, "after the refusal the chat stays latched until restart")
	assert.Empty(t, savAGatewayGuidanceProblem(waitErr.Error(), h.store.BaseDir(), h.sid, "simulated"),
		"waiting on the refused chat must return the same save error with repair and restart guidance: %q", waitErr.Error())
	assert.Empty(t, ledger.callsAfter(h.sid, refusedSeq),
		"the wait after the refusal must not confirm any of the chat's files again")
}

// TestGatewayGuidanceCheckNoticesPlantedFaults feeds the gateway-side
// guidance check planted copies so it is shown to notice a wrong message.
func TestGatewayGuidanceCheckNoticesPlantedFaults(t *testing.T) {
	good := "Sorry, the chat could not be saved. Please repair the storage and restart Omnipus."
	require.Empty(t, savAGatewayGuidanceProblem(good, "/tmp/private-store", "chat-123", "simulated"),
		"instrument: the right guidance passes")
	assert.NotEmpty(t, savAGatewayGuidanceProblem("Do not repair the storage; never restart Omnipus.", ""),
		"the check must notice negated guidance")
	assert.NotEmpty(t, savAGatewayGuidanceProblem("Sorry, I couldn't save your message — please try again later.", ""),
		"the check must notice the old message without repair and restart guidance")
	assert.NotEmpty(t, savAGatewayGuidanceProblem("Please repair the storage and restart Omnipus at /tmp/private-store", "/tmp/private-store"),
		"the check must notice a leaked path")
	assert.NotEmpty(t, savAGatewayGuidanceProblem("Please repair the storage and restart Omnipus (simulated disk refusal)", "simulated"),
		"the check must notice a leaked raw cause")

	// A required-cut check at the done's publication boundary.
	modelLine := `{"id":"m1","content":"line one","model_message":{"role":"assistant"}}`
	cut := []savAGwCall{
		{Seq: 1, SessionID: "chat", Path: "/base/chat/transcript.jsonl", Rel: "chat/transcript.jsonl", Text: modelLine, Completed: true},
		{Seq: 2, SessionID: "chat", Path: "/base/chat/ordinal_rows.log", Rel: "chat/ordinal_rows.log", Completed: true},
		{Seq: 3, SessionID: "chat", Path: "/base/chat/.tmp-window", Rel: "chat/.tmp-window", Completed: true},
		{Seq: 4, SessionID: "chat", Path: "/base/chat", Rel: "chat", IsDir: true, Completed: true},
	}
	assert.Empty(t, savAGwRequiredCutProblem(cut, "chat", "line one"),
		"instrument: a complete model cut at the publication boundary passes")
	assert.NotEmpty(t, savAGwRequiredCutProblem(cut[:2], "chat", "line one"),
		"the check must notice a missing window confirmation at the boundary")
	assert.NotEmpty(t, savAGwRequiredCutProblem(cut[:3], "chat", "line one"),
		"the check must notice a missing folder confirmation after the window at the boundary")
	assert.NotEmpty(t, savAGwRequiredCutProblem([]savAGwCall{cut[0], cut[2], cut[3]}, "chat", "line one"),
		"the check must notice a missing order row confirmation at the boundary")
	pending := []savAGwCall{{Seq: 1, SessionID: "chat", Path: "/base/chat/transcript.jsonl", Rel: "chat/transcript.jsonl", Text: modelLine}, cut[1], cut[2], cut[3]}
	assert.NotEmpty(t, savAGwRequiredCutProblem(pending, "chat", "line one"),
		"the check must notice an uncompleted transcript confirmation at the boundary")
	publishedNameWindow := append([]savAGwCall(nil), cut...)
	publishedNameWindow[2] = savAGwCall{Seq: 3, SessionID: "chat", Path: "/base/chat/backend_meta.json", Rel: "chat/backend_meta.json", Completed: true}
	assert.NotEmpty(t, savAGwRequiredCutProblem(publishedNameWindow, "chat", "line one"),
		"the check must reject the renamed backend_meta.json as the window confirmation")
	nestedTemp := append([]savAGwCall(nil), cut...)
	nestedTemp[2] = savAGwCall{Seq: 3, SessionID: "chat", Path: "/base/chat/.chat-history/.tmp-window", Rel: "chat/.chat-history/.tmp-window", Completed: true}
	assert.NotEmpty(t, savAGwRequiredCutProblem(nestedTemp, "chat", "line one"),
		"the check must reject a temporary file nested below the chat folder")
	otherFolderTemp := append([]savAGwCall(nil), cut...)
	otherFolderTemp[2] = savAGwCall{Seq: 3, SessionID: "chat", Path: "/base/other/.tmp-window", Rel: "other/.tmp-window", Completed: true}
	assert.NotEmpty(t, savAGwRequiredCutProblem(otherFolderTemp, "chat", "line one"),
		"the check must reject another folder's temporary file")
	otherFolderDir := append([]savAGwCall(nil), cut...)
	otherFolderDir[3] = savAGwCall{Seq: 4, SessionID: "chat", Path: "/base/other", Rel: "other", IsDir: true, Completed: true}
	assert.NotEmpty(t, savAGwRequiredCutProblem(otherFolderDir, "chat", "line one"),
		"the check must reject another folder's directory confirmation")
	nestedTranscript := []savAGwCall{
		{Seq: 1, SessionID: "chat", Path: "/base/chat/.chat-history/transcript.jsonl", Rel: "chat/.chat-history/transcript.jsonl", Text: modelLine, Completed: true},
		cut[1], cut[2], cut[3],
	}
	assert.NotEmpty(t, savAGwRequiredCutProblem(nestedTranscript, "chat", "line one"),
		"the check must reject a transcript nested below the chat folder")
	chatOnly := []savAGwCall{{Seq: 1, SessionID: "chat", Path: "/base/chat/transcript.jsonl", Rel: "chat/transcript.jsonl",
		Text: `{"id":"c1","content":"line one"}`, Completed: true}}
	assert.Empty(t, savAGwRequiredCutProblem(chatOnly, "chat", "line one"),
		"instrument: a chat-only transcript record's cut is its archive bytes, with no order row or window image")
	nestedChatOnly := []savAGwCall{{Seq: 1, SessionID: "chat", Path: "/base/chat/.chat-history/transcript.jsonl", Rel: "chat/.chat-history/transcript.jsonl",
		Text: `{"id":"c1","content":"line one"}`, Completed: true}}
	assert.NotEmpty(t, savAGwRequiredCutProblem(nestedChatOnly, "chat", "line one"),
		"the check must require the transcript to be a direct child of this chat's folder")

	// A no-calls-after-refusal check.
	ref := []savAGwCall{{Seq: 1, SessionID: "chat", Path: "/base/chat/transcript.jsonl", Refused: true}}
	assert.Empty(t, savAGwNoCallAfterProblem(ref, "chat", 1), "instrument: no calls after refusal passes")
	assert.NotEmpty(t, savAGwNoCallAfterProblem([]savAGwCall{ref[0], {Seq: 2, SessionID: "chat", Path: "/base/chat/backend_meta.json"}}, "chat", 1),
		"the check must notice a later confirmation after the refusal, whatever the file")
	assert.Empty(t, savAGwNoCallAfterProblem([]savAGwCall{ref[0], {Seq: 2, SessionID: "other", Path: "/base/other/transcript.jsonl"}}, "chat", 1),
		"instrument: another chat's confirmation after this chat's refusal is not this chat's")
}
