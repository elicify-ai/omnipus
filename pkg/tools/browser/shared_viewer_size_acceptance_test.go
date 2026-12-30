package browser

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSharedViewerResizeIgnoresAnOlderRepeatAfterTheNewResize(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const sid = "s1"
		older, newer := [2]int{800, 600}, [2]int{900, 700}
		var commands [][2]int
		var physical [2]int
		inFlight, release := make(chan struct{}), make(chan struct{})
		registry, view := newViewportTestLiveView(func(_ context.Context, _ time.Duration, actions ...tabAction) error {
			switch a := actions[0].(type) {
			case windowBoundsAction:
				want := [2]int{a.width, a.height}
				if want == newer {
					close(inFlight)
					<-release
				}
				physical = want
				commands = append(commands, physical)
			case layoutMetricsAction:
				*a.w, *a.h = int64(physical[0]), int64(physical[1])
			}
			return nil
		})
		// Keep the actual manager's target admission. Only the commands at
		// the Chrome edge are simulated, not the resize ordering mechanism.
		m := newTestManagerWithFakeTabs(t)
		seedSharedIdentityTabs(t, m, sid, "viewport")
		registry.mgr = m
		view.mgr = m
		view.tabCtx = m.sessions[sid].active().ctx
		view.viewers["first"] = struct{}{}
		view.viewers["second"] = struct{}{}
		resize := func(who string, size [2]int) (bool, error) {
			return registry.SetViewerSizeContext(context.Background(), sid, who, size[0], size[1], 1)
		}
		applied, err := resize("first", older)
		require.NoError(t, err)
		require.True(t, applied)
		require.Equal(t, [][2]int{older}, commands, "the first viewer's original resize really reached Chrome")

		type receipt struct {
			applied bool
			err     error
		}
		second, stale := make(chan receipt, 1), make(chan receipt, 1)
		go func() {
			applied, err := resize("second", newer)
			second <- receipt{applied, err}
		}()
		synctest.Wait()
		select {
		case <-inFlight:
		default:
			close(release)
			t.Fatal("the newer resize did not reach browser admission")
		}
		repeat := &resizeCallerProbe{Context: context.Background(), entered: make(chan struct{})}
		go func() {
			applied, err := registry.SetViewerSizeContext(repeat, sid, "first", older[0], older[1], 1)
			stale <- receipt{applied, err}
		}()
		// Give the repeat to the real viewport admission path while the newer
		// command is held at the Chrome edge. Waiting for all goroutines to
		// block here would itself deadlock if the repeat queues on a mutex.
		select {
		case <-repeat.entered:
		case got := <-stale:
			close(release)
			<-second
			t.Fatalf("repeat did not reach viewport admission: applied=%v, err=%v", got.applied, got.err)
		}
		close(release)
		gotNew, gotStale := <-second, <-stale
		require.NoError(t, gotNew.err)
		require.True(t, gotNew.applied, "the other viewer's new resize must be applied")
		require.NoError(t, gotStale.err)
		assert.False(t, gotStale.applied, "the repeated old size is not a new resize")
		assert.Equal(t, [][2]int{older, newer}, commands, "Chrome must never receive the stale repeat")
		w, h, verified := registry.CSSViewport(sid)
		assert.True(t, verified)
		assert.Equal(t, newer, [2]int{w, h}, "the measured size must stay on the last actual change")
	})
}

// resizeCallerProbe observes the caller-budget lookup without changing it.
type resizeCallerProbe struct {
	context.Context
	entered chan struct{}
	once    sync.Once
}

func (p *resizeCallerProbe) Deadline() (time.Time, bool) {
	p.once.Do(func() { close(p.entered) })
	return p.Context.Deadline()
}
