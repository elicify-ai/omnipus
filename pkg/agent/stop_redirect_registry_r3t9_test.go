// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// R3-T9 (be-report.md Round 3, "registry"): no entry is left in the pending
// registry (al.pendingRequests — request_reminder.go's request-id → session
// map) after any of the five endings:
//
//	a dropped redirect        (the turn could not start / failed → withdrawn)
//	a started turn            (the redirected instruction ran and settled)
//	a plain-text turn         (the admitted request stays, one reminder goes
//	                           out; answer_request and discard empty it —
//	                           CA 2026-12-04 09:13Z, R3-T9 is not a leak)
//	a spawn refused at shutdown
//	a panic in the turn       (F-SF1's panic path)
//
// Oracle: the be-report R3-T9 row — the registry must not leak a request
// through any ending; a leaked entry is a reminder that can fire for a
// request nobody can answer. The fixture per ending is the landed bound1931
// connector-redirect arrange (the same seams the #1931/#2043 pins use).
//
// Red proof: FAILS at 477f0d47a^ (the pre-fix settlement leaks entries
// through at least the dropped/panic endings), PASSES at 9fc9e8118.
import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// pendingR2RegistryCount counts the entries the registry still holds.
func pendingR2RegistryCount(al *AgentLoop) int {
	count := 0
	al.pendingRequests.Range(func(_ any, _ any) bool { count++; return true })
	return count
}

// drainUntilQuiet waits for the loop to finish the ending's asynchronous
// settlement before the registry is read.
func drainUntilQuiet(t *testing.T, al *AgentLoop, f *addrFixture) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for {
			if _, more := addrDrainOutbound(f.bus); !more {
				break
			}
		}
		if pendingR2RegistryCount(al) == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestR3T9_PendingRegistryLeftEmptyByEveryEnding(t *testing.T) {
	t.Run("a dropped redirect", func(t *testing.T) {
		f, _ := bound1931Fixture(t)
		m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
		require.NoError(t, err)
		msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
		require.NoError(t, err)
		// No staged answer: the provider's first call fails → the turn
		// errors → the capture is withdrawn (the dropped ending).
		provider1931(t, f.al)
		f.al.continueOrdinaryAfterStop(context.Background(), msg, time.Second)
		drainUntilQuiet(t, f.al, f)
		require.Equal(t, 0, pendingR2RegistryCount(f.al),
			"R3-T9: a dropped redirect leaves no pending-registry entry")
	})

	t.Run("a started turn", func(t *testing.T) {
		f, _ := bound1931Fixture(t)
		m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
		require.NoError(t, err)
		msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
		require.NoError(t, err)
		p := provider1931(t, f.al, "the started turn's answer")
		go f.al.continueOrdinaryAfterStop(context.Background(), msg, time.Second)
		r1AwaitProvider(t, p, 0)
		p.open(0)
		_, err = f.al.StopSession(context.Background(), StopRequest{
			SessionID: m.ID,
			By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "person-r3t9"},
		})
		require.NoError(t, err)
		drainUntilQuiet(t, f.al, f)
		require.Equal(t, 0, pendingR2RegistryCount(f.al),
			"R3-T9: a started turn (stopped by its person) leaves no pending-registry entry")
	})

	t.Run("a panic in the turn", func(t *testing.T) {
		f, deps := bound1931Fixture(t)
		m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
		require.NoError(t, err)
		msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
		require.NoError(t, err)
		inst, ok := f.al.GetRegistry().GetAgent(testDefaultAgentID)
		require.True(t, ok)
		inst.Provider = panicProvider2{}
		f.al.continueOrdinaryAfterStop(context.Background(), msg, time.Second)
		var out bus.OutboundMessage
		require.Eventually(t, func() bool {
			var got bool
			out, got = addrDrainOutbound(f.bus)
			return got
		}, 10*time.Second, 20*time.Millisecond, "the panicked turn still tells the chat")
		_ = out
		time.Sleep(300 * time.Millisecond)
		require.Empty(t, deps.errorFrames())
		drainUntilQuiet(t, f.al, f)
		require.Equal(t, 0, pendingR2RegistryCount(f.al),
			"R3-T9: a panic in the turn leaves no pending-registry entry")
	})

	// Re-aim of "a command instruction with no admission" (the subtest stays;
	// the empty-registry assertion was the wrong outcome). CA 2026-12-04
	// 09:13Z, R3-T9 is not a leak (#2043 L4):
	// https://github.com/elicify-ai/omnipus-coordination/blob/2c10fef5239574e02dfac2ae582c9e83bdb91d79/decisions/2026-12-04-ca-l4-test-seams.md
	// The "/help" redirect is admitted (the model is called). A plain-text
	// answer keeps the registry entry and sends exactly one reminder.
	// answer_request, and a second leg's discard, empty the registry.
	t.Run("a plain-text turn keeps the entry until it is answered or discarded", func(t *testing.T) {
		f, requestID := r3t9PlainTextAdmitted(t)
		require.Equal(t, 1, pendingR2RegistryCount(f.al),
			"R3-T9: after the plain-text turn the admitted request is still in the registry")
		reminders := r3t9Reminders(f.bus)
		require.Len(t, reminders, 1,
			"R3-T9: the plain-text turn sends exactly one reminder (got %d)", len(reminders))
		require.Contains(t, reminders[0].Content, "still unanswered")
		require.Contains(t, reminders[0].Content, requestID)
		require.Equal(t, "1", reminders[0].Metadata[requestReminderMetadataKey])
		// Once: a later turn end does not send a second reminder.
		f.al.remindUnansweredRequests(r3t9PendingSession(f.al))
		require.Empty(t, r3t9Reminders(f.bus),
			"R3-T9: the one reminder is not repeated")

		msgTool := tools.NewMessageTool()
		msgTool.SetReplyRouter(f.r)
		ctx := tools.WithAgentID(tools.WithWorkspaceID(context.Background(), addrWS), addrReceiver)
		ctx = tools.WithTranscriptSessionID(ctx, r3t9PendingSession(f.al))
		res := tools.NewAnswerRequestTool(msgTool).Execute(ctx, map[string]any{"request_id": requestID, "text": "the answer"})
		require.False(t, res.IsError, res.ForLLM)
		require.Equal(t, 0, pendingR2RegistryCount(f.al),
			"R3-T9: after answer_request the registry is empty")

		// Second leg: a new plain-text admission, then discard.
		f2, requestID2 := r3t9PlainTextAdmitted(t)
		require.Equal(t, 1, pendingR2RegistryCount(f2.al),
			"R3-T9 discard leg: the second plain-text turn is registered")
		require.NoError(t, f2.al.DiscardRequest(r3t9PendingSession(f2.al), requestID2))
		require.Equal(t, 0, pendingR2RegistryCount(f2.al),
			"R3-T9: after discard the registry is empty")
	})

	t.Run("a spawn refused at shutdown", func(t *testing.T) {
		f, _ := bound1931Fixture(t)
		m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
		require.NoError(t, err)
		msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
		require.NoError(t, err)
		p := provider1931(t, f.al, "never delivered")
		go f.al.continueOrdinaryAfterStop(context.Background(), msg, time.Second)
		r1AwaitProvider(t, p, 0)
		// The loop shuts down while the run is inside the model call: the
		// spawn is refused and the capture must be settled, not leaked.
		timer := time.AfterFunc(2*time.Second, func() { p.open(0) })
		defer timer.Stop()
		f.al.Close()
		require.Equal(t, 0, pendingR2RegistryCount(f.al),
			"R3-T9: a spawn refused at shutdown leaves no pending-registry entry")
	})
}

// r3t9PlainTextAdmitted runs the re-aimed arrange: the "/help" redirect is
// admitted, the model answers with plain text, and the turn has finished.
// It returns the fixture and the one registry id.
func r3t9PlainTextAdmitted(t *testing.T) (*addrFixture, string) {
	t.Helper()
	f, _ := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	msg, err := f.al.ordinaryRedirectMessage(m.ID, "/help", "telegram:42", connInst, chat1931)
	require.NoError(t, err)
	prov := provider1931(t, f.al, "command answer")
	go f.al.continueOrdinaryAfterStop(context.Background(), msg, time.Second)
	r1AwaitProvider(t, prov, 0)
	prov.open(0)
	await1931Requests(t, f.al)
	id := ""
	f.al.pendingRequests.Range(func(k, _ any) bool {
		s, ok := k.(string)
		if ok && id == "" {
			id = s
		}
		return true
	})
	require.NotEmpty(t, id, "R3-T9 arrange: the plain-text turn registered a request")
	return f, id
}

func r3t9PendingSession(al *AgentLoop) string {
	sessionID := ""
	al.pendingRequests.Range(func(_, v any) bool {
		s, ok := v.(string)
		if ok && sessionID == "" {
			sessionID = s
		}
		return true
	})
	return sessionID
}

// r3t9Reminders drains the request-reminder inbounds already queued. It does
// not wait: the caller has already joined the turn (await1931Requests).
func r3t9Reminders(b *bus.MessageBus) []bus.InboundMessage {
	var out []bus.InboundMessage
	for {
		select {
		case m := <-b.InboundChan():
			if m.Metadata[requestReminderMetadataKey] == "1" {
				out = append(out, m)
			}
		default:
			return out
		}
	}
}
