package agent

// #1931 T-02/03/04/15/16/18. Oracles: spec FR-002/007/008, DS-4.
// Model calls are the only execution double; real stop, route, stores and bus.
// GREEN and mutation proof are deferred to independent CHECK.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

const instruction1931 = "Summarise only the risks."
const answer1931 = "1931 redirected answer"

// seed1931Meta represents the spec's constructed/legacy DS-1 records by editing
// identity JSON and reopening, never by mutating a cached metadata pointer.
func seed1931Meta(t *testing.T, al *AgentLoop, kind session.UnifiedSessionType, place, peer, instance, explicitID string, created time.Time) *session.UnifiedMeta {
	t.Helper()
	store := al.GetSessionStore()
	var meta *session.UnifiedMeta
	var err error
	if kind == session.SessionTypeMain {
		meta, err = store.GetOrCreateMainSession("ws-1931", testDefaultAgentID)
	} else if kind == session.SessionTypeTask {
		// A task root needs its real origin.task_id; a bare typed session has
		// no valid lifecycle and would fail before reaching the routing claim.
		tasks := task.New(filepath.Join(t.TempDir(), "tasks"))
		tk := &task.Task{Title: "1931 task redirect", Prompt: "plan", AgentID: testDefaultAgentID,
			WorkspaceID: "default", Action: task.ActionLLM, Status: task.StatusNext, Priority: 3}
		require.NoError(t, tasks.Create(tk))
		executor := newTaskExecutor(al, tasks)
		executor.SetLifecycleStore(al.GetSessionLifecycleStore())
		id, createErr := executor.createTaskSessionSyncAs(tk, nil)
		require.NoError(t, createErr)
		meta, err = store.GetMeta(id)
	} else {
		meta, err = store.NewSession(kind, "", testDefaultAgentID)
	}
	require.NoError(t, err)
	oldID := meta.ID
	path := filepath.Join(store.BaseDir(), oldID, "meta.json")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var fields map[string]any
	require.NoError(t, json.Unmarshal(raw, &fields))
	fields["type"], fields["channel"], fields["peer_id"], fields["instance_id"] = string(kind), place, peer, instance
	if explicitID != "" {
		fields["id"] = explicitID
	}
	if !created.IsZero() {
		fields["created_at"] = created.UTC().Format(time.RFC3339Nano)
	}
	raw, err = json.Marshal(fields)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, raw, 0o600))
	id := oldID
	if explicitID != "" && explicitID != oldID {
		require.NoError(t, os.Rename(filepath.Join(store.BaseDir(), oldID), filepath.Join(store.BaseDir(), explicitID)))
		id = explicitID
	}
	cold, err := session.NewUnifiedStore(store.BaseDir())
	require.NoError(t, err)
	al.sharedSessionStore = cold
	inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok)
	inst.Sessions = cold
	t.Cleanup(func() {
		al.sharedSessionStore = store
		inst.Sessions = store
		require.NoError(t, cold.Close())
	})
	meta, err = cold.GetMeta(id)
	require.NoError(t, err)
	require.Equal(t, place, meta.Channel, "fixture must preserve the stored place before exercising routing")
	require.Equal(t, kind, meta.Type)
	return meta
}

func provider1931(t *testing.T, al *AgentLoop, answers ...string) *r1CompletionProvider {
	t.Helper()
	p := &r1CompletionProvider{answers: answers, entered: make(chan int, len(answers))}
	for range answers {
		p.release = append(p.release, make(chan struct{}))
	}
	inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok)
	inst.Provider = p
	t.Cleanup(p.openAll)
	return p
}

func start1931Turn(t *testing.T, al *AgentLoop, meta *session.UnifiedMeta, p *r1CompletionProvider, channel, chat string) <-chan error {
	t.Helper()
	wireSteerCompletionDeps(t, al)
	msg := bus.InboundMessage{Channel: channel, ChatID: chat, SessionID: meta.ID,
		Content: "Draft the full rollout plan.", Sender: bus.SenderInfo{CanonicalID: r2Owner},
		GatewayUserID: r2Owner, UserInitiated: true,
		Metadata: map[string]string{"agent_id": testDefaultAgentID}}
	if channel == "webchat" {
		require.NoError(t, al.GetSessionStore().AppendTranscriptStrict(meta.ID,
			session.TranscriptEntry{ID: "first-1931", Role: "user", Content: msg.Content, Timestamp: time.Now().UTC()}))
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := al.processMessageAsPrimaryForTest(context.Background(), msg)
		done <- err
		close(done)
	}()
	t.Cleanup(func() {
		p.openAll()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("fixture's initial turn did not join")
		}
	})
	r1AwaitProvider(t, p, 0)
	require.NotNil(t, al.activeTurnForCancel(meta.ID, CancelScope{SessionID: meta.ID, TurnOnly: true}), "SETUP: real running turn")
	return done
}

func assert1931WebContinuation(t *testing.T, al *AgentLoop, meta *session.UnifiedMeta, p *r1CompletionProvider, done <-chan error, next int) {
	t.Helper()
	err := al.RedirectSessionTurn(context.Background(), meta.ID, instruction1931, r2Owner, "web")
	require.NoError(t, err, "FR-002/008: web redirect must continue in its own web chat, not refuse a kind label")
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("FR-008: original turn was not stopped")
		}
	}
	r1AwaitProvider(t, p, next)
	req := p.Requests()[next]
	require.Equal(t, 1, stopRedirectUserCopies(req, instruction1931), "one instruction in new provider input")
	conversation := requireConversationBeforeVolatileTail(t, req)
	require.Equal(t, "user", conversation[len(conversation)-1].Role)
	require.Equal(t, instruction1931, conversation[len(conversation)-1].Content)
	p.open(next)
	stopRedirectAwaitIdle(t, al, meta.ID)
	require.Len(t, p.Requests(), next+1, "exactly one continuation provider call")
	require.Equal(t, 1, stopRedirectTranscriptCopies(t, al, meta.ID, instruction1931))
	out, ok := addrDrainOutbound(al.bus)
	require.True(t, ok, "redirected reply must be published")
	require.Equal(t, [3]string{"webchat", meta.ID, meta.ID}, [3]string{out.Channel, out.ChatID, out.SessionID})
	require.Equal(t, answer1931, out.Content)
	other, more := addrDrainOutbound(al.bus)
	require.False(t, more, "only one redirected reply: %+v", other)
}

func TestRedirect1931_MainChatFromWebContinuesInWebChat(t *testing.T) { // T-02, DS-4 1,2.
	for _, legacy := range []bool{true, false} {
		name := "fresh_main"
		if legacy {
			name = "legacy_main_label"
		}
		t.Run(name, func(t *testing.T) {
			al, _ := newSteerAL(t)
			var meta *session.UnifiedMeta
			if legacy {
				meta = seed1931Meta(t, al, session.SessionTypeMain, "main", "", "", "", time.Time{})
			} else {
				var err error
				meta, err = al.GetSessionStore().GetOrCreateMainSession("ws-1931", testDefaultAgentID)
				require.NoError(t, err)
			}
			p := provider1931(t, al, "discarded initial answer", answer1931)
			done := start1931Turn(t, al, meta, p, "webchat", meta.ID)
			assert1931WebContinuation(t, al, meta, p, done, 1)
		})
	}
}

func TestRedirect1931_KindOnlyChatsFromWebContinueInWebChat(t *testing.T) { // T-03, Scenario 3.
	for _, tc := range []struct {
		kind  session.UnifiedSessionType
		place string
	}{
		{session.SessionTypeScheduled, "scheduled"}, {session.SessionTypeScheduled, ""},
		{session.SessionTypeTask, "system"}, {session.SessionTypeTask, ""},
		{session.SessionTypeVerifier, "verifier"}, {session.SessionTypeChat, "webchat"},
	} {
		t.Run(string(tc.kind)+"_"+tc.place, func(t *testing.T) {
			al, _ := newSteerAL(t)
			meta := seed1931Meta(t, al, tc.kind, tc.place, "", "", "", time.Time{})
			p := provider1931(t, al, "discarded initial answer", answer1931)
			done := start1931Turn(t, al, meta, p, "webchat", meta.ID)
			assert1931WebContinuation(t, al, meta, p, done, 1)
		})
	}
}

func TestRedirect1931_IdleMainChatRunsOneTurnInWebChat(t *testing.T) { // T-04.
	al, _ := newSteerAL(t)
	meta, err := al.GetSessionStore().GetOrCreateMainSession("ws-1931", testDefaultAgentID)
	require.NoError(t, err)
	wireSteerCompletionDeps(t, al)
	p := provider1931(t, al, answer1931)
	assert1931WebContinuation(t, al, meta, p, nil, 0)
}

func TestRedirect1931_ConnectorChatWithoutPeerFromWebContinuesInWebChat(t *testing.T) { // T-15 replaces sanctioned R1 removal, ADR D2(b).
	al, _ := newSteerAL(t)
	meta, err := al.GetSessionStore().NewChannelSession("telegram", "telegram", "", testDefaultAgentID, "missing peer")
	require.NoError(t, err)
	p := provider1931(t, al, "discarded initial answer", answer1931)
	done := start1931Turn(t, al, meta, p, "webchat", meta.ID)
	assert1931WebContinuation(t, al, meta, p, done, 1)
}

func TestRedirect1931_ErrorsUnchanged(t *testing.T) { // T-16, DS-4 8,9 controls.
	t.Run("unknown", func(t *testing.T) {
		al, _ := newSteerAL(t)
		p := provider1931(t, al, "must not run")
		err := al.RedirectSessionTurn(context.Background(), "unknown-session-1931", instruction1931, r2Owner, "web")
		require.ErrorContains(t, err, "not found")
		require.Empty(t, p.Requests())
	})
	t.Run("empty_instruction_keeps_running", func(t *testing.T) {
		al, _ := newSteerAL(t)
		meta, err := al.GetSessionStore().GetOrCreateMainSession("ws-1931", testDefaultAgentID)
		require.NoError(t, err)
		p := provider1931(t, al, "original answer")
		done := start1931Turn(t, al, meta, p, "webchat", meta.ID)
		err = al.RedirectSessionTurn(context.Background(), meta.ID, "   ", r2Owner, "web")
		require.ErrorContains(t, err, "instruction")
		require.NotNil(t, al.activeTurnForCancel(meta.ID, CancelScope{SessionID: meta.ID, TurnOnly: true}))
		p.open(0)
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(10 * time.Second):
			t.Fatal("untouched turn did not finish")
		}
		stopRedirectAwaitIdle(t, al, meta.ID)
		require.Len(t, p.Requests(), 1)
	})
}

func TestRedirect1931_ConnectorChatFromWebViewKeepsTodaysRoute(t *testing.T) { // T-18, founder Q2 / FR-007.
	al, _ := newSteerAL(t)
	meta, err := al.GetSessionStore().NewChannelSession("telegram", "telegram", r2Chat, testDefaultAgentID, "Q2 control")
	require.NoError(t, err)
	p := provider1931(t, al, "discarded initial answer", answer1931)
	done := start1931Turn(t, al, meta, p, "telegram", r2Chat)
	require.NoError(t, al.RedirectSessionTurn(context.Background(), meta.ID, instruction1931, r2Owner, "web"))
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("connector turn was not stopped")
	}
	r1AwaitProvider(t, p, 1)
	p.open(1)
	stopRedirectAwaitIdle(t, al, meta.ID)
	require.Len(t, p.Requests(), 2)
	out, ok := addrDrainOutbound(al.bus)
	require.True(t, ok)
	require.Equal(t, [3]string{"telegram", r2Chat, meta.ID}, [3]string{out.Channel, out.ChatID, out.SessionID})
	require.Equal(t, answer1931, out.Content)
	entries, err := al.GetSessionStore().ReadTranscript(meta.ID)
	require.NoError(t, err)
	var userIndex, replyIndex = -1, -1
	copies := 0
	for i, e := range entries {
		if e.Role == "user" && e.Content == instruction1931 {
			userIndex = i
			copies++
		}
		if e.Role == "assistant" && e.Content == answer1931 {
			replyIndex = i
		}
	}
	require.Equal(t, 1, copies)
	require.Greater(t, replyIndex, userIndex, "same session transcript records user instruction then assistant reply")
	require.NotEqual(t, -1, userIndex)
	other, more := addrDrainOutbound(al.bus)
	require.False(t, more, "no extra publication: %+v", other)
	// Use a separate idle fixture for the unlanded-stop case: a completed
	// lifecycle is immutable, so stamping a running fence onto it is invalid.
	noticeAL, noticeID, _ := r2ChannelChat(t, "must not run")
	r2HoldStopFence(t, noticeAL, noticeID)
	msg, err := noticeAL.ordinaryRedirectMessage(noticeID, instruction1931, r2Owner, "web", "")
	require.NoError(t, err)
	noticeAL.continueOrdinaryAfterStop(context.Background(), msg, 30*time.Millisecond)
	notice, ok := addrDrainOutbound(noticeAL.bus)
	require.True(t, ok)
	require.Equal(t, [3]string{"telegram", r2Chat, noticeID}, [3]string{notice.Channel, notice.ChatID, notice.SessionID})
	require.True(t, strings.Contains(notice.Content, instruction1931))
}

var _ providers.LLMProvider = (*r1CompletionProvider)(nil)
