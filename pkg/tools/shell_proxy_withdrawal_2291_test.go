//go:build !windows

package tools

import (
	"context"
	cryptorand "crypto/rand"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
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

// earlyReturn2291 names a refusal after mint and before the background start.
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
		{name: "limits_error", arrange: func(t *testing.T, tool *ExecTool, approval *approvalHook2291, target string) (string, string) {
			// Use a genuine operator rule as a deterministic seam: cwd has
			// already resolved, but limits have not been built. An ordinary
			// website command no longer asks (FR-009 / FR-011).
			tool.commandRules = []shellrule.Rule{{Action: shellrule.ActionAsk, Binary: "curl"}}
			approval.beforeReply = func() {
				require.NoError(t, os.Rename(tool.workingDir, tool.workingDir+".moved"))
				require.NoError(t, os.WriteFile(tool.workingDir, nil, 0o600))
			}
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

// observeEarlyReturnRandom2291 records the fixture reader's one-time mint
// request. No outputs or generated credentials are captured in diagnostics.
type observeEarlyReturnRandom2291 struct{ reads atomic.Int32 }

func (r *observeEarlyReturnRandom2291) Read(p []byte) (int, error) {
	if len(p) == 16 {
		r.reads.Add(1)
	}
	return (fixedRandom2291{}).Read(p)
}

// runEarlyReturn2291 starts at the Ask execution boundary after the ordinary
// tool approval, so the two guards under test are the post-mint checks, not
// the earlier Auto refusals (which FR-010 deliberately keeps before mint).
func runEarlyReturn2291(t *testing.T, tc earlyReturn2291) (tool *ExecTool, ctx context.Context, target string) {
	t.Helper()
	target, proxied, unexpected := proxyOrigin2291(t, proxyBody2291)
	tool, ctx, approval := proxyCommandFixture2291(t)
	tool.shellMode = fakeShellModeResolver{mode: ShellModeAsk}
	approval.recordGrant = false
	hook := &approvalHook2291{fakeShellApprovalRequester: approval}
	tool.approvalRequester = hook
	command, wantRefusal := tc.arrange(t, tool, hook, target)

	var result *ToolResult
	random := &observeEarlyReturnRandom2291{}
	func() {
		saved := cryptorand.Reader
		cryptorand.Reader = random
		defer func() { cryptorand.Reader = saved }()
		result = tool.ExecuteAsync(ctx, map[string]any{
			"action": "run", "command": command, "run_in_background": true, "timeout_seconds": float64(20),
		}, func(context.Context, *ToolResult) { t.Error("a refused command must not report completion") })
	}()
	require.Equal(t, int32(1), random.reads.Load(), "fixture: this early-return path must really mint its one-time login")
	require.NotNil(t, result)
	require.True(t, result.IsError, "fixture: the command must be refused")
	require.Contains(t, result.ForLLM, wantRefusal, "fixture: refused on a different path")
	if tc.name == "limits_error" {
		require.Equal(t, 1, approval.callCount(), "the operator rule alone must supply the timing seam")
		require.Equal(t, map[string]any{"command": command, "adr092_kind": "rule_ask"}, approval.lastArg)
	} else {
		require.Zero(t, approval.callCount(), "there is no extra card at this execution boundary")
	}
	require.Zero(t, proxied.Load(), "a refused command must not reach the website")
	require.Zero(t, unexpected.Load())
	return tool, ctx, target
}

// #2291: a one-time login for a background command that is refused after
// mint and before start is withdrawn.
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
