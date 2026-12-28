//go:build linux && (amd64 || arm64)

package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func TestPreviewRegistry_PIDOneNeverSignals(t *testing.T) {
	const probeEnv = "PREVIEW_PID_GUARD_PROBE"
	const probePIDEnv = "PREVIEW_PID_GUARD_PID"
	const ready = "preview signal interlock installed"
	const testName = "TestPreviewRegistry_PIDOneNeverSignals"
	if mode := os.Getenv(probeEnv); mode != "" {
		pid := 1
		if raw := os.Getenv(probePIDEnv); raw != "" {
			parsed, err := strconv.Atoi(raw)
			require.NoError(t, err, "read configured process number")
			pid = parsed
		}
		if mode == "control" {
			pid = os.Getpid()
		}
		require.NoError(t, installPreviewSignalInterlock(pid))
		_, err := fmt.Fprintln(os.Stdout, ready)
		require.NoError(t, err, "announce that the interlock is installed")
		if mode == "control" {
			// Prove the interlock detects an attempted syscall using our own PID.
			// Signal zero would have no effect even if the interlock were broken.
			err := unix.Kill(pid, 0)
			t.Fatalf("the interlock allowed its own control syscall to return: %v", err)
		}
		require.Equal(t, "registry", mode)
		r := NewDevServerRegistry()
		t.Cleanup(r.Close)
		entry, err := r.Register("signal-guard", previewprocess.FreePort(t), pid, "npm run dev", 1)
		require.NoError(t, err)
		require.True(t, r.Unregister(entry.Token))
		require.Zero(t, r.Count(), "the invalid process number must not prevent retirement")
		return
	}

	exe, err := os.Executable()
	require.NoError(t, err)
	run := func(ctx context.Context, mode string, pid int) ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "-test.run", "^"+testName+"$", "-test.v")
		cmd.Env = append(os.Environ(), probeEnv+"="+mode, probePIDEnv+"="+strconv.Itoa(pid))
		return cmd.CombinedOutput()
	}
	out, err := run(t.Context(), "control", 0)
	require.Contains(t, string(out), ready, "control interlock did not initialize: %v", err)
	var killed *exec.ExitError
	require.ErrorAs(t, err, &killed)
	status, ok := killed.ProcessState.Sys().(syscall.WaitStatus)
	require.True(t, ok, "the interlock control must report a process wait status")
	require.Equal(t, syscall.SIGSYS, status.Signal(), "the attempted syscall must be trapped before delivery")

	// Process numbers 1, 0 and a negative number are not signalled.
	for _, tc := range []struct {
		name string
		pid  int
	}{
		{name: "process_1", pid: 1},
		{name: "process_0", pid: 0},
		{name: "negative_process", pid: -7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := run(t.Context(), "registry", tc.pid)
			require.Contains(t, string(out), ready, "registry interlock did not initialize: %v", err)
			require.NoError(t, err, "registry attempted to signal process number %d: %s", tc.pid, out)
			require.Contains(t, string(out), "--- PASS: "+testName)
		})
	}
}

// The kernel interlock is armed on every thread before the registry is used.
// A regression must kill only the isolated test process, never send a signal.
func installPreviewSignalInterlock(pid int) error {
	const (
		syscallNumber = 0
		firstArgLow   = 16 // low word of seccomp_data.args[0] on amd64 and arm64
	)
	signalSyscalls := [...]uint32{unix.SYS_KILL, unix.SYS_TKILL, unix.SYS_TGKILL, unix.SYS_RT_SIGQUEUEINFO, unix.SYS_RT_TGSIGQUEUEINFO}
	filter := make([]unix.SockFilter, 0, 3+6*len(signalSyscalls)+1)
	filter = append(filter,
		unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: syscallNumber},
		unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_PIDFD_SEND_SIGNAL, Jf: 1},
		unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_KILL_PROCESS},
	)
	for _, nr := range signalSyscalls {
		filter = append(filter,
			unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: nr, Jf: 5},
			unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: firstArgLow},
			unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: uint32(pid), Jt: 2},
			unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: uint32(-int64(pid)), Jt: 1},
			unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
			unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_KILL_PROCESS},
		)
	}
	filter = append(filter, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW})
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	result, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&program)))
	if errno != 0 {
		return errno
	}
	if result != 0 {
		return fmt.Errorf("could not synchronize the interlock on thread %d", result)
	}
	return nil
}
