package gateway

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// §16.6: the stale operation must not get as far as Chrome, but must still
// acknowledge completion so correctly addressed typing can follow at once.
func TestBrowserStaleNavigationDoesNotTouchTheNewTabOrStopItsInput(t *testing.T) {
	for _, tc := range []struct {
		kind, method, loss string
	}{
		{"navigate", "Page.navigate", "browser live: navigation canceled because the active tab changed"},
		{"navigate_back", "Page.getNavigationHistory", tabInputLossPrefix},
		{"reload", "Page.reload", tabInputLossPrefix},
		{"stop_loading", "Page.stopLoading", tabInputLossPrefix},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			var mu sync.Mutex
			var delivered []string
			hook := func(method string, params map[string]json.RawMessage) (bool, string) {
				if method == "Input.insertText" {
					var v string
					if err := json.Unmarshal(params["text"], &v); err != nil {
						return false, "acceptance fixture could not read inserted text"
					}
					mu.Lock()
					delivered = append(delivered, v)
					mu.Unlock()
				}
				return false, ""
			}
			writer, chooser, connection, a, b, hold := newBrowserTabInputPanelsForCommands(t, hook, tc.method)
			chooser.switchTo(t, b)
			// Observe a forbidden command even on the baseline where it may
			// complete without the required acknowledgement or status.
			done := make(chan struct{})
			defer close(done)
			defer hold.Release()
			go func() {
				select {
				case <-hold.Arrived(tc.method):
					hold.Release()
				case <-done:
				}
			}()
			t.Cleanup(func() {
				select {
				case <-hold.Arrived(tc.method):
					t.Errorf("stale %s reached Chrome on the other tab (%s)", tc.kind, tc.method)
				default:
				}
			})

			for i, letter := range []string{"m", "n"} {
				epoch := i + 1
				control := generated.BrowserInputFrame{Type: "browser_input", Kind: tc.kind, TabId: a, InputEpoch: payloadInt(1), ControlEpoch: &epoch}
				if tc.kind == "navigate" {
					address := "http://127.0.0.1:1/address-fixture"
					control.Url = &address
				}
				require.NoError(t, writer.ws.WriteJSON(control))
				ack, notices := readTabInputControlAck(t, writer)
				require.Equal(t, epoch, ack.ControlEpoch)
				require.Equal(t, 1, ack.InputEpoch)
				assert.True(t, ack.Ok, "a stale %s must not fail the connection's acknowledgement", tc.kind)
				assert.Len(t, notices, 1, "each stale request gets its own loss message")
				if len(notices) == 1 {
					assert.True(t, strings.Contains(notices[0], tc.loss), notices[0])
				}
				sendTabTextAfterControl(t, connection, epoch, b, letter)
			}
			mu.Lock()
			defer mu.Unlock()
			require.Equal(t, []string{"m", "n"}, delivered, "each correctly addressed letter reaches Chrome without a reconnect")
		})
	}
}

func readTabInputControlAck(t *testing.T, panel tabInputConnection) (generated.BrowserInputControlAckFrame, []string) {
	t.Helper()
	var messages []string
	raw := panel.frame(t, "browser_input_control_ack", func(frame []byte) {
		var status generated.BrowserStatusFrame
		require.NoError(t, json.Unmarshal(frame, &status))
		if status.Type == "browser_status" && status.State == "error" && status.Message != nil {
			messages = append(messages, *status.Message)
		}
	})
	var ack generated.BrowserInputControlAckFrame
	require.NoError(t, json.Unmarshal(raw, &ack))
	return ack, messages
}

func sendTabTextAfterControl(t *testing.T, connection tabInputData, epoch int, tab, text string) {
	t.Helper()
	packet, err := webrtc.EncodeInputPacket(generated.BrowserInputFrame{
		Type: "browser_input", Kind: "text", TabId: tab, Text: &text,
		InputEpoch: payloadInt(1), ControlEpoch: &epoch, ReliableSeq: payloadInt(1), GestureBarrier: payloadInt(0),
	})
	require.NoError(t, err)
	require.NoError(t, connection.reliable.Send(packet))
	want := gatewayInputReceipt(8, 1, false)
	// The second double after the 9-byte header is the control epoch.
	binary.LittleEndian.PutUint64(want[17:25], math.Float64bits(float64(epoch)))
	select {
	case msg := <-connection.feedback:
		require.False(t, msg.IsString)
		require.Equal(t, want, msg.Data, "the original input channel finishes the new epoch's first letter")
	case <-time.After(4 * time.Second):
		t.Fatal("no completion for the next letter after the stale command")
	}
}
