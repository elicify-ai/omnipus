// shell_rule_allow_test.go: ADR-092 D3 allow rules at the "ask" prompt.
// An allow rule on every segment replaces the retired exec allowlist: the
// classic Ask prompt is skipped. An allow rule does not bypass filesystem refusals.

package agent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// outsideWriteRefusalText2305 is the refusal for a shell write outside the
// workspace and the connected folders, on every system with and without the
// lock.
const outsideWriteRefusalText2305 = "This folder isn't connected. Connect the folder to the workspace first; then it works."

func ruleTurnState(t *testing.T, rules []shellrule.Rule) (*AgentLoop, *turnState) {
	t.Helper()
	al := newGateTestLoopWithRules(t, rules)
	inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok)
	return al, &turnState{agent: inst, agentID: testDefaultAgentID}
}

func bashArgs(cmd string) map[string]any { return map[string]any{"command": cmd} }

func TestBashRulesSettlePrompt_AllSegmentsAllowedSkipsPrompt(t *testing.T) {
	_, ts := ruleTurnState(t, []shellrule.Rule{
		{Action: shellrule.ActionAllow, Binary: "echo"},
		{Action: shellrule.ActionAllow, Binary: "true"},
	})
	assert.True(t, bashCommandRuleVerdict(ts, "bash", bashArgs("echo hi && true")).settlesPrompt())
	assert.False(t, bashCommandRuleVerdict(ts, "not_bash", bashArgs("echo hi")).settlesPrompt(), "only bash consults D3")
}

func TestBashRulesSettlePrompt_UnmatchedSegmentStillPrompts(t *testing.T) {
	_, ts := ruleTurnState(t, []shellrule.Rule{{Action: shellrule.ActionAllow, Binary: "echo"}})
	assert.False(t, bashCommandRuleVerdict(ts, "bash", bashArgs("echo hi && true")).settlesPrompt())
	assert.False(t, bashCommandRuleVerdict(ts, "bash", bashArgs("true")).settlesPrompt())
}

func TestBashRulesSettlePrompt_AllowPlusDenyIsRefused(t *testing.T) {
	_, ts := ruleTurnState(t, []shellrule.Rule{
		{Action: shellrule.ActionAllow, Binary: "echo"},
		{Action: shellrule.ActionDeny, Binary: "true"},
	})
	require.True(t, bashCommandRuleVerdict(ts, "bash", bashArgs("echo hi; true")).settlesPrompt(),
		"a deny segment settles the call without a prompt: the tool refuses it")

	tool, ok := ts.agent.Tools.Get("bash")
	require.True(t, ok)
	ctx := tools.WithAgentID(context.Background(), testDefaultAgentID)
	res := tool.Execute(tools.WithTranscriptSessionID(ctx, "s"), bashArgs("echo hi; true"))
	require.NotNil(t, res)
	assert.True(t, res.IsError)
	assert.Contains(t, res.ForLLM, "operator rule")
}

// An allow rule settles the upfront prompt. It does not let Auto write to an
// unconnected outside folder: the write is refused on every system.
func TestAllowRule_SettlesPromptButAutoRefusesNewOutsideFileWithLinuxLock(t *testing.T) {
	if runtime.GOOS == "linux" {
		// Use shared temp, whose blanket write grant is narrowed per turn,
		// rather than a custom TMPDIR that may itself have a write grant.
		t.Setenv("TMPDIR", "/tmp")
	}
	withKernelSandbox(t)
	al := newGateTestLoopCfg(t, func(c *config.Config) {
		c.Agents.Defaults.RestrictToWorkspace = true // the shipped default (workspace_path_guard)
		c.Sandbox.ToolPolicies = map[string]string{"bash": "ask"}
		c.Sandbox.AutoApprove = true
		c.Sandbox.CommandRules = []shellrule.Rule{{Action: shellrule.ActionAllow, Binary: "touch"}}
	})
	inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok)
	ts := &turnState{agent: inst, agentID: testDefaultAgentID}
	outside, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(outside, "writable-control"), []byte("control"), 0o600),
		"the test user must be able to create a file in the target folder")
	target := filepath.Join(outside, "new-file")
	_, err = os.Lstat(target)
	require.ErrorIs(t, err, os.ErrNotExist, "the requested file must be new")
	// Keep the target an argument to the allowed binary, not a redirection.
	cmd := "touch '" + strings.ReplaceAll(target, "'", `'\''`) + "'"
	require.True(t, bashCommandRuleVerdict(ts, "bash", bashArgs(cmd)).fullyAllowedSettlesPrompt(),
		"the operator's allow rule must settle the upfront question")

	approver := &countingApprover{}
	al.SetToolApprover(approver)
	tool, ok := ts.agent.Tools.Get("bash")
	require.True(t, ok)
	ctx := tools.WithAgentID(context.Background(), testDefaultAgentID)
	ctx = tools.WithTranscriptSessionID(ctx, "allow-probe")
	res := tool.Execute(withPinnedShellMode(ctx, tools.ShellModeAuto), bashArgs(cmd))
	require.NotNil(t, res)
	assert.Zero(t, approver.calls.Load(), "refusing an outside write must not ask for approval")
	assert.True(t, res.IsError, "the tool must refuse the command")
	assert.Nil(t, res.ExitCode, "the refusal must come before any child starts")
	assert.Equal(t, outsideWriteRefusalText2305, res.ForLLM)
	_, err = os.Lstat(target)
	assert.ErrorIs(t, err, os.ErrNotExist, "the refused command must not create the file")
}

// TestRunTurn_AllowRuleSkipsAskPrompt drives a real turn: bash policied ask,
// Auto-approve off, and an allow rule for the command. The loop's approver
// is never consulted; without the rule it is consulted once.
func TestRunTurn_AllowRuleSkipsAskPrompt(t *testing.T) {
	for _, tc := range []struct {
		name      string
		rules     []shellrule.Rule
		wantCalls int
	}{
		{"allow rule", []shellrule.Rule{{Action: shellrule.ActionAllow, Binary: "echo"}}, 0},
		{"no rule", nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, _ := baseLoopDenialTestConfig(t)
			cfg.Sandbox.ToolPolicies = map[string]string{"bash": "ask"}
			cfg.Sandbox.AutoApprove = false
			cfg.Sandbox.CommandRules = tc.rules
			provider := testutil.NewScenario().WithToolCall("bash", `{"command":"echo hi"}`).WithText("done")
			al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
			defer al.Close()
			setAskPolicyForAllAgents(t, al, "bash", config.ToolPolicyAsk)
			approver := &countingDenyApprover{reason: "user"}
			al.SetToolApprover(approver)

			_, err := al.processDirectPrimaryForTest(context.Background(), "run echo", "allow-rule-turn")
			require.NoError(t, err)
			assert.Equal(t, tc.wantCalls, approver.callCount())
		})
	}
}
