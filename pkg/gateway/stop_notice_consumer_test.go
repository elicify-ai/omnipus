// stop_notice_consumer_test.go — reconciled for D68 (spec §31.1; landing-1
// scope §1.6): stop outcomes no longer produce notification-centre entries.
// The previous test here pinned the retired `stop_notice` centre kind and
// paired its producer inputs with
// tests/e2e/fixtures/stop-notice-frames.json — that fixture's inputs are
// obsolete under D68 (reported to Team B; the SPA fixture pairing is NOT
// re-established here). What still exists and is pinned now: every
// stop-outcome path — approved outcome, partial/failure notice, settlement
// failure, latch expiry — sends NO notification-centre frame (neither the
// retired flat `notification` kind nor the WP-0 notification_* family),
// persists no centre entry, and never replaces the outcome with a terminal
// chat `error` frame. The honest "did not take effect" wording surface moves
// to landing 2's chat system line (§7.5, out of this slice). The
// real_turn_error_control case keeps its error frame: a real turn failure is
// terminal and unrelated to stop outcomes; it proves the drain can see frames.

package gateway

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// bannedCentreFrameTypes: every wire frame that carries notification-centre
// state — the retired flat kind plus the WP-0 family (§7.2).
var bannedCentreFrameTypes = map[string]bool{
	"notification":         true,
	"notification_created": true,
	"notification_changed": true,
	"notification_deleted": true,
	"notification_cleared": true,
}

// TestStopOutcomes_NeverReachCentre drives the real stop-outcome producers and
// asserts the D68 contract: no centre frame, no stored entry, no terminal
// error standing in for the outcome.
func TestStopOutcomes_NeverReachCentre(t *testing.T) {
	cases := []struct {
		name     string
		terminal bool // control case: a real turn error keeps its error frame
		trigger  func(*testing.T, *stopHelperApprovalFixture, string)
	}{
		{"approved", false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{AlreadyApproved: 1})
		}},
		{"partial_and_failure", false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.sendCancelPartialNotice(f.wc, owner, steer.CancelReport{
				Reached: []string{owner}, Unreachable: []steer.UnreachableSession{{ID: "unreachable-helper", Reason: "saved data is unreadable"}},
			})
			// Actual generic-failure handler, not a copied error fixture. Only
			// the temporary target journal is made unreadable, then restored.
			journal := filepath.Join(f.al.GetSessionLifecycleStore().Dir(), owner+".jsonl")
			backup := journal + ".notice-test-backup"
			require.NoError(t, os.Rename(journal, backup))
			require.NoError(t, os.Mkdir(journal, 0o700))
			t.Cleanup(func() { require.NoError(t, os.Remove(journal)); require.NoError(t, os.Rename(backup, journal)) })
			f.h.handleCancel(f.wc, owner)
		}},
		{"settlement_failure", false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.buildCancelHooks(f.wc).OnStopSettled(owner, errors.New("injected storage failure"))
		}},
		{"latch_expired", false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.buildCancelHooks(f.wc).OnLatchExpired(agent.CancelScope{SessionID: owner}, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
		}},
		{"latch_no_session", false, func(t *testing.T, f *stopHelperApprovalFixture, _ string) {
			f.h.buildCancelHooks(f.wc).OnLatchExpired(agent.CancelScope{Channel: "webchat", ChatID: "old-chat"}, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
		}},
		{"approved_zero", false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{})
		}},
		{"no_recipient", false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.wc.userID = ""
			f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{AlreadyApproved: 1})
		}},
		// Control: a real turn error must still produce its terminal error
		// frame — proves the frame drain of THIS fixture sees frames at all, so
		// the absence asserts above cannot pass on a broken instrument.
		{"real_turn_error_control", true, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			sendConnGenFrame(f.wc, "error", generated.ErrorFrame{Type: "error", SessionId: &owner, Message: "A real turn failed."})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newStopHelperApprovalFixture(t)
			f.h.notifStore = notifications.NewStore(t.TempDir())
			owner := f.newChat(t)
			forward := &eventForwardState{h: f.h, wc: f.wc}
			// Only the socket edge is synchronous in this fixture. Both the
			// event producer and recipient-filtering serializer are production.
			f.al.SetEventSyncTap(func(event agent.Event) {
				f.h.hubSyncTap(event)
				if event.Kind == agent.EventKindNotification {
					forward.onNotification(event)
				}
			})
			tc.trigger(t, f, owner)
			frames := drainStopNoticeInputs(t, f)
			if tc.terminal {
				require.Len(t, frames, 1, "control: the real turn error frame must arrive")
				frame, ok := frames[0].(map[string]any)
				require.True(t, ok)
				assert.Equal(t, "error", frame["type"])
			} else {
				for i, raw := range frames {
					frame, ok := raw.(map[string]any)
					require.True(t, ok, "frame %d is not an object: %v", i, raw)
					typ, _ := frame["type"].(string)
					assert.Falsef(t, bannedCentreFrameTypes[typ],
						"D68: stop outcome %q must not produce a notification-centre frame, got type %q: %v",
						tc.name, typ, raw)
				}
			}
			stored, err := f.h.notifStore.ListForUser("stop-helper-owner")
			require.NoError(t, err)
			assert.Empty(t, stored,
				"D68: stop outcome %q must not persist a notification-centre entry", tc.name)
			// The same read through the REST surface the centre uses.
			api := &restAPI{notifStore: f.h.notifStore}
			response := httptest.NewRecorder()
			api.handleListNotifications(response, &config.UserConfig{Username: "stop-helper-owner"})
			require.Equal(t, 200, response.Code)
			assert.Contains(t, response.Body.String(), `"items"`,
				"the list projects the WP-0 NotificationList shape")
			assert.NotContains(t, response.Body.String(), "stop_notice",
				"D68: the retired stop_notice kind must not appear in the REST list")
		})
	}
}

// drainStopNoticeInputs collects every frame currently queued on the fixture's
// connection send channel.
func drainStopNoticeInputs(t *testing.T, f *stopHelperApprovalFixture) []any {
	t.Helper()
	frames := make([]any, 0)
	for {
		select {
		case raw := <-f.wc.sendCh:
			var frame map[string]any
			require.NoError(t, json.Unmarshal(raw, &frame))
			frames = append(frames, frame)
		default:
			return frames
		}
	}
}
