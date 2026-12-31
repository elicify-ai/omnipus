package agent

// B5 (#2486): different chats changing one object keep the state valid or
// return a normal conflict. Each kind (task, plan, agent, settings, chat,
// note, memory) is driven through two actual chats on the real loop and its
// real store/tools. Every outcome must be either a success whose value is
// read back from the stored object, or — only for the kinds whose store
// defines one — the defined conflict error. An arbitrary failure is never a
// normal conflict.
// Spec: docs/internal/specs/2486-tool-calls-together.md, BDD row B5.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
)

type togetherChatCall struct {
	UserMessage string
	CallID      string
	ToolName    string
	ArgsJSON    string
	NoTool      bool
	ReplyText   string
}

type togetherChatProvider struct {
	mu      sync.Mutex
	calls   []togetherChatCall
	byKey   map[string]togetherChatCall
	keys    []string
	arrived map[string]bool
	count   int
	both    chan struct{}
}

func newTogetherChatProvider(calls ...togetherChatCall) *togetherChatProvider {
	p := &togetherChatProvider{
		calls:   append([]togetherChatCall(nil), calls...),
		byKey:   make(map[string]togetherChatCall, len(calls)),
		arrived: make(map[string]bool, len(calls)),
		both:    make(chan struct{}),
	}
	for _, c := range calls {
		p.byKey[c.UserMessage] = c
		p.keys = append(p.keys, c.UserMessage)
	}
	return p
}

func (p *togetherChatProvider) match(messages []providers.Message) (string, togetherChatCall, bool) {
	for _, m := range messages {
		if m.Role != "user" {
			continue
		}
		for _, key := range p.keys {
			if strings.Contains(m.Content, key) {
				return key, p.byKey[key], true
			}
		}
	}
	return "", togetherChatCall{}, false
}

func (p *togetherChatProvider) Chat(
	ctx context.Context,
	messages []providers.Message,
	_ []providers.ToolDefinition,
	_ string,
	_ map[string]any,
) (*providers.LLMResponse, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}
	p.mu.Lock()
	key, call, ok := p.match(messages)
	if !ok {
		expected := append([]string(nil), p.keys...)
		p.mu.Unlock()
		return nil, fmt.Errorf("together chat provider: no scripted chat matched this request; expected one of %q", expected)
	}
	if !p.arrived[key] {
		p.arrived[key] = true
		p.count++
		if p.count == len(p.byKey) {
			close(p.both)
		}
		wait := p.both
		p.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(20 * time.Second):
			return nil, fmt.Errorf("together chat provider: chat %q waited 20s for the other chat to start", key)
		}
	} else {
		p.mu.Unlock()
	}
	if call.NoTool {
		reply := call.ReplyText
		if reply == "" {
			reply = "done"
		}
		return &providers.LLMResponse{Content: reply}, nil
	}
	for _, m := range messages {
		if m.Role == "tool" && m.ToolCallID == call.CallID {
			reply := call.ReplyText
			if reply == "" {
				reply = "done"
			}
			return &providers.LLMResponse{Content: reply}, nil
		}
	}
	fc := providers.FunctionCall{Name: call.ToolName, Arguments: call.ArgsJSON}
	return &providers.LLMResponse{
		Content: "",
		ToolCalls: []providers.ToolCall{{
			ID: call.CallID, Type: "function", Name: call.ToolName, Function: &fc,
		}},
	}, nil
}

func (p *togetherChatProvider) GetDefaultModel() string { return "scripted-model" }

// togetherStartObjectChat starts one actual chat turn on the real loop with
// its own transcript session bound to the test workspace. Its cleanup joins
// the worker with a bound and reports a stall.
func togetherStartObjectChat(t *testing.T, al *AgentLoop, ctx context.Context, userMessage string) *togetherTurn {
	t.Helper()
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "SETUP: the test agent must be registered")
	store := al.GetSessionStore()
	require.NotNil(t, store, "SETUP: the loop must have its shared session store")
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err, "SETUP: create the chat session")
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, store.SetMeta(meta.ID, session.MetaPatch{WorkspaceID: &ws}),
		"SETUP: bind the chat to the test workspace")
	_, err = workspace.EnsureWorkDir(omnipusHome(), ws)
	require.NoError(t, err, "SETUP: prepare the workspace work dir")
	run := &togetherTurn{al: al, inst: inst, store: store, sid: meta.ID, done: make(chan struct{})}
	go func() {
		defer close(run.done)
		run.resp, run.err = al.runAgentLoop(ctx, inst, processOptions{
			SessionKey:          "together-" + meta.ID,
			Channel:             "webchat",
			ChatID:              meta.ID,
			WorkspaceID:         ws,
			UserMessage:         userMessage,
			DefaultResponse:     defaultResponse,
			TranscriptSessionID: meta.ID,
			TranscriptStore:     store,
		})
	}()
	t.Cleanup(func() {
		select {
		case <-run.done:
			return
		default:
		}
		select {
		case <-run.done:
		case <-time.After(10 * time.Second):
			t.Errorf("chat worker %q (session %s) did not finish within 10s of cleanup", userMessage, meta.ID)
		}
	})
	return run
}

// togetherRunObjectChats starts all scripted chats on the loop, waits for
// each with one bounded deadline, and returns the event snapshot.
func togetherRunObjectChats(
	t *testing.T,
	al *AgentLoop,
	calls ...togetherChatCall,
) ([]togetherEvent, map[string]*togetherTurn) {
	t.Helper()
	events := newTogetherEventLog(t, al, nil)
	ctx, cancel := context.WithCancel(context.Background())
	turns := make(map[string]*togetherTurn, len(calls))
	for _, c := range calls {
		turns[c.UserMessage] = togetherStartObjectChat(t, al, ctx, c.UserMessage)
	}
	// Registered after the per-turn join cleanups: cancels the harness context
	// before either worker join runs.
	t.Cleanup(cancel)
	deadline := time.Now().Add(30 * time.Second)
	for _, c := range calls {
		turn := turns[c.UserMessage]
		remaining := time.Until(deadline)
		if remaining <= 0 {
			remaining = time.Millisecond
		}
		select {
		case <-turn.done:
		case <-time.After(remaining):
			cancel()
			t.Fatalf("chat worker %q (session %s) did not finish within the bounded 30s wait", c.UserMessage, turn.sid)
		}
		require.NoError(t, turn.err, "chat %q must finish without a turn error", c.UserMessage)
	}
	return events.snapshot(), turns
}

func togetherObjectEnd(t *testing.T, snapshot []togetherEvent, callID string) togetherEvent {
	t.Helper()
	end, ok := togetherEndEvent(snapshot, callID)
	require.True(t, ok, "chat call %s must produce one end event; events: %s", callID, togetherEventsString(snapshot))
	return end
}

// togetherDefinedObjectConflict names the only conflict errors the stores
// define. Every other error text is an arbitrary failure, never a normal
// conflict.
func togetherDefinedObjectConflict(kind, text string) bool {
	lower := strings.ToLower(text)
	switch kind {
	case "agent":
		return strings.Contains(lower, "revision conflict") || strings.Contains(lower, "revision_conflict")
	case "note":
		return strings.Contains(lower, "note already exists") ||
			strings.Contains(lower, "already exists") ||
			strings.Contains(lower, "version conflict") ||
			strings.Contains(lower, "knowledge_version_conflict")
	default:
		return false
	}
}

// togetherObjectOutcomes classifies every chat call as a success or a defined
// conflict for this kind, and fails on any arbitrary error.
func togetherObjectOutcomes(t *testing.T, kind string, snapshot []togetherEvent, callIDs []string) map[string]bool {
	t.Helper()
	successes := make(map[string]bool, len(callIDs))
	for _, id := range callIDs {
		end := togetherObjectEnd(t, snapshot, id)
		if !end.isError {
			successes[id] = true
			continue
		}
		if !togetherDefinedObjectConflict(kind, end.result) {
			t.Fatalf("%s: chat call %s failed with an error that is not a defined %s conflict: %s", kind, id, kind, end.result)
		}
	}
	require.NotEmpty(t, successes, "%s: at least one chat change must succeed", kind)
	return successes
}

// TestToolCallsTogether_OwnObjectConcurrentChanges covers B5.
func TestToolCallsTogether_OwnObjectConcurrentChanges(t *testing.T) {
	t.Run("task", func(t *testing.T) {
		calls := []togetherChatCall{
			{UserMessage: "t2486-chat-A task change", CallID: "task-a", ToolName: "update_task",
				ArgsJSON: `{"task_id":"together-task-2486","description":"updated-by-chat-A-2486"}`, ReplyText: "done A"},
			{UserMessage: "t2486-chat-B task change", CallID: "task-b", ToolName: "update_task",
				ArgsJSON: `{"task_id":"together-task-2486","description":"updated-by-chat-B-2486"}`, ReplyText: "done B"},
		}
		provider := newTogetherChatProvider(calls...)
		al, home := togetherHomeLoop(t, provider)
		store := task.New(filepath.Join(home, "tasks"))
		require.NoError(t, store.Create(&task.Task{
			ID: "together-task-2486", Title: "Task 2486", Description: "base description 2486",
			WorkspaceID: testHarnessWorkspaceMembershipID, AgentID: "mia",
		}))
		allowToolsForAllAgents(t, al, "update_task")
		snapshot, _ := togetherRunObjectChats(t, al, calls...)
		successes := togetherObjectOutcomes(t, "task", snapshot, []string{"task-a", "task-b"})
		got, err := store.Get("together-task-2486")
		require.NoError(t, err, "the task must stay readable after two chats changed it")
		assert.Equal(t, "Task 2486", got.Title, "unchanged task fields must survive")
		assert.Equal(t, testHarnessWorkspaceMembershipID, got.WorkspaceID, "the task workspace must survive")
		values := map[string]string{"task-a": "updated-by-chat-A-2486", "task-b": "updated-by-chat-B-2486"}
		matched := false
		for id := range successes {
			if got.Description == values[id] {
				matched = true
			}
		}
		assert.True(t, matched, "the saved task description %q must match a successful chat write; successes: %v", got.Description, successes)
	})

	t.Run("plan", func(t *testing.T) {
		calls := []togetherChatCall{
			{UserMessage: "t2486-chat-A plan change", CallID: "plan-a", ToolName: "update_plan",
				ArgsJSON: `{"plan_id":"together-plan-2486","objective":"objective-by-chat-A-2486"}`, ReplyText: "done A"},
			{UserMessage: "t2486-chat-B plan change", CallID: "plan-b", ToolName: "update_plan",
				ArgsJSON: `{"plan_id":"together-plan-2486","objective":"objective-by-chat-B-2486"}`, ReplyText: "done B"},
		}
		provider := newTogetherChatProvider(calls...)
		al, home := togetherHomeLoop(t, provider)
		store := plan.New(filepath.Join(home, "plans"))
		require.NoError(t, store.Create(&plan.Plan{
			ID: "together-plan-2486", Title: "Plan 2486", Objective: "base objective 2486",
			WorkspaceID: testHarnessWorkspaceMembershipID, OwnerAgentID: "mia", CreatedBy: "mia",
			CreatedByKind: plan.CreatedByKindAgent,
		}))
		al.SetPlanStore(store)
		allowToolsForAllAgents(t, al, "update_plan")
		snapshot, _ := togetherRunObjectChats(t, al, calls...)
		successes := togetherObjectOutcomes(t, "plan", snapshot, []string{"plan-a", "plan-b"})
		got, err := store.Get("together-plan-2486")
		require.NoError(t, err, "the plan must stay readable after two chats changed it")
		assert.Equal(t, "Plan 2486", got.Title, "unchanged plan fields must survive")
		assert.Equal(t, "mia", got.OwnerAgentID, "the plan owner must survive")
		values := map[string]string{"plan-a": "objective-by-chat-A-2486", "plan-b": "objective-by-chat-B-2486"}
		matched := false
		for id := range successes {
			if got.Objective == values[id] {
				matched = true
			}
		}
		assert.True(t, matched, "the saved plan objective %q must match a successful chat write; successes: %v", got.Objective, successes)
	})

	t.Run("agent", func(t *testing.T) {
		target := "together-agent-2486"
		home := t.TempDir()
		agentStore := agentstore.New(home)
		_, err := agentStore.CreateState(target, &config.AgentConfig{
			ID: target, Name: "Base Agent 2486", Type: "Main",
		}, "base soul 2486")
		require.NoError(t, err, "SETUP: create the target agent record")
		revision, err := agentStore.PeekRevision(target)
		require.NoError(t, err, "SETUP: read the target agent revision")
		argsA, err := json.Marshal(map[string]any{"id": target, "revision": revision, "name": "Agent A 2486"})
		require.NoError(t, err)
		argsB, err := json.Marshal(map[string]any{"id": target, "revision": revision, "name": "Agent B 2486"})
		require.NoError(t, err)
		calls := []togetherChatCall{
			{UserMessage: "t2486-chat-A agent change", CallID: "agent-a", ToolName: "update_agent",
				ArgsJSON: string(argsA), ReplyText: "done A"},
			{UserMessage: "t2486-chat-B agent change", CallID: "agent-b", ToolName: "update_agent",
				ArgsJSON: string(argsB), ReplyText: "done B"},
		}
		provider := newTogetherChatProvider(calls...)
		al, loopHome := togetherHomeLoopAt(t, home, provider)
		require.Equal(t, home, loopHome)
		configPath := filepath.Join(home, "config.json")
		require.NoError(t, cfgfile.Save(configPath, al.GetConfig()), "SETUP: save the config file")
		deps := &systools.Deps{
			Home: home, ConfigPath: configPath,
			GetCfg: al.GetConfig, MutateConfig: al.MutateConfig,
			UpdateConfigLocked: cfgfile.UpdateLocked(configPath, al.GetConfig),
		}
		inst, ok := al.GetRegistry().GetAgent("mia")
		require.True(t, ok)
		inst.Tools.RegisterReplacing(systools.NewAgentUpdateTool(deps))
		allowToolsForAllAgents(t, al, "update_agent")
		snapshot, _ := togetherRunObjectChats(t, al, calls...)
		successes := togetherObjectOutcomes(t, "agent", snapshot, []string{"agent-a", "agent-b"})
		found, err := agentStore.Get(target)
		require.NoError(t, err, "the agent record must stay readable after two chats changed it")
		assert.Equal(t, target, found.ID, "the agent identity must survive")
		assert.Equal(t, "Main", string(found.Type), "the agent type must survive")
		values := map[string]string{"agent-a": "Agent A 2486", "agent-b": "Agent B 2486"}
		matched := false
		for id := range successes {
			if found.Name == values[id] {
				matched = true
			}
		}
		assert.True(t, matched, "the saved agent name %q must match a successful chat write; successes: %v", found.Name, successes)
	})

	t.Run("settings", func(t *testing.T) {
		calls := []togetherChatCall{
			{UserMessage: "t2486-chat-A settings change", CallID: "settings-a", ToolName: "set_config",
				ArgsJSON: `{"key":"gateway.port","value":5001}`, ReplyText: "done A"},
			{UserMessage: "t2486-chat-B settings change", CallID: "settings-b", ToolName: "set_config",
				ArgsJSON: `{"key":"gateway.port","value":5002}`, ReplyText: "done B"},
		}
		provider := newTogetherChatProvider(calls...)
		al, home := togetherHomeLoop(t, provider)
		require.NoError(t, al.MutateConfig(func(c *config.Config) error {
			c.Gateway.Port = 5000
			c.Gateway.Host = "127.0.0.1"
			return nil
		}), "SETUP: seed the live config")
		configPath := filepath.Join(home, "config.json")
		require.NoError(t, cfgfile.Save(configPath, al.GetConfig()), "SETUP: save the config file")
		deps := &systools.Deps{
			Home: home, ConfigPath: configPath,
			GetCfg: al.GetConfig, MutateConfig: al.MutateConfig,
			UpdateConfigLocked: cfgfile.UpdateLocked(configPath, al.GetConfig),
		}
		inst, ok := al.GetRegistry().GetAgent("mia")
		require.True(t, ok)
		inst.Tools.RegisterReplacing(systools.NewConfigSetTool(deps))
		allowToolsForAllAgents(t, al, "set_config")
		snapshot, _ := togetherRunObjectChats(t, al, calls...)
		successes := togetherObjectOutcomes(t, "settings", snapshot, []string{"settings-a", "settings-b"})
		loaded, err := config.LoadConfig(configPath)
		require.NoError(t, err, "the config must stay valid after two chats changed it")
		assert.Equal(t, "127.0.0.1", loaded.Gateway.Host, "unchanged settings must survive")
		values := map[string]int{"settings-a": 5001, "settings-b": 5002}
		matched := false
		for id := range successes {
			if loaded.Gateway.Port == values[id] {
				matched = true
			}
		}
		assert.True(t, matched, "the saved settings port %d must match a successful chat write; successes: %v", loaded.Gateway.Port, successes)
	})

	t.Run("chat", func(t *testing.T) {
		// A chat's own metadata has no user tool; two actual chats write it
		// through the production first-reply auto-title path. Both chats'
		// titles must be saved with their own first message and the unrelated
		// metadata (workspace, agent, type) preserved.
		calls := []togetherChatCall{
			{UserMessage: "t2486 chat A title 2486", NoTool: true, ReplyText: "reply A 2486"},
			{UserMessage: "t2486 chat B title 2486", NoTool: true, ReplyText: "reply B 2486"},
		}
		provider := newTogetherChatProvider(calls...)
		al, _ := togetherHomeLoop(t, provider)
		_, turns := togetherRunObjectChats(t, al, calls...)
		for _, c := range calls {
			turn := turns[c.UserMessage]
			meta, err := turn.store.GetMeta(turn.sid)
			require.NoError(t, err, "chat %q metadata must stay readable", c.UserMessage)
			assert.Equal(t, session.TitleFromFirstMessage(c.UserMessage), meta.Title,
				"chat %q must hold its own title from its first message", c.UserMessage)
			assert.Equal(t, testHarnessWorkspaceMembershipID, meta.WorkspaceID,
				"the chat workspace must survive")
			assert.Equal(t, "mia", meta.AgentID, "the chat agent must survive")
			assert.Equal(t, session.SessionTypeChat, meta.Type, "the chat type must survive")
		}
	})

	t.Run("note", func(t *testing.T) {
		const (
			notePath = "notes/shared-2486.md"
			tokenA   = "t2486-note-A-2486"
			tokenB   = "t2486-note-B-2486"
		)
		bodyA := "# Shared Note 2486\n\nBody from chat A " + tokenA
		bodyB := "# Shared Note 2486\n\nBody from chat B " + tokenB
		mkArgs := func(body string) string {
			raw, err := json.Marshal(map[string]any{
				"op": "create", "collection": "TogetherKB", "path": notePath,
				"title": "Shared Note 2486", "body": body,
			})
			require.NoError(t, err)
			return string(raw)
		}
		calls := []togetherChatCall{
			{UserMessage: "t2486-chat-A note change", CallID: "note-a", ToolName: "knowledge_edit",
				ArgsJSON: mkArgs(bodyA), ReplyText: "done A"},
			{UserMessage: "t2486-chat-B note change", CallID: "note-b", ToolName: "knowledge_edit",
				ArgsJSON: mkArgs(bodyB), ReplyText: "done B"},
		}
		provider := newTogetherChatProvider(calls...)
		al, home := togetherHomeLoop(t, provider)
		togetherKnowledgeBase(t, home)
		allowToolsForAllAgents(t, al, "knowledge_edit")
		snapshot, _ := togetherRunObjectChats(t, al, calls...)
		successes := togetherObjectOutcomes(t, "note", snapshot, []string{"note-a", "note-b"})
		path := filepath.Join(workspace.WorkDir(home, testHarnessWorkspaceMembershipID), "together-kb", "notes", "shared-2486.md")
		data, err := os.ReadFile(path)
		require.NoError(t, err, "the note must exist and be readable after two chats changed it")
		text := string(data)
		assert.Contains(t, text, "Shared Note 2486", "the note title must be intact")
		bodyFor := map[string]string{"note-a": bodyA, "note-b": bodyB}
		matched := false
		for id := range successes {
			if strings.Contains(text, bodyFor[id]) {
				matched = true
			}
		}
		assert.True(t, matched, "the note must hold exactly one complete successful body (%q or %q), got: %q", bodyA, bodyB, text)
		assert.NotEqual(t, strings.Contains(text, tokenA) && strings.Contains(text, tokenB), true,
			"the note must not mix both chats' bodies, got: %q", text)
	})

	t.Run("memory", func(t *testing.T) {
		const tokA, tokB = "t2486-memory-A-2486", "t2486-memory-B-2486"
		calls := []togetherChatCall{
			{UserMessage: "t2486-chat-A memory change", CallID: "memory-a", ToolName: "remember",
				ArgsJSON:  fmt.Sprintf(`{"content":"saved %s by chat A","category":"reference","room":"private"}`, tokA),
				ReplyText: "done A"},
			{UserMessage: "t2486-chat-B memory change", CallID: "memory-b", ToolName: "remember",
				ArgsJSON:  fmt.Sprintf(`{"content":"saved %s by chat B","category":"reference","room":"private"}`, tokB),
				ReplyText: "done B"},
		}
		provider := newTogetherChatProvider(calls...)
		al, home := togetherHomeLoop(t, provider)
		allowToolsForAllAgents(t, al, "remember", "recall_memory")
		snapshot, _ := togetherRunObjectChats(t, al, calls...)
		togetherObjectOutcomes(t, "memory", snapshot, []string{"memory-a", "memory-b"})
		// The loop's ContextBuilder roots the private memory room at the
		// agent's configured Home (togetherHomeLoopAt sets it to home/workspace).
		store := NewMemoryStore(filepath.Join(home, "workspace"), home)
		t.Cleanup(store.Close)
		recall := tools.NewRecallMemoryTool(NewMemoryStoreAdapter(store))
		res := recall.Execute(context.Background(), map[string]any{"query": "t2486-memory-", "room": "both"})
		require.NotNil(t, res)
		require.False(t, res.IsError, "recall_memory must read the memory store: %s", res.ForLLM)
		assert.Contains(t, res.ForLLM, tokA, "memory A must be readable")
		assert.Contains(t, res.ForLLM, tokB, "memory B must be readable")
	})
}
