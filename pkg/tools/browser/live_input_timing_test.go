package browser

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/stretchr/testify/require"
)

// Timing must describe the real admission and CDP boundaries, including early
// rejection. Only CDP is replaced at the process boundary; the gates and input
// state remain real. These server-local markers do not align remote clocks.
func TestLiveInputTimingStages(t *testing.T) {
	for _, failCDP := range []bool{false, true} {
		name := "success"
		if failCDP {
			name = "cdp failure"
		}
		t.Run(name, func(t *testing.T) {
			expectedError := errors.New("controlled CDP failure")
			commands := 0
			lv := newNavigateTestLiveView(t, func(context.Context, time.Duration, ...tabAction) error {
				commands++
				if failCDP {
					return expectedError
				}
				return nil
			})
			installInputTestPicture(t, lv)
			stages := []string{}
			budgets := map[string]time.Duration{}
			in := LiveInput{Kind: "text", Text: "private text", Timing: &LiveInputTimingObserver{
				Observe:       func(stage string) { stages = append(stages, stage) },
				ObserveBudget: func(stage string, remaining time.Duration) { budgets[stage] = remaining },
			}}
			err := lv.dispatchInputContext(context.Background(), "viewer", in)
			if failCDP {
				require.ErrorIs(t, err, expectedError)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, 1, commands, "measurement must not add browser round trips")
			require.Len(t, budgets, 2, "both initial and Chrome budgets must be observed even on failure")
			require.Positive(t, budgets["cdp_start"])
			require.LessOrEqual(t, budgets["cdp_start"], budgets["live_budget"])
			require.Equal(t, 3*time.Second, interactiveInputTimeout)
			require.LessOrEqual(t, budgets["live_budget"], 3*time.Second)
			require.Equal(t, []string{"live_entry", "input_gate_wait", "input_gate_acquired", "admission_done", "cdp_start", "cdp_done"}, stages)
		})
	}
	t.Run("navigation tab gate", func(t *testing.T) {
		commands := 0
		lv := newNavigateTestLiveView(t, func(context.Context, time.Duration, ...tabAction) error { commands++; return nil })
		var tabStages []string
		in := LiveInput{Kind: "reload", Timing: &LiveInputTimingObserver{Observe: func(stage string) {
			if strings.HasPrefix(stage, "tab_gate_") {
				require.Zero(t, commands, "tab admission precedes browser dispatch")
				tabStages = append(tabStages, stage)
			}
		}}}
		require.NoError(t, lv.dispatchInputContext(context.Background(), "viewer", in))
		require.Equal(t, []string{"tab_gate_wait", "tab_gate_acquired"}, tabStages)
		require.Equal(t, 1, commands)
	})
}

func TestLiveInputTimingStopsAtCanceledGate(t *testing.T) {
	commands := 0
	lv := newNavigateTestLiveView(t, func(context.Context, time.Duration, ...tabAction) error { commands++; return nil })
	release, err := lv.mgr.acquireLiveTabCommand(context.Background(), lv.sessionID)
	require.NoError(t, err)
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stages := []string{}
	in := LiveInput{Kind: "reload", Timing: &LiveInputTimingObserver{Observe: func(stage string) {
		stages = append(stages, stage)
		if stage == "tab_gate_wait" {
			cancel()
		}
	}}}
	err = lv.dispatchInputContext(ctx, "viewer", in)
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, commands)
	require.Equal(t, []string{"live_entry", "tab_gate_wait"}, stages)
}

func TestLiveInputTimingIncludesCachedPointerMapping(t *testing.T) {
	var commands []*input.DispatchMouseEventParams
	lv := newNavigateTestLiveView(t, func(_ context.Context, _ time.Duration, actions ...tabAction) error {
		for _, action := range actions {
			mouse, ok := commandParams[input.DispatchMouseEventParams](action)
			require.True(t, ok, "cached mapping adds no metrics command")
			commands = append(commands, mouse)
		}
		return nil
	})
	installInputTestPicture(t, lv)
	lv.mu.Lock()
	lv.cssViewportW, lv.cssViewportH = 800, 600
	lv.mu.Unlock()
	var stages []string
	in := LiveInput{Kind: "mouse_down", Button: "left", HasXY: true, X: 100, Y: 75, CaptureWidth: 400, CaptureHeight: 300, Timing: &LiveInputTimingObserver{Observe: func(stage string) { stages = append(stages, stage) }}}
	require.NoError(t, lv.dispatchInputContext(context.Background(), "viewer", in))
	require.Len(t, commands, 1)
	require.Equal(t, float64(200), commands[0].X)
	require.Equal(t, float64(150), commands[0].Y)
	require.Equal(t, []string{"live_entry", "input_gate_wait", "input_gate_acquired", "admission_done", "mapping_start", "mapping_done", "cdp_start", "cdp_done"}, stages)
}
