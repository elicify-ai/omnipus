// New test file: shared fixtures for the rule that a person's Stop and /clear
// both end this chat's checklist (set_todos scratchpad card).
//
// Oracles come from the rule:
//   - Stop accepted for a person closes every open scratchpad card whose
//     OriginSessionID is a chat this Stop stopped (the requested chat, and the
//     helper chats Stop all reached), for every agent that has a card there.
//   - /clear that really cleared closes every open scratchpad card of that
//     chat; a refused or failed /clear closes nothing.
//   - A card with an empty OriginSessionID, a real task card, another chat's
//     card, an agent/system Stop, a redirect's stop half, a model error and a
//     restart leave the card open.
//   - Closing uses the existing done status. The next request to the model must
//     no longer carry "# Current scratchpad" for the old goal.
//
// Real stores, real loop, public call paths. The only double is the model
// provider at the process edge, which records each request it receives.

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const sccSecondAgentID = "second-agent"

// sccProvider is a scripted LLM provider that records every request it is
// sent. Tests use the recorded requests to assert the scratchpad note the
// model would have seen. It is the only double in these tests.
type sccProvider struct {
	mu       sync.Mutex
	calls    int
	requests [][]providers.Message
	onCall   func(ctx context.Context, call int, messages []providers.Message) (*providers.LLMResponse, error)
	entered  chan struct{}
	once     sync.Once
}

func (p *sccProvider) Chat(
	ctx context.Context,
	messages []providers.Message,
	_ []providers.ToolDefinition,
	_ string,
	_ map[string]any,
) (*providers.LLMResponse, error) {
	p.mu.Lock()
	p.calls++
	call := p.calls
	p.requests = append(p.requests, append([]providers.Message(nil), messages...))
	fn := p.onCall
	p.mu.Unlock()
	if fn != nil {
		return fn(ctx, call, messages)
	}
	return &providers.LLMResponse{Content: "scc ok"}, nil
}

func (p *sccProvider) GetDefaultModel() string { return "scc-scripted-model" }

func (p *sccProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

// requestNumber returns the request of the n-th call (1-based).
func (p *sccProvider) requestNumber(t *testing.T, n int) []providers.Message {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	require.GreaterOrEqual(t, n, 1, "SETUP: request numbers are 1-based")
	require.LessOrEqual(t, n, len(p.requests), "SETUP: only %d provider requests were recorded, wanted request %d", len(p.requests), n)
	return append([]providers.Message(nil), p.requests[n-1]...)
}

func (p *sccProvider) closeEntered() {
	p.once.Do(func() {
		if p.entered != nil {
			close(p.entered)
		}
	})
}

// newSccBlockingFirstProvider blocks the first model call until the turn
// context is canceled (the Stop cancels it), then answers later calls.
func newSccBlockingFirstProvider() *sccProvider {
	p := &sccProvider{entered: make(chan struct{})}
	p.onCall = func(ctx context.Context, call int, _ []providers.Message) (*providers.LLMResponse, error) {
		if call == 1 {
			p.closeEntered()
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return &providers.LLMResponse{Content: "scc ok"}, nil
	}
	return p
}

// newSccSetTodosProvider asks for one set_todos call on the first model call,
// then answers later calls with plain text. entered closes when the model has
// issued that tool call, before the tool itself runs.
func newSccSetTodosProvider(goal, item string) *sccProvider {
	args, err := json.Marshal(map[string]any{
		"outcome": goal,
		"todos": []any{map[string]any{
			"text":        item,
			"active_form": "Working on " + item,
			"status":      "in_progress",
		}},
	})
	if err != nil {
		panic(err)
	}
	fc := providers.FunctionCall{Name: "set_todos", Arguments: string(args)}
	p := &sccProvider{entered: make(chan struct{})}
	p.onCall = func(_ context.Context, call int, _ []providers.Message) (*providers.LLMResponse, error) {
		if call == 1 {
			p.closeEntered()
			return &providers.LLMResponse{
				Content: "",
				ToolCalls: []providers.ToolCall{{
					ID:       "scc-todos-1",
					Function: &fc,
				}},
			}, nil
		}
		return &providers.LLMResponse{Content: "scc ok"}, nil
	}
	return p
}

// sccEnv is one real AgentLoop over real stores under a private temp root.
// The task store sits at root/tasks (filepath.Dir(home)), the session store at
// root/sessions, and a default workspace record sits at root/workspaces so the
// registered set_todos tool resolves workspace "default".
type sccEnv struct {
	t         *testing.T
	root      string
	home      string
	cfg       *config.Config
	prov      *sccProvider
	al        *AgentLoop
	lifecycle *session.LifecycleStore
	inbox     *session.MessageInboxStore
	boot      *session.BootEpochStore
}

func newSccEnvWithProvider(t *testing.T, prov *sccProvider) *sccEnv {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	secondHome := filepath.Join(root, "home-second-agent")
	require.NoError(t, os.MkdirAll(home, 0o700))
	require.NoError(t, os.MkdirAll(secondHome, 0o700))
	require.NoError(t, workspace.SaveRecord(root, workspace.Workspace{
		ID:        "default",
		Name:      "scc workspace",
		Status:    "active",
		IsDefault: true,
		CoreTeam:  []string{testDefaultAgentID, sccSecondAgentID},
	}))
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              home,
				DefaultModel:      config.DefaultModel{Model: "test-model"},
				MaxTokens:         4096,
				MaxToolIterations: 8,
			},
			List: []config.AgentConfig{
				{ID: testDefaultAgentID, Home: home},
				{ID: sccSecondAgentID, Name: "Second Agent", Home: secondHome},
			},
		},
	}
	env := &sccEnv{t: t, root: root, home: home, cfg: cfg}
	env.al = env.bootLoop(prov)
	env.prov = prov
	t.Cleanup(func() { env.al.Close() })
	return env
}

func (e *sccEnv) bootLoop(prov *sccProvider) *AgentLoop {
	e.t.Helper()
	al := mustNewAgentLoop(e.t, e.cfg, bus.NewMessageBus(), prov)
	lifecycle := session.NewLifecycleStore(filepath.Join(e.home, "session_lifecycle"))
	inbox := session.NewMessageInboxStore(filepath.Join(e.home, "session_messages"))
	al.SetSessionMessagingStores(inbox, lifecycle)
	epochDir := filepath.Join(e.home, "boot_epoch")
	require.NoError(e.t, os.MkdirAll(epochDir, 0o700))
	boot := session.NewBootEpochStore(epochDir)
	epoch, err := boot.Mint()
	require.NoError(e.t, err)
	require.NotZero(e.t, epoch)
	al.SetBootEpochStore(boot)
	e.lifecycle = lifecycle
	e.inbox = inbox
	e.boot = boot
	return al
}

// restart closes the current loop and boots a fresh one on the same stores.
func (e *sccEnv) restart(prov *sccProvider) {
	e.t.Helper()
	e.al.Close()
	e.al = e.bootLoop(prov)
	e.prov = prov
}

func (e *sccEnv) newChatSession() string {
	e.t.Helper()
	return newTestSteeringSession(e.t, e.al, "")
}

// setGroupParticipants records the session's real agent participants in the
// persisted session metadata (the ordinary group-chat shape).
func (e *sccEnv) setGroupParticipants(sessionID string, agentIDs ...string) {
	e.t.Helper()
	store := e.al.GetSessionStore()
	require.NoError(e.t, store.FlushAndEvictSessionMeta(sessionID))
	path := filepath.Join(store.BaseDir(), sessionID, "meta.json")
	data, err := os.ReadFile(path)
	require.NoError(e.t, err, "SETUP: read session meta")
	var raw map[string]any
	require.NoError(e.t, json.Unmarshal(data, &raw), "SETUP: parse session meta")
	raw["agent_ids"] = append([]string(nil), agentIDs...)
	out, err := json.MarshalIndent(raw, "", "  ")
	require.NoError(e.t, err)
	require.NoError(e.t, os.WriteFile(path, out, 0o600))
	meta, err := store.GetMeta(sessionID)
	require.NoError(e.t, err)
	require.Equal(e.t, agentIDs, meta.AgentIDs, "SETUP: group participants must be persisted")
}

// sccHumanMessage builds the webchat message a person sends into one chat.
func sccHumanMessage(sessionID, content string) bus.InboundMessage {
	m := adr093HumanMessage(content, sessionID)
	m.Sender.CanonicalID = "webchat:scc-person"
	m.Sender.DisplayName = "scc person"
	return m
}

func sccHumanStop(sessionID string, tree bool) StopRequest {
	return StopRequest{
		SessionID: sessionID,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "scc-person-1"},
		Channel:   "web",
		Tree:      tree,
	}
}

func sccAwaitEntered(t *testing.T, p *sccProvider) {
	t.Helper()
	require.NotNil(t, p.entered, "SETUP: the provider must expose its entered channel")
	select {
	case <-p.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the live turn never reached the model")
	}
}

func sccWaitTurnDone(t *testing.T, done <-chan error, what string) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		return nil
	}
}

func sccRequireTurnCanceled(t *testing.T, err error, what string) {
	t.Helper()
	require.Error(t, err, "%s: the accepted Stop must end the live turn with a cancellation error", what)
	require.True(t, errors.Is(err, context.Canceled) || errors.Is(err, ErrTurnCanceled),
		"%s: the turn error %v must carry cancellation (%v or %v)", what, err, context.Canceled, ErrTurnCanceled)
}

func sccWaitCalls(t *testing.T, p *sccProvider, n int, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for p.callCount() < n {
		if time.Now().After(deadline) {
			t.Fatalf("provider made %d call(s), want at least %d", p.callCount(), n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func sccWaitNoActiveTurn(t *testing.T, al *AgentLoop, sessionID string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for al.activeTurnForCancel(sessionID, CancelScope{SessionID: sessionID, TurnOnly: true}) != nil {
		if time.Now().After(deadline) {
			t.Fatalf("the turn for session %s did not settle", sessionID)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// sccWaitTurnCancelClaimed waits for the real acceptance signal of a person's
// Stop on a live chat: the active turn's cancel was claimed. It is independent
// of the Stop call returning, so a repair that waits for a pending write before
// returning from Stop cannot make the test wait on itself.
func sccWaitTurnCancelClaimed(t *testing.T, al *AgentLoop, sessionID string, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		hook := al.activeTurnForCancel(sessionID, CancelScope{SessionID: sessionID, TurnOnly: true})
		if ts, ok := hook.(*turnState); ok && ts.cancelFired.Load() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the person's Stop for session %s never claimed cancellation of the active turn", sessionID)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// seedScratchpadCard creates an open scratchpad card through the real
// registered set_todos tool of agentID, scoped to sessionID (empty leaves the
// card with an empty OriginSessionID).
func (e *sccEnv) seedScratchpadCard(agentID, sessionID, goal, item string) *task.Task {
	e.t.Helper()
	inst, ok := e.al.GetRegistry().GetAgent(agentID)
	require.True(e.t, ok, "SETUP: agent %q must be registered", agentID)
	tool, ok := inst.Tools.Get("set_todos")
	require.True(e.t, ok, "SETUP: the production set_todos tool must be registered for %q", agentID)
	ctx := tools.WithAgentID(context.Background(), agentID)
	ctx = tools.WithWorkspaceID(ctx, "default")
	ctx = tools.WithTranscriptSessionID(ctx, sessionID)
	res := tool.Execute(ctx, map[string]any{
		"outcome": goal,
		"todos": []any{map[string]any{
			"text":        item,
			"active_form": "Working on " + item,
			"status":      "in_progress",
		}},
	})
	require.Falsef(e.t, res.IsError, "SETUP: set_todos failed: %+v", res)
	return sccFindScratchpadCard(e.t, e.al, agentID, sessionID, goal)
}

// callSetTodosTool executes the real registered set_todos tool for one goal
// with the given todo status, then returns the chat's active scratchpad card
// for that goal.
func (e *sccEnv) callSetTodosTool(agentID, sessionID, goal, todoStatus string, items ...string) *task.Task {
	e.t.Helper()
	require.NotEmpty(e.t, items, "SETUP: at least one checklist item is required")
	inst, ok := e.al.GetRegistry().GetAgent(agentID)
	require.True(e.t, ok, "SETUP: agent %q must be registered", agentID)
	tool, ok := inst.Tools.Get("set_todos")
	require.True(e.t, ok, "SETUP: the production set_todos tool must be registered for %q", agentID)
	todos := make([]any, 0, len(items))
	for _, item := range items {
		todos = append(todos, map[string]any{
			"text":        item,
			"active_form": "Working on " + item,
			"status":      todoStatus,
		})
	}
	ctx := tools.WithAgentID(context.Background(), agentID)
	ctx = tools.WithWorkspaceID(ctx, "default")
	ctx = tools.WithTranscriptSessionID(ctx, sessionID)
	res := tool.Execute(ctx, map[string]any{"outcome": goal, "todos": todos})
	require.Falsef(e.t, res.IsError, "SETUP: set_todos failed: %+v", res)

	list, unreadable, err := e.al.taskStore.ListWithUnreadable(task.Filter{AgentID: agentID})
	require.NoError(e.t, err)
	require.Empty(e.t, unreadable, "SETUP: task records must be readable")
	var found *task.Task
	for i := range list {
		tk := list[i]
		if tk.Scratchpad && !task.IsTerminal(tk.Status) && tk.Title == goal && tk.OriginSessionID == sessionID {
			cp := tk
			found = &cp
		}
	}
	require.NotNilf(e.t, found, "SETUP: no active scratchpad card %q for agent %q session %q", goal, agentID, sessionID)
	return found
}

// seedAllDoneScratchpadCard creates a checklist card through the real
// set_todos tool whose every item is already completed, while the card itself
// is still open (in_progress).
func (e *sccEnv) seedAllDoneScratchpadCard(agentID, sessionID, goal string, items ...string) *task.Task {
	e.t.Helper()
	card := e.callSetTodosTool(agentID, sessionID, goal, "completed", items...)
	require.Equal(e.t, task.StatusInProgress, card.Status, "SETUP: an all-completed checklist card is still open in the store")
	require.Len(e.t, card.Todos, len(items))
	for i, td := range card.Todos {
		require.Equal(e.t, task.TodoCompleted, td.Status, "SETUP: todo %d must be completed", i)
		require.Equal(e.t, items[i], td.Text, "SETUP: todo %d text", i)
	}
	return card
}

// seedLegacyScratchpadCard persists an open scratchpad card with an empty
// agent and chat through the real task store, so a fixture can hold more than
// one open card per agent/chat with distinct IDs.
func (e *sccEnv) seedExtraScratchpadCard(agentID, sessionID, goal, item string) *task.Task {
	e.t.Helper()
	return e.seedScratchpadCardDirect(agentID, sessionID, goal, item, 4)
}

// seedLegacyScratchpadCard persists an open scratchpad card with an empty
// OriginSessionID. Its lower priority value (5) makes it the selected
// empty-session note when other legacy cards exist, without invoking
// set_todos (which archives other cards in the unscoped case).
func (e *sccEnv) seedLegacyScratchpadCard(agentID, goal, item string) *task.Task {
	e.t.Helper()
	return e.seedScratchpadCardDirect(agentID, "", goal, item, 5)
}

func (e *sccEnv) seedScratchpadCardDirect(agentID, sessionID, goal, item string, priority int) *task.Task {
	e.t.Helper()
	card := &task.Task{
		Title:           goal,
		Prompt:          goal,
		Action:          task.ActionLLM,
		AgentID:         agentID,
		CreatedBy:       agentID,
		WorkspaceID:     "default",
		Status:          task.StatusInProgress,
		Priority:        priority,
		Scratchpad:      true,
		OriginSessionID: sessionID,
		Todos: []task.Todo{{
			Text:       item,
			Status:     task.TodoInProgress,
			ActiveForm: "Working on " + item,
		}},
	}
	require.NoError(e.t, e.al.taskStore.CreateByAgent(card, agentID))
	got, err := e.al.taskStore.Get(card.ID)
	require.NoError(e.t, err)
	require.True(e.t, got.Scratchpad)
	require.Equal(e.t, task.StatusInProgress, got.Status)
	return got
}

func sccFindScratchpadCard(t *testing.T, al *AgentLoop, agentID, sessionID, goal string) *task.Task {
	t.Helper()
	list, unreadable, err := al.taskStore.ListWithUnreadable(task.Filter{AgentID: agentID})
	require.NoError(t, err)
	require.Empty(t, unreadable, "SETUP: task records must be readable")
	for i := range list {
		tk := list[i]
		if tk.Scratchpad && tk.Title == goal && tk.OriginSessionID == sessionID {
			return &tk
		}
	}
	t.Fatalf("SETUP: no scratchpad card %q for agent %q session %q", goal, agentID, sessionID)
	return nil
}

func sccScratchpadCardsByOrigin(t *testing.T, al *AgentLoop, sessionID string) []task.Task {
	t.Helper()
	list, unreadable, err := al.taskStore.ListWithUnreadable(task.Filter{})
	require.NoError(t, err)
	require.Empty(t, unreadable, "a missing or unreadable task record must fail the test")
	var cards []task.Task
	for _, tk := range list {
		if tk.Scratchpad && tk.OriginSessionID == sessionID {
			cards = append(cards, tk)
		}
	}
	return cards
}

func sccRequireDoneCard(t *testing.T, al *AgentLoop, cardID, agentID, sessionID, goal string) {
	t.Helper()
	tk, err := al.taskStore.Get(cardID)
	require.NoError(t, err, "the checklist card record must exist and be readable")
	require.True(t, tk.Scratchpad, "card %s must remain a scratchpad card", cardID)
	require.Equal(t, task.StatusDone, tk.Status, "card %q must be closed with status done", tk.Title)
	require.Equal(t, agentID, tk.AgentID, "card %s agent", cardID)
	require.Equal(t, sessionID, tk.OriginSessionID, "card %s origin", cardID)
	require.Equal(t, goal, tk.Title, "card %s title", cardID)
}

func sccRequireCardUnchanged(t *testing.T, al *AgentLoop, before task.Task, msg string) {
	t.Helper()
	got, err := al.taskStore.Get(before.ID)
	require.NoError(t, err, "%s: preserved card record %s must stay readable", msg, before.ID)
	require.Equal(t, before, *got, "%s: preserved card %s must stay exactly unchanged", msg, before.ID)
}

func sccWaitCardStatus(t *testing.T, al *AgentLoop, cardID string, want task.Status, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		tk, err := al.taskStore.Get(cardID)
		require.NoError(t, err)
		if tk.Status == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("card %q status = %q, want %q (waited %s)", tk.Title, tk.Status, want, within)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func sccOpenScratchpadCards(t *testing.T, al *AgentLoop, agentID, sessionID string) []task.Task {
	t.Helper()
	list, unreadable, err := al.taskStore.ListWithUnreadable(task.Filter{AgentID: agentID})
	require.NoError(t, err)
	require.Empty(t, unreadable, "a missing or unreadable task record must fail the test")
	var open []task.Task
	for _, tk := range list {
		if tk.Scratchpad && tk.OriginSessionID == sessionID && !task.IsTerminal(tk.Status) {
			open = append(open, tk)
		}
	}
	return open
}

// sccRequestMentionsNoteForGoal reports whether any message in the request
// carries the scratchpad note with that goal.
func sccRequestMentionsNoteForGoal(msgs []providers.Message, goal string) bool {
	for _, m := range msgs {
		if strings.Contains(m.Content, "# Current scratchpad") && strings.Contains(m.Content, "Goal: "+goal) {
			return true
		}
	}
	return false
}

// sccRequestCarriesChecklist reports whether the request carries the scratchpad
// note with the goal and the item text (the instrument sees the open card).
func sccRequestCarriesChecklist(msgs []providers.Message, goal, item string) bool {
	for _, m := range msgs {
		if strings.Contains(m.Content, "# Current scratchpad") &&
			strings.Contains(m.Content, "Goal: "+goal) &&
			strings.Contains(m.Content, item) {
			return true
		}
	}
	return false
}

func sccRequireNotePresent(t *testing.T, msgs []providers.Message, goal, item, what string) {
	t.Helper()
	require.True(t, sccRequestCarriesChecklist(msgs, goal, item),
		"%s: the model request must carry the open checklist note (goal %q), got messages: %+v", what, goal, msgs)
}

func sccRequireNoteAbsent(t *testing.T, msgs []providers.Message, goal, what string) {
	t.Helper()
	require.False(t, sccRequestMentionsNoteForGoal(msgs, goal),
		"%s: the model request must NOT carry the old checklist note (goal %q), got messages: %+v", what, goal, msgs)
}

func sccRequireRequestCarriesExactNote(t *testing.T, msgs []providers.Message, note, what string) {
	t.Helper()
	require.NotEmpty(t, note, "SETUP: the note must be non-empty for %s", what)
	for _, m := range msgs {
		if strings.Contains(m.Content, note) {
			return
		}
	}
	t.Fatalf("%s: the model request must carry the exact checklist note %q, got messages: %+v", what, note, msgs)
}

func sccRequireRequestOmitsExactNote(t *testing.T, msgs []providers.Message, note, what string) {
	t.Helper()
	require.NotEmpty(t, note, "SETUP: the old note must be non-empty for %s", what)
	for _, m := range msgs {
		require.NotContains(t, m.Content, note, "%s: the model request must not carry the old checklist note", what)
	}
}

func sccRequireRequestContainsText(t *testing.T, msgs []providers.Message, want, what string) {
	t.Helper()
	for _, m := range msgs {
		if strings.Contains(m.Content, want) {
			return
		}
	}
	t.Fatalf("%s: the model request must contain %q, got messages: %+v", what, want, msgs)
}

// sccSendExpectOneModelRequest sends one ordinary message and requires exactly
// one new model request, so a later assertion cannot reuse an older request.
func sccSendExpectOneModelRequest(t *testing.T, al *AgentLoop, prov *sccProvider, sessionID, content, what string) (string, []providers.Message) {
	t.Helper()
	before := prov.callCount()
	resp, _, err := al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(sessionID, content))
	require.NoError(t, err, "%s: message failed", what)
	after := prov.callCount()
	require.Equal(t, before+1, after, "%s: the next message must make exactly one new model request (before %d, after %d)", what, before, after)
	return resp, prov.requestNumber(t, after)
}

// sccSendExpectNoModelRequest sends one command message and requires that it
// does not reach the model.
func sccSendExpectNoModelRequest(t *testing.T, al *AgentLoop, prov *sccProvider, sessionID, content, what string) (string, error) {
	t.Helper()
	before := prov.callCount()
	resp, _, err := al.processMessageAsPrimaryForTest(context.Background(), sccHumanMessage(sessionID, content))
	after := prov.callCount()
	require.Equal(t, before, after, "%s: the command message must not make a model request", what)
	return resp, err
}

func sccClearMarkerCount(t *testing.T, al *AgentLoop, sessionID string) int {
	t.Helper()
	entries, err := al.GetSessionStore().ReadTranscript(sessionID)
	require.NoError(t, err)
	n := 0
	for _, e := range entries {
		if session.IsClearMarker(e) {
			n++
		}
	}
	return n
}

// sccWarningRecord is one parsed warning line, independent of its wording.
type sccWarningRecord struct {
	raw       string
	message   string
	component string
	fields    map[string]string
}

func (r sccWarningRecord) isTurnCanceledBaseline() bool {
	return r.component == "agent" &&
		r.message == "Turn exited: turn_canceled" &&
		r.fields["code"] == "turn_canceled"
}

// isKnownFixtureTurnNoise recognizes warnings the fixture environment itself
// emits during ordinary turns (no workspace attached to the test loop, a
// default delegation edge to an agent the loop does not run, and the scripted
// model's unknown context window). It matches exact structured
// component/message values, never a broad substring, so a real close warning
// cannot be hidden here.
func (r sccWarningRecord) isKnownFixtureTurnNoise() bool {
	if r.component == "agent.memory" &&
		r.message == "shared memory omitted: no workspace for this turn" &&
		r.fields["reason"] == "no_workspace" {
		return true
	}
	if r.component == "agent.env" &&
		r.message == "wireDelegationInjectors: graph delegation edge target not in live registry — skipping from advertised block" {
		return true
	}
	return r.component == "agent" &&
		r.message == "Context window unknown for cloud model; using the conservative floor"
}

// isForeignStatsFlushNoise recognizes the delayed statistics write of an
// earlier test whose folder is already gone; the process-wide log receives it
// too. A failed write of this test's own session, or of anything below this
// test's own folder, is never noise.
func (r sccWarningRecord) isForeignStatsFlushNoise(ownRoot, ownSessionID string) bool {
	id, failure := r.fields["session_id"], r.fields["error"]
	return r.message == "unified_store: stats flush failed" &&
		ownRoot != "" && ownSessionID != "" &&
		id != "" && id != ownSessionID &&
		strings.HasSuffix(failure, "no such file or directory") &&
		!strings.Contains(failure, ownRoot)
}

// sccWarningSink collects warnings emitted through either pkg/logger or the
// bare slog default (the two places code can log a warning).
type sccWarningSink struct {
	t        *testing.T
	ownRoot  string
	ownID    string
	readFile func() string
	slogs    *capturedLogs
}

func sccCaptureWarnings(t *testing.T, ownRoot, ownSessionID string) *sccWarningSink {
	t.Helper()
	return &sccWarningSink{
		t:        t,
		ownRoot:  ownRoot,
		ownID:    ownSessionID,
		readFile: captureLogFile(t, logger.WARN),
		slogs:    captureSlogWarnings(t),
	}
}

func sccStringifyLogValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	default:
		return fmt.Sprint(x)
	}
}

func sccParseLogfmtLine(line string) (map[string]string, bool) {
	fields := map[string]string{}
	rest := strings.TrimSpace(line)
	for rest != "" {
		rest = strings.TrimLeft(rest, " \t")
		if rest == "" {
			break
		}
		eq := strings.IndexByte(rest, '=')
		if eq <= 0 {
			return nil, false
		}
		key := rest[:eq]
		rest = rest[eq+1:]
		var val string
		if strings.HasPrefix(rest, `"`) {
			i := 1
			escaped := false
			for ; i < len(rest); i++ {
				if escaped {
					escaped = false
					continue
				}
				if rest[i] == '\\' {
					escaped = true
					continue
				}
				if rest[i] == '"' {
					break
				}
			}
			if i >= len(rest) {
				return nil, false
			}
			unquoted, err := strconv.Unquote(rest[:i+1])
			if err != nil {
				return nil, false
			}
			val = unquoted
			rest = rest[i+1:]
		} else {
			sp := strings.IndexAny(rest, " \t")
			if sp < 0 {
				val = rest
				rest = ""
			} else {
				val = rest[:sp]
				rest = rest[sp:]
			}
		}
		fields[key] = val
	}
	return fields, len(fields) > 0
}

func (s *sccWarningSink) warnRecords() []sccWarningRecord {
	var records []sccWarningRecord
	for _, line := range strings.Split(s.readFile(), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		var entry map[string]any
		if json.Unmarshal([]byte(trimmed), &entry) != nil {
			continue
		}
		if lvl, _ := entry["level"].(string); lvl != "warn" {
			continue
		}
		rec := sccWarningRecord{raw: trimmed, fields: map[string]string{}}
		if msg, ok := entry["message"].(string); ok {
			rec.message = msg
		} else if msg, ok := entry["msg"].(string); ok {
			rec.message = msg
		}
		if comp, ok := entry["component"].(string); ok {
			rec.component = comp
		}
		for key, val := range entry {
			switch key {
			case "level", "message", "msg", "time", "caller":
				continue
			}
			rec.fields[key] = sccStringifyLogValue(val)
		}
		records = append(records, rec)
	}
	for _, line := range s.slogs.matching("level=WARN") {
		trimmed := strings.TrimSpace(line)
		fields, ok := sccParseLogfmtLine(trimmed)
		if !ok || fields["level"] != "WARN" {
			continue
		}
		rec := sccWarningRecord{raw: trimmed, fields: map[string]string{}}
		if msg, ok := fields["msg"]; ok {
			rec.message = msg
		} else if msg, ok := fields["message"]; ok {
			rec.message = msg
		}
		rec.component = fields["component"]
		for key, val := range fields {
			if key == "level" || key == "msg" || key == "message" {
				continue
			}
			rec.fields[key] = val
		}
		records = append(records, rec)
	}
	return records
}

// closeFailureWarnRecords returns every warning except the exact structured
// turn-cancellation warning a Stop of a live turn already emits.
func (s *sccWarningSink) closeFailureWarnRecords() []sccWarningRecord {
	var records []sccWarningRecord
	for _, rec := range s.warnRecords() {
		if rec.isTurnCanceledBaseline() || rec.isKnownFixtureTurnNoise() ||
			rec.isForeignStatsFlushNoise(s.ownRoot, s.ownID) {
			continue
		}
		records = append(records, rec)
	}
	return records
}

func (s *sccWarningSink) waitForCloseFailureRecords(within time.Duration) []sccWarningRecord {
	deadline := time.Now().Add(within)
	for {
		records := s.closeFailureWarnRecords()
		if len(records) > 0 || time.Now().After(deadline) {
			return records
		}
		time.Sleep(10 * time.Millisecond)
	}
}
