package gateway

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"
)

func TestGatewayRateDropsCannotCoverInterleavedAcceptedInput(t *testing.T) {
	commands := make(chan string, 16)
	finishFourth := make(chan struct{})
	c := openGatewayInputClient(t, func(method string, raw map[string]json.RawMessage) (bool, string) {
		var text, kind string
		_ = json.Unmarshal(raw["text"], &text)
		_ = json.Unmarshal(raw["type"], &kind)
		switch method {
		case "Input.insertText":
			if text != "prime discrete rate window" {
				commands <- text
			}
			if text == "input-4" {
				<-finishFourth
			}
		case "Input.dispatchMouseEvent":
			commands <- kind + ":" + string(raw["deltaY"])
		}
		return false, ""
	})
	defer func() {
		select {
		case <-finishFourth:
		default:
			close(finishFourth)
		}
	}()
	nextCommand := func(want string) {
		t.Helper()
		select {
		case got := <-commands:
			require.Equal(t, want, got, "wrong browser command or duplicate input")
		case <-c.ctx.Done():
			t.Fatalf("Chrome did not receive %q", want)
		}
	}
	sendText := func(seq int) {
		t.Helper()
		c.send(t, seq, 0, fmt.Sprintf(`{"kind":"text","text":"input-%d"}`, seq))
	}

	window := time.Now()
	for seq := 1; seq <= 3; seq++ {
		sendText(seq)
		nextCommand(fmt.Sprintf("input-%d", seq))
		require.Equal(t, gatewayInputReceipt(8, seq, false), c.next(t))
	}
	// The browser's shared discrete limit is 100/s. Charge 96 real commands
	// outside the peer sequence, leaving precisely one slot after inputs 1–3.
	for range 96 {
		err := c.fixture.manager.Live().InputContext(c.ctx, "panel", "fixture-viewer", browser.LiveInput{Kind: "text", Text: "prime discrete rate window"})
		require.NoError(t, err, "rate-window fixture must admit each priming command")
	}
	sendText(4)
	nextCommand("input-4")
	sendText(5)
	// Scrolls use the separate movement budget. Different modifiers prevent
	// the two accepted steps from collapsing to a single browser command.
	c.send(t, 6, 0, `{"kind":"wheel","x":10,"y":10,"capture_width":800,"capture_height":600,"delta_y":11,"modifiers":0}`)
	c.send(t, 7, 0, `{"kind":"wheel","x":10,"y":10,"capture_width":800,"capture_height":600,"delta_y":22,"modifiers":2}`)
	sendText(8)
	require.Empty(t, c.feedback, "no receipt may overtake the still-running input 4")
	require.Empty(t, commands, "no later command may run ahead of input 4")
	close(finishFourth)
	require.Equal(t, gatewayInputReceipt(8, 4, false), c.next(t))
	require.Equal(t, gatewayInputReceipt(9, 5, true), c.next(t), "drop 5 must precede every later finished cursor")
	nextCommand("mouseWheel:11")
	nextCommand("mouseWheel:22")
	// A cumulative M1 through 7 may subsume a separate M1 through 6.
	finished := c.next(t)
	if string(finished) == string(gatewayInputReceipt(8, 6, false)) {
		finished = c.next(t)
	}
	require.Equal(t, gatewayInputReceipt(8, 7, false), finished)
	require.Equal(t, gatewayInputReceipt(9, 8, true), c.next(t), "accepted 6 and 7 separate refusals 5 and 8")
	require.Less(t, time.Since(window), time.Second, "fixture did not exercise one rate window")
	c.send(t, 9, 0, `{"kind":"wheel","x":10,"y":10,"capture_width":800,"capture_height":600,"delta_y":33}`)
	nextCommand("mouseWheel:33")
	require.Equal(t, gatewayInputReceipt(8, 9, false), c.next(t))
	require.Empty(t, commands, "refused inputs 5 and 8 must never reach Chrome")
	require.Equal(t, pion.DataChannelStateOpen, c.reliable.ReadyState())
}
