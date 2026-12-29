// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Behaviour under test: a held send_message text of an ended turn is let
// through while the next answer is still being written. After that answer has
// ended, loading the chat again shows it complete, exactly once. What happens
// to the late text itself, and what a second viewer gets who attaches while
// the newer answer is being written, is measured and logged, not judged.
//
// The row uses only the clear_stall_test.go and clear_stall_late_send_test.go
// helpers, so it can also run on the release.

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// lateReloadViewer attaches a second browser connection without a position,
// waits until the attach is through, and keeps reading.
func lateReloadViewer(t *testing.T, env *clearStallEnv, sid, label string) *retryStopFrameLog {
	t.Helper()
	conn := dialIdleCancelBrowser(t, env.srv, env.cookie)
	drainAdmissionOneShot(t, conn)
	require.NoError(t, conn.SetReadDeadline(time.Time{}))
	log := newRetryStopFrameLog()
	done := make(chan struct{})
	go func() {
		defer close(done)
		readClearStallSocket(t, conn, log)
	}()
	t.Cleanup(func() { // runs before the environment shuts down
		_ = conn.Close()
		<-done
	})
	clearStallSendFrame(t, conn, gen.AttachSessionFrame{Type: "attach_session", SessionId: sid})
	log.waitType(t, "catch_up_complete for "+label, "catch_up_complete")
	return log
}

// lateReloadMarker sends a marker through the outbound queue and waits until
// the connection behind log has it.
func lateReloadMarker(t *testing.T, env *clearStallEnv, log *retryStopFrameLog, sid, label string) {
	t.Helper()
	probe := clearStallProbeText + " " + label
	env.probe(t, sid, probe)
	_, _, ok := log.waitDecodedWithin(0, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == probe
	})
	require.Truef(t, ok, "the marker %q; frames: %s", label, log.describeFrom(0))
}

// lateReloadAnswer is the text a viewer holds for the message messageID: a
// token with replace takes the place of what is there, others are appended.
func lateReloadAnswer(t *testing.T, log *retryStopFrameLog, messageID string) string {
	t.Helper()
	text := ""
	for _, f := range lateSendFrames(t, log) {
		if f.Type != "token" || f.MessageId != messageID {
			continue
		}
		var body struct {
			Replace bool `json:"replace"`
		}
		require.NoError(t, json.Unmarshal([]byte(f.raw), &body))
		if body.Replace {
			text = ""
		}
		text += f.Content
	}
	return text
}

func TestChat_LateSendMessageMidNewerAnswer_NewerAnswerWholeAfterReload(t *testing.T) {
	const newer = lateSendNewerStart + lateSendNewerRest
	gate := make(chan struct{})
	var gateOnce sync.Once
	finishNewer := func() { gateOnce.Do(func() { close(gate) }) }
	var provider *clearStallProvider
	provider = newClearStallProvider(func(call int, onChunk func(string)) (*providers.LLMResponse, error) {
		second, toolResult := provider.holds(call, lateSendSecondQuestion)
		switch {
		case second:
			if onChunk != nil {
				onChunk(lateSendNewerStart)
				<-gate
				onChunk(newer)
			}
			return &providers.LLMResponse{Content: newer}, nil
		case !toolResult:
			return lateSendCall(), nil
		default: // the first turn's follow-up, and its one retry: no text
			return &providers.LLMResponse{Content: ""}, nil
		}
	})
	env := newClearStallEnvWith(t, provider, clearStallOptions{slowContent: clearStallSentMessage, watchSettle: true})
	t.Cleanup(finishNewer) // runs before the environment shuts down
	sid, baseline := env.startChatAndBind(t, lateSendFirstQuestion)
	waitRetryStopSignal(t, env.slow.entered, "send_message delivery reaches the slow webchat Send")
	waitForLifecycleState(t, env.al.GetSessionLifecycleStore(), sid, session.LifecycleCompleted)
	if env.canSettle {
		waitRetryStopSignal(t, env.settled, "the first turn says no fallback will follow")
	}
	_, _, ok := env.log.waitDecodedWithin(baseline, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid
	})
	require.True(t, ok, "the first turn's end frame")

	second := env.log.snapshotLen()
	clearStallSendFrame(t, env.conn, gen.MessageFrame{
		Type: "message", AgentId: strPtr("mia"), SessionId: &sid,
		Content: lateSendSecondQuestion, Origin: &gen.SendOrigin{Kind: "chat", SessionId: &sid},
	})
	_, start, ok := env.log.waitDecodedWithin(second, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == lateSendNewerStart
	})
	require.Truef(t, ok, "the newer answer starts while the first message waits; frames: %s", env.log.describeFrom(second))
	require.NotEmpty(t, start.MessageId, "instrument: the newer answer's message number")

	// Instrument: before the late message, a second viewer gets the start.
	before := lateReloadViewer(t, env, sid, "viewer before the late message")
	require.Equal(t, lateSendNewerStart, lateReloadAnswer(t, before, start.MessageId),
		"instrument: the live snapshot holds the newer answer so far")

	release := env.log.snapshotLen()
	env.slow.release()
	waitRetryStopSignal(t, env.slow.returned, "slow webchat Send returns after release")
	assert.NoError(t, env.slow.err(), "slow Send error")
	lateReloadMarker(t, env, env.log, sid, "behind the late message")
	t.Logf("MEASURED first tab: late text arrived %d time(s) in the middle of the newer answer",
		env.log.countBetween(release, env.log.snapshotLen(), func(f clearStallFrame) bool {
			return f.Type == "token" && f.Content == clearStallSentMessage
		}))

	mid := lateReloadViewer(t, env, sid, "viewer in the middle of the newer answer")
	midStart := lateReloadAnswer(t, mid, start.MessageId)
	message, _ := lateSendShown(lateSendFrames(t, mid), clearStallSentMessage)
	t.Logf("MEASURED viewer attaching mid-answer: newer answer so far %q, late text as a message %d time(s)", midStart, message)

	finishNewer()
	_, _, ok = env.log.waitDecodedWithin(second, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid && f.TurnId == start.TurnId
	})
	require.Truef(t, ok, "the newer answer's own done; frames: %s", env.log.describeFrom(second))
	lateReloadMarker(t, env, mid, sid, "mid viewer after the newer answer")
	midWhole := lateReloadAnswer(t, mid, start.MessageId)
	t.Logf("MEASURED viewer attaching mid-answer: newer answer at its end %q, complete=%t", midWhole, midWhole == newer)

	after := lateReloadViewer(t, env, sid, "reload after the newer answer")
	lateReloadMarker(t, env, after, sid, "behind the reload")
	frames := lateSendFrames(t, after)
	history := 0
	for _, f := range frames {
		if f.Type == "replay_message" && f.Content == lateSendFirstQuestion {
			history++
		}
	}
	require.Equalf(t, 1, history, "instrument: the saved history was loaded; frames: %v", lateSendRaw(frames))
	message, step := lateSendShown(frames, clearStallSentMessage)
	t.Logf("MEASURED reload after the newer answer: late text as a message %d time(s), inside a tool step %d time(s)", message, step)
	var parts []string
	for _, f := range frames {
		if (f.Type == "replay_message" || f.Type == "token") &&
			(strings.Contains(f.Content, lateSendNewerStart) || strings.Contains(f.Content, strings.TrimSpace(lateSendNewerRest))) {
			parts = append(parts, f.Content)
		}
	}
	assert.Equalf(t, []string{newer}, parts, "after the reload the newer answer is complete, exactly once; frames: %v",
		lateSendRaw(frames))
}
