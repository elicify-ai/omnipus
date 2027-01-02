package gateway

import (
	"encoding/json"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"
)

func TestGatewayReplacementDoesNotInheritLateInputFeedback(t *testing.T) {
	commands := make(chan string, 5)
	lateReply := make(chan struct{}, 1)
	defer close(lateReply)
	old := openGatewayInputClient(t, func(method string, raw map[string]json.RawMessage) (bool, string) {
		if method != "Input.insertText" {
			return false, ""
		}
		var text string
		_ = json.Unmarshal(raw["text"], &text)
		commands <- text
		if text == "old-pending" {
			<-lateReply // Hold Chrome's answer, not the gateway or the native channel.
		}
		return false, ""
	})
	nextCommand := func(c *gatewayInputClient, want string) {
		t.Helper()
		select {
		case got := <-commands:
			require.Equal(t, want, got, "the retired source must not replay its work")
		case <-c.ctx.Done():
			t.Fatalf("Chrome did not receive %q", want)
		}
	}
	old.send(t, 1, 0, `{"kind":"text","text":"old-finished"}`)
	nextCommand(old, "old-finished")
	require.Equal(t, gatewayInputReceiptForEpoch(8, 1, 1, false), old.next(t))
	old.send(t, 2, 0, `{"kind":"text","text":"old-pending"}`)
	nextCommand(old, "old-pending")

	// Replace only the input connection, on the same socket, attached panel,
	// and control round. Require exactly one notice before the replacement
	// answer, and let the old CDP reply arrive only after epoch 2 is ready.
	fresh := offerGatewayInputClient(t, old.fixture, 2, 2, generated.BrowserStatusFrame{
		Type: "browser_status", State: "error", SessionId: strPtr("chat"),
		Message: strPtr(cutOffSentence), OperationOnly: boolPtr(true),
	})
	require.Empty(t, fresh.fixture.conn.sendCh, "replacement must not send another notice after the answer and ready frames")
	lateReply <- struct{}{}
	fresh.send(t, 1, 0, `{"kind":"text","text":"new-first"}`)
	nextCommand(fresh, "new-first") // The CDP endpoint writes the held answer before reading this command.
	require.Equal(t, gatewayInputReceiptForEpoch(8, 2, 1, false), fresh.next(t), "new feedback must start with the replacement's own sequence 1")
	fresh.send(t, 2, 0, `{"kind":"text","text":"new-second"}`)
	nextCommand(fresh, "new-second")
	require.Equal(t, gatewayInputReceiptForEpoch(8, 2, 2, false), fresh.next(t), "old completion must not leak into replacement feedback")
	require.Empty(t, old.feedback, "a late answer must not emit a receipt for the retired connection")
	require.Empty(t, fresh.feedback, "no duplicate or late receipt may follow the new connection's own receipts")
	require.Empty(t, commands)
	require.Equal(t, pion.DataChannelStateOpen, fresh.reliable.ReadyState())
}

func TestGatewayReplacingIdleInputConnectionStaysSilent(t *testing.T) {
	old := openGatewayInputClient(t, nil)
	// No work was sent. The replacement's answer and ready frame must arrive
	// with no operation notice before or between them.
	fresh := offerGatewayInputClient(t, old.fixture, 2, 2)
	require.Empty(t, fresh.fixture.conn.sendCh, "an idle replacement must not send a notice after ready")
	require.Equal(t, pion.DataChannelStateOpen, fresh.reliable.ReadyState())
}
