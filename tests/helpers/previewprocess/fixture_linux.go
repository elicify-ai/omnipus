//go:build linux

// Package previewprocess supplies real Linux children for preview lifecycle tests.
package previewprocess

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	flag = "--preview-lifecycle-fixture"
	// The fixture watchdog only bounds leaks if the test binary itself dies.
	watchdog = 25 * time.Second
	// Setup is bounded separately from the product's measured deadlines.
	SetupLimit = 3 * time.Second
	// A race-instrumented listener can take longer to answer on a busy runner.
	listenerStartupLimit = 30 * time.Second
)

func init() {
	if len(os.Args) < 2 || os.Args[1] != flag {
		return
	}
	if len(os.Args) != 8 {
		fmt.Fprintln(os.Stderr, "invalid preview fixture arguments")
		os.Exit(97)
	}
	time.AfterFunc(watchdog, func() { os.Exit(98) })
	if err := run(os.Args[2], os.Args[3], os.Args[4], os.Args[5], os.Args[6], os.Args[7]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(99)
	}
	os.Exit(0)
}

func run(dir, role, mode, port, gate, output string) error {
	if port == "PORT" {
		port = os.Getenv("PORT")
	}
	if strings.HasSuffix(mode, "-ignore") {
		signal.Ignore(syscall.SIGTERM)
		mode = strings.TrimSuffix(mode, "-ignore")
	}
	if mode == "idle" {
		// Observing the PID also proves this invocation's output was written.
		if _, err := fmt.Fprint(os.Stdout, output); err != nil {
			return err
		}
	}
	if err := writeNumber(filepath.Join(dir, role+".pid"), os.Getpid()); err != nil {
		return err
	}
	if gate != "" {
		if err := waitGate(dir, gate); err != nil {
			return err
		}
	}
	switch mode {
	case "exit3", "write-then-exit3":
		if _, err := fmt.Fprint(os.Stdout, output); err != nil {
			return err
		}
		if mode == "write-then-exit3" {
			if err := writeNumber(filepath.Join(dir, "output.pid"), os.Getpid()); err != nil {
				return err
			}
			if err := waitGate(dir, "exit"); err != nil {
				return err
			}
		}
		os.Exit(3)
	case "idle":
		return waitGate(dir, "finish")
	case "serve":
		return serve(dir, port, output, nil)
	case "serve-report":
		if _, err := fmt.Fprint(os.Stdout, output); err != nil {
			return err
		}
		return serve(dir, port, output, nil)
	case "serve-hold-term":
		return serveHoldingTERM(dir, port, output)
	case "serve-exit-leader":
		return serveAfterLeaderThreadEnds(dir, port, output)
	case "tree-serve", "tree-serve-ignore-child", "tree-idle", "tree-serve-own-session", "tree-serve-own-group", "tree-serve-parent-exits":
		return runChild(dir, mode, port, output)
	case "exit-holder":
		return exitLeavingHolder(dir, port, output)
	}
	return fmt.Errorf("unknown preview fixture mode %q", mode)
}

func runChild(dir, mode, port, output string) error {
	childMode := "serve"
	switch mode {
	case "tree-idle":
		childMode = "idle"
	case "tree-serve-ignore-child":
		childMode = "serve-ignore"
	case "tree-serve-parent-exits":
		childMode = "serve-hold-term"
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, flag, dir, "child", childMode, port, "", output)
	switch mode {
	case "tree-serve-own-session":
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	case "tree-serve-own-group":
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	if err := writeNumber(filepath.Join(dir, "child.spawn"), cmd.Process.Pid); err != nil {
		killErr := cmd.Process.Kill()
		return errors.Join(err, killErr, cmd.Wait())
	}
	if mode == "tree-serve-parent-exits" {
		if err := waitGate(dir, "exit"); err != nil {
			return err
		}
		os.Exit(3)
	}
	return cmd.Wait()
}

func serve(dir, port, body string, listening chan<- struct{}) error {
	ln, err := net.Listen("tcp4", "127.0.0.1:"+port)
	if err != nil {
		return err
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return fmt.Errorf("fixture expected a TCP listener address, got %T", ln.Addr())
	}
	if err := writeNumber(filepath.Join(dir, "port"), addr.Port); err != nil {
		return err
	}
	if listening != nil {
		close(listening)
	}
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, body)
	})}
	return srv.Serve(ln)
}

// exitLeavingHolder starts a child in the same process group that keeps the
// output open. The parent exits with status 3 after the test releases it.
func exitLeavingHolder(dir, port, output string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	child := exec.Command(exe, flag, dir, "child", "idle", port, "", output)
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Start(); err != nil {
		return err
	}
	if err := writeNumber(filepath.Join(dir, "child.spawn"), child.Process.Pid); err != nil {
		killErr := child.Process.Kill()
		return errors.Join(err, killErr, child.Wait())
	}
	if err := waitGate(dir, "exit"); err != nil {
		return err
	}
	os.Exit(3)
	return nil
}

func serveHoldingTERM(dir, port, body string) error {
	terms := make(chan os.Signal, 1)
	signal.Notify(terms, syscall.SIGTERM)
	defer signal.Stop(terms)
	go func() {
		<-terms
		if err := writeNumber(filepath.Join(dir, "term.pid"), os.Getpid()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(99)
		}
	}()
	return serve(dir, port, body, nil)
}

func serveAfterLeaderThreadEnds(dir, port, body string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if tid := unix.Gettid(); tid != os.Getpid() {
		return fmt.Errorf("fixture init is on thread %d, not leader %d", tid, os.Getpid())
	}
	listening := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		done <- serve(dir, port, body, listening)
	}()
	select {
	case err := <-done:
		return err
	case <-listening:
		// Linux exit ends this thread, not the process or its listening thread.
		// Syscall, not RawSyscall: it tells the Go runtime that this thread
		// leaves Go code. Otherwise the ended thread keeps its scheduler slot
		// (P) and the next garbage collection waits for it forever, and the
		// server with it.
		unix.Syscall(unix.SYS_EXIT, 0, 0, 0)
		return errors.New("thread exit returned")
	}
}

func writeNumber(path string, value int) error {
	return os.WriteFile(path, []byte(strconv.Itoa(value)+"\n"), 0o600)
}

func waitGate(dir, gate string) error {
	ctx, cancel := context.WithTimeout(context.Background(), watchdog)
	defer cancel()
	return Until(ctx, func() bool {
		_, err := os.Stat(filepath.Join(dir, gate))
		return err == nil
	})
}

// Until waits on a condition, not a presumed amount of progress.
func Until(ctx context.Context, condition func() bool) error {
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if condition() {
			return nil
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// AdoptOrphans makes the test responsible for reaping its own descendants if
// the product stops their parent first. Use only in a non-parallel test.
func AdoptOrphans(t *testing.T) {
	t.Helper()
	var old int32
	_, _, errno := unix.Syscall6(unix.SYS_PRCTL, unix.PR_GET_CHILD_SUBREAPER, uintptr(unsafe.Pointer(&old)), 0, 0, 0, 0)
	if errno != 0 {
		t.Fatalf("read child subreaper state: %v", errno)
	}
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		t.Fatalf("adopt fixture orphans: %v", err)
	}
	t.Cleanup(func() {
		if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, uintptr(old), 0, 0, 0); err != nil {
			t.Errorf("restore child subreaper state: %v", err)
		}
	})
}

type Fixture struct {
	t        *testing.T
	dir      string
	procs    map[string]*Process
	spawned  bool
	launcher <-chan struct{}
	direct   *os.Process
	waited   <-chan struct{}
}

type Process struct {
	PID int
	fd  int
}

func New(t *testing.T, dir string) *Fixture {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("make preview fixture directory: %v", err)
	}
	f := &Fixture{t: t, dir: dir, procs: make(map[string]*Process)}
	t.Cleanup(f.cleanup)
	return f
}

func (f *Fixture) Command(mode, port, gate, output string) *exec.Cmd {
	f.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		f.t.Fatalf("find fixture executable: %v", err)
	}
	cmd := exec.Command(exe, flag, f.dir, "parent", mode, port, gate, output)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

// Start starts a direct fixture process. Tool tests instead pass Command's
// arguments to the real tool launcher and let it own the leader's wait.
func (f *Fixture) Start(mode, port, gate, output string) (*Process, <-chan struct{}) {
	f.t.Helper()
	cmd := f.Command(mode, port, gate, output)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		f.t.Fatalf("start preview fixture: %v", err)
	}
	done := make(chan struct{})
	// Save the process handle even if the helper never publishes readiness.
	f.direct, f.waited = cmd.Process, done
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	return f.remember("parent", cmd.Process.Pid), done
}

// TrackLauncher lets cleanup wait for the real launcher to publish its PID
// even if a test fails before it observes the helper's readiness.
func (f *Fixture) TrackLauncher(done <-chan struct{}) { f.launcher = done }

func (f *Fixture) Release(gate string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, gate), nil, 0o600); err != nil {
		f.t.Fatalf("release preview fixture gate %s: %v", gate, err)
	}
	if gate == "spawn" {
		f.spawned = true
	}
}

func (f *Fixture) Ready(role string) *Process {
	f.t.Helper()
	pid := f.awaitNumber(role + ".pid")
	if p := f.procs[role]; p != nil {
		if p.PID != pid {
			f.t.Fatalf("fixture %s PID = %d, want owned PID %d", role, pid, p.PID)
		}
		return p
	}
	p := f.recoverProcess(role, pid)
	if p == nil {
		f.t.Fatalf("%s PID %d is not a live process of this fixture", role, pid)
	}
	return p
}

func (f *Fixture) Port() int32 {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(f.t.Context(), SetupLimit)
	defer cancel()
	var text string
	if err := Until(ctx, func() bool { text = f.published("port"); return text != "" }); err != nil {
		f.t.Fatalf("fixture did not publish port: %v", err)
	}
	port, err := strconv.ParseUint(text, 10, 16)
	if err != nil || port == 0 {
		f.t.Fatalf("fixture published %q as its port, want a number from 1 to 65535", text)
	}
	return int32(port)
}

// OutputPID identifies the fixture process after it writes its diagnostic text.
func (f *Fixture) OutputPID() int {
	f.t.Helper()
	return f.awaitNumber("output.pid")
}

// TERMPID identifies the fixture process that observed the polite stop signal.
func (f *Fixture) TERMPID() int {
	f.t.Helper()
	return f.awaitNumber("term.pid")
}

func (f *Fixture) awaitNumber(name string) int {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(f.t.Context(), SetupLimit)
	defer cancel()
	var n int
	if err := Until(ctx, func() bool { n = f.number(name); return n > 0 }); err != nil {
		f.t.Fatalf("fixture did not publish %s: %v", name, err)
	}
	return n
}

func (f *Fixture) number(name string) int {
	n, _ := strconv.Atoi(f.published(name))
	return n
}

// published returns a completely written fixture value, or "" before that.
func (f *Fixture) published(name string) string {
	data, err := os.ReadFile(filepath.Join(f.dir, name))
	if err != nil || !bytes.HasSuffix(data, []byte("\n")) {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func (f *Fixture) remember(role string, pid int) *Process {
	f.t.Helper()
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		f.t.Fatalf("open pidfd for fixture %s PID %d: %v", role, pid, err)
	}
	p := &Process{PID: pid, fd: fd}
	f.procs[role] = p
	return p
}

func (p *Process) Exited() bool {
	d := []unix.PollFd{{Fd: int32(p.fd), Events: unix.POLLIN}}
	n, err := unix.Poll(d, 0)
	return err == nil && n == 1 && d[0].Revents&(unix.POLLIN|unix.POLLHUP) != 0
}

// CollectExited collects a test-owned child by handle if its usual waiter
// left it behind. Call only during cleanup, after the exit assertion.
func (p *Process) CollectExited() error {
	var state unix.Siginfo
	err := unix.Waitid(unix.P_PIDFD, p.fd, &state, unix.WEXITED|unix.WNOHANG, nil)
	if errors.Is(err, unix.ECHILD) {
		return nil
	}
	return err
}

func (f *Fixture) cleanup() {
	// Recover handles even when an assertion failed before the test read the
	// PID files. A unique argv value proves ownership before using a handle.
	if f.launcher != nil && f.procs["parent"] == nil {
		ctx, cancel := context.WithTimeout(context.Background(), SetupLimit)
		_ = Until(ctx, func() bool {
			select {
			case <-f.launcher:
				return true
			default:
				return f.number("parent.pid") > 0
			}
		})
		cancel()
	}
	if f.spawned && f.procs["child"] == nil && f.procs["parent"] != nil && !f.procs["parent"].Exited() {
		ctx, cancel := context.WithTimeout(context.Background(), SetupLimit)
		_ = Until(ctx, func() bool { return f.number("child.spawn") > 0 || f.procs["parent"].Exited() })
		cancel()
	}
	for _, role := range []string{"parent", "child"} {
		if f.procs[role] != nil {
			continue
		}
		pid := f.number(role + ".pid")
		if pid == 0 && role == "child" {
			pid = f.number("child.spawn")
		}
		if pid > 0 {
			f.recoverProcess(role, pid)
		}
	}
	for _, p := range f.procs {
		if err := unix.PidfdSendSignal(p.fd, unix.SIGKILL, nil, 0); err != nil && !errors.Is(err, unix.ESRCH) {
			f.t.Errorf("clean up owned PID %d: %v", p.PID, err)
		}
	}
	if f.direct != nil && f.procs["parent"] == nil {
		if err := f.direct.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			f.t.Errorf("clean up owned leader PID %d: %v", f.direct.Pid, err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), SetupLimit)
	defer cancel()
	if f.waited != nil {
		select {
		case <-f.waited:
		case <-ctx.Done():
			f.t.Errorf("owned leader PID %d was not collected", f.direct.Pid)
		}
	}
	for _, p := range f.procs {
		if err := Until(ctx, p.Exited); err != nil {
			f.t.Errorf("owned PID %d did not exit after cleanup: %v", p.PID, err)
		}
	}
	if p := f.procs["child"]; p != nil {
		// The leader either collected it, or we adopted it when the leader
		// died. The saved handle guarantees the wait cannot hit a reused PID.
		var state unix.Siginfo
		if err := unix.Waitid(unix.P_PIDFD, p.fd, &state, unix.WEXITED|unix.WNOHANG, nil); err != nil && !errors.Is(err, unix.ECHILD) {
			f.t.Errorf("collect owned child PID %d: %v", p.PID, err)
		}
	}
	for _, p := range f.procs {
		_ = unix.Close(p.fd)
	}
}

func (f *Fixture) recoverProcess(role string, pid int) *Process {
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		// An exited, unreaped process can return EINVAL instead of ESRCH; verify it has no live threads.
		if !errors.Is(err, unix.ESRCH) && (!errors.Is(err, unix.EINVAL) || !unreapedExitedProcess(pid)) {
			f.t.Errorf("open owned process handle for PID %d: %v", pid, err)
		}
		return nil
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	args := bytes.Split(data, []byte{0})
	if err != nil || len(args) < 4 || string(args[1]) != flag || string(args[2]) != f.dir || string(args[3]) != role {
		_ = unix.Close(fd)
		return nil
	}
	p := &Process{PID: pid, fd: fd}
	f.procs[role] = p
	return p
}

func unreapedExitedProcess(pid int) bool {
	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	return err == nil && bytes.Contains(status, []byte("\nState:\tZ ")) &&
		bytes.Contains(status, fmt.Appendf(nil, "\nTgid:\t%d\n", pid)) &&
		bytes.Contains(status, []byte("\nThreads:\t1\n"))
}

func Addr(port int32) string { return fmt.Sprintf("127.0.0.1:%d", port) }

func FreePort(t *testing.T) int32 {
	t.Helper()
	ln, err := net.Listen("tcp4", Addr(0))
	if err != nil {
		t.Fatalf("allocate a port from the OS: %v", err)
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if err := ln.Close(); err != nil {
		t.Fatalf("release fixture listener before start: %v", err)
	}
	if !ok {
		t.Fatalf("fixture expected a TCP listener address, got %T", ln.Addr())
	}
	return int32(addr.Port)
}

func BindError(port int32) error {
	ln, err := net.Listen("tcp4", Addr(port))
	if err == nil {
		return ln.Close()
	}
	return err
}

// RequireListening waits for this fixture's exact response before the test
// begins measuring the product operation.
func RequireListening(t *testing.T, port int32, want string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), listenerStartupLimit)
	defer cancel()
	var body string
	var probeErr error
	if err := Until(ctx, func() bool {
		body, probeErr = httpBody(ctx, port)
		return probeErr == nil && body == want
	}); err != nil {
		t.Fatalf("fixture port %d did not answer with %q: %v (last body %q, request error %v)", port, want, err, body, probeErr)
	}
}

func HTTPBody(port int32) (string, error) {
	return httpBody(context.Background(), port)
}

func httpBody(ctx context.Context, port int32) (string, error) {
	tr := &http.Transport{DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	client := &http.Client{Timeout: time.Second, Transport: tr}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+Addr(port), nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fixture HTTP status %d, want 200", resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	return string(data), err
}
