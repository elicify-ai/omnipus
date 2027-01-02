//go:build !windows

// Process-group cancellation for hardened_exec foreground children (Unix).
//
// THREAT / BUG (HIGH): exec.CommandContext's default cmd.Cancel only signals
// the DIRECT child PID (Process.Kill = SIGKILL to that one pid). The
// hardened-exec foreground path runs commands like `sh -c 'cmd1 && sleep N'`,
// where sh forks a grandchild (sleep) that INHERITS sh's stdout/stderr pipe
// fds. applyPlatformHardening sets Setpgid=true, so sh is a process-group
// leader and the grandchild joins that group — but nothing ever signaled the
// GROUP. On timeout the default cancel killed sh, yet the sleep grandchild
// kept the write end of the stdout pipe open. Because cmd.WaitDelay was unset
// (0), os/exec read the pipe until EOF, which never came until sleep exited on
// its own — so the command outlived its deadline by the full grandchild
// duration (reproduced: ~30s overrun on a 2s timeout). That is a time-limit
// bypass / resource-exhaustion vector on the production-default Linux path.
//
// FIX: override cmd.Cancel to signal the whole process GROUP (negative pid),
// SIGTERM-then-SIGKILL with a short grace so well-behaved children flush and
// exit cleanly while stragglers are force-killed. cmd.WaitDelay (set by
// PrepareCommandForTermination, cross-platform) is the backstop that stops a
// stuck pipe from ever blocking Wait() indefinitely even if a process escapes
// its group (e.g. a child that called setsid()).

package sandbox

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// cancelGraceDuration is how long the process group is given to react to
// SIGTERM before the group is force-killed with SIGKILL. Short, because this
// only fires on timeout/cancellation — the child has already overrun and we
// want Wait() to return promptly. Bounded well under the caller's WaitDelay
// (5s) so the group is killed before the pipe-drain backstop trips.
const cancelGraceDuration = 1 * time.Second

// groupGonePollInterval is how often the grace period checks whether the
// group has already ended.
const groupGonePollInterval = 20 * time.Millisecond

// setChildProcessGroup puts the child in its own process group (Setpgid):
// the child becomes a group leader with pgid == pid, so
// installProcessGroupCancel can signal everything the command started with
// one negative-pid kill. The hardened foreground path already sets this via
// applyPlatformHardening (the re-assert here is the same value); the God Mode
// path (pkg/tools/shell.go::runUnconstrained) has no hardening of its own,
// so this is where its process group is created (#2509).
func setChildProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// installProcessGroupCancel sets cmd.Cancel so that a stop or the wall-clock
// timeout ends the child's entire process GROUP, not just the direct child
// PID. The child must be started as a group leader (Setpgid). The cmd.Process
// handle is read inside the closure, which only runs after Start, so capturing
// cmd is safe.
//
// It also works when the direct child has already ended and only programs it
// started are left: a group keeps its number while any member lives. Once the
// group is gone the number can be given to another program, so the closure
// stops signaling as soon as it sees that.
//
// Returns os.ErrProcessDone when nothing was left to end, which os/exec does
// not treat as a cancellation error, and an error when SIGKILL was refused.
func installProcessGroupCancel(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		pid := cmd.Process.Pid
		if pid <= 0 {
			return nil
		}
		// SIGTERM the whole group first (negative pid == process group).
		// Setpgid made the child its own group leader with pgid == pid.
		err := syscall.Kill(-pid, syscall.SIGTERM)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		var whenGone error
		if err != nil {
			// Nobody in the group got the signal. macOS answers so (EPERM) when
			// only ended programs are left that nobody has collected yet. If the
			// group then goes away, it was not this stop that ended it.
			whenGone = os.ErrProcessDone
			// Fall back to signaling just the direct child. A failure here is
			// not the end: the SIGKILL step below follows in any case.
			if childErr := cmd.Process.Signal(syscall.SIGTERM); childErr != nil {
				slog.Debug("sandbox: could not signal a stopped command", "group_error", err, "child_error", childErr)
			}
		}

		// Grace window: let the group flush and exit on SIGTERM. Members that
		// are still there afterwards are force-killed, so that a program which
		// ignores SIGTERM cannot survive the stop.
		for deadline := time.Now().Add(cancelGraceDuration); time.Now().Before(deadline); {
			if errors.Is(syscall.Kill(-pid, 0), syscall.ESRCH) {
				return whenGone
			}
			time.Sleep(groupGonePollInterval)
		}
		err = syscall.Kill(-pid, syscall.SIGKILL)
		if err == nil {
			return nil
		}
		if errors.Is(err, syscall.ESRCH) {
			return whenGone
		}
		// Last resort: kill the direct child via the safe OS handle. The rest of
		// the group may still run, so the refusal is reported in any case. killErr
		// is not wrapped: os.ErrProcessDone would read as "nothing left to end".
		if killErr := cmd.Process.Kill(); killErr != nil {
			slog.Debug("sandbox: could not kill the direct child of a stopped command", "error", killErr)
		}
		return fmt.Errorf("kill process group %d: %w", pid, err)
	}
}
