// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Outbound response publishing for the agent loop. This code moved here from
// loop.go (pure move, no behavior change) so the CHECK round-2 fix commit
// could hold pkg/agent/loop.go under its shrink-only size-budget pin
// (scripts/budgets/files.txt) — pkg/agent/CLAUDE.md: new code belongs in a
// sibling file, not appended to the pinned loop.go.
package agent

import (
	"context"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// runTurnForReply hands the outbound path this exact turn's identity. A
// successful silent end has no queued reply, even if it streamed narration.
func (al *AgentLoop) runTurnForReply(ctx context.Context, ts *turnState) (turnResult, error) {
	if entry := ordinaryExecutionFromContext(ctx); entry != nil &&
		entry.disposition == ts.opts.executionDisposition && !ts.opts.SendResponse {
		entry.replyTurn = ts
	}
	result, err := al.runTurn(ctx, ts)
	if err == nil && result.finalContent == "" {
		al.bus.SettleStreamedResponse(ts.streamerChannel(), ts.chatID, ts.turnID, true)
	}
	return result, err
}

// publishResponseIfNeeded publishes response to the bus unless it is empty or
// the turn already sent a message via the send_message tool this round. Every
// inbound caller with a reply the user has not yet seen goes through this one
// path: loop.go's unroutable-message frame, the session worker's turn end and
// terminal frames, and the revived ordinary-root turn (revive_support.go).
func (al *AgentLoop) publishResponseIfNeeded(ctx context.Context, ag *AgentInstance, channel, chatID, response, sessionID string) {
	turnID := ordinaryReplyTurnID(ctx)
	// The ordinary returned reply has joined its cut. The settled decision
	// cannot change while the legacy non-streaming send sits on the bus.
	if response == "" || ordinaryReplyExpired(ctx, channel, chatID, sessionID, turnID) {
		al.bus.SettleStreamedResponse(channel, chatID, turnID, true)
		return
	}

	// With no producing agent (an unroutable-message reply) there is no
	// "already sent" tracker to consult: publish, never borrowing another
	// agent's state (omnipus-system-agent FR-132, §6.4).
	alreadySent := false
	if ag != nil {
		if tool, ok := ag.Tools.Get("send_message"); ok {
			if mt, ok := tool.(*tools.MessageTool); ok {
				alreadySent = mt.HasSentInRound()
			}
		}
	}

	if alreadySent {
		al.bus.SettleStreamedResponse(channel, chatID, turnID, true)
		logger.DebugCF(
			"agent",
			"Skipped outbound (message tool already sent)",
			map[string]any{"channel": channel},
		)
		return
	}

	// U8 (FR-028): in a main, a connector is reached only by reply_to - the
	// default send is refused once, visibly, never guessed to a sender.
	if al.mainConnectorTurn(channel, sessionID) {
		al.refuseMainConnectorDefaultSend(ctx, channel, sessionID, ag)
		return
	}

	if !claimOrdinaryReplyEnd(ctx) {
		// The turn wrote its answer to the chat before it returned it here, so
		// only the live copy is left out.
		al.bus.SettleStreamedResponse(channel, chatID, turnID, true)
		logger.WarnCF("agent", "Skipped outbound (the save deadline already ended this turn)",
			map[string]any{"channel": channel, "session_id": sessionID, "turn_id": turnID, "content_len": len(response)})
		return
	}
	if err := al.bus.PublishOutbound(ctx, bus.OutboundMessage{
		Channel:   channel,
		ChatID:    chatID,
		Content:   response,
		SessionID: sessionID,
	}); err != nil {
		logger.ErrorCF("agent", "Failed to publish outbound response",
			map[string]any{"channel": channel, "chat_id": chatID, "error": err.Error()})
		return
	}
	logger.InfoCF("agent", "Published outbound response",
		map[string]any{
			"channel":     channel,
			"chat_id":     chatID,
			"content_len": len(response),
		})
}
