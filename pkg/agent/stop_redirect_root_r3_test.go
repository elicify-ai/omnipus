package agent

// Reviewer round 3 for /stop-redirect on an ordinary chat: the branches the
// round-2 pack left unpinned.
//
//	R2: when the instruction cannot be routed, the chat gets the visible
//	    not-applied notice quoting the instruction.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
)

// #1931 / ADR-20261128 D2(b): R1 removed as sanctioned by the spec.
// Replaced by TestRedirect1931_ConnectorChatWithoutPeerFromWebContinuesInWebChat.

func TestStopRedirectRoot_R2_NoticeQuotesInstruction_RouteError(t *testing.T) {
	al, sessionID, provider := r2ChannelChat(t, "unused")
	msg, err := al.ordinaryRedirectMessage(sessionID, r2Instruction, r2Owner, "telegram", r2Chat)
	if err != nil {
		t.Fatalf("build the redirect message: %v", err)
	}
	// The chat's agent is gone from the registry: the instruction cannot be routed.
	msg.Metadata = map[string]string{"agent_id": "agent-that-is-not-registered"}
	al.continueOrdinaryAfterStop(context.Background(), msg, time.Minute)
	out := r2AwaitOutbound(t, al, "route-error notice", r2NoticeFor(sessionID))
	r2AssertNotice(t, out, "telegram", r2Chat, sessionID)
	if !strings.Contains(out.Content, "route the instruction") {
		t.Errorf("notice %q does not say the instruction could not be routed", out.Content)
	}
	if n := len(provider.Requests()); n != 0 {
		t.Errorf("provider calls = %d, want 0: an unroutable redirect runs nothing", n)
	}
}

// R3 (retired, founder ruling 2026-10-11): when a message cannot be saved, the
// turn is refused AND the sender gets a short fixed reply on its own channel.
// Here the first message is refused before any work ran, so the reply says it
// was not sent (notifications spec §13.8.5 row B7). The reply
// carries no internal detail (the cause goes to the log only). The model is
// never called, and nothing is silently dropped. This replaces the earlier R3
// rule that let a channel chat's instruction through when its transcript could
// not be written.
func TestStopRedirectRoot_R3_ChannelChatMessageNotSavedRefusesTurnWithFixedReply(t *testing.T) {
	al, sessionID, provider := r2ChannelChat(t, "summary reply")
	path := filepath.Join(al.GetSessionStore().BaseDir(), sessionID, "transcript.jsonl")
	if err := os.RemoveAll(path); err != nil {
		t.Fatalf("SETUP: remove transcript: %v", err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("SETUP: block the transcript path: %v", err)
	}
	msg, err := al.ordinaryRedirectMessage(sessionID, r2Instruction, r2Owner, "web", "")
	if err != nil {
		t.Fatalf("build the redirect message: %v", err)
	}
	if msg.Channel != "telegram" || msg.ChatID != r2Chat {
		t.Fatalf("SETUP: message routed to %s/%s, want the chat's real telegram/%s", msg.Channel, msg.ChatID, r2Chat)
	}
	go al.continueOrdinaryAfterStop(context.Background(), msg, time.Minute)
	out := r2AwaitOutbound(t, al, "the fixed not-saved reply", func(o bus.OutboundMessage) bool {
		return o.ChatID == r2Chat
	})
	const notSent = "I couldn't save your message, so it wasn't sent. Try sending it again."
	if out.Content != notSent {
		t.Errorf("reply = %q, want exactly %q", out.Content, notSent)
	}
	if out.Channel != "telegram" || out.ChatID != r2Chat {
		t.Errorf("reply routed to %s/%s, want the chat's real telegram/%s", out.Channel, out.ChatID, r2Chat)
	}
	if n := len(provider.Requests()); n != 0 {
		t.Errorf("provider calls = %d, want 0: a message that cannot be saved must refuse the turn", n)
	}
}

// The webchat sender sees the same fixed text as a turn.error frame message, not
// a silent drop, and never the store's internal error.
func TestTranslateTurnError_MessageNotSavedIsTheFixedReply(t *testing.T) {
	if messageNotSavedReply != "Sorry, I couldn't save your message \u2014 please try again later." {
		t.Errorf("the fixed reply text drifted from the founder ruling: %q", messageNotSavedReply)
	}
	cause := errors.New("open /secret/path/transcript.jsonl: permission denied")
	err := &messageNotSavedError{cause: cause}
	if got := userVisibleTurnError(err); got != messageNotSavedReply {
		t.Errorf("userVisibleTurnError = %q, want %q", got, messageNotSavedReply)
	}
	wrapped := fmt.Errorf("turn: %w", err)
	if got := TranslateTurnError(wrapped).Message; got != messageNotSavedReply {
		t.Errorf("TranslateTurnError message = %q, want %q", got, messageNotSavedReply)
	}
	if strings.Contains(TranslateTurnError(wrapped).Message, "secret") {
		t.Error("the sender-facing text leaks the store error")
	}
	if !errors.Is(err, cause) {
		t.Error("the cause must stay reachable for the log")
	}
}
