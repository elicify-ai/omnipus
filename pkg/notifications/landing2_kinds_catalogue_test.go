// landing2_kinds_catalogue_test.go — the landing-2 centre rows (notifications
// spec docs/internal/specs/notifications-1604-landing2-spec.md §3.1, tests
// T-22/T-42/T-24 rows, T-03 system-wide subtest; main spec §6, §9.1, §19.1;
// SC-001 "all 19 at landing 2"; FR-002; §4 G1).
//
// Part 1 pins what sits OUTSIDE §14.3's inner state machine:
//   - the §6 catalogue rows of the 8 kinds joining at landing 2 (category,
//     severity, centre label, default switches, no workspace override, no
//     lock);
//   - the catalogue closes at 19 kinds and `stop_notice` LEAVES the centre
//     (§6 "Removed and reserved", D68; §4 G1);
//   - the router-level entry shape those kinds produce through the real
//     store (§6/§7.6/§8.1 R3: category, severity, target screen, coalesce
//     key) — never how an incident moves between states (T-46's file);
//   - preferences: the 8 are nameable and stay global-only (§9.1, R-PREF-2,
//     DS-PREF row 6).
//
// RED on the landing-1 tree: LookupKind rejects the 8 (they are in the
// contract enum but not in landingOneCatalogue), Catalogue() holds 11,
// stop_notice is still accepted, and the new §7.6 target screens are not
// yet routable.
package notifications

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// landing2NewKindRows — the §6 rows the second half adds, exactly as §6
// writes them: every one is system_wide, notify ON, pop-up ON, no workspace
// override, no lock. The label is §6's centre-label column (the §15.1
// masking-failure fallback), not the §13.6 title a producer composes per
// event.
var landing2NewKindRows = []struct{ kind, severity, label string }{
	{"provider_unreachable", SeverityError, "Provider unreachable (network failure)"},
	{"provider_error", SeverityError, "Provider returned an error (API failure)"},
	{"provider_quota_exhausted", SeverityError, "Provider balance or quota exhausted"},
	{"provider_rate_limited", SeverityWarning, "Provider rate limit hit"},
	{"provider_connections_failing", SeverityError, "Connections to AI providers are failing"},
	{"connection_restored", SeveritySuccess, "Provider connection restored"},
	{"resources_low", SeverityWarning, "System resources low (memory, disk)"},
	{"concurrency_reduced", SeverityWarning, "Concurrency limit reduced because resources are low"},
}

func TestLanding2Kinds_CatalogueRows(t *testing.T) {
	for _, want := range landing2NewKindRows {
		t.Run(want.kind, func(t *testing.T) {
			info, ok := LookupKind(want.kind)
			require.True(t, ok,
				"§6/SC-001: %s is a landing-2 kind — the catalogue must carry it (today it is in the contract enum but landing 1 rejects it)", want.kind)
			assert.Equal(t, CategorySystemWide, info.Category, "§6: every incident/memory/disk kind is system_wide")
			assert.Equal(t, want.severity, info.Severity, "§6: severity column")
			assert.Equal(t, want.label, info.Label, "§6: centre label column")
			assert.True(t, info.DefaultNotify, "§6: notify On")
			assert.True(t, info.DefaultPopup, "§6: pop-up On (only knowledge_drift among the system-wide kinds ships pop-up off, and it is a landing-1 kind)")
			assert.False(t, info.WorkspaceOverridable(), "§9.1/R-PREF-2: system-wide kinds are global only")
			assert.False(t, info.Locked, "§6: none of the eight is switch-locked")
		})
	}
}

func TestLanding2Kinds_CatalogueClosesAt19AndDropsStopNotice(t *testing.T) {
	rows := Catalogue()
	require.Len(t, rows, 19, "§6/SC-001: all 19 kinds at landing 2 — today landing 1 lists 11")
	assert.Equal(t, "approval_requested", rows[0].Kind, "§6 order: needs-you kinds first")
	assert.Equal(t, "knowledge_drift", rows[18].Kind, "§6 order: knowledge_drift last")

	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.Kind] = true
	}
	for _, want := range landing2NewKindRows {
		assert.True(t, seen[want.kind], "§6: %s is listed", want.kind)
	}

	// §6 "Removed and reserved" / D68 / §4 G1: stop_notice is removed from
	// the centre — its three outcomes become the chat's Stop line. It must
	// leave the catalogue AND the router's accepted set.
	assert.False(t, seen["stop_notice"], "D68/§4 G1: stop_notice leaves the catalogue")
	_, ok := LookupKind("stop_notice")
	assert.False(t, ok, "D68/§4 G1: stop_notice is no longer a kind the router accepts — today landing 1 still accepts it")
}

func TestLanding2Kinds_RouterStoresTheCentreEntry(t *testing.T) {
	// T-46/T-26's entry-only half at the seam that exists without §14.3's
	// state machine: GIVEN a producer event of a landing-2 kind, the centre
	// stores what §6/§7.6/§8.1 say — category, severity, target screen,
	// coalesce key, R3 recipients. The state transitions stay with T-46.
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
		"§6/§7.6/§8.1 R3: provider_unreachable is a landing-2 kind the router accepts, and every configured account gets a created frame — today the kind is not in the catalogue AND the providers_settings screen is not routable, so nothing is stored or pushed")

	for _, username := range []string{"dana", "adam"} {
		stored, err := store.ListForUser(username)
		require.NoError(t, err)
		require.Len(t, stored, 1, "%s holds the incident entry", username)
		assert.Equal(t, "provider_unreachable", stored[0].Type, "§6: the kind is the entry's type")
		assert.Equal(t, CategorySystemWide, stored[0].Category, "§6: system_wide")
		assert.Equal(t, SeverityError, stored[0].Severity, "§6: error")
		require.NotNil(t, stored[0].Target)
		assert.Equal(t, "providers_settings", stored[0].Target.Screen,
			"§7.6: the provider kinds target providers settings")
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
	// §9.1/R-PREF-2, DS-PREF row 6: a workspace override for a system-wide
	// kind is refused with system_wide_kind_global_only — the override can
	// never exist, so the router's resolution order never consults one.
	// Control: knowledge_drift, the landing-1 system-wide kind, is already
	// refused with that code.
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
