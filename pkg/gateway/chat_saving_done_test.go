package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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
)

func savARealSync(f *os.File) error {
	if err := f.Sync(); err != nil {
		if st, serr := f.Stat(); serr == nil && st.IsDir() {
			return nil
		}
		return err
	}
	return nil
}

func savAFrameType(t *testing.T, raw []byte) string {
	t.Helper()
	var head struct {
		Type string `json:"type"`
	}
	require.NoError(t, json.Unmarshal(raw, &head))
	return head.Type
}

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
// file, the bytes it held at confirmation entry, and whether the confirmation
// call returned successfully.
type savAGwCall struct {
	Seq       int
	Path      string
	Text      string
	Completed bool
}

// savAGatewayLedger is the fake disk: it records every confirmation call with
// the bytes in the file at that moment, lets a test hold or refuse one (the
// handle function), runs the real fsync otherwise, and tracks completion
// order.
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

func (l *savAGatewayLedger) hook(f *os.File) error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	l.seq++
	seq := l.seq
	path, text := "", ""
	if f != nil {
		path = f.Name()
		if st, err := f.Stat(); err == nil && !st.IsDir() {
			if data, rerr := os.ReadFile(path); rerr == nil {
				text = string(data)
			}
		}
	}
	call := savAGwCall{Seq: seq, Path: path, Text: text}
	l.calls = append(l.calls, call)
	l.notifyLocked()
	handle := l.handle
	l.mu.Unlock()

	if handle != nil {
		if err := handle(call, f); err != nil {
			return err
		}
	}
	if f == nil {
		return nil
	}
	if err := savARealSync(f); err != nil {
		return err
	}
	l.mu.Lock()
	for i := range l.calls {
		if l.calls[i].Seq == seq {
			l.calls[i].Completed = true
		}
	}
	l.notifyLocked()
	l.mu.Unlock()
	return nil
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
}
