//go:build linux

// Issue #2357: a plain child and a shell child are both refused a system
// call the filter blocks, after the real start step.
//
// The probe call is ptrace(2) with PTRACE_ATTACH aimed at a process id that
// cannot exist (above the kernel's largest possible pid_max), so the call
// can never succeed and can never stop or trace anything — a
// TRACEME-shaped probe would succeed on an unfiltered process and leave
// the caller traceable by its parent, which a group-stop can then hang.
// The kernel answers a call like this one with its own error before any
// permission check, so the answer is the same for root and for an
// ordinary user:
//
//   - without the filter: ESRCH (no such process) — what the control leg
//     requires, so a probe that never reached the kernel can never read as
//     enforcement;
//   - with the filter (enforce mode refuses listed calls with EPERM): EPERM
//     — what both children require, so the only state change that can turn
//     ESRCH into EPERM is the start step's filter.
//
// "Plain child" is a plain exec.Cmd Start from the process after the start
// step — deliberately not the StartLocked path. "Shell child" goes through
// sandbox.Run (the shell path) with the turn's own kernel policy.
//
// Grandchild exit codes for the probe: 0 ESRCH (kernel answered, no filter),
// 3 EPERM (the filter refused it), 2 any other errno (environment error —
// not attributable). The shared child protocol wraps these: 1 spec
// violation, 77 kernel sandbox unavailable (NOT RUN), 90 instrument.
//
// Expected values: the issue (both children refused a blocked call, with
// the refusal attributable to the filter and to nothing else); ESRCH and
// EPERM semantics come from ptrace(2), not from this codebase.

package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"golang.org/x/sys/unix"
)

const (
	omni2357SyscallChildEnv      = "OMNIPUS_2357_SYSCALL_CHILD"
	omni2357SyscallGrandchildEnv = "OMNIPUS_2357_SYSCALL_GRANDCHILD"

	// omni2357PtraceAttach is PTRACE_ATTACH (16 in linux/ptrace.h): attach
	// to the process with the given id. Combined with an impossible id the
	// call cannot succeed and has no side effect on any process.
	omni2357PtraceAttach = 16

	// omni2357ImpossiblePID is above the largest pid_max the kernel accepts
	// (4194304), so no process with this id can exist; the kernel answers
	// ESRCH before any permission check, identically for root and for an
	// ordinary user.
	omni2357ImpossiblePID = 0x40000000

	// omni2357GrandchildEPERM is the grandchild's exit code for "the probe
	// call was refused with EPERM (the filter)".
	omni2357GrandchildEPERM = 3

	// omni2357GrandchildESRCH is the grandchild's exit code for "the kernel
	// answered the probe itself with ESRCH — no filter in the way".
	omni2357GrandchildESRCH = 0
)

// TestGatewaySandboxStartChildrenRefuseBlockedSyscall runs the real start
// step in a child process, then starts a plain child and a shell child and
// requires both to be refused the probe call with EPERM. On the base the
// seccomp filter covers every thread already (TSYNC), so the row is green
// today and must stay green after the fix — it guards the protection the
// change must not lose.
func TestGatewaySandboxStartChildrenRefuseBlockedSyscall(t *testing.T) {
	if os.Getenv(omni2357SyscallGrandchildEnv) == "1" {
		runBlockedSyscallGrandchild()
		return // unreachable — the grandchild ends in os.Exit
	}
	if os.Getenv(omni2357SyscallChildEnv) == "1" {
		runBlockedSyscallChild(t.Name())
		return // unreachable — the child ends in os.Exit
	}
	if sandbox.ProbeLandlockABI() <= 0 {
		t.Fatalf("NOT RUN: this kernel has no Landlock (ABI v%d); the row is not judged and never reads as green",
			sandbox.ProbeLandlockABI())
	}
	code, out := omni2357RunChild(t, omni2357SyscallChildEnv, "1", omni2357ChildEnvFixture(omni2357PrepareFixture(t))...)
	omni2357ParentVerdict(t, code, out)
}

// runBlockedSyscallGrandchild is the innermost probe: attempt the blocked
// call and report the outcome as an exit code. It runs inside a process the
// parent has either left unfiltered (control) or started after the start
// step (plain and shell legs).
func runBlockedSyscallGrandchild() {
	_, _, errno := unix.RawSyscall(unix.SYS_PTRACE, omni2357PtraceAttach, omni2357ImpossiblePID, 0)
	switch errno {
	case unix.ESRCH:
		fmt.Fprintln(os.Stderr, "GRANDCHILD: ptrace(PTRACE_ATTACH, impossible pid) answered ESRCH by the kernel (no filter)")
		os.Exit(omni2357GrandchildESRCH)
	case unix.EPERM:
		fmt.Fprintln(os.Stderr, "GRANDCHILD: ptrace(PTRACE_ATTACH, impossible pid) refused with EPERM (filter)")
		os.Exit(omni2357GrandchildEPERM)
	default:
		fmt.Fprintf(os.Stderr, "GRANDCHILD: probe call failed with unexpected errno %v — not attributable to the filter\n", errno)
		os.Exit(omni2357ExitEnv)
	}
}

// runBlockedSyscallChild is the child: control probe answered ESRCH
// unfiltered, then the real start step, then the two EPERM refusals.
func runBlockedSyscallChild(testName string) {
	omni2357RequireLandlock()
	home, project, outside := omni2357ChildDirsFromEnv()

	grandchildEnv := append(os.Environ(), omni2357SyscallGrandchildEnv+"=1")
	grandchildArgs := []string{os.Args[0], "-test.run=^" + testName + "$", "-test.count=1"}

	// Control: before any rules exist, the kernel itself must answer the
	// probe with ESRCH in a plain child. If it answers anything else, the
	// instrument cannot attribute anything.
	if code, gout := startPlainGrandchild(grandchildArgs, grandchildEnv); code != omni2357GrandchildESRCH {
		fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN: the kernel did not answer the probe with ESRCH without the filter (exit %d); the refusal below proves nothing:\n%s\n", code, gout)
		os.Exit(omni2357ExitInstrument)
	}

	if restricted, perr := omni2357ProbeThreadRestricted(outside); perr != nil || restricted {
		fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN before the start: restricted=%v err=%v\n", restricted, perr)
		os.Exit(omni2357ExitInstrument)
	}
	if err := omni2357ApplySandbox("enforce", home); err != nil {
		fmt.Fprintf(os.Stderr, "START FAILED on a capable kernel: %v\n", err)
		os.Exit(omni2357ExitViolation)
	}

	// Plain child after the start step: plain exec.Cmd Start, deliberately
	// not the StartLocked path.
	if code, gout := startPlainGrandchild(grandchildArgs, grandchildEnv); code != omni2357GrandchildEPERM {
		fmt.Fprintf(os.Stderr, "SPEC VIOLATION: the plain child was not refused the blocked call (exit %d, want %d); grandchild output:\n%s\n",
			code, omni2357GrandchildEPERM, gout)
		os.Exit(omni2357ExitViolation)
	}

	// Shell child after the start step: the shell path (sandbox.Run) with
	// the turn's own kernel policy.
	if code, gout, err := runShellGrandchild(grandchildArgs, grandchildEnv, home, project); err != nil {
		fmt.Fprintf(os.Stderr, "START FAILED: the shell child could not be started through sandbox.Run: %v\n", err)
		os.Exit(omni2357ExitViolation)
	} else if code != omni2357GrandchildEPERM {
		fmt.Fprintf(os.Stderr, "SPEC VIOLATION: the shell child was not refused the blocked call (exit %d, want %d); grandchild output:\n%s\n",
			code, omni2357GrandchildEPERM, gout)
		os.Exit(omni2357ExitViolation)
	}

	fmt.Fprintln(os.Stderr, "plain child and shell child are both refused the blocked call after the start step")
	os.Exit(omni2357ExitOK)
}

// startPlainGrandchild starts the probe binary with a plain exec.Cmd Start
// (never StartLocked) and returns the grandchild's exit code with its
// output, so a verdict always names the grandchild's own reason.
func startPlainGrandchild(args []string, env []string) (int, string) {
	cmd := exec.Command(args[0], args[1:]...) // #nosec G204 -- intentional test-binary self-exec, the established #2357 child protocol
	cmd.Env = env
	var buf bytes.Buffer // attached before Start
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "environment error: plain child start: %v\n", err)
		os.Exit(omni2357ExitEnv)
	}
	if err := cmd.Wait(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode(), buf.String()
		}
		fmt.Fprintf(os.Stderr, "environment error: plain child wait: %v\n", err)
		os.Exit(omni2357ExitEnv)
	}
	return omni2357ExitOK, buf.String()
}

// runShellGrandchild starts the probe binary through the shell path
// (sandbox.Run) with the turn's own kernel policy and returns the
// grandchild's exit code with its output.
func runShellGrandchild(args []string, env []string, home, project string) (int, string, error) {
	work := filepath.Join(home, "workspaces", "w1", "work")
	agentHome := filepath.Join(home, "agents", "self")
	for _, d := range []string{work, agentHome} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			fmt.Fprintf(os.Stderr, "environment error: fixture dir %s: %v\n", d, err)
			os.Exit(omni2357ExitEnv)
		}
	}

	// The grandchild is this test binary, and a test binary's TestMain runs
	// before any test code: it creates an isolated home under $TMPDIR. The
	// turn's kernel policy grants the workspace tree, not /tmp, so the shell
	// grandchild's TMPDIR must name a granted directory — otherwise it dies
	// in TestMain with "mkdir /tmp/…: permission denied" before it ever
	// reaches the probe. The plain child keeps the untouched env on
	// purpose: it inherits the start's own domain, where /tmp is granted.
	shellEnv := append(append([]string{}, env...), "TMPDIR="+work)

	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen})
	authored, err := fspolicy.EffectiveFSPolicy(context.Background(), agentHome, work, true, home, "self", "w1")
	if err != nil {
		fmt.Fprintf(os.Stderr, "environment error: turn policy: %v\n", err)
		os.Exit(omni2357ExitEnv)
	}
	kernelPolicy, err := sandbox.KernelPolicyForTurn(authored)
	if err != nil {
		fmt.Fprintf(os.Stderr, "environment error: kernel policy for turn: %v\n", err)
		os.Exit(omni2357ExitEnv)
	}

	res, err := sandbox.Run(context.Background(), args, shellEnv, sandbox.Limits{
		WorkspaceDir:   project,
		TimeoutSeconds: 30,
		KernelPolicy:   kernelPolicy,
	})
	if err != nil {
		return 0, "", err
	}
	return res.ExitCode, string(res.Stdout) + string(res.Stderr), nil
}
