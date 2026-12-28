// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"errors"
	"slices"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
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
//
// A task's card that only stands in the stopped chat is left alone by a first Stop
// (stopAll false), and so is the turn that waits for it: the person can still sign
// in. Stop all ends both, and so does a Stop of the task's own run.
func (al *AgentLoop) stopSignInCards(sessionID string, reached []string, stopAll bool) {
	al.secretRequests.mu.Lock()
	cards := al.secretRequests.registry
	al.secretRequests.mu.Unlock()
	if cards == nil {
		return
	}
	for _, stopped := range append(slices.Clone(reached), sessionID) {
		for _, id := range cards.SignInWaits(stopped) {
			if !stopAll && id != stopped && al.inOtherTaskRun(id, stopped) {
				continue
			}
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

// inOtherTaskRun reports whether sessionID belongs to the run of a task that
// stopped does not belong to. A chain of parents that cannot be read counts as
// no task run, so that a Stop ends the card rather than leaving it open.
func (al *AgentLoop) inOtherTaskRun(sessionID, stopped string) bool {
	taskID, err := al.taskRunOfSession(sessionID)
	if err != nil || taskID == "" {
		if err != nil {
			logger.WarnCF("agent", "Stop could not read whose run a sign-in card belongs to; the card is ended",
				map[string]any{"session_id": sessionID, "stopped_session_id": stopped, "error": err.Error()})
		}
		return false
	}
	own, err := al.taskRunOfSession(stopped)
	if err != nil {
		logger.WarnCF("agent", "Stop could not read whether the stopped chat is a task's run; the task's sign-in card is ended",
			map[string]any{"session_id": sessionID, "stopped_session_id": stopped, "error": err.Error()})
		return false
	}
	return own != taskID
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
