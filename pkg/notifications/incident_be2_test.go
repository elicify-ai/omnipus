package notifications

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeClock is a settable clock for the §14.3 10-minute window.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time { return c.t }

func newBE2Tracker() (*IncidentTracker, *fakeClock) {
	c := &fakeClock{t: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)}
	names := map[string]string{"openrouter": "OpenRouter", "groq": "Groq"}
	return NewIncidentTracker(c.now, func(id string) string {
		if n, ok := names[id]; ok {
			return n
		}
		return id
	}), c
}

func TestBE2Incident_OpenUpdateResolveRestored(t *testing.T) {
	tr, clock := newBE2Tracker()
	a := tr.ProviderFailed(ProviderFailure{Kind: TypeProviderUnreachable, ProviderID: "openrouter", Reason: "connection_refused", ChatID: "s1"})
	require.Len(t, a, 1)
	assert.Equal(t, IncidentOpen, a[0].Op)
	assert.Equal(t, "provider_unreachable:openrouter", a[0].Key)
	assert.Equal(t, "OpenRouter", a[0].Provider, "§7.1: provider is the display name")
	assert.Equal(t, 1, a[0].AffectedChatCount)

	a = tr.ProviderFailed(ProviderFailure{Kind: TypeProviderUnreachable, ProviderID: "openrouter", Reason: "timed_out", ChatID: "s2"})
	require.Len(t, a, 1)
	assert.Equal(t, IncidentUpdate, a[0].Op)
	assert.Equal(t, 2, a[0].AffectedChatCount)
	assert.Equal(t, "timed_out", a[0].Reason, "§14.3: last reason")

	clock.t = clock.t.Add(3 * time.Minute)
	a = tr.ProviderSucceeded("openrouter")
	require.Len(t, a, 2)
	assert.Equal(t, IncidentResolve, a[0].Op)
	assert.Equal(t, IncidentRestored, a[1].Op)
	assert.Equal(t, TypeConnectionRestored, a[1].Kind)
	assert.Equal(t, "restored:openrouter", a[1].Key)
	assert.Equal(t, 3*time.Minute, a[1].Duration)

	assert.Nil(t, tr.ProviderSucceeded("openrouter"), "nothing open: no action")
}

func TestBE2Incident_ReopenWithinWindowNewEpisodeAfter(t *testing.T) {
	tr, clock := newBE2Tracker()
	tr.ProviderFailed(ProviderFailure{Kind: TypeProviderRateLimited, ProviderID: "groq", Reason: "http_status"})
	tr.ProviderSucceeded("groq")
	clock.t = clock.t.Add(IncidentReopenWindow)
	a := tr.ProviderFailed(ProviderFailure{Kind: TypeProviderRateLimited, ProviderID: "groq", Reason: "http_status"})
	require.Len(t, a, 1)
	assert.Equal(t, IncidentReopen, a[0].Op, "§14.3: within 10 min the same entry re-opens")

	tr.ProviderSucceeded("groq")
	clock.t = clock.t.Add(IncidentReopenWindow + time.Second)
	a = tr.ProviderFailed(ProviderFailure{Kind: TypeProviderRateLimited, ProviderID: "groq", Reason: "http_status"})
	require.Len(t, a, 1)
	assert.Equal(t, IncidentOpen, a[0].Op, "§14.3: after 10 min a new episode")
}

func TestBE2Incident_DerivedConnectionsFailing(t *testing.T) {
	tr, clock := newBE2Tracker()
	tr.ProviderFailed(ProviderFailure{Kind: TypeProviderUnreachable, ProviderID: "openrouter", Reason: "dns_failure"})
	clock.t = clock.t.Add(time.Second)
	a := tr.ProviderFailed(ProviderFailure{Kind: TypeProviderUnreachable, ProviderID: "groq", Reason: "connection_refused"})
	require.Len(t, a, 2)
	d := a[1]
	assert.Equal(t, IncidentOpen, d.Op)
	assert.Equal(t, TypeProviderConnectionsFailing, d.Kind)
	assert.Equal(t, []IncidentCause{{Provider: "OpenRouter", Reason: "dns_failure"}, {Provider: "Groq", Reason: "connection_refused"}}, d.Causes,
		"§7.1: earliest first; causes[].provider is the display name (FR-L2-7)")

	a = tr.ProviderSucceeded("groq")
	kinds := make([]string, 0, len(a))
	for _, x := range a {
		kinds = append(kinds, string(x.Op)+":"+x.Key)
	}
	assert.Contains(t, kinds, "resolve:provider_connections")
	assert.Contains(t, kinds, "restored:restored:provider_connections")
}

func TestBE2Incident_CausesCappedAndCounted(t *testing.T) {
	tr, clock := newBE2Tracker()
	var last []IncidentAction
	for i := 0; i < MaxListedCauses+3; i++ {
		clock.t = clock.t.Add(time.Second)
		last = tr.ProviderFailed(ProviderFailure{Kind: TypeProviderUnreachable, ProviderID: string(rune('a' + i)), Reason: "timed_out"})
	}
	require.Len(t, last, 2)
	assert.Len(t, last[1].Causes, MaxListedCauses)
	assert.Equal(t, 3, last[1].CausesOmitted)
}

func TestBE2Incident_ResourceAndSeed(t *testing.T) {
	tr, _ := newBE2Tracker()
	a := tr.ResourceChanged(ResourceDisk, true, 0)
	require.Len(t, a, 1)
	assert.Equal(t, TypeResourcesLow, a[0].Kind)
	assert.Equal(t, DiskIncidentKey, a[0].Key)
	a = tr.ResourceChanged(ResourceDisk, true, 0)
	assert.Equal(t, IncidentUpdate, a[0].Op, "§14.3: repeats update the same entry")
	a = tr.ResourceChanged(ResourceDisk, false, 0)
	require.Len(t, a, 1)
	assert.Equal(t, IncidentResolve, a[0].Op)
	assert.Empty(t, tr.ResourceChanged(ResourceDisk, false, 0))

	a = tr.MemoryChanged(MemoryState{High: true, ConcurrencyReduced: true, Limit: 2})
	require.Len(t, a, 2)
	assert.Equal(t, MemoryIncidentKey, a[0].Key)
	assert.Equal(t, ConcurrencyIncidentKey, a[1].Key)
	assert.Equal(t, 2, a[1].Limit)

	tr2, _ := newBE2Tracker()
	tr2.Seed([]OpenIncident{{Kind: TypeProviderError, CoalesceKey: "provider_error:openrouter", ProviderID: "openrouter"}})
	a = tr2.ProviderSucceeded("openrouter")
	require.NotEmpty(t, a, "§14.3: a seeded open incident resolves on the next success")
	assert.Equal(t, IncidentResolve, a[0].Op)
}

func TestBE2Incident_StoreReopenAndOpenIncidents(t *testing.T) {
	s := NewStore(t.TempDir())
	ev := Event{
		Kind: TypeProviderError, Title: "OpenRouter returned an error", CoalesceKey: "provider_error:openrouter",
		Target:   Target{Screen: ScreenProvidersSettings, ProviderID: "openrouter"},
		Audience: Audience{Scope: AudienceEveryone, Accounts: []string{"dana"}},
		Incident: &IncidentFields{ProviderID: "openrouter", Provider: "OpenRouter"},
	}
	require.Len(t, s.Notify(ev), 1)
	open, err := s.OpenIncidents()
	require.NoError(t, err)
	require.Len(t, open, 1)
	assert.Equal(t, "openrouter", open[0].ProviderID)

	require.Len(t, s.Resolve(TypeProviderError, "provider_error:openrouter"), 1)
	open, err = s.OpenIncidents()
	require.NoError(t, err)
	assert.Empty(t, open)

	d := s.Reopen(TypeProviderError, "provider_error:openrouter", "OpenRouter returned an error", `"busy"`,
		&IncidentFields{ProviderID: "openrouter", Provider: "OpenRouter"})
	require.Len(t, d, 1)
	assert.Equal(t, ChangeUpdated, d[0].Change)
	assert.Zero(t, d[0].Item.ResolvedAtMs)
	assert.False(t, d[0].Item.Read)
	w := d[0].Item.Wire()
	require.NotNil(t, w.Provider)
	assert.Equal(t, "OpenRouter", *w.Provider, "§7.1: provider on the wire is the display name")
	require.NotNil(t, w.ProviderId)
	assert.Equal(t, "openrouter", *w.ProviderId)
	require.NotNil(t, w.Target.ProviderId)
	assert.Equal(t, "openrouter", *w.Target.ProviderId, "§7.6: providers_settings carries provider_id")
	require.NotNil(t, w.Body)
	assert.Equal(t, `"busy"`, *w.Body)
}

func TestBE2Catalogue_NineteenKindsStopNoticeGone(t *testing.T) {
	require.Len(t, Catalogue(), 19)
	_, ok := LookupKind(TypeStopNotice)
	assert.False(t, ok, "§6 Removed: stop_notice is no centre kind")
	s := NewStore(t.TempDir())
	assert.Empty(t, s.Notify(Event{
		Kind: TypeStopNotice, Title: "x", Target: Target{Screen: ScreenChat, SessionID: "s"},
		Audience: Audience{Scope: AudienceUser, Owner: "dana"},
	}), "the router rejects stop_notice: nothing stored or pushed")
}
