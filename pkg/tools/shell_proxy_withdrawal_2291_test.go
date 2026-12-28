//go:build !windows

package tools

import (
	"context"
	cryptorand "crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/programs"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

type fixedRandom2291 struct{}

func (fixedRandom2291) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0x5a
	}
	return len(p), nil
}

// withFixedRandom2291 makes the logins minted inside fn made-up, known values:
// sixteen 0x5a bytes. Not for parallel tests.
func withFixedRandom2291(fn func()) {
	saved := cryptorand.Reader
	cryptorand.Reader = fixedRandom2291{}
	defer func() { cryptorand.Reader = saved }()
	fn()
}

var (
	madeUpHex2291       = strings.Repeat("5a", 16)
	madeUpOnceLogin2291 = onceEgressTokenPrefix + madeUpHex2291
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
		{name: "limits_error", arrange: func(t *testing.T, tool *ExecTool, approval *approvalHook2291, target string) (string, string) {
			// The working folder turns into a plain file while the person decides.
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

// runEarlyReturn2291 runs one background command that is refused after the
// website was approved.
func runEarlyReturn2291(t *testing.T, tc earlyReturn2291, chatWide bool) (tool *ExecTool, ctx context.Context, target string) {
	t.Helper()
	target, proxied, unexpected := proxyOrigin2291(t, proxyBody2291)
	tool, ctx, approval := proxyCommandFixture2291(t)
	approval.recordGrant = chatWide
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
	require.Equal(t, "network_preflight", approval.lastArg["adr092_kind"], "fixture: the website was not the thing approved")
	require.Equal(t, []string{"127.0.0.1"}, approval.lastArg["hosts"], "fixture: approval must name the website")
	require.Zero(t, proxied.Load(), "a refused command must not reach the website")
	require.Zero(t, unexpected.Load())
	return tool, ctx, target
}

// #2291: a once-approved login granted for a background command that is then
// refused before it starts is withdrawn.
func TestShellOnceApprovalWithdrawnOnEarlyReturn2291(t *testing.T) {
	for _, tc := range earlyReturns2291() {
		t.Run(tc.name, func(t *testing.T) {
			tool, ctx, target := runEarlyReturn2291(t, tc, false)
			require.Zero(t, len(tool.approvalGrants.NetworkTokensForSession(ToolTranscriptSessionID(ctx))),
				"fixture: a one-time approval must not create a chat login")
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
	tool, ctx, approval := proxyCommandFixture2291(t)
	approval.recordGrant = false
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

// requireLoginKeepsWorking2291 probes for as long as the withdrawal rows allow
// a withdrawal to take.
func requireLoginKeepsWorking2291(t *testing.T, tool *ExecTool, login, target string) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		require.Equal(t, http.StatusOK, loginProbe2291(t, tool.proxy.Addr(), login, target),
			"the chat-wide login was withdrawn")
		if !time.Now().Before(deadline) {
			return
		}
	}
}

func chatLogin2291(t *testing.T, tool *ExecTool, ctx context.Context) string {
	t.Helper()
	logins := tool.approvalGrants.NetworkTokensForSession(ToolTranscriptSessionID(ctx))
	require.Equal(t, 1, len(logins), "fixture must have one chat login")
	require.Equal(t, madeUpHex2291, logins[0], "fixture chat login must be the made-up one")
	return logins[0]
}

// #2291 guard against an over-broad withdrawal: a chat-wide login outlives a
// background command, a failed start and a refused command.
func TestShellChatApprovalSurvivesBackground2291(t *testing.T) {
	t.Run("after_background_run_ends", func(t *testing.T) {
		target, _, unexpected := proxyOrigin2291(t, proxyBody2291)
		tool, ctx, _ := proxyCommandFixture2291(t)
		var login string
		withFixedRandom2291(func() { login = chatProxyLogin2291(t, tool, ctx, target) })
		require.Equal(t, madeUpHex2291, login)
		writeProxyFixture2291(t, tool, "address.sh", `printf '%s' "$http_proxy" > address.txt`+"\n")

		completed := make(chan *ToolResult, 1)
		start := tool.ExecuteAsync(ctx, map[string]any{
			"action": "run", "command": "sh address.sh && " + curl2291 + "-o response.txt " + target,
			"run_in_background": true, "timeout_seconds": float64(20),
		}, func(_ context.Context, r *ToolResult) { completed <- r })
		require.NotNil(t, start)
		require.False(t, start.IsError, "background command did not start")
		var session generated.BashSessionResult
		require.True(t, json.Unmarshal([]byte(start.ForLLM), &session) == nil, "invalid background start response")
		require.False(t, waitProxyCommand2291(t, completed).IsError, "background command failed")
		require.Equal(t, login, loginFromAddressFile2291(t, tool), "the background command must use the chat login")
		response, err := os.Open(filepath.Join(tool.workingDir, "response.txt"))
		require.NoError(t, err)
		defer func() { _ = response.Close() }()
		body, err := io.ReadAll(response)
		require.NoError(t, err)
		require.Equal(t, proxyBody2291, string(body))

		requireLoginKeepsWorking2291(t, tool, login, target)
		require.Zero(t, unexpected.Load())
	})

	for _, tc := range []struct {
		name    string
		attach  bool
		godMode bool
	}{
		{name: "after_program_attach_fails", attach: true},
		{name: "after_confined_start_fails"},
		{name: "after_god_mode_start_fails", godMode: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target, _, unexpected := proxyOrigin2291(t, proxyBody2291)
			tool, ctx, _ := proxyCommandFixture2291(t)
			var login string
			withFixedRandom2291(func() {
				login = tool.approvalGrants.SessionEgressToken(ToolTranscriptSessionID(ctx), ToolAgentID(ctx))
			})
			require.Equal(t, login, chatLogin2291(t, tool, ctx))
			tool.proxy.GrantRunHosts(login, []string{"127.0.0.1"})
			lim := sandbox.Limits{EgressProxyAddr: tool.proxy.Addr(), EgressProxyToken: login}
			cwd, env, set := filepath.Join(tool.workingDir, "missing-folder"), sandboxLimitsEnv(lim), programs.ResolvedPrograms{}
			switch {
			case tc.attach:
				cwd, env, set = tool.workingDir, nil, programs.ResolvedPrograms{Env: []string{"FIXTURE=1"}}
			case tc.godMode:
				env, tool.godMode = scrubbedEnv(os.Environ()), true
			}
			result := tool.runBackground(ctx, "true", cwd, tool.workingDir, 20, lim, env, set,
				ToolTranscriptSessionID(ctx), func(context.Context, *ToolResult) {
					t.Error("a command that did not start must not report completion")
				})
			require.NotNil(t, result)
			require.True(t, result.IsError, "fixture: the start must fail")
			require.Contains(t, result.ForLLM, "failed to start command: ")
			requireLoginKeepsWorking2291(t, tool, login, target)
			require.Zero(t, unexpected.Load())
		})
	}

	for _, tc := range earlyReturns2291() {
		t.Run("after_"+tc.name, func(t *testing.T) {
			tool, ctx, target := runEarlyReturn2291(t, tc, true)
			requireLoginKeepsWorking2291(t, tool, chatLogin2291(t, tool, ctx), target)
		})
	}
}
