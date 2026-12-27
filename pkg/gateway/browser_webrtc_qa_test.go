//go:build !cgo

package gateway

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The original 300 ms budget covers the in-process path from input send to
// the command arriving at the test CDP endpoint. ADR-047's Q4 spike measured
// a maximum of 88.4 ms for a real Chrome DevTools Protocol round trip.
const testInputDispatchBudget = 300 * time.Millisecond

// Exercise the real dedicated channel, binary decode, and the actual Chrome
// command payload at the CDP edge. Two distinct inputs guard against an echo
// or hard-coded delivery, with the original 300 ms dispatch threshold.
func TestWebRTCInputRoundTrip_LatencyAndPayloadIntegrity(t *testing.T) {
	type dispatched struct {
		method string
		params map[string]json.RawMessage
		at     time.Time
	}
	commands := make(chan dispatched, 4)
	c := openGatewayInputClient(t, func(method string, params map[string]json.RawMessage) (bool, string) {
		commands <- dispatched{method, params, time.Now()}
		return false, ""
	})
	for _, tc := range []struct {
		method, raw string
		want        map[string]any
	}{
		{"Input.dispatchMouseEvent", `{"kind":"mouse_down","button":"left","x":123.5,"y":19.25,"capture_width":800,"capture_height":600,"modifiers":9}`,
			map[string]any{"type": "mousePressed", "button": "left", "x": 123.5, "y": 19.25, "modifiers": float64(9)}},
		{"Input.dispatchKeyEvent", `{"kind":"key_down","key":"ArrowLeft","code":"ArrowLeft","key_code":37}`,
			map[string]any{"type": "rawKeyDown", "key": "ArrowLeft", "code": "ArrowLeft", "windowsVirtualKeyCode": float64(37)}},
	} {
		seq := 1
		if tc.method == "Input.dispatchKeyEvent" {
			seq = 2
		}
		afterSend := time.Now()
		c.send(t, seq, seq, tc.raw)
		select {
		case got := <-commands:
			require.Equal(t, tc.method, got.method)
			for key, want := range tc.want {
				var value any
				require.NoError(t, json.Unmarshal(got.params[key], &value), "CDP parameter %s", key)
				require.Equal(t, want, value, "CDP parameter %s", key)
			}
			if seq == 2 {
				require.NotContains(t, got.params, "x", "key must not reuse pointer coordinates")
			}
			require.Less(t, got.at.Sub(afterSend), testInputDispatchBudget)
		case <-c.ctx.Done():
			t.Fatal("dedicated input did not reach Chrome")
		}
		require.Equal(t, gatewayInputReceipt(8, seq, false), c.next(t))
	}
	require.Empty(t, commands)
}
