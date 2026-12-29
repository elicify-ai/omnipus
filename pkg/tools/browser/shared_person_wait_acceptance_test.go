package browser

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestSharedBrowserPersonPauseBoundaries(t *testing.T) {
	for _, in := range []string{"key_down", "mouse_down", "wheel", "mouse_move"} {
		t.Run(in, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := leaseTestManager(t)
				sid := m.OperatorSessionID()
				m.personActed(sid, nil, in)
				at := time.Now()
				admitted := beginWaitProbe(m, context.Background(), sid, "browser_click")
				if in == "mouse_move" {
					require.Equal(t, at, <-admitted, "movement alone must not hold the action")
					return
				}
				time.Sleep(time.Second - time.Millisecond)
				requireStillWaiting(t, admitted)
				require.Equal(t, at.Add(time.Second), <-admitted, "the quiet time is exactly one second after the last input")
			})
		})
	}

	t.Run("a later key restarts the quiet period", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			m := leaseTestManager(t)
			sid := m.OperatorSessionID()
			m.personActed(sid, nil, "key_down")
			admitted := beginWaitProbe(m, context.Background(), sid, "browser_type")
			time.Sleep(900 * time.Millisecond)
			requireStillWaiting(t, admitted)
			m.personActed(sid, nil, "key_down")
			last := time.Now()
			time.Sleep(time.Second - time.Millisecond)
			requireStillWaiting(t, admitted)
			require.Equal(t, last.Add(time.Second), <-admitted)
		})
	})

	for _, row := range []struct {
		tool string
		cap  time.Duration
	}{
		{"browser_click", 3 * time.Second},
		{"browser_open_tab", 10 * time.Second},
		{"browser_switch_tab", 10 * time.Second},
		{"browser_close_tab", 10 * time.Second},
		{"browser_navigate", 10 * time.Second},
	} {
		t.Run(row.tool+" held button cap", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := leaseTestManager(t)
				sid := m.OperatorSessionID()
				holdPersonMouse(t, m, sid)
				at := time.Now()
				admitted := beginWaitProbe(m, context.Background(), sid, row.tool)
				time.Sleep(row.cap - time.Millisecond)
				requireStillWaiting(t, admitted)
				require.Equal(t, at.Add(row.cap), <-admitted, "the held button cannot extend the cap")
			})
		})
	}

	t.Run("a genuine competing lease still defers after the person pause", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			installFakeLeaseClock(t)
			m := leaseTestManager(t)
			owner := TabOwnerWorkspace()
			sid := sessionKey(testKey, owner)
			release, ok, _ := m.acquireWrite(context.Background(), testKey, owner, "holding-agent")
			require.True(t, ok)
			defer release()
			m.personActed(sid, nil, "key_down")
			at := time.Now()
			deferred, finish := leaseWrite(context.Background(), m, testKey, owner, "waiting-agent", "browser_navigate")
			defer finish()
			require.NotNil(t, deferred, "another agent still owns the write lease")
			require.NotNil(t, deferred.Deferred)
			require.Equal(t, "browser_write_lease", deferred.Deferred.Gate)
			require.Equal(t, at.Add(time.Second), time.Now(), "Round 4 row 5 puts the person's quiet interval before checking the lease")
		})
	})

	t.Run("Stop ends the wait", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			m := leaseTestManager(t)
			sid := m.OperatorSessionID()
			holdPersonMouse(t, m, sid)
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			admitted := beginWaitProbe(m, ctx, sid, "browser_click")
			time.Sleep(200 * time.Millisecond)
			requireStillWaiting(t, admitted)
			at := time.Now()
			stop()
			require.Equal(t, at, <-admitted, "Stop does not wait out the remaining cap")
		})
	})
}

func beginWaitProbe(m *BrowserManager, ctx context.Context, sid, tool string) <-chan time.Time {
	admitted := make(chan time.Time, 1)
	go func() {
		m.waitForPerson(ctx, sid, personWait(tool))
		admitted <- time.Now()
	}()
	synctest.Wait()
	return admitted
}

func requireStillWaiting(t *testing.T, admitted <-chan time.Time) {
	t.Helper()
	synctest.Wait()
	select {
	case at := <-admitted:
		t.Fatalf("agent action admitted before the required boundary (at %s)", at)
	default:
	}
}

func holdPersonMouse(t *testing.T, m *BrowserManager, sid string) {
	t.Helper()
	// Round two registers the press before Chrome delivery; confirmation no
	// longer seeds a hold. This fixture represents a press already sent.
	ignored, _, _, err := m.Live().view(sid).prepareHeldInput(context.Background(), "panel", LiveInput{Kind: "mouse_down", Button: "left"})
	require.NoError(t, err)
	require.False(t, ignored, "the fixture must register the held press")
	m.personActed(sid, nil, "mouse_down")
}

// A settings-only call uses the ordinary cap even though it shares the
// navigate tool's name. Observe when the real tool gets past admission.
func TestNavigateSettingsOnlyDoesNotWaitTenSeconds(t *testing.T) {
	for _, row := range []struct {
		name string
		args map[string]any
	}{
		{"view", map[string]any{"view": map[string]any{"preset": "phone"}}},
		{"answers", map[string]any{"answers": []any{}}},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := leaseTestManager(t)
				sid := sessionKey(testKey, testOwner)
				// Only admission timing is under test. With an existing fake
				// target, the settings call cannot start a real Chrome allocator
				// inside the virtual-clock test after the wait ends.
				seedSharedIdentityTabs(t, m, sid, "A")
				holdPersonMouse(t, m, sid)
				ctx, stop := context.WithCancel(testsBaseAgentCtx("navigate-settings"))
				defer stop()
				done := make(chan *tools.ToolResult, 1)
				at := time.Now()
				go func() { done <- (&NavigateTool{res: newFixedResolver(m)}).Execute(ctx, row.args) }()
				synctest.Wait()
				time.Sleep(3 * time.Second)
				synctest.Wait()
				got := m.writeLeases().actionBegan(sid)
				// Clean up before asserting, including on the broken implementation.
				stop()
				<-done
				require.Equal(t, at.Add(3*time.Second), got, "setup does not change the page and must be admitted at the ordinary three-second cap")
			})
		})
	}
}
