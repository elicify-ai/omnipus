// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// redirectOrdinarySession is /stop-redirect on an ordinary chat (founder
// decision 2026-10-06: it redirects the chat itself). It stops THIS session's
// current turn through the one Stop (session scope), and once that turn has
// stopped it continues the same chat with instruction as the next user
// message: exactly one new turn, through the same path a person's message
// takes. replyChannel/replyChatID name where the chat's replies go; empty
// values come from the session's own metadata.
//
// The wait for the stop runs on its own goroutine, owned by the loop (it
// counts as an active request and ends on shutdown); a redirect that cannot
// be applied is told to the chat, never dropped.
func (al *AgentLoop) redirectOrdinarySession(ctx context.Context, sessionID, instruction, userID, replyChannel, replyChatID string) error {
	sessionID = strings.TrimSpace(sessionID)
	instruction = strings.TrimSpace(instruction)
	switch {
	case sessionID == "":
		return fmt.Errorf("redirect requires a session")
	case strings.TrimSpace(userID) == "":
		return fmt.Errorf("redirect requires an authenticated sender")
	case instruction == "":
		return fmt.Errorf("redirect requires an instruction")
	}
	msg, err := al.ordinaryRedirectMessage(sessionID, instruction, userID, replyChannel, replyChatID)
	if err != nil {
		return err
	}
	// Registered before this redirect's own Stop, so no later Stop can miss
	// the instruction while it waits (#2043 FR-036); its own Stop never marks
	// it. Every path that does not start the wait below ends it.
	pending := al.registerPendingRedirect(sessionID)
	started := false
	defer func() {
		if !started {
			pending.finish()
		}
	}()
	res, err := al.StopSession(ctx, StopRequest{
		SessionID: sessionID,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: userID},
		Channel:   msg.Channel,
		// This Stop is the redirect's own: it never drops a redirect already
		// waiting on this chat (two redirects both run, as before #2043).
		fromRedirect: true,
	})
	if err != nil {
		return fmt.Errorf("stop this chat's current turn: %w", err)
	}
	if res.RootErr != nil {
		return fmt.Errorf("stop this chat's current turn: %w", res.RootErr)
	}
	if len(res.Report.Unreachable) > 0 {
		return fmt.Errorf("stop this chat's current turn: %s", res.Report.Unreachable[0].Reason)
	}
	if !al.beginActiveRequest() {
		return fmt.Errorf("the agent is shutting down; the current turn was stopped but the new instruction was not applied")
	}
	waitCtx := al.inboundRunContext()
	started = true
	go func() {
		defer al.endActiveRequest()
		// The new turn's goroutine, once it took the hand-over, finishes it
		// at admission; otherwise the wait ends it here.
		defer pending.finishUnlessHandedOver()
		al.continueOrdinaryAfterStopPending(waitCtx, msg, redirectWaitDeadline, pending)
	}()
	return nil
}

// ordinaryRedirectMessage builds the person's next message for the chat:
// its own channel and chat (from metadata when not given), the person as
// sender, and the chat's own agent.
func (al *AgentLoop) ordinaryRedirectMessage(sessionID, instruction, userID, replyChannel, replyChatID string) (bus.InboundMessage, error) {
	var none bus.InboundMessage
	store := al.ResolveSessionStore(sessionID)
	if store == nil {
		return none, fmt.Errorf("redirect: session %q not found", sessionID)
	}
	meta, err := store.GetMeta(sessionID)
	if err != nil || meta == nil {
		return none, fmt.Errorf("redirect: read session %q: %w", sessionID, errors.Join(err, errNilMeta(meta)))
	}
	channel, chatID, instanceID := ordinaryRedirectRoute(sessionID, meta, replyChannel, replyChatID)
	agentID := strings.TrimSpace(meta.AgentID)
	if lifecycle := al.GetSessionLifecycleStore(); lifecycle != nil {
		if rec, loadErr := lifecycle.Load(sessionID); loadErr == nil && strings.TrimSpace(rec.AgentID) != "" {
			agentID = rec.AgentID
		}
	}
	provenance := redirectProvenance(replyChannel, instanceID)
	msg := bus.InboundMessage{
		Channel: channel, ChatID: chatID, InstanceID: instanceID, SessionID: sessionID, Content: instruction,
		Sender: bus.SenderInfo{CanonicalID: userID}, GatewayUserID: userID, UserInitiated: true,
		// The redirect has no field for a model, so the person could not pick
		// one here: the chat's pick stays.
		ContinuesChat:    true,
		Provenance:       provenance,
		WebPersonMessage: provenance.Eligible(func(o bus.Origin) bool { return o == bus.OriginWeb }),
	}
	if agentID != "" {
		msg.Metadata = map[string]string{"agent_id": agentID}
	}
	return msg, nil
}

// ordinaryRedirectRoute names where the chat's replies go. A channel the
// caller states (a channel control typed in that chat) is used with the chat id
// it states. Otherwise (the web frame states no chat) the session's outside
// reply address is used when it has one (#1931 FR-001/FR-002: a connector
// conversation redirected from the web frame continues on its real channel and
// peer); every other session (Main, scheduled, task, verifier, web chat, a
// connector conversation without a recorded chat id) continues in its own web
// chat. The stored place alone never refuses a redirect.
func ordinaryRedirectRoute(sessionID string, meta *session.UnifiedMeta, replyChannel, replyChatID string) (channel, chatID, instanceID string) {
	channel = strings.TrimSpace(replyChannel)
	chatID = strings.TrimSpace(replyChatID)
	if channel != "" && channel != "web" {
		if chatID == "" {
			chatID = sessionID
		}
		return channel, chatID, ""
	}
	if place, peer, instance, ok := meta.OutsideReplyAddress(); ok {
		return place, peer, instance
	}
	return "webchat", sessionID, ""
}

func errNilMeta(meta *session.UnifiedMeta) error {
	if meta == nil {
		return errors.New("no session metadata")
	}
	return nil
}

// continueOrdinaryAfterStop waits until the chat's stopped turn has ended,
// then records the instruction as the chat's next user message and runs one
// turn with it. A wait that ends without the turn stopping (deadline,
// shutdown) or a refused recording is reported to the chat.
func (al *AgentLoop) continueOrdinaryAfterStop(ctx context.Context, msg bus.InboundMessage, wait time.Duration) {
	al.continueOrdinaryAfterStopPending(ctx, msg, wait, nil)
}

// stopRedirectHandoffTestHook is a test-only synchronization seam fired in
// continueOrdinaryAfterStopPending right after a successful beginHandoff and
// before the hand-over's first write (transcript, capture or routing). It
// lets a test hold the redirect inside its hand-over window and send a Stop
// there (#2043 FR-036), without timing. It may block; no lock is held when it
// is called. It receives the session id only. Always nil in production; set
// only by tests in this package, which restore it with t.Cleanup.
var stopRedirectHandoffTestHook func(sessionID string)

// continueOrdinaryAfterStopPending is continueOrdinaryAfterStop for a redirect
// whose wait is registered as pending: a Stop accepted before the new turn
// starts drops the instruction, and the chat is told it was not run (#2043
// FR-036). The instruction is then not recorded either. From the hand-over on
// (beginHandoff) a new Stop waits until the new turn is admitted and then
// stops that turn, so no Stop falls between the two
// (stop_redirect_pending.go).
func (al *AgentLoop) continueOrdinaryAfterStopPending(ctx context.Context, msg bus.InboundMessage, wait time.Duration, pending *pendingRedirect) {
	deadline := time.Now().Add(wait)
	poll := time.NewTicker(redirectPollInterval)
	defer poll.Stop()
	for !al.ordinaryTurnStopped(msg.SessionID) {
		if pending.wasStopped() {
			break
		}
		if time.Now().After(deadline) {
			al.reportUndeliveredOrdinaryRedirect(msg, fmt.Errorf("the current turn did not stop within %s", wait))
			return
		}
		select {
		case <-ctx.Done():
			al.reportUndeliveredOrdinaryRedirect(msg, fmt.Errorf("the agent shut down before the current turn stopped: %w", ctx.Err()))
			return
		case <-poll.C:
		}
	}
	if !pending.beginHandoff() {
		logger.InfoCF("agent", "redirect: a Stop arrived before the new instruction started; it is not run",
			map[string]any{"session_id": msg.SessionID})
		al.tellRedirectChat(msg, redirectStoppedBeforeRunLine)
		return
	}
	if stopRedirectHandoffTestHook != nil {
		stopRedirectHandoffTestHook(msg.SessionID)
	}
	// A web chat's user messages are recorded by the web intake; this
	// message does not pass through it, so it is recorded here. Every other
	// channel's turn records its own user message.
	if msg.Channel == "webchat" {
		store := al.ResolveSessionStore(msg.SessionID)
		if store == nil {
			al.reportUndeliveredOrdinaryRedirect(msg, fmt.Errorf("session %q has no store", msg.SessionID))
			return
		}
		entry := session.TranscriptEntry{
			ID: "redirect-" + uuid.NewString(), Role: "user", Content: msg.Content,
			AgentID: msg.Metadata["agent_id"], Timestamp: time.Now().UTC(),
		}
		if err := store.AppendTranscriptStrict(msg.SessionID, entry); err != nil {
			al.reportUndeliveredOrdinaryRedirect(msg, fmt.Errorf("the instruction could not be saved: %w", err))
			return
		}
		// #2043 HO-1: the web intake that shows a typed message live is not
		// on this path; show the saved instruction live as the person's bubble.
		al.publishUserEntry(msg.SessionID, entry)
	}
	// #1931 FR-028: a Main continued on a connector chat runs its instruction
	// as a captured request of that chat (admission records the transcript).
	if al.mainConnectorTurn(msg.Channel, msg.SessionID) {
		al.continueMainConnectorRedirect(ctx, msg, pending)
		return
	}
	route, _, err := al.resolveMessageRoute(msg)
	if err != nil {
		al.reportUndeliveredOrdinaryRedirect(msg, fmt.Errorf("route the instruction: %w", err))
		return
	}
	if !al.runRevivedOrdinaryTurnNotifying(msg, resolveScopeKey(route, msg.SessionKey), nil, pending) {
		al.reportUndeliveredOrdinaryRedirect(msg, errors.New("the agent is shutting down"))
	}
}

// ordinaryTurnStopped reports whether the chat has no live turn and no Stop
// still in flight.
func (al *AgentLoop) ordinaryTurnStopped(sessionID string) bool {
	if al.activeTurnForCancel(sessionID, CancelScope{SessionID: sessionID, TurnOnly: true}) != nil {
		return false
	}
	lifecycle := al.GetSessionLifecycleStore()
	if lifecycle == nil {
		return true
	}
	rec, err := lifecycle.Load(sessionID)
	if err != nil {
		return errors.Is(err, session.ErrLifecycleNotFound)
	}
	return !lifecycleInFlightStopFence(rec)
}

// reportUndeliveredOrdinaryRedirect tells the chat that its redirect
// instruction was not applied, quoting the instruction the person sent so it
// can be sent again, and logs it.
func (al *AgentLoop) reportUndeliveredOrdinaryRedirect(msg bus.InboundMessage, cause error) {
	logger.ErrorCF("agent", "redirect: the new instruction was NOT applied to the chat",
		map[string]any{"session_id": msg.SessionID, "error": cause.Error()})
	replyCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := al.bus.PublishOutbound(replyCtx, bus.OutboundMessage{
		Channel: msg.Channel, ChatID: msg.ChatID, SessionID: msg.SessionID,
		Content: fmt.Sprintf("Redirect was not applied: %v. Your instruction was:\n%s\nSend it again.", cause, msg.Content),
	}); err != nil {
		logger.ErrorCF("agent", "redirect: the not-applied notice could not be sent",
			map[string]any{"session_id": msg.SessionID, "error": err.Error()})
	}
}

// redirectProvenance is the provenance of a person's redirect (I-2
// producers): typed in a channel conversation it is that connection's;
// otherwise it was typed in the web chat.
func redirectProvenance(replyChannel, instanceID string) bus.Provenance {
	channel := strings.TrimSpace(replyChannel)
	instance := strings.TrimSpace(instanceID)
	if channel != "" && channel != "web" && channel != "webchat" {
		// #2024: a redirect typed in a connector chat never gains the web
		// origin (which would grant the program token), even when the route
		// names no instance; the stated channel is then the connection's name.
		if instance == "" {
			instance = channel
		}
		return bus.NewProvenance(bus.ConnectorOrigin(instance))
	}
	if channel != "" && instance != "" {
		return bus.NewProvenance(bus.ConnectorOrigin(instance))
	}
	return bus.NewProvenance(bus.OriginWeb)
}
