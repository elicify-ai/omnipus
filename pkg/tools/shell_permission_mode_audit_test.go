// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Real shell action audit rows for #2305 FR-027, and the unchanged ADR-092
// operator-rule decision audit controls. Read persisted JSONL from a real logger.

package tools

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
)

// wireAuditedFixture builds on permTestFixture, additionally wiring a real
// *audit.Logger onto the tool so the FR-032(b)/(c)/(d) emitters have
// somewhere to write.
func wireAuditedFixture(t *testing.T, mode ShellMode, approve bool) (tool *ExecTool, ctx context.Context, requester *fakeShellApprovalRequester, dir string) {
	t.Helper()
	tool, ctx, requester, _ = permTestFixture(t, mode, approve)

	dir = t.TempDir()
	logger, err := audit.NewLogger(audit.LoggerConfig{Dir: dir, RetentionDays: 1})
	require.NoError(t, err)
	tool.SetAuditLogger(logger)
	return tool, ctx, requester, dir
}

func rowsForEventType(rows []auditRow, event string) []auditRow {
	var out []auditRow
	for _, r := range rows {
		if r.Event == event {
			out = append(out, r)
		}
	}
	return out
}

// #2305: an outside write under Auto is refused before the start, with no
// card, the file unchanged, nothing started, and only the shell's refusal
// audit entry.
func TestExecTool_AutoOutsideWriteRefusedWithoutAskingWithYesResponder(t *testing.T) {
	requireAutoOutsideWriteRefused2305(t, true)
}

func TestExecTool_AutoOutsideWriteRefusedWithoutAskingWithNoResponder(t *testing.T) {
	requireAutoOutsideWriteRefused2305(t, false)
}

func requireAutoOutsideWriteRefused2305(t *testing.T, approve bool) {
	t.Helper()
	tool, ctx, requester, dir := wireAuditedFixture(t, ShellModeAuto, approve)
	outsideDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	outsideFile := filepath.Join(outsideDir, "out.txt")
	require.NoError(t, os.WriteFile(outsideFile, []byte("before"), 0o600))
	const marker = "audit-write-2305"
	target := filepath.ToSlash(outsideFile)
	quoted := wu23Quote(target)
	if runtime.GOOS == "windows" {
		quoted = "'" + strings.ReplaceAll(target, "'", "''") + "'"
	}
	call := autoShellAuditCall2305{id: "outside-write-call", command: "echo " + marker + " > " + quoted}
	result := tool.Execute(WithToolCallID(ctx, call.id), map[string]any{"command": call.command})
	require.NotNil(t, result)
	require.True(t, result.IsError, "the outside write must be refused: %s", result.ForLLM)
	require.Nil(t, result.ExitCode, "the refusal must come before any child starts")
	require.Equal(t, outsideWriteRefusal2305, result.ForLLM)
	data, err := os.ReadFile(outsideFile)
	require.NoError(t, err)
	text := string(data)
	if runtime.GOOS == "windows" && strings.HasPrefix(text, "\xff\xfe") {
		// The fixture writes ASCII, which Windows PowerShell may emit as UTF-16LE.
		text = strings.ReplaceAll(strings.TrimPrefix(text, "\xff\xfe"), "\x00", "")
	}
	require.Equal(t, "before", strings.TrimSpace(text), "the refused write must leave the outside file unchanged")
	require.Zero(t, requester.callCount())
	require.Empty(t, tool.approvalGrants.AllPathGrants())
	require.False(t, tool.approvalGrants.IsAllowed("session-1", "agent-1", "bash", map[string]any{"command": call.command}))
	rows := readAuditRows(t, tool.auditLogger, dir)
	for _, event := range []string{
		audit.EventShellPreflightEscalation, audit.EventShellApprovalDecision, audit.EventShellGrantRecorded,
		audit.EventToolPolicyAskRequested, audit.EventToolPolicyAskGranted, audit.EventToolPolicyAskDenied,
	} {
		require.Empty(t, rowsForEventType(rows, event), "a refusal must not emit %s", event)
	}
	actions := rowsForEventType(rows, audit.EventExec)
	require.Len(t, actions, 1, "the shell records exactly one exec entry for a refusal, none for a question")
	require.Equal(t, audit.DecisionDeny, actions[0].Decision)
	require.Equal(t, "bash", actions[0].Tool)
	require.Equal(t, "agent-1", actions[0].AgentID)
	require.Equal(t, call.command, actions[0].Command)
	require.Empty(t, actions[0].detail("tool_call_id"), "the refusal entry is the plain shell refusal entry, not an action that ran")
	details := make([]string, 0, len(actions[0].Details))
	for key := range actions[0].Details {
		details = append(details, key)
	}
	require.ElementsMatch(t, []string{"cwd", "god_mode"}, details)
}

func TestExecTool_AutoNetworkCallAuditsActionWithoutAsking(t *testing.T) {
	requireAutoNetworkAudit2305(t, "/")
}

func TestExecTool_AutoRepeatedNetworkCallsAuditEachActionWithoutAStoredGrant(t *testing.T) {
	requireAutoNetworkAudit2305(t, "/", "/other")
}

func TestExecTool_AutoIdenticalCommandsAuditTheirOwnCallIDs(t *testing.T) {
	requireAutoNetworkAudit2305(t, "/", "/")
}

type autoShellAuditCall2305 struct {
	id      string
	command string
}

func requireAutoNetworkAudit2305(t *testing.T, paths ...string) {
	t.Helper()
	tool, ctx, requester, dir := wireAuditedFixture(t, ShellModeAuto, true)
	upstream := startLoopbackHTTPServer(t)
	tool.proxy, _ = s1BashProxy(t)
	binary := "curl"
	if runtime.GOOS == "windows" {
		binary = "curl.exe"
	}
	calls := make([]autoShellAuditCall2305, 0, len(paths))
	for i, path := range paths {
		// Do not bypass the real proxy for the local stand-in for an internet peer.
		call := autoShellAuditCall2305{
			id:      "network-call-" + strconv.Itoa(i+1),
			command: binary + " --fail --silent --show-error --max-time 5 --noproxy none http://" + upstream + path,
		}
		calls = append(calls, call)
		output := requireAutoShellActionRan2305(t, tool, WithToolCallID(ctx, call.id), call.command)
		require.Equal(t, "upstream-ok", output, "the named peer was actually reached")
		require.Zero(t, requester.callCount(), "neither the first nor a later request asks")
	}
	requireAutoShellAudit2305(t, readAuditRows(t, tool.auditLogger, dir), calls...)
}

func requireAutoShellActionRan2305(t *testing.T, tool *ExecTool, ctx context.Context, command string) string {
	t.Helper()
	result := tool.Execute(ctx, map[string]any{"command": command})
	require.False(t, result.IsError, "the action must run: %s", result.ForLLM)
	require.NotNil(t, result.ExitCode, "the action must reach a real child")
	require.Zero(t, *result.ExitCode)
	return strings.TrimSpace(result.ForLLM)
}

func requireAutoShellAudit2305(t *testing.T, rows []auditRow, calls ...autoShellAuditCall2305) []auditRow {
	t.Helper()
	for _, event := range []string{
		audit.EventShellPreflightEscalation, audit.EventShellApprovalDecision, audit.EventShellGrantRecorded,
		audit.EventToolPolicyAskRequested, audit.EventToolPolicyAskGranted, audit.EventToolPolicyAskDenied,
	} {
		require.Empty(t, rowsForEventType(rows, event), "automatic actions must not emit %s", event)
	}
	actions := rowsForEventType(rows, audit.EventExec)
	require.Len(t, actions, len(calls), "FR-027: exactly one exec audit entry per action that ran")
	require.Len(t, rows, len(calls), "FR-027: no extra entries for these automatic actions")
	for i, call := range calls {
		require.Equal(t, audit.DecisionAllow, actions[i].Decision)
		require.Equal(t, "bash", actions[i].Tool)
		require.Equal(t, "agent-1", actions[i].AgentID)
		require.Equal(t, call.command, actions[i].Command, "the entry must name the executed action")
		require.Equal(t, call.id, actions[i].detail("tool_call_id"), "persisted exec entry %d must identify its caller's invocation", i)
		require.Equal(t, string(ShellModeAuto), actions[i].detail("mode"))
	}
	return actions
}

// --- FR-032(d): D3 ask-rule branch — allow_once (no grant recorded today) ---

func TestEnforceShellPermissionMode_RuleAskApprovedEmitsAllowOnceDecision(t *testing.T) {
	tool, ctx, requester, dir := wireAuditedFixture(t, ShellModeAuto, true)

	resolvedTrue, err := shellrule.ResolveBinary("true", os.Getenv("PATH"))
	require.NoError(t, err)
	tool.commandRules = []shellrule.Rule{{Action: shellrule.ActionAsk, Binary: resolvedTrue}}

	perm, result := tool.enforceShellPermissionMode(ctx, "true")
	require.Nil(t, result)
	require.NotNil(t, perm)
	require.Equal(t, 1, requester.callCount())

	rows := readAuditRows(t, tool.auditLogger, dir)

	assert.Empty(t, rowsForEventType(rows, audit.EventShellPreflightEscalation),
		"a D3 rule-ask verdict is not a D7/D8 pre-flight escalation — FR-032(b) is scoped to FR-009/FR-042")

	decisions := rowsForEventType(rows, audit.EventShellApprovalDecision)
	require.Len(t, decisions, 1)
	assert.Equal(t, "rule_ask", decisions[0].detail("kind"))
	assert.Equal(t, string(audit.ShellApprovalAllowOnce), decisions[0].detail("outcome"),
		"requestRuleApproval records no grant today — must be allow_once, not allow_with_grant")

	assert.Empty(t, rowsForEventType(rows, audit.EventShellGrantRecorded))
}

func TestEnforceShellPermissionMode_RuleAskDeniedEmitsDenyDecision(t *testing.T) {
	tool, ctx, requester, dir := wireAuditedFixture(t, ShellModeAuto, false)

	resolvedTrue, err := shellrule.ResolveBinary("true", os.Getenv("PATH"))
	require.NoError(t, err)
	tool.commandRules = []shellrule.Rule{{Action: shellrule.ActionAsk, Binary: resolvedTrue}}

	_, result := tool.enforceShellPermissionMode(ctx, "true")
	require.NotNil(t, result)
	require.Equal(t, 1, requester.callCount())

	rows := readAuditRows(t, tool.auditLogger, dir)
	decisions := rowsForEventType(rows, audit.EventShellApprovalDecision)
	require.Len(t, decisions, 1)
	assert.Equal(t, audit.DecisionDeny, decisions[0].Decision)
	assert.Equal(t, string(audit.ShellApprovalDeny), decisions[0].detail("outcome"))
}

// --- Nil audit logger: pure no-op, never blocks enforcement ---

func TestEnforceShellPermissionMode_NilAuditLoggerDoesNotBlockEnforcement(t *testing.T) {
	tool, ctx, requester, workDir := permTestFixture(t, ShellModeAuto, true) // no SetAuditLogger call

	path := filepath.Join(workDir, "out.txt")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o600))
	cmd := "echo hi > " + path

	perm, result := tool.enforceShellPermissionMode(ctx, cmd)
	require.Nil(t, result)
	require.NotNil(t, perm)
	assert.Zero(t, requester.callCount())
}
