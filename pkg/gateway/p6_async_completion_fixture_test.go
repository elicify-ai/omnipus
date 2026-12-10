package gateway

// FIX-ROUND-1.md B1–B3: real loop -> real child -> real transcript/event tap
// and outbound bus -> real webchat channel -> real session hub. Only the paid
// provider edge is scripted. Gate files/barriers, never sleep timing, establish
// completion order and whether the foreground turn is still open.
import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/require"
)

const p6CompletionMarker = "P6_R1_ACTUAL_BACKGROUND_OUTPUT"
const p6CompletionCall = "p6-r1-real-background-call"

type p6CompletionProvider struct {
	command string
	ready   chan struct{}
	reply   chan struct{}
	raw     string
	step    int
}

func (p *p6CompletionProvider) Chat(ctx context.Context, messages []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.step++
	if p.step == 1 {
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
			ID: p6CompletionCall, Type: "function", Name: "bash",
			Arguments: map[string]any{"command": p.command, "run_in_background": true, "timeout_seconds": float64(60)},
		}}}, nil
	}
	if p.step != 2 {
		return nil, fmt.Errorf("fixture: unexpected provider call %d", p.step)
	}
	for _, message := range messages {
		if message.Role == "tool" {
			p.raw = message.Content
		}
	}
	close(p.ready)
	select {
	case <-p.reply:
		return &providers.LLMResponse{Content: "Foreground test reply.", FinishReason: "stop"}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (*p6CompletionProvider) GetDefaultModel() string { return "p6-no-paid-model" }

type p6CompletionFixture struct {
	t          *testing.T
	al         *agent.AgentLoop
	bus        *bus.MessageBus
	h          *WSHandler
	channel    *webchatChannel
	frames     chan []byte
	provider   *p6CompletionProvider
	sid        string
	gate       string
	turnDone   chan struct{}
	turnErr    error
	turnReply  sync.Once
	completion bool
	childID    string
}

func newP6CompletionFixture(t *testing.T, channel string, exit int, extraOutput ...string) *p6CompletionFixture {
	t.Helper()
	output := p6CompletionMarker
	if len(extraOutput) > 0 {
		output += extraOutput[0] // R1: real child output crosses the former 4096-character frame limit.
	}
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	// The agent may not inspect Omnipus's internal home in any mode. The
	// test's process gate belongs in a separate, unprotected filesystem edge.
	gate := filepath.Join(t.TempDir(), "release-child")
	// Native shell on the three supported platforms; the child only reads
	// this gate and writes stdout, so no external service or runtime is used.
	command := fmt.Sprintf("while [ ! -f %q ]; do sleep 0.05; done; printf '%s\\n'; exit %d", gate, output, exit)
	if runtime.GOOS == "windows" {
		quoted := strings.ReplaceAll(gate, "'", "''")
		command = fmt.Sprintf("while (-not (Test-Path -LiteralPath '%s')) { Start-Sleep -Milliseconds 50 }; Write-Output '%s'; exit %d", quoted, output, exit)
	}
	p := &p6CompletionProvider{command: command, ready: make(chan struct{}), reply: make(chan struct{})}
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{Home: filepath.Join(home, "agents"), DefaultModel: config.DefaultModel{Model: p.GetDefaultModel()}, MaxTokens: 4096, MaxToolIterations: 4},
			List:     []config.AgentConfig{{ID: "mia", Type: config.AgentTypeCustom}},
		},
		Sandbox: config.OmnipusSandboxConfig{Mode: config.SandboxModeOff, ToolPolicies: map[string]string{"bash": "allow"}},
	}
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustAgentLoop(t, cfg, msgBus, p)
	store := al.GetSessionStore()
	meta, err := store.NewSession(session.SessionTypeChat, channel, "mia")
	require.NoError(t, err)
	workspace := testHarnessWorkspaceMembershipID
	require.NoError(t, store.SetMeta(meta.ID, session.MetaPatch{WorkspaceID: &workspace}))
	lifecycle := al.GetSessionLifecycleStore()
	require.NoError(t, lifecycle.Persist(&session.LifecycleRecord{
		SessionID: meta.ID, Generation: 1, State: session.LifecycleRunning,
		OwnerScopeKind: session.OwnerScopeHuman, WorkspaceID: workspace, AgentID: "mia",
		Origin: &session.Origin{Kind: session.OriginKindChat},
	}))
	al.SetSteerAudienceDeps(agent.NewSteerAudienceResolver(agent.NewSteerRecordClassifier(lifecycle, store)), steer.NopBoundaryObserver{}, agent.NewSteerUpwardDeliverer())
	h := makeMinimalHandler()
	h.agentLoop, h.msgBus = al, msgBus
	wc, frames := makeForwarderTestConn(128)
	bindTestConnToSession(h, meta.ID, meta.ID, wc)
	al.SetEventSyncTap(h.hubSyncTap)
	f := &p6CompletionFixture{t: t, al: al, bus: msgBus, h: h, channel: newWebchatChannel(h), frames: frames, provider: p, sid: meta.ID, gate: gate, turnDone: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		// Release both real participants and join before the loop/store/temp
		// directory is closed, including assertion-failure cleanup.
		f.releaseChild()
		f.turnReply.Do(func() { close(p.reply) })
		cancel()
		select {
		case <-f.turnDone:
		case <-time.After(12 * time.Second):
			t.Error("HARNESS: foreground turn did not join")
		}
		if f.childID != "" && !f.completion {
			select {
			case <-msgBus.InboundChan():
			case <-time.After(12 * time.Second):
				t.Error("HARNESS: child completion did not settle")
			}
		}
		al.SetEventSyncTap(nil)
	})
	go func() {
		defer close(f.turnDone)
		_, f.turnErr = al.ProcessScheduled(ctx, "mia", f.sid, "Run this background command.", channel, f.sid)
	}()
	select {
	case <-p.ready:
	case <-f.turnDone:
		t.Fatalf("HARNESS: turn ended before real bash dispatch: %v", f.turnErr)
	case <-time.After(12 * time.Second):
		t.Fatal("HARNESS: real bash dispatch did not reach the provider result")
	}
	var dispatch generated.BashSessionResult
	require.NoError(t, json.Unmarshal([]byte(p.raw), &dispatch), "HARNESS: real bash dispatch result: %s", p.raw)
	f.childID = dispatch.SessionId
	require.NotEmpty(t, f.childID, "HARNESS: fixture must own a real background child: %s", p.raw)
	require.Equal(t, "running", dispatch.Status)
	f.drainFrames() // remove setup/prompt/tool frames, not completion frames
	return f
}

func (f *p6CompletionFixture) releaseChild() {
	f.t.Helper()
	require.NoError(f.t, os.WriteFile(f.gate, []byte("release"), 0o600))
}
func (f *p6CompletionFixture) finishTurn() {
	f.t.Helper()
	f.turnReply.Do(func() { close(f.provider.reply) })
	select {
	case <-f.turnDone:
		require.NoError(f.t, f.turnErr, "HARNESS: foreground turn must settle before injecting storage failure")
	case <-time.After(12 * time.Second):
		f.t.Fatal("HARNESS: foreground turn did not finish")
	}
}
func (f *p6CompletionFixture) complete() bus.InboundMessage {
	f.t.Helper()
	f.releaseChild()
	select {
	case wake := <-f.bus.InboundChan():
		f.completion = true
		require.Equal(f.t, "async:bash", wake.Sender.CanonicalID)
		require.Equal(f.t, f.sid, wake.AsyncTranscriptSessionID)
		require.Contains(f.t, wake.Content, p6CompletionMarker, "instrument: actual child output reached its completion callback")
		return wake // Notify runs after persistence, notice emission and outbound publish.
	case <-time.After(12 * time.Second):
		f.t.Fatal("HARNESS: actual child did not complete")
		return bus.InboundMessage{}
	}
}
func (f *p6CompletionFixture) drainFrames() []map[string]any {
	f.t.Helper()
	var result []map[string]any
	for {
		select {
		case raw := <-f.frames:
			var frame map[string]any
			require.NoError(f.t, json.Unmarshal(raw, &frame))
			result = append(result, frame)
		default:
			return result
		}
	}
}
func (f *p6CompletionFixture) sendOutbound() []bus.OutboundMessage {
	f.t.Helper()
	var messages []bus.OutboundMessage
	for {
		select {
		case message := <-f.bus.OutboundChan():
			messages = append(messages, message)
			if message.Channel == "webchat" {
				require.NoError(f.t, f.channel.Send(context.Background(), message))
			}
		default:
			return messages
		}
	}
}
