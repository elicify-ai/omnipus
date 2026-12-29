//go:build !windows

package tools

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// approvalHook2291 runs beforeReply while the person "decides", then answers
// as the embedded requester does.
type approvalHook2291 struct {
	*fakeShellApprovalRequester
	beforeReply func()
}

func (a *approvalHook2291) RequestShellApproval(
	ctx context.Context, sessionID, agentID, toolName, toolCallID, turnID string, args map[string]any,
) (bool, string, time.Duration) {
	if a.beforeReply != nil {
		a.beforeReply()
	}
	return a.fakeShellApprovalRequester.RequestShellApproval(ctx, sessionID, agentID, toolName, toolCallID, turnID, args)
}

// earlyReturn2291 is one way executeRun returns after the website login has
// been granted and before the background command is started.
type earlyReturn2291 struct {
	name string
	// arrange prepares the tool and returns the command and the text that
	// identifies the refusal.
	arrange func(t *testing.T, tool *ExecTool, approval *approvalHook2291, target string) (command, wantRefusal string)
}

func earlyReturns2291() []earlyReturn2291 {
	return []earlyReturn2291{
		{name: "command_guard", arrange: func(_ *testing.T, _ *ExecTool, _ *approvalHook2291, target string) (string, string) {
			return curl2291 + target + " # ../", "path traversal detected"
		}},
		{name: "protected_file_guard", arrange: func(t *testing.T, _ *ExecTool, _ *approvalHook2291, target string) (string, string) {
			secret := filepath.Join(os.Getenv("OMNIPUS_HOME"), "master.key")
			require.NoError(t, os.WriteFile(secret, []byte("test-only-value\n"), 0o600))
			// Named in a comment: the earlier path check skips it, the guard reads it.
			return curl2291 + target + " # " + secret, "protected_internal_file"
		}},
		{name: "audit_write_failure", arrange: func(t *testing.T, tool *ExecTool, _ *approvalHook2291, target string) (string, string) {
			tool.SetAuditLogger(closedAuditLogger(t))
			tool.auditFailClosed = true
			return curl2291 + target, "audit log write failed"
		}},
		{name: "limits_error", arrange: func(t *testing.T, tool *ExecTool, _ *approvalHook2291, target string) (string, string) {
			// #2305 FR-009: no card; the working folder turns into a plain file
			// before the command starts.
			require.NoError(t, os.Rename(tool.workingDir, tool.workingDir+".moved"))
			require.NoError(t, os.WriteFile(tool.workingDir, nil, 0o600))
			return curl2291 + target, "sandbox limits error"
		}},
		{name: "kernel_policy_error", arrange: func(t *testing.T, tool *ExecTool, _ *approvalHook2291, target string) (string, string) {
			sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{
				HomePath: os.Getenv("OMNIPUS_HOME"), Model: sandbox.FilesystemModelOpen,
			})
			t.Cleanup(func() { sandbox.RegisterTurnPolicyBase(nil) })
			// A read-only runtime prefix over the working folder leaves it
			// unwritable, which the kernel policy refuses.
			tool.documentRuntime = &documentruntime.Layout{Prefix: tool.workingDir}
			return curl2291 + target, "sandbox policy error"
		}},
	}
}

// runEarlyReturn2291 runs one background command that is refused after the
// website was approved.
func runEarlyReturn2291(t *testing.T, tc earlyReturn2291) (tool *ExecTool, ctx context.Context, target string) {
	t.Helper()
	target, proxied, unexpected := proxyOrigin2291(t, proxyBody2291)
	tool, ctx, approval := proxyCommandFixture2291(t)
	hook := &approvalHook2291{fakeShellApprovalRequester: approval}
	tool.approvalRequester = hook
	command, wantRefusal := tc.arrange(t, tool, hook, target)

	var result *ToolResult
	withFixedRandom2291(func() {
		result = tool.ExecuteAsync(ctx, map[string]any{
			"action": "run", "command": command, "run_in_background": true, "timeout_seconds": float64(20),
		}, func(context.Context, *ToolResult) { t.Error("a refused command must not report completion") })
	})
	require.NotNil(t, result)
	require.True(t, result.IsError, "fixture: the command must be refused")
	require.Contains(t, result.ForLLM, wantRefusal, "fixture: refused on a different path")
	require.Zero(t, approval.callCount(), "#2305 FR-009: no card under Auto")
	require.Zero(t, proxied.Load(), "a refused command must not reach the website")
	require.Zero(t, unexpected.Load())
	return tool, ctx, target
}

// #2291: a once-approved login granted for a background command that is then
// refused before it starts is withdrawn.
func TestShellOnceApprovalWithdrawnOnEarlyReturn2291(t *testing.T) {
	for _, tc := range earlyReturns2291() {
		t.Run(tc.name, func(t *testing.T) {
			tool, _, target := runEarlyReturn2291(t, tc)
			require.Equal(t, approvalRefused2291, loginProbe2291(t, tool.proxy.Addr(), madeUpOnceLogin2291, target),
				"the one-time login still works after the command was refused")
		})
	}
}

// Control for the test above: under the same fixed randomness a command that
// does start is given exactly the login the test probes. Without this a
// changed login format would let the refusals pass unnoticed.
func TestShellOnceLoginPredictionControl2291(t *testing.T) {
	target, _, _ := proxyOrigin2291(t, proxyBody2291)
	tool, ctx, _ := proxyCommandFixture2291(t)
	writeProxyFixture2291(t, tool, "address.sh", `printf '%s' "$http_proxy" > address.txt`+"\n")
	var result *ToolResult
	completed := make(chan *ToolResult, 1)
	withFixedRandom2291(func() {
		result = tool.ExecuteAsync(ctx, map[string]any{
			"action": "run", "command": "sh address.sh && " + curl2291 + "-o response.txt " + target,
			"run_in_background": true, "timeout_seconds": float64(20),
		}, func(_ context.Context, r *ToolResult) { completed <- r })
	})
	require.NotNil(t, result)
	require.False(t, result.IsError, "background command did not start")
	require.False(t, waitProxyCommand2291(t, completed).IsError, "background command failed")
	require.Equal(t, madeUpOnceLogin2291, loginFromAddressFile2291(t, tool))
}

func loginFromAddressFile2291(t *testing.T, tool *ExecTool) string {
	t.Helper()
	address, err := os.ReadFile(filepath.Join(tool.workingDir, "address.txt"))
	require.NoError(t, err)
	parsed, err := url.Parse(string(address))
	require.NoError(t, err)
	require.NotNil(t, parsed.User, "the command was given no login")
	return parsed.User.Username()
}
