// l2s1_stop_outcome_line_test.go — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-1604-landing2-spec.md §3.1, S-L2-01;
// main spec §6 "Removed" (D68), §11.2 Stop-outcome carrier row, §13.2
// Stop-line sentences (frozen); FR-L2-3; FR-030).
//
// Every stop outcome that today raises a stop_notice centre entry must
// instead emit exactly ONE SystemLineFrame — warning, not in progress,
// min_level normal, no action — targeted at the chat where Stop was pressed,
// with NO centre entry and NO pop-up (the own-action rule made visible). A
// second failed Stop appends a SECOND line (no replaces_line_id; both persist
// and replay). The five line texts are the §13.2 frozen sentences, byte-exact,
// one per outcome class (partial, settled, latch, failed, approved).
//
// Controls carried from landing 1: a latch expiry with no session pushes
// nothing; an approved outcome that stopped nothing pushes nothing; an empty
// owner pushes nothing; a real turn error keeps its terminal error frame
// (proves the frame drain sees frames at all).
//
// RED on this base: the outcomes still publish stop_notice centre entries
// (pkg/gateway/websocket_cancel.go publishStopNotice, G1), so no drained
// frame is a system_line and the centre gains the entry the spec removes.
package gateway

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// The five frozen §13.2 Stop-line sentences (main spec §13.2, frozen;
// landing-2 spec §3.1 carries them unchanged). One text per outcome class.
const (
	l2s1StopLinePartial  = "I couldn't stop all of this reply's work: some of it could not be reached and may still be running. Press Stop again."
	l2s1StopLineSettled  = "I couldn't finish stopping this reply because its state could not be saved. Press Stop again; if this repeats, check the server's storage."
	l2s1StopLineLatch    = "I found nothing running to stop before the Stop request ran out of time. If this reply is still working, press Stop again."
	l2s1StopLineFailed   = "I couldn't complete the Stop request. Press Stop again; if it repeats, please report it to the Omnipus.ai team."
	l2s1StopLineApproved = "Stop couldn't withdraw tool requests you had already approved: 1 of them may already have run. Check their results in this chat."
)

// l2s1AssertStopSystemLine decodes one drained frame and asserts the §11.2
// line shape. It fails naming D68 when the frame is still a centre carrier.
func l2s1AssertStopSystemLine(t *testing.T, raw any, owner, label string) {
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
		"%s: §11.2/D68 — the Stop outcome is a system line in the chat where Stop was pressed, never a centre carrier (today a stop_notice centre entry is published instead)", label)
	require.Equal(t, owner, frame.SessionId, "%s: FR-L2-3 — the line reaches only the chat session where Stop was pressed", label)
	require.NotNil(t, frame.Line, "%s: the frame carries the SystemLine content", label)
	assert.Equal(t, "warning", frame.Line["line_type"], "%s: §11.2 — the Stop outcome line is a warning", label)
	assert.Equal(t, "normal", frame.Line["min_level"], "%s: §11.2 — min_level normal", label)
	// The landing-2 spec-check trimming of the wire SystemLine (main spec
	// §7.5 dated line; FR-L2-1): none of these fields is on the wire.
	assert.NotContains(t, frame.Line, "in_progress", "%s: the trimmed wire line has no in_progress", label)
	assert.NotContains(t, frame.Line, "action", "%s: §11.2 — the Stop outcome line has no action", label)
	assert.NotContains(t, frame.Line, "replaces_line_id", "%s: a first line carries no replaces_line_id", label)
}

// l2s1StopOutcomes is one row per outcome class plus the controls.
var l2s1StopOutcomes = []struct {
	name      string
	wantLines int    // system_line frames
	wantText  string // the frozen §13.2 sentence the frame must carry
	centre    int    // stop_notice centre entries the outcome must NOT create
	terminal  bool   // control case: a real turn error keeps its error frame
	trigger   func(*testing.T, *stopHelperApprovalFixture, string)
}{
	{"approved", 1, l2s1StopLineApproved, 0, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
		f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{AlreadyApproved: 1})
	}},
	{"partial", 1, l2s1StopLinePartial, 0, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
		f.h.sendCancelPartialNotice(f.wc, owner, steer.CancelReport{
			Reached:     []string{owner},
			Unreachable: []steer.UnreachableSession{{ID: "unreachable-helper", Reason: "saved data is unreadable"}},
		})
	}},
	{"settlement_failure", 1, l2s1StopLineSettled, 0, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
		f.h.buildCancelHooks(f.wc).OnStopSettled(owner, errors.New("injected storage failure"))
	}},
	{"latch_expired", 1, l2s1StopLineLatch, 0, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
		f.h.buildCancelHooks(f.wc).OnLatchExpired(agent.CancelScope{SessionID: owner}, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
	}},
	// §13.2 failed: the Stop request itself could not be completed
	// (RequestCancel error). The request journal is made unreadable for the
	// call and restored afterwards — the real handler runs.
	{"request_failure", 1, l2s1StopLineFailed, 0, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
		journal := filepath.Join(f.al.GetSessionLifecycleStore().Dir(), owner+".jsonl")
		backup := journal + ".l2s1-backup"
		require.NoError(t, os.Rename(journal, backup))
		require.NoError(t, os.Mkdir(journal, 0o700))
		t.Cleanup(func() {
			require.NoError(t, os.Remove(journal))
			require.NoError(t, os.Rename(backup, journal))
		})
		f.h.handleCancel(f.wc, owner)
	}},
	// Controls (carried from landing 1): these outcomes push nothing.
	{"control_latch_no_session", 0, "", 0, false, func(t *testing.T, f *stopHelperApprovalFixture, _ string) {
		f.h.buildCancelHooks(f.wc).OnLatchExpired(agent.CancelScope{Channel: "webchat", ChatID: "old-chat"}, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
	}},
	{"control_approved_zero", 0, "", 0, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
		f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{})
	}},
	{"control_no_recipient", 0, "", 0, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
		f.wc.userID = ""
		f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{AlreadyApproved: 1})
	}},
	// Control: a real turn error keeps its terminal error frame — proves the
	// frame drain sees frames at all.
	{"control_real_turn_error", 0, "", 0, true, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
		sendConnGenFrame(f.wc, "error", generated.ErrorFrame{Type: "error", SessionId: &owner, Message: "A real turn failed."})
	}},
}

func TestL2S1StopOutcomes_BecomeSystemLinesNotCentreEntries(t *testing.T) {
	for _, tc := range l2s1StopOutcomes {
		t.Run(tc.name, func(t *testing.T) {
			f := newStopHelperApprovalFixture(t)
			f.h.notifStore = notifications.NewStore(t.TempDir())
			owner := f.newChat(t)
			// A real browser connection that opened the chat is bound to that
			// session's hub; the fixture's connection must be bound too, or it
			// receives nothing (session hub binding).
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

			// The terminal-error control asserts its error frame; every other
			// row asserts the §11.2 system line.
			systemLines := 0
			for _, raw := range frames {
				rawBytes, ok := raw.([]byte)
				require.True(t, ok, "frames arrive as raw JSON bytes")
				var probe struct {
					Type string `json:"type"`
				}
				require.NoError(t, json.Unmarshal(rawBytes, &probe))
				if tc.terminal {
					assert.Equal(t, "error", probe.Type,
						"control: a real turn failure keeps its terminal error frame")
					continue
				}
				if probe.Type == "system_line" {
					systemLines++
					l2s1AssertStopSystemLine(t, raw, owner, tc.name)
					var lineFrame struct {
						Line struct {
							Text string `json:"text"`
						} `json:"line"`
					}
					require.NoError(t, json.Unmarshal(rawBytes, &lineFrame))
					assert.Equal(t, tc.wantText, lineFrame.Line.Text,
						"§13.2 frozen sentence for outcome %q must be carried byte-exact", tc.name)
				} else {
					assert.NotEqual(t, "notification_created", probe.Type,
						"D68/S-L2-01: the Stop outcome must create no centre entry and no pop-up — got a %s frame (today the stop_notice centre carrier)", probe.Type)
				}
			}
			if tc.terminal {
				assert.Len(t, frames, 1, "control: exactly the error frame arrives")
				return
			}
			assert.Equal(t, tc.wantLines, systemLines,
				"§11.2/D68: outcome %q must become exactly %d system line(s) in the chat — today none arrives and a stop_notice centre entry is published instead", tc.name, tc.wantLines)

			// FR-L2-3: no centre entry. Today the store holds the stop_notice
			// entry this spec removes.
			stored, err := f.h.notifStore.ListForUser(f.wc.userID)
			if err == nil {
				for _, n := range stored {
					assert.NotEqual(t, "stop_notice", n.Type,
						"D68: the Stop outcome must create no centre entry — got a stop_notice entry titled %q", n.Title)
				}
			}
		})
	}
}

func TestL2S1StopLine_SecondStopAppendsSecondLine(t *testing.T) {
	// §11.2 Stop carrier row with the no-replaces rule: a second failed Stop
	// appends a second line; both persist and replay. Today neither arrives.
	f := newStopHelperApprovalFixture(t)
	f.h.notifStore = notifications.NewStore(t.TempDir())
	owner := f.newChat(t)
	bindTestConnToSession(f.h, owner, owner, f.wc)

	f.h.sendCancelPartialNotice(f.wc, owner, steer.CancelReport{
		Reached:     []string{owner},
		Unreachable: []steer.UnreachableSession{{ID: "helper-a", Reason: "saved data is unreadable"}},
	})
	f.h.sendCancelPartialNotice(f.wc, owner, steer.CancelReport{
		Reached:     []string{owner},
		Unreachable: []steer.UnreachableSession{{ID: "helper-b", Reason: "saved data is unreadable"}},
	})

	frames := drainStopNoticeInputs(t, f)
	lines := 0
	for _, raw := range frames {
		rawBytes, ok := raw.([]byte)
		require.True(t, ok)
		var probe struct {
			Type string `json:"type"`
		}
		require.NoError(t, json.Unmarshal(rawBytes, &probe))
		if probe.Type == "system_line" {
			lines++
		}
	}
	assert.Equal(t, 2, lines,
		"§11.2: two Stop outcomes append two lines (no replaces_line_id) — today zero arrive; the outcomes became stop_notice centre entries instead")
}

func TestL2S1StopLine_HubOnly_TabOnAnotherChatStaysSilent(t *testing.T) {
	// FR-L2-3: the Stop line reaches only the chat session where Stop was
	// pressed. A connection bound to another chat receives nothing; the
	// centre gains nothing. Control: true today for the centre carrier too —
	// it must stay true for the system line.
	f := newStopHelperApprovalFixture(t)
	f.h.notifStore = notifications.NewStore(t.TempDir())
	owner := f.newChat(t)
	otherChat := f.newChat(t)
	bindTestConnToSession(f.h, otherChat, otherChat, f.wc)

	f.h.sendCancelPartialNotice(f.wc, owner, steer.CancelReport{
		Reached:     []string{owner},
		Unreachable: []steer.UnreachableSession{{ID: "helper-a", Reason: "saved data is unreadable"}},
	})

	for _, raw := range drainStopNoticeInputs(t, f) {
		rawBytes, ok := raw.([]byte)
		require.True(t, ok)
		var probe struct {
			Type      string `json:"type"`
			SessionId string `json:"session_id"`
		}
		require.NoError(t, json.Unmarshal(rawBytes, &probe))
		assert.NotEqual(t, otherChat, probe.SessionId,
			"FR-L2-3: a tab on another chat never receives the Stop line")
	}
	stored, err := f.h.notifStore.ListForUser(f.wc.userID)
	if assert.NoError(t, err) {
		for _, n := range stored {
			assert.NotEqual(t, "stop_notice", n.Type, "D68: no centre entry for the Stop outcome")
		}
	}
}
