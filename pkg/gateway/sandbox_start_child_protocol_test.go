// Issue #2357 shared child-process protocol for the sandbox tests.
//
// Deliberately NOT linux-tagged: the tests that must run their applySandbox
// call in a child process of their own (the secret-set log tests, whose
// enforcing calls install the process-wide seccomp filter — see
// sandbox_apply_secret_log_test.go) compile on every platform, so the
// re-exec protocol they use must compile on every platform too. The linux
// sandbox start rows use the same protocol.
package gateway

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"
)

// Child-process exit codes shared by every sandbox test that re-execs
// itself: 0 met the expectation; 1 a spec violation (the test's own
// message names it); 2 an environment error (the instrument cannot judge);
// 77 the kernel lacks the required feature (NOT RUN); 90 the instrument
// itself could not judge the filesystem (NOT RUN).
const (
	omni2357ExitOK         = 0
	omni2357ExitViolation  = 1
	omni2357ExitEnv        = 2
	omni2357ExitNotRun     = 77
	omni2357ExitInstrument = 90
)

// omni2357RunChild re-execs the test binary for this one test with envVar
// set, and returns the child's exit code and combined output. The child
// branch is the same test function checking its env at the top.
func omni2357RunChild(t *testing.T, envVar, value string, extraEnv ...string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), envVar+"="+value)
	cmd.Env = append(cmd.Env, extraEnv...)
	out, err := cmd.CombinedOutput()
	code := omni2357ExitOK
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("child failed to run: %v\n%s", err, out)
		}
		code = exitErr.ExitCode()
	}
	if ctx.Err() != nil {
		t.Fatalf("child exceeded the 180s hard timeout; exit %d:\n%s", code, out)
	}
	return code, string(out)
}

// omni2357ParentVerdict maps the child protocol onto the parent's verdict.
func omni2357ParentVerdict(t *testing.T, code int, out string) {
	t.Helper()
	switch code {
	case omni2357ExitOK:
		t.Logf("child met the expectation:\n%s", out)
	case omni2357ExitNotRun:
		t.Fatalf("NOT RUN — the child reports a kernel without the required feature:\n%s", out)
	case omni2357ExitInstrument:
		t.Fatalf("NOT RUN — the unnamed-temp-file instrument could not judge this filesystem:\n%s", out)
	default:
		t.Fatalf("child exited %d (0 expected):\n%s", code, out)
	}
}
