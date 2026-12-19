// notification_registered_secret_mask_test.go — brief-15 test T1 (gate
// round-1 finding on registered-secret masking, notifications spec §15.1):
// a REGISTERED credential value — and its whitespace-split form — must reach
// neither the persisted centre entry nor the delivered frame, in title or in
// body, even when the value has no known key prefix, is shorter than 24
// characters and sits outside any authentication carrier.
//
// Oracle (notifications spec, frozen at 8c23aef87):
//   - §15.1 M1: "every registered credential value … → `[redacted]`".
//   - §15.1 M2: "a registered value split by whitespace or a line break (the
//     value is matched with any whitespace run between its characters)".
//   - §15.1 D82 (the stated limit): a short fragment with no known prefix and
//     fewer than 24 characters "cannot be told apart from ordinary text and is
//     not masked" — SO the test value below (15 characters, prefix-free, mixed
//     letters and digits, outside every M3–M6 shape) is masked by M1/M2 and by
//     nothing else. That is what makes the test die if registration stops
//     feeding the notification masker: every other rule is blind to it.
//   - §8.2: the entry is masked at the one producer path (the store's Notify),
//     and the frames push that same stored entry to the recipient's
//     connections — both carriers are asserted, exactly as the finding asks.
//
// The value is registered through the REAL boot step (ADR-004 step 6,
// config.Config.RegisterSensitiveValues), never by installing the mask set
// directly, so the test exercises the published registration→masker chain.
package gateway

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/notifications"
)

func TestRegisteredCredentialMasked_OnCentreEntryAndDeliveredFrame_T1(t *testing.T) {
	// §15.1 D82: 15 characters, no known prefix (M5-blind), no sk-/JWT shape
	// (M4-blind), never inside an auth carrier (M3-blind), and far below the
	// 24-character opaque-run floor (M6-blind). Only M1/M2 — the REGISTERED
	// value rules — can mask it.
	const secret = "AbC123xyz987Qwe"
	const split = "AbC 123 xyz 987 Qwe"

	cfg := producersConfig()
	// The REAL registration (ADR-004 boot step 6). Everything downstream —
	// the log replacer AND the notification masker's M1/M2 set — must learn
	// the value from this one call, or this test fails.
	cfg.RegisterSensitiveValues([]string{secret})
	t.Cleanup(func() {
		logger.SetSensitiveMaskValues(nil)
		logger.SetSensitiveValueReplacer(nil)
	})

	store := notifications.NewStore(t.TempDir())
	producersEnable(t, store, "dana", "task_failed")
	producersEnable(t, store, "bob", "task_failed")

	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustAgentLoop(t, cfg, msgBus, &restMockProvider{})
	h := newWSHandler(msgBus, al, "")
	wc, frames := makeForwarderTestConn(256)
	wc.userID = "dana"
	al.SetEventSyncTap(func(event agent.Event) { forwardStopTestEvent(h, wc, event) })

	// The REAL task producer, driven exactly as a failed run drives it
	// (§8.1): the task title and the failure cause are external text a
	// credential could have been pasted into. The emitter is the real loop,
	// so the frames flow the production path (deliverNotifications →
	// EmitNotification → the WS forwarder → this connection).
	hook := taskNotifier(store, al, func() *config.Config { return cfg })
	hook(agent.TaskNotificationEvent{
		Kind:        generated.NotificationKindTaskFailed,
		TaskID:      "task-secret-1",
		TaskTitle:   "Nightly report for " + secret + " (" + split + ")",
		WorkspaceID: "ws-secret-mask",
		Cause:       "the run failed: token " + secret + " looked wrong, also " + split + " appeared",
		AgentID:     "mia",
	})

	// §15.1 M1/M2: every match becomes "[redacted]" and nothing else in the
	// sentence changes — derived from the published rules, not the code.
	// The producer's own title form (fmt %q around the task title) is
	// retained around the masked values.
	wantTitle := `Task "Nightly report for [redacted] ([redacted])" failed`
	wantBody := "the run failed: token [redacted] looked wrong, also [redacted] appeared"

	// Carrier 1 — the persisted entry, as a tab's list read sees it.
	var dana notifications.Notification
	require.Eventually(t, func() bool {
		for _, e := range producersEntryFor(t, store, "dana") {
			if e.Type == notifications.TypeTaskFailed && e.Target.TaskID == "task-secret-1" {
				dana = e
				return true
			}
		}
		return false
	}, 5*time.Second, 10*time.Millisecond, "§8.2: the task_failed entry is stored for the recipient")
	require.Equal(t, wantTitle, dana.Title,
		"§15.1 M1/M2: the persisted title masks the registered value and its whitespace-split form — T1 fails if registration is disconnected from the notification masker")
	require.Equal(t, wantBody, dana.Body,
		"§15.1 M1/M2: the persisted body masks both forms of the registered value")
	bob := producersEntryFor(t, store, "bob")
	require.Len(t, bob, 1, "§8.1 R2: every configured account holds the entry")
	require.Equal(t, wantTitle, bob[0].Title,
		"§15.1: masking is not recipient-dependent")

	// Carrier 2 — the delivered frame on the recipient's own connection
	// (§8.2 step 7): the created frame carries the SAME masked text.
	var created *generated.NotificationCreatedFrame
	var raws [][]byte
	for created == nil {
		select {
		case raw := <-frames:
			raws = append(raws, raw)
			var f generated.NotificationCreatedFrame
			if json.Unmarshal(raw, &f) == nil && f.Notification.Type == notifications.TypeTaskFailed {
				created = &f
			}
		case <-time.After(5 * time.Second):
			require.FailNow(t, "no notification_created frame reached the recipient's connection",
				"§8.2 step 7: the stored entry must be pushed to the recipient's connections")
		}
	}
	require.Equal(t, dana.ID, created.Notification.Id,
		"the frame carries the stored entry, not a rebuilt one")
	require.Equal(t, wantTitle, created.Notification.Title,
		"§15.1 M1/M2: the delivered frame's title is masked in both forms")
	require.NotNil(t, created.Notification.Body)
	require.Equal(t, wantBody, *created.Notification.Body,
		"§15.1 M1/M2: the delivered frame's body is masked in both forms")
	// Drain whatever else the connection buffered and sweep every frame:
	// neither form of the value appears anywhere on the wire.
	for {
		select {
		case raw := <-frames:
			raws = append(raws, raw)
			continue
		default:
		}
		break
	}
	for _, raw := range raws {
		assert.NotContains(t, string(raw), secret,
			"§15.1: the registered value never appears on the recipient's wire")
		assert.NotContains(t, string(raw), split,
			"§15.1 M2: the whitespace-split form never appears on the recipient's wire")
	}
}
