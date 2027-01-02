// Stop-outcome reconciliation: notifications-spec.md §6 Removed and reserved,
// §7.5, §11.2, §13.2; FR-L2-1…3 and S-L2-01/S-L2-02.
// The socket fixture remains paired with the browser input fixture, while
// the frozen sentences and exact five-field assertions are independent oracles.
package gateway

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

func TestStopOutcomes_BecomeSystemLinesNotCentreEntries(t *testing.T) {
	inputs := stopNoticeConsumerInputs{OwnerSessionID: "stop-notice-owner", Cases: make(map[string]json.RawMessage)}
	cases := []struct {
		name     string
		texts    []string
		terminal bool
		trigger  func(*testing.T, *stopHelperApprovalFixture, string)
	}{
		{"approved", []string{l2StopApproved}, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{AlreadyApproved: 1})
		}},
		{"partial_and_failure", []string{l2StopPartial, l2StopFailed}, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.sendCancelPartialNotice(f.wc, owner, steer.CancelReport{
				Reached: []string{owner}, Unreachable: []steer.UnreachableSession{{ID: "unreachable-helper", Reason: "saved data is unreadable"}},
			})
			// Only the lifecycle read fails; no production component is mocked.
			journal := filepath.Join(f.al.GetSessionLifecycleStore().Dir(), owner+".jsonl")
			blockStopTestJournal(t, journal)
			f.h.handleCancel(f.wc, owner)
		}},
		{"settlement_failure", []string{l2StopSettled}, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.buildCancelHooks(f.wc).OnStopSettled(owner, errors.New("injected storage failure"))
		}},
		{"latch_expired", []string{l2StopLatch}, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.buildCancelHooks(f.wc).OnLatchExpired(agent.CancelScope{SessionID: owner}, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
		}},
		{"latch_no_session", nil, false, func(t *testing.T, f *stopHelperApprovalFixture, _ string) {
			f.h.buildCancelHooks(f.wc).OnLatchExpired(agent.CancelScope{Channel: "webchat", ChatID: "old-chat"}, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
		}},
		{"approved_zero", nil, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{})
		}},
		// FR-L2-3: the line belongs to the chat where Stop was pressed, so it
		// appears there even when no user is signed in.
		{"no_recipient", []string{l2StopApproved}, false, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			f.wc.userID = ""
			f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{AlreadyApproved: 1})
		}},
		{"real_turn_error_control", nil, true, func(t *testing.T, f *stopHelperApprovalFixture, owner string) {
			sendConnGenFrame(f.wc, "error", generated.ErrorFrame{Type: "error", SessionId: &owner, Message: "A real turn failed."})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newStopHelperApprovalFixture(t)
			owner := f.newChat(t)
			bindTestConnToSession(f.h, f.wc.userID, owner, f.wc)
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
				require.Len(t, frames, 1, "control: a real turn failure still sends its terminal frame")
				var frame genericWSTestFrame
				raw, ok := frames[0].([]byte)
				require.True(t, ok)
				require.NoError(t, json.Unmarshal(raw, &frame))
				assert.Equal(t, "error", frame.Type, "control: the observer sees real terminal errors")
				assert.Equal(t, "A real turn failed.", frame.Message)
			} else {
				require.Len(t, frames, len(tc.texts), "FR-L2-3: exactly the specified chat lines, with no centre, pop-up or terminal-error carrier")
				saved := make([]l2StopLineFrame, 0, len(frames))
				for i, raw := range frames {
					saved = append(saved, assertL2StopSystemLine(t, raw, owner, tc.texts[i]))
				}
				assertL2StopTranscript(t, f, owner, saved)
			}
			stored, err := f.h.notifStore.ListForUser("stop-helper-owner")
			require.NoError(t, err)
			assert.Empty(t, stored, "§6/D68/FR-L2-3: no durable centre entry for any Stop outcome")

			// Input pairing is not the sentence oracle: text and wire fields
			// were asserted above, in both normal and regeneration modes.
			paired := make([]any, 0, len(frames))
			ids := make(map[string]string)
			for i, raw := range frames {
				bytes, ok := raw.([]byte)
				require.True(t, ok)
				var frame map[string]any
				require.NoError(t, json.Unmarshal(bytes, &frame))
				canonicalizeStopNoticeInput(frame, owner, tc.name, ids, i+1)
				paired = append(paired, frame)
			}
			inputs.Cases[tc.name], err = json.Marshal(paired)
			require.NoError(t, err)
		})
	}
	if t.Failed() {
		return
	}
	encoded, err := json.MarshalIndent(inputs, "", "  ")
	require.NoError(t, err)
	fixturePath := filepath.Join("..", "..", "tests", "e2e", "fixtures", "stop-notice-frames.json")
	if os.Getenv("UPDATE_STOP_NOTICE_INPUTS") == "1" {
		require.NoError(t, os.WriteFile(fixturePath, append(encoded, '\n'), 0o600))
	}
	fixture, err := os.ReadFile(fixturePath)
	require.NoError(t, err)
	assert.JSONEq(t, string(encoded), string(fixture), "browser inputs must remain paired with the real Stop producers")
}

func TestStopLine_ReadThenSecondStopAppendsNewLineNotUnreadEntry(t *testing.T) {
	f := newStopHelperApprovalFixture(t)
	owner := f.newChat(t)
	bindTestConnToSession(f.h, f.wc.userID, owner, f.wc)
	forward := &eventForwardState{h: f.h, wc: f.wc}
	f.al.SetEventSyncTap(func(event agent.Event) {
		f.h.hubSyncTap(event)
		if event.Kind == agent.EventKindNotification {
			forward.onNotification(event)
		}
	})
	control, err := f.h.notifStore.Create(notifications.Notification{
		Recipient: "stop-helper-owner", Type: "approval_requested", Title: "Approval control", Severity: "needs_you",
	})
	require.NoError(t, err)
	hooks := f.h.buildCancelHooks(f.wc)
	latch := agent.CancelScope{SessionID: owner}
	hooks.OnLatchExpired(latch, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
	require.NoError(t, f.h.notifStore.MarkRead("stop-helper-owner", control.ID))
	hooks.OnLatchExpired(latch, agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})

	frames := drainStopNoticeInputs(t, f)
	require.Len(t, frames, 2, "FR-L2-3/§7.5: each failed Stop appends its own warning line")
	first := assertL2StopSystemLine(t, frames[0], owner, l2StopLatch)
	second := assertL2StopSystemLine(t, frames[1], owner, l2StopLatch)
	assert.NotEqual(t, first.Line["line_id"], second.Line["line_id"], "§7.5: two outcomes have distinct stable line ids")
	assert.Greater(t, second.Seq, first.Seq, "§7.5: both live lines keep their hub order")
	assertL2StopTranscript(t, f, owner, []l2StopLineFrame{first, second})
	stored, err := f.h.notifStore.ListForUser("stop-helper-owner")
	require.NoError(t, err)
	require.Len(t, stored, 1, "FR-L2-3: neither Stop creates a centre entry")
	assert.Equal(t, control.ID, stored[0].ID, "only the unrelated control entry remains")
	assert.True(t, stored[0].Read, "Stop does not change the read state of existing centre entries")
}

func TestStopLine_TranscriptSaveFailureStillSendsLive(t *testing.T) {
	f := newStopHelperApprovalFixture(t)
	owner := f.newChat(t)
	bindTestConnToSession(f.h, f.wc.userID, owner, f.wc)
	f.al.SetEventSyncTap(func(event agent.Event) { f.h.hubSyncTap(event) })
	path := filepath.Join(f.al.GetSessionStore().BaseDir(), owner, "transcript.jsonl")
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, os.Chmod(path, 0o400))
	t.Cleanup(func() { require.NoError(t, os.Chmod(path, 0o600)) })
	// Prove the fault before trusting an unchanged transcript as evidence.
	probe, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if probe != nil {
		require.NoError(t, probe.Close())
	}
	require.ErrorIs(t, err, os.ErrPermission, "fixture: transcript append really is denied")

	sink := &syncBuffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(sink, &slog.HandlerOptions{Level: slog.LevelError})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{AlreadyApproved: 1})
	frames := drainStopNoticeInputs(t, f)
	require.Len(t, frames, 1, "FR-L2-2/S-L2-02: failed persistence must not withhold the live line")
	frame := assertL2StopSystemLine(t, frames[0], owner, l2StopApproved)
	var records []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(sink.String()), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		records = append(records, record)
	}
	require.Len(t, records, 1, "FR-L2-2: exactly one ERROR, without retry")
	assert.Equal(t, "ERROR", records[0]["level"], "FR-L2-2: failure stays visible at ERROR")
	assert.Equal(t, owner, records[0]["session_id"], "FR-L2-2: the ERROR names the session")
	assert.Equal(t, frame.Line["line_id"], records[0]["line_id"], "FR-L2-2: the ERROR identifies the unsaved live line")
	assert.Contains(t, sink.String(), "approved", "FR-L2-2: the ERROR names the Stop outcome class")
	require.NoError(t, os.Chmod(path, 0o600))
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, before, after, "FR-L2-2: the failed line is absent from reloadable history")
	assertL2StopTranscript(t, f, owner, nil)
	stored, err := f.h.notifStore.ListForUser("stop-helper-owner")
	require.NoError(t, err)
	assert.Empty(t, stored, "FR-L2-2/FR-L2-3: no fallback centre entry")
}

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

// not-wire-format: browser test-input container, not a product payload.
type stopNoticeConsumerInputs struct {
	OwnerSessionID string                     `json:"owner_session_id"`
	Cases          map[string]json.RawMessage `json:"cases"`
}

// Only volatile identity, creation time and per-connection sequence are
// normalized. The line's complete key set, type, text and level remain intact.
func canonicalizeStopNoticeInput(value any, owner, name string, ids map[string]string, seq int) {
	switch item := value.(type) {
	case []any:
		for _, child := range item {
			canonicalizeStopNoticeInput(child, owner, name, ids, seq)
		}
	case map[string]any:
		for key, child := range item {
			switch key {
			case "session_id":
				if child == owner {
					item[key] = "stop-notice-owner"
				}
			case "line_id":
				if id, ok := child.(string); ok {
					if _, exists := ids[id]; !exists {
						ids[id] = name + "-" + string(rune('a'+len(ids)))
					}
					item[key] = ids[id]
				}
			case "created_at":
				item[key] = "2026-10-22T08:00:00Z"
			case "seq":
				item[key] = float64(seq)
			default:
				canonicalizeStopNoticeInput(child, owner, name, ids, seq)
			}
		}
	}
}
