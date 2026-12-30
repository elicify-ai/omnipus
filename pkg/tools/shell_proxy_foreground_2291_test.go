//go:build !windows

package tools

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// #2291: a one-time login given to a foreground command under Auto works
// while the command runs and is withdrawn when the command finishes.
func TestShellOnceApprovalWithdrawnAfterForegroundRun2291(t *testing.T) {
	target, proxied, unexpected := proxyOrigin2291(t, proxyBody2291)
	tool, ctx, approval := proxyCommandFixture2291(t)
	approval.recordGrant = false
	writeProxyFixture2291(t, tool, "hold.sh",
		`printf '%s' "$http_proxy" > address.tmp && mv address.tmp address.txt`+"\n"+
			`while [ ! -f release.txt ]; do sleep 0.02; done`+"\n")
	release := func() error { return os.WriteFile(filepath.Join(tool.workingDir, "release.txt"), nil, 0o600) }

	var result *ToolResult
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		withFixedRandom2291(func() {
			result = tool.Execute(ctx, map[string]any{
				"action": "run", "command": "sh hold.sh && " + curl2291 + "-o response.txt " + target,
				"timeout_seconds": float64(20),
			})
		})
	}()
	// Lets the command finish and waits for it, however the test ends.
	t.Cleanup(func() {
		_ = release()
		<-returned
	})

	var address []byte
	require.Eventually(t, func() bool {
		var err error
		address, err = os.ReadFile(filepath.Join(tool.workingDir, "address.txt"))
		return err == nil
	}, 10*time.Second, 10*time.Millisecond, "the command did not record its proxy address")
	parsed, err := url.Parse(string(address))
	require.NoError(t, err)
	require.NotNil(t, parsed.User, "the command was given no login")
	login := parsed.User.Username()
	require.Equal(t, madeUpOnceLogin2291, login, "fixture must use the made-up one-time login")

	require.Equal(t, http.StatusOK, loginProbe2291(t, tool.proxy.Addr(), login, target),
		"the login must work while the command runs")
	select {
	case <-returned:
		t.Fatal("fixture: the command ended before it was released")
	default:
	}
	require.NoError(t, release())
	select {
	case <-returned:
	case <-time.After(25 * time.Second):
		t.Fatal("the foreground command did not return")
	}
	require.NotNil(t, result)
	require.False(t, result.IsError, "the foreground command failed")
	body, err := os.ReadFile(filepath.Join(tool.workingDir, "response.txt"))
	require.NoError(t, err)
	require.Equal(t, proxyBody2291, string(body), "the command's own request must have been let through")
	require.Zero(t, approval.callCount(), "#2305 FR-009: no card under Auto")

	require.Equal(t, approvalRefused2291, loginProbe2291(t, tool.proxy.Addr(), login, target),
		"the one-time login still works after the command finished")
	require.Equal(t, int32(2), proxied.Load(), "only the first probe and the command may reach the website")
	require.Zero(t, unexpected.Load())
}
