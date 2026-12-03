package gateway

import (
	"fmt"
	"log/slog"
	"strings"
	"unicode"

	"github.com/elicify-ai/omnipus/pkg/agent"
	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// goalPausedNotifier sends goal_paused through the centre router (§8.1). The
// agent reads the session owner before calling this hook and does not call it
// when the owner is unreadable, so the owner here is always a successful read:
// set → that user, empty → every configured account (R1).
func goalPausedNotifier(store *notifications.Store, emitter notificationEmitter, getCfg func() *config.Config) agent.GoalPausedFunc {
	return func(event agent.GoalPausedEvent) {
		if store == nil {
			slog.Error("goal: pause notification store unavailable; no centre entry", "session_id", event.SessionID, "goal_id", event.GoalID)
			return
		}
		reason := goalPausedReason(maskBeforeShortening(notifications.TypeGoalPaused, event.GoalID, event.Reason))
		deliverNotifications(emitter, store.Notify(notifications.Event{
			Kind:        notifications.TypeGoalPaused,
			Title:       fmt.Sprintf("Goal paused in %s", event.ChatTitle),
			Body:        reason,
			Target:      notifications.Target{Screen: notifications.ScreenChat, SessionID: event.SessionID},
			CoalesceKey: "goal_paused:" + event.GoalID,
			AgentID:     event.AgentID,
			Audience: notifications.Audience{
				Scope: notifications.AudienceSession, Owner: event.Owner, OwnerReadable: true,
				Accounts: configuredAccounts(getCfg),
			},
		}))
	}
}

// goalOutcomeNotifier turns a session goal's ending into goal_reached or
// goal_given_up (§6, §8.1): met → reached; rounds_exhausted and other → given
// up; stopped_by_user is the user's own action → no entry. Every ending
// resolves the goal's open goal_paused entry. Recipients follow R1 on the
// goal's session.
func goalOutcomeNotifier(store *notifications.Store, emitter notificationEmitter, getCfg func() *config.Config,
	resolve func(string) *session.UnifiedStore,
) agent.GoalOutcomeFunc {
	return func(event agent.GoalOutcomeEvent) {
		if store == nil {
			slog.Error("goal: outcome notification store unavailable; no centre entry", "session_id", event.SessionID, "goal_id", event.GoalID)
			return
		}
		deliverNotifications(emitter, store.Resolve(notifications.TypeGoalPaused, "goal_paused:"+event.GoalID))
		var kind, title string
		switch event.Ending {
		case generated.GoalOutcomeEndingMet:
			kind, title = notifications.TypeGoalReached, fmt.Sprintf("Goal reached in %s", event.ChatTitle)
		case generated.GoalOutcomeEndingRoundsExhausted, generated.GoalOutcomeEndingOther:
			kind, title = notifications.TypeGoalGivenUp, fmt.Sprintf("Goal given up in %s", event.ChatTitle)
		default:
			return
		}
		deliverNotifications(emitter, store.Notify(notifications.Event{
			Kind:        kind,
			Title:       title,
			Body:        truncateRunes(strings.TrimSpace(maskBeforeShortening(kind, event.GoalID, event.GoalText)), goalOutcomeBodyMaxRunes),
			Target:      notifications.Target{Screen: notifications.ScreenChat, SessionID: event.SessionID},
			CoalesceKey: "goal:" + event.GoalID,
			AgentID:     event.AgentID,
			Audience:    sessionAudience(resolve, event.SessionID, configuredAccounts(getCfg)),
		}))
	}
}

// goalOutcomeBodyMaxRunes bounds the goal text in a goal outcome entry (§13.6).
const goalOutcomeBodyMaxRunes = 160

// goalResumedNotifier resolves goal_paused when the goal's pause is lifted.
func goalResumedNotifier(store *notifications.Store, emitter notificationEmitter) agent.GoalResumedFunc {
	return func(goalID string) {
		if store == nil {
			return
		}
		deliverNotifications(emitter, store.Resolve(notifications.TypeGoalPaused, "goal_paused:"+goalID))
	}
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:markerSafeCut(r, n-1)]) + "…"
}

// markerSafeCut moves a cut at rune index cut back to the start of a
// "[redacted]" marker the cut would split, so shortened masked text never
// shows a broken marker.
func markerSafeCut(r []rune, cut int) int {
	marker := []rune(logger.MaskReplacement)
	for i := max(cut-len(marker)+1, 0); i < cut; i++ {
		if i+len(marker) <= len(r) && string(r[i:i+len(marker)]) == logger.MaskReplacement {
			return i
		}
	}
	return cut
}

// goalPausedReason follows the chief's 160-code-point default. Short reasons
// are byte-for-byte unchanged, including trailing whitespace. Only a truncated
// prefix is trimmed, then receives one Unicode ellipsis.
func goalPausedReason(reason string) string {
	points := []rune(reason)
	if len(points) <= 160 {
		return reason
	}
	return strings.TrimRightFunc(string(points[:markerSafeCut(points, 159)]), unicode.IsSpace) + "…"
}
