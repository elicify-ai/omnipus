//go:build !windows

package tools

// The proxy login lasts only for its command. Each row starts a real background command,
// captures the proxy login its child actually received, shows that login works
// while the command runs (502 from the proxy's outside path, not 403), then
// ends the command and requires the proxy to refuse that same login (403) and
// to hold no run grant for it.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/require"
)

const backgroundLoginNeedsJoin2305 = "needs the join with the other team's proxy login"

func backgroundProxyFixture2305(t *testing.T) (*ExecTool, context.Context, string, *fakeShellApprovalRequester) {
	t.Helper()
	tool, ctx, requester, workDir := permTestFixtureNoSandbox(t, ShellModeAuto, true)
	proxy, _ := s1BashProxy(t)
	tool.proxy = proxy
	t.Cleanup(func() { _, _ = tool.sessionManager.KillAllForSession("session-1") })
	return tool, ctx, workDir, requester
}

func assertLiveLogin2305(t *testing.T, tool *ExecTool, workDir string, requester *fakeShellApprovalRequester) string {
	t.Helper()
	require.Zero(t, requester.callCount(), "an Auto command asks no card")
	require.Equal(t, 1, proxyRunGrantCount2305(t, tool.proxy),
		"one live background command must hold one run login")
	credential := shellProxyCredential1979(t, tool.proxy.Addr(), workDir)
	require.Equal(t, http.StatusBadGateway, proxyStatusForToken2305(t, tool.proxy, credential),
		"the live login must reach the proxy's outside path, not its refusal")
	return credential
}

func proxyStatusForHeader2305(proxy interface {
	ServeHTTP(w http.ResponseWriter, r *http.Request)
}, header string) int {
	req := httptest.NewRequest(http.MethodGet, "http://refused.invalid/", nil)
	req.Header.Set("Proxy-Authorization", header)
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)
	return rec.Code
}

func proxyStatusForToken2305(t *testing.T, proxy interface {
	ServeHTTP(w http.ResponseWriter, r *http.Request)
}, token string) int {
	t.Helper()
	return proxyStatusForHeader2305(proxy, "Basic "+proxyLoginHeader1979(t, token))
}

// proxyRunGrantCount2305 reads the proxy's own live run-login table (the
// unexported runHosts map) through reflection: test-only observation, no
// product seam or product edit. The read takes the proxy's own lock, the
// same one the withdrawal takes.
func proxyRunGrantCountRaw2305(proxy any) int {
	elem := reflect.ValueOf(proxy).Elem()
	muField := elem.FieldByName("mu")
	runField := elem.FieldByName("runHosts")
	if !muField.IsValid() || !runField.IsValid() || runField.Kind() != reflect.Map {
		return -1
	}
	mu := (*sync.Mutex)(unsafe.Pointer(muField.UnsafeAddr()))
	mu.Lock()
	defer mu.Unlock()
	return runField.Len()
}

func proxyRunGrantCount2305(t *testing.T, proxy any) int {
	t.Helper()
	elem := reflect.ValueOf(proxy).Elem()
	muField := elem.FieldByName("mu")
	runField := elem.FieldByName("runHosts")
	require.True(t, muField.IsValid(), "EgressProxy must have its mu field")
	require.True(t, runField.IsValid(), "EgressProxy must have its runHosts field")
	require.Equal(t, reflect.Map, runField.Kind(), "EgressProxy.runHosts must be a map")
	mu := (*sync.Mutex)(unsafe.Pointer(muField.UnsafeAddr()))
	mu.Lock()
	defer mu.Unlock()
	return runField.Len()
}

// assertBackgroundLoginRefused2305 waits briefly for the completion path to
// finish its cleanup (so a revocation placed just after the status write is
// not raced), then requires the proxy to refuse the old login with 403 and to
// hold no run grant for it.
func assertBackgroundLoginRefused2305(t *testing.T, proxy interface {
	ServeHTTP(w http.ResponseWriter, r *http.Request)
}, credential, because string) {
	t.Helper()
	header := "Basic " + proxyLoginHeader1979(t, credential)
	require.Eventually(t, func() bool {
		return proxyStatusForHeader2305(proxy, header) == http.StatusForbidden &&
			proxyRunGrantCountRaw2305(proxy) == 0
	}, 3*time.Second, 50*time.Millisecond, "%s: old login must be refused (403) with no run grant", because)
	require.Equal(t, http.StatusForbidden, proxyStatusForHeader2305(proxy, header), because)
	require.Zero(t, proxyRunGrantCountRaw2305(proxy), because)
}

func waitBackgroundStatus2305(t *testing.T, tool *ExecTool, ctx context.Context, id, want string) {
	t.Helper()
	var last ExecResponse
	require.Eventually(t, func() bool {
		poll := tool.Execute(ctx, map[string]any{"action": "poll", "session_id": id})
		if poll.IsError {
			return false
		}
		if err := json.Unmarshal([]byte(poll.ForLLM), &last); err != nil {
			return false
		}
		return last.Status == want
	}, 15*time.Second, 50*time.Millisecond, "background command must end with status %q; last=%+v", want, last)
}

func startWaitingBackground2305(t *testing.T, tool *ExecTool, ctx context.Context, workDir string, timeout float64) string {
	t.Helper()
	// The child writes its real HTTP_PROXY login, then waits for the test's
	// release file. That makes natural end, kill, timeout and chat stop
	// happen while the login is known to be live.
	command := shellProxyCapture1979("while [ ! -f release ]; do sleep 0.1; done")
	start := tool.Execute(ctx, map[string]any{
		"action":            "run",
		"command":           command,
		"run_in_background": true,
		"timeout_seconds":   timeout,
	})
	require.NotNil(t, start)
	require.False(t, start.IsError, "background start must succeed:\n%s", start.ForLLM)
	id := mustSessionID(t, start)
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(filepath.Join(workDir, shellProxyURLFile1979))
		return err == nil && len(data) > 0
	}, 10*time.Second, 25*time.Millisecond, "child must write the proxy login it received")
	return id
}

func TestBackgroundLoginRefusedAfterEnd2305(t *testing.T) {
	t.Run("a_natural_end", func(t *testing.T) {
		t.Log(backgroundLoginNeedsJoin2305)
		tool, ctx, workDir, requester := backgroundProxyFixture2305(t)
		id := startWaitingBackground2305(t, tool, ctx, workDir, 30)
		credential := assertLiveLogin2305(t, tool, workDir, requester)

		require.NoError(t, os.WriteFile(filepath.Join(workDir, "release"), []byte("go"), 0o600))
		waitBackgroundStatus2305(t, tool, ctx, id, "done")

		assertBackgroundLoginRefused2305(t, tool.proxy, credential,
			"the login must be invalid after the background command ends naturally")
	})

	t.Run("b_kill", func(t *testing.T) {
		t.Log(backgroundLoginNeedsJoin2305)
		tool, ctx, workDir, requester := backgroundProxyFixture2305(t)
		id := startWaitingBackground2305(t, tool, ctx, workDir, 30)
		credential := assertLiveLogin2305(t, tool, workDir, requester)

		kill := tool.Execute(ctx, map[string]any{"action": "kill", "session_id": id})
		require.NotNil(t, kill)
		require.False(t, kill.IsError, "kill must succeed:\n%s", kill.ForLLM)
		waitBackgroundStatus2305(t, tool, ctx, id, "killed")

		assertBackgroundLoginRefused2305(t, tool.proxy, credential,
			"the login must be invalid after kill")
	})

	t.Run("c_time_limit", func(t *testing.T) {
		t.Log(backgroundLoginNeedsJoin2305)
		tool, ctx, workDir, requester := backgroundProxyFixture2305(t)
		id := startWaitingBackground2305(t, tool, ctx, workDir, 5)
		credential := assertLiveLogin2305(t, tool, workDir, requester)

		waitBackgroundStatus2305(t, tool, ctx, id, "timeout")

		assertBackgroundLoginRefused2305(t, tool.proxy, credential,
			"the login must be invalid after the time limit")
	})

	t.Run("d_chat_stopped", func(t *testing.T) {
		t.Log(backgroundLoginNeedsJoin2305)
		tool, ctx, workDir, requester := backgroundProxyFixture2305(t)
		id := startWaitingBackground2305(t, tool, ctx, workDir, 30)
		credential := assertLiveLogin2305(t, tool, workDir, requester)

		killed, failed := tool.sessionManager.KillAllForSession("session-1")
		require.Equal(t, 1, killed, "the chat stop must find and kill its background command")
		require.Zero(t, failed, "the chat stop must kill cleanly")
		waitBackgroundStatus2305(t, tool, ctx, id, "canceled")

		assertBackgroundLoginRefused2305(t, tool.proxy, credential,
			"the login must be invalid after the chat is stopped")
	})

	t.Run("e_start_that_failed", func(t *testing.T) {
		t.Log(backgroundLoginNeedsJoin2305)
		tool, ctx, _, _ := permTestFixtureNoSandbox(t, ShellModeAuto, true)
		proxy, _ := s1BashProxy(t)
		tool.proxy = proxy
		t.Setenv("PATH", "") // exec.Command("sh", ...) fails to resolve and Start fails

		result := tool.Execute(ctx, map[string]any{
			"action":            "run",
			"command":           "touch should-not-exist",
			"run_in_background": true,
			"timeout_seconds":   float64(10),
		})
		require.NotNil(t, result)
		require.True(t, result.IsError, "a start that failed must be an error: %s", result.ForLLM)
		require.Contains(t, result.ForLLM, "failed to start command",
			"the result must name the failed start: %s", result.ForLLM)
		require.Zero(t, proxyRunGrantCount2305(t, proxy),
			"a start that failed must leave no run login stored")
	})
}
