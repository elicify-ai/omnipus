package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// #2181 CHECK C2-O3: two person messages from two different chats are left
// in an ended run's queue and their one revive is refused. Each chat gets
// the error once: none is swallowed, none is sent twice. The refusal is the
// real one a Stop still in flight gives ("session is stopping"), as in
// TestTaskRunEnd2181_ReviveRefused_ErrorLoggedAndPostedToPerson.
func TestTaskRunEnd2181_ReviveRefused_TwoChats_OneErrorInEachChat(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "run-end.log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)

	al, provider, parentID := newSR2181Loop(t, 1, true)
	sr2181Launch(t, al, parentID)
	helper := sr2181HelperSession
	provider.awaitEntered2181(t, 1, "the helper's turn is held in its model call")
	sr2181StopHalf(t, al, parentID)
	rec, err := al.GetSessionLifecycleStore().Load(helper)
	require.NoError(t, err)
	require.True(t, lifecycleInFlightStopFence(rec), "SETUP: the Stop is in flight (stamped, not landed)")

	const chatA, chatB = "chat-2181-refused-a", "chat-2181-refused-b"
	al.steering.prependItemsScope(helper, []steeringQueueItem{
		{
			message: providers.Message{Role: "user", Content: "First message, from the web chat"},
			origin:  inputOrigin{gatewayUser: "mia", channel: "webchat", chatID: chatA},
		},
		{
			message: providers.Message{Role: "user", Content: "Second message, from another chat"},
			origin:  inputOrigin{gatewayUser: "mia", channel: "telegram", chatID: chatB},
		},
	})

	te := al.taskExecutor
	if te == nil {
		te = &TaskExecutor{agentLoop: al}
	}
	te.settleRunEndInput(helper)

	// Collect every message posted to either chat: until both have one, then
	// for a further quiet second, so a second copy to one chat is counted.
	posted := map[string]int{}
	channels := map[string]string{}
	deadline := time.After(5 * time.Second)
	for posted[chatA] == 0 || posted[chatB] == 0 {
		select {
		case m := <-al.bus.OutboundChan():
			if m.ChatID == chatA || m.ChatID == chatB {
				posted[m.ChatID]++
				channels[m.ChatID] = m.Channel
				require.Equal(t, helper, m.SessionID, "the error names the run's session")
				require.NotEmpty(t, strings.TrimSpace(m.Content), "the person sees the error text")
			}
		case <-deadline:
			t.Fatalf("C2-O3: a refused revive must reach each chat once (errors posted per chat: %v)", posted)
		}
	}
	quiet := time.After(time.Second)
	for done := false; !done; {
		select {
		case m := <-al.bus.OutboundChan():
			if m.ChatID == chatA || m.ChatID == chatB {
				posted[m.ChatID]++
			}
		case <-quiet:
			done = true
		}
	}
	require.Equal(t, 1, posted[chatA], "C2-O3: the first chat gets the error exactly once")
	require.Equal(t, 1, posted[chatB], "C2-O3: the second chat gets the error exactly once")
	require.Equal(t, "webchat", channels[chatA], "the first error goes to the first message's channel")
	require.Equal(t, "telegram", channels[chatB], "the second error goes to the second message's channel")

	data, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Equal(t, 2, strings.Count(string(data), "A message sent while a task run was ending could not start a new turn"),
		"C2-O3: the refused revive is in the operator log once per message")
	require.Equal(t, 1, provider.enteredCount(), "no model call is made for a refused revive")
}
