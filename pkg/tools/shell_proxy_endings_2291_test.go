//go:build !windows

package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
)

// backgroundEnding2291 is one way a running background command is brought to
// an end from outside.
type backgroundEnding2291 struct {
	name           string
	timeoutSeconds float64
	end            func(t *testing.T, tool *ExecTool, ctx context.Context, sessionID string)
	// completion is the text the completion report must carry, showing the
	// command ended this way and not another.
	completion string
}

func backgroundEndings2291() []backgroundEnding2291 {
	return []backgroundEnding2291{
		{
			name: "killed", timeoutSeconds: 60, completion: " was killed.",
			end: func(t *testing.T, tool *ExecTool, ctx context.Context, sessionID string) {
				result := tool.Execute(ctx, map[string]any{"action": "kill", "session_id": sessionID})
				require.NotNil(t, result)
				require.False(t, result.IsError, "kill failed")
			},
		},
		{
			// Nothing to do: the command's own time limit ends it.
			name: "time_limit", timeoutSeconds: 5, completion: " timed out.",
			end: func(*testing.T, *ExecTool, context.Context, string) {},
		},
		{
			// The call a chat stop makes to end the chat's background commands.
			name: "chat_stop", timeoutSeconds: 60, completion: " was canceled.",
			end: func(t *testing.T, tool *ExecTool, ctx context.Context, _ string) {
				killed, failed := tool.sessionManager.KillAllForSession(ToolTranscriptSessionID(ctx))
				require.Equal(t, 1, killed, "the chat stop must end the command")
				require.Zero(t, failed)
			},
		},
	}
}

// runEndedBackground2291 starts a background command that would run for ever,
// checks its login works, and ends it. It returns once completion is reported.
func runEndedBackground2291(t *testing.T, ending backgroundEnding2291, chatWide bool) (tool *ExecTool, login, target string) {
	t.Helper()
	target, _, unexpected := proxyOrigin2291(t, proxyBody2291)
	tool, ctx, approval := proxyCommandFixture2291(t)
	approval.recordGrant = chatWide
	writeProxyFixture2291(t, tool, "hold.sh",
		`printf '%s' "$http_proxy" > address.tmp && mv address.tmp address.txt`+"\n"+
			`while [ ! -f release.txt ]; do sleep 0.02; done`+"\n")
	// Ends the command if the test fails before ending it itself.
	t.Cleanup(func() { _ = os.WriteFile(filepath.Join(tool.workingDir, "release.txt"), nil, 0o600) })

	completed := make(chan *ToolResult, 1)
	var start *ToolResult
	withFixedRandom2291(func() {
		start = tool.ExecuteAsync(ctx, map[string]any{
			"action": "run", "command": "sh hold.sh && " + curl2291 + "-o response.txt " + target,
			"run_in_background": true, "timeout_seconds": ending.timeoutSeconds,
		}, func(_ context.Context, result *ToolResult) { completed <- result })
	})
	require.NotNil(t, start)
	require.False(t, start.IsError, "approved background command did not start")
	var session generated.BashSessionResult
	require.True(t, json.Unmarshal([]byte(start.ForLLM), &session) == nil, "invalid background start response")

	var address []byte
	require.Eventually(t, func() bool {
		var err error
		address, err = os.ReadFile(filepath.Join(tool.workingDir, "address.txt"))
		return err == nil
	}, 4*time.Second, 10*time.Millisecond, "the command did not record its proxy address")
	parsed, err := url.Parse(string(address))
	require.NoError(t, err)
	require.NotNil(t, parsed.User, "the command was given no login")
	login = parsed.User.Username()
	require.Equal(t, !chatWide, strings.HasPrefix(login, onceEgressTokenPrefix), "fixture: wrong kind of login")
	require.Equal(t, http.StatusOK, loginProbe2291(t, tool.proxy.Addr(), login, target),
		"positive control: the login must work while the command runs")

	ending.end(t, tool, ctx, session.SessionId)
	result := waitProxyCommand2291(t, completed)
	require.Contains(t, result.ForLLM, ending.completion, "fixture: the command ended some other way")
	require.NoFileExists(t, filepath.Join(tool.workingDir, "response.txt"), "the command must not have run to its end")
	require.Zero(t, unexpected.Load())
	return tool, login, target
}

// #2291: a once-approved login is withdrawn however the background command
// ends. The natural end is TestShellOnceApprovalWithdrawnAfterBackgroundRun2291.
func TestShellOnceApprovalWithdrawnWhenBackgroundIsStopped2291(t *testing.T) {
	for _, ending := range backgroundEndings2291() {
		t.Run(ending.name, func(t *testing.T) {
			tool, login, target := runEndedBackground2291(t, ending, false)
			status := loginProbe2291(t, tool.proxy.Addr(), login, target)
			for deadline := time.Now().Add(3 * time.Second); status != approvalRefused2291 && time.Now().Before(deadline); {
				time.Sleep(50 * time.Millisecond)
				status = loginProbe2291(t, tool.proxy.Addr(), login, target)
			}
			require.Equal(t, approvalRefused2291, status, "the one-time login still works after the command was stopped")
		})
	}
}

// #2291 guard against an over-broad withdrawal: a chat-wide login outlives a
// stopped background command.
func TestShellChatApprovalSurvivesStoppedBackground2291(t *testing.T) {
	for _, ending := range backgroundEndings2291() {
		t.Run(ending.name, func(t *testing.T) {
			tool, login, target := runEndedBackground2291(t, ending, true)
			requireLoginKeepsWorking2291(t, tool, login, target)
		})
	}
}
