//go:build linux

// #2338: start-up protection of the main process.
//
// Requirement: the main process applies its start-up protection
// (pkg/sandbox/self_hardening_linux.go::HardenGatewaySelf, PR_SET_DUMPABLE=0)
// in every sandbox mode on Linux, including mode off and a kernel without
// support (the fallback backend).
//
// Expected values come from that requirement, not from the code under test:
// after applySandbox the process state read with prctl(PR_GET_DUMPABLE) is 0
// in all three modes, and 1 in a child that never calls applySandbox. The
// result fields in the three modes are pinned to the values the result
// contract states today, because the change must not alter them. A failure
// of the protection step is logged as a warning and does not stop the start.

package gateway

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

const (
	startupProtection2338ChildEnv   = "OMNIPUS_2338_PROTECTION_CHILD"
	startupProtection2338CaseEnv    = "OMNIPUS_2338_PROTECTION_CASE"
	startupProtection2338FailureEnv = "OMNIPUS_2338_PROTECTION_FAILURE_CHILD"
	startupProtection2338DenySetEnv = "OMNIPUS_2338_PROTECTION_DENY_SET_ENV"
)

const (
	startupProtection2338CaseOff        = "mode_off"
	startupProtection2338CaseEnforce    = "enforce_fallback_backend"
	startupProtection2338CasePermissive = "permissive_fallback_backend"
	startupProtection2338CaseControl    = "control_without_apply_sandbox"
)

// init installs a filter for the protection-failure row only. The filter
// refuses prctl(PR_SET_DUMPABLE, ...) with EPERM, so the protection step fails
// while every other call keeps working. It is installed before the test
// framework or the test body can start any other thread, and applies to every
// thread of this child process.
func init() {
	if os.Getenv(startupProtection2338DenySetEnv) != "1" {
		return
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		fmt.Fprintf(os.Stderr, "startup-protection fixture: PR_SET_NO_NEW_PRIVS: %v\n", err)
		os.Exit(96)
	}
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: uint32(unix.SYS_PRCTL), Jt: 0, Jf: 3},
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 16},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: uint32(unix.PR_SET_DUMPABLE), Jt: 0, Jf: 1},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	prog := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if _, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&prog))); errno != 0 {
		fmt.Fprintf(os.Stderr, "startup-protection fixture: seccomp filter: %v\n", errno)
		os.Exit(97)
	}
}

func startupProtection2338Dumpable(t *testing.T) int {
	t.Helper()
	value, _, errno := unix.RawSyscall6(unix.SYS_PRCTL, unix.PR_GET_DUMPABLE, 0, 0, 0, 0, 0)
	if errno != 0 {
		t.Fatalf("prctl(PR_GET_DUMPABLE): %v", errno)
	}
	return int(value)
}

func startupProtection2338ParseDumpable(out string) (int, bool) {
	const prefix = "STARTUP_PROTECTION_DUMPABLE="
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, prefix) {
			var value int
			if _, scanErr := fmt.Sscanf(strings.TrimPrefix(line, prefix), "%d", &value); scanErr == nil {
				return value, true
			}
		}
	}
	return 0, false
}

func startupProtection2338FindLine(out, prefix string) (string, bool) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, prefix) {
			return line, true
		}
	}
	return "", false
}

func startupProtection2338Options(t *testing.T, caseName string) SandboxApplyOptions {
	t.Helper()
	cfg := &config.Config{}
	switch caseName {
	case startupProtection2338CaseOff:
		cfg.Sandbox.Mode = "off"
	case startupProtection2338CaseEnforce:
		cfg.Sandbox.Mode = "enforce"
	case startupProtection2338CasePermissive:
		cfg.Sandbox.Mode = "permissive"
	default:
		t.Fatalf("unknown child case %q", caseName)
	}
	stderr, err := os.CreateTemp(t.TempDir(), "stderr-*.log")
	if err != nil {
		t.Fatalf("create temp stderr: %v", err)
	}
	t.Cleanup(func() { _ = stderr.Close() })
	return SandboxApplyOptions{
		Cfg:      cfg,
		HomePath: t.TempDir(),
		Backend:  sandbox.NewFallbackBackend(),
		GetEnv:   func(string) string { return "" },
		Stderr:   stderr,
	}
}

// TestStartupProtection2338_AppliesInEverySandboxMode shows that applySandbox
// leaves the process state protected in mode off and with the fallback
// backend in enforce and permissive, while a child that never calls
// applySandbox keeps the ordinary state (1). Each row runs in a child process
// of the test program so this test process is not changed.
func TestStartupProtection2338_AppliesInEverySandboxMode(t *testing.T) {
	if os.Getenv(startupProtection2338ChildEnv) == "1" {
		caseName := os.Getenv(startupProtection2338CaseEnv)
		if caseName != startupProtection2338CaseControl {
			opts := startupProtection2338Options(t, caseName)
			if _, applyErr := applySandbox(opts); applyErr != nil {
				t.Fatalf("applySandbox in case %q returned an error: %v", caseName, applyErr)
			}
		}
		fmt.Fprintf(os.Stderr, "STARTUP_PROTECTION_DUMPABLE=%d\n", startupProtection2338Dumpable(t))
		return
	}

	cases := []struct {
		name string
		want int
	}{
		{startupProtection2338CaseOff, 0},
		{startupProtection2338CaseEnforce, 0},
		{startupProtection2338CasePermissive, 0},
		{startupProtection2338CaseControl, 1},
	}
	parent := t
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out := omni2357RunChild(parent, startupProtection2338ChildEnv, "1",
				startupProtection2338CaseEnv+"="+tc.name)
			if code != omni2357ExitOK {
				t.Fatalf("child for %s exited %d (want 0):\n%s", tc.name, code, out)
			}
			got, ok := startupProtection2338ParseDumpable(out)
			if !ok {
				t.Fatalf("child for %s printed no process state:\n%s", tc.name, out)
			}
			if got != tc.want {
				t.Fatalf("PR_GET_DUMPABLE after applySandbox in %s = %d, want %d: the start-up protection must hold in every sandbox mode",
					tc.name, got, tc.want)
			}
		})
	}
}

// TestStartupProtection2338_ResultFieldsUnchangedInEveryMode pins the result
// fields named in the requirement (mode, backend name, notes, DisabledBy) to
// the values the result contract states today in mode off, enforce with the
// fallback backend and permissive with the fallback backend.
func TestStartupProtection2338_ResultFieldsUnchangedInEveryMode(t *testing.T) {
	if os.Getenv(startupProtection2338ChildEnv) == "1" {
		caseName := os.Getenv(startupProtection2338CaseEnv)
		opts := startupProtection2338Options(t, caseName)
		result, applyErr := applySandbox(opts)
		if applyErr != nil {
			t.Fatalf("applySandbox in case %q returned an error: %v", caseName, applyErr)
		}
		if result == nil {
			t.Fatal("applySandbox returned a nil result")
		}
		fmt.Fprintf(os.Stderr, "STARTUP_PROTECTION_RESULT mode=%s backend=%s disabled_by=%q notes=%q\n",
			result.Mode, result.BackendName, result.DisabledBy, strings.Join(result.ApplyState.ExtraNotes, "|"))
		return
	}

	const degradedNote = "kernel does not support Landlock; falling back to application-level enforcement"
	cases := []struct {
		name string
		want string
	}{
		{startupProtection2338CaseOff,
			`STARTUP_PROTECTION_RESULT mode=off backend=fallback disabled_by="config" notes=""`},
		{startupProtection2338CaseEnforce,
			`STARTUP_PROTECTION_RESULT mode=enforce backend=fallback disabled_by="" notes="` + degradedNote + `"`},
		{startupProtection2338CasePermissive,
			`STARTUP_PROTECTION_RESULT mode=permissive backend=fallback disabled_by="" notes="` + degradedNote + `"`},
	}
	parent := t
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out := omni2357RunChild(parent, startupProtection2338ChildEnv, "1",
				startupProtection2338CaseEnv+"="+tc.name)
			if code != omni2357ExitOK {
				t.Fatalf("child for %s exited %d (want 0):\n%s", tc.name, code, out)
			}
			line, ok := startupProtection2338FindLine(out, "STARTUP_PROTECTION_RESULT ")
			if !ok {
				t.Fatalf("child for %s printed no result line:\n%s", tc.name, out)
			}
			if line != tc.want {
				t.Fatalf("result fields changed in %s:\n got: %s\nwant: %s", tc.name, line, tc.want)
			}
		})
	}
}

// TestStartupProtection2338_FailureWarnsAndStartContinues shows that a failed
// protection step is logged as a warning and does not stop the start: the
// child's environment refuses prctl(PR_SET_DUMPABLE, ...) with EPERM, and
// applySandbox still returns no error with its result.
func TestStartupProtection2338_FailureWarnsAndStartContinues(t *testing.T) {
	if os.Getenv(startupProtection2338FailureEnv) == "1" {
		entries := captureSlogJSONLines(t)

		prevBase, prevOK := sandbox.RegisteredTurnPolicyBase()
		t.Cleanup(func() {
			if prevOK {
				sandbox.RegisterTurnPolicyBase(&prevBase)
			} else {
				sandbox.RegisterTurnPolicyBase(nil)
			}
		})

		cfg := &config.Config{}
		cfg.Sandbox.Mode = "enforce"
		stderr, err := os.CreateTemp(t.TempDir(), "stderr-*.log")
		if err != nil {
			t.Fatalf("create temp stderr: %v", err)
		}
		t.Cleanup(func() { _ = stderr.Close() })

		result, applyErr := applySandbox(SandboxApplyOptions{
			Cfg:      cfg,
			HomePath: t.TempDir(),
			Backend:  &fakeLinuxBackend{},
			GetEnv:   func(string) string { return "" },
			Stderr:   stderr,
		})
		if applyErr != nil {
			t.Fatalf("a protection failure stopped the start: applySandbox returned %v", applyErr)
		}
		if result == nil {
			t.Fatal("applySandbox returned a nil result after a protection failure")
		}
		if result.Mode != sandbox.ModeEnforce {
			t.Errorf("result.Mode = %q, want %q after a protection failure", result.Mode, sandbox.ModeEnforce)
		}
		captured := entries()
		warning := findEvent(captured, "sandbox.harden_gateway_self_failed")
		if warning == nil {
			t.Fatalf("expected warning sandbox.harden_gateway_self_failed; captured events: %v", captured)
		}
		if warning["error"] == nil {
			t.Errorf("warning carries no error field: %v", warning)
		}
		if warning["level"] != "WARN" {
			t.Errorf("warning sandbox.harden_gateway_self_failed level = %v, want WARN: %v", warning["level"], warning)
		}
		return
	}

	code, out := omni2357RunChild(t, startupProtection2338FailureEnv, "1",
		startupProtection2338DenySetEnv+"=1")
	omni2357ParentVerdict(t, code, out)
}
