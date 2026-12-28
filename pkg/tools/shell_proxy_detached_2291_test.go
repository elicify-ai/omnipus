//go:build linux

// Linux only: the fixtures use setsid(1) and /proc.

package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
)

// #2291: the one-time login lives exactly as long as the background command is
// shown as running.

// processEndedDetached2291 reports whether pid no longer runs anything: it is
// gone, or it has exited and only waits to be reaped.
func processEndedDetached2291(pid int) bool {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	_, rest, ok := strings.Cut(string(stat), ") ")
	return ok && strings.HasPrefix(rest, "Z")
}

type heldCommandDetached2291 struct {
	tool      *ExecTool
	ctx       context.Context
	sessionID string
	login     string
	target    string
	childPID  int
}

// startHeldDetached2291 starts an approved background command running script,
// which must leave the proxy address in address.txt and the process id of the
// child that keeps the output open in child.pid. The child is ended and the
// command's completion awaited when the test ends.
func startHeldDetached2291(t *testing.T, script string, timeoutSeconds float64) heldCommandDetached2291 {
	t.Helper()
	target, _, unexpected := proxyOrigin2291(t, proxyBody2291)
	tool, ctx, approval := proxyCommandFixture2291(t)
	approval.recordGrant = false
	writeProxyFixture2291(t, tool, "held.sh", script)

	completed := make(chan *ToolResult, 1)
	started := false
	readChild := func() (int, error) {
		raw, err := os.ReadFile(filepath.Join(tool.workingDir, "child.pid"))
		if err != nil {
			return 0, err
		}
		return strconv.Atoi(string(raw))
	}
	t.Cleanup(func() {
		if !started {
			return
		}
		pid, err := readChild()
		if err != nil || pid <= 1 {
			t.Errorf("cannot identify the child to end: %v", err)
			return
		}
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			t.Errorf("end the child: %v", err)
		}
		select {
		case <-completed:
		case <-time.After(10 * time.Second):
			t.Error("the command did not complete after its child ended")
		}
		for deadline := time.Now().Add(5 * time.Second); !processEndedDetached2291(pid); time.Sleep(10 * time.Millisecond) {
			if !time.Now().Before(deadline) {
				t.Error("the child is still running")
				return
			}
		}
	})

	var start *ToolResult
	withFixedRandom2291(func() {
		start = tool.ExecuteAsync(ctx, map[string]any{
			"action": "run", "command": "sh held.sh && " + curl2291 + "-o response.txt " + target,
			"run_in_background": true, "timeout_seconds": timeoutSeconds,
		}, func(_ context.Context, result *ToolResult) { completed <- result })
	})
	require.NotNil(t, start)
	require.False(t, start.IsError, "approved background command did not start")
	started = true
	var session generated.BashSessionResult
	require.True(t, json.Unmarshal([]byte(start.ForLLM), &session) == nil, "invalid background start response")

	var address []byte
	var childPID int
	require.Eventually(t, func() bool {
		var addressErr, childErr error
		address, addressErr = os.ReadFile(filepath.Join(tool.workingDir, "address.txt"))
		childPID, childErr = readChild()
		return addressErr == nil && childErr == nil
	}, 4*time.Second, 10*time.Millisecond, "the command did not get as far as starting its child")
	output, err := os.Readlink("/proc/" + strconv.Itoa(childPID) + "/fd/1")
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(output, "pipe:"), "fixture: the child must keep the command's output open, has %q", output)

	parsed, err := url.Parse(string(address))
	require.NoError(t, err)
	require.NotNil(t, parsed.User, "the command was given no login")
	login := parsed.User.Username()
	require.Equal(t, madeUpOnceLogin2291, login, "fixture must use the made-up one-time login")
	require.Equal(t, http.StatusOK, loginProbe2291(t, tool.proxy.Addr(), login, target),
		"positive control: the login must work while the command runs")
	require.Zero(t, unexpected.Load())
	return heldCommandDetached2291{
		tool: tool, ctx: ctx, sessionID: session.SessionId, login: login, target: target, childPID: childPID,
	}
}

func (h heldCommandDetached2291) shownStatus(t *testing.T) string {
	t.Helper()
	result := h.tool.Execute(h.ctx, map[string]any{"action": "poll", "session_id": h.sessionID})
	require.NotNil(t, result)
	require.False(t, result.IsError, "poll failed")
	var session generated.BashSessionResult
	require.True(t, json.Unmarshal([]byte(result.ForLLM), &session) == nil, "invalid poll response")
	return session.Status
}

// requireRefused gives the withdrawal a moment, then requires it.
func (h heldCommandDetached2291) requireRefused(t *testing.T) {
	t.Helper()
	status := loginProbe2291(t, h.tool.proxy.Addr(), h.login, h.target)
	for deadline := time.Now().Add(3 * time.Second); status != approvalRefused2291 && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
		status = loginProbe2291(t, h.tool.proxy.Addr(), h.login, h.target)
	}
	require.Equal(t, approvalRefused2291, status, "the one-time login still works after the command stopped being shown as running")
}

func (h heldCommandDetached2291) kill(t *testing.T) {
	t.Helper()
	result := h.tool.Execute(h.ctx, map[string]any{"action": "kill", "session_id": h.sessionID})
	require.NotNil(t, result)
	require.False(t, result.IsError, "kill failed")
}

const addressDetached2291 = `printf '%s' "$http_proxy" > address.tmp && mv address.tmp address.txt` + "\n"

// The child records its own process id, then stays, holding the output.
const childDetached2291 = `sh -c 'printf %s $$ > child.tmp && mv child.tmp child.pid && exec sleep 30.02291' &` + "\n"

// #2291: stopping a command whose child left for its own session still ends the
// one-time login, although that child keeps the output open.
func TestShellOnceLoginEndsWithDetachedChildHoldingOutput2291(t *testing.T) {
	for _, tc := range []struct {
		name           string
		timeoutSeconds float64
		end            func(t *testing.T, h heldCommandDetached2291)
		status         SessionStatus
	}{
		{
			name: "killed", timeoutSeconds: 60, status: StatusKilled,
			end: func(t *testing.T, h heldCommandDetached2291) { h.kill(t) },
		},
		{
			name: "time_limit", timeoutSeconds: 5, status: StatusTimeout,
			end: func(*testing.T, heldCommandDetached2291) {},
		},
		{
			name: "chat_stop", timeoutSeconds: 60, status: StatusCanceled,
			end: func(t *testing.T, h heldCommandDetached2291) {
				killed, failed := h.tool.sessionManager.KillAllForSession(ToolTranscriptSessionID(h.ctx))
				require.Equal(t, 1, killed, "the chat stop must end the command")
				require.Zero(t, failed)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := startHeldDetached2291(t, addressDetached2291+"setsid "+childDetached2291+"wait\n", tc.timeoutSeconds)
			sid, err := unix.Getsid(h.childPID)
			require.NoError(t, err)
			require.Equal(t, h.childPID, sid, "fixture: the child must lead its own session")

			tc.end(t, h)
			require.Eventually(t, func() bool { return h.shownStatus(t) == string(tc.status) },
				10*time.Second, 20*time.Millisecond, "the command is still shown as running")
			h.requireRefused(t)
		})
	}
}

// #2291 counter row: a command whose shell has ended while its child keeps the
// output is still shown as running, so its login keeps working until the
// command is ended.
func TestShellOnceLoginLastsWhileLeftBehindChildRuns2291(t *testing.T) {
	h := startHeldDetached2291(t, addressDetached2291+childDetached2291, 60)
	session, err := h.tool.sessionManager.Get(h.sessionID)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return processEndedDetached2291(session.PID) },
		5*time.Second, 10*time.Millisecond, "fixture: the command's shell must have ended")
	require.False(t, processEndedDetached2291(h.childPID), "fixture: the child must still run")

	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		require.Equal(t, string(StatusRunning), h.shownStatus(t), "the command must still be shown as running")
		require.Equal(t, http.StatusOK, loginProbe2291(t, h.tool.proxy.Addr(), h.login, h.target),
			"the login was withdrawn while the command is shown as running")
	}

	h.kill(t)
	require.Equal(t, string(StatusKilled), h.shownStatus(t))
	h.requireRefused(t)
}
