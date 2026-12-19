// preferences_test.go — notifications spec T-09 / §9 preference store: one
// per-user file u_<sha256>.prefs.json next to the notification file (§15.2's
// twin, same digest), atomic write, same sidecar lock. Resolution per event
// and per field: workspace override (Tasks & plans and Needs-you kinds only)
// → global → catalogue default; the two switches resolve independently.
// load_state is defaults / ok / unreadable; an unreadable file means defaults
// are in effect and the file is NOT overwritten until the update carries
// replace_unreadable. Locked switches are rejected with 400
// notification_switch_locked; System-wide kinds are global only.

package notifications

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func prefsFileName(username string) string {
	sum := sha256.Sum256([]byte(username))
	return "u_" + hex.EncodeToString(sum[:]) + ".prefs.json"
}

func TestPreferencesStore(t *testing.T) {
	s := newTestStore(t)
	exists := func(string) bool { return true }

	t.Run("file_is_the_15_2_twin_of_the_entries_name", func(t *testing.T) {
		assert.Equal(t, filepath.Join(s.dir, prefsFileName("dana")), s.prefsFile("dana"),
			"§15.2: u_<sha256(username)>.prefs.json, same digest as the entries file")
	})

	t.Run("fresh_user_reads_defaults_for_every_produced_kind", func(t *testing.T) {
		prefs := s.Preferences("dana")
		assert.Equal(t, "defaults", prefs.LoadState, "§9.1: no file → load_state defaults")
		for _, info := range Catalogue() {
			sw, ok := prefs.Global[info.Kind]
			require.Truef(t, ok, "§1.6/§9.2: the catalogue lists produced kind %s", info.Kind)
			assert.Equal(t, info.DefaultNotify, sw.Notify, "§6: default notify for %s", info.Kind)
			assert.Equal(t, info.DefaultPopup, sw.Popup, "§6: default popup for %s", info.Kind)
		}
		assert.Equal(t, true, prefs.Global[TypeApprovalRequested].Notify, "§6/D69: approval_requested notify on")
		assert.Equal(t, false, prefs.Global[TypeTaskStarted].Notify, "§6: task_started notify off")
		assert.Equal(t, false, prefs.Global[TypeKnowledgeDrift].Popup, "§6: knowledge_drift popup off")
	})

	t.Run("resolution_is_workspace_then_global_then_default_per_field", func(t *testing.T) {
		_, err := s.UpdatePreferences("dana", PreferencesUpdate{
			Global:     map[string]SwitchPatch{TypeTaskFailed: {Popup: boolPtr(false)}},
			Workspaces: map[string]map[string]OverridePatch{"ws-1": {TypeTaskFailed: {Notify: strPtr("off")}}},
		}, exists)
		require.NoError(t, err)

		info, ok := LookupKind(TypeTaskFailed)
		require.True(t, ok)
		notifyWS, popupWS := s.effectiveSwitches("dana", info, "ws-1")
		assert.False(t, notifyWS, "§9.1: the workspace notify override applies for the event's workspace")
		assert.False(t, popupWS, "§9.1: popup falls through to the global off")

		notifyGlobal, popupGlobal := s.effectiveSwitches("dana", info, "ws-other")
		assert.True(t, notifyGlobal, "§9.1: without a workspace override notify resolves to global on")
		assert.False(t, popupGlobal, "§9.1: popup resolves to the global off")
	})

	t.Run("system_wide_kinds_accept_global_switches_only", func(t *testing.T) {
		_, err := s.UpdatePreferences("dana", PreferencesUpdate{
			Workspaces: map[string]map[string]OverridePatch{"ws-1": {TypeKnowledgeDrift: {Notify: strPtr("off")}}},
		}, exists)
		var perr *PreferencesError
		require.ErrorAs(t, err, &perr)
		assert.Equal(t, CodeSystemWideGlobalOnly, perr.Code, "§9.2: a workspace override for a System-wide kind is rejected")
	})

	t.Run("unknown_kind_and_unknown_workspace_are_rejected", func(t *testing.T) {
		_, err := s.UpdatePreferences("dana", PreferencesUpdate{
			Global: map[string]SwitchPatch{"not_a_kind": {Notify: boolPtr(false)}},
		}, exists)
		var perr *PreferencesError
		require.ErrorAs(t, err, &perr)
		assert.Equal(t, CodeUnknownKind, perr.Code, "§9.2")

		_, err = s.UpdatePreferences("dana", PreferencesUpdate{
			Workspaces: map[string]map[string]OverridePatch{"ws-gone": {TypeTaskFailed: {Notify: strPtr("off")}}},
		}, func(id string) bool { return id != "ws-gone" })
		require.ErrorAs(t, err, &perr)
		assert.Equal(t, CodeUnknownWorkspace, perr.Code, "§9.2")
	})

	t.Run("locked_switches_are_rejected", func(t *testing.T) {
		for _, kind := range []string{TypeApprovalRequested, TypeQuestionAsked, TypeGoalPaused} {
			_, err := s.UpdatePreferences("dana", PreferencesUpdate{
				Global: map[string]SwitchPatch{kind: {Notify: boolPtr(false)}},
			}, exists)
			var perr *PreferencesError
			require.ErrorAsf(t, err, &perr, "§9.1/D67/D69: %s Notify is locked", kind)
			assert.Equal(t, CodeSwitchLocked, perr.Code)
		}
	})

	t.Run("corrupt_file_is_unreadable_and_never_silently_rewritten", func(t *testing.T) {
		s2 := NewStore(t.TempDir())
		prefsPath := s2.prefsFile("dana")
		require.NoError(t, os.WriteFile(prefsPath, []byte("{garbage"), 0o600))

		prefs := s2.Preferences("dana")
		assert.Equal(t, "unreadable", prefs.LoadState, "§9.1: a file that cannot be parsed → unreadable")
		assert.True(t, prefs.Global[TypeScheduleFailed].Notify,
			"§9.1: defaults are in effect under unreadable")

		_, err := s2.UpdatePreferences("dana", PreferencesUpdate{
			BaseRevision: 1,
			Global:       map[string]SwitchPatch{TypeTaskFailed: {Notify: boolPtr(false)}},
		}, exists)
		require.ErrorIs(t, err, ErrPreferencesUnreadable,
			"§9.2: saving over unreadable preferences without the replace flag is refused")

		raw, readErr := os.ReadFile(prefsPath)
		require.NoError(t, readErr)
		assert.Equal(t, "{garbage", string(raw), "§9.1: the unreadable file is not overwritten")

		_, err = s2.UpdatePreferences("dana", PreferencesUpdate{
			BaseRevision: 1, ReplaceUnreadable: true,
			Global: map[string]SwitchPatch{TypeTaskFailed: {Notify: boolPtr(false)}},
		}, exists)
		require.NoError(t, err, "§9.2: replace_unreadable confirms the replace")
		prefs = s2.Preferences("dana")
		assert.Equal(t, "ok", prefs.LoadState, "§9.1: the replaced file reads ok")
		assert.False(t, prefs.Global[TypeTaskFailed].Notify, "§9.2: the accepted update is in force")
	})

	t.Run("revision_bumps_once_per_accepted_update", func(t *testing.T) {
		s3 := NewStore(t.TempDir())
		prefs := s3.Preferences("dana")
		_, err := s3.UpdatePreferences("dana", PreferencesUpdate{
			BaseRevision: prefs.Revision,
			Global:       map[string]SwitchPatch{TypeTaskFailed: {Notify: boolPtr(false)}},
		}, exists)
		require.NoError(t, err)
		prefs = s3.Preferences("dana")
		assert.Equal(t, int64(1), prefs.Revision, "§9.1: revision is +1 per accepted update")
	})
}

func strPtr(v string) *string { return &v }
