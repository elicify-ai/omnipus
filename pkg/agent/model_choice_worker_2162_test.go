package agent

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelChoice2162Row14_PersonWritingDuringTurnChangesOnlyNextTurn(t *testing.T) {
	const laterAnswer = "scope-2162-later-answer"
	entered, release := make(chan struct{}), make(chan struct{})
	p := &choiceExtPeer{reply: func(r *http.Request, marker string, n int) (string, string, string) {
		if marker == "next-after-live" {
			return laterAnswer, "", ""
		}
		if marker == "still-answering" && n == 1 {
			close(entered)
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return "", "read_file", `{"path":"choice-live-change.txt"}`
		}
		return choiceAnswer, "", ""
	}}
	f := newChoiceExtFixture(t, p)
	f.stopLoop()
	f.cfg.Providers[1].Models = append(f.cfg.Providers[1].Models, choiceY)
	// Use the large default window for both picks: the tool definitions alone
	// outgrow the small window and would evict the real read result before send.
	f.cfg.Context.ModelOverrides = nil
	f.cfg.Agents.Defaults.MaxTokens = choiceExtClamped
	f.open(t)
	root, err := workspace.EnsureWorkDir(f.home, testHarnessWorkspaceMembershipID)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, "choice-live-change.txt"), []byte(choiceProbe), 0o600))
	sid := f.chatSession(t)
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, f.store.SetMeta(sid, session.MetaPatch{WorkspaceID: &ws}))
	first := choiceChat(sid, "still-answering", choiceP2, choiceX)
	target, err := f.al.buildContinuationTarget(first)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 2*choiceWait)
	defer cancel()
	worker := newSessionWorker(target.SessionKey, f.al, func() {})
	go worker.runLoop()
	t.Cleanup(func() { worker.cancel(); <-worker.done })
	require.True(t, worker.enqueue(first))
	select {
	case <-entered:
	case <-worker.done:
		t.Fatal("worker returned before the first provider call")
	case <-ctx.Done():
		t.Fatal("first chosen turn did not reach provider")
	}
	require.True(t, worker.enqueue(choiceChat(sid, "new-choice-while-live", choiceP2, choiceY)), "worker accepted the second person's message during the gated answer")
	// The following background result must wait in this worker's inbox until
	// the original execution and its accepted human input have been handled.
	require.NoError(t, f.al.asyncNotifier.Notify(ctx, AsyncNotifyEvent{
		Channel: first.Channel, ChatID: first.ChatID, AgentID: choiceAgent,
		TranscriptSessionID: sid, SourceKind: "fixture_background_result", Content: choicePrompt("next-after-live"),
	}))
	select {
	case msg := <-f.bus.InboundChan():
		require.True(t, worker.enqueue(msg))
	case <-ctx.Done():
		t.Fatal("production notifier did not publish the later turn")
	}
	close(release)
waitForAnswer:
	for {
		select {
		case msg := <-f.bus.OutboundChan():
			if msg.Content == laterAnswer {
				break waitForAnswer
			}
		case <-ctx.Done():
			t.Fatal("the later worker turn did not finish")
		}
	}
	p.mu.Lock()
	firstCalls := append([]choiceExtCall(nil), p.calls["still-answering"]...)
	lateCalls := append([]choiceExtCall(nil), p.calls["new-choice-while-live"]...)
	nextCalls := append([]choiceExtCall(nil), p.calls["next-after-live"]...)
	p.mu.Unlock()
	require.NotEmpty(t, firstCalls)
	require.NotEmpty(t, lateCalls, "the person's new input, not just the later background result, reached a provider")
	old := choiceExtExpected(choiceP2, choiceX, choiceExtClamped)
	assert.Equal(t, old, firstCalls[0])
	for _, call := range lateCalls {
		assert.Equal(t, old.choiceRequest, call.choiceRequest, "the late text is answered on the running turn's pair")
	}
	old.FileResult = true
	var toolCalls []choiceExtCall
	for _, call := range append(firstCalls, lateCalls...) {
		if call.FileResult {
			toolCalls = append(toolCalls, call)
		}
	}
	t.Logf("first observed tool-result request: expected=%+v observed=%+v", old, toolCalls)
	if assert.NotEmpty(t, toolCalls, "real file result reached the answering turn") {
		assert.Equal(t, old, toolCalls[0], "accepting a new choice must not affect the running turn's tool continuation")
	}
	require.Len(t, nextCalls, 1, "one provider request for the next turn")
	t.Logf("next-turn pair: expected=%+v observed=%+v", choiceRequest{choiceP2, choiceY}, nextCalls[0].choiceRequest)
	assert.Equal(t, choiceRequest{choiceP2, choiceY}, nextCalls[0].choiceRequest, "the worker's next turn uses the later human selection")
	assert.Equal(t, choiceExtClamped, nextCalls[0].Limit, "the next turn's answer limit must match the configured fixture limit")
}
