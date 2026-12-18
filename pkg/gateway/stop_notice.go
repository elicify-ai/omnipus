package gateway

import (
	"log/slog"

	"github.com/elicify-ai/omnipus/pkg/notifications"
)

// publishStopNotice reports a Stop operation, never the end of a chat turn.
// It is the existing Stop outcome notice, kept as it works today until
// landing 2 replaces it with the §11.2 chat line (Chief Architect ruling
// 2026-12-02 on D68; spec §1.6 Out). It goes through the notification router
// as a stop_notice entry for the person who pressed Stop only, opening the
// chat it concerns. It has no coalesce key: every failed Stop makes its own
// new unread entry (Chief Architect ruling 2026-12-02 12:33Z); the session hub must not turn it into a chat error or
// attach a session sequence number.
func (h *WSHandler) publishStopNotice(wc *wsConn, sessionID, class, title, body, severity string) {
	if wc == nil || wc.userID == "" {
		// No authenticated recipient: do not replace it with a broadcast or
		// widen the audience of this Stop. Its original outcome still returns
		// through the calling Stop path; keep the operational trace.
		logsafeWarn("ws: Stop notice has no recipient", "session_id", sessionID, "class", class, "message", body)
		return
	}
	if sessionID == "" {
		// A Stop with no session (a latch expiry with no session) has no chat
		// to open: store nothing, push nothing, and leave one ERROR naming who
		// would have been told and which Stop outcome it was (Chief Architect
		// ruling 2026-12-02 14:13Z).
		slog.Error("ws: Stop notice has no session; no centre entry",
			"recipient", wc.userID, "class", class, "title", title, "message", body)
		return
	}
	if h.notifStore == nil {
		logsafeError("ws: Stop notification store unavailable; no centre entry",
			"session_id", sessionID, "recipient", wc.userID, "class", class, "message", body)
		return
	}
	ev := notifications.Event{
		Kind:     notifications.TypeStopNotice,
		Title:    title,
		Body:     body,
		Severity: severity,
		Target:   notifications.Target{Screen: notifications.ScreenChat, SessionID: sessionID},
		Audience: notifications.Audience{Scope: notifications.AudienceUser, Owner: wc.userID},
	}
	deliverNotifications(h.notificationEmitter(), h.notifStore.Notify(ev))
}
