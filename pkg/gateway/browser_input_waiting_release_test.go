package gateway

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestGatewayWaitingExpiryReleasesHeldButtonAfterRunningInput(t *testing.T) {
	commands := make(chan string, 8)
	first, second := make(chan struct{}, 1), make(chan struct{}, 1)
	defer close(first)
	defer close(second)
	c := openGatewayInputClient(t, func(method string, raw map[string]json.RawMessage) (bool, string) {
		var value string
		if method == "Input.insertText" {
			_ = json.Unmarshal(raw["text"], &value)
		} else {
			_ = json.Unmarshal(raw["type"], &value)
		}
		commands <- value
		switch value {
		case "mousePressed":
			<-first
		case "running":
			<-second
		}
		return false, ""
	})
	next := func(want string) {
		t.Helper()
		select {
		case got := <-commands:
			require.Equal(t, want, got)
		case <-c.ctx.Done():
			t.Fatalf("browser did not receive %q", want)
		}
	}
	c.send(t, 1, 1, `{"kind":"mouse_down","x":10,"y":10,"capture_width":800,"capture_height":600,"button":"left"}`)
	next("mousePressed")
	c.send(t, 2, 1, `{"kind":"text","text":"running"}`)
	c.send(t, 3, 1, `{"kind":"text","text":"waiting"}`)
	sentWaiting := time.Now()
	// Use real time only to stagger receipt on native channels. The exact
	// queue boundary is exercised separately with a controlled clock.
	select {
	case <-time.After(time.Until(sentWaiting.Add(1500 * time.Millisecond))):
	case <-c.ctx.Done():
		t.Fatal("connection closed before the first input could finish")
	}
	earliestActiveStart := time.Now()
	first <- struct{}{}
	next("running")
	require.Equal(t, gatewayInputReceipt(8, 1, false), c.next(t))
	select {
	case <-time.After(time.Until(sentWaiting.Add(3*time.Second + 100*time.Millisecond))):
	case msg := <-c.feedback:
		t.Fatalf("waiting expiry published feedback while input 2 was still running: %x", msg.Data)
	case <-c.ctx.Done():
		t.Fatal("connection closed while the waiting input expired")
	}
	require.Empty(t, commands, "release must not run ahead of the younger running input")
	c.send(t, 4, 1, `{"kind":"text","text":"fresh"}`)
	// The running input cannot start before the first answer was released.
	// It keeps about 1.4 s after the 3.1 s check, even on a busy runner.
	require.GreaterOrEqual(t, time.Until(earliestActiveStart.Add(3*time.Second)), time.Second,
		"fixture must still be clearly before the running input's own 3 s cutoff")
	second <- struct{}{}
	require.Equal(t, gatewayInputReceipt(8, 2, false), c.next(t))
	require.Equal(t, gatewayInputReceipt(9, 3, true), c.next(t))
	next("mouseReleased")
	next("fresh")
	require.Equal(t, gatewayInputReceipt(8, 4, false), c.next(t))
	require.Empty(t, commands)
}
