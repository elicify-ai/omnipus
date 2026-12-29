package gateway

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// A scheduled task runs an ordinary workspace write without a card. An
// explicit operator Ask rule still pauses the run until someone answers.
func TestTrain3Fix1_AutoShellTouchRunsWithoutCardInScheduledTask(t *testing.T) {
	// The shared check pins the real file and one successful tool call. On
	// POSIX, also count the child launches so running touch twice cannot look
	// like one run just because touch is idempotent.
	var receipt string
	if runtime.GOOS != "windows" {
		receipt = observeScheduledTouch2305(t)
	}
	shellTaskNoCard2305(t, false, false)
	if receipt != "" {
		data, err := os.ReadFile(receipt)
		require.NoError(t, err, "the real child must receive the touch command")
		require.Equal(t, "touch\n", string(data), "the task must launch the shell command exactly once")
	}
}

func observeScheduledTouch2305(t *testing.T) string {
	t.Helper()
	realShell, err := exec.LookPath("sh")
	require.NoError(t, err)
	require.True(t, filepath.IsAbs(realShell), "resolve the real shell before changing PATH")
	root := t.TempDir()
	receipt := filepath.Join(root, "receipt")
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	observer := "#!/bin/sh\n" +
		"if [ \"$1\" = '-c' ] && [ \"$2\" = 'touch notes/x' ]; then\n" +
		"  printf '%s\\n' touch >> " + quote(receipt) + " || exit 92\nfi\n" +
		"exec " + quote(realShell) + " \"$@\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "sh"), []byte(observer), 0o700))
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	return receipt
}

const ruleAskReceipt2305, ruleAskMarker2305 = "rule-ask-receipt.txt", "scheduled-rule-probe"

// Both task states use the same command and operator rule, including on Windows.
func scheduledShellRuleAskProbe2305() (string, shellrule.Rule) {
	bin, command := "echo", "echo "+ruleAskMarker2305+">>"+ruleAskReceipt2305
	if runtime.GOOS == "windows" {
		bin, command = "cmd.exe", "cmd.exe /c 'echo "+ruleAskMarker2305+">>"+ruleAskReceipt2305+"'"
	}
	return command, shellrule.Rule{Binary: bin, Action: shellrule.ActionAsk}
}

func TestTrain3Fix1_ScheduledTaskShellRuleAskRunsOnceAfterYes(t *testing.T) {
	pinNoKernelSandboxFor2181(t)
	const callID = "ruleask-shell"
	command, rule := scheduledShellRuleAskProbe2305()
	worker := l11263Script(l11263Call(callID, "bash", map[string]any{"command": command}), l11263Claim())
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker},
		func(cfg *config.Config) {
			cfg.Sandbox.ToolPolicies["bash"] = "allow"
			cfg.Sandbox.CommandRules = []shellrule.Rule{rule}
		})
	file := filepath.Join(h.workDir, ruleAskReceipt2305)
	require.NoFileExists(t, file, "the receipt must start absent")
	created := h.createCheckedTask2305(t)
	h.startScheduled(t, created)
	run := h.awaitTaskRunSession(t, created.Id)
	entry := placementEntry(t, h, worker, callID, "bash", run)
	require.Equal(t, command, entry.Args["command"])
	require.Equal(t, "rule_ask", entry.Args["adr092_kind"], "the operator rule, not the tool policy, must ask")
	h.requireApprovalFrameTargets(t, entry, run, "the scheduled run asks in its own chat")
	h.awaitApprovalWaits(t, entry)
	_, returned := worker.result(callID)
	require.False(t, returned, "the call must not return before Yes")
	require.NoFileExists(t, file, "the shell must not run before Yes")

	h.answerApproval(t, entry, ApprovalActionApprove)
	final := h.awaitTaskAnswered(t, created.Id)
	require.Equal(t, run, final.SessionID, "the same run must continue after Yes")
	h.requireTaskOrigin(t, final.SessionID)
	data, err := os.ReadFile(file)
	require.NoError(t, err, "Yes must release the real shell call")
	require.Equal(t, ruleAskMarker2305+"\n", strings.ReplaceAll(string(data), "\r\n", "\n"), "an append for each execution detects duplicate runs")
	h.requireOneApprovalEntryTotal(t)
}

// A finished task's system wake has nobody to answer the same operator Ask.
func TestTrain3Fix1_FinishedSystemWakeRefusesShellRuleAsk(t *testing.T) {
	pinNoKernelSandboxFor2181(t)
	const callID = "approval-shell" // the scripted provider signals receipt of this result
	command, rule := scheduledShellRuleAskProbe2305()
	initial := l11263Script(l11263Claim())
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: initial},
		func(cfg *config.Config) {
			cfg.Sandbox.CommandRules = []shellrule.Rule{rule}
		})
	created := h.createTask(t, "") // the task's Ask box is off, so Auto stays on
	h.startScheduled(t, created)
	final := h.awaitTaskNoDrain(t, created.Id)
	h.requireFinishedBeforeSystemWake2305(t, final)
	gate := &agent.ShellPermissionGate{Loop: h.api.agentLoop}
	require.Equal(t, tools.ShellModeAuto, gate.ResolveShellMode(context.Background(), l11263Agent, final.SessionID),
		"Auto must let bash evaluate the rule itself, not refuse at the upfront tool-policy gate")
	file := filepath.Join(h.workDir, ruleAskReceipt2305)
	_, err := os.Lstat(file)
	require.ErrorIs(t, err, os.ErrNotExist, "the receipt must be absent before the wake")

	args := map[string]any{"command": command}
	probe := l11263Script(l11263Call(callID, "bash", args))
	inst, ok := h.api.agentLoop.GetRegistry().GetAgent(l11263Agent)
	require.True(t, ok)
	inst.Provider = probe
	h.startPump(t)
	h.reenter(t, "system", final.SessionID, l11263Agent)
	h.awaitObservedWithoutPrompt(t, probe)
	h.awaitTurnSettled(t, final.SessionID)
	h.requireSameFinishedMember2305(t, final, "after the system wake")
	h.requireNoApprovals(t)
	_, err = os.Lstat(file)
	require.ErrorIs(t, err, os.ErrNotExist, "the refused bash call must not create the receipt")

	result, ok := probe.result(callID)
	require.True(t, ok, "the woken model must receive the shell result")
	var denial map[string]any
	require.NoError(t, json.Unmarshal([]byte(result), &denial), "the shell refusal must be structured: %s", result)
	require.Equal(t, map[string]any{
		"error": "permission_denied", "tool": "bash", "reason": l11263Reason,
		"permanent": true, "message": l11263UnattendedRefusalMessage("bash", args),
	}, denial, "the woken model must get the exact task-run refusal and command")

	entries, err := h.api.agentLoop.GetSessionStore().ReadTranscript(final.SessionID)
	require.NoError(t, err)
	var calls []session.ToolCall
	for _, entry := range entries {
		for _, call := range entry.ToolCalls {
			if string(call.ID) == callID {
				calls = append(calls, call)
			}
		}
	}
	require.Len(t, calls, 1, "the refused shell call must have exactly one visible row")
	require.Equal(t, "bash", calls[0].Tool)
	require.Equal(t, "denied", calls[0].Status)
	require.Equal(t, map[string]any{"error": true, "text": l11263Transcript, "reason": l11263Reason, "permanent": true}, calls[0].Result)
	require.Equal(t, []string{final.SessionID}, l1AskDeniedSessionIDs(t, h, "bash"),
		"the bash refusal must be audited exactly once against the session that acted")
}
