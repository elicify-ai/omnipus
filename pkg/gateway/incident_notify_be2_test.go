package gateway

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/notifications"
)

type be2Emitter struct{ got []agent.NotificationPayload }

func (e *be2Emitter) EmitNotification(p agent.NotificationPayload) { e.got = append(e.got, p) }

func be2Cfg() *config.Config {
	return &config.Config{Gateway: config.GatewayConfig{Users: []config.UserConfig{{Username: "dana"}}}}
}

func TestBE2IncidentText_Section136(t *testing.T) {
	cases := []struct {
		a           notifications.IncidentAction
		title, body string
	}{
		{notifications.IncidentAction{Kind: notifications.TypeProviderUnreachable, Provider: "OpenRouter", Reason: "connection_refused", AffectedChatCount: 2},
			"OpenRouter can't be reached: connection refused", "2 chats waiting"},
		{notifications.IncidentAction{Kind: notifications.TypeProviderUnreachable, Provider: "OpenRouter", Reason: "unknown"},
			"OpenRouter can't be reached", ""},
		{notifications.IncidentAction{Kind: notifications.TypeProviderError, Provider: "Groq", Says: "busy"},
			"Groq returned an error", `"busy"`},
		{notifications.IncidentAction{Kind: notifications.TypeProviderQuotaExhausted, Provider: "Groq"},
			"Groq: account out of credit", ""},
		{notifications.IncidentAction{Kind: notifications.TypeProviderRateLimited, Provider: "Groq", AffectedChatCount: 1},
			"Groq is limiting requests", "1 chat waiting"},
		{notifications.IncidentAction{Kind: notifications.TypeProviderConnectionsFailing, CausesOmitted: 2,
			Causes: []notifications.IncidentCause{{Provider: "OpenRouter", Reason: "dns_failure"}, {Provider: "Groq", Reason: "timed_out"}}},
			"Connections to AI providers are failing",
			"OpenRouter: its address could not be found\nGroq: it did not answer in time\nand 2 more"},
		{notifications.IncidentAction{Kind: notifications.TypeConnectionRestored, ProviderID: "groq", Provider: "Groq", Duration: 3 * time.Minute},
			"Groq reachable again", "after 3 min"},
		{notifications.IncidentAction{Kind: notifications.TypeConnectionRestored, Duration: 45 * time.Second},
			"Connections to AI providers restored", "after 45 s"},
		{notifications.IncidentAction{Kind: notifications.TypeResourcesLow, Key: notifications.DiskIncidentKey},
			"Disk space is running low", "Saving files fails until space is freed"},
		{notifications.IncidentAction{Kind: notifications.TypeResourcesLow, Key: notifications.MemoryIncidentKey},
			"Memory is running low", "Fewer agents run at once until it recovers"},
		{notifications.IncidentAction{Kind: notifications.TypeConcurrencyReduced, Limit: 2},
			"Fewer agents run at once", "Limited to 2 because memory is low"},
	}
	for _, c := range cases {
		title, body := incidentText(c.a)
		assert.Equal(t, c.title, title)
		assert.Equal(t, c.body, body)
	}
}

func TestBE2IncidentNotifier_DiskScopeAndApply(t *testing.T) {
	data := t.TempDir()
	store := notifications.NewStore(filepath.Join(data, "notifications"))
	em := &be2Emitter{}
	n := newIncidentNotifier(store, em, be2Cfg, data, newIncidentTracker())

	assert.True(t, n.countsForDisk(filepath.Join(data, "sessions", "x.json")))
	assert.False(t, n.countsForDisk(filepath.Join(data, "notifications", "u_x.json")), "§14.3: the store's own writes never count")
	assert.False(t, n.countsForDisk(filepath.Join(filepath.Dir(data), "elsewhere.json")), "outside the data folder")

	n.handleWrite(fileutil.WriteOutcome{Path: filepath.Join(data, "notifications", "u.json"), NoSpace: true})
	items, err := store.ListForUser("dana")
	require.NoError(t, err)
	assert.Empty(t, items, "an excluded no-space write opens nothing")

	n.handleWrite(fileutil.WriteOutcome{Path: filepath.Join(data, "a.json"), NoSpace: true})
	items, err = store.ListForUser("dana")
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, notifications.TypeResourcesLow, items[0].Type)
	assert.Equal(t, "Disk space is running low", items[0].Title)
	assert.Equal(t, notifications.ScreenPerformanceSettings, items[0].Target.Screen)

	n.handleWrite(fileutil.WriteOutcome{Path: filepath.Join(data, "a.json"), OK: true})
	items, err = store.ListForUser("dana")
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.NotZero(t, items[0].ResolvedAtMs, "the next successful observed write resolves it")
}

func TestBE2IncidentNotifier_SeedFromStoreResolvesOnSuccess(t *testing.T) {
	data := t.TempDir()
	store := notifications.NewStore(filepath.Join(data, "notifications"))
	first := newIncidentNotifier(store, &be2Emitter{}, be2Cfg, data, newIncidentTracker())
	first.apply(first.tracker.ProviderFailed(notifications.ProviderFailure{
		Kind: notifications.TypeProviderUnreachable, ProviderID: "openrouter", Reason: "connection_refused", ChatID: "s1",
	}))
	// A restart: a new tracker is seeded from the unresolved entry.
	second := newIncidentNotifier(store, &be2Emitter{}, be2Cfg, data, newIncidentTracker())
	second.apply(second.tracker.ProviderSucceeded("openrouter"))
	items, err := store.ListForUser("dana")
	require.NoError(t, err)
	byType := map[string]notifications.Notification{}
	for _, it := range items {
		byType[it.Type] = it
	}
	require.Contains(t, byType, notifications.TypeProviderUnreachable)
	assert.NotZero(t, byType[notifications.TypeProviderUnreachable].ResolvedAtMs)
	require.Contains(t, byType, notifications.TypeConnectionRestored)
	assert.Equal(t, "openrouter", byType[notifications.TypeConnectionRestored].ProviderID)
}
