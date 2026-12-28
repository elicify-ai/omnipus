// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Behaviour under test: the first answer writes text after its send_message,
// and the sent text is delivered late, while the next answer is being written
// (before its first part, between its two parts, after its last part). After
// loading the chat again the newer answer is complete, exactly once. What the
// open tab, a second viewer and the reload get of the late text is measured
// and logged, not judged.
//
// The row uses only the clear_stall_test.go, clear_stall_late_send_test.go and
// clear_stall_late_reload_test.go helpers, so it can also run on the release.
//
// With LATE_FRAMES_DIR set, the frames the open tab received are written there
// as JSON, one new file per run, for the screen measurement.

import (
	"encoding/json"
	"fmt"
	"os"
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

const lateFollowupFirstText = "I have sent it."

type lateFollowupPoint int

const (
	lateBeforeFirstPart lateFollowupPoint = iota
	lateBetweenParts
	lateAfterLastPart
)

// lateFollowupDump writes what the open tab received from baseline on, in
// order. The "@@client_send" entries stand where the tab sent its questions.
func lateFollowupDump(t *testing.T, log *retryStopFrameLog, variant string, baseline, second int) {
	t.Helper()
	dir := os.Getenv("LATE_FRAMES_DIR")
	if dir == "" {
		return
	}
	entry := func(kind, content string) json.RawMessage {
		raw, err := json.Marshal(map[string]string{"type": kind, "content": content})
		require.NoError(t, err)
		return raw
	}
	frames := lateSendFrames(t, log)
	out := []json.RawMessage{entry("@@probe_text", clearStallProbeText), entry("@@client_send", lateSendFirstQuestion)}
	for i := baseline; i < len(frames); i++ {
		if i == second {
			out = append(out, entry("@@client_send", lateSendSecondQuestion))
		}
		out = append(out, json.RawMessage(frames[i].raw))
	}
	raw, err := json.Marshal(out)
	require.NoError(t, err)
	file, err := os.CreateTemp(dir, variant+"-*.json")
	require.NoError(t, err)
	_, err = file.Write(raw)
	require.NoError(t, err)
	require.NoError(t, file.Close())
}

// lateFollowupOrder is the order of the answers' parts as the tab got them.
func lateFollowupOrder(frames []lateSendFrame) string {
	var order []string
	for _, f := range frames {
		switch {
		case f.Type == "token" && f.Content == clearStallSentMessage:
			order = append(order, "LATE")
		case f.Type == "token" && f.Content == lateSendNewerStart:
			order = append(order, "newer-first-part")
		case f.Type == "token" && f.Content == lateSendNewerRest:
			order = append(order, "newer-last-part")
		case f.Type == "token" && strings.HasPrefix(f.Content, clearStallProbeText):
		case f.Type == "token":
			order = append(order, fmt.Sprintf("token(%q)", f.Content))
		case f.Type == "done":
			order = append(order, fmt.Sprintf("done(turn=%q)", f.TurnId))
		}
	}
	return strings.Join(order, ", ")
}

func runLateFollowup(t *testing.T, variant string, point lateFollowupPoint) {
	t.Helper()
	const newer = lateSendNewerStart + lateSendNewerRest
	// gates[p] holds the newer answer at the point p; only that one starts closed.
	var gates [3]chan struct{}
	var gateOnce [3]sync.Once
	open := func(i lateFollowupPoint) { gateOnce[i].Do(func() { close(gates[i]) }) }
	openAll := func() {
		for i := range gates {
			open(lateFollowupPoint(i))
		}
	}
	for i := range gates {
		gates[i] = make(chan struct{})
		if lateFollowupPoint(i) != point {
			open(lateFollowupPoint(i))
		}
	}
	asked := make(chan struct{})
	var askedOnce sync.Once
	var provider *clearStallProvider
	provider = newClearStallProvider(func(call int, onChunk func(string)) (*providers.LLMResponse, error) {
		second, toolResult := provider.holds(call, lateSendSecondQuestion)
		switch {
		case second:
			askedOnce.Do(func() { close(asked) })
			if onChunk != nil {
				<-gates[lateBeforeFirstPart]
				onChunk(lateSendNewerStart)
				<-gates[lateBetweenParts]
				onChunk(newer)
				<-gates[lateAfterLastPart]
			}
			return &providers.LLMResponse{Content: newer}, nil
		case !toolResult:
			return lateSendCall(), nil
		default: // the first turn's follow-up: it writes text after its send_message
			if onChunk != nil {
				onChunk(lateFollowupFirstText)
			}
			return &providers.LLMResponse{Content: lateFollowupFirstText}, nil
		}
	})
	env := newClearStallEnvWith(t, provider, clearStallOptions{slowContent: clearStallSentMessage, watchSettle: true})
	t.Cleanup(openAll) // runs before the environment shuts down
	sid, baseline := env.startChatAndBind(t, lateSendFirstQuestion)
	waitRetryStopSignal(t, env.slow.entered, "send_message delivery reaches the slow webchat Send")
	_, _, ok := env.log.waitDecodedWithin(baseline, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == lateFollowupFirstText
	})
	require.Truef(t, ok, "instrument: the first answer writes its text; frames: %s", env.log.describeFrom(baseline))
	waitForLifecycleState(t, env.al.GetSessionLifecycleStore(), sid, session.LifecycleCompleted)
	if env.canSettle {
		// Whether this shape of turn settles is part of what differs; do not require it.
		select {
		case <-env.settled:
			t.Log("MEASURED first turn: it said no fallback will follow")
		case <-time.After(3 * time.Second):
			t.Log("MEASURED first turn: it did not say that no fallback will follow (3s)")
		}
	}
	_, _, ok = env.log.waitDecodedWithin(baseline, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid
	})
	require.True(t, ok, "the first turn's end frame")

	second := env.log.snapshotLen()
	clearStallSendFrame(t, env.conn, gen.MessageFrame{
		Type: "message", AgentId: strPtr("mia"), SessionId: &sid,
		Content: lateSendSecondQuestion, Origin: &gen.SendOrigin{Kind: "chat", SessionId: &sid},
	})
	waitRetryStopSignal(t, asked, "the newer answer's model request")
	waitPart := func(content string) clearStallFrame {
		_, f, found := env.log.waitDecodedWithin(second, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
			return f.Type == "token" && f.Content == content
		})
		require.Truef(t, found, "the newer answer's part %q; frames: %s", content, env.log.describeFrom(second))
		return f
	}
	switch point {
	case lateBeforeFirstPart:
		_, _, found := env.log.waitDecodedWithin(second, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
			return f.Type == "turn_started"
		})
		require.Truef(t, found, "instrument: the tab has the newer turn's start; frames: %s", env.log.describeFrom(second))
	case lateBetweenParts:
		waitPart(lateSendNewerStart)
	case lateAfterLastPart:
		waitPart(lateSendNewerRest)
	}

	release := env.log.snapshotLen()
	env.slow.release()
	waitRetryStopSignal(t, env.slow.returned, "slow webchat Send returns after release")
	assert.NoError(t, env.slow.err(), "slow Send error")
	lateReloadMarker(t, env, env.log, sid, "behind the late message")
	t.Logf("MEASURED open tab: late text arrived %d time(s) at this point",
		env.log.countBetween(release, env.log.snapshotLen(), func(f clearStallFrame) bool {
			return f.Type == "token" && f.Content == clearStallSentMessage
		}))

	mid := lateReloadViewer(t, env, sid, "viewer in the middle of the newer answer")
	lateReloadMarker(t, env, mid, sid, "mid viewer at attach")
	midMessage, _ := lateSendShown(lateSendFrames(t, mid), clearStallSentMessage)
	openAll()
	start := waitPart(lateSendNewerStart)
	require.NotEmpty(t, start.MessageId, "instrument: the newer answer's message number")
	_, _, ok = env.log.waitDecodedWithin(second, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid && f.TurnId == start.TurnId
	})
	require.Truef(t, ok, "the newer answer's own done; frames: %s", env.log.describeFrom(second))
	lateReloadMarker(t, env, env.log, sid, "open tab after the newer answer")
	lateFollowupDump(t, env.log, variant, baseline, second)
	tab := lateSendFrames(t, env.log)[baseline:]
	t.Logf("MEASURED open tab order: %s", lateFollowupOrder(tab))
	tabLate, _ := lateSendShown(tab, clearStallSentMessage)
	tabWhole := lateReloadAnswer(t, env.log, start.MessageId)
	t.Logf("MEASURED open tab: late text %d time(s); newer answer under its own number %q, complete=%t",
		tabLate, tabWhole, tabWhole == newer)

	lateReloadMarker(t, env, mid, sid, "mid viewer after the newer answer")
	midWhole := lateReloadAnswer(t, mid, start.MessageId)
	t.Logf("MEASURED viewer attaching mid-answer: newer answer at its end %q, complete=%t, late text as a message %d time(s) at attach",
		midWhole, midWhole == newer, midMessage)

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

func TestChat_LateSendMessageAfterFirstAnswerText_NewerAnswerWholeAfterReload(t *testing.T) {
	for _, v := range []struct {
		name  string
		point lateFollowupPoint
	}{
		{"before-first-part", lateBeforeFirstPart},
		{"between-parts", lateBetweenParts},
		{"after-last-part", lateAfterLastPart},
	} {
		t.Run(v.name, func(t *testing.T) { runLateFollowup(t, v.name, v.point) })
	}
}
