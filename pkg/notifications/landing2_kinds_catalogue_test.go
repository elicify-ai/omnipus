// landing2_kinds_catalogue_test.go — the GAP-1 = (a) rows (Chief Architect
// ruling 2026-12-03 16:05Z): the 8 incident, memory and disk kinds join
// landing 2 with their producers, all 19 kinds at landing 2 (SC-001). This
// file pins the part whose oracle is OUTSIDE §14's inner state: the §6
// catalogue rows (category, severity, switches, label), the §7.6 target
// mapping, the router-level entry shape those kinds produce (T-46/T-26's
// entry-only half — what the centre stores and who receives it, never how the
// incident moves between states), and T-03's landing-2 system-wide subtest.
//
// RED on the landing-1 tree: the 8 kinds are in the contract enum but not in
// the catalogue — LookupKind and every preferences path reject them with
// unknown_notification_kind.
package notifications

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// landing2Kinds — the §6 rows the ruling adds, exactly as §6 writes them:
// every one is system_wide, notify ON, pop-up ON, no workspace override, no
// lock. The label is §6's centre-label column (the §15.1 masking-failure
// fallback), not the §13.6 title a producer composes per event.
var landing2Kinds = []struct{ kind, severity, label string }{
	{"provider_unreachable", SeverityError, "Provider unreachable (network failure)"},
	{"provider_error", SeverityError, "Provider returned an error (API failure)"},
	{"provider_quota_exhausted", SeverityError, "Provider balance or quota exhausted"},
	{"provider_rate_limited", SeverityWarning, "Provider rate limit hit"},
	{"provider_connections_failing", SeverityError, "Connections to AI providers are failing"},
	{"connection_restored", SeveritySuccess, "Provider connection restored"},
	{"resources_low", SeverityWarning, "System resources low (memory, disk)"},
	{"concurrency_reduced", SeverityWarning, "Concurrency limit reduced because resources are low"},
}

func TestLanding2Kinds_CatalogueMapping(t *testing.T) {
	for _, want := range landing2Kinds {
		t.Run(want.kind, func(t *testing.T) {
			info, ok := LookupKind(want.kind)
			require.True(t, ok,
				"GAP-1 = a / SC-001: %s is a landing-2 kind — the catalogue must carry it (today landing 1 rejects it)", want.kind)
			assert.Equal(t, CategorySystemWide, info.Category, "§6: every incident/memory/disk kind is system_wide")
			assert.Equal(t, want.severity, info.Severity, "§6: severity column")
			assert.Equal(t, want.label, info.Label, "§6: centre label column")
			assert.True(t, info.DefaultNotify, "§6: notify On")
			assert.True(t, info.DefaultPopup, "§6: pop-up On (only knowledge_drift among the system-wide kinds ships pop-up off, and it is a landing-1 kind)")
			assert.False(t, info.WorkspaceOverridable(), "§9.1/R-PREF-2: system-wide kinds are global only")
			assert.False(t, info.Locked, "§6: none of the eight is switch-locked")
		})
	}

	t.Run("catalogue_lists_all_19_kinds_in_section_6_order", func(t *testing.T) {
		rows := Catalogue()
		require.Len(t, rows, 19, "SC-001: all 19 kinds at landing 2")
		assert.Equal(t, "approval_requested", rows[0].Kind, "§6 order: needs-you kinds first")
		assert.Equal(t, "knowledge_drift", rows[18].Kind, "§6 order: knowledge_drift last")
	})
}

func TestLanding2Kinds_RouterStoresTheCentreEntry(t *testing.T) {
	// T-46/T-26's entry-only half, at the seam that exists without §14's
	// state machine: GIVEN a producer event of a landing-2 kind, the centre
	// stores what §6/§7.6/§8.1 say — category, severity, target screen,
	// coalesce key, R3 recipients. The tracker-driven rows stay
	// PENDING-§14-CHECK.
	store := NewStore(t.TempDir())

	openrouter := Event{
		Kind:        "provider_unreachable",
		Title:       "OpenRouter can't be reached: connection refused",
		Body:        "2 chats waiting",
		Target:      Target{Screen: "providers_settings"},
		CoalesceKey: "provider_unreachable:openrouter",
		Audience:    Audience{Scope: AudienceEveryone, Accounts: []string{"dana", "adam"}},
	}
	first := store.Notify(openrouter)
	require.Len(t, first, 2,
		"GAP-1 = a: provider_unreachable is a landing-2 kind the router accepts, and §8.1 R3 gives every configured account a created frame — today the kind is rejected and nothing is delivered")

	for _, username := range []string{"dana", "adam"} {
		stored, err := store.ListForUser(username)
		require.NoError(t, err)
		require.Len(t, stored, 1, "%s holds the incident entry", username)
		assert.Equal(t, "provider_unreachable", stored[0].Type, "§6: the kind is the entry's type")
		assert.Equal(t, CategorySystemWide, stored[0].Category, "§6: system_wide")
		assert.Equal(t, SeverityError, stored[0].Severity, "§6: error")
		assert.Equal(t, "providers_settings", stored[0].Target.Screen,
			"§7.6: the provider kinds target providers settings (provider_id rides the target at landing 2 — the store Target gains the field with the producers)")
	}

	// §6: the same provider's incident coalesces; a different provider is a
	// new entry.
	store.Notify(openrouter)
	stored, err := store.ListForUser("dana")
	require.NoError(t, err)
	require.Len(t, stored, 1, "§6: provider_unreachable:<provider_id> coalesces one episode")

	groq := openrouter
	groq.CoalesceKey = "provider_unreachable:groq"
	store.Notify(groq)
	stored, err = store.ListForUser("dana")
	require.NoError(t, err)
	require.Len(t, stored, 2, "§6: a second provider opens its own entry")

	// The warning and success rows carry their catalogue severities.
	for _, ev := range []Event{
		{Kind: "provider_rate_limited", CoalesceKey: "provider_rate:openrouter",
			Target: Target{Screen: "providers_settings"}, Audience: Audience{Scope: AudienceEveryone, Accounts: []string{"dana"}}},
		{Kind: "connection_restored", CoalesceKey: "restored:openrouter",
			Target: Target{Screen: "providers_settings"}, Audience: Audience{Scope: AudienceEveryone, Accounts: []string{"dana"}}},
		{Kind: "resources_low", CoalesceKey: "resources:disk",
			Target: Target{Screen: "performance_settings"}, Audience: Audience{Scope: AudienceEveryone, Accounts: []string{"dana"}}},
	} {
		created := store.Notify(ev)
		require.Len(t, created, 1, "kind %s: one created frame for dana", ev.Kind)
	}
	stored, err = store.ListForUser("dana")
	require.NoError(t, err)
	byKind := map[string]string{}
	for _, n := range stored {
		byKind[n.Type] = n.Severity
	}
	assert.Equal(t, SeverityWarning, byKind["provider_rate_limited"], "§6: warning")
	assert.Equal(t, SeveritySuccess, byKind["connection_restored"], "§6: success")
	assert.Equal(t, SeverityWarning, byKind["resources_low"], "§6: warning")
}

func TestLanding2Kinds_SystemWideTakesNoWorkspaceOverride(t *testing.T) {
	// T-03's landing-2 subtest (§9.1/R-PREF-2, DS-PREF row 6): a workspace
	// override for a system-wide kind is refused with
	// system_wide_kind_global_only — the override can never exist, so the
	// router's resolution order never consults one. Control:
	// knowledge_drift, the landing-1 system-wide kind, is already refused
	// with that code.
	store := NewStore(t.TempDir())
	notifyOff := "off"
	for _, kind := range []string{"knowledge_drift", "provider_unreachable", "resources_low"} {
		_, err := store.UpdatePreferences("dana", PreferencesUpdate{
			BaseRevision: 0,
			Workspaces:   map[string]map[string]OverridePatch{"ws-1": {kind: {Notify: &notifyOff}}},
		}, func(string) bool { return true })
		require.Error(t, err, "kind %s", kind)
		var pe *PreferencesError
		require.True(t, errors.As(err, &pe), "kind %s: the refusal is a PreferencesError", kind)
		assert.Equal(t, CodeSystemWideGlobalOnly, pe.Code,
			"§9.2/DS-PREF row 6: kind %s must answer system_wide_kind_global_only — today the landing-2 kinds answer unknown_notification_kind instead", kind)
	}
}
