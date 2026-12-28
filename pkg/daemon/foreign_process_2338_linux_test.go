//go:build linux

package daemon

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

const (
	foreign2338ChildEnv   = "DAEMON_FOREIGN_TEST_CHILD"
	foreign2338RestartEnv = "DAEMON_FOREIGN_TEST_RESTART"
	foreign2338ReexecEnv  = "DAEMON_FOREIGN_TEST_REEXEC"

	foreign2338ReadyTimeout = 5 * time.Second
	foreign2338ReadyPoll    = 10 * time.Millisecond
)

// Child entry point: the tests start this test binary under a chosen program
// name. With protection on, the executable link cannot be read and the short
// name is taken from the program path. Restart rows exec /proc/self/exe and
// re-apply protection after the exec.
func init() {
	if os.Getenv(foreign2338ChildEnv) != "1" {
		return
	}
	if err := sandbox.HardenGatewaySelf(); err != nil {
		fmt.Fprintf(os.Stderr, "child protection failed: %v\n", err)
		os.Exit(81)
	}
	if os.Getenv(foreign2338RestartEnv) == "1" && os.Getenv(foreign2338ReexecEnv) != "1" {
		env := append(os.Environ(), foreign2338ReexecEnv+"=1")
		if err := syscall.Exec("/proc/self/exe", os.Args, env); err != nil {
			fmt.Fprintf(os.Stderr, "child re-exec failed: %v\n", err)
			os.Exit(82)
		}
	}
	for {
		time.Sleep(time.Hour)
	}
}

type foreign2338Spec struct {
	name                string
	args                []string
	restart             bool
	wantComm            string
	wantCmdlineContains string
	wantCmdlineAbsent   string
}

type foreign2338Child struct {
	cmd    *exec.Cmd
	pid    int
	reaped bool
}

func foreign2338CopyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func foreign2338MaterializeExe(t *testing.T, exe, dest string) {
	t.Helper()
	if err := os.Link(exe, dest); err == nil {
		return
	}
	if err := foreign2338CopyFile(exe, dest); err != nil {
		t.Fatalf("materialize executable %q: %v", dest, err)
	}
}

func foreign2338Start(t *testing.T, spec foreign2338Spec) *foreign2338Child {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("resolve test binary: %v", err)
	}
	dir, err := os.MkdirTemp("", "daemon-name-")
	if err != nil {
		t.Fatalf("create child directory: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	startPath := filepath.Join(dir, spec.name)
	foreign2338MaterializeExe(t, exe, startPath)

	cmd := exec.Command(startPath, spec.args...)
	cmd.Env = append(os.Environ(), foreign2338ChildEnv+"=1")
	if spec.restart {
		cmd.Env = append(cmd.Env, foreign2338RestartEnv+"=1")
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start child %q: %v", startPath, err)
	}

	child := &foreign2338Child{cmd: cmd, pid: cmd.Process.Pid}
	t.Cleanup(func() { child.cleanup(t) })
	return child
}

func foreign2338WaitReady(t *testing.T, child *foreign2338Child, spec foreign2338Spec) {
	t.Helper()
	rootCase := os.Geteuid() == 0
	if rootCase {
		t.Logf("case root uid 0: /proc/%d/exe link read is not required to be permission denied", child.pid)
	} else {
		t.Logf("case non-root uid %d: /proc/%d/exe link must be permission denied", os.Geteuid(), child.pid)
	}
	deadline := time.Now().Add(foreign2338ReadyTimeout)
	for {
		if isZombie(child.pid) {
			t.Fatalf("child %d exited before reaching the expected state", child.pid)
		}
		commData, commErr := os.ReadFile(fmt.Sprintf("/proc/%d/comm", child.pid))
		_, linkErr := os.Readlink(fmt.Sprintf("/proc/%d/exe", child.pid))
		cmdline, cmdlineErr := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", child.pid))
		comm := strings.TrimSpace(string(commData))
		linkOK := rootCase || errors.Is(linkErr, os.ErrPermission)

		stateOK := commErr == nil && comm == spec.wantComm &&
			linkOK &&
			cmdlineErr == nil &&
			(spec.wantCmdlineContains == "" || bytes.Contains(cmdline, []byte(spec.wantCmdlineContains))) &&
			(spec.wantCmdlineAbsent == "" || !bytes.Contains(cmdline, []byte(spec.wantCmdlineAbsent)))
		if stateOK {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("child %d did not reach the expected state (root=%v): comm=%q (err=%v) exe link err=%v cmdline=%q",
				child.pid, rootCase, comm, commErr, linkErr, cmdline)
		}
		time.Sleep(foreign2338ReadyPoll)
	}
}

func (c *foreign2338Child) waitAfterStop(t *testing.T) {
	t.Helper()
	if !processGone(c.pid) {
		t.Fatalf("process %d is still running after Stop returned true", c.pid)
	}
	if err := c.cmd.Wait(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Errorf("wait for process %d: %v", c.pid, err)
		}
	}
	c.reaped = true
}

func (c *foreign2338Child) cleanup(t *testing.T) {
	if c.reaped {
		return
	}
	if err := syscall.Kill(c.pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		t.Errorf("cleanup: kill process %d: %v", c.pid, err)
	}
	if err := c.cmd.Wait(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Logf("cleanup: wait for process %d: %v", c.pid, err)
		}
	}
	c.reaped = true
}

func assertForeign2338StopRefused(t *testing.T, home string, child *foreign2338Child) {
	t.Helper()
	writePIDFile(t, home, child.pid)
	stopped, err := Stop(home)
	if err == nil {
		t.Fatalf("Stop error = nil for foreign process %d, want an error (stopped=%v)", child.pid, stopped)
	}
	if stopped {
		t.Errorf("Stop returned true for foreign process %d, want false", child.pid)
	}
	if processGone(child.pid) {
		t.Fatalf("foreign process %d did not keep running after refused Stop", child.pid)
	}
}

func TestForeignProcess2338_StopRefusedAndKeepsRunning(t *testing.T) {
	t.Run("short name exe without cmdline match is refused", func(t *testing.T) {
		home := newHome(t)
		spec := foreign2338Spec{
			name:              "worker",
			restart:           true,
			wantComm:          "exe",
			wantCmdlineAbsent: "omnipus",
		}
		child := foreign2338Start(t, spec)
		foreign2338WaitReady(t, child, spec)
		assertForeign2338StopRefused(t, home, child)
	})

	t.Run("other short name with cmdline match is refused", func(t *testing.T) {
		home := newHome(t)
		spec := foreign2338Spec{
			name:                "worker",
			args:                []string{"omnipus"},
			wantComm:            "worker",
			wantCmdlineContains: "omnipus",
		}
		child := foreign2338Start(t, spec)
		foreign2338WaitReady(t, child, spec)
		assertForeign2338StopRefused(t, home, child)
	})
}

func TestProcessNoRestart2338_StatusRunningAndStopEndsProcess(t *testing.T) {
	home := newHome(t)
	spec := foreign2338Spec{
		name:                "omnipus",
		wantComm:            "omnipus",
		wantCmdlineContains: "omnipus",
	}
	child := foreign2338Start(t, spec)
	foreign2338WaitReady(t, child, spec)
	writePIDFile(t, home, child.pid)

	running, pid, err := Status(home)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !running || pid != child.pid {
		t.Fatalf("Status = (running=%v, pid=%d), want (true, %d)", running, pid, child.pid)
	}
	want := strconv.Itoa(child.pid)
	if got := readPIDFile(t, home); got != want {
		t.Fatalf("PID file after Status = %q, want %q", got, want)
	}

	stopped, err := Stop(home)
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if !stopped {
		t.Fatalf("Stop returned false, want true")
	}
	child.waitAfterStop(t)
}
