package agent

// L4 caller gaps: CA addendum 2026-12-04 09:20Z, request_reminder.go's
// package header, and spec 00a3b7086 FR-034 case 4 / Scenario 28 require ONE
// reminder at a turn end for a delivered, still-unanswered peer request.
// Accepted answer_request and discard end that debt. The two real nil-hook
// callers are exercised here; only the model boundary is scripted.
//
// CA addenda 2026-12-04 20:10Z / 20:17Z, clarified by 3c44e75: Stop sends
// zero reminders and leaves the peer answerable. After Resume, a pre-Stop
// delivery stays visible in history; an unanswered turn owes one reminder.
// The connector discards only its own instruction, not the peer request.
// No reminder-versus-disposition ordering is specified, so none is asserted.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/addressing"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const l4PeerQuestion = "Please send the L4 caller budget to agent ray."
const l4ReminderPerson = "l4-reminder-person"
const l4PersonStop = "person Stop holds peer request until human Resume"

func TestRevivedCallerReminder_WebchatRedirectHonorsRequestLifetime(t *testing.T) {
	l4CallerReminderCases(t, "webchat redirect")
}

func TestRevivedCallerReminder_SteeringReviveHonorsRequestLifetime(t *testing.T) {
	l4CallerReminderCases(t, "steering revive")
}

// NEW row, re-aim: no. CA 20:17Z: the connector instruction and another
// agent's peer request are different objects; withdrawing one never drops both.
func TestRevivedCallerReminder_MainConnectorDiscardsOnlyItsInstruction(t *testing.T) {
	h := newL4ReminderFixture(t, "main connector")
	h.start(t, 1, "Continue the separate L4 connector instruction.")
	h.assertStopHoldsRequestUntilResume(t)
}

type l4ReminderFixture struct {
	f                  *addrFixture
	p                  *r1CompletionProvider
	caller             string
	requestID          string
	sessionID          string
	askerSession       string
	connectorRequestID string
}

func l4CallerReminderCases(t *testing.T, caller string) {
	t.Helper()
	for _, ending := range []string{"unanswered", "accepted answer", "discard", l4PersonStop} {
		t.Run(ending, func(t *testing.T) {
			h := newL4ReminderFixture(t, caller)
			h.start(t, 1, "Continue the peer request in this chat.")
			if ending == l4PersonStop {
				h.assertStopHoldsRequestUntilResume(t)
				return
			}
			h.finish(t, 1)
			reminders := l4DrainReminders(h.f.bus)
			require.Len(t, reminders, 1, "L4 %s: a delivered unanswered request owes exactly one turn-end reminder", caller)
			l4AssertReminder(t, reminders[0], h.sessionID, h.requestID)
			owner, open := h.f.al.pendingRequests.Load(h.requestID)
			require.True(t, open, "the reminder does not settle the request")
			require.Equal(t, h.sessionID, owner)

			// A second REAL turn through this same caller, not a direct call to
			// remindUnansweredRequests, pins once-only and settled-request debt.
			// Answer/discard happen only AFTER the positive one-reminder control,
			// while this second caller turn is held at the model boundary.
			h.start(t, 2, "Continue once more without sending a peer answer.")
			switch ending {
			case "accepted answer":
				msg := tools.NewMessageTool()
				msg.SetReplyRouter(h.f.r)
				ctx := tools.WithAgentID(tools.WithWorkspaceID(context.Background(), addrWS), addrReceiver)
				ctx = tools.WithTranscriptSessionID(ctx, h.sessionID)
				res := tools.NewAnswerRequestTool(msg).Execute(ctx, map[string]any{"request_id": h.requestID, "text": "The L4 budget is forty."})
				require.False(t, res.IsError, "the real answer must be accepted: %s", res.ForLLM)
				wake, got := addrDrainInbound(t, h.f.bus)
				require.True(t, got, "the accepted answer wakes the real asker")
				require.Equal(t, h.askerSession, wake.SessionID)
				require.Contains(t, wake.Content, h.requestID)
				require.Contains(t, wake.Content, "The L4 budget is forty.")
				require.Equal(t, "1", wake.Metadata[ownerWakeMetadataKey])
				require.Empty(t, wake.Metadata[requestReminderMetadataKey], "an answer wake is not a request reminder")
				_, stillOpen := h.f.al.pendingRequests.Load(h.requestID)
				require.False(t, stillOpen, "the accepted answer settles the pending request")
			case "discard":
				require.NoError(t, h.f.al.DiscardRequest(h.sessionID, h.requestID))
				stored, found, err := h.f.al.RequestLedger().Get(h.sessionID, h.requestID)
				require.NoError(t, err)
				require.True(t, found)
				require.True(t, stored.Discarded, "the discard is durable, not a registry-only fixture change")
				_, stillOpen := h.f.al.pendingRequests.Load(h.requestID)
				require.False(t, stillOpen, "discard settles the pending request")
			}
			h.finish(t, 2)
			require.Empty(t, l4DrainReminders(h.f.bus), "L4 %s: a later turn owes no additional reminder after %s", caller, ending)
			_, pendingAfter := h.f.al.pendingRequests.Load(h.requestID)
			require.Equal(t, ending == "unanswered", pendingAfter, "L4 %s: only the unanswered request remains open after the later turn", caller)
			require.Len(t, h.p.Requests(), 3, "instrument: initial delivery and both actual caller turns ran")
		})
	}
}

func newL4ReminderFixture(t *testing.T, caller string) *l4ReminderFixture {
	t.Helper()
	f, _ := bound1931Fixture(t)
	store := f.al.GetSessionStore()
	asker, err := store.NewSession(session.SessionTypeChat, "webchat", "ray")
	require.NoError(t, err)
	ws := addrWS
	require.NoError(t, store.SetMeta(asker.ID, session.MetaPatch{WorkspaceID: &ws}))
	id, sid, err := f.al.AdmitRequest(context.Background(), RequestAdmission{
		Receiver: addressing.Pair{WorkspaceID: addrWS, AgentID: addrReceiver}, Content: l4PeerQuestion,
		Sender: addressing.Sender{Agent: addressing.Pair{WorkspaceID: addrWS, AgentID: "ray"}}, SenderLabel: "agent ray",
		Source: addressing.Source{Kind: addressing.SourceConversation, SessionID: asker.ID,
			Owner: addressing.Pair{WorkspaceID: addrWS, AgentID: "ray"}},
	})
	require.NoError(t, err)
	wake, got := addrDrainInbound(t, f.bus)
	require.True(t, got, "instrument: consume the actual admitted request wake")
	require.Equal(t, id, wake.TranscriptEntryID)
	require.Equal(t, sid, wake.SessionID)
	p := provider1931(t, f.al, "initial request turn", "a plain caller answer", "another plain caller answer", "the redelivered peer request's plain answer")
	h := &l4ReminderFixture{f: f, p: p, caller: caller, requestID: id, sessionID: sid, askerSession: asker.ID}
	done := make(chan error, 1)
	go func() {
		_, _, runErr := f.al.processMessage(context.Background(), wake)
		done <- runErr
		close(done)
	}()
	t.Cleanup(func() {
		p.openAll()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("L4 initial peer-delivery turn did not join")
		}
		await1931Requests(t, f.al)
	})
	r1AwaitProvider(t, p, 0)
	calls := p.Requests()
	require.Len(t, calls, 1)
	var visible string
	for _, message := range calls[0] {
		if message.Role == "user" {
			visible += message.Content + "\n"
		}
	}
	require.Contains(t, visible, id, "instrument: real admission delivered this request id to the model")
	require.Contains(t, visible, l4PeerQuestion)
	stored, found, err := f.al.RequestLedger().Get(sid, id)
	require.NoError(t, err)
	require.True(t, found)
	require.True(t, stored.Delivered, "instrument: delivery was marked by actual turn admission")
	require.False(t, stored.Discarded)
	p.open(0)
	select {
	case runErr := <-done:
		require.NoError(t, runErr, "instrument: the initial delivery turn completes normally")
	case <-time.After(10 * time.Second):
		t.Fatal("L4 initial delivery did not finish")
	}
	completed, err := f.al.GetSessionLifecycleStore().Load(sid)
	require.NoError(t, err)
	require.Equal(t, session.LifecycleCompleted, completed.State, "instrument: steering will use the actual terminal-root revival branch")
	require.Empty(t, l4DrainReminders(f.bus), "instrument: the direct initial turn is not the detached caller under test")
	_, open := f.al.pendingRequests.Load(id)
	require.True(t, open, "instrument: start each caller with the delivered peer request still open")
	return h
}

func (h *l4ReminderFixture) start(t *testing.T, index int, instruction string) {
	t.Helper()
	switch h.caller {
	case "webchat redirect":
		require.NoError(t, h.f.al.RedirectSessionTurn(context.Background(), h.sessionID, instruction, l4ReminderPerson, "webchat"))
	case "main connector":
		require.NoError(t, h.f.al.redirectOrdinarySession(context.Background(), h.sessionID, instruction, l4ReminderPerson, connInst, chat1931))
	case "steering revive":
		msg, err := h.f.al.ordinaryRedirectMessage(h.sessionID, instruction, l4ReminderPerson, "webchat", h.sessionID)
		require.NoError(t, err)
		// The web intake normally saves the human entry before steering it.
		require.NoError(t, h.f.al.GetSessionStore().AppendTranscriptStrict(h.sessionID, session.TranscriptEntry{
			ID: "l4-reminder-human-" + instruction, Role: "user", Content: instruction,
			AgentID: addrReceiver, Timestamp: time.Now().UTC(),
		}))
		require.NoError(t, h.f.al.enqueueSteeringFromMessage(msg))
	default:
		t.Fatalf("unknown L4 caller fixture %q", h.caller)
	}
	r1AwaitProvider(t, h.p, index)
	require.Len(t, h.p.Requests(), index+1, "instrument: the selected caller admitted exactly one turn")
	if h.caller == "main connector" {
		captures := captures1931(t, h.f, h.sessionID)
		require.Len(t, captures, 2, "instrument: one peer request and one distinct connector instruction")
		for id, capture := range captures {
			if id != h.requestID {
				h.connectorRequestID = id
				require.True(t, capture.Delivered, "instrument: the real hook owns an admitted connector instruction")
			}
		}
		require.NotEmpty(t, h.connectorRequestID)
		require.NotEqual(t, h.requestID, h.connectorRequestID)
	}
}

func (h *l4ReminderFixture) finish(t *testing.T, index int) {
	t.Helper()
	h.p.open(index)
	await1931Requests(t, h.f.al)
}

func (h *l4ReminderFixture) stop(t *testing.T) {
	t.Helper()
	result, err := h.f.al.StopSession(context.Background(), StopRequest{
		SessionID: h.sessionID, By: steer.Principal{Kind: steer.PrincipalKindHuman, ID: l4ReminderPerson},
	})
	require.NoError(t, err)
	require.True(t, result.Durable)
	require.NoError(t, result.RootErr)
	require.Empty(t, result.Report.Unreachable)
	require.True(t, result.rootStopAccepted(h.sessionID), "instrument: the person's Stop was accepted")
}

func (h *l4ReminderFixture) awaitStopped(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool {
		record, err := h.f.al.GetSessionLifecycleStore().Load(h.sessionID)
		return err == nil && record.State == session.LifecycleStopped &&
			h.f.al.activeTurnForCancel(h.sessionID, CancelScope{SessionID: h.sessionID, TurnOnly: true}) == nil
	}, 10*time.Second, 10*time.Millisecond, "instrument: the real person's Stop must land and its turn must finish")
}

func l4DrainReminders(b *bus.MessageBus) []bus.InboundMessage {
	var reminders []bus.InboundMessage
	for {
		select {
		case message := <-b.InboundChan():
			if message.Metadata[requestReminderMetadataKey] == "1" {
				reminders = append(reminders, message)
			}
		default:
			return reminders
		}
	}
}

func l4AssertReminder(t *testing.T, message bus.InboundMessage, sid, requestID string) {
	t.Helper()
	require.Equal(t, sid, message.SessionID)
	require.Contains(t, message.Content, requestID)
	require.Contains(t, message.Content, "still unanswered")
	require.Contains(t, message.Content, "answer_request")
	require.Equal(t, "1", message.Metadata[requestReminderMetadataKey])
	require.Equal(t, "1", message.Metadata[ownerWakeMetadataKey])
	require.False(t, message.UserInitiated, "a reminder has no person's authority")
	require.False(t, message.OperatorPrompt)
	require.False(t, reviveInboundIsHumanTurn(message))
}

func (h *l4ReminderFixture) assertStopHoldsRequestUntilResume(t *testing.T) {
	t.Helper()
	h.stop(t)
	await1931Requests(t, h.f.al)
	h.awaitStopped(t)
	reminders := l4DrainReminders(h.f.bus)
	stored, found, err := h.f.al.RequestLedger().Get(h.sessionID, h.requestID)
	require.NoError(t, err)
	_, open := h.f.al.pendingRequests.Load(h.requestID)
	_, delivered := h.f.al.deliveredRequests.Load(h.requestID)
	t.Logf("Stop trace: caller=%s published_reminders=%d pending=%v delivered_mark=%v ledger_found=%v ledger_delivered=%v ledger_discarded=%v; CA 20:10Z expects zero envelopes and a held answerable peer request",
		h.caller, len(reminders), open, delivered, found, stored.Delivered, stored.Discarded)
	// Nonfatal but exact: continue the same RED to establish the other three
	// CA requirements too, never normalize a published envelope into a PASS.
	assert.Len(t, reminders, 0, "L4 %s: CA 20:10Z requires zero reminder envelopes while the person's Stop remains landed", h.caller)
	require.True(t, found, "L4 %s: Stop must retain the peer request in the ledger", h.caller)
	require.False(t, stored.Discarded, "L4 %s: Stop must not discard the peer request", h.caller)
	require.True(t, open, "L4 %s: Stop must not settle the peer request as answered or discarded", h.caller)
	answerable, err := h.f.al.RequestLedger().Resolve(h.sessionID, addressing.Pair{WorkspaceID: addrWS, AgentID: addrReceiver}, h.requestID)
	require.NoError(t, err, "L4 %s: the stopped peer request must still be answerable", h.caller)
	require.Equal(t, h.requestID, answerable.RequestID)
	if h.connectorRequestID != "" {
		instruction, captured, readErr := h.f.al.RequestLedger().Get(h.sessionID, h.connectorRequestID)
		require.NoError(t, readErr)
		require.True(t, captured)
		require.True(t, instruction.Discarded, "CA 20:17Z / FR-033: only the connector's own instruction is withdrawn")
		_, instructionOpen := h.f.al.pendingRequests.Load(h.connectorRequestID)
		require.False(t, instructionOpen, "the connector's own instruction is settled, not the peer request")
	}
	// Always drive a non-human reminder INPUT control too, even if this turn
	// emitted no envelope. It is never counted as a product publication. The
	// real processMessage owner-wake admission, not a fake consumer, must refuse
	// it on the stopped lifecycle record (request-reminder header / Scenario 24).
	control := bus.InboundMessage{
		Channel: "webchat", ChatID: "request-reminder:" + h.sessionID, SessionID: h.sessionID,
		Content:  "Request " + h.requestID + " is still unanswered. Answer it with the answer_request tool.",
		Metadata: map[string]string{"agent_id": addrReceiver, requestReminderMetadataKey: "1", ownerWakeMetadataKey: "1"},
	}
	reminders = append(reminders, control)
	before, err := h.f.al.GetSessionLifecycleStore().Load(h.sessionID)
	require.NoError(t, err)
	require.Equal(t, session.LifecycleStopped, before.State)
	require.NotNil(t, before.StopNote)
	require.Equal(t, "human:"+l4ReminderPerson, before.StopNote.By)
	journalPath := filepath.Join(h.f.al.GetSessionLifecycleStore().Dir(), h.sessionID+".jsonl")
	journal, err := os.ReadFile(journalPath)
	require.NoError(t, err)
	calls := len(h.p.Requests())
	require.Equal(t, 2, calls, "instrument: initial delivery and the nil-hook caller each actually ran")
	for _, reminder := range reminders {
		l4AssertReminder(t, reminder, h.sessionID, h.requestID)
		// The same five-second bound as r1AwaitProvider only releases an
		// erroneously admitted external call. The actual invariant is counted
		// model calls plus exact lifecycle/journal equality, not elapsed time.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		response, _, consumeErr := h.f.al.processMessage(ctx, reminder)
		cancel()
		require.Len(t, h.p.Requests(), calls, "L4 %s: a reminder after the person's Stop must not admit another model turn", h.caller)
		require.NoError(t, consumeErr, "a retained owner wake is not a turn failure")
		require.Equal(t, "", response, "a refused wake sends no answer")
	}
	after, err := h.f.al.GetSessionLifecycleStore().Load(h.sessionID)
	require.NoError(t, err)
	require.Equal(t, before, after, "the reminder must not revive or stamp a new execution")
	afterJournal, err := os.ReadFile(journalPath)
	require.NoError(t, err)
	require.Equal(t, journal, afterJournal, "no lifecycle write may continue the stopped chat")
	t.Logf("Stop result: caller=%s published_reminders=%d pending=%v delivered_mark=%v ledger_found=%v ledger_delivered=%v ledger_discarded=%v owner_wake_refused=true model_calls_before=%d model_calls_after=%d lifecycle_unchanged=true",
		h.caller, len(reminders)-1, open, delivered, found, stored.Delivered, stored.Discarded, calls, len(h.p.Requests()))
	h.assertFreshRedeliveryAfterResume(t)
}

func (h *l4ReminderFixture) assertFreshRedeliveryAfterResume(t *testing.T) {
	t.Helper()
	// A real human message resumes the stopped ordinary root, as the web
	// intake and existing held-request tests do; do not edit the lifecycle.
	resume, err := h.f.al.ordinaryRedirectMessage(h.sessionID, "Resume the held peer request.", l4ReminderPerson, "webchat", h.sessionID)
	require.NoError(t, err)
	require.NoError(t, h.f.al.GetSessionStore().AppendTranscriptStrict(h.sessionID, session.TranscriptEntry{
		ID: "l4-human-resume", Role: "user", Content: resume.Content,
		AgentID: addrReceiver, Timestamp: time.Now().UTC(),
	}))
	require.NoError(t, h.f.al.enqueueSteeringFromMessage(resume))
	r1AwaitProvider(t, h.p, 2)
	require.Len(t, h.p.Requests(), 3, "instrument: the human Resume actually ran")

	// CA 3c44e75: this request was delivered BEFORE Stop. Its original
	// conversation entry suffices; no new held-request delivery is required.
	// Join first, then inspect every post-Resume provider call, not only call 3.
	h.finish(t, 2)
	l4AssertFreshPeerInput(t, h.p, 2, h.requestID)
	var reminders []bus.InboundMessage
	for {
		message, got := addrDrainInbound(t, h.f.bus)
		if !got {
			break
		}
		assert.Equal(t, "1", message.Metadata[requestReminderMetadataKey], "CA 3c44e75: an already-delivered request must not be republished as fresh input")
		if message.Metadata[requestReminderMetadataKey] == "1" {
			reminders = append(reminders, message)
		}
	}
	t.Logf("Resume trace: caller=%s model_calls=%d post_resume_reminders=%d", h.caller, len(h.p.Requests()), len(reminders))
	assert.Len(t, reminders, 1, "L4 %s: CA 3c44e75 requires exactly one reminder after the resumed peer request ends unanswered", h.caller)
	for _, reminder := range reminders {
		l4AssertReminder(t, reminder, h.sessionID, h.requestID)
	}
	capture, err := h.f.al.RequestLedger().Resolve(h.sessionID, addressing.Pair{WorkspaceID: addrWS, AgentID: addrReceiver}, h.requestID)
	require.NoError(t, err, "CA 3c44e75: the unanswered request remains answerable after Resume")
	require.Equal(t, h.requestID, capture.RequestID)
	require.False(t, capture.Discarded, "CA 3c44e75: Stop and Resume must not discard the delivered request")
	_, open := h.f.al.pendingRequests.Load(h.requestID)
	require.True(t, open, "the unanswered resumed request is still open")

	// End the resumed turn UNANSWERED before probing the independent accepted
	// answer path. A known reminder-count RED must not hide this positive check.
	msg := tools.NewMessageTool()
	msg.SetReplyRouter(h.f.r)
	ctx := tools.WithAgentID(tools.WithWorkspaceID(context.Background(), addrWS), addrReceiver)
	ctx = tools.WithTranscriptSessionID(ctx, h.sessionID)
	res := tools.NewAnswerRequestTool(msg).Execute(ctx, map[string]any{"request_id": h.requestID, "text": "The resumed L4 budget is forty."})
	require.False(t, res.IsError, "CA 3c44e75: answer_request must accept the same pre-Stop id after Resume: %s", res.ForLLM)
	wake, got := addrDrainInbound(t, h.f.bus)
	require.True(t, got, "the accepted post-Resume answer wakes the real asker")
	require.Equal(t, h.askerSession, wake.SessionID)
	require.Contains(t, wake.Content, h.requestID)
	require.Contains(t, wake.Content, "The resumed L4 budget is forty.")
	require.Equal(t, "1", wake.Metadata[ownerWakeMetadataKey])
	require.Empty(t, wake.Metadata[requestReminderMetadataKey], "the post-Resume answer is not a request reminder")
	_, stillOpen := h.f.al.pendingRequests.Load(h.requestID)
	require.False(t, stillOpen, "only the accepted post-Resume answer settles the peer request")
	t.Logf("Resume answer: caller=%s accepted=true asker_woken=true pending=false", h.caller)
}

func l4AssertFreshPeerInput(t *testing.T, p *r1CompletionProvider, index int, requestID string) {
	t.Helper()
	calls := p.Requests()
	require.Greater(t, len(calls), index, "instrument: at least one post-Resume model call actually ran")
	// Historical helper name retained. CA 3c44e75 permits the original delivered
	// request anywhere in EACH post-Resume call's conversation, not its clock.
	for callIndex := index; callIndex < len(calls); callIndex++ {
		messages := calls[callIndex]
		conversation := requireConversationBeforeVolatileTail(t, messages)
		require.True(t, messages[len(messages)-1].Volatile, "instrument: exclude only the tagged final clock tail")
		if callIndex == index {
			latestUser := conversation[len(conversation)-1]
			require.Equal(t, "user", latestUser.Role, "instrument: the first post-Resume call ends with its human input")
			require.False(t, latestUser.Volatile, "instrument: the resumed conversation is not a request-only note")
		}
		var visible string
		for _, message := range conversation {
			if message.Role != "system" && !message.Volatile {
				visible += message.Content + "\n"
			}
		}
		idVisible := assert.Contains(t, visible, requestID, "CA 3c44e75: the post-Resume conversation must retain the delivered request id")
		bodyVisible := assert.Contains(t, visible, l4PeerQuestion, "CA 3c44e75: the post-Resume conversation must retain the peer request body")
		t.Logf("Resume conversation: call=%d id_visible=%v body_visible=%v volatile_tail_excluded=true", callIndex+1, idVisible, bodyVisible)
	}
}
