//go:build linux

package mcp

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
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
	stopPeerFlag        = "--stdio-stop-peer"
	stopPeerName        = "a) Z 1 (b"
	stopPeerFixtureWait = 10 * time.Second // Fixture hang guard, not a stop-time assertion.
)

func init() {
	if len(os.Args) != 3 || os.Args[1] != stopPeerFlag {
		return
	}
	// Thread-only exit must run on the original thread-group leader.
	runtime.LockOSThread()
	if err := runStopPeer(os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func runStopPeer(mode string) error {
	var comm [16]byte // Linux PR_SET_NAME accepts at most 15 bytes plus NUL.
	copy(comm[:], stopPeerName)
	_, _, errno := unix.Syscall(unix.SYS_PRCTL, unix.PR_SET_NAME, uintptr(unsafe.Pointer(&comm[0])), 0)
	if errno != 0 {
		return fmt.Errorf("name stdio peer: %w", errno)
	}
	switch mode {
	case "exited":
		return nil
	case "leader-exited":
		if tid, pid := unix.Gettid(), os.Getpid(); tid != pid {
			return fmt.Errorf("initial thread ID=%d, want process ID %d", tid, pid)
		}
		// The exited leader cannot return its P to the Go scheduler.
		runtime.GOMAXPROCS(2)
		ready := make(chan struct{})
		go func() {
			runtime.LockOSThread()
			close(ready)
			if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			os.Exit(0)
		}()
		<-ready
		_, _, errno := unix.RawSyscall(unix.SYS_EXIT, 0, 0, 0)
		return fmt.Errorf("thread-only exit unexpectedly returned: %w", errno)
	case "running":
		_, err := io.Copy(os.Stdout, os.Stdin)
		return err
	default:
		return fmt.Errorf("unknown stdio peer mode %q", mode)
	}
}

func TestStdioStopIgnoresUncollectedPeer(t *testing.T) {
	requireStopProc(t)
	peer := startStopPeer(t, "exited", nil)
	awaitStopPeer(t, peer, func(s stopPeerStat) bool {
		return s.name == stopPeerName && s.state == "Z" && s.threads == 1
	})

	started := time.Now()
	endGroup(peer.cmd.Process)
	const quickStop = 750 * time.Millisecond // The brief requires well under one second.
	if elapsed := time.Since(started); elapsed >= quickStop {
		t.Errorf("stdio stop took %v for an uncollected, ended peer; want under %v", elapsed, quickStop)
	}
	if s := ownedStopPeerStat(t, peer); s.name != stopPeerName || s.state != "Z" || s.threads != 1 {
		t.Errorf("peer must remain visible and uncollected after stop: stat=%+v", s)
	}
}

func TestStdioStopCountsPeerWithoutLeader(t *testing.T) {
	requireStopProc(t)
	peer := startStopPeer(t, "leader-exited", nil)
	awaitStopPeer(t, peer, func(s stopPeerStat) bool { return s.state == "Z" && s.threads >= 2 })
	checkStopPeerEcho(t, peer, 'L')
	if groupEnded(peer.group) {
		t.Error("group reported ended with its leader gone and another thread still running; want false")
	}

	// EOF lets the remaining thread exit without sending a signal or reaping the peer.
	finishStopPeer(t, peer)
	if !groupEnded(peer.group) {
		t.Error("group reported live after its last thread exited without being collected; want true")
	}
}

func TestStdioGroupEndsOnlyWhenAllPeersEnd(t *testing.T) {
	requireStopProc(t)
	leader := startStopPeer(t, "running", nil)
	checkStopPeerEcho(t, leader, 'R')
	if groupEnded(leader.group) {
		t.Error("group with an ordinary running member reported ended; want false")
	}

	member := startStopPeer(t, "running", leader)
	finishStopPeer(t, leader)
	checkStopPeerEcho(t, member, 'M')
	if groupEnded(leader.group) {
		t.Error("group with an ended leader and a responsive member reported ended; want false")
	}

	finishStopPeer(t, member)
	if !groupEnded(leader.group) {
		t.Error("group with only exited, uncollected members reported live; want true")
	}
}

func requireStopProc(t *testing.T) {
	t.Helper()
	_, listErr := os.ReadDir("/proc")
	_, statErr := os.ReadFile("/proc/self/stat")
	for _, err := range []error{listErr, statErr} {
		if err == nil {
			continue
		}
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
			t.Skipf("Linux process-group fixture requires readable procfs: %v", err)
		}
		t.Fatalf("probe procfs for Linux process-group fixture: %v", err)
	}
}

type stopPeer struct {
	cmd    *exec.Cmd
	input  io.WriteCloser
	output *os.File
	group  int
}

func startStopPeer(t *testing.T, mode string, leader *stopPeer) *stopPeer {
	t.Helper()
	cmd := exec.Command(os.Args[0], stopPeerFlag, mode)
	// Keep the race detector enabled in race builds; only omit its exit delay
	// in the subprocess so it does not postpone the kernel fixture state.
	cmd.Env = append(cacheModeProcessEnv(), "GORACE=atexit_sleep_ms=0")
	if mode == "leader-exited" {
		// Disable GC at startup: after thread-only exit the runtime cannot
		// reclaim the exited leader's scheduler P during a collection.
		cmd.Env = append(cmd.Env, "GOGC=off")
	}
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if leader != nil {
		ownedStopPeerStat(t, leader)
		cmd.SysProcAttr.Pgid = leader.group
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("open peer input: %v", err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("open peer output: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start stdio peer %q: %v", mode, err)
	}
	peer := &stopPeer{cmd: cmd, input: input, group: cmd.Process.Pid}
	t.Cleanup(func() { cleanupStopPeer(t, peer) })
	if leader != nil {
		peer.group = leader.group
	}
	pipe, ok := output.(*os.File)
	if !ok {
		t.Fatalf("peer output pipe has type %T, want *os.File for read deadlines", output)
	}
	peer.output = pipe
	ownedStopPeerStat(t, peer)
	return peer
}

func cleanupStopPeer(t *testing.T, peer *stopPeer) {
	t.Helper()
	defer peer.input.Close()
	// No call to Wait has occurred, so the PID cannot be recycled. Still
	// require procfs to identify our direct child before any PID signal.
	pid := peer.cmd.Process.Pid
	s, err := readStopPeerStat(pid)
	if err != nil || s.parent != os.Getpid() {
		t.Errorf("cannot confirm ownership of peer %d for cleanup: stat=%+v err=%v", pid, s, err)
		return
	}
	if !stopPeerExited(s) {
		if err := peer.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Errorf("end owned peer %d: %v", pid, err)
			return
		}
	}
	if err := peer.cmd.Wait(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() && status.Signal() == syscall.SIGKILL {
				return
			}
		}
		t.Errorf("reap owned peer %d: %v", pid, err)
	}
}

func checkStopPeerEcho(t *testing.T, peer *stopPeer, marker byte) {
	t.Helper()
	if err := peer.output.SetReadDeadline(time.Now().Add(stopPeerFixtureWait)); err != nil {
		t.Fatalf("set peer echo deadline: %v", err)
	}
	if n, err := peer.input.Write([]byte{marker}); n != 1 || err != nil {
		t.Fatalf("send echo marker %q to owned peer: wrote=%d err=%v", marker, n, err)
	}
	var got [1]byte
	if _, err := io.ReadFull(peer.output, got[:]); got[0] != marker || err != nil {
		t.Fatalf("owned peer did not echo %q: got %q err=%v", marker, got[0], err)
	}
}

func finishStopPeer(t *testing.T, peer *stopPeer) {
	t.Helper()
	if err := peer.input.Close(); err != nil {
		t.Fatalf("close input to let owned peer exit: %v", err)
	}
	awaitStopPeer(t, peer, stopPeerExited)
}

type stopPeerStat struct {
	name, state            string
	parent, group, threads int
}

func stopPeerExited(s stopPeerStat) bool { return s.state == "Z" && s.threads == 1 }

func readStopPeerStat(pid int) (stopPeerStat, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return stopPeerStat{}, err
	}
	line, ok := strings.CutPrefix(string(data), strconv.Itoa(pid)+" (")
	end := strings.LastIndex(line, ")")
	if !ok || end < 0 {
		return stopPeerStat{}, fmt.Errorf("malformed stat for peer %d: %q", pid, data)
	}
	fields := strings.Fields(line[end+1:])
	// After comm, these are stat fields 3 (state), 4, 5 and 20.
	if len(fields) <= 17 {
		return stopPeerStat{}, fmt.Errorf("incomplete stat for peer %d: %q", pid, data)
	}
	parent, parentErr := strconv.Atoi(fields[1])
	group, groupErr := strconv.Atoi(fields[2])
	threads, threadsErr := strconv.Atoi(fields[17])
	return stopPeerStat{line[:end], fields[0], parent, group, threads}, errors.Join(parentErr, groupErr, threadsErr)
}

func ownedStopPeerStat(t *testing.T, peer *stopPeer) stopPeerStat {
	t.Helper()
	pid := peer.cmd.Process.Pid
	s, err := readStopPeerStat(pid)
	if err != nil || s.parent != os.Getpid() || s.group != peer.group {
		t.Fatalf("peer %d must be our child in group %d: stat=%+v err=%v", pid, peer.group, s, err)
	}
	return s
}

func awaitStopPeer(t *testing.T, peer *stopPeer, ready func(stopPeerStat) bool) {
	t.Helper()
	deadline := time.NewTimer(stopPeerFixtureWait)
	defer deadline.Stop()
	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	for {
		s := ownedStopPeerStat(t, peer)
		if ready(s) {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("owned peer %d never reached the required fixture state: last stat=%+v", peer.cmd.Process.Pid, s)
		case <-poll.C:
		}
	}
}
