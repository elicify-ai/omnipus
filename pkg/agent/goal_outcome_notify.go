package agent

import (
	"errors"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
)

// GoalOutcomeEvent reports a session goal's ending to the notification centre
// (notifications spec §8.1: goal_reached / goal_given_up). It is sent once per
// ending, after the goal's own outcome row was saved. ChatTitle is the same
// label the goal-pause entry uses.
// not-wire-format
type GoalOutcomeEvent struct {
	SessionID string
	GoalID    string
	AgentID   string
	ChatTitle string
	GoalText  string
	Ending    generated.GoalOutcomeEnding
}

// GoalOutcomeFunc receives GoalOutcomeEvent.
type GoalOutcomeFunc func(GoalOutcomeEvent)

// GoalResumedFunc receives the id of a goal whose waiting-on-user or blocked
// pause was lifted (§6: goal_paused is resolved when the goal resumes).
type GoalResumedFunc func(goalID string)

// SetGoalOutcomeHook installs the single receiver. Nil removes it.
func (al *AgentLoop) SetGoalOutcomeHook(fn GoalOutcomeFunc) {
	if al == nil {
		return
	}
	if fn == nil {
		al.goalOutcomeHook.Store(nil)
		return
	}
	al.goalOutcomeHook.Store(&fn)
}

// SetGoalResumedHook installs the single receiver. Nil removes it.
func (al *AgentLoop) SetGoalResumedHook(fn GoalResumedFunc) {
	if al == nil {
		return
	}
	if fn == nil {
		al.goalResumedHook.Store(nil)
		return
	}
	al.goalResumedHook.Store(&fn)
}

// notifyGoalOutcome sends the ending to the hook. The chat title is read from
// the session's metadata; a session that cannot be read still reports the
// ending (the receiver applies the recipient rule, which refuses an unreadable
// owner) under the untitled label.
func (al *AgentLoop) notifyGoalOutcome(sessionID, agentID string, outcome generated.GoalOutcome) {
	if al == nil {
		return
	}
	hook := al.goalOutcomeHook.Load()
	if hook == nil {
		return
	}
	title := untitledGoalPauseChat
	if store := al.ResolveSessionStore(sessionID); store != nil {
		meta, err := store.GetMeta(sessionID)
		if err == nil && meta != nil {
			title = al.goalPausedChatTitle(meta)
			if agentID == "" {
				agentID = meta.AgentID
			}
		} else {
			al.reportGoalReadError(sessionID, "read chat title for the goal outcome notification", errors.New("chat metadata could not be read"))
		}
	}
	(*hook)(GoalOutcomeEvent{
		SessionID: sessionID, GoalID: outcome.GoalId, AgentID: agentID,
		ChatTitle: title, GoalText: outcome.GoalText, Ending: outcome.Ending,
	})
}

// notifyGoalResumed tells the hook that goalID's pause was lifted.
func (al *AgentLoop) notifyGoalResumed(goalID string) {
	if al == nil || goalID == "" {
		return
	}
	if hook := al.goalResumedHook.Load(); hook != nil {
		(*hook)(goalID)
	}
}

// NotificationChatLabel is the chat label a notification names ({chat} in
// notifications spec §13.6): a main chat's sidebar label, a chat's own title,
// or "an untitled chat" — never an agent or session id. A chat that cannot be
// read is "an untitled chat".
func (al *AgentLoop) NotificationChatLabel(sessionID string) string {
	if al == nil || sessionID == "" {
		return untitledGoalPauseChat
	}
	store := al.ResolveSessionStore(sessionID)
	if store == nil {
		return untitledGoalPauseChat
	}
	meta, err := store.GetMeta(sessionID)
	if err != nil || meta == nil {
		return untitledGoalPauseChat
	}
	return al.goalPausedChatTitle(meta)
}
