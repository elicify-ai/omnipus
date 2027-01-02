// How a foreground command ends (#2509): the one mechanism that both shell
// modes share. Normal mode reaches it through Run (runOnCurrentThread), God
// Mode through pkg/tools/shell.go::runUnconstrained.

package sandbox

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"time"
)

// waitDelay bounds how long cmd.Wait waits for output once the command itself
// has ended or its context is done, whichever comes first. Without it, a
// program that the command started and that holds the output open would keep
// Wait blocked for as long as it lives. It is longer than the grace between
// SIGTERM and SIGKILL (cancelGraceDuration), so a stop normally ends the
// output well before this limit does.
const waitDelay = 5 * time.Second

// endedByItselfGrace is how long a stop that found nothing left to end waits
// for cmd.Wait before it concludes that a program it cannot reach still holds
// the output. A command that had really ended needs only the moment in which
// Wait collects its result.
const endedByItselfGrace = 500 * time.Millisecond

// endedByStop remembers each command whose cmd.Cancel found something to end,
// also when it could not end all of it.
// os/exec watches the context too and can call cmd.Cancel first, so that the
// result of cmd.Wait is there before WaitForCommand has seen the stop. Asking
// cmd.Cancel again would tell, but it would signal a group that may be gone if
// nobody had called it yet; looking here never sends a signal. WaitForCommand
// removes its entry again. The key is the process, not the command: the spawn
// guard (wu19) allows a command to be passed only to code it can check.
var endedByStop sync.Map // *os.Process -> struct{}

func wasEndedByStop(cmd *exec.Cmd) bool {
	_, ended := endedByStop.Load(cmd.Process)
	return ended
}

// PrepareCommandForTermination arms cmd so that WaitForCommand can end all of
// it: the shell AND the programs it started. Call it as the last step before
// the start, after Stdout, Stderr and the program variables are set. cmd must
// come from exec.CommandContext.
//
//   - Unix: the child becomes the leader of its own process group. An existing
//     SysProcAttr is kept, and the later God Mode floor steps
//     (ApplyChildKernelPolicy, StartLockedWithPolicy) keep the group.
//   - cmd.Cancel ends that group, and does so at most once, however many
//     callers ask, and endedByStop remembers it unless nothing was left to end.
//     Windows has no process groups in os/exec: there it ends only the shell.
//   - cmd.WaitDelay bounds the wait for output.
//   - Stdout and Stderr remember whether that limit cut them off. They must
//     not be one shared writer: each gets its own wrapper.
//
// Accepted limits (#2509): a program that leaves the process group (setsid),
// and on Windows any started program, is not ended. The run itself still
// returns, at the latest after waitDelay.
func PrepareCommandForTermination(cmd *exec.Cmd) {
	setChildProcessGroup(cmd)
	installProcessGroupCancel(cmd)
	end := cmd.Cancel
	cmd.Cancel = sync.OnceValue(func() error {
		err := end()
		if !errors.Is(err, os.ErrProcessDone) {
			endedByStop.Store(cmd.Process, struct{}{})
		}
		return err
	})
	cmd.WaitDelay = waitDelay
	if cmd.Stdout != nil {
		cmd.Stdout = &capturedOutput{Writer: cmd.Stdout}
	}
	if cmd.Stderr != nil {
		cmd.Stderr = &capturedOutput{Writer: cmd.Stderr}
	}
}

// CommandEnd is how a command waited for with WaitForCommand ended.
type CommandEnd struct {
	// ExitCode is the command's own exit code. It is -1 when a signal ended
	// the command, and always -1 after a stop or the time limit.
	ExitCode int
	// TimedOut is true when the context's deadline ended the run.
	TimedOut bool
	// OutputCutOff is true when the command ended by itself while a program it
	// started still held the output open, and waitDelay ended the capture. That
	// program is not stopped, but it may end at its next write, because nobody
	// reads its output any more.
	OutputCutOff bool
	// Err is set when the command ended by itself but its result or its output
	// could not be collected. ExitCode is then -1.
	Err error
}

// WaitForCommand waits for a started command that was armed with
// PrepareCommandForTermination. ctx is the context cmd was created with.
//
// os/exec stops watching the context as soon as the shell itself has ended,
// even while it still waits for the output of a program the shell started. So
// this function watches the context too, until cmd.Wait has returned. When the
// context ends first, the whole group is ended and the run counts as stopped,
// whatever cmd.Wait reports: ending the group also closes the output, so Wait
// can come back without an error or with the shell's own exit code.
//
// No signal is sent after it has returned.
func WaitForCommand(ctx context.Context, cmd *exec.Cmd) CommandEnd {
	defer endedByStop.Delete(cmd.Process)
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()

	var stopped bool
	var waitErr error
	select {
	case waitErr = <-waited:
		stopped = ctx.Err() != nil && wasEndedByStop(cmd)
	case <-ctx.Done():
		stopped, waitErr = stopCommand(cmd, waited)
	}
	if stopped {
		return CommandEnd{ExitCode: -1, TimedOut: errors.Is(ctx.Err(), context.DeadlineExceeded)}
	}

	end := CommandEnd{OutputCutOff: outputCutOff(cmd.Stdout) || outputCutOff(cmd.Stderr)}
	var exitErr *exec.ExitError
	switch {
	case waitErr == nil, errors.Is(waitErr, exec.ErrWaitDelay):
		// ErrWaitDelay: the shell ended with 0, only the output was cut off.
	case errors.As(waitErr, &exitErr):
		end.ExitCode = exitErr.ExitCode()
	default:
		end.ExitCode, end.Err = -1, waitErr
	}
	return end
}

// stopCommand ends cmd and waits for cmd.Wait, whose result arrives on waited.
// stopped is false when the command had already ended by itself with nothing
// left to wait for; the stop then came too late and changes nothing. A result
// that is already there is no proof of that: os/exec may have ended cmd.
func stopCommand(cmd *exec.Cmd, waited <-chan error) (stopped bool, waitErr error) {
	select {
	case waitErr = <-waited:
		return wasEndedByStop(cmd), waitErr
	default:
	}

	stopErr := cmd.Cancel()
	if errors.Is(stopErr, os.ErrProcessDone) {
		// Nothing left to signal: either all of it has ended, or a program we
		// cannot reach still holds the output (see the accepted limits).
		select {
		case waitErr = <-waited:
			return false, waitErr
		case <-time.After(endedByItselfGrace):
		}
	} else if stopErr != nil {
		slog.Warn("sandbox: could not end every program of a stopped command", "error", stopErr)
	}
	return true, <-waited
}

// capturedOutput passes a command's output on to the capture writer and
// remembers whether os/exec closed the pipe before the output had ended.
type capturedOutput struct {
	io.Writer
	cutOff bool
}

// ReadFrom is what os/exec's copy goroutine calls. The read fails with
// os.ErrClosed only when os/exec closes the pipe after WaitDelay. cmd.Wait
// returns after the copy goroutines, so cutOff is safe to read from then on.
func (c *capturedOutput) ReadFrom(r io.Reader) (int64, error) {
	n, err := io.Copy(c.Writer, r)
	c.cutOff = errors.Is(err, os.ErrClosed)
	return n, err
}

func outputCutOff(w io.Writer) bool {
	c, ok := w.(*capturedOutput)
	return ok && c.cutOff
}
