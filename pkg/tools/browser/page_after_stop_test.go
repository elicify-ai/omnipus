package browser

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/stretchr/testify/require"
)

// startedChange returns a page change that Chrome has announced and started.
func startedChange(ctx context.Context) *pageChange {
	p := &pageChange{ctx: ctx, main: "tab"}
	p.begin()
	p.event(&page.EventFrameStartedNavigating{FrameID: "tab"})
	return p
}

// After "stopped loading" the wait goes on for the page that Chrome reports just
// after it, and ends with that page.
func TestPageAfterStop_ThePageThatComesJustAfterIsWaitedFor(t *testing.T) {
	p := startedChange(t.Context())
	p.event(&page.EventFrameStoppedLoading{FrameID: "tab"})
	require.NotNil(t, p.underWay(), "the page can still come")
	p.event(&page.EventFrameNavigated{Frame: &cdp.Frame{ID: "tab"}})
	require.Nil(t, p.underWay(), "the page is there")
	require.True(t, p.hasLeft())
}

func TestPageAfterStop_WithoutAPageTheWaitEnds(t *testing.T) {
	p := startedChange(t.Context())
	p.event(&page.EventFrameStoppedLoading{FrameID: "tab"})
	began := time.Now()
	require.False(t, p.wait(), "no page is missing")
	require.Less(t, time.Since(began), time.Second)
	require.False(t, p.hasLeft())
}

// The stop of one change doesn't end the next one.
func TestPageAfterStop_AnotherChangeIsNotEnded(t *testing.T) {
	for name, between := range map[string]func(*pageChange){
		"the page came":   func(p *pageChange) { p.event(&page.EventFrameNavigated{Frame: &cdp.Frame{ID: "tab"}}) },
		"it came without": func(*pageChange) {},
	} {
		t.Run(name, func(t *testing.T) {
			p := startedChange(t.Context())
			p.event(&page.EventFrameStoppedLoading{FrameID: "tab"})
			between(p)
			p.begin()
			time.Sleep(pageAfterStop + 300*time.Millisecond)
			require.NotNil(t, p.underWay(), "the next change is still under way")
		})
	}
}

// A Stop, and a tab that goes away, end the wait at once.
func TestPageAfterStop_AStopEndsTheWaitAtOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	p := startedChange(ctx)
	p.event(&page.EventFrameStoppedLoading{FrameID: "tab"})
	cancel()
	began := time.Now()
	require.True(t, p.wait(), "the page is missing")
	require.Less(t, time.Since(began), pageAfterStop/2)
}
