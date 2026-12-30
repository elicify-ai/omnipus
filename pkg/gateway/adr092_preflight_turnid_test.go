// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// A command-rule approval raised inside the real shell tool must carry the
// turn ID independently observed from the live agent loop's turn-start event.
package gateway

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
)

const adr092TurnIDTestAgentID = "mia"

// adr092TurnIDProvider scripts one real shell call followed by a final response.
type adr092TurnIDProvider struct {
	command string
}

func (p *adr092TurnIDProvider) Chat(
	_ context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	conversation, err := gatewayConversationBeforeVolatileTail(msgs)
	if err != nil {
		return nil, err
	}
	if conversation[len(conversation)-1].Role == "tool" {
		return &providers.LLMResponse{Content: "done"}, nil
	}
	return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
		ID: "call-bash-rule", Type: "function", Name: "bash",
		Arguments: map[string]any{"command": p.command},
	}}}, nil
}

func (p *adr092TurnIDProvider) GetDefaultModel() string { return "test-model" }

func TestADR092Preflight_BashD7Escalation_CarriesRealTurnID(t *testing.T) {
	agentHome := filepath.Join(t.TempDir(), "home")
	require.NoError(t, os.MkdirAll(agentHome, 0o700))
	bin, command := "echo", "echo turn-id-probe"
	if runtime.GOOS == "windows" {
		bin, command = "whoami.exe", "whoami.exe"
	}

	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080, DevModeBypass: true},
		Sandbox: config.OmnipusSandboxConfig{
			AutoApprove:  true,
			ToolPolicies: map[string]string{"bash": "allow"},
			CommandRules: []shellrule.Rule{{Binary: bin, Action: shellrule.ActionAsk}},
		},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				// Home MUST be set here too (not only on the List entry
				// below): a bare config.Config{} literal that never
				// populates Agents.Defaults.Home resolves NewAgentLoop's
				// shared session/task store at
				// filepath.Dir(cfg.AgentHomeBasePath()) == filepath.Dir("")
				// == "." — writing real session data straight into this
				// package's own source directory (pkg/gateway/sessions/)
				// instead of the isolated temp dir. See .gitignore's
				// pkg/agent/sessions/ entry, which documents the identical
				// trap in pkg/agent's own tests.
				Home:              agentHome,
				DefaultModel:      config.DefaultModel{Model: "test-model"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
			List: []config.AgentConfig{{ID: adr092TurnIDTestAgentID, Home: agentHome}},
		},
	}
	msgBus := bus.NewMessageBus()
	provider := &adr092TurnIDProvider{command: command}
	al := mustAgentLoop(t, cfg, msgBus, provider)

	// Independent oracle: the turn's own id, read off the event bus — a
	// completely separate production code path from the approval frame.
	sub := al.SubscribeEvents(16)
	t.Cleanup(func() { al.UnsubscribeEvents(sub.ID) })

	reg := newApprovalRegistryV2(64, 300*time.Second)
	reg.terminalRetention = 0
	handler := newWSHandler(msgBus, al, "")
	handler.approvalRegV2 = reg
	al.SetToolApprover(newPolicyApproverAdapter(reg, handler))

	runCtx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go al.Run(runCtx)
	t.Cleanup(handler.Wait)

	tabs := apprResAttachConns(t, handler, 1)
	callerConn := makeTestConn()

	handler.handleChatMessageWithClientID(
		context.Background(), "adr092-turnid-chat", "", "please run the probe command",
		adr092TurnIDTestAgentID, nil, "", "", "client-turnid-1", nil, callerConn,
	)

	// Capture the turn's real id from the event bus BEFORE consuming the
	// approval frame, so a slow/dropped turn_start event fails loudly here
	// rather than the frame-comparison silently matching two empty strings.
	var capturedTurnID string
	deadline := time.After(5 * time.Second)
capture:
	for {
		select {
		case ev := <-sub.C:
			if ev.Kind == agent.EventKindTurnStart && ev.Meta.AgentID == adr092TurnIDTestAgentID {
				capturedTurnID = ev.Meta.TurnID
				break capture
			}
		case <-deadline:
			t.Fatal("timed out waiting for the turn's own turn_start event")
		}
	}
	require.NotEmpty(t, capturedTurnID, "fixture: the loop's own turn id must itself be non-empty")

	frame := apprResReadFrame(t, tabs[0], "tool_approval_required")
	assert.Equal(t, "bash", frame["tool_name"])
	args, ok := frame["args"].(map[string]any)
	require.True(t, ok, "the real approval frame must carry the command arguments")
	require.Equal(t, command, args["command"])
	require.Equal(t, "rule_ask", args["adr092_kind"], "the operator Ask rule must raise the card")

	turnIDFromFrame, _ := frame["turn_id"].(string)
	assert.NotEmpty(t, turnIDFromFrame,
		"D-03: the tool_approval_required frame's turn_id must be non-empty — an empty value "+
			"fails contracts/components/schemas/ToolApprovalRequiredFrame.yaml's minLength:1 and "+
			"is silently dropped by the SPA's generated Zod schema before it ever reaches "+
			"useToolApprovalStore.enqueue, leaving the bash call hanging on \"Running...\" "+
			"(reproduces UAT tester t5, session session_01M390ZHHGPP4M3J6MSKJRM003)")
	assert.Equal(t, capturedTurnID, turnIDFromFrame,
		"the approval frame's turn_id must be the SAME id the loop's own event bus recorded "+
			"for this turn, not a placeholder or a different turn's id")

	// Let the turn finish cleanly: approve the escalation.
	approvalID, _ := frame["approval_id"].(string)
	require.NotEmpty(t, approvalID)
	resolved, gone := reg.resolve(approvalID, ApprovalActionApprove, false)
	require.True(t, resolved && !gone, "the pending approval must resolve")

	deadline = time.After(5 * time.Second)
	for {
		select {
		case ev := <-sub.C:
			if ev.Kind == agent.EventKindTurnEnd && ev.Meta.AgentID == adr092TurnIDTestAgentID {
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for the turn to end after approval")
		}
	}
}
