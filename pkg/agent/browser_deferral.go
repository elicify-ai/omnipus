// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_deferral.go: what a turn tells the browser tools about its chat, and what
// a person's message means for them while a turn runs.
package agent

import (
	"context"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// browserRootChatSessionID returns the id of the chat that a turn belongs to:
// turnState.routingSessionID (ADR-057 FR-011), which a whole delegation subtree
// inherits, so it is the person's chat for a helper too.
//
// The ONE routingSessionID read this file performs is intentionally kept in
// this single small function — see
// routing_session_id_consumer_set_adr057_test.go's u19 classifier, which
// this file's name and this function's name are keyed against.
func browserRootChatSessionID(ts *turnState) string {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return string(ts.routingSessionID) // u19:browser-gate
}

// withBrowserRootChatSessionID puts that id into the context of the tools
// (tools.WithToolRootChatSessionID). A turn without a chat (cron, heartbeat, task)
// gives "".
func withBrowserRootChatSessionID(ctx context.Context, ts *turnState) context.Context {
	return tools.WithToolRootChatSessionID(ctx, browserRootChatSessionID(ts))
}

// personWroteDuringTurn tells the open sign-in cards that a person's message reached
// a chat, or a helper, that is already working. Only a person's message does this
// (bus.InboundMessage's OperatorPrompt), never the result of a helper, a timer or
// another agent.
func (al *AgentLoop) personWroteDuringTurn(msg bus.InboundMessage) {
	if !msg.OperatorPrompt {
		return
	}
	sessionID := msg.SessionID
	if sessionID == "" {
		// A channel message names its chat only through the route.
		if route, _, err := al.resolveMessageRoute(msg); err == nil {
			if running, ok := al.activeTurnStates.Load(resolveScopeKey(route, msg.SessionKey)); ok {
				if ts, ok := running.(*turnState); ok {
					sessionID = ts.transcriptSessionID
				}
			}
		}
	}
	if sessionID == "" {
		// The turn that this message starts knows its chat and tells them then.
		logger.WarnCF("agent", "A person's message did not reach the open sign-in cards yet: its chat is not known",
			map[string]any{"channel": msg.Channel, "chat_id": msg.ChatID})
		return
	}
	al.tellSignInCards(msg, sessionID)
}
