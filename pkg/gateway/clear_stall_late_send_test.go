// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Behaviour under test: a send_message text reaches the browser exactly once,
// also when its delivery arrives late, and it never takes over or loses a
// newer answer. Each row then loads the chat again, in both ways a browser
// does it, and counts how often the text is there as a message. The only fake
// is the model edge; the wire, outbound Manager and webchat channel are the
// production implementations.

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

const (
	lateSendFirstQuestion  = "Answer me through send_message."
	lateSendSecondQuestion = "a second question"
	lateSendNewerStart     = "The newer answer starts here."
	lateSendNewerRest      = " And it goes on to its end."
	lateSendMidAnswer      = "And this is the rest of the answer."
)

// lateSendFrame adds the sequence number and the replay mode to the decoded frame.
type lateSendFrame struct {
	clearStallFrame
	Seq  int64  `json:"seq"`
	Mode string `json:"mode"`
	Role string `json:"role"`
	raw  string
}

func lateSendFrames(t *testing.T, log *retryStopFrameLog) []lateSendFrame {
	t.Helper()
	log.mu.Lock()
	defer log.mu.Unlock()
	out := make([]lateSendFrame, 0, len(log.frames))
	for _, raw := range log.frames {
		var f lateSendFrame
		require.NoError(t, json.Unmarshal(raw, &f), "frame: %s", raw)
		f.raw = string(raw)
		out = append(out, f)
	}
	return out
}

// lateSendPosition is the last sequence number the tab had seen at mark.
func lateSendPosition(t *testing.T, log *retryStopFrameLog, mark int) int64 {
	t.Helper()
	var last int64
	for _, f := range lateSendFrames(t, log)[:mark] {
		if f.Seq > last {
			last = f.Seq
		}
	}
	require.NotZero(t, last, "SETUP: the tab's position before the message")
	return last
}

// lateSendReload opens a new browser connection and loads the chat: from the
// saved history when since is nil, else only the frames missed after since.
// It returns every frame up to a marker sent behind the attach.
func lateSendReload(t *testing.T, env *clearStallEnv, sid, label string, since *int64) []lateSendFrame {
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
	attachFrame := map[string]any{"type": "attach_session", "session_id": sid}
	if since != nil {
		attachFrame["since_seq"] = *since
		attachFrame["boot_id"] = env.handler.hubs.bootID
	}
	clearStallSendFrame(t, conn, attachFrame)
	log.waitType(t, "catch_up_complete for "+label, "catch_up_complete")
	probe := clearStallProbeText + " " + label
	env.probe(t, sid, probe)
	_, _, ok := log.waitDecodedWithin(0, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == probe
	})
	require.Truef(t, ok, "the marker behind the attach (%s); frames: %s", label, log.describeFrom(0))
	return lateSendFrames(t, log)
}

// lateSendShown counts how often text is there as a message (live text or a
// saved message), and how often only inside a tool step.
func lateSendShown(frames []lateSendFrame, text string) (asMessage, inToolStep int) {
	for _, f := range frames {
		switch {
		case (f.Type == "token" || f.Type == "replay_message") && f.Content == text:
			asMessage++
		case strings.HasPrefix(f.Type, "tool_call") && strings.Contains(f.raw, text):
			inToolStep++
		}
	}
	return asMessage, inToolStep
}

// lateSendCheckReloads loads the chat in both ways and reports the counts.
// answer is the turn answer the saved history must hold exactly once.
func lateSendCheckReloads(t *testing.T, env *clearStallEnv, sid, answer string, position int64) {
	t.Helper()
	full := lateSendReload(t, env, sid, "full reload", nil)
	history := 0
	for _, f := range full {
		if f.Type == "replay_message" && f.Content == lateSendFirstQuestion {
			history++
		}
	}
	require.Equalf(t, 1, history, "instrument: the saved history was loaded; frames: %v", lateSendRaw(full))
	message, step := lateSendShown(full, clearStallSentMessage)
	t.Logf("MEASURED full reload: sent text as a message %d time(s), inside a tool step %d time(s)", message, step)
	// Zero is reported, not judged: only showing it twice is wrong here.
	assert.LessOrEqualf(t, message, 1, "full reload shows the sent text twice; frames: %v", lateSendRaw(full))
	answers, _ := lateSendShown(full, answer)
	t.Logf("MEASURED full reload: turn answer as a message %d time(s)", answers)
	assert.Equalf(t, 1, answers, "full reload: the turn answer once; frames: %v", lateSendRaw(full))

	missed := lateSendReload(t, env, sid, "reconnect", &position)
	incremental := false
	for _, f := range missed {
		if f.Type == "catch_up_complete" {
			incremental = f.Mode == "incremental"
		}
	}
	require.Truef(t, incremental, "instrument: only missed frames were sent; frames: %v", lateSendRaw(missed))
	message, step = lateSendShown(missed, clearStallSentMessage)
	t.Logf("MEASURED reconnect: sent text as a message %d time(s), inside a tool step %d time(s)", message, step)
	assert.Equalf(t, 1, message, "reconnect: the sent text once; frames: %v", lateSendRaw(missed))
}

func lateSendRaw(frames []lateSendFrame) []string {
	out := make([]string, 0, len(frames))
	for _, f := range frames {
		out = append(out, f.raw)
	}
	return out
}

func lateSendCall() *providers.LLMResponse {
	return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
		ID: "call-send", Type: "function", Name: "send_message",
		Arguments: map[string]any{"content": clearStallSentMessage},
	}}}
}

// runLateSendPastItsTurn holds the send_message delivery until a newer turn
// has started. releaseWhileWriting releases it after the newer answer's first
// part; otherwise after that answer has ended.
func runLateSendPastItsTurn(t *testing.T, releaseWhileWriting bool) {
	t.Helper()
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
	_, firstEnd, ok := env.log.waitDecodedWithin(baseline, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid
	})
	require.True(t, ok, "the first turn's end frame")
	require.NotEmpty(t, firstEnd.TurnId, "instrument: the first turn's number")

	second := env.log.snapshotLen()
	clearStallSendFrame(t, env.conn, gen.MessageFrame{
		Type: "message", AgentId: strPtr("mia"), SessionId: &sid,
		Content: lateSendSecondQuestion, Origin: &gen.SendOrigin{Kind: "chat", SessionId: &sid},
	})
	_, start, ok := env.log.waitDecodedWithin(second, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == lateSendNewerStart
	})
	require.Truef(t, ok, "the newer answer starts while the first message waits; frames: %s", env.log.describeFrom(second))
	require.NotEmpty(t, start.TurnId, "instrument: the newer turn's number")
	require.NotEqual(t, firstEnd.TurnId, start.TurnId)

	endsNewer := func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid && f.TurnId == start.TurnId
	}
	waitNewerEnd := func() clearStallFrame {
		_, end, found := env.log.waitDecodedWithin(second, clearStallWaitReplyWindow, endsNewer)
		require.Truef(t, found, "the newer answer's own done; frames: %s", env.log.describeFrom(second))
		return end
	}
	if !releaseWhileWriting {
		finishNewer()
		waitNewerEnd()
	}

	position := lateSendPosition(t, env.log, env.log.snapshotLen())
	release := env.log.snapshotLen()
	env.slow.release()
	waitRetryStopSignal(t, env.slow.returned, "slow webchat Send returns after release")
	assert.NoError(t, env.slow.err(), "slow Send error")
	probe := clearStallProbeText + " behind the late message"
	env.probe(t, sid, probe)
	probeIndex, _, ok := env.log.waitDecodedWithin(release, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == probe
	})
	require.True(t, ok, "the marker behind the outbound queue arrived")
	if releaseWhileWriting {
		assert.Equalf(t, 0, env.log.countBetween(second, probeIndex, endsNewer),
			"the late message does not end the newer answer; frames: %s", env.log.describeFrom(second))
		finishNewer()
	}
	end := waitNewerEnd()
	assert.Equal(t, start.MessageId, end.MessageId, "the newer done carries the newer message number")

	last := clearStallProbeText + " after both"
	env.probe(t, sid, last)
	lastIndex, _, ok := env.log.waitDecodedWithin(release, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == last
	})
	require.True(t, ok)
	for _, content := range []string{clearStallSentMessage, lateSendNewerStart, lateSendNewerRest} {
		assert.Equalf(t, 1, env.log.countBetween(baseline, lastIndex, func(f clearStallFrame) bool {
			return f.Type == "token" && f.Content == content
		}), "%q arrives exactly once; frames: %s", content, env.log.describeFrom(baseline))
	}
	assert.Equalf(t, 0, env.log.countBetween(baseline, lastIndex, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == newer
	}), "the newer answer is not sent again as one piece; frames: %s", env.log.describeFrom(baseline))
	for _, f := range lateSendFrames(t, env.log)[second:lastIndex] {
		switch {
		case f.Type == "token" && f.Content == lateSendNewerRest:
			assert.Equal(t, start.TurnId, f.TurnId, "the newer answer's later part: its own turn number")
			assert.Equal(t, start.MessageId, f.MessageId, "the newer answer's later part: its own message number")
		case f.Type == "token" && f.Content == clearStallSentMessage:
			assert.Contains(t, []string{"", firstEnd.TurnId}, f.TurnId, "late token: the first turn's number or none")
			if start.MessageId != "" {
				assert.NotEqual(t, start.MessageId, f.MessageId, "late token: not the newer message number")
			}
		}
	}

	lateSendCheckReloads(t, env, sid, newer, position)
}

func TestChat_LateSendMessageAfterNewerAnswer_OnceLiveAndAfterReload(t *testing.T) {
	runLateSendPastItsTurn(t, false)
}

func TestChat_LateSendMessageWhileNewerAnswerStreams_OnceLiveAndAfterReload(t *testing.T) {
	runLateSendPastItsTurn(t, true)
}

// The ordinary case, nothing held: the numbers to compare the late rows with.
func TestChat_MidTurnSendMessage_AfterReload(t *testing.T) {
	gate := make(chan struct{})
	var gateOnce sync.Once
	finish := func() { gateOnce.Do(func() { close(gate) }) }
	provider := newClearStallProvider(func(call int, onChunk func(string)) (*providers.LLMResponse, error) {
		if call == 0 {
			return lateSendCall(), nil
		}
		<-gate
		if onChunk != nil {
			onChunk(lateSendMidAnswer)
		}
		return &providers.LLMResponse{Content: lateSendMidAnswer}, nil
	})
	env := newClearStallEnv(t, provider, "")
	t.Cleanup(finish) // runs before the environment shuts down
	sid, baseline := env.startChatAndBind(t, lateSendFirstQuestion)
	position := lateSendPosition(t, env.log, baseline)
	_, _, ok := env.log.waitDecodedWithin(baseline, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == clearStallSentMessage
	})
	require.Truef(t, ok, "the sent message arrives while the turn runs; frames: %s", env.log.describeFrom(baseline))
	finish()
	answerIndex, _, ok := env.log.waitDecodedWithin(baseline, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == lateSendMidAnswer
	})
	require.Truef(t, ok, "the answer arrives; frames: %s", env.log.describeFrom(baseline))
	_, _, ok = env.log.waitDecodedWithin(answerIndex+1, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid
	})
	require.Truef(t, ok, "the answer's done; frames: %s", env.log.describeFrom(baseline))
	waitForLifecycleState(t, env.al.GetSessionLifecycleStore(), sid, session.LifecycleCompleted)
	probe := clearStallProbeText + " mid-turn live"
	env.probe(t, sid, probe)
	probeIndex, _, ok := env.log.waitDecodedWithin(baseline, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == probe
	})
	require.True(t, ok)
	assert.Equalf(t, 1, env.log.countBetween(baseline, probeIndex, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == clearStallSentMessage
	}), "live: the sent text once; frames: %s", env.log.describeFrom(baseline))

	lateSendCheckReloads(t, env, sid, lateSendMidAnswer, position)
}
