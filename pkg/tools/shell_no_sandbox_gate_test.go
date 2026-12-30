package tools

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/shellrule"
)

// #2305 FR-009: the no-sandbox ask gate is gone. Ordinary commands under
// Auto run without a card, with or without a kernel lock; destructive steps
// still ask; an operator ask rule still asks with the real turn ID; operator
// allow rules still run. Only the checks whose demand still holds remain here.

func TestEnforceShellPermissionMode_NoSandbox_ReadOnlyCommandsRunWithZeroCalls(t *testing.T) {
	cases := []string{
		"ls", "cat notes/x", "git status",
		"true", "false", ":", "exit 0", "true; echo $?",
	}
	for _, cmd := range cases {
		t.Run(cmd, func(t *testing.T) {
			tool, ctx, requester, _ := permTestFixtureNoSandbox(t, ShellModeAuto, true)
			perm, result := tool.enforceShellPermissionMode(ctx, cmd)
			require.Nil(t, result, "a read-only command must never be refused: %q", cmd)
			require.NotNil(t, perm)
			assert.Equal(t, 0, requester.callCount(), "%q: a read-only command must run with zero approver calls, no sandbox", cmd)
		})
	}
}

// #2305 FR-009 replaced "non-read-only commands ask exactly once" with
// "ordinary Auto commands run without a card"; a destructive step still asks.
func TestEnforceShellPermissionMode_NoSandbox_NonReadOnlyCommandsRunWithoutCard(t *testing.T) {
	cases := []string{"touch notes/x", "bash -c \"echo\"", "echo hi > notes/y", "true && touch x"}
	for _, cmd := range cases {
		t.Run(cmd, func(t *testing.T) {
			tool, ctx, requester, _ := permTestFixtureNoSandbox(t, ShellModeAuto, true)
			perm, result := tool.enforceShellPermissionMode(ctx, cmd)
			require.Nil(t, result, "an ordinary Auto command runs without a card: %q", cmd)
			require.NotNil(t, perm)
			assert.Equal(t, 0, requester.callCount(), "%q: no card under Auto", cmd)
		})
	}
	t.Run("destructive_still_asks", func(t *testing.T) {
		tool, ctx, requester, _ := permTestFixtureNoSandbox(t, ShellModeAuto, false)
		outside, err := filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, err)
		victim := filepath.Join(outside, "fixture.txt")
		require.NoError(t, os.WriteFile(victim, []byte("keep"), 0o600))
		command := "rm " + strconv.Quote(victim)
		result := tool.Execute(ctx, map[string]any{"command": command})
		require.Equal(t, 1, requester.callCount(), "a full-path outside delete still asks without the lock")
		require.Equal(t, command, requester.lastArg["command"])
		require.Equal(t, "destructive", requester.lastArg["adr092_kind"])
		require.True(t, result.IsError, "the person denied this outside delete")
		require.Nil(t, result.ExitCode, "the denied command did not start")
		got, err := os.ReadFile(victim)
		require.NoError(t, err)
		require.Equal(t, "keep", string(got))
	})
	t.Run("inside_delete_runs_without_card", func(t *testing.T) {
		tool, ctx, requester, work := permTestFixtureNoSandbox(t, ShellModeAuto, false)
		victim := filepath.Join(work, "fixture.txt")
		require.NoError(t, os.WriteFile(victim, []byte("inside"), 0o600))
		result := tool.Execute(ctx, map[string]any{"command": "rm fixture.txt"})
		require.False(t, result.IsError, "the disposable inside delete must actually run")
		require.NotNil(t, result.ExitCode)
		require.Equal(t, 0, *result.ExitCode)
		require.Zero(t, requester.callCount(), "deleting inside asks nothing under Auto")
		_, err := os.Stat(victim)
		require.ErrorIs(t, err, os.ErrNotExist)
	})
}

func TestEnforceShellPermissionMode_NoSandbox_RuleAskCarriesRealTurnID(t *testing.T) {
	tool, ctx, _, _ := permTestFixtureNoSandbox(t, ShellModeAuto, true)
	tool.commandRules = []shellrule.Rule{{Action: shellrule.ActionAsk, Binary: "touch"}}
	capture := &turnIDCapturingApprovalRequester{approve: true}
	tool.approvalRequester = capture
	perm, result := tool.enforceShellPermissionMode(ctx, "touch notes/x")
	require.Nil(t, result)
	require.NotNil(t, perm)
	require.Equal(t, 1, capture.calls)
	assert.NotEmpty(t, capture.lastTurnID, turnIDAssertionMsg)
}

func TestEnforceShellPermissionMode_NoSandbox_AllowRuleRuns(t *testing.T) {
	tool, ctx, _, _ := permTestFixtureNoSandbox(t, ShellModeAuto, true)
	tool.commandRules = []shellrule.Rule{{Action: shellrule.ActionAllow, Binary: "npm", ArgPrefix: "test"}}
	perm, result := tool.enforceShellPermissionMode(ctx, "npm test")
	require.Nil(t, result, "npm test must run when an allow rule fully covers it")
	require.NotNil(t, perm)
}

func TestEnforceShellPermissionMode_WithSandbox_NoSandboxGateNeverFires(t *testing.T) {
	tool, ctx, requester, workDir := permTestFixture(t, ShellModeAuto, true)
	perm, result := tool.enforceShellPermissionMode(ctx, "touch "+filepath.Join(workDir, "x"))
	require.Nil(t, result)
	require.NotNil(t, perm)
	assert.Equal(t, 0, requester.callCount(), "an in-workspace write must run silently with a kernel sandbox enforcing")
}

func TestEnforceShellPermissionMode_WithSandbox_BareExitStatusDoesNotBlindEscalate(t *testing.T) {
	tool, ctx, requester, _ := permTestFixture(t, ShellModeAuto, true)
	perm, result := tool.enforceShellPermissionMode(ctx, "true; echo $?")
	require.Nil(t, result, "true; echo $? must not be refused")
	require.NotNil(t, perm)
	assert.Equal(t, 0, requester.callCount(), "a bare $? exit-status read must never ask")
}
