//go:build linux

// Issue #2357: the start step, in Enforce and in Permissive, as whoever
// invoked the run, as root, and as root without the admin capability; about
// five fresh starts per case, none of them failing, and after every start
// every thread of the process shows the seccomp filter (Seccomp: 2) and
// "no new privileges" (NoNewPrivs: 1), with a Seccomp_filters count one
// higher than before the start — including a thread created after the
// start. The invoking-user row and the confined-model row skip nobody and
// their log lines name the user id they ran as; the two root rows skip
// outside a root run and belong to the root-only step of
// .github/workflows/pr.yml.
//
// Every row names its filesystem model explicitly, hands that name to each
// child, and the child's start line must report the same model back — no
// row runs on a silent default, and the confined-model row runs only under
// "confined".
//
// Every start is a fresh child process (the rules are a one-way ratchet per
// process, so each start needs its own). The root cases skip with a clear
// reason outside a root run — they are meant for the existing root-only
// step of .github/workflows/pr.yml, which requires their PASS lines as
// root. A kernel without the required features is NOT RUN with a clear
// reason, never a silent pass.
//
// Expected values: the issue (about five starts per case, none fails, and
// every thread shows the seccomp filter and no new privileges, per mode
// and per user class, in fresh processes with Landlock and seccomp
// together, the filter count one higher than before). Nothing here was
// read off the implementation.

package gateway

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"golang.org/x/sys/unix"
)

const (
	omni2357MatrixChildEnv = "OMNIPUS_2357_MATRIX_CHILD"
	omni2357MatrixCaseEnv  = "OMNIPUS_2357_MATRIX_CASE"
	omni2357MatrixModeEnv  = "OMNIPUS_2357_MATRIX_MODE"
	omni2357MatrixModelEnv = "OMNIPUS_2357_MATRIX_MODEL"

	omni2357MatrixCaseInvokingUser = "invoking-user"
	omni2357MatrixCaseRoot         = "root"
	omni2357MatrixCaseRootNoCap    = "root-nocaps"

	omni2357StartsPerCase = 5

	// omni2357CapSysAdmin is CAP_SYS_ADMIN (linux/capability.h), the
	// capability a seccomp TSYNC install falls back to when the calling
	// thread lacks "no new privileges".
	omni2357CapSysAdmin = 21
)

// TestGatewaySandboxStartMatrix_EnforcePermissive_AsInvokingUser runs the
// start matrix as whoever invoked it, without skipping anybody: the starts
// do not depend on the user class, and the log line of every start names
// the user id it ran as, so a receipt always shows who ran it. The root
// cases below keep their own rows for the root-only step of
// .github/workflows/pr.yml.
func TestGatewaySandboxStartMatrix_EnforcePermissive_AsInvokingUser(t *testing.T) {
	if os.Getenv(omni2357MatrixChildEnv) == "1" {
		runStartMatrixChild()
		return // unreachable — the child ends in os.Exit
	}
	omni2357RunMatrix(t, omni2357MatrixCaseInvokingUser)
}

// TestGatewaySandboxStartMatrix_EnforcePermissive_AsRoot is the root case.
// Root-only: it skips in every run that is not root and is meant for the
// root-only step of .github/workflows/pr.yml.
func TestGatewaySandboxStartMatrix_EnforcePermissive_AsRoot(t *testing.T) {
	if os.Getenv(omni2357MatrixChildEnv) == "1" {
		runStartMatrixChild()
		return // unreachable — the child ends in os.Exit
	}
	if os.Getuid() != 0 {
		t.Skipf("root-only case: the start matrix as root needs a root run (uid=%d)", os.Getuid())
	}
	omni2357RunMatrix(t, omni2357MatrixCaseRoot)
}

// TestGatewaySandboxStartMatrix_EnforcePermissive_AsRootWithoutCapSysAdmin
// is the root case without the admin capability: the parent pins its OS
// thread, drops CAP_SYS_ADMIN from that thread's sets and bounding set, and
// starts every child from that thread, so each child runs the start step
// without the right on all of its threads; the child verifies the
// precondition before the start. Root-only, same routing as the root case.
func TestGatewaySandboxStartMatrix_EnforcePermissive_AsRootWithoutCapSysAdmin(t *testing.T) {
	if os.Getenv(omni2357MatrixChildEnv) == "1" {
		runStartMatrixChild()
		return // unreachable — the child ends in os.Exit
	}
	if os.Getuid() != 0 {
		t.Skipf("root-only case: the start matrix as root without CAP_SYS_ADMIN needs a root run (uid=%d)", os.Getuid())
	}
	omni2357RunMatrix(t, omni2357MatrixCaseRootNoCap)
}

// TestGatewaySandboxStartMatrix_EnforcePermissive_ConfinedModel is the same
// start matrix under the confined filesystem model — the operator override
// some installs choose deliberately. It runs as whoever invoked it, like
// the invoking-user test, and skips nobody. The starts do not fail and
// every thread shows the filter state, whichever model the operator chose
// and whichever user class ran it.
func TestGatewaySandboxStartMatrix_EnforcePermissive_ConfinedModel(t *testing.T) {
	if os.Getenv(omni2357MatrixChildEnv) == "1" {
		runStartMatrixChild()
		return // unreachable — the child ends in os.Exit
	}
	omni2357RunMatrixModel(t, omni2357MatrixCaseInvokingUser, sandbox.FilesystemModelConfined)
}

// omni2357StartLineRe matches the start line the child prints after every
// matrix start ("START ran with filesystem_model=...").
var omni2357StartLineRe = regexp.MustCompile(`START ran with filesystem_model=(\S+)`)

// omni2357StartedFilesystemModel extracts the filesystem model from the
// child's start line. An empty result means the line is missing, which the
// caller reports as its own instrument failure.
func omni2357StartedFilesystemModel(out string) string {
	m := omni2357StartLineRe.FindStringSubmatch(out)
	if m == nil {
		return ""
	}
	return m[1]
}

// omni2357RunMatrix drives omni2357StartsPerCase fresh starts per mode with
// the shipped default model; none of them may fail.
func omni2357RunMatrix(t *testing.T, kase string) {
	omni2357RunMatrixModel(t, kase, sandbox.FilesystemModelOpen)
}

// omni2357RunMatrixModel is omni2357RunMatrix with the filesystem model the
// test is named for. The model is handed to every child by name, and each
// child's start line is checked against it — on both sides the row runs
// only with the model it asks for.
func omni2357RunMatrixModel(t *testing.T, kase string, model sandbox.FilesystemModel) {
	t.Helper()
	if sandbox.ProbeLandlockABI() <= 0 {
		t.Fatalf("NOT RUN: this kernel has no Landlock (ABI v%d); the matrix is not judged and never reads as green",
			sandbox.ProbeLandlockABI())
	}
	if kase == omni2357MatrixCaseRootNoCap {
		// The drop happens here, in the parent, on the pinned thread that
		// starts every child — capset(2) is per-thread, so a drop inside a
		// child could miss the very thread the start step later runs on.
		if err := omni2357DropCapSysAdminOnLockedThread(); err != nil {
			t.Fatalf("INSTRUMENT BROKEN: CAP_SYS_ADMIN could not be dropped on the locked start thread: %v", err)
		}
	}
	home, project, outside := omni2357PrepareFixture(t)
	for _, mode := range []string{"enforce", "permissive"} {
		childEnv := append([]string{
			omni2357MatrixCaseEnv + "=" + kase,
			omni2357MatrixModeEnv + "=" + mode,
			omni2357MatrixModelEnv + "=" + string(model),
		}, omni2357ChildEnvFixture(home, project, outside)...)
		for start := 1; start <= omni2357StartsPerCase; start++ {
			code, out := omni2357RunChild(t, omni2357MatrixChildEnv, "1", childEnv...)
			if code != omni2357ExitOK {
				t.Fatalf("start %d of case %s/%s exited %d — none of the starts may fail:\n%s",
					start, kase, mode, code, out)
			}
			// The model reaches the child through the environment, so the
			// parent checks the child's own start line against what it
			// asked for: a row whose handed-over name is dropped or
			// changed along the way would judge a different model than
			// its own, and that must be loud, not silent. The line is
			// also logged on success, so a green run names the model it
			// ran.
			started := omni2357StartedFilesystemModel(out)
			if started != string(model) {
				t.Fatalf("INSTRUMENT BROKEN: the parent handed over %s=%q but the start reports filesystem_model=%q — the row judges a model it did not ask for:\n%s",
					omni2357MatrixModelEnv, string(model), started, out)
			}
			t.Logf("start %d of case %s/%s ran with filesystem_model=%s as uid %d", start, kase, mode, started, os.Getuid())
		}
	}
}

// runStartMatrixChild is the child side: one fresh start of the named
// case, mode and filesystem model, then the whole-process thread sweep.
// The model travels in its own environment variable and the child refuses
// to run without it — no matrix row may silently fall back to a default,
// because a row named for one model that runs another judges nothing.
func runStartMatrixChild() {
	omni2357RequireLandlock()
	kase := os.Getenv(omni2357MatrixCaseEnv)
	mode := os.Getenv(omni2357MatrixModeEnv)
	if kase == "" || mode == "" {
		fmt.Fprintln(os.Stderr, "environment error: matrix case or mode missing")
		os.Exit(omni2357ExitEnv)
	}
	rawModel := os.Getenv(omni2357MatrixModelEnv)
	if rawModel == "" {
		fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN: the parent handed over no filesystem model (%s empty) — no matrix row runs on a silent default\n", omni2357MatrixModelEnv)
		os.Exit(omni2357ExitInstrument)
	}
	model, merr := sandbox.ParseFilesystemModel(rawModel, "")
	if merr != nil {
		fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN: %v\n", merr)
		os.Exit(omni2357ExitInstrument)
	}
	home, _, outside := omni2357ChildDirsFromEnv()

	switch kase {
	case omni2357MatrixCaseInvokingUser:
		// This case runs as whoever started it — root or not. The start
		// line below names the user id, so every receipt shows the user
		// class it exercised.
	case omni2357MatrixCaseRoot:
		if os.Getuid() != 0 {
			fmt.Fprintln(os.Stderr, "environment error: the root case was started without root")
			os.Exit(omni2357ExitEnv)
		}
	case omni2357MatrixCaseRootNoCap:
		if os.Getuid() != 0 {
			fmt.Fprintln(os.Stderr, "environment error: the root-without-admin case was started without root")
			os.Exit(omni2357ExitEnv)
		}
		// The parent dropped CAP_SYS_ADMIN on the locked thread that started
		// this child; verify here that the case really runs without it.
		if err := omni2357CheckCapSysAdminAbsent(); err != nil {
			fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN: %v\n", err)
			os.Exit(omni2357ExitInstrument)
		}
	default:
		fmt.Fprintf(os.Stderr, "environment error: unknown matrix case %q\n", kase)
		os.Exit(omni2357ExitEnv)
	}

	done := make(chan int, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		if restricted, perr := omni2357ProbeThreadRestricted(outside); perr != nil || restricted {
			fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN before the start: restricted=%v err=%v\n", restricted, perr)
			done <- omni2357ExitInstrument
			return
		}

		before, err := omni2357ReadStatusField("/proc/self/status", "Seccomp_filters")
		if err != nil {
			fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN: Seccomp_filters before the start: %v\n", err)
			done <- omni2357ExitInstrument
			return
		}
		beforeN, nerr := strconv.Atoi(before)
		if nerr != nil {
			fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN: Seccomp_filters value %q: %v\n", before, nerr)
			done <- omni2357ExitInstrument
			return
		}
		wantFilters := strconv.Itoa(beforeN + 1)

		if aerr := omni2357ApplySandboxFor(model, mode, home); aerr != nil {
			fmt.Fprintf(os.Stderr, "SPEC VIOLATION: the %s start as case %s failed: %v\n", mode, kase, aerr)
			done <- omni2357ExitViolation
			return
		}

		if reason := omni2357SweepThreads(wantFilters); reason != "" {
			fmt.Fprintf(os.Stderr, "SPEC VIOLATION: %s\n", reason)
			done <- omni2357ExitViolation
			return
		}

		// Threads created after the start must show the same state: one
		// fresh locked thread, swept on itself.
		fresh := make(chan string, 1)
		go func() {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			fresh <- omni2357SweepThreads(wantFilters)
		}()
		if reason := <-fresh; reason != "" {
			fmt.Fprintf(os.Stderr, "SPEC VIOLATION (thread created after the start): %s\n", reason)
			done <- omni2357ExitViolation
			return
		}

		fmt.Fprintf(os.Stderr, "%s start as %s: every thread shows Seccomp: 2, NoNewPrivs: 1, Seccomp_filters: %s\n",
			mode, kase, wantFilters)
		done <- omni2357ExitOK
	}()
	os.Exit(<-done)
}

// omni2357SweepThreads checks every thread of the process for the seccomp
// filter and no-new-privileges state and the expected filter count. An empty
// string means every thread holds; otherwise the reason names the thread.
// A thread can end between the directory listing and the read of its status
// file: such a vanished thread is skipped (it says nothing about the
// others). Opening its file then fails with "no such file", reading an
// already opened one with "no such process" (ESRCH). Any other read error
// stays a failure, and a sweep that saw no thread at all fails — an empty
// sweep can never judge the state.
func omni2357SweepThreads(wantFilters string) string {
	entries, err := os.ReadDir("/proc/self/task")
	if err != nil {
		return fmt.Sprintf("thread sweep could not list /proc/self/task: %v", err)
	}
	seen := 0
	for _, e := range entries {
		status := filepath.Join("/proc/self/task", e.Name(), "status")
		vanished := false
		for _, check := range []struct{ field, want string }{
			{"Seccomp", "2"},
			{"NoNewPrivs", "1"},
			{"Seccomp_filters", wantFilters},
		} {
			got, err := omni2357ReadStatusField(status, check.field)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) || errors.Is(err, unix.ESRCH) {
					vanished = true
					break
				}
				return fmt.Sprintf("thread %s: %v", e.Name(), err)
			}
			if got != check.want {
				return fmt.Sprintf("thread %s: %s = %q, want %q", e.Name(), check.field, got, check.want)
			}
		}
		if !vanished {
			seen++
		}
	}
	if seen == 0 {
		return "thread sweep read no thread at all — it judged nothing"
	}
	return ""
}

// omni2357ReadStatusField reads one field from a /proc status file ("Field:
// value" lines).
func omni2357ReadStatusField(path, field string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	prefix := field + ":"
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		return strings.TrimSpace(strings.TrimPrefix(line, prefix)), nil
	}
	return "", fmt.Errorf("field %s not found in %s", field, path)
}

// omni2357DropCapSysAdminOnLockedThread pins the calling goroutine to its OS
// thread and removes CAP_SYS_ADMIN from that thread's capability sets.
// capset(2) is per-thread, so the verification reads that thread's own
// status file (/proc/self/task/<tid>/status), never /proc/self/status,
// which shows the main thread. The thread is deliberately NOT unlocked: a
// thread without the right must not go back to Go's pool to run other
// tests' work — it ends with this goroutine. While the thread still holds
// the right, the drop also removes CAP_SYS_ADMIN from its capability
// bounding set (PR_CAPBSET_DROP itself needs the right, hence the order),
// so no exec can bring the right back in the children. The matrix children
// are started from this same pinned goroutine, so every one of them — and
// every thread it creates — inherits the restricted sets and the case
// really runs as root without the admin capability.
func omni2357DropCapSysAdminOnLockedThread() error {
	runtime.LockOSThread() // never unlocked — see above
	tid := unix.Gettid()
	self := fmt.Sprintf("/proc/self/task/%d/status", tid)
	capEffHex, err := omni2357ReadStatusField(self, "CapEff")
	if err != nil {
		return fmt.Errorf("read CapEff of thread %d: %w", tid, err)
	}
	capEff, err := strconv.ParseUint(capEffHex, 16, 64)
	if err != nil {
		return fmt.Errorf("parse CapEff %q: %w", capEffHex, err)
	}
	if capEff&(1<<omni2357CapSysAdmin) == 0 {
		return fmt.Errorf("CAP_SYS_ADMIN is not in the effective set of thread %d (%s); nothing to drop", tid, capEffHex)
	}
	capPrmHex, err := omni2357ReadStatusField(self, "CapPrm")
	if err != nil {
		return fmt.Errorf("read CapPrm of thread %d: %w", tid, err)
	}
	capPrm, err := strconv.ParseUint(capPrmHex, 16, 64)
	if err != nil {
		return fmt.Errorf("parse CapPrm %q: %w", capPrmHex, err)
	}
	capInhHex, err := omni2357ReadStatusField(self, "CapInh")
	if err != nil {
		return fmt.Errorf("read CapInh of thread %d: %w", tid, err)
	}
	capInh, parseErr := strconv.ParseUint(capInhHex, 16, 64)
	if parseErr != nil {
		return fmt.Errorf("parse CapInh %q: %w", capInhHex, parseErr)
	}
	if perr := unix.Prctl(unix.PR_CAPBSET_DROP, omni2357CapSysAdmin, 0, 0, 0); perr != nil {
		return fmt.Errorf("prctl(PR_CAPBSET_DROP, CAP_SYS_ADMIN): %w", perr)
	}
	drop := uint64(1) << omni2357CapSysAdmin
	// Version 1 capset carries the low 32 bits of each set; CAP_SYS_ADMIN
	// (bit 21) is inside them, the upper capabilities stay untouched.
	data := &unix.CapUserData{
		Effective:   uint32(capEff &^ drop),
		Permitted:   uint32(capPrm &^ drop),
		Inheritable: uint32(capInh &^ drop),
	}
	hdr := &unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_1, Pid: 0}
	if cerr := unix.Capset(hdr, data); cerr != nil {
		return fmt.Errorf("capset: %w", cerr)
	}
	after, rereadErr := omni2357ReadStatusField(self, "CapEff")
	if rereadErr != nil {
		return fmt.Errorf("re-read CapEff of thread %d: %w", tid, rereadErr)
	}
	afterN, err := strconv.ParseUint(after, 16, 64)
	if err != nil {
		return fmt.Errorf("parse new CapEff %q: %w", after, err)
	}
	if afterN&(1<<omni2357CapSysAdmin) != 0 {
		return fmt.Errorf("CapEff of thread %d still carries CAP_SYS_ADMIN after the drop (%s)", tid, after)
	}
	return nil
}

// omni2357CheckCapSysAdminAbsent verifies in this process that CAP_SYS_ADMIN
// is not in the effective set — the precondition of the root-without-admin
// case, which the parent establishes on the locked thread that started the
// child. The verification is part of the instrument: without it the case
// could silently run with the capability still set and learn nothing.
func omni2357CheckCapSysAdminAbsent() error {
	capEffHex, err := omni2357ReadStatusField("/proc/self/status", "CapEff")
	if err != nil {
		return fmt.Errorf("read CapEff: %w", err)
	}
	capEff, err := strconv.ParseUint(capEffHex, 16, 64)
	if err != nil {
		return fmt.Errorf("parse CapEff %q: %w", capEffHex, err)
	}
	if capEff&(1<<omni2357CapSysAdmin) != 0 {
		return fmt.Errorf("this child still carries CAP_SYS_ADMIN (%s) — the parent-side drop failed", capEffHex)
	}
	return nil
}
