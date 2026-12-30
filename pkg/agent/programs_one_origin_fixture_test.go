package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/channels"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/programs"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

const (
	oneOriginOff   = "telegram-off"
	oneOriginOn    = "telegram-on"
	oneOriginWait  = 15 * time.Second // Watchdog only; events determine the order.
	oneOriginNote  = "Connected programs were not used for this command:"
	oneOriginLogin = "fictional-gh-one-origin"
)

type oneOriginWorld struct {
	al    *AgentLoop
	bus   *bus.MessageBus
	model *wu5ScriptedProvider
	lead  string
}

func newOneOriginWorld(t *testing.T, auto bool) *oneOriginWorld {
	t.Helper()
	stubMemory(t, false, true)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OMNIPUS_HOME", home)
	for _, key := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		t.Setenv(key, "")
		require.NoError(t, os.Unsetenv(key))
	}
	seedWU5WorkspaceMembership(t, home, "sales", "dev")
	require.NoError(t, os.MkdirAll(filepath.Join(home, "workspaces", "sales", "work"), 0o700))
	require.NoError(t, workspace.SaveDelegation(home, "sales", []workspace.DelegationEdge{{FromAgent: "dev", ToAgent: "dev"}}))
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Home = filepath.Join(home, "agents")
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "test-model"}
	cfg.Agents.List = []config.AgentConfig{{ID: "dev", Name: "Dev", Type: config.AgentTypeCustom, Programs: []string{"github"}}}
	cfg.Sandbox.ToolPolicies["bash"] = "allow"
	cfg.Sandbox.ToolPolicies["delegate"] = "allow"
	cfg.Sandbox.AutoApprove, cfg.Sandbox.GodMode = auto, false
	if auto {
		cfg.Sandbox.ToolPolicies["bash"] = "ask"
	}
	cfg.Channels = map[string]config.ChannelInstanceConfig{}
	for id, allowed := range map[string]bool{oneOriginOff: false, oneOriginOn: true} {
		cfg.Channels[id] = config.ChannelInstanceConfig{Type: "telegram", WorkspaceID: "sales", Identity: &config.ChannelIdentity{Kind: "agent", ID: "dev"}, ProgramsAllowed: allowed}
	}
	b := bus.NewMessageBus()
	t.Cleanup(b.Close)
	p := newWU5ScriptedProvider()
	al := mustNewAgentLoop(t, cfg, b, p)
	t.Cleanup(al.Close)
	store := credentials.NewStore(filepath.Join(home, "credentials.json"))
	require.NoError(t, store.UnlockWithKey(bytes.Repeat([]byte{0x39}, 32)))
	t.Cleanup(store.Close)
	al.WireSysagentDeps(&systools.Deps{Home: home, GetCfg: al.GetConfig, CredStore: store})
	al.SetSessionMessagingStores(session.NewMessageInboxStore(filepath.Join(home, "session_messages")), session.NewLifecycleStore(filepath.Join(home, "session_lifecycle")))
	epochDir := filepath.Join(home, "boot_epoch")
	require.NoError(t, os.MkdirAll(epochDir, 0o700))
	epoch := session.NewBootEpochStore(epochDir)
	_, err := epoch.Mint()
	require.NoError(t, err)
	al.SetBootEpochStore(epoch)
	al.SetSteerAudienceDeps(NewSteerAudienceResolver(NewSteerRecordClassifier(al.GetSessionLifecycleStore(), al.GetSessionStore())), steer.NopBoundaryObserver{}, NewSteerUpwardDeliverer())
	al.SetSteerSessionLauncher(NewSteerLauncher(al))
	oneOriginConnect(t, home, al, store)
	meta, err := al.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", "dev")
	require.NoError(t, err)
	workspaceID := "sales"
	require.NoError(t, al.GetSessionStore().SetMeta(meta.ID, session.MetaPatch{WorkspaceID: &workspaceID}))
	return &oneOriginWorld{al: al, bus: b, model: p, lead: meta.ID}
}

func oneOriginConnect(t *testing.T, home string, al *AgentLoop, store *credentials.Store) {
	t.Helper()
	bin := t.TempDir()
	name, script := "gh", fmt.Sprintf("#!/bin/sh\n[ \"$GH_TOKEN\" = %q ] || exit 9\nprintf 'fixture-account\\n'\n", oneOriginLogin)
	if runtime.GOOS == "windows" {
		name, script = "gh.cmd", "@echo off\r\nif not \"%GH_TOKEN%\"==\""+oneOriginLogin+"\" exit /b 9\r\necho fixture-account\r\n"
	}
	require.NoError(t, os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	svc := programs.NewService(al.GetConfig, func() (*credentials.Store, error) { return store, nil }, filepath.Join(home, "programs", "connections.json"))
	_, err := svc.Publish("github", oneOriginLogin, nil, nil)
	if err != nil {
		t.Fatal("could not connect the invented program login")
	}
	svc.Wait()
	require.Equal(t, "connected", svc.Connection("github").State)
}

func (w *oneOriginWorld) input(t *testing.T, source, text string) bus.InboundMessage {
	t.Helper()
	if source == "web" {
		msg, err := w.al.ordinaryRedirectMessage(w.lead, text, "fixture-person", "web", "")
		require.NoError(t, err)
		return msg
	}
	// Use the platform adapter's real message producer. Address its message to
	// the shared conversation, as a bound chat does at the routing boundary.
	edge := bus.NewMessageBus()
	defer edge.Close()
	channel := channels.NewBaseChannel("telegram", nil, edge, nil)
	channel.SetInstanceID(source)
	ctx, cancel := context.WithTimeout(context.Background(), oneOriginWait)
	defer cancel()
	require.NoError(t, channel.HandleMessage(ctx, bus.Peer{Kind: bus.PeerDirect, ID: "fixture-peer"}, "", "fixture-person", "fixture-peer", text, nil, nil))
	select {
	case msg := <-edge.InboundChan():
		msg.SessionID, msg.ChatID = w.lead, w.lead
		return msg
	case <-ctx.Done():
		t.Fatal("the chat adapter did not publish the person's message")
		return bus.InboundMessage{}
	}
}

func (w *oneOriginWorld) run(t *testing.T, msg bus.InboundMessage) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), oneOriginWait)
	defer cancel()
	_, _, err := w.al.processMessage(ctx, msg)
	if err != nil {
		t.Fatal("the inbound message did not finish its turn")
	}
}

func oneOriginProbe(call string) providers.LLMResponse {
	// Report whether the login was set without echoing any part of it.
	command := `printf "ORIGIN_LOGIN:%s:END\n" "${GH_TOKEN+present}"`
	if runtime.GOOS == "windows" {
		command = `if (Test-Path Env:GH_TOKEN) { Write-Output "ORIGIN_LOGIN:present:END" } else { Write-Output "ORIGIN_LOGIN::END" }`
	}
	return wu5BashCall(call, command)
}

func (w *oneOriginWorld) scriptProbe(call string) {
	w.model.setScript(w.lead, []providers.LLMResponse{oneOriginProbe(call), wu5Stop("command finished")})
}

func oneOriginCheck(t *testing.T, result string, allowed bool, connector string) {
	t.Helper()
	present := strings.Contains(result, "ORIGIN_LOGIN:present:END")
	absent := strings.Contains(result, "ORIGIN_LOGIN::END")
	if present == absent {
		t.Fatal("the real command did not return exactly one login receipt")
	}
	if present != allowed {
		t.Errorf("command login present = %t, want %t", present, allowed)
	}
	if strings.Contains(result, oneOriginLogin) {
		t.Error("the invented login was printed")
	}
	notes := strings.Count(result, oneOriginNote)
	if allowed {
		if notes != 0 {
			t.Error("allowed command must not carry a connected-program refusal note")
		}
		return
	}
	if notes != 1 || !strings.Contains(result, "work that came from "+connector+".") {
		t.Errorf("withheld command must carry one refusal note naming %s", connector)
	}
}

func oneOriginDelegate(call string) providers.LLMResponse {
	return providers.LLMResponse{ToolCalls: []providers.ToolCall{{ID: call, Type: "function", Name: "delegate", Arguments: map[string]any{"action": "run", "agent_id": "dev", "task": "Run the command and report back."}}}}
}

type oneOriginBarrier struct {
	entered, release chan struct{}
	start, stop      sync.Once
}

func oneOriginHold(t *testing.T) *oneOriginBarrier {
	t.Helper()
	gate := &oneOriginBarrier{entered: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(gate.open)
	return gate
}

func (g *oneOriginBarrier) open() { g.stop.Do(func() { close(g.release) }) }
func (g *oneOriginBarrier) wait(ctx context.Context) error {
	g.start.Do(func() { close(g.entered) })
	select {
	case <-g.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func oneOriginAwait(t *testing.T, signal <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(oneOriginWait):
		t.Fatalf("missing runtime event: %s", what)
	}
}

type oneOriginModel struct {
	*wu5ScriptedProvider
	before func(context.Context, string, int) error
}

func (p oneOriginModel) Chat(ctx context.Context, msgs []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any) (*providers.LLMResponse, error) {
	sid := tools.ToolTranscriptSessionID(ctx)
	if sid == "" {
		return nil, errors.New("model request has no session identity")
	}
	if err := p.before(ctx, sid, p.callCount(sid)); err != nil {
		return nil, err
	}
	return p.wu5ScriptedProvider.Chat(ctx, msgs, defs, model, opts)
}

func (w *oneOriginWorld) observeModel(t *testing.T, before func(context.Context, string, int) error) {
	t.Helper()
	inst, ok := w.al.GetRegistry().GetAgent("dev")
	require.True(t, ok)
	inst.Provider = oneOriginModel{wu5ScriptedProvider: w.model, before: before}
}
