//go:build linux

package gateway

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/daemon"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

const (
	stopRestart2338ChildEnv    = "DAEMON_STOP_RESTART_CHILD"
	stopRestart2338ModeEnv     = "DAEMON_STOP_RESTART_MODE"
	stopRestart2338ReexecEnv   = "DAEMON_STOP_RESTART_REEXEC"
	stopRestart2338ReadyEnv    = "DAEMON_STOP_RESTART_READY_FILE"
	stopRestart2338HomeEnv     = "DAEMON_STOP_RESTART_HOME"
	stopRestart2338NameFailEnv = "DAEMON_STOP_RESTART_NAME_FAIL_CHILD"

	stopRestart2338StartTimeout = 30 * time.Second
	stopRestart2338ExitTimeout  = 5 * time.Second
	stopRestart2338Poll         = 10 * time.Millisecond
)

func stopRestart2338Comms(pid int) (string, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func stopRestart2338Dumpable() (int, error) {
	value, _, errno := unix.RawSyscall6(unix.SYS_PRCTL, unix.PR_GET_DUMPABLE, 0, 0, 0, 0, 0)
	if errno != 0 {
		return 0, errno
	}
	return int(value), nil
}

func stopRestart2338ProcessExited(pid int) bool {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "State:") {
			return strings.Contains(line, "Z")
		}
	}
	return false
}

func stopRestart2338WaitExit(pid int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if stopRestart2338ProcessExited(pid) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("process %d is still running after %s", pid, timeout)
		}
		time.Sleep(stopRestart2338Poll)
	}
}

type stopRestart2338Child struct {
	cmd       *exec.Cmd
	pid       int
	readyPath string
	logFile   *os.File
	logPath   string
	reaped    bool
}

func (c *stopRestart2338Child) logOutput() string {
	data, err := os.ReadFile(c.logPath)
	if err != nil {
		return fmt.Sprintf("<read child log: %v>", err)
	}
	return string(data)
}

func (c *stopRestart2338Child) reap(t *testing.T) {
	t.Helper()
	if c.reaped {
		return
	}
	if err := c.cmd.Wait(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Errorf("wait for child %d: %v", c.pid, err)
		}
	}
	c.reaped = true
}

func (c *stopRestart2338Child) cleanup(t *testing.T) {
	if !c.reaped {
		if err := syscall.Kill(c.pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			t.Errorf("cleanup: kill child %d: %v", c.pid, err)
		}
		if err := c.cmd.Wait(); err != nil {
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				t.Logf("cleanup: wait for child %d: %v", c.pid, err)
			}
		}
		c.reaped = true
	}
	if err := c.logFile.Close(); err != nil {
		t.Logf("cleanup: close child log: %v", err)
	}
}

func stopRestart2338CopyFile(src, dst string) error {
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

func stopRestart2338MaterializeExe(t *testing.T, exe, dest string) {
	t.Helper()
	if err := os.Link(exe, dest); err == nil {
		return
	}
	if err := stopRestart2338CopyFile(exe, dest); err != nil {
		t.Fatalf("materialize executable %q: %v", dest, err)
	}
}

// stopRestart2338ProgramPath returns a start path whose base name is "worker",
// not the product name. As a non-root user the child runs that file directly.
// As root /proc/<pid>/exe can stay readable after hardening, and pkg/daemon
// resolves the real executable path; there the target is named "omnipus" and
// started through a "worker" link, while the comm assertion still proves what
// applySandbox writes.
func stopRestart2338ProgramPath(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("resolve test binary: %v", err)
	}
	dir := t.TempDir()
	programPath := filepath.Join(dir, "worker")
	if os.Geteuid() == 0 {
		targetPath := filepath.Join(dir, "omnipus")
		stopRestart2338MaterializeExe(t, exe, targetPath)
		if err := os.Symlink(targetPath, programPath); err != nil {
			t.Fatalf("link child program %q to %q: %v", programPath, targetPath, err)
		}
		return programPath
	}
	stopRestart2338MaterializeExe(t, exe, programPath)
	return programPath
}

func stopRestart2338Start(t *testing.T, mode string) *stopRestart2338Child {
	t.Helper()
	programPath := stopRestart2338ProgramPath(t)
	if blocks := strings.ToLower(filepath.Base(programPath)); strings.Contains(blocks, "omnipus") {
		t.Fatalf("test setup: program file name %q contains the product name", blocks)
	}

	readyPath := filepath.Join(t.TempDir(), "ready")
	workHome := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "child.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("create child log: %v", err)
	}

	topLevel := strings.Split(t.Name(), "/")[0]
	cmd := exec.Command(programPath, "-test.run=^"+topLevel+"$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(),
		stopRestart2338ChildEnv+"=1",
		stopRestart2338ModeEnv+"="+mode,
		stopRestart2338ReadyEnv+"="+readyPath,
		stopRestart2338HomeEnv+"="+workHome,
	)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		if closeErr := logFile.Close(); closeErr != nil {
			t.Logf("close child log after start failure: %v", closeErr)
		}
		t.Fatalf("start child %q: %v", programPath, err)
	}

	child := &stopRestart2338Child{
		cmd:       cmd,
		pid:       cmd.Process.Pid,
		readyPath: readyPath,
		logFile:   logFile,
		logPath:   logPath,
	}
	t.Cleanup(func() { child.cleanup(t) })
	return child
}

func stopRestart2338WaitReady(t *testing.T, child *stopRestart2338Child, readyPath string) (string, int) {
	t.Helper()
	deadline := time.Now().Add(stopRestart2338StartTimeout)
	for {
		data, err := os.ReadFile(readyPath)
		if err == nil && strings.HasSuffix(string(data), "\n") {
			fields := strings.Fields(string(data))
			if len(fields) == 2 {
				dumpable, convErr := strconv.Atoi(fields[1])
				if convErr != nil {
					t.Fatalf("parse child state %q: %v", string(data), convErr)
				}
				return fields[0], dumpable
			}
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("read ready file: %v", err)
		}
		if stopRestart2338ProcessExited(child.pid) {
			t.Fatalf("child %d exited before reporting ready:\n%s", child.pid, child.logOutput())
		}
		if time.Now().After(deadline) {
			t.Fatalf("child %d did not report ready within %s:\n%s",
				child.pid, stopRestart2338StartTimeout, child.logOutput())
		}
		time.Sleep(stopRestart2338Poll)
	}
}

func stopRestart2338Options(t *testing.T, mode string) SandboxApplyOptions {
	t.Helper()
	homePath := os.Getenv(stopRestart2338HomeEnv)
	if homePath == "" {
		t.Fatal("child needs a home path")
	}
	cfg := &config.Config{}
	cfg.Sandbox.Mode = config.SandboxMode(mode)
	return SandboxApplyOptions{
		Cfg:      cfg,
		HomePath: homePath,
		Backend:  sandbox.NewFallbackBackend(),
		GetEnv:   func(string) string { return "" },
		Stderr:   os.Stderr,
	}
}

func stopRestart2338ChildRun(t *testing.T) {
	t.Helper()
	if os.Getenv(stopRestart2338ReexecEnv) != "1" {
		env := append(os.Environ(), stopRestart2338ReexecEnv+"=1")
		if err := syscall.Exec("/proc/self/exe", os.Args, env); err != nil {
			t.Fatalf("re-exec through /proc/self/exe: %v", err)
		}
	}
	startName := strings.ToLower(filepath.Base(os.Args[0]))
	if startName == "" || strings.Contains(startName, "omnipus") {
		t.Fatalf("test setup: started program path %q contains the product name", os.Args[0])
	}
	mode := os.Getenv(stopRestart2338ModeEnv)
	if mode != "off" && mode != "enforce" {
		t.Fatalf("unknown child mode %q", mode)
	}
	result, err := applySandbox(stopRestart2338Options(t, mode))
	if err != nil {
		t.Fatalf("applySandbox in mode %s: %v", mode, err)
	}
	if result == nil {
		t.Fatalf("applySandbox in mode %s returned nil result", mode)
	}
	name, err := stopRestart2338Comms(os.Getpid())
	if err != nil {
		t.Fatalf("read own short name: %v", err)
	}
	dumpable, err := stopRestart2338Dumpable()
	if err != nil {
		t.Fatalf("read dumpable state: %v", err)
	}
	readyPath := os.Getenv(stopRestart2338ReadyEnv)
	if readyPath == "" {
		t.Fatal("child needs a ready file path")
	}
	if err := os.WriteFile(readyPath, []byte(fmt.Sprintf("%s %d\n", name, dumpable)), 0o600); err != nil {
		t.Fatalf("write ready file: %v", err)
	}
	for {
		time.Sleep(time.Hour)
	}
}

func TestStopAfterRestart2338_StatusRunningAndStopEndsProcess(t *testing.T) {
	if os.Getenv(stopRestart2338ChildEnv) == "1" {
		stopRestart2338ChildRun(t)
		return
	}

	cases := []struct {
		name string
		mode string
	}{
		{name: "mode_off", mode: "off"},
		{name: "enforce_fallback_backend", mode: "enforce"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			child := stopRestart2338Start(t, tc.mode)
			readyName, readyDumpable := stopRestart2338WaitReady(t, child, child.readyPath)
			if readyDumpable != 0 {
				t.Fatalf("PR_GET_DUMPABLE after applySandbox in mode %s = %d, want 0",
					tc.mode, readyDumpable)
			}
			_, linkErr := os.Readlink(fmt.Sprintf("/proc/%d/exe", child.pid))
			if os.Geteuid() == 0 {
				t.Logf("case root uid 0: /proc/%d/exe link read error = %v; permission-denied precondition not required",
					child.pid, linkErr)
			} else {
				t.Logf("case non-root uid %d: /proc/%d/exe link must be permission denied",
					os.Geteuid(), child.pid)
				if !errors.Is(linkErr, os.ErrPermission) {
					t.Fatalf("precondition: /proc/%d/exe link read error = %v, want permission denied",
						child.pid, linkErr)
				}
			}

			procName, err := stopRestart2338Comms(child.pid)
			if err != nil {
				t.Errorf("read /proc/%d/comm: %v", child.pid, err)
			} else if procName != "omnipus" {
				t.Errorf("process name after applySandbox in mode %s = %q, want %q",
					tc.mode, procName, "omnipus")
			}
			if readyName != "omnipus" {
				t.Errorf("child-observed process name after applySandbox in mode %s = %q, want %q",
					tc.mode, readyName, "omnipus")
			}

			home := t.TempDir()
			if err := daemon.WritePID(home, child.pid); err != nil {
				t.Fatalf("write PID file: %v", err)
			}
			running, gotPID, statusErr := daemon.Status(home)
			if statusErr != nil {
				t.Errorf("daemon.Status in mode %s: %v", tc.mode, statusErr)
			}
			if !running || gotPID != child.pid {
				t.Errorf("daemon.Status in mode %s = (running=%v, pid=%d), want (true, %d)",
					tc.mode, running, gotPID, child.pid)
			}
			data, readErr := os.ReadFile(daemon.PIDPath(home))
			if readErr != nil {
				t.Errorf("PID file after daemon.Status in mode %s: %v", tc.mode, readErr)
			} else if got, want := strings.TrimSpace(string(data)), strconv.Itoa(child.pid); got != want {
				t.Errorf("PID file after daemon.Status in mode %s = %q, want %q", tc.mode, got, want)
			}

			stopped, stopErr := daemon.Stop(home)
			if stopErr != nil {
				t.Errorf("daemon.Stop in mode %s: %v", tc.mode, stopErr)
			}
			if !stopped {
				t.Errorf("daemon.Stop in mode %s returned false, want true", tc.mode)
			}
			if stopped && stopErr == nil {
				if err := stopRestart2338WaitExit(child.pid, stopRestart2338ExitTimeout); err != nil {
					t.Errorf("after daemon.Stop in mode %s: %v", tc.mode, err)
					return
				}
				child.reap(t)
			}
		})
	}
}

func TestProcessNameWriteFailure2338_WarnsAndStartContinues(t *testing.T) {
	if os.Getenv(stopRestart2338NameFailEnv) == "1" {
		runProcessNameFailure2338Child(t)
		return
	}
	code, out := omni2357RunChild(t, stopRestart2338NameFailEnv, "1")
	omni2357ParentVerdict(t, code, out)
}

func runProcessNameFailure2338Child(t *testing.T) {
	entries := captureSlogJSONLines(t)
	homePath := t.TempDir()
	stderr, err := os.CreateTemp(t.TempDir(), "stderr-*.log")
	if err != nil {
		t.Fatalf("create stderr file: %v", err)
	}
	t.Cleanup(func() { _ = stderr.Close() })

	cfg := &config.Config{}
	cfg.Sandbox.Mode = "off"
	opts := SandboxApplyOptions{
		Cfg:      cfg,
		HomePath: homePath,
		Backend:  sandbox.NewFallbackBackend(),
		GetEnv:   func(string) string { return "" },
		Stderr:   stderr,
	}
	if err := sandbox.HardenGatewaySelf(); err != nil {
		t.Fatalf("protect child before applySandbox: %v", err)
	}
	var result *SandboxApplyResult
	var applyErr error
	if os.Geteuid() == 0 {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := unix.Setfsuid(65534); err != nil {
			t.Fatalf("root setup: drop filesystem uid so the name write fails: %v", err)
		}
		defer func() {
			if err := unix.Setfsuid(0); err != nil {
				t.Errorf("restore filesystem uid: %v", err)
			}
		}()
		result, applyErr = applySandbox(opts)
	} else {
		result, applyErr = applySandbox(opts)
	}
	if applyErr != nil {
		t.Fatalf("name write failure stopped applySandbox: %v", applyErr)
	}
	if result == nil {
		t.Fatal("applySandbox returned nil result after name write failure")
	}
	if result.Mode != sandbox.ModeOff {
		t.Errorf("result.Mode after name write failure = %q, want %q", result.Mode, sandbox.ModeOff)
	}
	captured := entries()
	failures := 0
	for _, entry := range captured {
		if entry["msg"] == "gateway.process_name_failed" {
			failures++
			if entry["error"] == nil {
				t.Errorf("gateway.process_name_failed warning carries no error field: %v", entry)
			}
			if entry["level"] != "WARN" {
				t.Errorf("gateway.process_name_failed warning level = %v, want WARN: %v", entry["level"], entry)
			}
		}
	}
	if failures != 1 {
		t.Fatalf("gateway.process_name_failed warnings = %d, want exactly 1; events=%v", failures, captured)
	}
}
