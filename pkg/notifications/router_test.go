// router_test.go — notifications spec T-01/T-02/T-03/T-39: the §8.2 router
// (Store.Notify). WP-1 landed it; these are its real tests. Oracles: §8.2
// steps 1–6, §8.1 recipient rules, §6 catalogue rows, §7.6 targets, §8.3
// lifecycle. Chief-architect ruling G1: schedule_id exists nowhere on the
// wire — asserted here via the wire projection.

package notifications

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

func everyone(accounts ...string) Audience {
	return Audience{Scope: AudienceEveryone, Accounts: accounts}
}

// captureNotificationsLog redirects the package logger's output to a temp file
// at the given level for the rest of the test and returns a reader for
// everything logged so far. It mirrors the established captureLogFile pattern
// in pkg/agent (boot_sweep_unified_meta_test.go): DisableConsole + SetLevel +
// EnableFileLogging, restoring the level and file logging on cleanup. The
// §8.2 rejections are LOUD — one ERROR per rejected event — and the log is
// the only surface that distinguishes a kind rejection from a silent
// notify-off gate.
func captureNotificationsLog(t *testing.T, level logger.LogLevel) func() string {
	t.Helper()
	logFile := filepath.Join(t.TempDir(), "notifications-router.log")
	prevLevel := logger.GetLevel()
	t.Cleanup(logger.DisableConsole())
	logger.SetLevel(level)
	if err := logger.EnableFileLogging(logFile); err != nil {
		t.Fatalf("EnableFileLogging: %v", err)
	}
	t.Cleanup(func() {
		logger.DisableFileLogging()
		logger.SetLevel(prevLevel)
	})
	return func() string {
		data, err := os.ReadFile(logFile)
		if err != nil {
			t.Fatalf("read captured log file: %v", err)
		}
		return string(data)
	}
}

func taskFailedEvent(key string) Event {
	return Event{
		Kind: TypeTaskFailed, Title: "Task \"report\" failed", Body: "the model refused",
		Target:      Target{Screen: ScreenTask, WorkspaceID: "ws-1", TaskID: "t-1"},
		CoalesceKey: key, WorkspaceID: "ws-1", AgentID: "mia",
		Audience: everyone("dana"),
	}
}

// T-01 / §8.2 step 1 + §6 + §7.6 + G1: kind validation, catalogue mapping,
// target validation, and the wire projection.
func TestRouter_MapsKindsRejectsUnknownAndRoutesTarget(t *testing.T) {
	s := newTestStore(t)

	t.Run("unknown_kind_is_rejected_with_nothing_stored_or_pushed", func(t *testing.T) {
		// The target is a VALID task target so that ONLY the kind check can
		// reject this event. A store-only observable cannot tell that
		// rejection from the notify-off gate (a kind stripped of its catalogue
		// row also defaults notify off), so §8.2 step 1's LOUD half is the
		// oracle: the rejection is one ERROR naming the kind. With the kind
		// check removed, nothing logs and this subtest fails (mutation probe
		// m3 proved the silent-drop hole).
		capture := captureNotificationsLog(t, logger.ERROR)
		d := s.Notify(Event{
			Kind: "not_a_kind", Title: "x",
			Target:   Target{Screen: ScreenTask, WorkspaceID: "ws-1", TaskID: "t-1"},
			Audience: everyone("dana"),
		})
		assert.Empty(t, d, "§8.2 step 1: a kind outside the produced catalogue is rejected")
		logs := capture()
		require.Contains(t, logs, "notification kind is not in the catalogue",
			"§8.2 step 1: the unknown kind is rejected with one ERROR, got log output:\n%s", logs)
		require.Contains(t, logs, "not_a_kind",
			"§8.2 step 1: the ERROR names the rejected kind, got log output:\n%s", logs)
		list, err := s.ListForUser("dana")
		require.NoError(t, err)
		assert.Empty(t, list, "§8.2 step 1: nothing stored")
	})

	t.Run("incident_and_resource_kinds_route_with_their_catalogue_values", func(t *testing.T) {
		// §6 rows provider_unreachable…concurrency_reduced; S-L2-03.
		cases := []struct{ kind, severity, screen string }{
			{"provider_unreachable", "error", "providers_settings"},
			{"provider_error", "error", "providers_settings"},
			{"provider_quota_exhausted", "error", "providers_settings"},
			{"provider_rate_limited", "warning", "providers_settings"},
			{"provider_connections_failing", "error", "providers_settings"},
			{"connection_restored", "success", "providers_settings"},
			{"resources_low", "warning", "performance_settings"},
			{"concurrency_reduced", "warning", "performance_settings"},
		}
		for _, tc := range cases {
			t.Run(tc.kind, func(t *testing.T) {
				store := newTestStore(t)
				d := store.Notify(Event{
					Kind: tc.kind, Title: "Incident",
					Target: Target{Screen: tc.screen}, Audience: everyone("dana"),
				})
				require.Len(t, d, 1, "§6/§8.2: each produced kind is delivered once")
				assert.Equal(t, FrameCreated, d[0].Frame, "§8.2: a new event creates an entry")
				assert.True(t, d[0].Popup, "§6: all eight kinds default to pop-up on")
				list, err := store.ListForUser("dana")
				require.NoError(t, err)
				require.Len(t, list, 1, "§8.2: the delivered entry is durable")
				assert.Equal(t, tc.kind, list[0].Type, "§6: the kind is preserved")
				assert.Equal(t, CategorySystemWide, list[0].Category, "§6: the eight kinds are System-wide")
				assert.Equal(t, tc.severity, list[0].Severity, "§6: exact severity for this kind")
				require.NotNil(t, list[0].Target, "§7.6: the target is durable")
				assert.Equal(t, tc.screen, list[0].Target.Screen, "§7.6: the entry opens its settings page")
				assert.Equal(t, "dana", list[0].Recipient, "§8.1 R3: the account owns the entry")
			})
		}
	})

	t.Run("removed_stop_kind_is_rejected_without_storage_or_delivery", func(t *testing.T) {
		// §6 Removed and reserved; FR-L2-3: Stop is a chat line, not a kind.
		store := newTestStore(t)
		capture := captureNotificationsLog(t, logger.ERROR)
		d := store.Notify(Event{
			Kind: "stop_notice", Title: "Stop outcome",
			Target: Target{Screen: ScreenChat, SessionID: "stopped-chat"}, Audience: everyone("dana"),
		})
		assert.Empty(t, d, "§6/D68: the removed kind is not delivered")
		logs := capture()
		require.Contains(t, logs, "notification kind is not in the catalogue", "§8.2: rejection is loud")
		require.Contains(t, logs, "stop_notice", "§8.2: rejection names the removed kind")
		list, err := store.ListForUser("dana")
		require.NoError(t, err)
		assert.Empty(t, list, "§6/D68: no centre entry for Stop")
	})

	t.Run("kind_maps_to_its_6_category_and_severity", func(t *testing.T) {
		d := s.Notify(Event{
			Kind: TypeScheduleFailed, Title: `Scheduled task "n" failed`,
			Target: Target{Screen: ScreenAgent, AgentID: "mia"}, AgentID: "mia",
			Audience: everyone("dana"),
		})
		require.Len(t, d, 1)
		list, err := s.ListForUser("dana")
		require.NoError(t, err)
		require.Len(t, list, 1)
		assert.Equal(t, "tasks_plans", list[0].Category, "§6: schedule_failed lands under tasks_plans")
		assert.Equal(t, "error", list[0].Severity, "§6: schedule_failed severity error")
		assert.Equal(t, "dana", list[0].Recipient, "§8.1 R2/R3: the entry belongs to its recipient")
		assert.GreaterOrEqual(t, list[0].Revision, int64(1), "§8.4.1: the entry carries the store revision")
	})

	t.Run("target_none_is_rejected", func(t *testing.T) {
		d := s.Notify(Event{Kind: TypeTaskFailed, Title: "x", Target: Target{Screen: "none"}, Audience: everyone("dana")})
		assert.Empty(t, d, "R-NC-6/§7.6: there is no none screen")
	})

	t.Run("chat_target_without_session_is_rejected", func(t *testing.T) {
		d := s.Notify(Event{Kind: TypeGoalPaused, Title: "x", Target: Target{Screen: ScreenChat}, Audience: everyone("dana")})
		assert.Empty(t, d, "§7.6: a chat target requires session_id")
	})

	t.Run("schedule_id_is_nowhere_on_the_wire", func(t *testing.T) {
		list, err := s.ListForUser("dana")
		require.NoError(t, err)
		require.NotEmpty(t, list)
		raw, err := json.Marshal(list[0].Wire())
		require.NoError(t, err)
		assert.NotContains(t, string(raw), "schedule_id",
			"§7.1/G1: schedule_id is removed from the wire, internal routing data or not")
	})
}

// T-02 / §8.2 step 6: a store write failure logs one ERROR and makes or
// changes no entry and pushes nothing (founder N2 = A: no volatile mode).
// The log line itself is the spec's ERROR-by-kind requirement; its wording is
// not defined by the spec and is not asserted.
func TestRouter_PersistsOrFailsLoudly(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	require.NoError(t, os.Chmod(dir, 0o500), "setup: make the store directory unwritable")
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	d := s.Notify(taskFailedEvent("task:t-1"))
	assert.Empty(t, d, "§8.2 step 6: a failed write pushes nothing")

	_ = os.Chmod(dir, 0o700)
	list, err := s.ListForUser("dana")
	require.NoError(t, err)
	assert.Empty(t, list, "§8.2 step 6: a failed write makes no entry")
}

// T-03 / §8.3 + §6: an event with the same key coalesces onto the UNRESOLVED
// entry in place and the update keeps the read state (§8.3 "updated … read
// state unchanged"); the §6 resolve trigger clears the live entry, so the
// next event with the same key opens a new row.
func TestRouter_CoalesceRefreshesUnresolvedEntry(t *testing.T) {
	s := newTestStore(t)

	d1 := s.Notify(taskFailedEvent("task:t-1"))
	require.Len(t, d1, 1)
	require.Equal(t, FrameCreated, d1[0].Frame)
	firstID := d1[0].Item.ID
	require.NoError(t, s.MarkRead("dana", firstID), "setup: the user reads the entry")

	ev := taskFailedEvent("task:t-1")
	ev.Title = "Task \"report\" failed (attempt 2)"
	d2 := s.Notify(ev)
	require.Len(t, d2, 1)
	assert.Equal(t, FrameChanged, d2[0].Frame, "§8.3: a coalesced refresh is a changed frame")
	assert.Equal(t, ChangeUpdated, d2[0].Change, "§8.3: the change kind is updated")
	assert.Equal(t, firstID, d2[0].Item.ID, "§8.3: the refresh updates the entry in place — same id")
	assert.True(t, d2[0].Item.Read,
		"§8.3: updated keeps the read state — the refresh must not re-mark a read entry unread")
	assert.Contains(t, d2[0].Item.Title, "attempt 2", "§8.3: content refreshed")

	resolved := s.Resolve(TypeTaskFailed, "task:t-1")
	require.Len(t, resolved, 1, "§6: a later done run resolves the open task_failed entry")
	assert.Equal(t, ChangeResolved, resolved[0].Change)

	d3 := s.Notify(ev)
	require.Len(t, d3, 1)
	assert.Equal(t, FrameCreated, d3[0].Frame,
		"§6/§8.3: a resolved entry's coalesce key is free — the next event opens a new row")
	assert.NotEqual(t, firstID, d3[0].Item.ID)
	assert.False(t, d3[0].Item.Read, "the new row starts unread")
}

// T-39 / §9.1: the per-kind switches gate entry creation and pop-ups.
func TestRouter_PreferencesGateDelivery(t *testing.T) {
	s := newTestStore(t)
	exists := func(string) bool { return true }
	// patchGlobal reads the current revision first: §9.2 requires a fresh
	// base_revision on every PATCH.
	patchGlobal := func(t *testing.T, patch map[string]SwitchPatch) {
		t.Helper()
		_, err := s.UpdatePreferences("dana", PreferencesUpdate{
			BaseRevision: s.Preferences("dana").Revision,
			Global:       patch,
		}, exists)
		require.NoError(t, err)
	}

	t.Run("notify_off_stores_nothing_and_pushes_nothing", func(t *testing.T) {
		patchGlobal(t, map[string]SwitchPatch{TypeTaskFailed: {Notify: boolPtr(false)}})

		d := s.Notify(taskFailedEvent("task:t-off"))
		assert.Empty(t, d, "§9.1: notify off — no entry")
		list, err := s.ListForUser("dana")
		require.NoError(t, err)
		assert.Empty(t, list, "§9.1: notify off — nothing pushed or stored")
	})

	t.Run("popup_follows_its_switch_and_only_when_notify_resolves_on", func(t *testing.T) {
		// §6: schedule_failed defaults are notify on, popup on; §9.1: the
		// pop-up resolves independently and only when notify resolves on.
		patchGlobal(t, map[string]SwitchPatch{TypeScheduleFailed: {Popup: boolPtr(false)}})

		d := s.Notify(Event{
			Kind: TypeScheduleFailed, Title: `Scheduled task "n" failed`,
			Target: Target{Screen: ScreenAgent, AgentID: "mia"}, AgentID: "mia",
			Audience: everyone("dana"),
		})
		require.Len(t, d, 1)
		require.Equal(t, FrameCreated, d[0].Frame)
		assert.False(t, d[0].Popup, "§9.1: the pop-up switch off — no pop-up, entry still made")

		s2 := newTestStore(t)
		d2 := s2.Notify(Event{
			Kind: TypeScheduleFailed, Title: `Scheduled task "n" failed`,
			Target: Target{Screen: ScreenAgent, AgentID: "mia"}, AgentID: "mia",
			Audience: everyone("dana"),
		})
		require.Len(t, d2, 1)
		assert.True(t, d2[0].Popup, "§6: schedule_failed defaults popup on")
	})

	t.Run("locked_kinds_cannot_be_switched_off", func(t *testing.T) {
		_, err := s.UpdatePreferences("dana", PreferencesUpdate{
			Global: map[string]SwitchPatch{TypeApprovalRequested: {Notify: boolPtr(false)}},
		}, exists)
		var perr *PreferencesError
		require.ErrorAs(t, err, &perr)
		assert.Equal(t, CodeSwitchLocked, perr.Code, "§9.1/D69: a locked switch set off is rejected")

		// And the kind still notifies: the rejection left defaults in force.
		d := s.Notify(Event{
			Kind: TypeApprovalRequested, Title: "An agent is waiting for your approval",
			Target:      Target{Screen: ScreenChat, SessionID: "sess-1"},
			CoalesceKey: "approval:ap-1", AgentID: "mia",
			Audience: Audience{Scope: AudienceSession, Owner: "dana", OwnerReadable: true},
		})
		require.Len(t, d, 1)
		assert.Equal(t, FrameCreated, d[0].Frame, "§6/D69: approval_requested always notifies")
	})
}

func boolPtr(v bool) *bool { return &v }
