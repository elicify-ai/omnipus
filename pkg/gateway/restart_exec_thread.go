// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// restart_exec_thread.go — the OS thread the self-restart re-execs from
// (Settings redesign #1519, S-14).
//
// Why: Landlock confinement belongs to an OS thread and survives execve; it
// can never be dropped. The boot sandbox apply now runs on a thread that is
// not used again (onDiscardedThread, #2357); when this file was written it
// returned that thread to Go's thread pool, and threads Go cloned from it
// inherited the same domain. syscall.Exec runs on whatever thread the restart
// goroutine happens to be on, so under --sandbox=enforce the re-exec'd
// gateway sometimes started inside the OLD process's boot domain. Measured
// (tester lane 16:42:48Z and 17:09:48Z, repro run 4 under strace): the new
// image then could not open OMNIPUS_LOG_FILE (outside OMNIPUS_HOME, not in
// the boot policy), panicked into logs/gateway_panic.log and exited 1 within
// a second, leaving no line in the gateway's own log and no gateway.
//
// The fix: before the sandbox is applied, one goroutine locks itself to its
// (still unconfined) OS thread and parks there for the life of the process.
// That thread runs no Omnipus code other than the restart, so it never gains
// a Landlock domain, and the restart re-execs from it: the new process starts
// outside this process's Landlock domain and applies its own sandbox at boot,
// before it serves. The seccomp filter is installed process-wide (TSYNC) and
// still covers this thread.
//
// What it runs: only "restart this image". A request carries no executable,
// arguments or environment, so there is no general way to run a program
// outside Landlock. The worker re-execs with the process's own arguments and
// its environment at that moment.
//
// Which file: on Linux the image is reached through /proc/self/exe, which the
// kernel resolves to the file this process was started from, not to whatever
// now sits at its old pathname. Running from a folder a sandboxed program can
// write is therefore not a way to swap the binary that a restart runs
// outside Landlock (security review of round S, finding 1). On other
// platforms there is no Landlock domain to leave, and the restart keeps
// today's behaviour: it re-execs the pathname os.Executable reports at that
// moment (on Windows syscall.Exec is not supported, so the restart fails and
// the process exits 1, as before).

import (
	"errors"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
)

// linuxRunningImage is the kernel's link to the file this process runs.
const linuxRunningImage = "/proc/self/exe"

// errNoRestartThread is the restart's failure in a process that never ran
// the boot sequence that parks the restart thread.
var errNoRestartThread = errors.New("the restart thread was not started, so the running image cannot be restarted")

var (
	restartExecOnce     sync.Once
	restartExecRequests atomic.Pointer[chan chan error]
)

// startRestartExecThread parks the restart thread. It must run before
// applySandbox; later calls do nothing. It returns once the goroutine holds
// its thread.
func startRestartExecThread() {
	restartExecOnce.Do(func() {
		reqs := make(chan chan error)
		ready := make(chan struct{})
		go func() {
			// Never unlocked: this thread only ever runs the restart exec.
			runtime.LockOSThread()
			close(ready)
			for done := range reqs {
				// Exec returns only on failure; on success this process
				// image is gone.
				done <- execRunningImage()
			}
		}()
		<-ready
		restartExecRequests.Store(&reqs)
	})
}

// execRunningImage re-execs the running image with this process's arguments
// and environment. It returns only when the exec failed.
func execRunningImage() error {
	image := linuxRunningImage
	if runtime.GOOS != "linux" {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		image = exe
	}
	return syscall.Exec(image, os.Args, os.Environ())
}

// restartThisImage asks the parked thread to re-exec the running image. It
// returns only when that failed, including when no thread was parked: there
// is no fallback that execs from the calling, possibly confined, thread.
func restartThisImage() error {
	reqs := restartExecRequests.Load()
	if reqs == nil {
		return errNoRestartThread
	}
	done := make(chan error, 1)
	*reqs <- done
	return <-done
}

// restartThreadReady reports whether a restart can be attempted: the
// restart thread was parked at boot.
func restartThreadReady() bool {
	return restartExecRequests.Load() != nil
}
