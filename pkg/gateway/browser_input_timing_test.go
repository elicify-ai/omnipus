package gateway

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
)

func TestBrowserInputTimingIsOptInBoundedAndConcurrent(t *testing.T) {
	frame := generated.BrowserInputFrame{Kind: "mouse_down"}
	require.Nil(t, newBrowserInputTiming(false, nil, frame, time.Time{}), "disabled path must not access clock or counter")
	require.Nil(t, newBrowserInputTiming(true, nil, generated.BrowserInputFrame{Kind: "navigate"}, time.Time{}), "navigation is outside gesture instrumentation")
	var seq atomic.Uint64
	// The authorized diagnostic budget is 512 records, independent of the
	// implementation constant. Buffer all attempts so an overrun fails, not hangs.
	const expectedLimit = 512
	ordinals := make(chan uint64, 1024)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 64 {
				if p := newBrowserInputTiming(true, &seq, frame, time.Now()); p != nil {
					ordinals <- p.ordinal
				}
			}
		})
	}
	wg.Wait()
	close(ordinals)
	seen := map[uint64]bool{}
	for n := range ordinals {
		require.False(t, seen[n], "duplicate input ordinal")
		seen[n] = true
	}
	require.Len(t, seen, expectedLimit)
	require.Equal(t, uint64(expectedLimit), seq.Load())
	require.True(t, seen[1])
	require.True(t, seen[expectedLimit])
	require.Nil(t, newBrowserInputTiming(true, &seq, frame, time.Now()), "limit+1 must not allocate a record")
}

// The safe-integer ceiling is a wire contract, not an implementation detail:
// the boundary value is a valid counter, one past it is malformed and must
// collapse to zero exactly like any other out-of-range value.
func TestBrowserInputTimingCounterBoundaries(t *testing.T) {
	const maximum = 9007199254740991
	for _, tc := range []struct {
		name string
		in   *int
		want int
	}{
		{"missing", nil, 0},
		{"negative", payloadInt(-1), 0},
		{"zero", payloadInt(0), 0},
		{"one", payloadInt(1), 1},
		{"maximum", payloadInt(maximum), maximum},
		{"one past maximum", payloadInt(maximum + 1), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, boundedTimingCounter(tc.in))
		})
	}
}

func TestBrowserInputTimingUsesLocalOffsetsAndRedactsPayload(t *testing.T) {
	var seq atomic.Uint64
	sensitive := "private URL or typed text"
	frame := generated.BrowserInputFrame{Kind: "mouse_up", Text: &sensitive, Url: &sensitive}
	origin := time.Unix(100, 0)
	p := newBrowserInputTiming(true, &seq, frame, origin)
	require.NotNil(t, p)
	now := origin.Add(10 * time.Millisecond)
	p.now = func() time.Time { return now }
	var record map[string]any
	p.emit = func(args ...any) {
		record = make(map[string]any)
		for i := 0; i < len(args); i += 2 {
			key, ok := args[i].(string)
			require.True(t, ok)
			record[key] = args[i+1]
		}
	}
	p.mark("queue_started")
	now = origin.Add(25 * time.Millisecond)
	p.mark("cdp_start")
	now = origin.Add(37 * time.Millisecond)
	p.mark("cdp_done")
	now = origin.Add(40 * time.Millisecond)
	p.finish()
	require.Equal(t, map[string]any{"input_ordinal": uint64(1), "kind": "mouse_up", "input_epoch": 0, "control_epoch": 0, "reliable_seq": 0, "hover_seq": 0, "first_reliable_seq": 0, "last_reliable_seq": 0, "input_count": 1, "received_unix_ms": int64(100000), "stage_offsets_ms": map[string]float64{"queue_started": 10, "cdp_start": 25, "cdp_done": 37, "finished": 40}, "outcome": "not_dispatched"}, record)
	raw, err := json.Marshal(record)
	require.NoError(t, err)
	require.NotContains(t, string(raw), sensitive)
}

func TestBrowserInputTimingQueuedDiscardIsReported(t *testing.T) {
	for _, closeQueue := range []bool{false, true} {
		name := "discard"
		if closeQueue {
			name = "close"
		}
		t.Run(name, func(t *testing.T) {
			q := &browserCommandQueue{}
			var wg sync.WaitGroup
			started, release := make(chan struct{}), make(chan struct{})
			require.True(t, q.submit(&wg, browserCommand{run: func(context.Context) { close(started); <-release }}))
			<-started
			var seq atomic.Uint64
			p := newBrowserInputTiming(true, &seq, generated.BrowserInputFrame{Kind: "mouse_down"}, time.Now())
			reports := 0
			p.emit = func(...any) { reports++ }
			require.True(t, q.submit(&wg, browserCommand{run: func(context.Context) { t.Error("discarded input ran") }, onDiscard: func() { p.outcome = "queue_discarded"; p.finish() }}))
			if closeQueue {
				q.close()
			} else {
				q.discard()
			}
			close(release)
			wg.Wait()
			require.Equal(t, 1, reports)
			require.Equal(t, "queue_discarded", p.outcome)
			require.Contains(t, p.offsets, "finished")
			require.NotContains(t, p.offsets, "cdp_start")
		})
	}
}

func newChangedTabTimingFixture(t *testing.T) handlerContextFixture {
	t.Helper()
	var openingOther atomic.Bool
	url, observe, discovered, queried, _ := newViewportCDPEndpointWithTarget(t, false, nil, nil, func() string {
		if openingOther.Load() {
			return "other-timing-target"
		}
		return "verified-target"
	})
	f := newHandlerContextAtCDP(t, false, url, observe, discovered, queried)
	first, err := f.manager.SessionContext(f.original, "panel")
	require.NoError(t, err)
	frame := f.capture.FrameState()
	require.True(t, f.capture.CommitFrameBoundary(frame.Generation, frame.TargetID, 99))
	// Keep the attached view on its first tab while the manager selects a
	// genuinely different Chrome target. Only the test controls notification.
	f.manager.SetTabsChangedFunc(nil)
	openingOther.Store(true)
	second, err := f.manager.OpenTabContext(f.original, "panel")
	require.NoError(t, err)
	require.Equal(t, 1, second.Index)
	require.True(t, second.Active)
	current, err := f.manager.SessionContext(f.original, "panel")
	require.NoError(t, err)
	require.True(t, first != current, "the manager must select the other tab")
	require.NoError(t, first.Err(), "the live view's original tab must still be alive")
	return f
}

func TestBrowserInputTimingReachesLiveAdmission(t *testing.T) {
	f := newChangedTabTimingFixture(t)
	attachment := f.state.commandAttachment()
	tabs, active, err := f.manager.ListTabs(attachment.panelSessionID)
	require.NoError(t, err)
	require.Len(t, tabs, 2)
	require.Equal(t, 1, active)
	require.NotEmpty(t, tabs[0].ID)
	var seq atomic.Uint64
	p := newBrowserInputTiming(true, &seq, generated.BrowserInputFrame{Kind: "mouse_down"}, time.Now())
	// Another tab is active. Timing must reach the real live admission refusal
	// and must never invent CDP success for it.
	raw := inputWithTestTab2334(t, `{"type":"browser_input","kind":"mouse_down","button":"left","x":10,"y":10}`, tabs[0].ID)
	f.handler.handleInputContext(attachment.ctx, f.conn, f.state, attachment, "fixture-viewer", raw, p)
	require.Contains(t, p.offsets, "live_entry")
	require.NotContains(t, p.offsets, "cdp_start")
	require.Equal(t, "failed", p.outcome)
}
