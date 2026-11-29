// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// restart_exec_thread.go — the OS thread the self-restart re-execs from
// (Settings redesign #1519, S-14).
//
// Why: Landlock confinement belongs to an OS thread and survives execve; it
// can never be dropped. The boot sandbox apply restricts the thread it pins
// and returns it to Go's thread pool, and threads Go later clones from it
// inherit the same domain. syscall.Exec runs on whatever thread the restart
// goroutine happens to be on, so under --sandbox=enforce the re-exec'd
// gateway sometimes started inside the OLD process's boot domain. Measured
// (tester lane 16:42:48Z and 17:09:48Z, repro run 4 under strace): the new
// image then could not open OMNIPUS_LOG_FILE (outside OMNIPUS_HOME, not in
// the boot policy), panicked into logs/gateway_panic.log and exited 1 within
// a second, leaving no line in the gateway's own log and no gateway.
//
// The fix: before the sandbox is applied, one goroutine locks itself to its
// (still unconfined) OS thread and parks there for the life of the process.
// That thread runs nothing else, so it never gains a Landlock domain, and the
// restart re-execs from it: the new process starts with the same confinement
// as a fresh start and applies its own sandbox at boot. The seccomp filter is
// installed process-wide (TSYNC) and still covers this thread.

import (
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
)

type restartExecRequest struct {
	exe  string
	argv []string
	env  []string
	done chan error
}

var (
	restartExecOnce     sync.Once
	restartExecRequests atomic.Pointer[chan restartExecRequest]
)

// startRestartExecThread parks the restart thread. It must run before
// applySandbox; later calls do nothing. It returns once the goroutine holds
// its thread.
func startRestartExecThread() {
	restartExecOnce.Do(func() {
		reqs := make(chan restartExecRequest)
		ready := make(chan struct{})
		go func() {
			// Never unlocked: this thread only ever runs the restart exec.
			runtime.LockOSThread()
			close(ready)
			for req := range reqs {
				// Exec returns only on failure; on success this process
				// image is gone.
				req.done <- syscall.Exec(req.exe, req.argv, req.env)
			}
		}()
		<-ready
		restartExecRequests.Store(&reqs)
	})
}

// execFromRestartThread re-execs exe from the parked thread, or from the
// calling thread when none was started (a process that never ran the boot
// sequence, such as a test). It returns only when the exec failed.
func execFromRestartThread(exe string, argv, env []string) error {
	reqs := restartExecRequests.Load()
	if reqs == nil {
		return syscall.Exec(exe, argv, env)
	}
	done := make(chan error, 1)
	*reqs <- restartExecRequest{exe: exe, argv: argv, env: env, done: done}
	return <-done
}
