package gateway

// #1931 T-20 / Sc 1, FR-002/008: a real WebSocket + HTTP streaming
// provider; legacy Main loaded from disk, never a non-Main substitute.
import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

func TestWSRedirect1931_MainChatRedirectFrameIsAcceptedAndStreamsInChat(t *testing.T) {
	model := &sseModel{started: make(chan struct{}, 2), hungUp: make(chan struct{}, 2), finished: make(chan struct{}, 2)}
	endpoint := httptest.NewServer(model)
	t.Cleanup(endpoint.Close)
	provider, err := providers.NewHTTPProviderWithTimeouts("test-key", endpoint.URL, "", "", 60, 0, nil)
	require.NoError(t, err)
	srv, al, token := newRedirectStreamServer(t, provider)
	// Main access requires a persisted workspace with its eligible member;
	// merely creating a Main-shaped directory is not a reachable Main.
	(&u1Env{home: os.Getenv("OMNIPUS_HOME")}).seedWorkspace(t, "default", true, "mia")
	store := al.GetSessionStore()
	main, err := store.GetOrCreateMainSession("default", "mia")
	require.NoError(t, err)
	set1931StoredChannel(t, store, main.ID, "main")
	meta, err := store.GetMeta(main.ID)
	require.NoError(t, err)
	require.Equal(t, session.SessionTypeMain, meta.Type)
	require.Equal(t, "main", meta.Channel)
	conn := dialTestWS(t, srv)
	t.Cleanup(func() { _ = conn.Close() }) // soReaderFor also closes on cleanup; close is idempotent.
	write := func(frame any) {
		raw, marshalErr := json.Marshal(frame)
		require.NoError(t, marshalErr)
		require.NoError(t, conn.WriteMessage(websocket.TextMessage, raw))
	}
	write(generated.AuthFrame{Type: "auth", Token: token})
	write(generated.AttachSessionFrame{Type: "attach_session", SessionId: main.ID})
	attached := soWindow(t, conn, 5*time.Second, "catch_up_complete")
	require.Contains(t, soTypes(attached), "catch_up_complete", "SETUP: Main's web view is really attached")
	require.NotContains(t, soTypes(attached), "error", "SETUP: Main attach was refused: %+v", attached)
	origin := &generated.SendOrigin{Kind: "chat", SessionId: &main.ID}
	write(generated.MessageFrame{Type: "message", SessionId: &main.ID, AgentId: strPtr("mia"), Origin: origin,
		Content: "list 150 plants, one per line", Metadata: map[string]any{"workspace_id": "default"}})
	first := soWindow(t, conn, 8*time.Second, "token", "error", "send_refused")
	require.NotContains(t, soTypes(first), "error", "SETUP: original Main message failed: %+v", first)
	require.NotContains(t, soTypes(first), "send_refused", "SETUP: original message origin failed")
	require.Contains(t, soTypes(first), "token", "SETUP: Main turn must really stream before redirect")
	select {
	case <-model.started:
	case <-time.After(5 * time.Second):
		t.Fatal("SETUP: real HTTP streaming provider never started")
	}
	const instruction = "now just say the word mango"
	write(generated.RedirectFrame{Type: "redirect", SessionId: main.ID, Instruction: instruction, Origin: origin, ClientFrameId: strPtr("redirect-main-1931")})
	ack := soWindow(t, conn, 5*time.Second, "error", "send_refused", "command_received")
	require1931OnlyStoppedTurnError(t, ack, main.ID)
	require.NotContains(t, soTypes(ack), "send_refused", "correct chat origin must be accepted")
	require.Contains(t, soTypes(ack), "command_received", "redirect command accepted in the named Main")
	// command_received precedes the handler's action: it is NOT evidence that
	// redirect was applied. Observe both the error channel and HTTP cancellation.
	reader := soReaderFor(t, conn)
	stopTimer := time.NewTimer(6 * time.Second)
	defer stopTimer.Stop()
waitingForStop:
	for {
		select {
		case observed := <-reader.frames:
			require.NoError(t, observed.err)
			var peek wsTypeOnly
			require.NoError(t, json.Unmarshal(observed.raw, &peek))
			ack = append(ack, soFrame{Type: peek.Type, Raw: observed.raw})
			require1931OnlyStoppedTurnError(t, []soFrame{{Type: peek.Type, Raw: observed.raw}}, main.ID)
		case <-model.hungUp:
			break waitingForStop
		case <-model.finished:
			t.Fatal("FR-008: first turn completed naturally rather than being stopped")
		case <-stopTimer.C:
			t.Fatal("FR-008: redirect did not stop the real HTTP stream")
		}
	}
	frames := soWindow(t, conn, 8*time.Second)
	frames = append(ack, frames...)
	require1931OnlyStoppedTurnError(t, frames, main.ID)
	var answer strings.Builder
	for _, frame := range frames {
		if frame.Type == "token" {
			var got generated.TokenFrame
			require.NoError(t, json.Unmarshal(frame.Raw, &got))
			require.Equal(t, main.ID, got.SessionId, "continued stream stays in Main's own chat")
			if strings.Contains(got.Content, "redirected answer") {
				answer.WriteString(got.Content)
			}
		}
	}
	require.Equal(t, "redirected answer", answer.String(), "the continued turn really streams to the attached Main view")
	bodies := model.Bodies()
	require.Len(t, bodies, 2, "one stopped stream and exactly one continued provider call")
	var req struct {
		Messages []providers.Message `json:"messages"`
	}
	require.NoError(t, json.Unmarshal([]byte(bodies[1]), &req))
	conversation, err := gatewayConversationBeforeVolatileTail(req.Messages)
	require.NoError(t, err)
	require.NotEmpty(t, conversation)
	require.Equal(t, "user", conversation[len(conversation)-1].Role)
	require.Equal(t, instruction, conversation[len(conversation)-1].Content)
	entries, err := store.ReadTranscript(main.ID)
	require.NoError(t, err)
	copies := 0
	for _, entry := range entries {
		if entry.Role == "user" && entry.Content == instruction {
			copies++
		}
	}
	require.Equal(t, 1, copies, "redirect instruction recorded exactly once in same Main")
}

// Characterization-test exception sanctioned by team-lead for FR-008/T-20:
// the release's ordinary web-chat stop emits this notification for the old
// turn, not a redirect refusal. Every other error (and any duplicate) fails.
func require1931OnlyStoppedTurnError(t *testing.T, frames []soFrame, sessionID string) {
	t.Helper()
	stopped := 0
	for _, frame := range frames {
		if frame.Type != "error" {
			continue
		}
		var got generated.ErrorFrame
		require.NoError(t, json.Unmarshal(frame.Raw, &got))
		require.NotNil(t, got.Payload, "FR-008: redirect error is not a typed stop notification: %s", frame.Raw)
		require.Equal(t, "turn_canceled", got.Payload.LlmError.Code, "FR-008: only the stopped turn's error is expected")
		message := agent.UserMessageForCode(agent.CodeTurnCanceled)
		require.Equal(t, message, got.Message, "FR-008: no other error message is exempt")
		require.Equal(t, message, got.Payload.LlmError.Message)
		require.NotNil(t, got.SessionId)
		require.Equal(t, sessionID, *got.SessionId, "the stop notification belongs to this Main")
		stopped++
	}
	require.LessOrEqual(t, stopped, 1, "only the original stopped turn's single notification is exempt")
}
