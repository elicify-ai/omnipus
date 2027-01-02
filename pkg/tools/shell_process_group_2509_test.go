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
	"errors"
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
	// stop2509AfterShellEndBound bounds a Stop or time limit that lands after
	// the shell has already ended while a started program holds output open.
	// Strictly below the 5 s WaitDelay floor (by 1 s) and well above the 1 s
	// SIGTERM->SIGKILL grace so "returns well before the 5 s are over" is
	// proven deterministically without CI-load flakiness.
	stop2509AfterShellEndBound = 4 * time.Second
	// stop2509TimeLimitReturnBound: the call with that time limit returns before the
	// 5 s wait limit of a shell that ended at once could have ended it.
	stop2509TimeLimitReturnBound = 4700 * time.Millisecond
	// stop2509TimeoutDuringWaitSeconds is the timeout_seconds value used when
	// testing the time limit in the post-shell-exit wait window: large enough
	// for shell startup+exit (~0.05 s) to finish cleanly beforehand, small
	// enough that a group kill returns well before the ~5 s WaitDelay expires.
	stop2509TimeoutDuringWaitSeconds = 3
	// stop2509ShellExitSetupBound caps how long shell startup+exit may take
	// before the timeout test enters the post-shell-exit wait window.
	stop2509ShellExitSetupBound = 2500 * time.Millisecond
	// stop2509ResultGuard caps a test's own wait for a call that should
	// return on its own; above the child's own 25 s lifetime so a red run
	// observes the real (late) return instead of a test-side timeout.
	stop2509ResultGuard = 60 * time.Second
	// stop2509PIDFile is the file (relative to the shell's working directory
	// == the test workspace, t.TempDir()) where the command records the
	// started program's PID.
	stop2509PIDFile = "child.pid"
	// stop2509ShellPIDFile is where the command atomically records the shell's
	// own PID right before exiting so tests can prove from the OS kernel
	// (kill(pid, 0) == ESRCH) that the shell has ended before cancelling.
	stop2509ShellPIDFile = "shell.pid"
	// stop2509OutputCutOffNotice is the exact line SPEC-2 §2 requires after a
	// normal end whose output wait limit cut off a still-running program.
	stop2509OutputCutOffNotice = "A program started by this command is still running. Its output is no longer captured, and it may stop when it next writes. Use run_in_background=true for servers."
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
	deadline := time.Now().Add(30 * time.Second)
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
	stop2509CleanupPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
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

	assert.True(t, res.IsError, "a stopped command must be an error, got ForLLM=%q", res.ForLLM)
	assert.False(t, res.TimedOut, "a stopped command must not be reported as timed out, got ForLLM=%q", res.ForLLM)
	if res.ExitCode != nil {
		assert.NotEqual(t, 0, *res.ExitCode, "a stopped command must not report exit code 0, got ForLLM=%q", res.ForLLM)
	}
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
	stop2509CleanupPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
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
	stop2509CleanupPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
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
	stop2509CleanupPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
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
	stop2509CleanupPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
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

	assert.True(t, res.IsError, "a stopped command must be an error, got ForLLM=%q", res.ForLLM)
	assert.False(t, res.TimedOut, "a stopped command must not be reported as timed out, got ForLLM=%q", res.ForLLM)
	if res.ExitCode != nil {
		assert.NotEqual(t, 0, *res.ExitCode, "a stopped command must not report exit code 0, got ForLLM=%q", res.ForLLM)
	}
	if elapsed >= stop2509WithinSecondsBound {
		t.Errorf("normal-mode Stop returned after %v; want within %v (pid %d kept the output open until it exited)",
			elapsed, stop2509WithinSecondsBound, pid)
	}
	stop2509RequireGone(t, pid, 5*time.Second)
}

func TestShellSandbox2509_TimeoutEndsProcessGroup(t *testing.T) {
	workspace := t.TempDir()
	stop2509CleanupPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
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
	stop2509CleanupPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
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
	stop2509CleanupPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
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

// ---------------------------------------------------------------------------
// #2509 part A round 2 (SPEC-2) — post-shell-exit Stop/timeout, Wait-returns-nil
// trap, own exit code 7, exact OutputCutOff notice line, and preservation cases
// ---------------------------------------------------------------------------

// stop2509HoldWithOutputCommand starts a pipe-holding program, publishes both
// PIDs atomically, writes "started" to stdout, and keeps the shell alive in
// `wait` until Stop or the time limit arrives.
func stop2509HoldWithOutputCommand() string {
	return fmt.Sprintf(
		"sleep %d & echo $! > %s.tmp && mv %s.tmp %s; echo started; echo $$ > %s.tmp && mv %s.tmp %s; wait",
		stop2509ChildLifetimeSeconds,
		stop2509PIDFile, stop2509PIDFile, stop2509PIDFile,
		stop2509ShellPIDFile, stop2509ShellPIDFile, stop2509ShellPIDFile,
	)
}

// stop2509AwaitingOutputCommand starts a pipe-holding program, publishes both
// PIDs atomically, writes "started" to stdout, and ends the shell immediately
// with exitCode while the started program still holds stdout/stderr open.
func stop2509AwaitingOutputCommand(exitCode int) string {
	cmd := fmt.Sprintf(
		"sleep %d & echo $! > %s.tmp && mv %s.tmp %s; echo started; echo $$ > %s.tmp && mv %s.tmp %s",
		stop2509ChildLifetimeSeconds,
		stop2509PIDFile, stop2509PIDFile, stop2509PIDFile,
		stop2509ShellPIDFile, stop2509ShellPIDFile, stop2509ShellPIDFile,
	)
	if exitCode != 0 {
		cmd += fmt.Sprintf("; exit %d", exitCode)
	}
	return cmd
}

// stop2509RequireShellExited proves directly from the OS kernel (without
// guessing with a sleep) that shellPID has exited and been reaped by
// cmd.Wait: POSIX kill(pid, 0) returns ESRCH only once the zombie is reaped.
func stop2509RequireShellExited(t *testing.T, shellPID int, within time.Duration) {
	t.Helper()
	require.True(t, shellPID > 0 && shellPID != os.Getpid(), "SETUP: invalid shell PID %d", shellPID)
	deadline := time.Now().Add(within)
	for {
		err := syscall.Kill(shellPID, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("SETUP: shell (pid %d) did not exit within %v (last kill(0) err: %v)", shellPID, within, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// stop2509RequireNotDone verifies that the in-flight tool call has not
// returned yet (it is still waiting on the open output pipe).
func stop2509RequireNotDone(t *testing.T, done <-chan *ToolResult, label string) {
	t.Helper()
	select {
	case res := <-done:
		t.Fatalf("SETUP: %s returned before cancel/timeout while child still holds output (isError=%v exitCode=%s ForLLM=%q)",
			label, res.IsError, stop2509ExitCodeText(res), res.ForLLM)
	default:
	}
}

// stop2509RequireHasExactLine asserts that text contains wantLine as an exact
// whole line (not merely a substring).
func stop2509RequireHasExactLine(t *testing.T, text, wantLine, label string) {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if line == wantLine {
			return
		}
	}
	t.Errorf("%s: expected exact line %q in ForLLM; got %q", label, wantLine, text)
}

// stop2509RequireNoCutOffNotice asserts that the SPEC-2 §2 cut-off notice line
// does not appear in text.
func stop2509RequireNoCutOffNotice(t *testing.T, text, label string) {
	t.Helper()
	if strings.Contains(text, stop2509OutputCutOffNotice) {
		t.Errorf("%s: unexpected cut-off notice line in ForLLM; got %q", label, text)
	}
}

// stop2509CleanupPIDFile ends the started program when the test is over, also
// when the test failed before it had read the PID file.
func stop2509CleanupPIDFile(t *testing.T, path string) {
	t.Helper()
	t.Cleanup(func() {
		b, err := os.ReadFile(path)
		if err != nil {
			return // nothing was started
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil || pid <= 1 {
			t.Logf("cleanup: unusable PID file %s: %q", path, b)
			return
		}
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			t.Logf("cleanup: kill(%d, SIGKILL) failed: %v", pid, err)
		}
	})
}

func stop2509RunStopWhileShellRunning(t *testing.T, godMode bool) {
	t.Helper()
	mode := "Sandbox"
	if godMode {
		mode = "GodMode"
	}
	workspace := t.TempDir()
	stop2509CleanupPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
	tool := stop2509NewTool(t, workspace, godMode)

	ctx, cancel := context.WithCancel(bashCtx(t))
	defer cancel()

	done := stop2509Launch(tool, ctx, map[string]any{"command": stop2509HoldWithOutputCommand()})
	childPID := stop2509WaitPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
	stop2509CleanupPID(t, childPID)
	shellPID := stop2509WaitPIDFile(t, filepath.Join(workspace, stop2509ShellPIDFile))

	require.True(t, stop2509ProcessAlive(shellPID), "SETUP: shell (pid %d) must still be alive before Stop", shellPID)
	require.True(t, stop2509ProcessAlive(childPID), "SETUP: child (pid %d) must still be alive before Stop", childPID)
	stop2509RequireNotDone(t, done, mode+" Stop while shell running")

	cancel()
	stoppedAt := time.Now()
	res, elapsed := stop2509AwaitResult(t, done, stoppedAt, mode+" Stop while shell running")
	require.NotNil(t, res)

	assert.Less(t, elapsed, stop2509AfterShellEndBound,
		"%s Stop while shell running took %v; want < %v", mode, elapsed, stop2509AfterShellEndBound)
	stop2509RequireGone(t, childPID, 10*time.Second)
	assert.True(t, res.IsError, "%s Stop while shell running must be an error, got ForLLM=%q", mode, res.ForLLM)
	assert.False(t, res.TimedOut, "%s Stop while shell running must not report TimedOut, got ForLLM=%q", mode, res.ForLLM)
	if res.ExitCode != nil {
		assert.NotEqual(t, 0, *res.ExitCode, "%s Stop while shell running must not report exit code 0, got ForLLM=%q", mode, res.ForLLM)
	}
	assert.Contains(t, res.ForLLM, "started", "%s Stop while shell running must keep output captured so far", mode)
	stop2509RequireNoCutOffNotice(t, res.ForLLM, mode+" Stop while shell running")
}

func stop2509RunStopWhileAwaitingOutput(t *testing.T, godMode bool, shellExitCode int) {
	t.Helper()
	mode := "Sandbox"
	if godMode {
		mode = "GodMode"
	}
	workspace := t.TempDir()
	stop2509CleanupPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
	tool := stop2509NewTool(t, workspace, godMode)

	ctx, cancel := context.WithCancel(bashCtx(t))
	defer cancel()

	done := stop2509Launch(tool, ctx, map[string]any{
		"command": stop2509AwaitingOutputCommand(shellExitCode),
	})
	childPID := stop2509WaitPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
	stop2509CleanupPID(t, childPID)
	shellPID := stop2509WaitPIDFile(t, filepath.Join(workspace, stop2509ShellPIDFile))

	// Prove directly from the kernel that the shell has exited and been reaped
	// while its started program still holds the output pipe open.
	stop2509RequireShellExited(t, shellPID, 30*time.Second)
	require.True(t, stop2509ProcessAlive(childPID),
		"SETUP: child (pid %d) must still be alive after shell (pid %d) ended", childPID, shellPID)
	stop2509RequireNotDone(t, done, mode+" Stop while awaiting output")

	cancel()
	stoppedAt := time.Now()
	label := fmt.Sprintf("%s Stop while awaiting output (shell exit %d)", mode, shellExitCode)
	res, elapsed := stop2509AwaitResult(t, done, stoppedAt, label)
	require.NotNil(t, res)

	assert.Less(t, elapsed, stop2509AfterShellEndBound,
		"%s returned after %v; want well before the 5 s wait limit (< %v)", label, elapsed, stop2509AfterShellEndBound)
	stop2509RequireGone(t, childPID, 10*time.Second)
	assert.True(t, res.IsError, "%s must be an error (Wait returning nil/ExitError must not hide Stop), got ForLLM=%q", label, res.ForLLM)
	assert.False(t, res.TimedOut, "%s must not report TimedOut, got ForLLM=%q", label, res.ForLLM)
	if res.ExitCode != nil {
		assert.NotEqual(t, 0, *res.ExitCode, "%s must not report exit code 0, got ForLLM=%q", label, res.ForLLM)
	}
	assert.Contains(t, res.ForLLM, "started", "%s must keep output captured so far", label)
	stop2509RequireNoCutOffNotice(t, res.ForLLM, label)

	if shellExitCode != 0 {
		if res.ExitCode != nil {
			assert.NotEqual(t, shellExitCode, *res.ExitCode, "%s: the shell's own exit code must not hide the Stop", label)
		}
		assert.NotContains(t, res.ForLLM, fmt.Sprintf("[Command exited with code %d]", shellExitCode),
			"%s: the shell's own exit code must not hide the Stop", label)
	}
}

func stop2509RunTimeoutWhileShellRunning(t *testing.T, godMode bool) {
	t.Helper()
	mode := "Sandbox"
	if godMode {
		mode = "GodMode"
	}
	workspace := t.TempDir()
	stop2509CleanupPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
	tool := stop2509NewTool(t, workspace, godMode)

	startedAt := time.Now()
	done := stop2509Launch(tool, bashCtx(t), map[string]any{
		"command":         stop2509HoldWithOutputCommand(),
		"timeout_seconds": stop2509TimeoutDuringWaitSeconds,
	})
	childPID := stop2509WaitPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
	stop2509CleanupPID(t, childPID)
	shellPID := stop2509WaitPIDFile(t, filepath.Join(workspace, stop2509ShellPIDFile))

	require.True(t, stop2509ProcessAlive(shellPID), "SETUP: shell (pid %d) must still be alive before timeout", shellPID)
	require.True(t, stop2509ProcessAlive(childPID), "SETUP: child (pid %d) must still be alive before timeout", childPID)
	stop2509RequireNotDone(t, done, mode+" timeout while shell running")

	res, elapsed := stop2509AwaitResult(t, done, startedAt, mode+" timeout while shell running")
	require.NotNil(t, res)

	assert.Less(t, elapsed, stop2509WithinSecondsBound,
		"%s timeout=%ds while shell running returned after %v; want long before the started program ends",
		mode, stop2509TimeoutDuringWaitSeconds, elapsed)
	stop2509RequireGone(t, childPID, 10*time.Second)
	assert.True(t, res.TimedOut, "%s timeout while shell running must report TimedOut, got ForLLM=%q", mode, res.ForLLM)
	assert.True(t, res.IsError, "%s timeout while shell running must be an error, got ForLLM=%q", mode, res.ForLLM)
	if res.ExitCode != nil {
		assert.NotEqual(t, 0, *res.ExitCode, "%s timeout while shell running must not report exit code 0, got ForLLM=%q", mode, res.ForLLM)
	}
	assert.Contains(t, res.ForLLM, "timed out", "%s timeout while shell running must report timeout", mode)
	assert.Contains(t, res.ForLLM, "started", "%s timeout while shell running must keep output captured so far", mode)
	stop2509RequireNoCutOffNotice(t, res.ForLLM, mode+" timeout while shell running")
}

func stop2509RunTimeoutWhileAwaitingOutput(t *testing.T, godMode bool, shellExitCode int) {
	t.Helper()
	mode := "Sandbox"
	if godMode {
		mode = "GodMode"
	}
	workspace := t.TempDir()
	stop2509CleanupPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
	tool := stop2509NewTool(t, workspace, godMode)

	startedAt := time.Now()
	done := stop2509Launch(tool, bashCtx(t), map[string]any{
		"command":         stop2509AwaitingOutputCommand(shellExitCode),
		"timeout_seconds": stop2509TimeoutDuringWaitSeconds,
	})
	childPID := stop2509WaitPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
	stop2509CleanupPID(t, childPID)
	shellPID := stop2509WaitPIDFile(t, filepath.Join(workspace, stop2509ShellPIDFile))

	stop2509RequireShellExited(t, shellPID, 30*time.Second)
	setupElapsed := time.Since(startedAt)
	require.Less(t, setupElapsed, stop2509ShellExitSetupBound,
		"SETUP: shell must exit well before the %ds timeout so timeout lands while awaiting output (took %v)",
		stop2509TimeoutDuringWaitSeconds, setupElapsed)
	require.True(t, stop2509ProcessAlive(childPID),
		"SETUP: child (pid %d) must still be alive when awaiting output", childPID)
	stop2509RequireNotDone(t, done, mode+" timeout while awaiting output")

	label := fmt.Sprintf("%s timeout while awaiting output (shell exit %d)", mode, shellExitCode)
	res, elapsed := stop2509AwaitResult(t, done, startedAt, label)
	require.NotNil(t, res)

	assert.Less(t, elapsed, stop2509TimeLimitReturnBound,
		"%s returned after %v; want soon after the %ds timeout and before the 5 s wait limit (< %v)",
		label, elapsed, stop2509TimeoutDuringWaitSeconds, stop2509TimeLimitReturnBound)
	stop2509RequireGone(t, childPID, 10*time.Second)
	assert.True(t, res.TimedOut, "%s must report TimedOut (Wait returning nil/ExitError must not hide timeout), got ForLLM=%q", label, res.ForLLM)
	assert.True(t, res.IsError, "%s must be an error, got ForLLM=%q", label, res.ForLLM)
	if res.ExitCode != nil {
		assert.NotEqual(t, 0, *res.ExitCode, "%s must not report exit code 0, got ForLLM=%q", label, res.ForLLM)
	}
	assert.Contains(t, res.ForLLM, "timed out", "%s must report timed out", label)
	assert.Contains(t, res.ForLLM, "started", "%s must keep output captured so far", label)
	stop2509RequireNoCutOffNotice(t, res.ForLLM, label)
	if shellExitCode != 0 {
		assert.NotContains(t, res.ForLLM, fmt.Sprintf("[Command exited with code %d]", shellExitCode),
			"%s must report timed out, not a plain exit %d; got ForLLM=%q", label, shellExitCode, res.ForLLM)
	}
}

func stop2509RunNormalExitCutOffExactNotice(t *testing.T, godMode bool, shellExitCode int) {
	t.Helper()
	mode := "Sandbox"
	if godMode {
		mode = "GodMode"
	}
	workspace := t.TempDir()
	stop2509CleanupPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
	tool := stop2509NewTool(t, workspace, godMode)

	startedAt := time.Now()
	done := stop2509Launch(tool, bashCtx(t), map[string]any{
		"command": stop2509AwaitingOutputCommand(shellExitCode),
	})
	childPID := stop2509WaitPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
	stop2509CleanupPID(t, childPID)

	label := fmt.Sprintf("%s normal exit %d with cut-off output", mode, shellExitCode)
	res, elapsed := stop2509AwaitResult(t, done, startedAt, label)
	require.NotNil(t, res)

	assert.Less(t, elapsed, stop2509WithinSecondsBound, "%s returned after %v; want ~5 s (< %v)", label, elapsed, stop2509WithinSecondsBound)
	assert.False(t, res.TimedOut, "%s must not report TimedOut, got ForLLM=%q", label, res.ForLLM)
	require.NotNil(t, res.ExitCode, "%s must record exit code", label)
	assert.Equal(t, shellExitCode, *res.ExitCode, "%s must preserve exit code %d, got ForLLM=%q", label, shellExitCode, res.ForLLM)
	if shellExitCode == 0 {
		assert.False(t, res.IsError, "%s must not be an error, got ForLLM=%q", label, res.ForLLM)
	} else {
		assert.True(t, res.IsError, "%s must be an error for exit %d, got ForLLM=%q", label, shellExitCode, res.ForLLM)
	}
	assert.Contains(t, res.ForLLM, "started", "%s must keep output captured before cut-off", label)
	stop2509RequireHasExactLine(t, res.ForLLM, stop2509OutputCutOffNotice, label)
	assert.True(t, stop2509ProcessAlive(childPID),
		"%s: the started program (pid %d) must still be alive after a normal exit", label, childPID)
}

func stop2509RunOutputEndsByItselfNoNotice(t *testing.T, godMode bool) {
	t.Helper()
	mode := "Sandbox"
	if godMode {
		mode = "GodMode"
	}
	t.Run("redirected_child_output_closes_itself", func(t *testing.T) {
		workspace := t.TempDir()
		stop2509CleanupPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
		tool := stop2509NewTool(t, workspace, godMode)

		ctx, cancel := context.WithCancel(bashCtx(t))
		defer cancel()

		// Background program redirects stdout/stderr so the pipe closes by
		// itself immediately while the program stays alive.
		cmd := fmt.Sprintf("sleep 10 >/dev/null 2>&1 & echo $! > %s.tmp && mv %s.tmp %s; echo started",
			stop2509PIDFile, stop2509PIDFile, stop2509PIDFile)
		startedAt := time.Now()
		res := tool.Execute(ctx, map[string]any{"command": cmd})
		elapsed := time.Since(startedAt)
		require.NotNil(t, res)

		childPID := stop2509WaitPIDFile(t, filepath.Join(workspace, stop2509PIDFile))
		stop2509CleanupPID(t, childPID)

		assert.Less(t, elapsed, 4500*time.Millisecond, "%s: output ended by itself and must not wait 5 s (got %v)", mode, elapsed)
		assert.False(t, res.IsError, "%s: normal exit with closed output must succeed, got ForLLM=%q", mode, res.ForLLM)
		assert.False(t, res.TimedOut, "%s: must not time out, got ForLLM=%q", mode, res.ForLLM)
		require.NotNil(t, res.ExitCode, "%s: exit code must be recorded", mode)
		assert.Equal(t, 0, *res.ExitCode, "%s: exit code must be 0, got ForLLM=%q", mode, res.ForLLM)
		assert.Contains(t, res.ForLLM, "started", "%s: stdout must be kept", mode)
		stop2509RequireNoCutOffNotice(t, res.ForLLM, mode+" output ended by itself")
		require.True(t, stop2509ProcessAlive(childPID), "%s: child (pid %d) must still be alive after Wait returned", mode, childPID)

		// Canceling the caller's context after Wait returned must not fire a
		// leaked watch against the finished command's process group (SPEC-2 §1).
		cancel()
		time.Sleep(250 * time.Millisecond)
		assert.True(t, stop2509ProcessAlive(childPID),
			"%s: child (pid %d) was killed by a late signal after Wait returned and ctx was canceled", mode, childPID)
	})

	t.Run("nonzero_exit_without_cutoff_has_no_notice", func(t *testing.T) {
		workspace := t.TempDir()
		tool := stop2509NewTool(t, workspace, godMode)

		res := tool.Execute(bashCtx(t), map[string]any{"command": "echo fail-normal; exit 7"})
		require.NotNil(t, res)
		assert.True(t, res.IsError)
		assert.False(t, res.TimedOut)
		require.NotNil(t, res.ExitCode)
		assert.Equal(t, 7, *res.ExitCode)
		assert.Contains(t, res.ForLLM, "fail-normal")
		stop2509RequireNoCutOffNotice(t, res.ForLLM, mode+" exit 7 without cut-off")
	})
}

func stop2509RunEndedCompletelyBeforeCancel(t *testing.T, godMode bool) {
	t.Helper()
	mode := "Sandbox"
	if godMode {
		mode = "GodMode"
	}
	workspace := t.TempDir()
	tool := stop2509NewTool(t, workspace, godMode)

	ctx, cancel := context.WithCancel(bashCtx(t))
	defer cancel()

	startedAt := time.Now()
	done := stop2509Launch(tool, ctx, map[string]any{
		"command": fmt.Sprintf("echo done-before-cancel; echo $$ > %s.tmp && mv %s.tmp %s; exit 0",
			stop2509ShellPIDFile, stop2509ShellPIDFile, stop2509ShellPIDFile),
	})
	res, elapsed := stop2509AwaitResult(t, done, startedAt, mode+" command ended completely before cancel")
	require.NotNil(t, res)

	// Cancel only after the command and its output have ended completely.
	cancel()

	assert.Less(t, elapsed, 4500*time.Millisecond, "%s: ordinary command must return promptly (got %v)", mode, elapsed)
	assert.False(t, res.IsError, "%s: command that ended completely before cancel must stay a success, got ForLLM=%q", mode, res.ForLLM)
	assert.False(t, res.TimedOut, "%s: must not report TimedOut, got ForLLM=%q", mode, res.ForLLM)
	require.NotNil(t, res.ExitCode, "%s: exit code must be recorded", mode)
	assert.Equal(t, 0, *res.ExitCode, "%s: exit code must stay 0, got ForLLM=%q", mode, res.ForLLM)
	assert.Contains(t, res.ForLLM, "done-before-cancel", "%s: output must be kept", mode)
	stop2509RequireNoCutOffNotice(t, res.ForLLM, mode+" ended completely before cancel")
}

// --- Stop while the shell is still running (both modes) ---

func TestShellGodMode2509_StopWhileShellRunningKeepsOutputAndEndsGroup(t *testing.T) {
	stop2509RunStopWhileShellRunning(t, true)
}

func TestShellSandbox2509_StopWhileShellRunningKeepsOutputAndEndsGroup(t *testing.T) {
	stop2509RunStopWhileShellRunning(t, false)
}

// --- Stop while only the output is awaited (shell ended, kernel-proved; Wait-returns-nil trap) ---

func TestShellGodMode2509_StopWhileAwaitingOutputEndsGroupAndIsError(t *testing.T) {
	stop2509RunStopWhileAwaitingOutput(t, true, 0)
}

func TestShellSandbox2509_StopWhileAwaitingOutputEndsGroupAndIsError(t *testing.T) {
	stop2509RunStopWhileAwaitingOutput(t, false, 0)
}

// --- Stop while awaiting output with shell's own exit code 7 ---

func TestShellGodMode2509_StopWhileAwaitingOutputExit7DoesNotHideStop(t *testing.T) {
	stop2509RunStopWhileAwaitingOutput(t, true, 7)
}

func TestShellSandbox2509_StopWhileAwaitingOutputExit7DoesNotHideStop(t *testing.T) {
	stop2509RunStopWhileAwaitingOutput(t, false, 7)
}

// --- Time limit while the shell is still running (both modes) ---

func TestShellGodMode2509_TimeoutWhileShellRunningKeepsOutputAndEndsGroup(t *testing.T) {
	stop2509RunTimeoutWhileShellRunning(t, true)
}

func TestShellSandbox2509_TimeoutWhileShellRunningKeepsOutputAndEndsGroup(t *testing.T) {
	stop2509RunTimeoutWhileShellRunning(t, false)
}

// --- Time limit while only the output is awaited (shell ended, kernel-proved; Wait-returns-nil trap) ---

func TestShellGodMode2509_TimeoutWhileAwaitingOutputEndsGroupAndReportsTimedOut(t *testing.T) {
	stop2509RunTimeoutWhileAwaitingOutput(t, true, 0)
}

func TestShellSandbox2509_TimeoutWhileAwaitingOutputEndsGroupAndReportsTimedOut(t *testing.T) {
	stop2509RunTimeoutWhileAwaitingOutput(t, false, 0)
}

// --- Time limit while awaiting output with shell's own exit code 7 ---

func TestShellGodMode2509_TimeoutWhileAwaitingOutputExit7ReportsTimedOut(t *testing.T) {
	stop2509RunTimeoutWhileAwaitingOutput(t, true, 7)
}

func TestShellSandbox2509_TimeoutWhileAwaitingOutputExit7ReportsTimedOut(t *testing.T) {
	stop2509RunTimeoutWhileAwaitingOutput(t, false, 7)
}

// --- Exact one-line cut-off notice after normal end (exit 0 and exit 7, both modes) ---

func TestShellGodMode2509_NormalExitCutOffOutputExactNotice_Exit0(t *testing.T) {
	stop2509RunNormalExitCutOffExactNotice(t, true, 0)
}

func TestShellGodMode2509_NormalExitCutOffOutputExactNotice_Exit7(t *testing.T) {
	stop2509RunNormalExitCutOffExactNotice(t, true, 7)
}

func TestShellSandbox2509_NormalExitCutOffOutputExactNotice_Exit0(t *testing.T) {
	stop2509RunNormalExitCutOffExactNotice(t, false, 0)
}

func TestShellSandbox2509_NormalExitCutOffOutputExactNotice_Exit7(t *testing.T) {
	stop2509RunNormalExitCutOffExactNotice(t, false, 7)
}

// --- Cut-off notice absent when output ends by itself (both modes) ---

func TestShellGodMode2509_OutputEndsByItselfNoCutOffNotice(t *testing.T) {
	stop2509RunOutputEndsByItselfNoNotice(t, true)
}

func TestShellSandbox2509_OutputEndsByItselfNoCutOffNotice(t *testing.T) {
	stop2509RunOutputEndsByItselfNoNotice(t, false)
}

// --- Command that ended completely before the cancel stays a success (both modes) ---

func TestShellGodMode2509_CommandEndedCompletelyBeforeCancelStaysSuccess(t *testing.T) {
	stop2509RunEndedCompletelyBeforeCancel(t, true)
}

func TestShellSandbox2509_CommandEndedCompletelyBeforeCancelStaysSuccess(t *testing.T) {
	stop2509RunEndedCompletelyBeforeCancel(t, false)
}
