// Notification WS-forwarder tests (#264, reconciled for WP-0): EventKindNotification
// → notification_created frame carrying the full generated Notification,
// delivered ONLY to the connection whose userID matches the payload Recipient
// (per-user filtering), with the admin-broadcast sentinel fanning out to every
// connection (unconditional broadcast — single-user product, no role/ownership
// gate). WP-0 made the mechanical move only (websocket_forward.go::onNotification):
// the flat `notification` frame became notification_created; the fields WP-1's
// router will fill (category, target.screen, revision) are deliberately NOT
// pinned here — those land with the router and are pinned by the landing-1
// RED pack instead. schedule_id has no field in NotificationTarget (§7.6,
// chief-architect ruling G1), so the payload's ScheduleID is expected to be
// absent from the frame.

package gateway

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
)

// notificationFrameDecoder decodes the notification_created shape the
// forwarder sends (WP-0 mechanical move). not-wire-format: test-local view.
type notificationFrameDecoder struct {
	Type         string `json:"type"`
	Notification struct {
		ID       string `json:"id"`
		Type     string `json:"type"`
		Title    string `json:"title"`
		Severity string `json:"severity"`
	} `json:"notification"`
}

func emitNotification(b *agent.EventBus, p agent.NotificationPayload) {
	b.Emit(agent.Event{Kind: agent.EventKindNotification, Payload: p})
}

func samplePayload(recipient string) agent.NotificationPayload {
	sid := "sched-1"
	return agent.NotificationPayload{
		Recipient:        recipient,
		ID:               "ntf-1",
		NotificationType: "schedule_failed",
		Title:            "Schedule failed",
		Severity:         "error",
		CreatedAtMs:      123,
		ScheduleID:       sid, // §7.6/G1: must NOT surface as a top-level frame field
	}
}

// TestNotification_DeliveredToMatchingUser asserts only the matching userID
// connection receives the frame, and the carried Notification keeps the
// producer's identity fields through the WP-0 mechanical move.
func TestNotification_DeliveredToMatchingUser(t *testing.T) {
	b := agent.NewEventBus()
	defer b.Close()
	h := makeMinimalHandler()

	wc, ch := makeForwarderTestConn(64)
	wc.userID = "alice"
	done := runForwarder(h, wc, "chat", b)

	emitNotification(b, samplePayload("alice"))
	b.Close()
	<-done

	select {
	case data := <-ch:
		var f notificationFrameDecoder
		require.NoError(t, json.Unmarshal(data, &f))
		assert.Equal(t, "notification_created", f.Type)
		assert.Equal(t, "ntf-1", f.Notification.ID)
		assert.Equal(t, "schedule_failed", f.Notification.Type)
		assert.Equal(t, "Schedule failed", f.Notification.Title)
		assert.Equal(t, "error", f.Notification.Severity)
		assert.NotContains(t, string(data), "sched-1",
			"§7.6/G1: schedule_id is not a Notification field and must not reach the frame")
	case <-time.After(2 * time.Second):
		t.Fatal("matching user did not receive notification frame")
	}
}

// TestNotification_NotDeliveredToOtherUser asserts a non-matching userID gets
// nothing.
func TestNotification_NotDeliveredToOtherUser(t *testing.T) {
	b := agent.NewEventBus()
	defer b.Close()
	h := makeMinimalHandler()

	wc, ch := makeForwarderTestConn(64)
	wc.userID = "bob"
	done := runForwarder(h, wc, "chat", b)

	emitNotification(b, samplePayload("alice")) // for alice, not bob
	b.Close()
	<-done

	select {
	case data := <-ch:
		t.Fatalf("non-matching user received a notification frame: %s", data)
	default:
	}
}

// TestNotification_AdminBroadcastReachesAllConnections asserts the
// admin-broadcast sentinel is delivered to any connected WS connection.
// Broadcast delivery is unconditional now (single-user product — the
// role/ownership gate that used to restrict it to admin-role connections has
// been removed).
func TestNotification_AdminBroadcastReachesAllConnections(t *testing.T) {
	b := agent.NewEventBus()
	defer b.Close()
	h := makeMinimalHandler()

	conn, ch := makeForwarderTestConn(64)
	conn.userID = "root"
	done := runForwarder(h, conn, "chat", b)

	emitNotification(b, samplePayload(agent.NotificationAdminBroadcast))
	b.Close()
	<-done

	select {
	case <-ch:
		// expected
	case <-time.After(2 * time.Second):
		t.Fatal("connection did not receive broadcast notification")
	}
}
