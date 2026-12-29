package gateway

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"

	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"
)

// §16.7: an older v2 client did not set bit 20. Send that packet unmodified
// through the same reliable channel as a subsequent current packet. Only the
// latter must reach the Chrome protocol edge.
func TestGatewayOldPacketRefusesOneInputAndKeepsTheChannel(t *testing.T) {
	for _, validate := range []bool{false, true} {
		t.Run(fmt.Sprintf("validate_inbound=%t", validate), func(t *testing.T) {
			commands := make(chan string, 4)
			hook := func(method string, raw map[string]json.RawMessage) (bool, string) {
				if method == "Input.insertText" {
					var text string
					_ = json.Unmarshal(raw["text"], &text)
					commands <- text
				}
				return false, ""
			}
			url, observe, discovered, queried, _ := newViewportCDPEndpointWithInput(t, false, nil, hook)
			f := newHandlerContextAtCDP(t, false, url, observe, discovered, queried)
			f.cfg.Gateway.ValidateInbound = validate
			f.state.setDedicatedInput(true)
			t.Cleanup(func() { f.state.setDedicatedInput(false) })
			c := offerGatewayInputClient(t, f, 1, 1)
			tabs, front, err := f.manager.ListTabs("panel")
			require.NoError(t, err)
			require.Len(t, tabs, 1)
			require.Zero(t, front)
			require.NotEmpty(t, tabs[front].ID)

			// The §16.8 fixed example with bit 20 and its four suffix bytes
			// removed. Text a, input epoch 1, control epoch 0, seq 1, barrier 0.
			legacy, err := hex.DecodeString("4f4249020700840b00010061000000000000f03f0000000000000000000000000000f03f0000000000000000")
			require.NoError(t, err)
			require.Len(t, legacy, 44)
			require.NoError(t, c.reliable.Send(legacy))
			require.Equal(t, gatewayInputReceipt(8, 1, false), c.next(t), "the refused packet must finish without closing this channel")
			require.Empty(t, commands, "the input that did not name a tab must not reach Chrome")

			c.send(t, 2, 0, fmt.Sprintf(`{"kind":"text","text":"b","tab_id":%q}`, tabs[front].ID))
			require.Equal(t, gatewayInputReceipt(8, 2, false), c.next(t), "the next sequential input finishes on the same channel")
			select {
			case got := <-commands:
				require.Equal(t, "b", got)
			case <-c.ctx.Done():
				t.Fatal("the next packet did not reach Chrome on the original channel")
			}
			require.Empty(t, commands, "only the one valid packet was dispatched")
			require.Equal(t, pion.DataChannelStateOpen, c.reliable.ReadyState())
		})
	}
}
