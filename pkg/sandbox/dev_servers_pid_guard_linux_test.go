//go:build linux && (amd64 || arm64)

package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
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
	const ready = "preview signal interlock installed"
	if mode := os.Getenv(probeEnv); mode != "" {
		pid := 1
		if mode == "control" {
			pid = os.Getpid()
		}
		require.NoError(t, installPreviewSignalInterlock(pid))
		fmt.Fprintln(os.Stdout, ready)
		if mode == "control" {
			// Prove the interlock detects an attempted syscall using our own PID.
			// Signal zero would have no effect even if the interlock were broken.
			_ = unix.Kill(pid, 0)
			t.Fatal("the interlock allowed its own control syscall")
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
	run := func(mode string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "-test.run", "^"+t.Name()+"$", "-test.v")
		cmd.Env = append(os.Environ(), probeEnv+"="+mode)
		return cmd.CombinedOutput()
	}
	out, err := run("control")
	require.Contains(t, string(out), ready, "control interlock did not initialize: %v", err)
	var killed *exec.ExitError
	require.ErrorAs(t, err, &killed)
	require.Equal(t, syscall.SIGSYS, killed.ProcessState.Sys().(syscall.WaitStatus).Signal(), "the attempted syscall must be trapped before delivery")
	out, err = run("registry")
	require.Contains(t, string(out), ready, "registry interlock did not initialize: %v", err)
	require.NoError(t, err, "registry attempted to signal a protected process number: %s", out)
	require.Contains(t, string(out), "--- PASS: "+t.Name())
}

// The kernel interlock is armed on every thread before the registry is used.
// A regression must kill only the isolated test process, never send a signal.
func installPreviewSignalInterlock(pid int) error {
	const (
		syscallNumber = 0
		firstArgLow   = 16 // low word of seccomp_data.args[0] on amd64 and arm64
	)
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: syscallNumber},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_PIDFD_SEND_SIGNAL, Jf: 1},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_KILL_PROCESS},
	}
	for _, nr := range []uint32{unix.SYS_KILL, unix.SYS_TKILL, unix.SYS_TGKILL, unix.SYS_RT_SIGQUEUEINFO, unix.SYS_RT_TGSIGQUEUEINFO} {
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
