// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"errors"
	"slices"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

var _ tools.SignInCards = (*agentLoopBrowserResolver)(nil)

// OpenSignInCard asks the person of this chat for the second step of a sign-in.
func (r *agentLoopBrowserResolver) OpenSignInCard(ctx context.Context, ask tools.SignInAsk) (tools.SignInCard, error) {
	cards := r.al.SecretRequests()
	if cards == nil {
		return nil, errors.New("secure cards are not available")
	}
	limit, origin := r.al.GetConfig().Gateway.TimeToAnswer(), tools.ToolTurnOrigin(ctx)
	if nobody := tools.NobodyForSignIn(ctx); nobody != "" {
		return secretrequest.EndedSignInCard(nobody, limit), nil
	}
	card, err := cards.OpenSignInCard(ctx, secretrequest.SignInRequest{
		SessionID: tools.ToolTranscriptSessionID(ctx), AgentID: tools.ToolAgentID(ctx),
		ChatID: tools.ToolChatID(ctx), OriginLabel: origin.Label(),
		Site: ask.Site, Words: ask.Words, Field: ask.Field, Limit: limit,
	})
	if err != nil {
		return nil, err // not card: a nil pointer in the interface is not nil
	}
	return card, nil
}

// stopSignInCards ends the sign-in cards of an accepted Stop: those of the sessions
// it reached, and those of the helpers in the stopped chat. The turn that waits has
// to know of the Stop before its card ends, or it would ask the model again. A turn
// the Stop reached ends by itself. A helper's turn that waits ends here, as it does
// when the Stop withdraws its approval question.
func (al *AgentLoop) stopSignInCards(sessionID string, reached []string) {
	al.secretRequests.mu.Lock()
	cards := al.secretRequests.registry
	al.secretRequests.mu.Unlock()
	if cards == nil {
		return
	}
	for _, stopped := range append(slices.Clone(reached), sessionID) {
		for _, id := range cards.SignInWaits(stopped) {
			ts, _ := al.activeTurnForCancel(id, CancelScope{SessionID: id, TurnOnly: true}).(*turnState)
			if ts != nil && !ts.cancelFired.Load() {
				if id == stopped {
					continue // a newer turn, which this Stop does not mean
				}
				ts.requestHardAbort()
			}
			cards.StopSignIn(id)
		}
	}
}

// tellSignInCards ends the open sign-in card of the agent that a person's message
// goes to. The message is in the queue already, so the agent reads it next.
func (al *AgentLoop) tellSignInCards(msg bus.InboundMessage, sessionID string) {
	if !msg.OperatorPrompt || sessionID == "" {
		return
	}
	if cards := al.SecretRequests(); cards != nil {
		cards.PersonWrote(sessionID)
	}
}
