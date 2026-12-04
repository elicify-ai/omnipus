// stop_notice_empty_session_test.go — Chief Architect ruling 2026-12-02
// 14:13Z (recorded b639524), carried onto the landing-2 carrier (brief 11
// W8): a Stop latch with no session has no chat to show a line in —
// publishStopLine (pkg/gateway/stop_line.go) must log an ERROR naming the
// recipient and the stop class, and store nothing and push nothing. The
// contract is unchanged from the landing-1 guard on publishStopNotice; only
// the producer moved (D68). The log is captured by swapping the slog default
// handler, as the boot-log tests do.

package gateway

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/notifications"
)

func TestStopNotice_EmptySessionLogsRecipientAndClass(t *testing.T) {
	f := newStopHelperApprovalFixture(t)
	f.h.notifStore = notifications.NewStore(t.TempDir())

	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	forward := &eventForwardState{h: f.h, wc: f.wc}
	f.al.SetEventSyncTap(func(event agent.Event) {
		f.h.hubSyncTap(event)
		if event.Kind == agent.EventKindNotification {
			forward.onNotification(event)
		}
	})

	// A latch expiry with NO session (the same shape the latch_no_session
	// case drives): today it reaches publishStopNotice with an empty session
	// id and has no dedicated guard.
	f.h.buildCancelHooks(f.wc).OnLatchExpired(agent.CancelScope{Channel: "webchat", ChatID: "old-chat"},
		agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})

	logs := buf.String()
	require.Contains(t, logs, "ERROR",
		"CA ruling 14:13Z: the empty-session stop notice logs at ERROR level, got log output:\n%s", logs)
	require.Contains(t, logs, "stop-helper-owner",
		"CA ruling 14:13Z: the ERROR names the recipient the notice would have reached, got log output:\n%s", logs)
	require.Contains(t, logs, "latch",
		"CA ruling 14:13Z: the ERROR names the stop class, got log output:\n%s", logs)

	frames := drainStopNoticeInputs(t, f)
	assert.Empty(t, frames, "nothing is pushed for an empty session")
	stored, err := f.h.notifStore.ListForUser("stop-helper-owner")
	require.NoError(t, err)
	assert.Empty(t, stored, "nothing is stored for an empty session")
}
