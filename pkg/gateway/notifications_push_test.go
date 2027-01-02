// notifications_push_test.go — notifications spec T-23 / §7.2 + §8.3 +
// §8.4.3: every centre change reaches connected clients as the strict
// notification frames. The gateway schedule failure is driven through the
// REAL producer (scheduledRunner.onFailure) into the REAL store and the REAL
// WS forwarder (eventForwardState.onNotification); the asserted object is the
// frame on the wire, never the in-memory payload. Landing-1 contract: a new
// entry is one notification_created carrying the store's new revision
// (§8.4.3 — never zero, founder N2 = A); a coalesced refresh of the same
// unresolved entry is one notification_changed change "updated" for the same
// id (§8.3), and notification_changed has no popup field (§7.2, DS-FRAME
// row 2). Pop-up eligibility itself is judged per preferences and verified
// hands-on (UAT-ROWS lane C), not here.

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// pushStubExecutor satisfies scheduledExecutor by emitting the payload onto a
// real EventBus — the same event the production AgentLoop publishes — and
// holding the real session store the runner's R1 owner walk reads.
type pushStubExecutor struct {
	bus      *agent.EventBus
	cfg      *config.Config
	sessions *session.UnifiedStore
}

func (e *pushStubExecutor) ProcessScheduled(context.Context, string, string, string, string, string) (string, error) {
	return "", nil
}
func (e *pushStubExecutor) GetSessionStore() *session.UnifiedStore { return e.sessions }
func (e *pushStubExecutor) GetConfig() *config.Config              { return e.cfg }
func (e *pushStubExecutor) EmitNotification(p agent.NotificationPayload) {
	e.bus.Emit(agent.Event{Kind: agent.EventKindNotification, Payload: p})
}

// newPushRig wires store + runner + bus + real forwarder, and backs the
// runner with a REAL session store whose chat session is owned by dana —
// §8.1 R1: a run with a session notifies its root owner. The session's
// minted id is returned; frames for user dana arrive on the channel. The bus
// is closed and drained in cleanup, so every emitted frame is flushed before
// the test ends.
func newPushRig(t *testing.T) (*scheduledRunner, *notifications.Store, chan []byte, string) {
	t.Helper()
	store := notifications.NewStore(t.TempDir())
	cfg := config.DefaultConfig()
	cfg.Gateway.Users = []config.UserConfig{{Username: "dana"}}
	sessions, err := session.NewUnifiedStore(t.TempDir())
	require.NoError(t, err, "setup: the session store must open")
	closeStoreAtCleanup(t, sessions)
	meta, err := sessions.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err, "setup: the chat session must be created")
	owner := "dana"
	require.NoError(t, sessions.SetMeta(meta.ID, session.MetaPatch{Owner: &owner}),
		"setup: stamp the session owner (§8.1 R1)")
	bus := agent.NewEventBus()
	h := makeMinimalHandler()
	wc, ch := makeForwarderTestConn(256)
	wc.userID = "dana"
	done := runForwarder(h, wc, "chat", bus)
	t.Cleanup(func() { bus.Close(); <-done }) // close first, then wait — done only fires after Close
	runner := &scheduledRunner{
		notifs:    store,
		exec:      &pushStubExecutor{bus: bus, cfg: cfg, sessions: sessions},
		getConfig: func() *config.Config { return cfg },
	}
	return runner, store, ch, meta.ID
}

func readPushFrames(t *testing.T, ch chan []byte, want int) []json.RawMessage {
	t.Helper()
	frames := make([]json.RawMessage, 0, want)
	for len(frames) < want {
		select {
		case data := <-ch:
			frames = append(frames, json.RawMessage(data))
		case <-time.After(3 * time.Second):
			t.Fatalf("expected %d notification frames, got %d", want, len(frames))
		}
	}
	return frames
}

func TestNotificationPush_CreatedFrame(t *testing.T) {
	runner, store, ch, sessID := newPushRig(t)

	runner.onFailure(&cron.CronJob{ID: "job-1", Name: "Nightly report", AgentID: "mia", CreatedBy: "dana"},
		sessID, errors.New("provider unreachable"))

	entries, err := store.ListForUser("dana")
	require.NoError(t, err)
	require.Len(t, entries, 1, "instrument: the producer must have written the entry")

	frames := readPushFrames(t, ch, 1)
	var created generated.NotificationCreatedFrame
	require.NoError(t, json.Unmarshal(frames[0], &created))
	assert.Equal(t, "notification_created", created.Type)
	assert.Equal(t, "schedule_failed", created.Notification.Type)
	assert.Equal(t, entries[0].ID, created.Notification.Id, "the frame carries the stored entry's id")
	assert.GreaterOrEqual(t, created.Notification.Revision, int64(1),
		"§8.4.3: every frame carries the store's new revision (N2 = A: no volatile mode, got %d)",
		created.Notification.Revision)

	var raw map[string]any
	require.NoError(t, json.Unmarshal(frames[0], &raw))
	assert.NotContains(t, raw, "persisted", "N2 = A: the volatile field stays gone")
	assert.NotContains(t, raw, "live_seq", "N2 = A: the volatile field stays gone")
}

func TestNotificationPush_CoalescedUpdateEmitsChangedFrame(t *testing.T) {
	runner, store, ch, sessID := newPushRig(t)
	job := &cron.CronJob{ID: "job-2", Name: "Nightly backup", AgentID: "mia", CreatedBy: "dana"}

	runner.onFailure(job, sessID, errors.New("first failure"))
	runner.onFailure(job, sessID, errors.New("second failure"))

	entries, err := store.ListForUser("dana")
	require.NoError(t, err)
	require.Len(t, entries, 1, "instrument: the coalesce key keeps one live entry")

	frames := readPushFrames(t, ch, 2)
	var first generated.NotificationCreatedFrame
	require.NoError(t, json.Unmarshal(frames[0], &first))
	require.Equal(t, "notification_created", first.Type)

	var second generated.NotificationChangedFrame
	require.NoError(t, json.Unmarshal(frames[1], &second))
	assert.Equal(t, "notification_changed", second.Type,
		"§8.3: a coalesced refresh of the unresolved entry is a changed frame, got raw %s", frames[1])
	assert.Equal(t, "updated", second.Change, "§8.3: the change kind is updated")
	assert.Equal(t, first.Notification.Id, second.Notification.Id,
		"§8.3: the refresh updates the entry in place — same id")
	assert.NotContains(t, string(frames[1]), "popup",
		"§7.2 (DS-FRAME row 2): notification_changed has no popup field")
}
