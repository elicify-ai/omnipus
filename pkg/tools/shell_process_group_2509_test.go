//go:build !windows

// #2509 part A — God Mode shell process-group lifecycle tests, driven through
// the real ExecTool with real processes.
//
// Decided behaviour (Chief Architect, 2 Jan 2027):
//  1. Stop (the context is cancelled) and the time limit end the whole
//     process group: the call returns within seconds, and the started program
//     is gone.
//  2. A command that ends normally while a program it started keeps the
//     output open (`server &`) is a normal result with exit code 0 after
//     about 5 seconds (Go returns exec.ErrWaitDelay there; it must be treated
//     as success), output kept, NOT an error and NOT a timeout, and the
//     program is still alive. A command that fails with its own exit code in
//     the same situation keeps that exit code.
//  4. An ordinary short command is unchanged: output, exit code, no waiting.
//  5. The normal mode (sandbox.Run, GodMode=false) behaves the same in 1 and 2.
//
// The started program sleeps 25 s: much longer than the 15 s "within seconds"
// bound and the ~5 s WaitDelay window, so red and green are clearly apart, and
// short enough that a red run ends on its own inside a minute (the child exits
// by itself, which is what unblocks the buggy cmd.Wait). Every started process
// is killed in t.Cleanup by its exact PID, also when the test fails.
//
// Build tag !windows: these tests use POSIX sh, process groups, SIGKILL and
// signal-0 liveness checks through syscall.Kill — Unix-only. Windows has no
// process groups; the cross-platform bound there is cmd.WaitDelay.

package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// stop2509ChildLifetimeSeconds is how long the started program lives.
	// Much longer than the "within seconds" bound (15 s) and the ~5 s
	// WaitDelay window; short enough for a red run to end by itself.
	stop2509ChildLifetimeSeconds = 25
	// stop2509WithinSecondsBound is the generous upper bound for "the call
	// returns within seconds" (requirement 1) and for the ~5 s WaitDelay
	// return of requirement 2.
	stop2509WithinSecondsBound = 15 * time.Second
	// stop2509ShortCommandBound: an ordinary short command must not wait at
	// all — an accidentally added 5 s WaitDelay would trip this bound.
	stop2509ShortCommandBound = 5 * time.Second
	// stop2509ResultGuard caps a test's own wait for a call that should
	// return on its own; above the child's own 25 s lifetime so a red run
	// observes the real (late) return instead of a test-side timeout.
	stop2509ResultGuard = 60 * time.Second
	// stop2509PIDFile is the file (relative to the shell's working directory
	// == the test workspace, t.TempDir()) where the command records the
	// started program's PID.
	stop2509PIDFile = "child.pid"
)

// stop2509HoldCommand starts a program that holds the shell's stdout open
// and keeps the shell alive waiting for it, like the reported incident.
func stop2509HoldCommand() string {
	return fmt.Sprintf("sleep %d & echo $! > %s; wait", stop2509ChildLifetimeSeconds, stop2509PIDFile)
}

// stop2509ExitWhileChildHoldsCommand ends the shell (normally, with exitCode)
// while the program it started keeps stdout open.
func stop2509ExitWhileChildHoldsCommand(exitCode int) string {
	cmd := fmt.Sprintf("sleep %d & echo $! > %s; echo started", stop2509ChildLifetimeSeconds, stop2509PIDFile)
	if exitCode != 0 {
		cmd += fmt.Sprintf("; exit %d", exitCode)
	}
	return cmd
}

// stop2509NewTool builds the real ExecTool for one mode: God Mode is the path
// under repair (runUnconstrained); GodMode=false is the normal mode
// (sandbox.Run) requirement 5 compares against.
func stop2509NewTool(t *testing.T, workspace string, godMode bool) *ExecTool {
	t.Helper()
	tool, err := NewExecToolWithDeps(workspace, false, nil, ExecToolDeps{GodMode: godMode})
	require.NoError(t, err)
	return tool
}

// stop2509Launch runs Execute on its own goroutine so the test can observe the
// started program's PID and cancel the context while the call is in flight.
func stop2509Launch(tool *ExecTool, ctx context.Context, args map[string]any) <-chan *ToolResult {
	done := make(chan *ToolResult, 1)
	go func() { done <- tool.Execute(ctx, args) }()
	return done
}

// stop2509AwaitResult waits for the tool call to return and measures the time
// since `since`.
func stop2509AwaitResult(t *testing.T, done <-chan *ToolResult, since time.Time, label string) (*ToolResult, time.Duration) {
	t.Helper()
	select {
	case res := <-done:
		return res, time.Since(since)
	case <-time.After(stop2509ResultGuard):
		t.Fatalf("%s: the call did not return within %v — the started program keeps the output open and cmd.Wait is unbounded",
			label, stop2509ResultGuard)
		return nil, 0
	}
}

// stop2509WaitPIDFile waits for the command to record the started program's
// PID in path and returns it.
func stop2509WaitPIDFile(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var lastErr error
	for {
		b, err := os.ReadFile(path)
		if err == nil {
			pid, perr := strconv.Atoi(strings.TrimSpace(string(b)))
			if perr == nil && pid > 0 {
				return pid
			}
			lastErr = perr
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			t.Fatalf("SETUP: the started program never recorded its PID in %s (last error: %v)", path, lastErr)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// stop2509CleanupPID kills the exact PID in t.Cleanup, also when the test fails.
func stop2509CleanupPID(t *testing.T, pid int) {
	t.Helper()
	t.Cleanup(func() {
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
			t.Logf("cleanup: kill(%d, SIGKILL) failed: %v", pid, err)
		}
	})
}

// stop2509ExitCodeText renders a result's exit code for failure messages.
func stop2509ExitCodeText(res *ToolResult) string {
	if res == nil || res.ExitCode == nil {
		return "nil"
	}
	return strconv.Itoa(*res.ExitCode)
}

// stop2509ProcessAlive reports whether the process is alive (signal 0).
func stop2509ProcessAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// stop2509RequireGone fails unless the process is gone within `within`
// (polling, because a killed orphan may take a moment to be reaped).
func stop2509RequireGone(t *testing.T, pid int, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		if !stop2509ProcessAlive(pid) {
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("the started program (pid %d) is still alive %v after the call returned; want it gone", pid, within)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// ---------------------------------------------------------------------------
// Requirement 1 — Stop ends the whole process group (God Mode)
// ---------------------------------------------------------------------------

func TestShellGodMode2509_StopEndsProcessGroup(t *testing.T) {
	workspace := t.TempDir()
	tool := stop2509NewTool(t, workspace, true)

	ctx, cancel := context.WithCancel(bashCtx(t))
	defer cancel()

	done := stop2509Launch(tool, ctx, map[string]any{"command": stop2509HoldCommand()})
	pid := stop2509WaitPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
	stop2509CleanupPID(t, pid)
	require.True(t, stop2509ProcessAlive(pid), "SETUP: the started program must be running before Stop")

	// Stop: the call's context is cancelled while the shell waits on the
	// started program that holds the output open.
	cancel()
	stoppedAt := time.Now()
	res, elapsed := stop2509AwaitResult(t, done, stoppedAt, "Stop")
	require.NotNil(t, res)

	if elapsed >= stop2509WithinSecondsBound {
		t.Errorf("Stop returned after %v; want within %v (pid %d kept the output open until it exited)",
			elapsed, stop2509WithinSecondsBound, pid)
	}
	stop2509RequireGone(t, pid, 5*time.Second)
}

// ---------------------------------------------------------------------------
// Requirement 1 — the time limit ends the whole process group (God Mode)
// ---------------------------------------------------------------------------

func TestShellGodMode2509_TimeoutEndsProcessGroup(t *testing.T) {
	workspace := t.TempDir()
	tool := stop2509NewTool(t, workspace, true)

	startedAt := time.Now()
	done := stop2509Launch(tool, bashCtx(t), map[string]any{
		"command":         stop2509HoldCommand(),
		"timeout_seconds": 1,
	})
	pid := stop2509WaitPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
	stop2509CleanupPID(t, pid)

	res, elapsed := stop2509AwaitResult(t, done, startedAt, "timeout")
	require.NotNil(t, res)

	assert.True(t, res.TimedOut, "a command exceeding timeout_seconds must report TimedOut, got ForLLM=%q", res.ForLLM)
	assert.True(t, res.IsError, "a timed-out command must be an error, got ForLLM=%q", res.ForLLM)
	assert.Contains(t, res.ForLLM, "timed out")
	if elapsed >= stop2509WithinSecondsBound {
		t.Errorf("timeout_seconds=1 returned after %v; want within %v (pid %d kept the output open until it exited)",
			elapsed, stop2509WithinSecondsBound, pid)
	}
	stop2509RequireGone(t, pid, 5*time.Second)
}

// ---------------------------------------------------------------------------
// Requirement 2 — normal exit while a started program keeps the output open
// ---------------------------------------------------------------------------

func TestShellGodMode2509_NormalExitWithStartedChildIsSuccess(t *testing.T) {
	workspace := t.TempDir()
	tool := stop2509NewTool(t, workspace, true)

	startedAt := time.Now()
	done := stop2509Launch(tool, bashCtx(t), map[string]any{
		"command": stop2509ExitWhileChildHoldsCommand(0),
	})
	pid := stop2509WaitPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
	stop2509CleanupPID(t, pid)

	res, elapsed := stop2509AwaitResult(t, done, startedAt, "normal exit")
	require.NotNil(t, res)

	if elapsed >= stop2509WithinSecondsBound {
		t.Errorf("normal exit returned after %v; want about 5 s (WaitDelay) and within %v — got exitCode=%s isError=%v timedOut=%v",
			elapsed, stop2509WithinSecondsBound, stop2509ExitCodeText(res), res.IsError, res.TimedOut)
	}
	assert.False(t, res.IsError, "a normal exit with a started child must NOT be an error, got ForLLM=%q", res.ForLLM)
	assert.False(t, res.TimedOut, "a normal exit with a started child must NOT be a timeout, got ForLLM=%q", res.ForLLM)
	require.NotNil(t, res.ExitCode, "the exit code must be recorded")
	assert.Equal(t, 0, *res.ExitCode, "the shell exited 0; got ForLLM=%q", res.ForLLM)
	assert.Contains(t, res.ForLLM, "started", "the output produced before exit must be kept")
	assert.True(t, stop2509ProcessAlive(pid),
		"the started program (pid %d) must still be alive after a normal exit — it is not killed", pid)
}

func TestShellGodMode2509_NormalExitWithStartedChildKeepsFailureCode(t *testing.T) {
	workspace := t.TempDir()
	tool := stop2509NewTool(t, workspace, true)

	startedAt := time.Now()
	done := stop2509Launch(tool, bashCtx(t), map[string]any{
		"command": stop2509ExitWhileChildHoldsCommand(7),
	})
	pid := stop2509WaitPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
	stop2509CleanupPID(t, pid)

	res, elapsed := stop2509AwaitResult(t, done, startedAt, "failing exit")
	require.NotNil(t, res)

	if elapsed >= stop2509WithinSecondsBound {
		t.Errorf("failing exit returned after %v; want about 5 s (WaitDelay) and within %v — got exitCode=%s isError=%v timedOut=%v",
			elapsed, stop2509WithinSecondsBound, stop2509ExitCodeText(res), res.IsError, res.TimedOut)
	}
	assert.True(t, res.IsError, "a non-zero exit must be an error, got ForLLM=%q", res.ForLLM)
	assert.False(t, res.TimedOut, "a non-zero exit is not a timeout, got ForLLM=%q", res.ForLLM)
	require.NotNil(t, res.ExitCode, "the exit code must be recorded")
	assert.Equal(t, 7, *res.ExitCode, "the command's own exit code must be kept, got ForLLM=%q", res.ForLLM)
	assert.Contains(t, res.ForLLM, "started", "the output produced before exit must be kept")
	assert.True(t, stop2509ProcessAlive(pid),
		"the started program (pid %d) must still be alive after the shell exits with its own code", pid)
}

// ---------------------------------------------------------------------------
// Requirement 4 — an ordinary short command is unchanged
// ---------------------------------------------------------------------------

func TestShellGodMode2509_ShortCommandUnchanged(t *testing.T) {
	workspace := t.TempDir()
	tool := stop2509NewTool(t, workspace, true)

	startedAt := time.Now()
	res := tool.Execute(bashCtx(t), map[string]any{"command": "echo stop2509-ok"})
	elapsed := time.Since(startedAt)
	require.NotNil(t, res)

	assert.False(t, res.IsError, "an ordinary command must succeed, got ForLLM=%q", res.ForLLM)
	assert.False(t, res.TimedOut, "an ordinary command must not time out, got ForLLM=%q", res.ForLLM)
	require.NotNil(t, res.ExitCode, "the exit code must be recorded")
	assert.Equal(t, 0, *res.ExitCode, "got ForLLM=%q", res.ForLLM)
	assert.Contains(t, res.ForLLM, "stop2509-ok", "the command's output must be kept")
	if elapsed >= stop2509ShortCommandBound {
		t.Errorf("an ordinary short command returned after %v; want no waiting (below %v)", elapsed, stop2509ShortCommandBound)
	}
}

// ---------------------------------------------------------------------------
// Requirement 5 — normal mode (sandbox.Run) behaves the same in 1 and 2
// ---------------------------------------------------------------------------

func TestShellSandbox2509_StopEndsProcessGroup(t *testing.T) {
	workspace := t.TempDir()
	tool := stop2509NewTool(t, workspace, false)

	ctx, cancel := context.WithCancel(bashCtx(t))
	defer cancel()

	done := stop2509Launch(tool, ctx, map[string]any{"command": stop2509HoldCommand()})
	pid := stop2509WaitPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
	stop2509CleanupPID(t, pid)
	require.True(t, stop2509ProcessAlive(pid), "SETUP: the started program must be running before Stop")

	cancel()
	stoppedAt := time.Now()
	res, elapsed := stop2509AwaitResult(t, done, stoppedAt, "normal-mode Stop")
	require.NotNil(t, res)

	if elapsed >= stop2509WithinSecondsBound {
		t.Errorf("normal-mode Stop returned after %v; want within %v (pid %d kept the output open until it exited)",
			elapsed, stop2509WithinSecondsBound, pid)
	}
	stop2509RequireGone(t, pid, 5*time.Second)
}

func TestShellSandbox2509_TimeoutEndsProcessGroup(t *testing.T) {
	workspace := t.TempDir()
	tool := stop2509NewTool(t, workspace, false)

	startedAt := time.Now()
	done := stop2509Launch(tool, bashCtx(t), map[string]any{
		"command":         stop2509HoldCommand(),
		"timeout_seconds": 1,
	})
	pid := stop2509WaitPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
	stop2509CleanupPID(t, pid)

	res, elapsed := stop2509AwaitResult(t, done, startedAt, "normal-mode timeout")
	require.NotNil(t, res)

	assert.True(t, res.TimedOut, "a command exceeding timeout_seconds must report TimedOut, got ForLLM=%q", res.ForLLM)
	assert.True(t, res.IsError, "a timed-out command must be an error, got ForLLM=%q", res.ForLLM)
	assert.Contains(t, res.ForLLM, "timed out")
	if elapsed >= stop2509WithinSecondsBound {
		t.Errorf("normal-mode timeout_seconds=1 returned after %v; want within %v (pid %d kept the output open until it exited)",
			elapsed, stop2509WithinSecondsBound, pid)
	}
	stop2509RequireGone(t, pid, 5*time.Second)
}

func TestShellSandbox2509_NormalExitWithStartedChildIsSuccess(t *testing.T) {
	workspace := t.TempDir()
	tool := stop2509NewTool(t, workspace, false)

	startedAt := time.Now()
	done := stop2509Launch(tool, bashCtx(t), map[string]any{
		"command": stop2509ExitWhileChildHoldsCommand(0),
	})
	pid := stop2509WaitPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
	stop2509CleanupPID(t, pid)

	res, elapsed := stop2509AwaitResult(t, done, startedAt, "normal-mode normal exit")
	require.NotNil(t, res)

	if elapsed >= stop2509WithinSecondsBound {
		t.Errorf("normal-mode normal exit returned after %v; want about 5 s (WaitDelay) and within %v — got exitCode=%s isError=%v timedOut=%v",
			elapsed, stop2509WithinSecondsBound, stop2509ExitCodeText(res), res.IsError, res.TimedOut)
	}
	assert.False(t, res.IsError, "a normal exit with a started child must NOT be an error, got ForLLM=%q", res.ForLLM)
	assert.False(t, res.TimedOut, "a normal exit with a started child must NOT be a timeout, got ForLLM=%q", res.ForLLM)
	require.NotNil(t, res.ExitCode, "the exit code must be recorded")
	assert.Equal(t, 0, *res.ExitCode, "the shell exited 0; got ForLLM=%q", res.ForLLM)
	assert.Contains(t, res.ForLLM, "started", "the output produced before exit must be kept")
	assert.True(t, stop2509ProcessAlive(pid),
		"the started program (pid %d) must still be alive after a normal exit — it is not killed", pid)
}

func TestShellSandbox2509_NormalExitWithStartedChildKeepsFailureCode(t *testing.T) {
	workspace := t.TempDir()
	tool := stop2509NewTool(t, workspace, false)

	startedAt := time.Now()
	done := stop2509Launch(tool, bashCtx(t), map[string]any{
		"command": stop2509ExitWhileChildHoldsCommand(7),
	})
	pid := stop2509WaitPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
	stop2509CleanupPID(t, pid)

	res, elapsed := stop2509AwaitResult(t, done, startedAt, "normal-mode failing exit")
	require.NotNil(t, res)

	if elapsed >= stop2509WithinSecondsBound {
		t.Errorf("normal-mode failing exit returned after %v; want about 5 s (WaitDelay) and within %v — got exitCode=%s isError=%v timedOut=%v",
			elapsed, stop2509WithinSecondsBound, stop2509ExitCodeText(res), res.IsError, res.TimedOut)
	}
	assert.True(t, res.IsError, "a non-zero exit must be an error, got ForLLM=%q", res.ForLLM)
	assert.False(t, res.TimedOut, "a non-zero exit is not a timeout, got ForLLM=%q", res.ForLLM)
	require.NotNil(t, res.ExitCode, "the exit code must be recorded")
	assert.Equal(t, 7, *res.ExitCode, "the command's own exit code must be kept, got ForLLM=%q", res.ForLLM)
	assert.Contains(t, res.ForLLM, "started", "the output produced before exit must be kept")
	assert.True(t, stop2509ProcessAlive(pid),
		"the started program (pid %d) must still be alive after the shell exits with its own code", pid)
}
