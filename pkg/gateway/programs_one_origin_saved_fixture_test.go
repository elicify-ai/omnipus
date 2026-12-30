package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/channels"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/programs"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

const (
	originSavedWait  = 15 * time.Second
	originSavedLogin = "invented-saved-job-login"
	originSavedCall  = "saved-job-environment"
	originSavedOff   = "telegram-off"
	originSavedNote  = "Connected programs were not used for this command:"
)

type originSavedWorld struct {
	al             *agent.AgentLoop
	bus            *bus.MessageBus
	model          *wu5GatewayProvider
	api            *restAPI
	events         agent.EventSubscription
	home, dev, ops string
}

func newOriginSavedWorld(t *testing.T) *originSavedWorld {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OMNIPUS_HOME", home)
	for _, key := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		t.Setenv(key, "")
		require.NoError(t, os.Unsetenv(key))
	}
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Home = filepath.Join(home, "agents")
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "test-model"}
	cfg.Agents.List = []config.AgentConfig{
		{ID: "dev", Name: "Dev", Type: config.AgentTypeCustom, Tools: coreagent.NewCustomAgentToolsCfg()},
		{ID: "ops", Name: "Ops", Type: config.AgentTypeCustom, Tools: coreagent.NewCustomAgentToolsCfg(), Programs: []string{"github"}},
	}
	cfg.Sandbox.ToolPolicies["bash"] = "allow"
	cfg.Agents.List[1].Tools.Builtin.Policies["bash"] = config.ToolPolicyAllow
	cfg.Channels = map[string]config.ChannelInstanceConfig{originSavedOff: {Type: "telegram", WorkspaceID: "sales", Identity: &config.ChannelIdentity{Kind: "agent", ID: "dev"}}}
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{ID: "sales", Name: "Sales", Status: "active", CoreTeam: []string{"dev", "ops"}}))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "workspaces", "sales", "work"), 0o700))
	require.NoError(t, workspace.SaveDelegation(home, "sales", []workspace.DelegationEdge{{FromAgent: "dev", ToAgent: "ops"}}))
	p := newWU5GatewayProvider()
	b := bus.NewMessageBus()
	t.Cleanup(b.Close)
	al := mustAgentLoop(t, cfg, b, p)
	t.Cleanup(al.Close)
	store := credentials.NewStore(filepath.Join(home, "credentials.json"))
	require.NoError(t, store.UnlockWithKey(bytes.Repeat([]byte{0x39}, 32)))
	t.Cleanup(store.Close)
	al.WireSysagentDeps(&systools.Deps{Home: home, GetCfg: al.GetConfig, CredStore: store})
	h := newWSHandler(b, al, "")
	h.home = home
	al.SetAddressDeps(gatewayAddressDeps{h: h})
	originSavedConnect(t, home, al, store)
	dev, err := al.GetSessionStore().GetOrCreateMainSession("sales", "dev")
	require.NoError(t, err)
	ops, err := al.GetSessionStore().GetOrCreateMainSession("sales", "ops")
	require.NoError(t, err)
	te := agent.GetTaskExecutor(al)
	require.NotNil(t, te)
	w := &originSavedWorld{al: al, bus: b, model: p, home: home, dev: dev.ID, ops: ops.ID,
		api: &restAPI{agentLoop: al, homePath: home, taskStore: agent.GetTaskStore(al), taskLock: task.TaskFileLock, taskExecutor: te}}
	inst, ok := al.GetRegistry().GetAgent("ops")
	require.True(t, ok)
	inst.Provider = originSavedModel{world: w}
	w.events = al.SubscribeEvents(256)
	t.Cleanup(func() { al.UnsubscribeEvents(w.events.ID) })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- al.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(originSavedWait):
			t.Fatal("runtime loop did not stop")
		}
	})
	t.Cleanup(func() { te.Drain(originSavedWait) })
	return w
}

func originSavedConnect(t *testing.T, home string, al *agent.AgentLoop, store *credentials.Store) {
	t.Helper()
	bin := t.TempDir()
	name, script := "gh", fmt.Sprintf("#!/bin/sh\n[ \"$GH_TOKEN\" = %q ] || exit 9\nprintf 'fixture-account\\n'\n", originSavedLogin)
	if runtime.GOOS == "windows" {
		name, script = "gh.cmd", "@echo off\r\nif not \"%GH_TOKEN%\"==\""+originSavedLogin+"\" exit /b 9\r\necho fixture-account\r\n"
	}
	require.NoError(t, os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	svc := programs.NewService(al.GetConfig, func() (*credentials.Store, error) { return store, nil }, filepath.Join(home, "programs", "connections.json"))
	_, err := svc.Publish("github", originSavedLogin, nil, nil)
	if err != nil {
		t.Fatal("could not connect the invented program login")
	}
	svc.Wait()
	require.Equal(t, "connected", svc.Connection("github").State)
}

func originSavedTool(call, name string, args map[string]any) providers.LLMResponse {
	return providers.LLMResponse{ToolCalls: []providers.ToolCall{{ID: call, Type: "function", Name: name, Arguments: args}}}
}

func originSavedProbe(call string) providers.LLMResponse {
	command := `printf "ORIGIN_LOGIN:%s:END\n" "${GH_TOKEN+present}"`
	if runtime.GOOS == "windows" {
		command = `if (Test-Path Env:GH_TOKEN) { Write-Output "ORIGIN_LOGIN:present:END" } else { Write-Output "ORIGIN_LOGIN::END" }`
	}
	return originSavedTool(call, "bash", map[string]any{"command": command})
}

type originSavedModel struct{ world *originSavedWorld }

func (p originSavedModel) GetDefaultModel() string { return p.world.model.GetDefaultModel() }

func (p originSavedModel) Chat(ctx context.Context, msgs []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any) (*providers.LLMResponse, error) {
	w := p.world
	sid := tools.ToolTranscriptSessionID(ctx)
	w.model.mu.Lock()
	_, scripted := w.model.scripts[sid]
	w.model.mu.Unlock()
	if !scripted {
		meta, err := w.al.GetSessionStore().GetMeta(sid)
		if err != nil || meta == nil {
			return nil, fmt.Errorf("job model request lacks a real session: %w", err)
		}
		script := []providers.LLMResponse{originSavedProbe(originSavedCall)}
		if meta.TaskID != "" {
			script = append(script, originSavedTool("finish-saved-task", "goal_claim", map[string]any{"status": "blocked", "evidence": "The command probe completed; no further tool is needed."}))
		} else if meta.Type != session.SessionTypeScheduled {
			return nil, fmt.Errorf("unexpected unscripted job session %q", sid)
		}
		w.model.setScript(sid, append(script, wu5StopGW("command finished")))
	}
	return w.model.Chat(ctx, msgs, defs, model, opts)
}

func (w *originSavedWorld) result(sid, call string) string {
	w.model.mu.Lock()
	defer w.model.mu.Unlock()
	for _, messages := range w.model.prompts[sid] {
		for _, m := range messages {
			if m.Role == "tool" && m.ToolCallID == call {
				return m.Content
			}
		}
	}
	return ""
}

func (w *originSavedWorld) waitEnd(t *testing.T, sid string) {
	t.Helper()
	deadline := time.After(originSavedWait)
	for {
		select {
		case e := <-w.events.C:
			if end, ok := e.Payload.(agent.TurnEndPayload); e.Kind == agent.EventKindTurnEnd && ok && end.SessionID == sid {
				require.Equal(t, agent.TurnEndStatusCompleted, end.Status, "real command turn did not complete")
				return
			}
		case <-deadline:
			t.Fatal("no turn-completed event for the saved-job probe")
		}
	}
}

func (w *originSavedWorld) web(t *testing.T, sid, actor, text string) {
	t.Helper()
	message := wsHandlerHandleChatMessage{wc: &wsConn{userID: "fixture-person"}, chatID: sid, sessionID: sid, targetAgentID: actor, content: text, workspaceID: "sales"}
	message.buildInboundMessage()
	require.NoError(t, w.bus.PublishInbound(context.Background(), message.msg))
	w.waitEnd(t, sid)
}

func (w *originSavedWorld) connector(t *testing.T, text string) {
	t.Helper()
	edge := bus.NewMessageBus()
	defer edge.Close()
	adapter := channels.NewBaseChannel("telegram", nil, edge, nil)
	adapter.SetInstanceID(originSavedOff)
	ctx, cancel := context.WithTimeout(context.Background(), originSavedWait)
	defer cancel()
	require.NoError(t, adapter.HandleMessage(ctx, bus.Peer{Kind: bus.PeerDirect, ID: "fixture-chat"}, "", "fixture-person", "fixture-chat", text, nil, nil))
	select {
	case msg := <-edge.InboundChan():
		msg.SessionID, msg.ChatID = w.dev, w.dev
		require.NoError(t, w.bus.PublishInbound(ctx, msg))
	case <-ctx.Done():
		t.Fatal("the chat adapter did not publish the person's instruction")
	}
	w.waitEnd(t, w.dev)
}

func originSavedPerson(t *testing.T, handle http.HandlerFunc, method, url string, body any, status int) []byte {
	t.Helper()
	data, err := json.Marshal(body)
	require.NoError(t, err)
	r := httptest.NewRequest(method, url, bytes.NewReader(data))
	r.Header.Set("Content-Type", "application/json")
	r = r.WithContext(context.WithValue(r.Context(), UserContextKey{}, &config.UserConfig{Username: "fixture-person"}))
	response := httptest.NewRecorder()
	handle(response, r)
	require.Equal(t, status, response.Code, "real authenticated writer rejected the request")
	return response.Body.Bytes()
}

func (w *originSavedWorld) personTask(t *testing.T) string {
	t.Helper()
	const prompt = "Run the login environment command."
	body := fmt.Sprintf(`{"title":"Check the command environment","prompt":%q,"action":"llm","agent_id":"ops","workspace_id":"sales","criteria":%s,"dod":%s}`, prompt, validCriteriaJSON, validDoDJSON)
	var req gen.TaskCreateRequest
	require.NoError(t, json.Unmarshal([]byte(body), &req))
	var created gen.Task
	require.NoError(t, json.Unmarshal(originSavedPerson(t, w.api.HandleTasks, http.MethodPost, "/api/v1/tasks", req, http.StatusCreated), &created))
	stored, err := w.api.taskStore.Get(created.Id)
	require.NoError(t, err)
	require.Equal(t, "fixture-person", stored.CreatedBy)
	require.Equal(t, prompt, stored.Prompt)
	return created.Id
}

func (w *originSavedWorld) boardRun(t *testing.T, id string) (string, string) {
	t.Helper()
	saved, err := w.api.taskStore.Get(id)
	require.NoError(t, err)
	url := "/api/v1/tasks/" + id
	if saved.Status == task.StatusInbox {
		originSavedPerson(t, w.api.HandleTasks, http.MethodPatch, url, map[string]any{"status": "next"}, http.StatusOK)
	}
	var started gen.Task
	require.NoError(t, json.Unmarshal(originSavedPerson(t, w.api.HandleTasks, http.MethodPatch, url, map[string]any{"status": "in_progress"}, http.StatusOK), &started))
	saved, err = w.api.taskStore.Get(id)
	require.NoError(t, err)
	require.NotEmpty(t, saved.SessionID, "the Board start must bind a real task session")
	w.waitEnd(t, saved.SessionID)
	return saved.SessionID, w.result(saved.SessionID, originSavedCall)
}

func (w *originSavedWorld) cron(t *testing.T) *cron.CronService {
	t.Helper()
	cs := cron.NewCronService(filepath.Join(w.home, "cron", "origin-probe.json"))
	t.Cleanup(cs.Stop)
	runner := newScheduledRunner(w.al, agentCheckerFunc(func(id string) bool { inst, ok := w.al.GetRegistry().GetAgent(id); return ok && inst != nil }), w.bus, nil, w.al.GetConfig)
	runner.home = w.home
	cs.SetRunner(runner)
	w.api.cronService.Store(cs)
	return cs
}

func (w *originSavedWorld) fire(t *testing.T, cs *cron.CronService, id string) (string, string) {
	t.Helper()
	status, sid, err := cs.RunNow(id)
	require.NoError(t, err, "real cron dispatch did not complete")
	require.Equal(t, "ok", status)
	require.NotEmpty(t, sid)
	w.waitEnd(t, sid)
	return sid, w.result(sid, originSavedCall)
}

func originSavedReceipt(t *testing.T, result string, allowed bool) {
	t.Helper()
	present, absent := strings.Contains(result, "ORIGIN_LOGIN:present:END"), strings.Contains(result, "ORIGIN_LOGIN::END")
	if present == absent {
		t.Fatal("the actual saved-job command did not return exactly one login receipt")
	}
	if present != allowed {
		t.Errorf("command login present = %t, want %t", present, allowed)
	}
	if strings.Contains(result, originSavedLogin) {
		t.Error("the invented login was printed")
	}
	if allowed && strings.Contains(result, originSavedNote) {
		t.Error("allowed command must not carry a connected-program refusal note")
	}
}
