package gateway

import (
	"log/slog"
)

// publishStopNotice records a Stop operation's outcome. A Stop outcome is the
// result of the user's own action, so it never enters the notification centre
// (notifications spec D68, D31). Its in-chat Warning line belongs to the
// system-line work of §11.2, which is not part of landing 1; until then the
// outcome is kept in the gateway log, and the calling Stop path still returns
// its own result to the person who pressed Stop.
func (h *WSHandler) publishStopNotice(wc *wsConn, sessionID, class, title, body, severity string) {
	user := ""
	if wc != nil {
		user = wc.userID
	}
	slog.Warn("ws: Stop outcome (not a centre notification, D68)",
		"session_id", sessionID, "user", user, "class", class, "severity", severity, "title", title, "message", body)
}
