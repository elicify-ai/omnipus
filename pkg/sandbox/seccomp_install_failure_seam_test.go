//go:build linux

// Issue #2357: the seccomp step reports a failure as a failure, never as
// installed.
//
// SEAM FILE: this file replaces the package variable `loadSeccompFilter`
// (the seam the fix provides around the seccomp(2) call) to force failures.
// It only compiles together with that seam, which is why it is kept apart
// from the rest of the #2357 tests. Its own failability proof is a break of
// the seam's contract: remove the check of the syscall's first return
// value and the TSYNC case below passes although it must fail (the kernel
// reports that failure as a thread id in the first return value with errno
// 0, which a return-value check is the only way to see).
//
// The three children keep the real install out of the test process (the
// filter is process-wide state): "real" installs for true and must succeed —
// the control that proves the instrument; "fake-unsynced" and "fake-errno"
// force the two failure shapes and must both be reported as errors, with
// the installed latch staying off so the next boot retries instead of
// skipping.
//
// Expected values: the issue (install reports a failure as a failure, never
// as installed) and the kernel's TSYNC semantics (the failure surfaces
// through the first return value, not errno). The failure shapes are forced
// at the seam, not derived from the implementation.

package sandbox

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"

	"golang.org/x/sys/unix"
)

const omni2357SeccompChildEnv = "OMNIPUS_2357_SECCOMP_CHILD"

// TestSeccompInstall_ReportsFailureAsFailure requires every failure shape of
// the seccomp step to come back as an error with the installed latch off,
// and the real install to succeed (control). On the fixed code all three
// children exit 0; with the return-value check broken the TSYNC shape exits
// 1 and this test fails.
func TestSeccompInstall_ReportsFailureAsFailure(t *testing.T) {
	if kase := os.Getenv(omni2357SeccompChildEnv); kase != "" {
		runSeccompInstallChild(kase)
		return // unreachable — the child ends in os.Exit
	}
	for _, kase := range []string{"real", "fake-unsynced", "fake-errno"} {
		code, out := omni2357RunSeccompChild(t, kase)
		if code != 0 {
			t.Fatalf("seccomp install case %q exited %d (0 expected):\n%s", kase, code, out)
		}
		t.Logf("case %q: failure reported as a failure (or, for the control, the install succeeded):\n%s", kase, out)
	}
}

// omni2357RunSeccompChild re-execs the test binary for one install case.
func omni2357RunSeccompChild(t *testing.T, kase string) (int, string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1", "-test.v") // #nosec G204 -- intentional test-binary self-exec, the established #2357 child protocol
	cmd.Env = append(os.Environ(), omni2357SeccompChildEnv+"="+kase)
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("child failed to run: %v\n%s", err, out)
		}
		code = exitErr.ExitCode()
	}
	return code, string(out)
}

// runSeccompInstallChild installs the filter once under the named case.
func runSeccompInstallChild(kase string) {
	switch kase {
	case "fake-unsynced":
		// The kernel's TSYNC failure shape: the filter installs nowhere and
		// the id of the thread that could not take it comes back in the
		// first return value, with errno 0.
		loadSeccompFilter = func(_ *unix.SockFprog) (uintptr, unix.Errno) { return 4242, 0 }
	case "fake-errno":
		loadSeccompFilter = func(_ *unix.SockFprog) (uintptr, unix.Errno) { return 0, unix.EPERM }
	case "real":
		// No fake: the control. The real install must succeed on a kernel
		// that has seccomp, or this test's instrument is broken.
	default:
		fmt.Fprintf(os.Stderr, "environment error: unknown seccomp case %q\n", kase)
		os.Exit(2)
	}

	err := BuildSeccompProgramWithMode(ModeEnforce).Install()
	latched := processSeccompInstalled.Load()

	if kase == "real" {
		if err != nil {
			fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN: the real install failed on this kernel: %v\n", err)
			os.Exit(1)
		}
		if !latched {
			fmt.Fprintln(os.Stderr, "INSTRUMENT BROKEN: the real install succeeded but the installed latch stayed off")
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "CONTROL: the real install succeeded")
		os.Exit(0)
	}

	if err == nil {
		fmt.Fprintf(os.Stderr, "SPEC VIOLATION: install failure case %q returned no error — the failure was not reported as a failure\n", kase)
		os.Exit(1)
	}
	if latched {
		fmt.Fprintf(os.Stderr, "SPEC VIOLATION: install failure case %q latched the installed state; the next boot would skip the install\n", kase)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "case %q: install failure reported as an error: %v\n", kase, err)
	os.Exit(0)
}
