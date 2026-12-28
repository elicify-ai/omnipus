//go:build !windows

package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
)

// #2291, architect ruling: the one-time proxy login is withdrawn BEFORE the
// command is killed, so it is already refused while the kill is in progress and
// stays refused when the kill fails. docs/security.md: Approve Once adds the
// address for that one command, until the command ends or is stopped.
//
// Not parallel: it replaces the package's process-kill seam.
func TestShellOnceLoginWithdrawnBeforeTheKill2291(t *testing.T) {
	for _, tc := range []struct {
		name    string
		killErr error
	}{
		{name: "kill_succeeds"},
		{name: "kill_fails", killErr: errors.New("made-up kill failure")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target, proxied, unexpected := proxyOrigin2291(t, proxyBody2291)
			tool, ctx, approval := proxyCommandFixture2291(t)
			approval.recordGrant = false
			writeProxyFixture2291(t, tool, "hold.sh",
				`printf '%s' "$http_proxy" > address.tmp && mv address.tmp address.txt`+"\n"+
					`while [ ! -f release.txt ]; do sleep 0.02; done`+"\n")
			release := func() error {
				return os.WriteFile(filepath.Join(tool.workingDir, "release.txt"), nil, 0o600)
			}
			// Ends the command however the test ends.
			t.Cleanup(func() { _ = release() })

			completed := make(chan *ToolResult, 1)
			start := tool.ExecuteAsync(ctx, map[string]any{
				"action": "run", "command": "sh hold.sh && " + curl2291 + "-o response.txt " + target,
				"run_in_background": true, "timeout_seconds": float64(60),
			}, func(_ context.Context, result *ToolResult) { completed <- result })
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
			login := parsed.User.Username()
			require.True(t, strings.HasPrefix(login, onceEgressTokenPrefix), "fixture: not a one-time login")
			require.Equal(t, http.StatusOK, loginProbe2291(t, tool.proxy.Addr(), login, target),
				"positive control: the login must work before the stop")

			original := killProcessGroupFn
			t.Cleanup(func() { killProcessGroupFn = original })
			kills, duringKill := 0, 0
			killProcessGroupFn = func(pid int) error {
				kills++
				duringKill = loginProbe2291(t, tool.proxy.Addr(), login, target)
				if tc.killErr != nil {
					return tc.killErr // the command keeps running
				}
				return original(pid)
			}
			stopped := tool.Execute(ctx, map[string]any{"action": "kill", "session_id": session.SessionId})
			killProcessGroupFn = original
			require.NotNil(t, stopped)
			require.Equal(t, 1, kills, "fixture: the stop must go through the kill seam once")
			assert.Equal(t, approvalRefused2291, duringKill,
				"the one-time login still works while the command is being killed")

			if tc.killErr == nil {
				require.False(t, stopped.IsError, "kill failed")
				require.Contains(t, waitProxyCommand2291(t, completed).ForLLM, " was killed.")
			} else {
				require.True(t, stopped.IsError, "a failed kill must be reported")
				require.Contains(t, stopped.ForLLM, "failed to kill session: "+tc.killErr.Error())
			}
			require.Equal(t, approvalRefused2291, loginProbe2291(t, tool.proxy.Addr(), login, target),
				"the one-time login works again after the stop")
			if tc.killErr != nil {
				// The command is still running, so its end did not withdraw the login.
				select {
				case <-completed:
					t.Fatal("fixture: the command ended although its kill failed")
				default:
				}
				require.NoError(t, release())
				waitProxyCommand2291(t, completed)
			} else {
				require.NoFileExists(t, filepath.Join(tool.workingDir, "response.txt"), "the command must not have run to its end")
			}
			// Only the first probe reaches the website; after a failed kill the
			// released command's own request is refused too.
			require.Equal(t, int32(1), proxied.Load(), "a withdrawn login reached the website")
			require.Zero(t, unexpected.Load())
		})
	}
}
