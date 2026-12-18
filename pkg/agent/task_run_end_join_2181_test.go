package agent

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// #2181 CHECK C2-O4: the messages left in an ended run's queue are carried
// into its one revive as one instruction, in the order they were sent,
// joined by a blank line. The person's saved rows are not stored again:
// when every message has a saved row the revive stores nothing new; when one
// has none, the revive stores the joined instruction once.

const (
	runEndJoinFirst  = "First queued message for the ended run"
	runEndJoinSecond = "Second queued message for the ended run"
	runEndJoined     = runEndJoinFirst + "\n\n" + runEndJoinSecond
)

// endedHelperForJoin returns a loop whose helper run has ended (terminal, no
// turn, closing hand-off finished) and a provider that records what the
// revived turn is shown.
func endedHelperForJoin(t *testing.T) (*AgentLoop, *runEndGateProvider) {
	t.Helper()
	al, _, parentID := newSR2181Loop(t, 0, false)
	sr2181Launch(t, al, parentID)
	helper := sr2181HelperSession
	require.Eventually(t, func() bool {
		rec, err := al.GetSessionLifecycleStore().Load(helper)
		if err != nil || !rec.Terminal() || al.getActiveTurnState(helper) != nil {
			return false
		}
		al.steering.mu.Lock()
		defer al.steering.mu.Unlock()
		return al.steering.terminalizing[normalizeSteeringScope(helper)] == nil
	}, 15*time.Second, 10*time.Millisecond, "SETUP: the helper's run ends and its closing hand-off is finished")
	gate := &runEndGateProvider{gate: make(chan struct{})}
	close(gate.gate)
	inst, ok := al.GetRegistry().GetAgent(sr2181HelperID)
	require.True(t, ok)
	inst.Provider = gate
	return al, gate
}

// saveJoinRow writes a person's row into the helper's chat, as the chat send
// does before the message reaches the queue.
func saveJoinRow(t *testing.T, al *AgentLoop, id, content string) {
	t.Helper()
	store := al.ResolveSessionStore(sr2181HelperSession)
	require.NotNil(t, store, "SETUP: the helper's chat has a store")
	require.NoError(t, store.AppendTranscriptStrict(sr2181HelperSession, session.TranscriptEntry{
		ID: id, Role: "user", Content: content, Timestamp: time.Now().UTC(),
	}), "SETUP: the person's row is saved")
}

// userRowsWith counts the helper chat's person rows whose text is exactly content.
func userRowsWith(t *testing.T, al *AgentLoop, content string) int {
	t.Helper()
	entries, err := al.GetSessionStore().ReadTranscript(sr2181HelperSession)
	require.NoError(t, err)
	n := 0
	for _, e := range entries {
		if e.Role == "user" && e.Content == content {
			n++
		}
	}
	return n
}

func settleJoinAndAwaitRevive(t *testing.T, al *AgentLoop, gate *runEndGateProvider, items []steeringQueueItem) {
	t.Helper()
	al.steering.prependItemsScope(sr2181HelperSession, items)
	te := al.taskExecutor
	if te == nil {
		te = &TaskExecutor{agentLoop: al}
	}
	te.settleRunEndInput(sr2181HelperSession)
	require.Eventually(t, func() bool { return gate.saw(runEndJoined) }, 15*time.Second, 10*time.Millisecond,
		"C2-O4: the revived turn is shown both messages as one instruction, in order, joined by a blank line")
	require.Equal(t, 1, gate.count(), "C2-O4: one revive, one model call, for both messages")
}

func TestTaskRunEnd2181_JoinedInstruction_AllRowsSaved_NothingStoredTwice(t *testing.T) {
	al, gate := endedHelperForJoin(t)
	saveJoinRow(t, al, "row-2181-join-1", runEndJoinFirst)
	saveJoinRow(t, al, "row-2181-join-2", runEndJoinSecond)
	origin := inputOrigin{gatewayUser: "mia", channel: "webchat", chatID: "chat-2181-join"}
	settleJoinAndAwaitRevive(t, al, gate, []steeringQueueItem{
		{message: providers.Message{Role: "user", Content: runEndJoinFirst}, transcriptEntryID: "row-2181-join-1", origin: origin},
		{message: providers.Message{Role: "user", Content: runEndJoinSecond}, transcriptEntryID: "row-2181-join-2", origin: origin},
	})
	require.Equal(t, 1, userRowsWith(t, al, runEndJoinFirst), "C2-O4: the first saved row is in the chat once")
	require.Equal(t, 1, userRowsWith(t, al, runEndJoinSecond), "C2-O4: the second saved row is in the chat once")
	require.Equal(t, 0, userRowsWith(t, al, runEndJoined),
		"C2-O4: with every message saved, the revive stores no extra row (the newest saved row names the instruction)")
}

func TestTaskRunEnd2181_JoinedInstruction_OneRowUnsaved_JoinedStoredOnce(t *testing.T) {
	al, gate := endedHelperForJoin(t)
	saveJoinRow(t, al, "row-2181-join-1", runEndJoinFirst)
	origin := inputOrigin{gatewayUser: "mia", channel: "webchat", chatID: "chat-2181-join"}
	settleJoinAndAwaitRevive(t, al, gate, []steeringQueueItem{
		{message: providers.Message{Role: "user", Content: runEndJoinFirst}, transcriptEntryID: "row-2181-join-1", origin: origin},
		{message: providers.Message{Role: "user", Content: runEndJoinSecond}, origin: origin},
	})
	require.Equal(t, 1, userRowsWith(t, al, runEndJoined),
		"C2-O4: with one message unsaved, the revive stores the joined instruction exactly once")
	require.Equal(t, 1, userRowsWith(t, al, runEndJoinFirst), "C2-O4: the saved row is not stored a second time on its own")
	require.Equal(t, 0, userRowsWith(t, al, runEndJoinSecond), "C2-O4: the unsaved message is stored only inside the joined row")
}
