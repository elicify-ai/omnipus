//go:build !windows

// #2509 part A round 2 (SPEC-2) — direct sandbox.Run (normal mode) tests for
// post-shell-exit Stop/timeout, the Wait-returns-nil trap, own exit code 7,
// sandbox.Result.OutputCutOff (true and false cases), and preservation cases.
//
// Build tag !windows: these tests use POSIX sh, process groups, SIGKILL and
// signal-0 liveness checks through syscall.Kill — Unix-only.

package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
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
	sandbox2509ChildLifetimeSeconds = 25
	sandbox2509WithinSecondsBound   = 15 * time.Second
	sandbox2509AfterShellEndBound   = 4 * time.Second
	// sandbox2509TimeLimitReturnBound: the call with that time limit returns before the
	// 5 s wait limit of a shell that ended at once could have ended it.
	sandbox2509TimeLimitReturnBound   = 4700 * time.Millisecond
	sandbox2509TimeoutDuringWaitSecs  = 3
	sandbox2509ShellExitSetupBound    = 2500 * time.Millisecond
	sandbox2509ResultGuard            = 60 * time.Second
	sandbox2509PIDFile                = "child.pid"
	sandbox2509ShellPIDFile           = "shell.pid"
	sandbox2509OutputCutOffNoticeText = "A program started by this command is still running. Its output is no longer captured, and it may stop when it next writes. Use run_in_background=true for servers."
)

type sandbox2509RunOutcome struct {
	res Result
	err error
}

func sandbox2509HoldWithOutputCommand() string {
	return fmt.Sprintf(
		"sleep %d & echo $! > %s.tmp && mv %s.tmp %s; echo started; echo $$ > %s.tmp && mv %s.tmp %s; wait",
		sandbox2509ChildLifetimeSeconds,
		sandbox2509PIDFile, sandbox2509PIDFile, sandbox2509PIDFile,
		sandbox2509ShellPIDFile, sandbox2509ShellPIDFile, sandbox2509ShellPIDFile,
	)
}

func sandbox2509AwaitingOutputCommand(exitCode int) string {
	cmd := fmt.Sprintf(
		"sleep %d & echo $! > %s.tmp && mv %s.tmp %s; echo started; echo $$ > %s.tmp && mv %s.tmp %s",
		sandbox2509ChildLifetimeSeconds,
		sandbox2509PIDFile, sandbox2509PIDFile, sandbox2509PIDFile,
		sandbox2509ShellPIDFile, sandbox2509ShellPIDFile, sandbox2509ShellPIDFile,
	)
	if exitCode != 0 {
		cmd += fmt.Sprintf("; exit %d", exitCode)
	}
	return cmd
}

func sandbox2509Launch(ctx context.Context, workspace, command string, timeoutSecs int32) <-chan sandbox2509RunOutcome {
	done := make(chan sandbox2509RunOutcome, 1)
	go func() {
		res, err := Run(ctx, []string{"sh", "-c", command}, nil, Limits{
			WorkspaceDir:   workspace,
			TimeoutSeconds: timeoutSecs,
		})
		done <- sandbox2509RunOutcome{res: res, err: err}
	}()
	return done
}

func sandbox2509Await(t *testing.T, done <-chan sandbox2509RunOutcome, since time.Time, label string) (Result, time.Duration) {
	t.Helper()
	select {
	case out := <-done:
		require.NoError(t, out.err, "%s: sandbox.Run returned error", label)
		return out.res, time.Since(since)
	case <-time.After(sandbox2509ResultGuard):
		t.Fatalf("%s: sandbox.Run did not return within %v", label, sandbox2509ResultGuard)
		return Result{}, 0
	}
}

func sandbox2509WaitPIDFile(t *testing.T, path string) int {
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
			t.Fatalf("SETUP: PID file %s not written within 30s (last err: %v)", path, lastErr)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func sandbox2509CleanupPID(t *testing.T, pid int) {
	t.Helper()
	t.Cleanup(func() {
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
			t.Logf("cleanup: kill(%d, SIGKILL) failed: %v", pid, err)
		}
	})
}

func sandbox2509ProcessAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func sandbox2509RequireGone(t *testing.T, pid int, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		if !sandbox2509ProcessAlive(pid) {
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("started program (pid %d) is still alive %v after Run returned; want it gone", pid, within)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// sandbox2509RequireShellExited proves directly from the OS kernel (no sleep
// guessing) that shellPID has ended and been reaped by cmd.Wait.
func sandbox2509RequireShellExited(t *testing.T, shellPID int, within time.Duration) {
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

func sandbox2509RequireNotDone(t *testing.T, done <-chan sandbox2509RunOutcome, label string) {
	t.Helper()
	select {
	case out := <-done:
		t.Fatalf("SETUP: %s returned before cancel/timeout while child still holds output (err=%v exitCode=%d timedOut=%v outputCutOff=%v stdout=%q)",
			label, out.err, out.res.ExitCode, out.res.TimedOut, out.res.OutputCutOff, string(out.res.Stdout))
	default:
	}
}

// sandbox2509CleanupPIDFile ends the started program when the test is over, also
// when the test failed before it had read the PID file.
func sandbox2509CleanupPIDFile(t *testing.T, path string) {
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

func sandbox2509RunStopWhileShellRunning(t *testing.T) {
	t.Helper()
	workspace := t.TempDir()
	sandbox2509CleanupPIDFile(t, filepath.Join(workspace, sandbox2509PIDFile))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := sandbox2509Launch(ctx, workspace, sandbox2509HoldWithOutputCommand(), 0)
	childPID := sandbox2509WaitPIDFile(t, filepath.Join(workspace, sandbox2509PIDFile))
	sandbox2509CleanupPID(t, childPID)
	shellPID := sandbox2509WaitPIDFile(t, filepath.Join(workspace, sandbox2509ShellPIDFile))

	require.True(t, sandbox2509ProcessAlive(shellPID), "SETUP: shell (pid %d) must still be alive before Stop", shellPID)
	require.True(t, sandbox2509ProcessAlive(childPID), "SETUP: child (pid %d) must still be alive before Stop", childPID)
	sandbox2509RequireNotDone(t, done, "Stop while shell running")

	cancel()
	stoppedAt := time.Now()
	res, elapsed := sandbox2509Await(t, done, stoppedAt, "Stop while shell running")

	assert.Less(t, elapsed, sandbox2509AfterShellEndBound,
		"Stop while shell running took %v; want < %v", elapsed, sandbox2509AfterShellEndBound)
	sandbox2509RequireGone(t, childPID, 10*time.Second)
	assert.NotEqual(t, 0, res.ExitCode, "Stop while shell running must not report exit code 0, stdout=%q", string(res.Stdout))
	assert.False(t, res.TimedOut, "Stop while shell running must not report TimedOut")
	assert.False(t, res.OutputCutOff, "Stop while shell running must not set OutputCutOff")
	assert.Contains(t, string(res.Stdout), "started", "Stop while shell running must keep stdout captured so far")
}

func sandbox2509RunStopWhileAwaitingOutput(t *testing.T, shellExitCode int) {
	t.Helper()
	workspace := t.TempDir()
	sandbox2509CleanupPIDFile(t, filepath.Join(workspace, sandbox2509PIDFile))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := sandbox2509Launch(ctx, workspace, sandbox2509AwaitingOutputCommand(shellExitCode), 0)
	childPID := sandbox2509WaitPIDFile(t, filepath.Join(workspace, sandbox2509PIDFile))
	sandbox2509CleanupPID(t, childPID)
	shellPID := sandbox2509WaitPIDFile(t, filepath.Join(workspace, sandbox2509ShellPIDFile))

	sandbox2509RequireShellExited(t, shellPID, 30*time.Second)
	require.True(t, sandbox2509ProcessAlive(childPID),
		"SETUP: child (pid %d) must still be alive after shell (pid %d) ended", childPID, shellPID)
	sandbox2509RequireNotDone(t, done, fmt.Sprintf("Stop while awaiting output (exit %d)", shellExitCode))

	cancel()
	stoppedAt := time.Now()
	label := fmt.Sprintf("Stop while awaiting output (shell exit %d)", shellExitCode)
	res, elapsed := sandbox2509Await(t, done, stoppedAt, label)

	assert.Less(t, elapsed, sandbox2509AfterShellEndBound,
		"%s returned after %v; want well before the 5 s wait limit (< %v)", label, elapsed, sandbox2509AfterShellEndBound)
	sandbox2509RequireGone(t, childPID, 10*time.Second)
	assert.NotEqual(t, 0, res.ExitCode, "%s must not report exit code 0 (nil-Wait trap), stdout=%q", label, string(res.Stdout))
	if shellExitCode != 0 {
		assert.NotEqual(t, shellExitCode, res.ExitCode,
			"%s: the shell's own exit code %d must not hide the Stop", label, shellExitCode)
	}
	assert.False(t, res.TimedOut, "%s must not report TimedOut", label)
	assert.False(t, res.OutputCutOff, "%s must not set OutputCutOff after Stop", label)
	assert.Contains(t, string(res.Stdout), "started", "%s must keep stdout captured so far", label)
}

func sandbox2509RunTimeoutWhileShellRunning(t *testing.T) {
	t.Helper()
	workspace := t.TempDir()
	sandbox2509CleanupPIDFile(t, filepath.Join(workspace, sandbox2509PIDFile))

	startedAt := time.Now()
	done := sandbox2509Launch(context.Background(), workspace, sandbox2509HoldWithOutputCommand(), sandbox2509TimeoutDuringWaitSecs)
	childPID := sandbox2509WaitPIDFile(t, filepath.Join(workspace, sandbox2509PIDFile))
	sandbox2509CleanupPID(t, childPID)
	shellPID := sandbox2509WaitPIDFile(t, filepath.Join(workspace, sandbox2509ShellPIDFile))

	require.True(t, sandbox2509ProcessAlive(shellPID), "SETUP: shell (pid %d) must still be alive before timeout", shellPID)
	require.True(t, sandbox2509ProcessAlive(childPID), "SETUP: child (pid %d) must still be alive before timeout", childPID)
	sandbox2509RequireNotDone(t, done, "timeout while shell running")

	res, elapsed := sandbox2509Await(t, done, startedAt, "timeout while shell running")

	assert.Less(t, elapsed, sandbox2509WithinSecondsBound,
		"timeout=%ds while shell running returned after %v; want long before the started program ends", sandbox2509TimeoutDuringWaitSecs, elapsed)
	sandbox2509RequireGone(t, childPID, 10*time.Second)
	assert.True(t, res.TimedOut, "timeout while shell running must report TimedOut")
	assert.NotEqual(t, 0, res.ExitCode, "timeout while shell running must not report exit code 0")
	assert.False(t, res.OutputCutOff, "timeout while shell running must not set OutputCutOff")
	assert.Contains(t, string(res.Stdout), "started", "timeout while shell running must keep stdout captured so far")
}

func sandbox2509RunTimeoutWhileAwaitingOutput(t *testing.T, shellExitCode int) {
	t.Helper()
	workspace := t.TempDir()
	sandbox2509CleanupPIDFile(t, filepath.Join(workspace, sandbox2509PIDFile))

	startedAt := time.Now()
	done := sandbox2509Launch(context.Background(), workspace, sandbox2509AwaitingOutputCommand(shellExitCode), sandbox2509TimeoutDuringWaitSecs)
	childPID := sandbox2509WaitPIDFile(t, filepath.Join(workspace, sandbox2509PIDFile))
	sandbox2509CleanupPID(t, childPID)
	shellPID := sandbox2509WaitPIDFile(t, filepath.Join(workspace, sandbox2509ShellPIDFile))

	sandbox2509RequireShellExited(t, shellPID, 30*time.Second)
	setupElapsed := time.Since(startedAt)
	require.Less(t, setupElapsed, sandbox2509ShellExitSetupBound,
		"SETUP: shell must exit well before the %ds timeout so timeout lands while awaiting output (took %v)",
		sandbox2509TimeoutDuringWaitSecs, setupElapsed)
	require.True(t, sandbox2509ProcessAlive(childPID),
		"SETUP: child (pid %d) must still be alive when awaiting output", childPID)
	sandbox2509RequireNotDone(t, done, fmt.Sprintf("timeout while awaiting output (exit %d)", shellExitCode))

	label := fmt.Sprintf("timeout while awaiting output (shell exit %d)", shellExitCode)
	res, elapsed := sandbox2509Await(t, done, startedAt, label)

	assert.Less(t, elapsed, sandbox2509TimeLimitReturnBound,
		"%s returned after %v; want soon after the %ds timeout and before the 5 s wait limit (< %v)",
		label, elapsed, sandbox2509TimeoutDuringWaitSecs, sandbox2509TimeLimitReturnBound)
	sandbox2509RequireGone(t, childPID, 10*time.Second)
	assert.True(t, res.TimedOut, "%s must report TimedOut (nil-Wait/exit-7 trap)", label)
	assert.NotEqual(t, 0, res.ExitCode, "%s must not report exit code 0", label)
	assert.False(t, res.OutputCutOff, "%s must not set OutputCutOff after timeout", label)
	assert.Contains(t, string(res.Stdout), "started", "%s must keep stdout captured so far", label)
}

func sandbox2509RunNormalExitCutOffOutput(t *testing.T, shellExitCode int) {
	t.Helper()
	workspace := t.TempDir()
	sandbox2509CleanupPIDFile(t, filepath.Join(workspace, sandbox2509PIDFile))

	startedAt := time.Now()
	done := sandbox2509Launch(context.Background(), workspace, sandbox2509AwaitingOutputCommand(shellExitCode), 0)
	childPID := sandbox2509WaitPIDFile(t, filepath.Join(workspace, sandbox2509PIDFile))
	sandbox2509CleanupPID(t, childPID)

	label := fmt.Sprintf("normal exit %d with cut-off output", shellExitCode)
	res, elapsed := sandbox2509Await(t, done, startedAt, label)

	assert.Less(t, elapsed, sandbox2509WithinSecondsBound, "%s returned after %v; want ~5 s (< %v)", label, elapsed, sandbox2509WithinSecondsBound)
	assert.False(t, res.TimedOut, "%s must not report TimedOut", label)
	assert.Equal(t, shellExitCode, res.ExitCode, "%s must preserve shell exit code %d", label, shellExitCode)
	assert.True(t, res.OutputCutOff, "%s must set Result.OutputCutOff=true", label)
	assert.Contains(t, string(res.Stdout), "started", "%s must keep stdout captured before cut-off", label)
	assert.True(t, sandbox2509ProcessAlive(childPID),
		"%s: started program (pid %d) must still be alive after normal exit", label, childPID)
}

// --- Stop while shell is still running ---

func TestSandbox2509_StopWhileShellRunningKeepsOutputAndEndsGroup(t *testing.T) {
	sandbox2509RunStopWhileShellRunning(t)
}

// --- Stop while awaiting output (Wait-returns-nil trap + exit 7) ---

func TestSandbox2509_StopWhileAwaitingOutputNilWaitTrapIsError(t *testing.T) {
	sandbox2509RunStopWhileAwaitingOutput(t, 0)
}

func TestSandbox2509_StopWhileAwaitingOutputExit7DoesNotHideStop(t *testing.T) {
	sandbox2509RunStopWhileAwaitingOutput(t, 7)
}

// --- Time limit while shell is still running ---

func TestSandbox2509_TimeoutWhileShellRunningKeepsOutputAndEndsGroup(t *testing.T) {
	sandbox2509RunTimeoutWhileShellRunning(t)
}

// --- Time limit while awaiting output (Wait-returns-nil trap + exit 7) ---

func TestSandbox2509_TimeoutWhileAwaitingOutputNilWaitTrapReportsTimedOut(t *testing.T) {
	sandbox2509RunTimeoutWhileAwaitingOutput(t, 0)
}

func TestSandbox2509_TimeoutWhileAwaitingOutputExit7ReportsTimedOut(t *testing.T) {
	sandbox2509RunTimeoutWhileAwaitingOutput(t, 7)
}

// --- Result.OutputCutOff true on normal exit with cut-off output (exit 0 and exit 7) ---

func TestSandbox2509_NormalExitCutOffOutputSetsOutputCutOff_Exit0(t *testing.T) {
	sandbox2509RunNormalExitCutOffOutput(t, 0)
}

func TestSandbox2509_NormalExitCutOffOutputSetsOutputCutOff_Exit7(t *testing.T) {
	sandbox2509RunNormalExitCutOffOutput(t, 7)
}

// --- Result.OutputCutOff false when output ends by itself ---

func TestSandbox2509_OutputEndsByItselfOutputCutOffFalse(t *testing.T) {
	t.Run("redirected_child_output_closes_itself", func(t *testing.T) {
		workspace := t.TempDir()
		sandbox2509CleanupPIDFile(t, filepath.Join(workspace, sandbox2509PIDFile))
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		cmd := fmt.Sprintf("sleep 10 >/dev/null 2>&1 & echo $! > %s.tmp && mv %s.tmp %s; echo started",
			sandbox2509PIDFile, sandbox2509PIDFile, sandbox2509PIDFile)
		startedAt := time.Now()
		done := sandbox2509Launch(ctx, workspace, cmd, 0)
		res, elapsed := sandbox2509Await(t, done, startedAt, "output ends by itself")

		childPID := sandbox2509WaitPIDFile(t, filepath.Join(workspace, sandbox2509PIDFile))
		sandbox2509CleanupPID(t, childPID)

		assert.Less(t, elapsed, 4500*time.Millisecond, "output ended by itself must not wait 5 s (got %v)", elapsed)
		assert.Equal(t, 0, res.ExitCode)
		assert.False(t, res.TimedOut)
		assert.False(t, res.OutputCutOff, "OutputCutOff must be false when output ended by itself")
		assert.Contains(t, string(res.Stdout), "started")
		require.True(t, sandbox2509ProcessAlive(childPID), "child (pid %d) must still be alive after Wait returned", childPID)

		// Canceling after Run returned must not fire a leaked watch against the
		// finished command's process group (SPEC-2 §1).
		cancel()
		time.Sleep(250 * time.Millisecond)
		assert.True(t, sandbox2509ProcessAlive(childPID),
			"child (pid %d) was killed by a late signal after Wait returned and ctx was canceled", childPID)
	})

	t.Run("nonzero_exit_without_cutoff_keeps_output_cutoff_false", func(t *testing.T) {
		res, err := Run(context.Background(), []string{"sh", "-c", "echo fail-normal; exit 7"}, nil, Limits{})
		require.NoError(t, err)
		assert.Equal(t, 7, res.ExitCode)
		assert.False(t, res.TimedOut)
		assert.False(t, res.OutputCutOff)
		assert.Contains(t, string(res.Stdout), "fail-normal")
	})
}

// --- Result.OutputCutOff travels as a struct field, never by searching text ---

func TestSandbox2509_OutputCutOffNotSetByTextSpoof(t *testing.T) {
	argv := []string{"sh", "-c", fmt.Sprintf("printf '%%s\\n' %q", sandbox2509OutputCutOffNoticeText)}
	res, err := Run(context.Background(), argv, nil, Limits{})
	require.NoError(t, err)
	assert.Equal(t, 0, res.ExitCode)
	assert.False(t, res.TimedOut)
	assert.False(t, res.OutputCutOff, "OutputCutOff must come from the wait limit, not by searching stdout text")
	assert.Contains(t, string(res.Stdout), sandbox2509OutputCutOffNoticeText)
}

// --- Command that ended completely before the cancel stays a success ---

func TestSandbox2509_CommandEndedCompletelyBeforeCancelStaysSuccess(t *testing.T) {
	workspace := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cmd := fmt.Sprintf("echo done-before-cancel; echo $$ > %s.tmp && mv %s.tmp %s; exit 0",
		sandbox2509ShellPIDFile, sandbox2509ShellPIDFile, sandbox2509ShellPIDFile)
	startedAt := time.Now()
	done := sandbox2509Launch(ctx, workspace, cmd, 0)
	res, elapsed := sandbox2509Await(t, done, startedAt, "command ended completely before cancel")

	// Cancel only after the command and its output have ended completely.
	cancel()

	assert.Less(t, elapsed, 4500*time.Millisecond, "ordinary command must return promptly (got %v)", elapsed)
	assert.Equal(t, 0, res.ExitCode, "command that ended completely before cancel must keep exit code 0")
	assert.False(t, res.TimedOut)
	assert.False(t, res.OutputCutOff)
	assert.Contains(t, string(res.Stdout), "done-before-cancel")
}

// --- SPEC-3: os/exec watches the same context and can be the first to stop ---
//
// These tests call WaitForCommand and stopCommand directly. The order "os/exec
// has ended the group and the result of Wait is already there" is forced by
// events, not left to the scheduler.

const (
	// sandbox2509Rounds repeats the WaitForCommand cases: both branches of its
	// select are ready then, and Go picks one of them at random.
	sandbox2509Rounds = 20
	// sandbox2509HandOver is the moment given to the goroutine that reaped the
	// shell to pass on the result of Wait. If it is ever too short, the round
	// takes the ordinary stop path; it cannot turn a right result into a failure.
	sandbox2509HandOver = 100 * time.Millisecond
	// sandbox2509ReadyScript says that it is ready, answers the polite stop
	// signal with its own exit code 7, and starts a program of its own.
	sandbox2509ReadyScript = "trap 'exit 7' TERM; sleep 25 & : > ready; wait"
)

// sandbox2509Context is a context the test ends itself, with the error it picks.
type sandbox2509Context struct {
	context.Context
	done chan struct{}
	err  error
}

func sandbox2509NewContext() *sandbox2509Context {
	return &sandbox2509Context{Context: context.Background(), done: make(chan struct{})}
}

func (c *sandbox2509Context) end(err error) {
	c.err = err
	close(c.done)
}

func (c *sandbox2509Context) Done() <-chan struct{} { return c.done }

func (c *sandbox2509Context) Err() error {
	select {
	case <-c.done:
		return c.err
	default:
		return nil
	}
}

// sandbox2509LateLook is the context handed to WaitForCommand: its watcher gets
// to look only after the shell has been reaped, as on a busy machine.
type sandbox2509LateLook struct {
	context.Context
	t        *testing.T
	shellPID int
	then     func()
}

func (c sandbox2509LateLook) Done() <-chan struct{} {
	sandbox2509RequireShellExited(c.t, c.shellPID, 30*time.Second)
	time.Sleep(sandbox2509HandOver)
	if c.then != nil {
		c.then()
	}
	return c.Context.Done()
}

// sandbox2509StartArmed starts script as both shell modes do and ends whatever
// is left of its process group when the test is over.
func sandbox2509StartArmed(t *testing.T, ctx context.Context, script string) (*exec.Cmd, string) {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.CommandContext(ctx, "sh", "-c", script)
	cmd.Dir = dir
	PrepareCommandForTermination(cmd)
	require.NoError(t, cmd.Start())
	pid := cmd.Process.Pid
	t.Cleanup(func() {
		if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) &&
			!errors.Is(err, syscall.EPERM) {
			t.Logf("cleanup: kill(-%d, SIGKILL) failed: %v", pid, err)
		}
	})
	return cmd, dir
}

func sandbox2509WaitReady(t *testing.T, dir string) {
	t.Helper()
	require.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(dir, "ready"))
		return err == nil
	}, 30*time.Second, 10*time.Millisecond, "SETUP: the shell did not get ready")
}

func sandbox2509RequireExitCode(t *testing.T, waitErr error, want int) {
	t.Helper()
	var exitErr *exec.ExitError
	require.ErrorAs(t, waitErr, &exitErr)
	require.Equal(t, want, exitErr.ExitCode())
}

func TestSandbox2509_ResultAlreadyThereAfterStopReachedGroupIsStopped(t *testing.T) {
	ctx := sandbox2509NewContext()
	cmd, dir := sandbox2509StartArmed(t, ctx, sandbox2509ReadyScript)
	sandbox2509WaitReady(t, dir)

	ctx.end(context.Canceled) // os/exec calls cmd.Cancel, which ends the group
	waitErr := cmd.Wait()
	sandbox2509RequireExitCode(t, waitErr, 7) // SETUP: the stop signal reached the shell

	waited := make(chan error, 1)
	waited <- waitErr
	stopped, got := stopCommand(cmd, waited)

	assert.True(t, stopped, "the stop reached the group, so the run is stopped although the result was already there")
	assert.Equal(t, waitErr, got, "the result of Wait is passed on")
}

func TestSandbox2509_WaitForCommandStopSeenFirstByOSExec(t *testing.T) {
	cases := []struct {
		name   string
		ctxErr error
		want   CommandEnd
	}{
		{name: "stop", ctxErr: context.Canceled, want: CommandEnd{ExitCode: -1}},
		{name: "time limit", ctxErr: context.DeadlineExceeded, want: CommandEnd{ExitCode: -1, TimedOut: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for round := range sandbox2509Rounds {
				ctx := sandbox2509NewContext()
				cmd, dir := sandbox2509StartArmed(t, ctx, sandbox2509ReadyScript)
				sandbox2509WaitReady(t, dir)
				ctx.end(tc.ctxErr)

				end := WaitForCommand(sandbox2509LateLook{Context: ctx, t: t, shellPID: cmd.Process.Pid}, cmd)

				require.Equal(t, tc.want, end, "round %d", round)
			}
		})
	}
}

func TestSandbox2509_FinishedByItselfThenStopKeepsItsExitCode(t *testing.T) {
	t.Run("result waiting in stopCommand", func(t *testing.T) {
		ctx := sandbox2509NewContext()
		cmd, _ := sandbox2509StartArmed(t, ctx, "exit 7")
		signals := 0
		cancelGroup := cmd.Cancel
		cmd.Cancel = func() error {
			signals++
			return cancelGroup()
		}
		waitErr := cmd.Wait()
		sandbox2509RequireExitCode(t, waitErr, 7)
		waited := make(chan error, 1)
		waited <- waitErr

		ctx.end(context.DeadlineExceeded)
		stopped, got := stopCommand(cmd, waited)

		assert.False(t, stopped, "the command finished by itself before the stop")
		assert.Equal(t, waitErr, got)
		assert.Zero(t, signals, "no signal may go to a group that may be gone")
	})

	t.Run("through WaitForCommand", func(t *testing.T) {
		for round := range sandbox2509Rounds {
			ctx := sandbox2509NewContext()
			cmd, _ := sandbox2509StartArmed(t, ctx, "exit 7")
			look := sandbox2509LateLook{
				Context: ctx, t: t, shellPID: cmd.Process.Pid,
				then: func() { ctx.end(context.DeadlineExceeded) },
			}

			end := WaitForCommand(look, cmd)

			require.Equal(t, CommandEnd{ExitCode: 7}, end, "round %d", round)
		}
	})
}
