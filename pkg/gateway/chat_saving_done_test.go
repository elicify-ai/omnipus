package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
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
// client replay terminator.

const (
	savADoneGuard = 4 * time.Second
	// The spec's forbidden grace for a terminal signal is five seconds: a
	// healthy slow drive must still show no done or save error past it.
	savASlowDriveWindow = 5500 * time.Millisecond
)

func savAIsFinalTranscriptFile(f *os.File, sessionID string) bool {
	if f == nil || f.Name() == "" {
		return false
	}
	if filepath.Base(f.Name()) != "transcript.jsonl" {
		return false
	}
	return filepath.Base(filepath.Dir(f.Name())) == sessionID
}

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

// savAGatewaySaveError reports whether a frame is a save error telling the
// person to repair the storage and restart Omnipus.
func savAGatewaySaveError(t *testing.T, raw []byte) bool {
	t.Helper()
	if savAFrameType(t, raw) != "error" {
		return false
	}
	var frame generated.ErrorFrame
	require.NoError(t, json.Unmarshal(raw, &frame))
	lower := strings.ToLower(frame.Message)
	return strings.Contains(lower, "repair") && strings.Contains(lower, "restart")
}

// savAWaitDoneOrHold watches the bound user's frames while the final answer's
// confirmation is held: a done or a save error must not appear.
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

func TestDoneWaitsForTheFinalAnswerConfirmation(t *testing.T) {
	h := wu22GatewayFinalizeFixture(t)

	gate := make(chan struct{})
	var gateOnce sync.Once
	release := func() { gateOnce.Do(func() { close(gate) }) }
	t.Cleanup(release)
	reached := make(chan struct{})
	var reachedOnce sync.Once
	h.store.SetSyncChatFileForTest(func(f *os.File) error {
		if savAIsFinalTranscriptFile(f, h.sid) {
			reachedOnce.Do(func() { close(reached) })
			<-gate
		}
		return savARealSync(f)
	})

	final := make(chan error, 1)
	go func() {
		final <- h.streamer.Finalize(context.Background(), wu22GatewayFinalAnswer)
	}()

	// Wait until the final answer's confirmation is reached, or until a done
	// (or any frame) proves the gateway finished without it.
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

	frames := readFramesUntil(t, h.conn, 1, func(frame map[string]any) bool { return frame["type"] == "done" })
	done := wu22GatewayDoneFrames(t, frames)
	require.Len(t, done, 1, "one completion after the confirmation")
	require.NotNil(t, done[0].Stats)
	if done[0].Stats.TurnFailed != nil {
		assert.False(t, *done[0].Stats.TurnFailed, "a healthy turn kept waiting for its save must not report a failed turn")
	}
	entries, err := h.store.ReadTranscript(h.sid)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, wu22GatewayFinalAnswer, entries[0].Content)
}

func TestRefusedConfirmationGivesOneSaveErrorAndFailedDone(t *testing.T) {
	h := wu22GatewayFinalizeFixture(t)

	refusal := errors.New("simulated disk refusal")
	var calls atomic.Int32
	h.store.SetSyncChatFileForTest(func(f *os.File) error {
		if savAIsFinalTranscriptFile(f, h.sid) {
			calls.Add(1)
			return refusal
		}
		return savARealSync(f)
	})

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
	require.GreaterOrEqual(t, int(calls.Load()), 1,
		"disk confirmation of the final answer was never reached through the store's confirmation path (seam never reached)")
	require.Error(t, finalErr, "a refused confirmation must make Finalize return an error")

	frames := readFramesUntil(t, h.conn, 1, func(frame map[string]any) bool { return frame["type"] == "done" })

	done := wu22GatewayDoneFrames(t, frames)
	require.Len(t, done, 1, "the stream closes with exactly one done frame")
	require.NotNil(t, done[0].Stats)
	if assert.NotNil(t, done[0].Stats.TurnFailed, "a refused save must not close with an apparently successful done") {
		assert.True(t, *done[0].Stats.TurnFailed, "the done frame must report a failed turn")
	}

	errorRaws := framesOfType(t, frames, "error")
	require.Len(t, errorRaws, 1, "the person sees the save error exactly once")
	var errFrame generated.ErrorFrame
	require.NoError(t, json.Unmarshal(errorRaws[0], &errFrame))
	lower := strings.ToLower(errFrame.Message)
	assert.Contains(t, lower, "repair", "the save error must tell the person to repair the storage")
	assert.Contains(t, lower, "restart", "the save error must tell the person to restart Omnipus")
	assert.Contains(t, lower, "omnipus", "the save error must name Omnipus")
	assert.NotContains(t, lower, "simulated", "the raw failure cause must not reach the person")

	// One error before the done, and no invented replay terminator.
	errorIndex, doneIndex := -1, -1
	for i, raw := range frames {
		switch savAFrameType(t, raw) {
		case "error":
			if errorIndex == -1 {
				errorIndex = i
			}
		case "done":
			if doneIndex == -1 {
				doneIndex = i
			}
		}
	}
	require.NotEqual(t, -1, errorIndex)
	require.NotEqual(t, -1, doneIndex)
	assert.Less(t, errorIndex, doneIndex, "the save error must arrive before the failed done")
	assert.Empty(t, framesOfType(t, frames, "replay_message"), "a refused save must not add a replay terminator")
	assert.Empty(t, framesOfType(t, frames, "replay_done"), "a refused save must not add a replay terminator")

	assert.Error(t, h.store.WaitSaved(context.Background(), h.sid),
		"after the refusal the chat stays latched until restart")
}
