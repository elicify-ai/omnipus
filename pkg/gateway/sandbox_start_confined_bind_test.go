//go:build linux

// Issue #2357 — two further legs of the start-rule claim:
//
//  1. The confined model. The other tests run the shipped default — "open",
//     seeded for every install in pkg/config/defaults.go — while an operator
//     who sets filesystem_model: "confined" explicitly gets a tighter rule
//     set, and the claim must hold there too: after the start step, the
//     thread it ran on is free of the rules. The leg expects ONLY that, and
//     only what holds without a sandbox start: the unnamed-temp-file probe
//     (the same write probe the open-model tests use, in a folder outside
//     every rule) must succeed before the start, when the process carries
//     no rules yet, and after the start on the same thread. It asserts
//     nothing about writes or ports inside the tree, which confined may
//     legitimately restrict, and demands no access beyond the issue.
//
//  2. The bind probe. The write probe judges the filesystem half of the
//     start rules; this leg judges the network half: after the start step,
//     an ordinary working thread must still be able to open a listening TCP
//     port outside the start rules (53/80/443, the shipped dev-server range,
//     the gateway port). The seccomp filter does not block bind(2) — its
//     list is privilege-escalation syscalls only — so a refusal here can
//     only come from the Landlock network rules: the same start rules
//     staying on a working thread that the write probe sees, just through
//     another syscall. Fixed order like the write probe: the first bind
//     runs on the thread the start step ran on, while the test goroutine
//     still holds it; eight more binds run in parallel from fresh
//     goroutines so rules that carry over into the pool are caught by
//     ordinary work too.
//
// Expected values: the issue ("no working thread carries the start rules",
// proved in a folder outside every rule); the port-list shape follows
// pkg/config/validator.go::applyDefaults plus the gateway's own port;
// the model defaults and the confined override are documented in
// pkg/config/defaults.go. Nothing was read off the implementation.

package gateway

import (
	"fmt"
	"os"
	"runtime"
	"sync"
	"syscall"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

const (
	omni2357ConfinedChildEnv = "OMNIPUS_2357_CONFINED_CHILD"
	omni2357BindChildEnv     = "OMNIPUS_2357_BIND_CHILD"
	omni2357BindParallel     = 8
)

// TestGatewaySandboxStartConfinedModelLeavesNoRestrictedWorkingThread runs
// the real start step with filesystem_model confined (the operator override
// posture) and judges the start thread with the same unnamed-temp-file
// write probe as the open-model test, before and after, in fixed order:
// after the start step no working thread carries the start rules, whichever
// model the operator chose. On the unfixed code the start thread is handed
// back carrying them and this test fails.
func TestGatewaySandboxStartConfinedModelLeavesNoRestrictedWorkingThread(t *testing.T) {
	if os.Getenv(omni2357ConfinedChildEnv) == "1" {
		runConfinedChild()
		return // unreachable — the child ends in os.Exit
	}
	code, out := omni2357RunChild(t, omni2357ConfinedChildEnv, "1", omni2357ChildEnvFixture(omni2357PrepareFixture(t))...)
	omni2357ParentVerdict(t, code, out)
}

// TestGatewaySandboxStartBindOutsideRulesWorksOnWorkingThreads runs the real
// start step and then opens a listening TCP port outside the start rules —
// once on the thread the start ran on (fixed order), then in parallel from
// ordinary goroutines: binds outside the start rules work from working
// threads after the start step. On the unfixed code the start thread still
// carries the network rules and this test fails. Needs Landlock ABI v4+
// (network rules): without it the test is NOT RUN with a clear reason,
// never a silent pass.
func TestGatewaySandboxStartBindOutsideRulesWorksOnWorkingThreads(t *testing.T) {
	if os.Getenv(omni2357BindChildEnv) == "1" {
		runBindChild()
		return // unreachable — the child ends in os.Exit
	}
	if sandbox.ProbeLandlockABI() < 4 {
		t.Fatalf("NOT RUN: Landlock ABI v%d < v4 — no network rules on this kernel; the row is not judged and never reads as green",
			sandbox.ProbeLandlockABI())
	}
	code, out := omni2357RunChild(t, omni2357BindChildEnv, "1", omni2357ChildEnvFixture(omni2357PrepareFixture(t))...)
	omni2357ParentVerdict(t, code, out)
}

func runConfinedChild() {
	omni2357RequireLandlock()
	home, _, outside := omni2357ChildDirsFromEnv()

	done := make(chan int, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		// Before the start the process carries no rules: the write probe
		// must succeed. This is the whole promise of the leg.
		if restricted, perr := omni2357ProbeThreadRestricted(outside); perr != nil || restricted {
			fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN before the start: restricted=%v err=%v\n", restricted, perr)
			done <- omni2357ExitInstrument
			return
		}
		if err := omni2357ApplySandboxFor(sandbox.FilesystemModelConfined, "enforce", home); err != nil {
			fmt.Fprintf(os.Stderr, "START FAILED on a capable kernel: %v\n", err)
			done <- omni2357ExitViolation
			return
		}

		// Fixed-order leg: judged on the thread the start step ran on,
		// while this goroutine still holds it.
		restricted, perr := omni2357ProbeThreadRestricted(outside)
		if perr != nil {
			fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN after the start: %v\n", perr)
			done <- omni2357ExitInstrument
			return
		}
		if restricted {
			fmt.Fprintln(os.Stderr, "SPEC VIOLATION: the thread the confined-model start step ran on still carries the start rules — it was handed back for ordinary work")
			done <- omni2357ExitViolation
			return
		}
		fmt.Fprintln(os.Stderr, "confined-model start leaves the start thread free of the rules")
		done <- omni2357ExitOK
	}()
	os.Exit(<-done)
}

// omni2357RawTCPBindLoopback issues bind(2) on a fresh plain TCP socket
// bound to 127.0.0.1:port and closes it again; port 0 lets the kernel
// choose, and the granted port comes back. net.Listen may use another
// protocol than the one the rules cover, so a judged bind goes through the
// system call. Socket, address-read and close failures are environment
// errors and stop with their own exit code; only the bind result returns.
func omni2357RawTCPBindLoopback(port int) (granted int, err error) {
	fd, serr := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if serr != nil {
		fmt.Fprintf(os.Stderr, "environment error: probe socket: %v\n", serr)
		os.Exit(omni2357ExitEnv)
	}
	if berr := syscall.Bind(fd, &syscall.SockaddrInet4{Port: port, Addr: [4]byte{127, 0, 0, 1}}); berr != nil {
		_ = syscall.Close(fd)
		return 0, berr
	}
	sa, gerr := syscall.Getsockname(fd)
	if gerr != nil {
		_ = syscall.Close(fd)
		fmt.Fprintf(os.Stderr, "environment error: probe getsockname: %v\n", gerr)
		os.Exit(omni2357ExitEnv)
	}
	ipv4, aok := sa.(*syscall.SockaddrInet4)
	if !aok {
		_ = syscall.Close(fd)
		fmt.Fprintf(os.Stderr, "environment error: the probe address is not an IPv4 socket address\n")
		os.Exit(omni2357ExitEnv)
	}
	if cerr := syscall.Close(fd); cerr != nil {
		fmt.Fprintf(os.Stderr, "environment error: probe close: %v\n", cerr)
		os.Exit(omni2357ExitEnv)
	}
	return ipv4.Port, nil
}

// omni2357BindUnlistedOnce probes one bind on an ephemeral port and closes
// it again, returning the granted port. The caller checks the grant
// against the start rules: the ephemeral range is disjoint from 53/80/443
// and the dev-server range, so a grant proves the thread is free of the
// network rules.
func omni2357BindUnlistedOnce() (int, error) {
	return omni2357RawTCPBindLoopback(0)
}

func runBindChild() {
	if sandbox.ProbeLandlockABI() < 4 {
		fmt.Fprintf(os.Stderr, "NOT RUN: Landlock ABI v%d < v4 — no network rules on this kernel\n", sandbox.ProbeLandlockABI())
		os.Exit(omni2357ExitNotRun)
	}
	home, _, outside := omni2357ChildDirsFromEnv()

	done := make(chan int, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		if restricted, perr := omni2357ProbeThreadRestricted(outside); perr != nil || restricted {
			fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN before the start: restricted=%v err=%v\n", restricted, perr)
			done <- omni2357ExitInstrument
			return
		}
		if err := omni2357ApplySandbox("enforce", home); err != nil {
			fmt.Fprintf(os.Stderr, "START FAILED on a capable kernel: %v\n", err)
			done <- omni2357ExitViolation
			return
		}

		// Fixed-order leg: the bind runs on the thread the start step ran
		// on. On the unfixed code the refusal must show here as this
		// test's failure.
		port, berr := omni2357BindUnlistedOnce()
		if berr != nil {
			fmt.Fprintf(os.Stderr, "SPEC VIOLATION: a listening port outside the start rules was refused on the start thread after the start step: %v\n", berr)
			done <- omni2357ExitViolation
			return
		}
		if omni2357PortIsListed(port) {
			fmt.Fprintf(os.Stderr, "environment error: the kernel granted port %d, which the start rules allow-list — the probe cannot judge this run\n", port)
			done <- omni2357ExitEnv
			return
		}

		// Ordinary-threads leg: parallel binds from fresh goroutines.
		bindErrs := make(chan error, omni2357BindParallel)
		ports := make(chan int, omni2357BindParallel)
		var wg sync.WaitGroup
		for i := 0; i < omni2357BindParallel; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				p, e := omni2357BindUnlistedOnce()
				bindErrs <- e
				ports <- p
			}()
		}
		wg.Wait()
		close(bindErrs)
		close(ports)
		for berr := range bindErrs {
			if berr != nil {
				fmt.Fprintf(os.Stderr, "SPEC VIOLATION: a parallel listening port outside the start rules was refused after the start step: %v\n", berr)
				done <- omni2357ExitViolation
				return
			}
		}
		for p := range ports {
			if omni2357PortIsListed(p) {
				fmt.Fprintf(os.Stderr, "environment error: a parallel bind was granted port %d, which the start rules allow-list\n", p)
				done <- omni2357ExitEnv
				return
			}
		}
		fmt.Fprintf(os.Stderr, "listening ports outside the start rules open from working threads after the start step\n")
		done <- omni2357ExitOK
	}()
	os.Exit(<-done)
}
