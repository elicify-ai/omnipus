package gateway

import (
	"encoding/json"
	"fmt"
	"testing"

	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"
)

func TestGatewayFinishesInputAfterPageRefusesOneCommand(t *testing.T) {
	commands := make(chan string, 4)
	c := openGatewayInputClient(t, func(method string, raw map[string]json.RawMessage) (bool, string) {
		if method != "Input.insertText" {
			return false, ""
		}
		var text string
		_ = json.Unmarshal(raw["text"], &text)
		commands <- text
		if text == "input-2" {
			return false, "fixture page refused input 2"
		}
		return false, ""
	})
	for seq := 1; seq <= 3; seq++ {
		want := fmt.Sprintf("input-%d", seq)
		c.send(t, seq, 0, fmt.Sprintf(`{"kind":"text","text":%q}`, want))
		select {
		case got := <-commands:
			require.Equal(t, want, got, "commands run exactly once and in order")
		case <-c.ctx.Done():
			t.Fatalf("Chrome did not receive %q", want)
		}
		require.Equal(t, gatewayInputReceipt(8, seq, false), c.next(t), "even an ordinary page refusal must finish without a drop receipt")
	}
	require.Empty(t, commands)
	require.Equal(t, pion.DataChannelStateOpen, c.reliable.ReadyState())
}
