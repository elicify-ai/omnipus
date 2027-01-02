// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// The login card and the chat, seen from the browser: Stop instead of Cancel,
// a second account and another agent on the same chat, what a typed card value
// may reach, and the turn number on frames that arrive after the turn ended.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

const (
	cardNoteWireAnyNote   = "Note from Omnipus"
	cardNoteWireAnswer    = "Here is your answer."
	cardNoteWireSite      = "https://shop.example"
	cardNoteWireOtherSite = "https://bank.example"
)

func clearStallCardCall(id string, args map[string]any) *providers.LLMResponse {
	return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
		ID: id, Type: "function", Name: "request_secret", Arguments: args,
	}}}
}

// say sends one ordinary chat message and waits until the chat's answer to it
// is on the wire.
func (env *clearStallEnv) say(t *testing.T, sid, agentID, content, answer string) int {
	t.Helper()
	from := env.log.snapshotLen()
	clearStallSendFrame(t, env.conn, gen.MessageFrame{
		Type: "message", AgentId: strPtr(agentID), SessionId: &sid,
		Content: content, Origin: &gen.SendOrigin{Kind: "chat", SessionId: &sid},
	})
	_, _, ok := env.log.waitDecodedWithin(from, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == answer
	})
	require.Truef(t, ok, "no answer to %q; frames: %s", content, env.log.describeFrom(from))
	return from
}

func clearStallNoteLines(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, cardNoteWireAnyNote) {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	return lines
}

// The person presses Stop instead of Cancel, then /clear: the reply and the
// frame that ends "working" arrive exactly once, and the agent is told with
// the next message that the card was closed by the Stop.
func TestChat_TextThenCardThenStopThenClear_ReplyAndDoneArriveOnceAndStopIsTold(t *testing.T) {
	provider := newClearStallProvider(func(call int, onChunk func(string)) (*providers.LLMResponse, error) {
		switch call {
		case 0:
			if onChunk != nil {
				onChunk(clearStallNarration)
			}
			response := clearStallCardCall("call-card", map[string]any{"purpose": "OpenAI key", "endpoint": "https://api.openai.com/v1"})
			response.Content = clearStallNarration
			return response, nil
		default:
			return &providers.LLMResponse{Content: cardNoteWireAnswer}, nil
		}
	})
	env := newClearStallEnv(t, provider, "")
	sid, _ := env.startChatAndBind(t, "Please get my login key for the provider.")
	card := env.log.waitType(t, "secret card", "secret_request")
	waitForLifecycleState(t, env.al.GetSessionLifecycleStore(), sid, session.LifecycleCompleted)

	clearStallSendFrame(t, env.conn, gen.CancelFrame{
		Type: "cancel", SessionId: sid, ClientFrameId: strPtr("clear-stall-stop-1"),
		Origin: &gen.SendOrigin{Kind: "chat", SessionId: &sid},
	})
	require.Eventuallyf(t, func() bool {
		states := env.al.SecretRequests().Snapshot(clearStallUser, sid)
		return len(states) == 1 && states[0].State == "stopped"
	}, clearStallWaitReplyWindow, 20*time.Millisecond, "Stop closes the open card %s", card.RequestId)
	require.Equal(t, 1, provider.callCount(), "Stop starts no turn")
	clearBaseline := env.log.snapshotLen()

	env.sendClear(t, sid)
	clearIndex := env.waitClearReply(t, clearBaseline)
	_, _, hasDone := env.log.waitDecodedWithin(clearIndex+1, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid
	})
	require.Truef(t, hasDone, "no done after the /clear reply; frames: %s", env.log.describeFrom(clearBaseline))
	probe := clearStallProbeText + " stop"
	env.probe(t, sid, probe)
	probeIndex, _, ok := env.log.waitDecodedWithin(clearBaseline, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == probe
	})
	require.True(t, ok, "the marker behind the outbound queue arrived")
	require.Equalf(t, 1, env.log.countBetween(clearBaseline, probeIndex, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == clearStallClearReply
	}), "/clear reply count; frames: %s", env.log.describeFrom(clearBaseline))
	require.Equalf(t, 1, env.log.countBetween(clearBaseline, probeIndex, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid
	}), "done count after /clear; frames: %s", env.log.describeFrom(clearBaseline))

	env.say(t, sid, "mia", "and the key?", cardNoteWireAnswer)
	require.Equal(t, 2, provider.callCount())
	notes := clearStallNoteLines(provider.request(1))
	require.Lenf(t, notes, 1, "the next model request after Stop carries one note; notes: %q", notes)
	require.Contains(t, notes[0], "stopped", "the note says the Stop closed it")
	require.Contains(t, notes[0], "Nothing was stored.")
	require.NotContains(t, notes[0], "still open")
	require.NotContains(t, notes[0], "cancelled by the person")
}

// Another agent and a second account on the same chat number. The gateway
// refuses a message naming another agent. It does not refuse a second account,
// so there the scope is checked on what the model is given.
func TestChat_CardNoteSameChatOtherAgentAndOtherAccount(t *testing.T) {
	const otherUser = "clear-stall-second-account"
	provider := newClearStallProvider(func(call int, _ func(string)) (*providers.LLMResponse, error) {
		if call == 0 {
			return clearStallCardCall("call-card", map[string]any{"purpose": "OpenAI key", "endpoint": "https://api.openai.com/v1"}), nil
		}
		return &providers.LLMResponse{Content: fmt.Sprintf("answer %d", call)}, nil
	})
	env := newClearStallEnvWith(t, provider, clearStallOptions{otherUser: otherUser})
	sid, _ := env.startChatAndBind(t, "Please get my login key for the provider.")
	card := env.log.waitType(t, "secret card", "secret_request")
	waitForLifecycleState(t, env.al.GetSessionLifecycleStore(), sid, session.LifecycleCompleted)
	env.cancelCard(t, card.RequestId)

	refusedFrom := env.log.snapshotLen()
	clearStallSendFrame(t, env.conn, gen.MessageFrame{
		Type: "message", AgentId: strPtr("omnipus"), SessionId: &sid,
		Content: "another agent, same chat", Origin: &gen.SendOrigin{Kind: "chat", SessionId: &sid},
	})
	_, _, refused := env.log.waitDecodedWithin(refusedFrom, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "error"
	})
	require.Truef(t, refused, "a message naming another agent is refused; frames: %s", env.log.describeFrom(refusedFrom))
	require.Equal(t, 1, provider.callCount(), "the refused message reaches no model")

	other := dialIdleCancelBrowser(t, env.srv, env.otherCookie)
	drainAdmissionOneShot(t, other)
	require.NoError(t, other.SetReadDeadline(time.Time{}))
	otherLog := newRetryStopFrameLog()
	otherDone := make(chan struct{})
	go func() {
		defer close(otherDone)
		readClearStallSocket(t, other, otherLog)
	}()
	t.Cleanup(func() {
		_ = other.Close()
		<-otherDone
	})
	clearStallSendFrame(t, other, gen.MessageFrame{
		Type: "message", AgentId: strPtr("mia"), SessionId: &sid,
		Content: "a second account, same chat", Origin: &gen.SendOrigin{Kind: "chat", SessionId: &sid},
	})
	require.Eventuallyf(t, func() bool { return provider.callCount() == 2 }, clearStallWaitReplyWindow, 20*time.Millisecond,
		"the second account's message reaches the model; its frames: %s", otherLog.describeFrom(0))
	require.Contains(t, provider.request(1), "a second account, same chat", "instrument: this is the second account's request")
	notes := clearStallNoteLines(provider.request(1))
	require.Emptyf(t, notes, "the second account gets no card note; notes: %q", notes)
	waitForLifecycleState(t, env.al.GetSessionLifecycleStore(), sid, session.LifecycleCompleted)
	_, _, answered := env.log.waitDecodedWithin(0, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == "answer 1"
	})
	require.True(t, answered, "instrument: the second account's turn has ended")

	env.say(t, sid, "mia", "the owner writes", "answer 2")
	notes = clearStallNoteLines(provider.request(2))
	require.Lenf(t, notes, 1, "the card's owner still gets the note once; notes: %q", notes)
	require.Contains(t, notes[0], "was cancelled by the person. Nothing was stored.")
}

func (env *clearStallEnv) saveCard(t *testing.T, requestID string, values map[string]string) {
	t.Helper()
	body, err := json.Marshal(gen.SecretSubmitRequest{Values: &values})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/secret-requests/"+requestID+"/submit", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", middleware.SessionCookieName+"="+env.cookie)
	req.RemoteAddr = uniqueTestSourceIP()
	req = req.WithContext(context.WithValue(req.Context(), ctxkey.ConfigContextKey{}, env.al.GetConfig()))
	rec := httptest.NewRecorder()
	env.mux.ServeHTTP(rec, req)
	require.Equalf(t, http.StatusOK, rec.Code, "save card: HTTP body %s", rec.Body.String())
	require.NotContains(t, rec.Body.String(), values["password"], "the answer to Save never echoes the password")
}

// Invented values are typed into a real login card and saved; a second card is
// cancelled so a note is live. Neither the typed values nor the note show up in
// any browser frame or in the request debug log.
func TestChat_CardValuesAndNoteStayOutOfFramesAndRequestLog(t *testing.T) {
	const (
		typedUser     = "invented-user-Qm7-card-field"
		typedPassword = "invented-password-Zt9-card-field"
		lastMessage   = "so what now?"
	)
	provider := newClearStallProvider(func(call int, _ func(string)) (*providers.LLMResponse, error) {
		switch call {
		case 0:
			return clearStallCardCall("call-first-card", map[string]any{"purpose": "Check the account", "website": cardNoteWireSite}), nil
		case 2:
			return clearStallCardCall("call-second-card", map[string]any{"purpose": "Check the other account", "website": cardNoteWireOtherSite}), nil
		default:
			return &providers.LLMResponse{Content: fmt.Sprintf("answer %d", call)}, nil
		}
	})
	logPath := filepath.Join(t.TempDir(), "request-debug.log")
	level := logger.GetLevel()
	logger.SetLevel(logger.DEBUG)
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(func() { logger.DisableFileLogging(); logger.SetLevel(level) })

	env := newClearStallEnvWith(t, provider, clearStallOptions{credentialStore: true, workspaceChat: true})
	sid, _ := env.startChatAndBind(t, "Please sign in to my shop.")
	meta, err := env.al.ResolveSessionStore(sid).GetMeta(sid)
	require.NoError(t, err)
	require.Equal(t, env.workspaceID, meta.WorkspaceID, "SETUP: the chat is in the workspace")
	first := env.log.waitType(t, "first login card", "secret_request")
	waitForLifecycleState(t, env.al.GetSessionLifecycleStore(), sid, session.LifecycleCompleted)
	env.saveCard(t, first.RequestId, map[string]string{"username": typedUser, "password": typedPassword})
	_, _, goneOn := env.log.waitDecodedWithin(0, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == "answer 1"
	})
	require.Truef(t, goneOn, "the agent goes on after Save; frames: %s", env.log.describeFrom(0))
	waitForLifecycleState(t, env.al.GetSessionLifecycleStore(), sid, session.LifecycleCompleted)

	from := env.log.snapshotLen()
	clearStallSendFrame(t, env.conn, gen.MessageFrame{
		Type: "message", AgentId: strPtr("mia"), SessionId: &sid,
		Content: "now the bank", Origin: &gen.SendOrigin{Kind: "chat", SessionId: &sid},
	})
	_, second, ok := env.log.waitDecodedWithin(from, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "secret_request" && f.RequestId != first.RequestId
	})
	require.Truef(t, ok, "second login card; frames: %s", env.log.describeFrom(from))
	waitForLifecycleState(t, env.al.GetSessionLifecycleStore(), sid, session.LifecycleCompleted)
	env.cancelCard(t, second.RequestId)

	env.say(t, sid, "mia", lastMessage, "answer 3")
	notes := clearStallNoteLines(provider.request(3))
	require.Equalf(t, []string{"Note from Omnipus: the login card for " + cardNoteWireOtherSite + " was cancelled by the person. Nothing was stored."},
		notes, "instrument: a note is live in this request")
	for call := range provider.callCount() {
		require.NotContains(t, provider.request(call), typedUser, "the typed user name never goes to the model (call %d)", call+1)
		require.NotContains(t, provider.request(call), typedPassword, "the typed password never goes to the model (call %d)", call+1)
	}
	probe := clearStallProbeText + " privacy"
	env.probe(t, sid, probe)
	env.log.waitMatch(t, "marker behind the outbound queue", func(frames [][]byte) ([]byte, bool) {
		for _, raw := range frames {
			if clearStallDecode(raw).Content == probe {
				return raw, true
			}
		}
		return nil, false
	})
	for _, raw := range env.log.snapshot() {
		for _, private := range []string{typedUser, typedPassword, cardNoteWireAnyNote} {
			require.NotContains(t, string(raw), private, "browser frame")
		}
	}
	logger.DisableFileLogging()
	raw, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Contains(t, string(raw), "Full LLM request", "instrument: the request debug log was written")
	require.Contains(t, string(raw), lastMessage, "instrument: the noted request is in the log")
	for _, private := range []string{typedUser, typedPassword, cardNoteWireAnyNote} {
		require.NotContains(t, string(raw), private, "request debug log")
	}
}

// The agent answers with send_message and ends without text, and that message
// is delivered only after the turn has ended: it arrives whole, once, with one
// done. Its frames carry no number because the turn's own number is settled
// when it ends.
func TestChat_SendMessageHeldPastTurnEnd_LateFramesCarryNoTurnOrMessageNumber(t *testing.T) {
	provider := newClearStallProvider(func(call int, _ func(string)) (*providers.LLMResponse, error) {
		if call == 0 {
			return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
				ID: "call-send", Type: "function", Name: "send_message",
				Arguments: map[string]any{"content": clearStallSentMessage},
			}}}, nil
		}
		return &providers.LLMResponse{Content: ""}, nil
	})
	env := newClearStallEnvWith(t, provider, clearStallOptions{slowContent: clearStallSentMessage, watchSettle: true})
	sid, baseline := env.startChatAndBind(t, "Answer me through send_message.")

	waitRetryStopSignal(t, env.slow.entered, "send_message delivery reaches the slow webchat Send")
	waitForLifecycleState(t, env.al.GetSessionLifecycleStore(), sid, session.LifecycleCompleted)
	if env.canSettle {
		waitRetryStopSignal(t, env.settled, "the finished turn says no fallback will follow")
	} else {
		time.Sleep(time.Second) // no end-of-turn hand-off in this code; let the turn's tail run
	}
	release := env.log.snapshotLen()
	env.slow.release()
	waitRetryStopSignal(t, env.slow.returned, "slow webchat Send returns after release")
	require.NoError(t, env.slow.err(), "slow Send error")

	tokenIndex, token, ok := env.log.waitDecodedWithin(release, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == clearStallSentMessage
	})
	require.Truef(t, ok, "the held message arrives; frames: %s", env.log.describeFrom(baseline))
	_, done, ok := env.log.waitDecodedWithin(tokenIndex+1, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid
	})
	require.Truef(t, ok, "its done arrives; frames: %s", env.log.describeFrom(baseline))

	// The turn's own end frame, published before the release, names the turn.
	endIndex, end, ok := env.log.waitDecodedWithin(baseline, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid
	})
	require.True(t, ok)
	require.Lessf(t, endIndex, release, "instrument: the turn ended before the delivery; frames: %s", env.log.describeFrom(baseline))
	require.NotEmpty(t, end.TurnId, "instrument: the turn's end frame has a turn number")
	require.Empty(t, token.TurnId, "the late message carries no turn number")
	require.Empty(t, done.TurnId, "the late done carries no turn number")
	require.Empty(t, token.MessageId, "the late message carries no message number")
	require.Empty(t, done.MessageId, "the late done carries no message number")

	probe := clearStallProbeText + " late"
	env.probe(t, sid, probe)
	probeIndex, _, ok := env.log.waitDecodedWithin(release, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == probe
	})
	require.True(t, ok, "the marker behind the outbound queue arrived")
	require.Equalf(t, 1, env.log.countBetween(baseline, probeIndex, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == clearStallSentMessage
	}), "the late text arrives complete and exactly once; frames: %s", env.log.describeFrom(baseline))
	require.Equalf(t, 1, env.log.countBetween(release, probeIndex, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid
	}), "exactly one done for the late text; frames: %s", env.log.describeFrom(release))
}

// A website login belongs to one agent in one workspace: a chat without a
// workspace is refused with that sentence and shows no card.
func TestChat_WebsiteCardInAChatWithoutWorkspaceIsRefusedAndShowsNoCard(t *testing.T) {
	provider := newClearStallProvider(func(call int, _ func(string)) (*providers.LLMResponse, error) {
		if call == 0 {
			return clearStallCardCall("call-card", map[string]any{"purpose": "Check the account", "website": cardNoteWireSite}), nil
		}
		return &providers.LLMResponse{Content: cardNoteWireAnswer}, nil
	})
	env := newClearStallEnvWith(t, provider, clearStallOptions{credentialStore: true})
	sid, baseline := env.startChatAndBind(t, "Please sign in to my shop.")
	_, _, answered := env.log.waitDecodedWithin(baseline, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == cardNoteWireAnswer
	})
	require.Truef(t, answered, "the turn goes on after the refusal; frames: %s", env.log.describeFrom(baseline))
	require.Contains(t, provider.request(1),
		"a website login belongs to one agent in one workspace; this chat has no workspace", "the agent is told why")
	probe := clearStallProbeText + " no card"
	env.probe(t, sid, probe)
	probeIndex, _, ok := env.log.waitDecodedWithin(baseline, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == probe
	})
	require.True(t, ok, "the marker behind the outbound queue arrived")
	require.Zerof(t, env.log.countBetween(0, probeIndex, func(f clearStallFrame) bool {
		return f.Type == "secret_request"
	}), "no card appears; frames: %s", env.log.describeFrom(0))
	require.Empty(t, env.al.SecretRequests().Snapshot(clearStallUser, sid), "no card is saved")
}

// A second turn starts while the first turn's send_message is still waiting to
// be delivered. Every frame carries its own turn's numbers or none.
func TestChat_SecondTurnWhileMessageHeld_EachFrameHasItsOwnNumberOrNone(t *testing.T) {
	const secondAnswer = "This is the second answer."
	var provider *clearStallProvider
	provider = newClearStallProvider(func(call int, onChunk func(string)) (*providers.LLMResponse, error) {
		second, toolResult := provider.holds(call, "a second question")
		switch {
		case second:
			if onChunk != nil {
				onChunk(secondAnswer)
			}
			return &providers.LLMResponse{Content: secondAnswer}, nil
		case !toolResult:
			return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
				ID: "call-send", Type: "function", Name: "send_message",
				Arguments: map[string]any{"content": clearStallSentMessage},
			}}}, nil
		default: // the first turn's follow-up, and its one retry: no text
			return &providers.LLMResponse{Content: ""}, nil
		}
	})
	env := newClearStallEnvWith(t, provider, clearStallOptions{slowContent: clearStallSentMessage, watchSettle: true})
	sid, baseline := env.startChatAndBind(t, "Answer me through send_message.")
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

	second := env.say(t, sid, "mia", "a second question", secondAnswer)
	_, secondToken, ok := env.log.waitDecodedWithin(second, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == secondAnswer
	})
	require.True(t, ok)
	require.NotEmpty(t, secondToken.TurnId, "instrument: the second turn's number")
	require.NotEqual(t, firstEnd.TurnId, secondToken.TurnId, "the second answer does not carry the first turn's number")
	_, secondEnd, ok := env.log.waitDecodedWithin(second, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid
	})
	require.Truef(t, ok, "the second turn ends while the first message waits; frames: %s", env.log.describeFrom(second))
	require.Contains(t, []string{"", secondToken.TurnId}, secondEnd.TurnId, "the second done: its own number or none")

	release := env.log.snapshotLen()
	env.slow.release()
	waitRetryStopSignal(t, env.slow.returned, "slow webchat Send returns after release")
	require.NoError(t, env.slow.err(), "slow Send error")
	probe := clearStallProbeText + " two turns"
	env.probe(t, sid, probe)
	probeIndex, _, ok := env.log.waitDecodedWithin(release, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == probe
	})
	require.True(t, ok, "the marker behind the outbound queue arrived")
	for _, content := range []string{clearStallSentMessage, secondAnswer} {
		require.Equalf(t, 1, env.log.countBetween(baseline, probeIndex, func(f clearStallFrame) bool {
			return f.Type == "token" && f.Content == content
		}), "%q arrives exactly once; frames: %s", content, env.log.describeFrom(baseline))
	}
	lateIndex, late, ok := env.log.waitDecodedWithin(release, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == clearStallSentMessage
	})
	require.True(t, ok)
	_, lateDone, ok := env.log.waitDecodedWithin(lateIndex+1, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid
	})
	require.Truef(t, ok, "the held message's done; frames: %s", env.log.describeFrom(release))
	for _, f := range []clearStallFrame{late, lateDone} {
		require.Containsf(t, []string{"", firstEnd.TurnId}, f.TurnId, "late %s: the first turn's number or none", f.Type)
		if secondToken.MessageId != "" {
			require.NotEqualf(t, secondToken.MessageId, f.MessageId, "late %s: not the second answer's message number", f.Type)
		}
	}
}

// After a turn that ended without text, a command that is refused without any
// turn must not be sent out under that old turn's numbers.
func TestChat_RefusalWithoutTurnAfterSilentTurnCarriesNoOldNumber(t *testing.T) {
	const refusal = "Use the effort chip next to the model in the web chat. Effort isn't available in omnipus run yet."
	provider := newClearStallProvider(func(call int, _ func(string)) (*providers.LLMResponse, error) {
		if call == 0 {
			return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
				ID: "call-send", Type: "function", Name: "send_message",
				Arguments: map[string]any{"content": clearStallSentMessage},
			}}}, nil
		}
		return &providers.LLMResponse{Content: ""}, nil
	})
	env := newClearStallEnvWith(t, provider, clearStallOptions{watchSettle: true})
	sid, baseline := env.startChatAndBind(t, "Answer me through send_message.")
	_, _, sent := env.log.waitDecodedWithin(baseline, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == clearStallSentMessage
	})
	require.Truef(t, sent, "the sent message arrives; frames: %s", env.log.describeFrom(baseline))
	waitForLifecycleState(t, env.al.GetSessionLifecycleStore(), sid, session.LifecycleCompleted)
	if env.canSettle {
		waitRetryStopSignal(t, env.settled, "the silent turn says no fallback will follow")
	} else {
		time.Sleep(time.Second) // no end-of-turn hand-off in this code; let the turn's tail run
	}
	// The turn can settle before its frames have reached the log: wait for one
	// that carries its number before copying what has arrived.
	_, _, numbered := env.log.waitDecodedWithin(0, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.TurnId != ""
	})
	require.Truef(t, numbered, "instrument: a frame with the silent turn's number arrives; frames: %s", env.log.describeFrom(0))
	before := env.log.snapshotLen()
	oldTurns := map[string]bool{}
	oldMessages := map[string]bool{}
	for _, raw := range env.log.snapshot()[:before] {
		f := clearStallDecode(raw)
		if f.TurnId != "" {
			oldTurns[f.TurnId] = true
		}
		if f.MessageId != "" {
			oldMessages[f.MessageId] = true
		}
	}
	require.NotEmpty(t, oldTurns, "instrument: the silent turn has a number")

	calls := provider.callCount()
	env.say(t, sid, "mia", "/effort high", refusal)
	tokenIndex, token, ok := env.log.waitDecodedWithin(before, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == refusal
	})
	require.True(t, ok)
	_, done, ok := env.log.waitDecodedWithin(tokenIndex+1, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid
	})
	require.Truef(t, ok, "the refusal's done; frames: %s", env.log.describeFrom(before))
	require.Equal(t, calls, provider.callCount(), "instrument: the refusal starts no turn")
	for _, f := range []clearStallFrame{token, done} {
		require.Falsef(t, oldTurns[f.TurnId], "%s carries the old turn number %q", f.Type, f.TurnId)
		require.Falsef(t, oldMessages[f.MessageId], "%s carries the old message number %q", f.Type, f.MessageId)
	}
}

// A send_message delivered while its own turn is still running goes out with
// no turn or message number, as in the release: the streamer records them only
// when the turn ends. The answer the same turn then streams has the turn's
// number, on its text and on its done.
func TestChat_SendMessageDeliveredMidTurn_NoNumbersThenNumberedAnswer(t *testing.T) {
	const finalAnswer = "And this is the rest of the answer."
	answerGate := make(chan struct{})
	var answerOnce sync.Once
	releaseAnswer := func() { answerOnce.Do(func() { close(answerGate) }) }
	provider := newClearStallProvider(func(call int, onChunk func(string)) (*providers.LLMResponse, error) {
		if call == 0 {
			return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
				ID: "call-send", Type: "function", Name: "send_message",
				Arguments: map[string]any{"content": clearStallSentMessage},
			}}}, nil
		}
		<-answerGate
		if onChunk != nil {
			onChunk(finalAnswer)
		}
		return &providers.LLMResponse{Content: finalAnswer}, nil
	})
	env := newClearStallEnv(t, provider, "")
	t.Cleanup(releaseAnswer) // runs before the environment shuts down
	sid, baseline := env.startChatAndBind(t, "Send me a first word, then answer.")

	sentIndex, sent, ok := env.log.waitDecodedWithin(baseline, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == clearStallSentMessage
	})
	require.Truef(t, ok, "the sent message arrives while the turn runs; frames: %s", env.log.describeFrom(baseline))
	_, sentDone, ok := env.log.waitDecodedWithin(sentIndex+1, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid
	})
	require.Truef(t, ok, "its done arrives while the turn runs; frames: %s", env.log.describeFrom(baseline))
	for _, f := range []clearStallFrame{sent, sentDone} {
		require.Emptyf(t, f.TurnId, "the sent message's %s carries no turn number", f.Type)
		require.Emptyf(t, f.MessageId, "the sent message's %s carries no message number", f.Type)
	}

	release := env.log.snapshotLen()
	releaseAnswer()
	answerIndex, answer, ok := env.log.waitDecodedWithin(release, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == finalAnswer
	})
	require.Truef(t, ok, "the later answer arrives; frames: %s", env.log.describeFrom(baseline))
	_, answerDone, ok := env.log.waitDecodedWithin(answerIndex+1, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "done" && f.SessionId == sid
	})
	require.Truef(t, ok, "the later answer's done; frames: %s", env.log.describeFrom(baseline))
	require.NotEmpty(t, answer.TurnId, "the answer carries the turn's number")
	require.Equal(t, answer.TurnId, answerDone.TurnId, "its done carries the same turn number")
	require.Equal(t, answer.MessageId, answerDone.MessageId, "its done carries the same message number")
	waitForLifecycleState(t, env.al.GetSessionLifecycleStore(), sid, session.LifecycleCompleted)
	entries, err := env.al.ResolveSessionStore(sid).ReadTranscript(sid)
	require.NoError(t, err)
	savedTurn := ""
	for _, entry := range entries {
		if entry.Content == finalAnswer {
			savedTurn = entry.TurnID
		}
	}
	require.Equal(t, savedTurn, answer.TurnId, "the number on the wire is the number of the turn that saved the answer")

	probe := clearStallProbeText + " mid-turn"
	env.probe(t, sid, probe)
	probeIndex, _, ok := env.log.waitDecodedWithin(release, clearStallWaitReplyWindow, func(f clearStallFrame) bool {
		return f.Type == "token" && f.Content == probe
	})
	require.True(t, ok, "the marker behind the outbound queue arrived")
	for _, content := range []string{clearStallSentMessage, finalAnswer} {
		require.Equalf(t, 1, env.log.countBetween(baseline, probeIndex, func(f clearStallFrame) bool {
			return f.Type == "token" && f.Content == content
		}), "%q arrives complete and exactly once; frames: %s", content, env.log.describeFrom(baseline))
	}
	require.Equal(t, 2, provider.callCount(), "one turn: the tool call, then the answer")
}
