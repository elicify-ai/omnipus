// stop_outcome_system_line_test.go — the S-117/D68 RED row for landing 2
// (spec a194b2d98 §6 stop_notice removal, §11.2 new Stop-outcome carrier row,
// FR-030, CA rulings 12:33Z/14:13Z carried over).
//
// RED contract: every stop outcome that today raises a stop_notice centre
// entry must instead emit exactly ONE SystemLineFrame — warning, not
// in progress, min_level normal, no action (§11.2) — targeted at the chat
// where Stop was pressed, with NO centre entry and NO pop-up: the own-action
// rule D31 made visible. A second failed Stop appends a SECOND line (the
// 12:33Z analogue — no replaces_line_id, both persist and replay).
//
// This is a NEW file on purpose: the landing-1 tests that pin today's centre
// entries (stop_notice_consumer_test.go, stop_notice_empty_session_test.go)
// are deliberately untouched — they change together with the developer's D68
// removal and are listed in the handoff, not rewritten here (brief ruling).
// The carried-over behaviours (no recipient → nothing; latch expiry with no
// session → nothing; approved outcome that stopped nothing → nothing; a real
// turn error keeps its terminal frame) are re-asserted here as controls so
// the new contract cannot pass on a broken instrument.
package gateway

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// stopLineSentences — the five frozen §13.2 Stop-line sentences (spec
// a97d2d388, 2026-12-02 CA check): one text per outcome class, byte-exact.
const (
	stopLinePartial  = "I couldn't stop all of this reply's work: some of it could not be reached and may still be running. Press Stop again."
	stopLineSettled  = "I couldn't finish stopping this reply because its state could not be saved. Press Stop again; if this repeats, check the server's storage."
	stopLineLatch    = "I found nothing running to stop before the Stop request ran out of time. If this reply is still working, press Stop again."
	stopLineFailed   = "I couldn't complete the Stop request. Press Stop again; if it repeats, please report it to the Omnipus.ai team."
	stopLineApproved = "Stop couldn't withdraw tool requests you had already approved: 1 of them may already have run. Check their results in this chat."
)

// assertStopSystemLine decodes one drained frame and asserts the §11.2 line
// shape. Returns the frame's type.
func assertStopSystemLine(t *testing.T, raw any, owner, label string) string {
	t.Helper()
	rawBytes, ok := raw.([]byte)
	require.True(t, ok, "%s: the frame arrives as raw JSON bytes", label)
	var frame struct {
		Type      string         `json:"type"`
		SessionId string         `json:"session_id"`
		Line      map[string]any `json:"line"`
	}
	require.NoError(t, json.Unmarshal(rawBytes, &frame), "%s: the frame decodes", label)
	require.Equal(t, "system_line", frame.Type,
		"%s: §11.2 D68 — the Stop outcome is a system line in the chat, never a centre carrier", label)
	require.Equal(t, owner, frame.SessionId, "%s: the line targets the chat where Stop was pressed", label)
	require.NotNil(t, frame.Line, "%s: the frame carries the SystemLine content", label)
	assert.Equal(t, "warning", frame.Line["line_type"], "%s: §11.2 — the Stop outcome line is a warning", label)
	assert.Equal(t, "normal", frame.Line["min_level"], "%s: §11.2 — min_level normal", label)
	// CA spec check 2026-12-02 17:20Z §1: the wire SystemLine is trimmed —
	// none of these fields exists, so their absence is structural.
	assert.NotContains(t, frame.Line, "in_progress", "%s: the trimmed wire line has no in_progress", label)
	assert.NotContains(t, frame.Line, "action", "%s: §11.2 — the Stop outcome line has no action", label)
	assert.NotContains(t, frame.Line, "replaces_line_id", "%s: a first line carries no replaces_line_id", label)
	return frame.Type
}

func TestStopOutcomes_BecomeSystemLinesNotCentreEntries(t *testing.T) {
	cases := []struct {
		name      string
		want      int      // system_line frames
		wantTexts []string // the §13.2 frozen sentence each frame must carry, in emission order
		terminal  bool     // control case: a real turn error keeps its error frame
		trigger   func(*testing.T, *stopHelperApprovalFixture, string)
	}{
		{"approved", 1, []string{stopLineApproved}, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{AlreadyApproved: 1})
		}},
		{"partial_and_failure", 2, []string{stopLinePartial, stopLineFailed}, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.sendCancelPartialNotice(f.wc, owner, steer.CancelReport{
				Reached:     []string{owner},
				Unreachable: []steer.UnreachableSession{{ID: "unreachable-helper", Reason: "saved data is unreadable"}},
			})
			// Real generic-failure handler; only the temporary target journal
			// is made unreadable, then restored.
			journal := filepath.Join(f.al.GetSessionLifecycleStore().Dir(), owner+".jsonl")
			backup := journal + ".notice-test-backup"
			require.NoError(t, os.Rename(journal, backup))
			require.NoError(t, os.Mkdir(journal, 0o700))
			t.Cleanup(func() { require.NoError(t, os.Remove(journal)); require.NoError(t, os.Rename(backup, journal)) })
			f.h.handleCancel(f.wc, owner)
		}},
		{"settlement_failure", 1, []string{stopLineSettled}, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.buildCancelHooks(f.wc).OnStopSettled(owner, errors.New("injected storage failure"))
		}},
		{"latch_expired", 1, []string{stopLineLatch}, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.buildCancelHooks(f.wc).OnLatchExpired(agent.CancelScope{SessionID: owner}, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
		}},
		// Carried over from landing 1 (CA 14:13Z): a latch expiry with no
		// session has no chat to line — nothing pushed.
		{"latch_no_session", 0, nil, false, func(t *testing.T, f *stopHelperApprovalFixture, _ string) {
			f.h.buildCancelHooks(f.wc).OnLatchExpired(agent.CancelScope{Channel: "webchat", ChatID: "old-chat"}, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
		}},
		{"approved_zero", 0, nil, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{})
		}},
		{"no_recipient", 0, nil, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.wc.userID = ""
			f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{AlreadyApproved: 1})
		}},
		// Control: a real turn error keeps its terminal error frame — proves
		// the frame drain sees frames at all.
		{"real_turn_error_control", 1, nil, true, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			sendConnGenFrame(f.wc, "error", generated.ErrorFrame{Type: "error", SessionId: &owner, Message: "A real turn failed."})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newStopHelperApprovalFixture(t)
			f.h.notifStore = notifications.NewStore(t.TempDir())
			owner := f.newChat(t)
			// I-b ruling (brief 12 W9): the Stop line goes on the chat's
			// session hub ONLY — no unbound-tab copy. A real browser
			// connection that opened the chat is bound to that hub, so the
			// fixture's connection must be too, or it receives nothing
			// (ws_hub_binding.go #823).
			bindTestConnToSession(f.h, owner, owner, f.wc)
			forward := &eventForwardState{h: f.h, wc: f.wc}
			f.al.SetEventSyncTap(func(event agent.Event) {
				f.h.hubSyncTap(event)
				if event.Kind == agent.EventKindNotification {
					forward.onNotification(event)
				}
			})
			tc.trigger(t, f, owner)
			frames := drainStopNoticeInputs(t, f)

			if tc.terminal {
				require.Len(t, frames, 1, "control: the real turn error frame arrives")
				raw, ok := frames[0].([]byte)
				require.True(t, ok, "control: the error frame arrives as raw JSON bytes")
				var generic struct {
					Type string `json:"type"`
				}
				require.NoError(t, json.Unmarshal(raw, &generic))
				assert.Equal(t, "error", generic.Type, "control: a real turn failure keeps its terminal error frame")
				return
			}

			// S-117/D68: exactly the system lines, no centre carrier.
			var lineCount, centreCount int
			var texts []string
			for i, raw := range frames {
				rawBytes, ok := raw.([]byte)
				require.True(t, ok, "%s frame %d: raw JSON bytes", tc.name, i)
				var generic struct {
					Type string         `json:"type"`
					Line map[string]any `json:"line"`
				}
				require.NoError(t, json.Unmarshal(rawBytes, &generic))
				switch generic.Type {
				case "system_line":
					lineCount++
					assertStopSystemLine(t, raw, owner, tc.name)
					text, _ := generic.Line["text"].(string)
					texts = append(texts, text)
				case "notification_created":
					centreCount++
				}
			}
			require.Equal(t, tc.want, lineCount,
				"%s: §11.2 — the Stop outcome is exactly %d system line(s) in the chat", tc.name, tc.want)
			// §13.2 (spec a97d2d388): each Stop line carries its frozen
			// sentence verbatim, in emission order.
			require.Equal(t, tc.wantTexts, texts,
				"%s: §13.2 — the Stop line(s) must carry the frozen sentence(s) verbatim", tc.name)
			require.Zero(t, centreCount,
				"%s: S-117/D68 — no notification_created frame may exist for a Stop outcome", tc.name)

			// No durable centre entry either — the centre's own-action rule
			// (D31) becomes visible in the product.
			stored, err := f.h.notifStore.ListForUser("stop-helper-owner")
			require.NoError(t, err)
			assert.Empty(t, stored, "%s: S-117 — the centre stores nothing for a Stop outcome", tc.name)
			api := &restAPI{notifStore: f.h.notifStore}
			response := httptest.NewRecorder()
			api.handleListNotifications(response, &config.UserConfig{Username: "stop-helper-owner"})
			require.Equal(t, 200, response.Code)
			assert.NotContains(t, response.Body.String(), `"stop_notice"`,
				"%s: S-117/D68 — GET /notifications has no stop_notice row", tc.name)
		})
	}
}

// drainStopNoticeInputs collects every frame currently queued on the fixture's
// connection send channel. Moved here from stop_notice_consumer_test.go
// (brief 11 W8): the landing-1 consumer tests it served pinned the D68-removed
// stop_notice centre carrier and were deleted with D68's landing; the helper
// is carrier-agnostic and stays for the system-line tests. (That file's
// fixture note survives its deletion as history: tests/e2e/fixtures/
// stop-notice-frames.json holds the retired flat `notification` frame shape
// and remains Team B's SPA input to regenerate, not this pack's pairing.)
func drainStopNoticeInputs(t *testing.T, f *stopHelperApprovalFixture) []any {
	t.Helper()
	frames := make([]any, 0)
	for {
		select {
		case raw := <-f.wc.sendCh:
			frames = append(frames, raw)
		default:
			return frames
		}
	}
}

// TestStopLine_HubOnly_TabOnAnotherChatStaysSilent — the I-b ruling
// (brief 12 W9) as its own assertion, added per the landing-2 CHECK finding
// 2: the other stop-line tests bind only the one fixture connection, so a
// line sent to EVERY open connection passed them. Here a second connection
// is a genuinely open tab — registered on the handler, bound to a DIFFERENT
// chat's hub — and it must receive NO system_line, not even an unsequenced
// copy: the Stop line lives on the Stop chat's session hub only (D68's
// "the line exists only in the chat where Stop was pressed").
func TestStopLine_HubOnly_TabOnAnotherChatStaysSilent(t *testing.T) {
	f := newStopHelperApprovalFixture(t)
	f.h.notifStore = notifications.NewStore(t.TempDir())
	owner := f.newChat(t)
	// The tab that pressed Stop: bound to the chat's session hub (the real
	// browser connection that opened the chat).
	bindTestConnToSession(f.h, owner, owner, f.wc)

	// The second tab: an open connection on ANOTHER chat — never bound to
	// the Stop chat's hub.
	other, otherFrames := makeForwarderTestConn(256)
	other.userID = f.wc.userID
	bindTestConnToSession(f.h, "hubonly-other-chat", "hubonly-other-session", other)

	forward := &eventForwardState{h: f.h, wc: f.wc}
	f.al.SetEventSyncTap(func(event agent.Event) {
		f.h.hubSyncTap(event)
		if event.Kind == agent.EventKindNotification {
			forward.onNotification(event)
		}
	})

	// Two Stop outcomes, two carriers of the rule: the latch expiry (the
	// pure in-process failure) and the approved-outcome line.
	f.h.buildCancelHooks(f.wc).OnLatchExpired(agent.CancelScope{SessionID: owner}, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
	f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{AlreadyApproved: 1})

	// The chat's own tab: exactly the two lines, with their frozen sentences.
	frames := drainStopNoticeInputs(t, f)
	require.Len(t, frames, 2, "the Stop chat's own tab receives exactly the two Stop lines")
	assertStopSystemLine(t, frames[0], owner, "hub-only latch line")
	assertStopSystemLine(t, frames[1], owner, "hub-only approved line")
	texts := make([]string, 0, 2)
	for i, raw := range frames {
		rawBytes, ok := raw.([]byte)
		require.True(t, ok, "frame %d arrives as raw JSON bytes", i)
		var frame struct {
			Line map[string]any `json:"line"`
		}
		require.NoError(t, json.Unmarshal(rawBytes, &frame))
		text, _ := frame.Line["text"].(string)
		texts = append(texts, text)
	}
	require.Equal(t, []string{stopLineLatch, stopLineApproved}, texts,
		"§13.2: the two lines carry their frozen sentences in emission order")

	// The other tab: no system_line, ever — the line goes through the Stop
	// chat's session hub, never to every open connection.
	require.Never(t, func() bool {
		for {
			select {
			case rawBytes := <-otherFrames:
				var head struct {
					Type string `json:"type"`
				}
				if json.Unmarshal(rawBytes, &head) == nil && head.Type == "system_line" {
					return true
				}
				continue
			default:
			}
			return false
		}
	}, 500*time.Millisecond, 50*time.Millisecond,
		"I-b: a tab that has not opened the Stop chat receives no system_line — sending the line to every open connection is the defect this assertion exists to catch (CHECK finding 2)")
}

// TestStopLine_SecondStopAppendsSecondLine pins the CA 12:33Z analogue for
// the new carrier: stop_notice carried no coalesce key, and the system line
// keeps that shape — a second failed Stop appends a SECOND warning line, no
// replaces_line_id, and both lines persist as replayable transcript entries.
func TestStopLine_SecondStopAppendsSecondLine(t *testing.T) {
	f := newStopHelperApprovalFixture(t)
	f.h.notifStore = notifications.NewStore(t.TempDir())
	owner := f.newChat(t)
	// I-b ruling (brief 12 W9): hub-only delivery — the fixture's connection
	// must be bound to the chat's session hub to receive the lines.
	bindTestConnToSession(f.h, owner, owner, f.wc)
	forward := &eventForwardState{h: f.h, wc: f.wc}
	f.al.SetEventSyncTap(func(event agent.Event) {
		f.h.hubSyncTap(event)
		if event.Kind == agent.EventKindNotification {
			forward.onNotification(event)
		}
	})
	hooks := f.h.buildCancelHooks(f.wc)
	latch := agent.CancelScope{SessionID: owner}

	hooks.OnLatchExpired(latch, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
	hooks.OnLatchExpired(latch, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})

	frames := drainStopNoticeInputs(t, f)
	require.Len(t, frames, 2, "12:33Z analogue: each failed Stop emits its own line")
	assertStopSystemLine(t, frames[0], owner, "second stop")
	assertStopSystemLine(t, frames[1], owner, "first stop")
	for _, raw := range frames {
		rawBytes, ok := raw.([]byte)
		require.True(t, ok, "each drained frame arrives as raw JSON bytes")
		var frame struct {
			Line map[string]any `json:"line"`
		}
		require.NoError(t, json.Unmarshal(rawBytes, &frame))
		assert.Equal(t, stopLineLatch, frame.Line["text"],
			"§13.2: each latch-expiry line carries the frozen latch sentence verbatim")
		assert.NotContains(t, frame.Line, "replaces_line_id",
			"12:33Z analogue: a second Stop appends its own line, never an in-place refresh")
	}

	// Both lines persisted as replayable entries (T-28 integration 1, driven
	// by the real producer).
	entries, err := f.al.GetSessionStore().ReadTranscript(owner)
	require.NoError(t, err)
	var stamped int
	for _, e := range entries {
		if e.Type == "system" && e.SystemSubtype == "system_line" {
			stamped++
		}
	}
	require.Equal(t, 2, stamped,
		"§7.5 item 1: both Stop lines persist as type-system entries stamped system_line — today nothing is persisted")
}
