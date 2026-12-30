package browser

import (
	"context"
	"slices"
	"testing"
)

type tabSoundNotificationRelay struct {
	RelaySession
	events *[]string
	shown  string
}

func (r *tabSoundNotificationRelay) ShowSoundOf(targetID string) {
	*r.events = append(*r.events, "sound:start")
	r.shown = targetID
	*r.events = append(*r.events, "sound:finished")
}

func TestLiveTabsNotifyOnlyAfterSwitchingSoundTarget(t *testing.T) {
	const panel = "panel"
	se := &sessionEntry{
		tabs: []*tabEntry{
			{ctx: context.Background(), id: "old-tab", targetID: "old-chrome-target"},
			{ctx: context.Background(), id: "new-tab", targetID: "new-chrome-target"},
		},
		activeIdx: 1,
	}
	var events []string
	relay := &tabSoundNotificationRelay{events: &events, shown: "old-chrome-target"}
	mgr := &BrowserManager{
		sessions: map[string]*sessionEntry{panel: se},
		captures: map[string]*CaptureSession{panel: {relay: relay}},
	}
	mgr.mu.Lock()
	tabs := snapshotTabsLocked(se)
	mgr.mu.Unlock()

	record := func(viewer string) TabsSink {
		return func(got []Tab, active int) {
			events = append(events, viewer+":start")
			if relay.shown != "new-chrome-target" {
				t.Errorf("%s published the new tab while the relay still targets %q; want new-chrome-target", viewer, relay.shown)
			}
			if !slices.Equal(got, tabs) || active != 1 {
				t.Errorf("%s got tabs=%v active=%d; want tabs=%v active=1", viewer, got, active, tabs)
			}
		}
	}
	lv := &LiveView{mgr: mgr, sessionID: panel, tabsSinks: map[string]TabsSink{
		"viewer-a": record("viewer-a"),
		"viewer-b": record("viewer-b"),
	}}
	// Use the real notification callback with an active target already present.
	// This does not start Chrome or enter the later viewport/recapture path.
	lv.onTabsChanged(tabs, se.activeIdx)

	wantPrefix := []string{"sound:start", "sound:finished"}
	if len(events) != 4 || !slices.Equal(events[:2], wantPrefix) {
		t.Fatalf("notification order = %v; want ShowSoundOf to finish before either TabsSink starts", events)
	}
	sinks := slices.Clone(events[2:])
	slices.Sort(sinks) // Viewer iteration order is deliberately unspecified.
	if !slices.Equal(sinks, []string{"viewer-a:start", "viewer-b:start"}) {
		t.Fatalf("notified viewers = %v; want each recording sink once", sinks)
	}
}
