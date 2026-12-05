package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func p6SavedCompletion(t *testing.T, f *p6CompletionFixture) session.TranscriptEntry {
	t.Helper()
	entries, err := f.al.GetSessionStore().ReadTranscript(f.sid)
	require.NoError(t, err)
	var matches []session.TranscriptEntry
	for _, entry := range entries {
		if entry.Type == session.EntryTypeSystem && strings.Contains(entry.Content, p6CompletionMarker) {
			matches = append(matches, entry)
		}
	}
	require.Len(t, matches, 1, "one actual saved completion, not a fabricated expected frame")
	return matches[0]
}

// T-B1: the nonzero command's actual live gateway frame must match the saved
// error's identity and presentation; checking an internal event field alone
// would leave hubError's translation untested.
func TestP6B1_NonzeroCompletionPublishesSavedReplayError(t *testing.T) {
	f := newP6CompletionFixture(t, "webchat", 7)
	wake := f.complete()
	require.Contains(t, wake.Content, "finished (exit code 7)")
	saved := p6SavedCompletion(t, f)
	require.Equal(t, "error", saved.Status, "instrument: the actual completion was saved as an error")
	require.NotEmpty(t, saved.ID)
	var notices []map[string]any
	for _, frame := range f.drainFrames() {
		if strings.HasPrefix(stringValue(frame["type"]), "replay_") &&
			(strings.Contains(stringValue(frame["message"]), p6CompletionMarker) || strings.Contains(stringValue(frame["content"]), p6CompletionMarker)) {
			notices = append(notices, frame)
		}
	}
	require.Len(t, notices, 1, "B1: exactly one live completion notice")
	notice := notices[0]
	assert.Equal(t, "replay_error", notice["type"], "B1: error completions must not appear as neutral system replay_message rows live")
	assert.Equal(t, saved.ID, notice["entry_id"], "B1: live error identity equals the persisted entry id")
	assert.Equal(t, saved.Content, notice["message"], "B1: live error text equals the saved error text")
	assert.Equal(t, f.sid, notice["session_id"])
	assert.Equal(t, "error", notice["kind"])
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

// T-B2 includes the real outbound message produced by handleAsyncResult, not
// a hand-built message with whatever new suppression field a fix may add.
func TestP6B2_WebchatCompletionHasOneDeliveryAndConsumesStreamedFlag(t *testing.T) {
	for _, state := range []string{"absent", "consumed_by_earlier_outbound", "stale"} {
		t.Run(state, func(t *testing.T) {
			f := newP6CompletionFixture(t, "webchat", 0)
			probe := bus.OutboundMessage{Channel: "webchat", ChatID: f.sid, SessionID: f.sid, Content: "P6 ordinary outbound instrument"}
			// Positive instrument: this actual channel/hub produces token + done
			// for ordinary unsuppressed text before checking their absence.
			require.NoError(t, f.channel.Send(context.Background(), probe))
			control := f.drainFrames()
			require.Len(t, control, 2)
			require.Equal(t, "token", control[0]["type"])
			require.Equal(t, probe.Content, control[0]["content"])
			require.Equal(t, "done", control[1]["type"])
			if state != "absent" {
				f.channel.markStreamed(f.sid)
				if state == "consumed_by_earlier_outbound" {
					require.NoError(t, f.channel.Send(context.Background(), probe))
					require.Empty(t, f.drainFrames(), "the earlier outbound actually consumed a streamed flag")
				}
			}
			select {
			case <-f.turnDone:
				t.Fatal("HARNESS: this case must complete while the foreground turn is still open")
			default:
			}
			f.complete()
			f.sendOutbound() // production bus messages through the REAL webchat Send
			saved := p6SavedCompletion(t, f)
			assert.Empty(t, saved.Status, "B1 exit-zero control remains a non-error system entry")
			frames := f.drainFrames()
			notices, tokens, dones := 0, 0, 0
			for _, frame := range frames {
				switch frame["type"] {
				case "replay_message":
					if frame["id"] == saved.ID {
						notices++
						assert.Equal(t, "system", frame["role"])
						assert.Equal(t, saved.Content, frame["content"])
					}
				case "token":
					tokens++
				case "done":
					dones++
				}
			}
			assert.Equal(t, 1, notices, "B2: one live system completion with the saved identity")
			assert.Zero(t, tokens, "B2: the completion must not also arrive as assistant text")
			assert.Zero(t, dones, "B2: the completion must not also finalize an assistant fallback")
			// A stale streamed flag must be consumed, not bypassed by an early
			// return: the very next ordinary outbound must really be visible.
			require.NoError(t, f.channel.Send(context.Background(), probe))
			after := f.drainFrames()
			require.Len(t, after, 2, "B2: completion clears stale suppression for the next ordinary outbound")
			assert.Equal(t, "token", after[0]["type"])
			assert.Equal(t, probe.Content, after[0]["content"])
			assert.Equal(t, "done", after[1]["type"])
		})
	}
}

func TestP6B2_OtherChannelsKeepOrdinaryCompletionDelivery(t *testing.T) {
	f := newP6CompletionFixture(t, "telegram", 0)
	f.complete()
	var completions []bus.OutboundMessage
	for _, message := range f.sendOutbound() {
		if strings.Contains(message.Content, p6CompletionMarker) {
			completions = append(completions, message)
		}
	}
	require.Len(t, completions, 1, "B2: other channels still get their ordinary outbound completion")
	assert.Equal(t, "telegram", completions[0].Channel)
	assert.Equal(t, f.sid, completions[0].ChatID)
	assert.Contains(t, completions[0].Content, "finished (exit code 0)")
	// CHECK R2-3: these markers are webchat-only, not merely ignored by telegram.
	assert.False(t, completions[0].AsyncFeedbackLiveNotice, "B2: other-channel completion has no webchat live-notice marker")
	assert.False(t, completions[0].AsyncFeedbackFallback, "B2: successful other-channel persistence has no webchat fallback marker")
}

func TestP6B3_PersistFailureFallsBackWithoutUnsavedNoticeAndLogsError(t *testing.T) {
	f := newP6CompletionFixture(t, "webchat", 0)
	f.finishTurn() // no foreground writes can be confounded with the injected append failure
	f.drainFrames()
	f.sendOutbound()
	f.channel.markStreamed(f.sid) // the stale-flag case must not swallow fallback
	logPath := filepath.Join(t.TempDir(), "p6-b3.jsonl")
	oldLevel := logger.GetLevel()
	logger.SetLevel(logger.INFO)
	t.Cleanup(func() { logger.SetLevel(oldLevel) })
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)
	logger.ErrorCF("p6-test", "P6_LOG_INSTRUMENT", map[string]any{"session_id": f.sid, "tool_call_id": "instrument-only"})

	// Deterministic filesystem-edge failure (also works when tests run as
	// root): replace the actual append target with a directory. No store or
	// persistence helper is mocked. Restore before reading the transcript.
	path := filepath.Join(f.al.GetSessionStore().BaseDir(), f.sid, "transcript.jsonl")
	backup := path + ".p6-test-copy"
	require.NoError(t, os.Rename(path, backup))
	require.NoError(t, os.Mkdir(path, 0o700))
	restored := false
	restore := func() {
		if restored {
			return
		}
		require.NoError(t, os.Remove(path))
		require.NoError(t, os.Rename(backup, path))
		restored = true
	}
	t.Cleanup(restore)
	probe, probeErr := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if probe != nil {
		require.NoError(t, probe.Close())
	}
	var pathError *os.PathError
	require.ErrorAs(t, probeErr, &pathError, "instrument: the actual append target is unwritable")
	require.True(t, errors.Is(probeErr, pathError.Err))
	f.complete()
	assert.Empty(t, f.drainFrames(), "B3: failed persistence cannot emit an unsaved replay row")
	outbound := f.sendOutbound()
	var completions []bus.OutboundMessage
	for _, message := range outbound {
		if strings.Contains(message.Content, p6CompletionMarker) {
			completions = append(completions, message)
		}
	}
	require.Len(t, completions, 1, "B3: actual ordinary outbound fallback is still published")
	frames := f.drainFrames()
	assert.Len(t, frames, 2, "B3: fallback must reach the user even with a stale streamed flag")
	if len(frames) == 2 {
		assert.Equal(t, "token", frames[0]["type"])
		assert.Equal(t, completions[0].Content, frames[0]["content"])
		assert.Equal(t, "done", frames[1]["type"])
	}
	restore()
	entries, err := f.al.GetSessionStore().ReadTranscript(f.sid)
	require.NoError(t, err)
	for _, entry := range entries {
		assert.False(t, entry.Type == session.EntryTypeSystem && strings.Contains(entry.Content, p6CompletionMarker), "B3: completion really was not persisted")
	}
	p6AssertPersistenceErrorLog(t, logPath, f.sid, pathError.Err.Error())
}

func p6AssertPersistenceErrorLog(t *testing.T, path, sid, cause string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(raw), "P6_LOG_INSTRUMENT", "instrument: the real JSON log sink and reader are active")
	var diagnostics []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		if record["session_id"] == sid && record["tool_call_id"] == p6CompletionCall {
			diagnostics = append(diagnostics, record)
		}
	}
	require.Len(t, diagnostics, 1, "B3: one contextual persistence failure diagnostic")
	assert.Equal(t, "error", diagnostics[0]["level"], "B3: failed completion persistence requires ERROR severity, not WARN")
	assert.Contains(t, stringValue(diagnostics[0]["error"]), cause, "B3: keep the actual filesystem cause, not just written=false")
}
