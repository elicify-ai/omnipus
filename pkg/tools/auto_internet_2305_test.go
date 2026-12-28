//go:build !windows

package tools

// Issue #2305: under Auto-approve every command gets the internet. An unknown
// program is no longer stopped for lack of a known need, and a plain script
// that names no address reaches an outside name through the real proxy in the
// foreground and in the background, with no approval card.
//
// The probe keeps everything on this machine: refused.invalid is a reserved
// name with no DNS answer, so a request that reaches the proxy's outside path
// fails there with its 502 "upstream unavailable". A request refused before
// that path (no token, or a token without the outside mark) gets a 403 with
// "Omnipus refused the connection to". The probe prints the proxy's status, so
// HTTP 502 rather than HTTP 403 proves the request carried the run's token.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/stretchr/testify/require"
)

// autoProbeScript2305 asks for one outside name that the command line never
// mentions, and prints the proxy's HTTP status.
const autoProbeScript2305 = `import urllib.error
import urllib.request

try:
    with urllib.request.urlopen("http://refused.invalid/", timeout=15) as response:
        print("HTTP %d" % response.status)
except urllib.error.HTTPError as err:
    print("HTTP %d" % err.code)
`

// N5 reversal (table 6 row 1): an unknown program under Auto is no longer
// denied ports for having no recognised network need. It gets the same
// web ports and proxy port as every Auto command, a one-call token, and no
// card.
func TestAutoUnknownProgramPorts2305_N5(t *testing.T) {
	tool, ctx, requester, cwd := permTestFixture(t, ShellModeAuto, true)
	proxy, proxyPort := s1BashProxy(t)
	tool.proxy = proxy

	perm, refused := tool.enforceShellPermissionMode(ctx, "./raw-socket-tool --connect")
	require.Nil(t, refused, "an unknown program must not be refused for lack of a network need")
	require.NotNil(t, perm)
	require.Equal(t, ShellModeAuto, perm.mode)
	require.True(t, perm.networkGranted, "every Auto command gets this run's network access")
	require.NotEmpty(t, perm.egressToken, "every Auto command gets a one-call proxy token")
	require.Zero(t, requester.callCount(), "no approval card under Auto")

	policy, err := tool.turnKernelPolicy(ctx, cwd, environmentsetup.RuntimeEnv{}, documentEnvLayer{}, perm)
	require.NoError(t, err)
	want := []uint16{53, 80, 443, proxyPort}
	slices.Sort(want)
	s1BashAssertPorts(t, policy, want, []uint16{})
}

func autoProbeFixture2305(t *testing.T) (*ExecTool, context.Context, *fakeShellApprovalRequester, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	tool, ctx, requester, workDir := permTestFixtureNoSandbox(t, ShellModeAuto, true)
	proxy, _ := s1BashProxy(t)
	tool.proxy = proxy
	require.NoError(t, os.WriteFile(filepath.Join(workDir, "probe.py"), []byte(autoProbeScript2305), 0o600))
	return tool, ctx, requester, workDir
}

// Table 6 row 1, foreground: a plain script under Auto goes online through the
// real proxy; no card is asked.
func TestAutoPlainScriptOnline2305_Table6Row1_Foreground(t *testing.T) {
	tool, ctx, requester, _ := autoProbeFixture2305(t)

	result := tool.Execute(ctx, map[string]any{"action": "run", "command": "python3 probe.py"})
	require.NotNil(t, result)
	require.False(t, result.IsError, "the plain script must run online under Auto:\n%s", result.ForLLM)
	require.Contains(t, result.ForLLM, "HTTP 502", "the proxy's outside path answered, not its refusal:\n%s", result.ForLLM)
	require.NotContains(t, result.ForLLM, "HTTP 403", "an outside name must not meet the old refusal:\n%s", result.ForLLM)
	require.Zero(t, requester.callCount(), "no approval card under Auto")
}

// Table 6 row 1, background: the same plain script reaches the proxy's
// outside path after a background start, with no card.
func TestAutoPlainScriptOnline2305_Table6Row1_Background(t *testing.T) {
	tool, ctx, requester, _ := autoProbeFixture2305(t)

	start := tool.Execute(ctx, map[string]any{
		"action":            "run",
		"command":           "python3 probe.py",
		"run_in_background": true,
		"timeout_seconds":   float64(30),
	})
	require.NotNil(t, start)
	require.False(t, start.IsError, "background start must succeed:\n%s", start.ForLLM)
	sessionID := mustSessionID(t, start)
	defer tool.Execute(ctx, map[string]any{"action": "kill", "session_id": sessionID})

	var pollResp ExecResponse
	require.Eventually(t, func() bool {
		poll := tool.Execute(ctx, map[string]any{"action": "poll", "session_id": sessionID})
		if poll.IsError {
			return false
		}
		if err := json.Unmarshal([]byte(poll.ForLLM), &pollResp); err != nil {
			return false
		}
		return pollResp.Status != "running"
	}, 30*time.Second, 100*time.Millisecond, "background script must finish")
	require.Equal(t, "done", pollResp.Status, "background script must finish cleanly")

	read := tool.Execute(ctx, map[string]any{"action": "read", "session_id": sessionID})
	require.NotNil(t, read)
	require.False(t, read.IsError, "reading the finished session must succeed:\n%s", read.ForLLM)
	var readResp ExecResponse
	require.NoError(t, json.Unmarshal([]byte(read.ForLLM), &readResp))
	require.Contains(t, readResp.Output, "HTTP 502", "the proxy's outside path answered, not its refusal:\n%s", readResp.Output)
	require.NotContains(t, readResp.Output, "HTTP 403", "an outside name must not meet the old refusal:\n%s", readResp.Output)
	require.Zero(t, requester.callCount(), "no approval card under Auto")
}
