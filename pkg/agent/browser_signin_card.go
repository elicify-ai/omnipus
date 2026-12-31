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
		ChatID: tools.ToolChatID(ctx), OriginLabel: origin.Label(), JobOrigin: tools.ToolJobOrigin(ctx),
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
		// The helpers inside a stopped task run stand in another chat.
		waits := append(cards.SignInWaits(stopped), al.helpersOfRun(cards.SignInOwners(), stopped)...)
		slices.Sort(waits)
		for _, id := range slices.Compact(waits) {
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
	runChat, err := al.otherTaskRunChat(sessionID, stopped)
	if err != nil {
		logger.WarnCF("agent", "Stop could not read whose run a card belongs to; the card is ended",
			map[string]any{"session_id": sessionID, "stopped_session_id": stopped, "error": err.Error()})
		return false
	}
	return runChat != ""
}

// otherTaskRunChat is the one rule for a card that stands in the chat `chat`
// and belongs to sessionID: when sessionID belongs to the run of a task that
// chat does not belong to, it returns that run's own chat, and "" otherwise.
// A first Stop of chat leaves such a card alone (inOtherTaskRun), and an answer
// to it asks the stop mark of the run instead of that of chat
// (secretCardStopChat). An error means that a chain of parents could not be read.
func (al *AgentLoop) otherTaskRunChat(sessionID, chat string) (string, error) {
	taskID, runChat, err := al.taskRunChatOfSession(sessionID)
	if err != nil || taskID == "" {
		return "", err
	}
	own, err := al.taskRunOfSession(chat)
	if err != nil || own == taskID {
		return "", err
	}
	return runChat, nil
}

// secretCardStopChat names the chat whose stop mark decides, beside the mark of
// the card's own session, whether a card of owner that stands in the chat root
// can still be answered and continued: root itself, or for a card of another
// task's run the run's own chat. A first Stop of root leaves that card open,
// so root's mark must not refuse its answer; every other Stop ends the card
// itself. A chain that cannot be read keeps root, as before.
func (al *AgentLoop) secretCardStopChat(owner, root string) string {
	runChat, err := al.otherTaskRunChat(owner, root)
	if err != nil {
		logger.WarnCF("agent", "an answer to a card could not read whose run the card belongs to; the stop mark of its chat decides",
			map[string]any{"session_id": owner, "root_session_id": root, "error": err.Error()})
		return root
	}
	if runChat == "" {
		return root
	}
	return runChat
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
