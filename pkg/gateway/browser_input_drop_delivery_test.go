package gateway

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"testing"
	"time"

	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"
)

func TestGatewayDropReleasesHeldInputBeforeFreshCommands(t *testing.T) {
	for _, firstReleaseFails := range []bool{false, true} {
		t.Run(fmt.Sprintf("first release fails=%t", firstReleaseFails), func(t *testing.T) {
			commands := make(chan string, 16)
			failed := false
			c := openGatewayInputClient(t, func(method string, raw map[string]json.RawMessage) (bool, string) {
				var kind, text string
				_ = json.Unmarshal(raw["type"], &kind)
				_ = json.Unmarshal(raw["text"], &text)
				if method == "Input.insertText" {
					commands <- "text:" + text
					return text == "stall", ""
				}
				if firstReleaseFails && kind == "mouseReleased" && !failed {
					failed = true
					commands <- "failed:mouseReleased"
					return false, "fixture refused first mouse release"
				}
				commands <- kind
				return false, ""
			})
			nextCommand := func() string {
				t.Helper()
				select {
				case got := <-commands:
					return got
				case <-c.ctx.Done():
					t.Fatal("expected browser command did not reach Chrome")
					return ""
				}
			}
			c.send(t, 1, 1, `{"kind":"mouse_down","x":10,"y":10,"capture_width":800,"capture_height":600,"button":"left"}`)
			require.Equal(t, "mousePressed", nextCommand())
			require.Equal(t, gatewayInputReceipt(8, 1, false), c.next(t))
			c.send(t, 2, 2, `{"kind":"key_down","key":"Shift","code":"ShiftLeft","key_code":16}`)
			require.Equal(t, "rawKeyDown", nextCommand())
			require.Equal(t, gatewayInputReceipt(8, 2, false), c.next(t))
			started := time.Now()
			c.send(t, 3, 2, `{"kind":"text","text":"stall"}`)
			require.Equal(t, "text:stall", nextCommand())
			c.send(t, 4, 2, `{"kind":"text","text":"waiting"}`)
			require.Equal(t, gatewayInputReceipt(8, 3, false), c.next(t))
			require.GreaterOrEqual(t, time.Since(started), 3*time.Second, "gateway must not finish the unanswered input early")
			require.Equal(t, gatewayInputReceipt(9, 4, true), c.next(t))
			c.send(t, 5, 2, `{"kind":"text","text":"fresh"}`)
			want := map[string]int{"mouseReleased": 1, "keyUp": 1}
			if firstReleaseFails {
				want["failed:mouseReleased"] = 1
			}
			for range len(want) {
				got := nextCommand()
				require.Positive(t, want[got], "unexpected or repeated command before fresh input: %q", got)
				if got == "mouseReleased" && firstReleaseFails {
					require.Zero(t, want["failed:mouseReleased"], "successful release must follow the failed attempt")
				}
				want[got]--
			}
			require.Equal(t, "text:fresh", nextCommand())
			require.Equal(t, gatewayInputReceipt(8, 5, false), c.next(t))
			require.Empty(t, commands)
		})
	}
}

func TestGatewayRateRefusalDropsInputInsteadOfFinishingIt(t *testing.T) {
	commands := make(chan string, 103)
	c := openGatewayInputClient(t, func(method string, raw map[string]json.RawMessage) (bool, string) {
		switch method {
		case "Input.insertText":
			var text string
			_ = json.Unmarshal(raw["text"], &text)
			commands <- text
		case "Input.dispatchMouseEvent":
			commands <- string(raw["type"]) + ":" + string(raw["deltaY"])
		}
		return false, ""
	})
	started := time.Now()
	for seq := 1; seq <= 102; seq++ {
		c.send(t, seq, 0, fmt.Sprintf(`{"kind":"text","text":"input-%d"}`, seq))
	}
	// Use the separate wheel budget to prove that the two adjacent refusals
	// settle in one drop receipt before the next accepted input can finish.
	c.send(t, 103, 0, `{"kind":"wheel","x":10,"y":10,"capture_width":800,"capture_height":600,"delta_y":11}`)
	last := 0
	for last < 100 {
		data := c.next(t)
		require.Len(t, data, 33, "inputs within the limit must finish, not drop")
		seq := int(math.Float64frombits(binary.LittleEndian.Uint64(data[25:])))
		require.Greater(t, seq, last)
		require.LessOrEqual(t, seq, 100, "the refused input must never be reported finished")
		require.Equal(t, gatewayInputReceipt(8, seq, false), data)
		last = seq
	}
	require.Equal(t, gatewayInputReceipt(9, 102, true), c.next(t), "adjacent refusals must give exactly one drop receipt through 102")
	require.Equal(t, gatewayInputReceipt(8, 103, false), c.next(t), "the accepted scroll must finish only after the drop receipt")
	require.Less(t, time.Since(started), time.Second, "fixture did not exercise one rate window")
	for seq := 1; seq <= 100; seq++ {
		select {
		case got := <-commands:
			require.Equal(t, fmt.Sprintf("input-%d", seq), got)
		default:
			t.Fatalf("input %d finished without a Chrome command", seq)
		}
	}
	select {
	case got := <-commands:
		require.Equal(t, `"mouseWheel":11`, got, "only the scroll may reach Chrome after input 100")
	default:
		t.Fatal("accepted scroll finished without a Chrome command")
	}
	require.Empty(t, commands, "the refused inputs must not reach Chrome")
	require.Equal(t, pion.DataChannelStateOpen, c.reliable.ReadyState())
}
