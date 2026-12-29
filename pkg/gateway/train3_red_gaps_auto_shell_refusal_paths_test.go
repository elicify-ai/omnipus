package gateway

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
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

func TestTrain3Fix1_ScheduledTaskShellRuleAskRunsOnceAfterYes(t *testing.T) {
	pinNoKernelSandboxFor2181(t)
	const callID = "ruleask-shell"
	const receipt, marker = "rule-ask-receipt.txt", "scheduled-rule-probe"
	bin, command := "echo", "echo "+marker+">>"+receipt
	if runtime.GOOS == "windows" {
		bin, command = "cmd.exe", "cmd.exe /c 'echo "+marker+">>"+receipt+"'"
	}
	worker := l11263Script(l11263Call(callID, "bash", map[string]any{"command": command}), l11263Claim())
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker},
		func(cfg *config.Config) {
			cfg.Sandbox.ToolPolicies["bash"] = "allow"
			cfg.Sandbox.CommandRules = []shellrule.Rule{{Binary: bin, Action: shellrule.ActionAsk}}
		})
	file := filepath.Join(h.workDir, receipt)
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
	require.Equal(t, marker+"\n", strings.ReplaceAll(string(data), "\r\n", "\n"), "an append for each execution detects duplicate runs")
	h.requireOneApprovalEntryTotal(t)
}
