//go:build windows

// Process-group cancellation for hardened_exec foreground children (Windows).
//
// Windows has no POSIX process-group signalling, and Go's os/exec on Windows
// does not expose Setpgid. The foreground child's lifecycle on Windows is
// governed by the Job Object installed in applyPostStartHardening (KILL_ON_
// JOB_CLOSE), and the cross-platform cmd.WaitDelay backstop set by
// PrepareCommandForTermination guarantees Wait() cannot block on a stuck pipe indefinitely.
//
// cmd.Cancel therefore ends only the child itself, like the os/exec default
// (Process.Kill -> TerminateProcess). There is no platform-correct group-kill
// to install here without a Job Object owned by the cancel path; the
// WaitDelay backstop is the cross-platform guarantee.

package sandbox

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// installProcessGroupCancel sets cmd.Cancel so that it ends the child (only
// the child, see file header) and, as on Unix, returns os.ErrProcessDone when
// the child had already ended. Process.Kill does not say so on Windows: it
// returns EINVAL once Wait has collected the child, and before that
// TerminateProcess refuses an ended process with ERROR_ACCESS_DENIED. The
// handle is the one the child was started with, so a living child does not
// refuse it.
func installProcessGroupCancel(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		err := cmd.Process.Kill()
		if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
			return os.ErrProcessDone
		}
		return err
	}
}

// setChildProcessGroup is a no-op on Windows: Go's os/exec on Windows does
// not expose Setpgid. Programs a command started can therefore live on after
// the run ends — the accepted limit named on PrepareCommandForTermination;
// the WaitDelay backstop it also sets is what guarantees the run itself
// ends.
func setChildProcessGroup(cmd *exec.Cmd) {
	_ = cmd
}
