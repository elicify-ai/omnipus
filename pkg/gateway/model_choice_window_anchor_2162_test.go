package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	windowChoiceTask     = "[scope2162:anchor-original-task]"
	windowChoiceInput    = "[scope2162:anchor-person-input]"
	windowChoicePadded   = " " + windowChoiceInput + "\n"
	windowChoiceMore     = "[scope2162:anchor-following-person-input]"
	windowChoiceNext     = "window-choice-following-model"
	windowChoiceAnswer   = "ANSWER-scope2162-window"
	windowChoiceLimit    = 1024
	windowChoiceClientID = "scope2162-window-person"
)

type windowChoiceMessage struct {
	Role       string `json:"role"`
	Content    string `json:"content"`
	ToolCallID string `json:"tool_call_id"`
} // not-wire-format: external provider wire fixture

type windowChoiceRequest struct {
	Model    string                `json:"model"`
	Limit    int                   `json:"max_tokens"`
	Stream   bool                  `json:"stream"`
	Messages []windowChoiceMessage `json:"messages"`
} // not-wire-format: external provider wire fixture

type windowChoiceReply struct {
	message map[string]any
	finish  string
}

type windowChoiceExchange struct {
	request windowChoiceRequest
	reply   chan windowChoiceReply
}

type windowChoiceGateway struct {
	*effortProductionTurn
	ctx      context.Context
	requests <-chan windowChoiceExchange
}

func TestModelChoice2162Row41_PaddedRevivalKeepsPersonMessageSeparate(t *testing.T) {
	var input []string
	t.Run("unpadded", func(t *testing.T) {
		input = windowChoiceRevivalMessages(t, windowChoiceInput)
		assert.Equal(t, []string{windowChoiceTask, windowChoiceInput}, input, "unpadded revival must keep task and instruction separate")
	})
	t.Run("padded", func(t *testing.T) {
		padded := windowChoiceRevivalMessages(t, windowChoicePadded)
		assert.Equal(t, []string{windowChoiceTask, windowChoiceInput}, padded, "padded revival must keep task and instruction separate")
		assert.Equal(t, input, padded, "the same helper input must have the same provider message boundaries and order with or without outer whitespace")
	})
}

func TestModelChoice2162Row41b_PaddedRevivalKeepsPersonInputAfterRealTrim(t *testing.T) {
	// Leave room for the real helper's tool definitions and a first result,
	// but not for all the real results added below.
	const window = 65536
	f := newWindowChoiceGateway(t, window, false)
	helper, conn := f.stoppedHelper(t)
	sid := helper.SessionID
	paths := f.toolFiles(t)
	sub := f.al.SubscribeEvents(256)
	defer f.al.UnsubscribeEvents(sub.ID)
	f.send(conn, sid, choice26HelperAgent, windowChoicePadded, choice26HelperModel, windowChoiceClientID)
	first := f.take(t)
	active := f.al.GetActiveTurnBySession(sid)
	require.NotNil(t, active)
	require.Equal(t, sid, active.SessionKey, "the restarted execution must belong to this helper session")
	require.NotEmpty(t, active.TurnID, "the restarted execution must have an identity we can track across requests")
	require.Equal(t, 1, first.request.count("user", windowChoiceTask), "the old task must actually be on the wire before relief")
	require.Equal(t, 1, first.request.count("user", windowChoiceInput), "the initiating text must actually be on the wire before relief")
	before, err := f.al.GetSessionStore().WindowView(f.ctx, sid)
	require.NoError(t, err)
	first.readFile(t, 0, paths[0])

	second := f.take(t)
	require.Equal(t, 1, second.request.count("tool", windowChoiceFileMark(0)), "a real file read must have produced the first tool result")
	f.send(conn, sid, choice26HelperAgent, windowChoiceMore, windowChoiceNext, "scope2162-window-person-following")
	// The live intake saves the new choice under the same queue admission
	// lock. Wait for that write, not the gateway's earlier user-message echo.
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		meta, metaErr := f.al.GetSessionStore().GetMeta(sid)
		if assert.NoError(c, metaErr) && assert.NotNil(c, meta) {
			assert.Equal(c, session.ModelPick{Provider: choice26HelperRoute, Model: windowChoiceNext}, meta.ModelPick)
		}
	}, 5*time.Second, 10*time.Millisecond, "the later person's live steering must reach admission before releasing the model")

	current := second
	for i := 1; i < len(paths); i++ {
		current.readFile(t, i, paths[i])
		current = f.take(t)
		callID := windowChoiceReadID(i)
		var matchingResults int
		for _, msg := range current.request.Messages {
			if msg.Role == "tool" && msg.ToolCallID == callID {
				matchingResults++
			}
		}
		require.Equal(t, 1, matchingResults, "the newest result must still answer exactly its own call: %s", callID)
		running := f.al.GetActiveTurnBySession(sid)
		require.NotNil(t, running)
		require.Equal(t, active.TurnID, running.TurnID, "pressure and the later input must happen in the same execution")
	}
	later, err := f.al.GetSessionStore().WindowView(f.ctx, sid)
	require.NoError(t, err)
	current.stop()
	f.waitDone(t, sub.C, sid, choice26HelperAgent)
	t.Logf("trim witness: skip %d -> %d; first/later task copies %d/%d; later follow-up copies %d; later initiating copies %d", before.State.Skip, later.State.Skip,
		first.request.count("user", windowChoiceTask), current.request.count("user", windowChoiceTask), current.request.count("user", windowChoiceMore), current.request.count("user", windowChoiceInput))
	require.Equal(t, 1, current.request.count("user", windowChoiceMore), "an additional human message must reach this same turn")
	require.Greater(t, later.State.Skip, before.State.Skip, "the real checkpoint must advance past archived text")
	require.Zero(t, current.request.count("user", windowChoiceTask), "the old task seen before relief must be gone from the later request")
	require.Zero(t, current.request.count("tool", windowChoiceFileMark(0)), "the first real result seen before relief must also be gone")
	assert.Equal(t, 1, current.request.count("user", windowChoiceInput), "the initiating person message must survive actual eviction exactly once")

	archive, err := f.al.GetSessionStore().ReadArchive(f.ctx, sid)
	require.NoError(t, err)
	for i, path := range paths {
		expected, err := os.ReadFile(path)
		require.NoError(t, err)
		var archived []string
		for _, msg := range archive {
			if msg.Role == "tool" && msg.ToolCallID == windowChoiceReadID(i) {
				archived = append(archived, msg.Content)
			}
		}
		require.Len(t, archived, 1, "the archive retains exactly one real result for read %d", i)
		require.Contains(t, archived[0], strings.TrimSuffix(string(expected), "\n"), "projection may shorten the wire result, not the archived file text for read %d", i)
	}
}

func TestModelChoice2162Row41c_OrdinaryTurnPreservesOuterWhitespace(t *testing.T) {
	f := newWindowChoiceGateway(t, 128000, true)
	sub := f.al.SubscribeEvents(256)
	defer f.al.UnsubscribeEvents(sub.ID)
	f.send(f.wc, f.sid, choice26ParentAgent, windowChoicePadded, choice26HelperModel, windowChoiceClientID)
	call := f.take(t)
	call.stop()
	f.waitDone(t, sub.C, f.sid, choice26ParentAgent)
	assert.Equal(t, []string{windowChoicePadded}, call.request.stableUserMessages(), "an ordinary request retains exactly what the person typed")
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		archive, err := f.al.GetSessionStore().ReadArchive(f.ctx, f.sid)
		if !assert.NoError(c, err) {
			return
		}
		var inputs []string
		for _, row := range archive {
			if row.Role == "user" {
				inputs = append(inputs, row.Content)
			}
		}
		assert.Equal(c, []string{windowChoicePadded}, inputs, "ordinary model archive keeps the original bytes once")
	}, 5*time.Second, 10*time.Millisecond)
	rows, err := f.al.GetSessionStore().ReadTranscript(f.sid)
	require.NoError(t, err)
	var inputs []string
	var ids []string
	for _, row := range rows {
		if row.Role == "user" {
			inputs = append(inputs, row.Content)
			ids = append(ids, row.ClientMessageID)
		}
	}
	assert.Equal(t, []string{windowChoicePadded}, inputs, "the stored chat keeps the original bytes once")
	assert.Equal(t, []string{windowChoiceClientID}, ids, "the stored row is the actual gateway send")
	t.Logf("ordinary user text: request=%q, chat=%q", call.request.stableUserMessages(), inputs)
}

func windowChoiceRevivalMessages(t *testing.T, text string) []string {
	t.Helper()
	f := newWindowChoiceGateway(t, 128000, false)
	helper, conn := f.stoppedHelper(t)
	sub := f.al.SubscribeEvents(256)
	defer f.al.UnsubscribeEvents(sub.ID)
	f.send(conn, helper.SessionID, choice26HelperAgent, text, choice26HelperModel, windowChoiceClientID)
	call := f.take(t)
	call.stop()
	f.waitDone(t, sub.C, helper.SessionID, choice26HelperAgent)
	users := call.request.stableUserMessages()
	t.Logf("stable user messages: %q", users)
	return users
}

func newWindowChoiceGateway(t *testing.T, window int, ordinary bool) *windowChoiceGateway {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	parent := httptest.NewServer(openAIChatCompletion("ANSWER-scope2162-window-parent"))
	t.Cleanup(parent.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	requests := make(chan windowChoiceExchange)
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req windowChoiceRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("window probe needs plain string request content: %v", err)
			http.Error(w, "invalid model request", http.StatusBadRequest)
			return
		}
		reply := make(chan windowChoiceReply, 1)
		select {
		case requests <- windowChoiceExchange{request: req, reply: reply}:
		case <-r.Context().Done():
			return
		case <-ctx.Done():
			return
		}
		select {
		case next := <-reply:
			effortPagingReply(t, w, req.Stream, next.message, nil, next.finish)
		case <-r.Context().Done():
		case <-ctx.Done():
		}
	}))
	t.Cleanup(peer.Close)
	t.Cleanup(cancel)
	rootRoute, rootModel := choice26ParentRoute, choice26ParentModel
	if ordinary {
		rootRoute, rootModel = choice26HelperRoute, choice26HelperModel
	}
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{Home: home, MaxTokens: windowChoiceLimit, MaxToolIterations: 12, DefaultModel: config.DefaultModel{Provider: rootRoute, Model: rootModel}},
			List: []config.AgentConfig{
				{ID: choice26ParentAgent, Type: config.AgentTypeCore, Home: home, ContextWindowOverride: &window, Model: &config.AgentModelConfig{Provider: rootRoute, Primary: rootModel}},
				{ID: choice26HelperAgent, Type: config.AgentTypeCustom, Home: home, ContextWindowOverride: &window, Model: &config.AgentModelConfig{Provider: choice26HelperRoute, Primary: choice26HelperModel}},
			},
		},
		Providers: []*config.ModelConfig{
			{Provider: choice26ParentRoute, Protocol: "openai-compatible", Custom: true, APIBase: parent.URL + "/v1", Model: choice26ParentModel, Models: []string{choice26ParentModel}},
			{Provider: choice26HelperRoute, Protocol: "openai-compatible", Custom: true, APIBase: peer.URL + "/v1", Model: choice26HelperModel, Models: []string{choice26HelperModel, windowChoiceNext}},
		},
	}
	cfg.Context = config.DefaultContextSettings()
	cfg.Sandbox.ToolPolicies = config.DefaultToolPolicyCeiling()
	// Keep the request fixture focused on human input and real file reads.
	// The unrelated picture tool adds a discovery message beside the clock note.
	cfg.Sandbox.ToolPolicies["create_image"] = "deny"
	prod := newEffortProductionTurn(t, cfg)
	t.Cleanup(cancel) // Release held HTTP calls before the loop's cleanup joins its workers.
	prod.handler.home = home
	prod.wc.userID = "scope2162-window-owner"
	workspace := testHarnessWorkspaceMembershipID
	require.NoError(t, prod.al.GetSessionStore().SetMeta(prod.sid, session.MetaPatch{Owner: &prod.wc.userID, WorkspaceID: &workspace}))
	classifier := agent.NewSteerRecordClassifier(prod.al.GetSessionLifecycleStore(), prod.al.GetSessionStore())
	prod.al.SetSteerAudienceDeps(agent.NewSteerAudienceResolver(classifier), steer.NopBoundaryObserver{}, agent.NewSteerUpwardDeliverer())
	return &windowChoiceGateway{effortProductionTurn: prod, ctx: ctx, requests: requests}
}

func (f *windowChoiceGateway) stoppedHelper(t *testing.T) (*session.LifecycleRecord, *wsConn) {
	t.Helper()
	launcher := agent.NewSteerLauncher(f.al)
	child, err := launcher.Launch(f.ctx, steer.LaunchRequest{SteeringSessionID: f.sid, TargetAgentID: choice26HelperAgent, Task: windowChoiceTask,
		Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: "scope2162-window-helper"}})
	require.NoError(t, err)
	dispatched, err := launcher.Dispatch(f.ctx, child.SessionID, child.Generation)
	require.NoError(t, err)
	require.Equal(t, steer.DispatchRunning, dispatched.State)
	initial := f.take(t)
	require.Equal(t, []string{windowChoiceTask}, initial.request.stableUserMessages(), "the initial task really reached the helper model")
	result, err := f.al.StopSession(f.ctx, agent.StopRequest{SessionID: child.SessionID, Channel: "webchat", By: steer.Principal{Kind: steer.PrincipalKindHuman, ID: f.wc.userID}})
	require.NoError(t, err)
	require.NoError(t, result.RootErr)
	require.Empty(t, result.Report.Unreachable)
	require.Empty(t, f.al.AwaitStoppedTurns(f.ctx, []string{child.SessionID}))
	landed := await2162LandedStop(t, f.al.GetSessionLifecycleStore(), child.SessionID)
	conn := makeTestConn()
	conn.userID, conn.sendCh = f.wc.userID, make(chan []byte, 1024)
	t.Cleanup(conn.close)
	bindTestConnToSession(f.handler, "scope2162-window", child.SessionID, conn)
	return landed, conn
}

func (f *windowChoiceGateway) toolFiles(t *testing.T) []string {
	t.Helper()
	helper, ok := f.al.GetRegistry().GetAgent(choice26HelperAgent)
	require.True(t, ok)
	// Keep user files outside the application's protected data directory.
	dir := t.TempDir()
	helper.Tools.RegisterReplacing(tools.NewReadFileTool(dir, false, 0))
	const rounds = 4
	paths := make([]string, 0, rounds)
	for i := range rounds {
		path := filepath.Join(dir, fmt.Sprintf("window-source-%d.txt", i))
		// Each result is smaller than the fixture window; their combined text
		// exceeds it, while remaining beneath the normal per-tool result limit.
		text := windowChoiceFileMark(i) + "\n" + strings.Repeat("Fixture data that fills a model window.\n", 300)
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
		paths = append(paths, path)
	}
	return paths
}

func windowChoiceFileMark(i int) string { return fmt.Sprintf("[scope2162:tool-result-%d]", i) }
func windowChoiceReadID(i int) string   { return fmt.Sprintf("scope2162-window-read-%d", i) }

func (f *windowChoiceGateway) send(conn *wsConn, sid, agentID, text, model, clientID string) {
	f.handler.handleChatMessageWithChoice(f.ctx, "scope2162-window", sid, text, agentID,
		nil, model, frameEffortChoice{provider: choice26HelperRoute}, testHarnessWorkspaceMembershipID, clientID, nil, nil, conn)
}

func (f *windowChoiceGateway) take(t *testing.T) windowChoiceExchange {
	t.Helper()
	select {
	case call := <-f.requests:
		require.Equal(t, choice26HelperModel, call.request.Model, "the actual provider route must keep the original pick for this turn")
		require.Equal(t, windowChoiceLimit, call.request.Limit)
		return call
	case <-f.ctx.Done():
		t.Fatalf("no next request reached the model peer: %v", f.ctx.Err())
		return windowChoiceExchange{}
	}
}

func (f *windowChoiceGateway) waitDone(t *testing.T, events <-chan agent.Event, sid, agentID string) {
	t.Helper()
	for {
		select {
		case event := <-events:
			if event.Meta.AgentID != agentID || event.Kind != agent.EventKindTurnEnd {
				continue
			}
			if p, ok := event.Payload.(agent.TurnEndPayload); ok && (event.Meta.SessionKey == sid || (agentID == choice26ParentAgent && p.SessionID == sid)) {
				require.Equal(t, agent.TurnEndStatusCompleted, p.Status, "the real tested execution must complete")
				return
			}
		case <-f.ctx.Done():
			t.Fatalf("never saw the tested session's turn end: %v", f.ctx.Err())
		}
	}
}

func (r windowChoiceRequest) stableUserMessages() []string {
	var result []string
	for _, m := range r.Messages {
		// The final clock note is request-only and varies per fixture instance.
		if m.Role == "user" && !strings.HasPrefix(m.Content, "## Current Time\n") {
			result = append(result, m.Content)
		}
	}
	return result
}

func (r windowChoiceRequest) count(role, marker string) int {
	var total int
	for _, m := range r.Messages {
		if m.Role == role {
			total += strings.Count(m.Content, marker)
		}
	}
	return total
}

func (e windowChoiceExchange) stop() {
	e.reply <- windowChoiceReply{message: map[string]any{"role": "assistant", "content": windowChoiceAnswer}, finish: "stop"}
}

func (e windowChoiceExchange) readFile(t *testing.T, round int, path string) {
	t.Helper()
	args, err := json.Marshal(map[string]string{"path": path})
	require.NoError(t, err)
	e.reply <- windowChoiceReply{message: map[string]any{
		"role": "assistant", "tool_calls": []any{map[string]any{
			"id": windowChoiceReadID(round), "type": "function",
			"function": map[string]any{"name": "read_file", "arguments": string(args)},
		}},
	}, finish: "tool_calls"}
}
