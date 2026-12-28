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

	env := newClearStallEnvWith(t, provider, clearStallOptions{credentialStore: true})
	sid, _ := env.startChatAndBind(t, "Please sign in to my shop.")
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
// is delivered only after the turn has ended. The late frames still say which
// turn and which message they belong to.
func TestChat_SendMessageHeldPastTurnEnd_LateFramesKeepTurnAndMessageNumbers(t *testing.T) {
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
	require.Equal(t, end.TurnId, token.TurnId, "the late message carries its turn number")
	require.Equal(t, end.TurnId, done.TurnId, "the late done carries the turn number")
	require.NotEmpty(t, token.MessageId, "the late message carries its message number")
	require.Equal(t, token.MessageId, done.MessageId, "the late done carries the same message number")
}
