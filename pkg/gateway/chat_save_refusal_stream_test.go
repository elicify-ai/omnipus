package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	refusedStreamToolCallID = "refused_stream_tool_start_1"
	refusedStreamToolName   = "refusal_stream_recording_tool"
	refusedStreamSentence   = "Sorry, I couldn't save this chat. Repair the storage and restart Omnipus, then send your message again."
	refusedStreamAnswer     = "working on the answer"
)

// refusedStreamProvider writes an answer live and then asks for one tool call.
type refusedStreamProvider struct {
	calls atomic.Int32
}

func (p *refusedStreamProvider) Chat(
	_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	return p.next(nil)
}

func (p *refusedStreamProvider) ChatStream(
	_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any,
	onChunk func(accumulated string), _ providers.OnToolCallProgress,
) (*providers.LLMResponse, error) {
	return p.next(onChunk)
}

func (p *refusedStreamProvider) next(onChunk func(string)) (*providers.LLMResponse, error) {
	if p.calls.Add(1) == 1 {
		if onChunk != nil {
			onChunk(refusedStreamAnswer)
		}
		fc := providers.FunctionCall{Name: refusedStreamToolName, Arguments: "{}"}
		return &providers.LLMResponse{
			Content:      refusedStreamAnswer,
			FinishReason: "tool_calls",
			ToolCalls:    []providers.ToolCall{{ID: refusedStreamToolCallID, Type: "function", Name: refusedStreamToolName, Function: &fc}},
		}, nil
	}
	return &providers.LLMResponse{Content: "the tool turn finished", FinishReason: "stop"}, nil
}

func (p *refusedStreamProvider) GetDefaultModel() string { return "refused-stream-model" }

type refusedStreamTool struct {
	ran atomic.Bool
}

func (t *refusedStreamTool) Name() string { return refusedStreamToolName }
func (t *refusedStreamTool) Description() string {
	return "a tool whose start receipt cannot be confirmed"
}
func (t *refusedStreamTool) Scope() tools.ToolScope { return tools.ScopeGeneral }
func (t *refusedStreamTool) Category() tools.ToolCategory {
	return tools.CategoryCore
}
func (t *refusedStreamTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (t *refusedStreamTool) Execute(_ context.Context, _ map[string]any) *tools.ToolResult {
	t.ran.Store(true)
	return tools.NewToolResult("tool body finished")
}

// A real streamed turn whose tool-start receipt confirmation is refused: the
// person watching the answer sees exactly one error frame with the agreed
// sentence, and then a done frame that marks the turn as failed.
func TestRefusedStreamedToolStartSendsOneErrorAndFailedDone(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080, DevModeBypass: true},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              filepath.Join(home, "workspace"),
				DefaultModel:      config.DefaultModel{Model: "refused-stream-model"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
			List: []config.AgentConfig{{ID: "mia", Name: "Mia", Home: filepath.Join(home, "workspace")}},
		},
	}
	cfg.Sandbox.Mode = config.SandboxModeOff
	cfg.Sandbox.ToolPolicies = config.DefaultToolPolicyCeiling()
	cfg.Sandbox.ToolPolicies[refusedStreamToolName] = "allow"

	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	provider := &refusedStreamProvider{}
	al := mustAgentLoop(t, cfg, msgBus, provider)
	tool := &refusedStreamTool{}
	al.RegisterTool(tool)
	offerToolLevels(al.GetConfig(), refusedStreamToolName)
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "SETUP: the chat's agent is registered")
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{refusedStreamToolName: "allow"}})

	store := al.GetSessionStore()
	require.NotNil(t, store, "SETUP: the session store exists")
	ledger := newSavAGatewayLedger()
	ledger.install(store)
	t.Cleanup(func() { store.SetSyncChatFileForTest(nil) })
	refusal := errors.New("simulated disk refusal")
	ledger.handle = func(call savAGwCall, _ *os.File) error {
		if !call.IsDir && filepath.Base(call.Path) == "transcript.jsonl" && strings.Contains(call.Text, refusedStreamToolCallID) {
			return refusal
		}
		return nil
	}

	runCtx, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		if err := al.Run(runCtx); err != nil && !errors.Is(err, context.Canceled) {
			t.Logf("agent loop Run exited: %v", err)
		}
	}()
	t.Cleanup(func() {
		cancelRun()
		select {
		case <-runDone:
		case <-time.After(30 * time.Second):
			t.Logf("agent loop Run did not exit within 30s of cancel")
		}
	})
	time.Sleep(20 * time.Millisecond)

	handler := newWSHandler(msgBus, al, "")
	msgBus.SetStreamDelegate(handler)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	t.Cleanup(handler.Wait)

	conn := dialTestWS(t, srv)
	t.Cleanup(func() { _ = conn.Close() })
	sendWSAuthFrameDevMode(t, conn)
	msg := wsClientFrameTestHelper{Type: "message", Content: "write an answer and then use the tool", AgentID: "mia"}
	data, err := json.Marshal(msg)
	require.NoError(t, err)
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, data))

	deadline := time.Now().Add(30 * time.Second)
	var errorFrames []generated.ErrorFrame
	var frameTypes []string
	var tokenSeen bool
	var doneRaw []byte
	for {
		require.NoError(t, conn.SetReadDeadline(deadline))
		_, raw, readErr := conn.ReadMessage()
		require.NoError(t, readErr, "reading the live stream frames; seen so far: %v", frameTypes)
		var head struct {
			Type string `json:"type"`
		}
		require.NoError(t, json.Unmarshal(raw, &head))
		frameTypes = append(frameTypes, head.Type)
		switch head.Type {
		case "token":
			var token generated.TokenFrame
			require.NoError(t, json.Unmarshal(raw, &token))
			if strings.Contains(token.Content, refusedStreamAnswer) {
				tokenSeen = true
			}
		case "error":
			var frame generated.ErrorFrame
			require.NoError(t, json.Unmarshal(raw, &frame))
			errorFrames = append(errorFrames, frame)
		case "done":
			doneRaw = raw
		}
		if head.Type == "done" {
			break
		}
	}

	require.True(t, tokenSeen, "SETUP: the person saw the answer being written before the refusal; frames=%v", frameTypes)
	require.Len(t, errorFrames, 1,
		"the live stream carries exactly one error frame for the refused save, not a second notice when the stream closes: frames=%v errors=%+v",
		frameTypes, errorFrames)
	assert.Equal(t, refusedStreamSentence, errorFrames[0].Message,
		"the one error frame carries the agreed refusal sentence")
	typed := errorFrames[0].Payload != nil
	code := ""
	if typed {
		code = errorFrames[0].Payload.LlmError.Code
	}
	t.Logf("error frame typed=%t code=%q message=%q", typed, code, errorFrames[0].Message)

	require.NotNil(t, doneRaw, "the live stream must close with a done frame")
	var done generated.DoneFrame
	require.NoError(t, json.Unmarshal(doneRaw, &done))
	require.NotNil(t, done.Stats, "the done frame carries its stats")
	if done.Stats.TurnFailed == nil {
		t.Fatalf("the done frame marks the turn as failed; got %s", string(doneRaw))
	}
	assert.True(t, *done.Stats.TurnFailed, "a turn whose tool-start save is refused must end as failed")
	t.Logf("tool body ran: %t", tool.ran.Load())
}
