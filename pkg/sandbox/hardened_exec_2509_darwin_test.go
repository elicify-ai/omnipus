// #2509 part A, SPEC-3: cmd.Cancel ended the shell but could not end everything.
//
// macOS only: there a signal to a process group whose only member has already
// exited and is not yet collected fails with EPERM. The test puts such a member
// into the command's group itself, so no special rights are needed. Linux
// answers that signal with success, so the case cannot be produced this way.

package sandbox

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sandbox2509AddUnendableMember puts a program that has exited, and that only
// this test collects, into the process group pgid.
func sandbox2509AddUnendableMember(t *testing.T, pgid int) {
	t.Helper()
	member := exec.Command("true")
	member.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: pgid}
	out, err := member.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, member.Start())
	t.Cleanup(func() {
		if waitErr := member.Wait(); waitErr != nil {
			t.Logf("cleanup: wait for the group member: %v", waitErr)
		}
	})
	_, err = io.Copy(io.Discard, out)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		stat, psErr := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(member.Process.Pid)).Output()
		return psErr == nil && strings.HasPrefix(strings.TrimSpace(string(stat)), "Z")
	}, 30*time.Second, 20*time.Millisecond, "SETUP: the group member did not exit")
}

// sandbox2509StartHalfEndable starts a command whose cmd.Cancel will end the
// shell and still report an error. cancelled is closed when cmd.Cancel has
// returned; cancelErr is safe to read from then on.
func sandbox2509StartHalfEndable(t *testing.T, ctx context.Context) (cmd *exec.Cmd, cancelled <-chan struct{}, cancelErr *error) {
	t.Helper()
	cmd, dir := sandbox2509StartArmed(t, ctx, sandbox2509ReadyScript)
	sandbox2509WaitReady(t, dir)
	sandbox2509AddUnendableMember(t, cmd.Process.Pid)

	returned := make(chan struct{})
	cancelErr = new(error)
	var first sync.Once
	cancelGroup := cmd.Cancel // the armed one; this only reads its answer
	cmd.Cancel = func() error {
		err := cancelGroup()
		first.Do(func() {
			*cancelErr = err
			close(returned)
		})
		return err
	}
	return cmd, returned, cancelErr
}

func sandbox2509RequireOtherCancelError(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err, "SETUP: cmd.Cancel must fail for the member it cannot end")
	require.False(t, errors.Is(err, os.ErrProcessDone), "SETUP: want another error than ErrProcessDone, got %v", err)
}

func TestSandbox2509_CancelErrorAfterShellEndedStillStopped(t *testing.T) {
	ctx := sandbox2509NewContext()
	cmd, cancelled, cancelErr := sandbox2509StartHalfEndable(t, ctx)

	ctx.end(context.Canceled)
	waitErr := cmd.Wait()
	<-cancelled
	sandbox2509RequireOtherCancelError(t, *cancelErr)
	sandbox2509RequireExitCode(t, waitErr, 7) // SETUP: the stop signal ended the shell

	waited := make(chan error, 1)
	waited <- waitErr
	stopped, got := stopCommand(cmd, waited)

	assert.True(t, stopped, "the stop ended the shell, although not everything could be ended")
	assert.Equal(t, waitErr, got)
}

// sandbox2509LookAfterCancel delays WaitForCommand's watcher until cmd.Cancel
// has returned and the result of Wait has been passed on.
type sandbox2509LookAfterCancel struct {
	sandbox2509LateLook
	cancelled <-chan struct{}
}

func (c sandbox2509LookAfterCancel) Done() <-chan struct{} {
	select {
	case <-c.cancelled:
	case <-time.After(30 * time.Second):
		c.t.Error("SETUP: cmd.Cancel did not return")
	}
	return c.sandbox2509LateLook.Done()
}

func TestSandbox2509_WaitForCommandCancelErrorIsStopOrTimeLimit(t *testing.T) {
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
			for round := range 3 {
				ctx := sandbox2509NewContext()
				cmd, cancelled, cancelErr := sandbox2509StartHalfEndable(t, ctx)
				ctx.end(tc.ctxErr)

				end := WaitForCommand(sandbox2509LookAfterCancel{
					sandbox2509LateLook: sandbox2509LateLook{Context: ctx, t: t, shellPID: cmd.Process.Pid},
					cancelled:           cancelled,
				}, cmd)

				sandbox2509RequireOtherCancelError(t, *cancelErr)
				require.Equal(t, tc.want, end, "round %d", round)
			}
		})
	}
}
