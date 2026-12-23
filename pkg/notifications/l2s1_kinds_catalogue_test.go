// l2s1_kinds_catalogue_test.go — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-1604-landing2-spec.md §3.1; main spec §6,
// §7.6, §8.1/8.2, §9.1/9.2; S-L2-03; SC-001; FR-002, FR-011, FR-012, FR-013).
//
// The §6 catalogue rows of the 8 incident/memory/disk kinds, the closed
// 19-kind catalogue order, the router-level entry shape those kinds produce
// (entry-only half; the state machine is §14.3's, gated separately), and the
// §9.2 global-only refusal. Expected values are §6's table columns read off
// the spec, never from the code.
//
// RED on this base (release + spec): the catalogue holds the 11 landing-1
// kinds, so LookupKind rejects every landing-2 kind and the router stores
// nothing for them. The landing-1 pins that state the same rejection
// (notifications_rest_test.go the8NotYetProducedKinds) are reconciled to
// landing 2 at GREEN by this same author, not edited here.
package notifications

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// l2s1NewKinds is §6 verbatim for the 8 kinds landing 2 adds: category,
// severity, centre label (the §6 "Event (centre label)" column, which §15.1's
// masking-failure fallback shows), Notify, Pop-up. Every one is system_wide,
// notify On, pop-up On (knowledge_drift, pop-up Off, is landing 1 and not
// listed here), no workspace override, no lock.
var l2s1NewKinds = []struct{ kind, severity, label string }{
	{"provider_unreachable", SeverityError, "Provider unreachable (network failure)"},
	{"provider_error", SeverityError, "Provider returned an error (API failure)"},
	{"provider_quota_exhausted", SeverityError, "Provider balance or quota exhausted"},
	{"provider_rate_limited", SeverityWarning, "Provider rate limit hit"},
	{"provider_connections_failing", SeverityError, "Connections to AI providers are failing"},
	{"connection_restored", SeveritySuccess, "Provider connection restored"},
	{"resources_low", SeverityWarning, "System resources low (memory, disk)"},
	{"concurrency_reduced", SeverityWarning, "Concurrency limit reduced because resources are low"},
}

func TestL2S1Kinds_CatalogueRows(t *testing.T) {
	for _, want := range l2s1NewKinds {
		t.Run(want.kind, func(t *testing.T) {
			info, ok := LookupKind(want.kind)
			require.True(t, ok,
				"§6/SC-001 (landing-2 spec §3.1): %s is a step-1 kind — the catalogue must carry it (today landing 1 rejects it)", want.kind)
			assert.Equal(t, CategorySystemWide, info.Category, "§6: every incident/memory/disk kind is system_wide")
			assert.Equal(t, want.severity, info.Severity, "§6: severity column")
			assert.Equal(t, want.label, info.Label, "§6: centre label column")
			assert.True(t, info.DefaultNotify, "§6: Notify On")
			assert.True(t, info.DefaultPopup, "§6: Pop-up On")
			assert.False(t, info.WorkspaceOverridable(), "§9.1/R-PREF-2: system-wide kinds are global only")
			assert.False(t, info.Locked, "§6: none of the eight is switch-locked")
		})
	}
}

func TestL2S1Kinds_CatalogueListsAll19Kinds(t *testing.T) {
	rows := Catalogue()
	require.Len(t, rows, 19, "SC-001: all 19 kinds at landing 2 (landing-2 spec §3.1; §1.6)")
	if len(rows) == 19 {
		assert.Equal(t, "approval_requested", rows[0].Kind, "§6 order: needs-you kinds first")
		assert.Equal(t, "knowledge_drift", rows[18].Kind, "§6 order: knowledge_drift last")
	}
}

func TestL2S1Kinds_StopNoticeLeavesTheCatalogue(t *testing.T) {
	// §6 "Removed": stop_notice is removed from the centre (D68) — its three
	// outcomes become Warning system lines in the chat where Stop was pressed
	// (§11.2). The kind must not be listed, configurable or producible.
	_, listed := LookupKind(TypeStopNotice)
	assert.False(t, listed, "§6/D68: stop_notice is removed from the catalogue at landing 2 — today it is still listed")
	for _, row := range Catalogue() {
		assert.NotEqual(t, "stop_notice", row.Kind, "§6/D68: no catalogue row may carry stop_notice")
	}
}

func TestL2S1Kinds_RouterStoresTheCentreEntry(t *testing.T) {
	// The entry-only half of FR-002's producer rows for the new kinds: GIVEN
	// a producer event of a landing-2 kind, the centre stores what §6/§7.6/
	// §8.1 say — category, severity, target screen, coalesce key, R3
	// recipients. The §14.3 tracker-driven rows are gated in pkg/gateway.
	store := NewStore(t.TempDir())

	first := store.Notify(Event{
		Kind:        "provider_unreachable",
		Title:       "OpenRouter can't be reached: connection refused",
		Body:        "2 chats waiting",
		Target:      Target{Screen: "providers_settings"},
		CoalesceKey: "provider_unreachable:openrouter",
		Audience:    Audience{Scope: AudienceEveryone, Accounts: []string{"dana", "adam"}},
	})
	require.Len(t, first, 2,
		"§6/§8.1 R3 (landing-2 spec §3.1): provider_unreachable is a step-1 kind the router accepts, and every configured account gets a created frame — today the kind is rejected and nothing is delivered")

	for _, username := range []string{"dana", "adam"} {
		stored, err := store.ListForUser(username)
		require.NoError(t, err)
		require.Len(t, stored, 1, "%s holds the incident entry", username)
		assert.Equal(t, "provider_unreachable", stored[0].Type, "§6: the kind is the entry's type")
		assert.Equal(t, CategorySystemWide, stored[0].Category, "§6: system_wide")
		assert.Equal(t, SeverityError, stored[0].Severity, "§6: error")
		assert.Equal(t, "providers_settings", stored[0].Target.Screen,
			"§7.6: the provider kinds target providers settings")
	}

	// §6: the same provider's episode coalesces; a different provider opens
	// its own entry.
	store.Notify(Event{
		Kind: "provider_unreachable", CoalesceKey: "provider_unreachable:openrouter",
		Target: Target{Screen: "providers_settings"}, Audience: Audience{Scope: AudienceEveryone, Accounts: []string{"dana"}},
	})
	stored, err := store.ListForUser("dana")
	require.NoError(t, err)
	require.Len(t, stored, 1, "§6: provider_unreachable:<provider_id> coalesces one episode")

	groq := Event{
		Kind: "provider_unreachable", CoalesceKey: "provider_unreachable:groq",
		Target: Target{Screen: "providers_settings"}, Audience: Audience{Scope: AudienceEveryone, Accounts: []string{"dana"}},
	}
	store.Notify(groq)
	stored, err = store.ListForUser("dana")
	require.NoError(t, err)
	require.Len(t, stored, 2, "§6: a second provider opens its own entry")

	// The warning and success rows carry their catalogue severities, and the
	// resource kinds target performance settings (§7.6).
	for _, ev := range []Event{
		{Kind: "provider_rate_limited", CoalesceKey: "provider_rate:openrouter",
			Target: Target{Screen: "providers_settings"}, Audience: Audience{Scope: AudienceEveryone, Accounts: []string{"dana"}}},
		{Kind: "connection_restored", CoalesceKey: "restored:openrouter",
			Target: Target{Screen: "providers_settings"}, Audience: Audience{Scope: AudienceEveryone, Accounts: []string{"dana"}}},
		{Kind: "resources_low", CoalesceKey: "resources:disk",
			Target: Target{Screen: "performance_settings"}, Audience: Audience{Scope: AudienceEveryone, Accounts: []string{"dana"}}},
		{Kind: "concurrency_reduced", CoalesceKey: "concurrency",
			Target: Target{Screen: "performance_settings"}, Audience: Audience{Scope: AudienceEveryone, Accounts: []string{"dana"}}},
	} {
		created := store.Notify(ev)
		require.Len(t, created, 1, "kind %s: one created frame for dana (§6)", ev.Kind)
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
	assert.Equal(t, SeverityWarning, byKind["concurrency_reduced"], "§6: warning")
}

func TestL2S1Kinds_SystemWideTakesNoWorkspaceOverride(t *testing.T) {
	// §9.2 (S-L2-03; DS-PREF row 6): a workspace override for a system-wide
	// kind is refused with system_wide_kind_global_only. Control:
	// knowledge_drift, the landing-1 system-wide kind, is already refused
	// with that code. RED: the landing-2 kinds answer
	// unknown_notification_kind today (not in the catalogue).
	store := NewStore(t.TempDir())
	notifyOff := "off"
	for _, kind := range []string{"knowledge_drift", "provider_unreachable", "resources_low", "concurrency_reduced"} {
		_, err := store.UpdatePreferences("dana", PreferencesUpdate{
			BaseRevision: 0,
			Workspaces:   map[string]map[string]OverridePatch{"ws-1": {kind: {Notify: &notifyOff}}},
		}, func(string) bool { return true })
		require.Error(t, err, "kind %s", kind)
		var pe *PreferencesError
		require.True(t, errors.As(err, &pe), "kind %s: the refusal is a PreferencesError", kind)
		assert.Equal(t, CodeSystemWideGlobalOnly, pe.Code,
			"§9.2/S-L2-03: kind %s must answer system_wide_kind_global_only — today the landing-2 kinds answer unknown_notification_kind instead", kind)
	}
}
