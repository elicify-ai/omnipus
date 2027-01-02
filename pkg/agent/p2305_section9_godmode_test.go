package agent

// #2305 part one, section 9 numbers 3 and 7.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

var p2305GodModeAskList = []string{
	"delete_workspace", "connect_channel", "configure_channel", "enable_channel",
	"set_channel_outbound", "connect_mailbox", "send_email", "reply",
	"add_mcp_server", "remove_mcp_server", "remove_secret", "select_secret_version",
}

// p2305GodModeListedTurn drives one chat turn under active God Mode in which
// the model calls toolName once. The global ceiling and the agent's own policy
// both store policy. The approver declines any card it receives.
func p2305GodModeListedTurn(t *testing.T, toolName, policy string) (*autoRecordingApprover, *autoStubTool, *testutil.ScenarioProvider) {
	t.Helper()
	scripted := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("p2305-god-key", toolName, "{}")}).
		WithText("done")
	wrapped := func(c *config.Config) {
		c.Sandbox.GodMode = true
		c.Sandbox.ToolPolicies = map[string]string{toolName: policy}
		if len(c.Agents.List) == 0 {
			c.Agents.List = []config.AgentConfig{{ID: "mia"}}
		}
		c.Agents.List[0].Tools = &config.AgentToolsCfg{
			Builtin: config.AgentBuiltinToolsCfg{Policies: map[string]config.ToolPolicy{toolName: config.ToolPolicy(policy)}},
		}
		offerToolLevels(c, toolName)
	}
	al := newAutoTestLoop(t, scripted, false, wrapped)
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	inst.Tools.Unregister(toolName)
	stub := &autoStubTool{name: toolName}
	inst.Tools.Register(stub)
	offerToolLevels(al.GetConfig(), toolName)
	approver := &autoRecordingApprover{approve: false}
	al.SetToolApprover(approver)
	_, err := al.processDirectPrimaryForTest(context.Background(), "use the tool", "p2305-godmode-list")
	require.NoError(t, err)
	return approver, stub, scripted
}

// Section 9 number 3: every tool of the God Mode list — Ask asks, Deny
// refuses, a person's own Allow runs (not for set_channel_outbound, which
// still asks with a stored Allow); one tool that is not on the list runs.
func TestP2305Section9_3_GodModeListTools(t *testing.T) {
	withKernelSandbox(t)
	withGodModeAvailable(t, true)
	for _, name := range p2305GodModeAskList {
		t.Run("ask/"+name, func(t *testing.T) {
			approver, stub, provider := p2305GodModeListedTurn(t, name, "ask")
			assert.Equal(t, 1, approver.countFor(name), "a God Mode list tool set to Ask asks in God Mode")
			assert.Zero(t, stub.calls.Load(), "the declined call must not run")
			assert.Contains(t, toolResultText(t, provider, "p2305-god-key"), "permission_denied")
		})
		t.Run("deny/"+name, func(t *testing.T) {
			approver, stub, provider := p2305GodModeListedTurn(t, name, "deny")
			assert.Zero(t, approver.countFor(name), "Deny refuses without a card")
			assert.Zero(t, stub.calls.Load(), "the denied call must not run")
			assert.Contains(t, toolResultText(t, provider, "p2305-god-key"), "permission_denied")
		})
		if name == "set_channel_outbound" {
			t.Run("allow_still_asks/"+name, func(t *testing.T) {
				approver, stub, provider := p2305GodModeListedTurn(t, name, "allow")
				assert.Equal(t, 1, approver.countFor(name), "set_channel_outbound always asks; a stored Allow does not settle it")
				assert.Zero(t, stub.calls.Load())
				assert.Contains(t, toolResultText(t, provider, "p2305-god-key"), "permission_denied")
			})
			continue
		}
		t.Run("allow/"+name, func(t *testing.T) {
			approver, stub, provider := p2305GodModeListedTurn(t, name, "allow")
			assert.Zero(t, approver.countFor(name), "a person's own Allow runs without a card")
			assert.Equal(t, int32(1), stub.calls.Load(), "the allowed call runs once")
			assert.Contains(t, toolResultText(t, provider, "p2305-god-key"), "stub "+name+" ran")
		})
	}
	t.Run("unlisted_tool_runs", func(t *testing.T) {
		// delete_task is on the Auto ask-list but not on the God Mode list.
		approver, stub, provider := p2305GodModeListedTurn(t, "delete_task", "ask")
		assert.Zero(t, approver.countFor("delete_task"), "a tool outside the God Mode list runs under God Mode")
		assert.Equal(t, int32(1), stub.calls.Load())
		assert.Contains(t, toolResultText(t, provider, "p2305-god-key"), "stub delete_task ran")
	})
}

// Section 9 number 7: God Mode on, a task with Auto off — update_agent runs,
// send_email shows one card.
func TestP2305Section9_7_GodModeTaskAutoOff(t *testing.T) {
	withKernelSandbox(t)
	withGodModeAvailable(t, true)
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{
			autoToolCall("p2305-s97-agent", "update_agent", "{}"),
			autoToolCall("p2305-s97-mail", "send_email", "{}"),
		}).
		WithText("fixture turn settled")
	al := newAutoTestLoop(t, provider, false, func(cfg *config.Config) {
		cfg.Sandbox.GodMode = true
		cfg.Agents.List = append(cfg.Agents.List, judgeAgentConfigForTaskTests(t))
	})
	stubs := installAutoStubs(t, al, "mia", []string{"update_agent", "send_email"})
	approver := &autoRecordingApprover{approve: false}
	al.SetToolApprover(approver)
	final := p2305RunTaskOnce(t, al, "p2305-9-7-task", true, "Change the agent and send the email.")
	t.Logf("task ended %q: %s", final.Status, final.Result)
	assert.Equal(t, 1, approver.countFor("send_email"), "send_email on the God Mode list still asks in a task with Auto off")
	assert.Zero(t, approver.countFor("update_agent"), "update_agent is not on the God Mode list and runs")
	cards := approver.requests()
	require.Len(t, cards, 1, "exactly the send_email card")
	assert.Equal(t, "send_email", cards[0].ToolName)
	assert.Equal(t, int32(1), stubs["update_agent"].calls.Load(), "update_agent ran under God Mode")
	assert.Zero(t, stubs["send_email"].calls.Load(), "the declined send_email did not run")
}
