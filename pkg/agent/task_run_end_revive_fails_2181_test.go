package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// #2181 2(b) follow-up (CHECK F2/F3, coordinator relay): a person's message
// left in an ended run's queue whose revive is refused is never swallowed.
// The refusal here is the real one a Stop still in flight gives ("session is
// stopping"); no seam forces it.
func TestTaskRunEnd2181_ReviveRefused_ErrorLoggedAndPostedToPerson(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "run-end.log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)

	// The helper's turn ignores its cancellation, so the Stop below stays in
	// flight (fence stamped, not landed) while the turn is held.
	al, provider, parentID := newSR2181Loop(t, 1, true)
	sr2181Launch(t, al, parentID)
	helper := sr2181HelperSession
	provider.awaitEntered2181(t, 1, "the helper's turn is held in its model call")
	sr2181StopHalf(t, al, parentID)
	rec, err := al.GetSessionLifecycleStore().Load(helper)
	require.NoError(t, err)
	require.True(t, lifecycleInFlightStopFence(rec), "SETUP: the Stop is in flight (stamped, not landed)")

	// A person's message accepted in the window, with a chat to answer in.
	al.steering.prependItemsScope(helper, []steeringQueueItem{{
		message: providers.Message{Role: "user", Content: "Please keep going with the report"},
		origin:  inputOrigin{gatewayUser: "mia", channel: "webchat", chatID: "chat-2181-refused"},
	}})

	te := al.taskExecutor
	if te == nil {
		te = &TaskExecutor{agentLoop: al}
	}
	te.settleRunEndInput(helper)

	var posted *bus.OutboundMessage
	deadline := time.After(5 * time.Second)
	for posted == nil {
		select {
		case m := <-al.bus.OutboundChan():
			if m.ChatID == "chat-2181-refused" {
				posted = &m
			}
		case <-deadline:
			t.Fatal("2(b): a refused revive was not posted to the person's chat")
		}
	}
	require.Equal(t, "webchat", posted.Channel, "the error goes to the person's channel")
	require.Equal(t, helper, posted.SessionID, "the error names the run's session")
	require.NotEmpty(t, strings.TrimSpace(posted.Content), "the person sees the error text")

	data, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Contains(t, string(data), "A message sent while a task run was ending could not start a new turn",
		"2(b): the refused revive is in the operator log")
	require.Equal(t, 1, provider.enteredCount(), "no model call is made for a refused revive")
}
