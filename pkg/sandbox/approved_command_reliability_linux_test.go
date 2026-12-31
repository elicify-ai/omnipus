//go:build linux

package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

// Traces to: #2305 foreground handoff — 500 serial then 500 bounded-parallel
// launches of permitted true under the ordinary enforcing Linux sandbox.
func TestApprovedCommandReliabilityLinux(t *testing.T) {
	const (
		childEnv  = "OMNIPUS_QA_2305_FOREGROUND_CHILD"
		completed = "#2305 foreground measurement completed all 1000 checks successfully"
	)
	if os.Getenv(childEnv) == "1" {
		runApprovedCommandForegroundChild(t)
		if !t.Failed() {
			fmt.Println(completed)
		}
		return
	}

	checkApprovedCommandRefusalClassifier(t)

	binary, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatalf("NOT RUN: resolve test executable: %s", redactApprovedCommandPaths(err.Error()))
	}
	cmd := exec.Command(binary, "-test.run=^TestApprovedCommandReliabilityLinux$", "-test.count=1", "-test.v") // #nosec G204 -- re-exec only this test binary for isolated setup.
	cmd.Env = []string{childEnv + "=1", "LANG=C"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		var childExit *exec.ExitError
		if !errors.As(err, &childExit) {
			t.Fatalf("NOT RUN: execute isolated fixture: %s\n%s", redactApprovedCommandPaths(err.Error()), redactApprovedCommandPaths(string(out)))
		}
		t.Fatalf("isolated fixture exited %d\n%s", childExit.ExitCode(), redactApprovedCommandPaths(string(out)))
	}
	if !strings.Contains("\n"+string(out), "\n"+completed+"\n") {
		t.Fatalf("NOT RUN: isolated fixture exited without completing the launch checks\n%s", redactApprovedCommandPaths(string(out)))
	}
	t.Logf("isolated fixture output:\n%s", redactApprovedCommandPaths(string(out)))
}

// Mask absolute path text before printing errors, including errors from the
// product's normal setup and launch internals. Preserve the operation, error
// wording, and per-attempt counts; do not dump the process environment.
var approvedCommandAbsolutePath = regexp.MustCompile(`"/(?:\\.|[^"\\\r\n])*"|/[^[:space:]"'<>:;,()\[\]]+`)

func redactApprovedCommandPaths(s string) string {
	return approvedCommandAbsolutePath.ReplaceAllString(s, "<absolute-path>")
}

type approvedCommandObservation struct {
	completed bool // An exit result is available, even if it is unsuccessful.
	exitCode  int
	timedOut  bool
	err       error
	stdout    []byte
	stderr    []byte
}

type approvedCommandCounts struct {
	attempted int
	completed int
	failures  int
	refusals  int // Permission-class errors only; included in failures.
}

func (c *approvedCommandCounts) record(result approvedCommandObservation) string {
	c.attempted++
	if result.completed {
		c.completed++
	}
	if errors.Is(result.err, fs.ErrPermission) {
		c.refusals++
	}
	if result.completed && result.exitCode == 0 && !result.timedOut && result.err == nil {
		return ""
	}
	c.failures++
	exit := "unavailable"
	if result.completed {
		exit = fmt.Sprint(result.exitCode)
	}
	return fmt.Sprintf("completed=%t exit=%s timed_out=%t error=%q stdout=%q stderr=%q",
		result.completed, exit, result.timedOut, fmt.Sprint(result.err), result.stdout, result.stderr)
}

func checkApprovedCommandRefusalClassifier(t *testing.T) {
	t.Helper()
	// Synthetic value only. Never sent to a launcher, boot fixture, or real
	// measurement counter, and does not establish a real refusal or its cause.
	fake := fmt.Errorf("SYNTHETIC classifier refusal: %w", fs.ErrPermission)
	var counts approvedCommandCounts
	detail := counts.record(approvedCommandObservation{err: fake})
	wantCounts := approvedCommandCounts{attempted: 1, completed: 0, failures: 1, refusals: 1}
	const wantDetail = `completed=false exit=unavailable timed_out=false error="SYNTHETIC classifier refusal: permission denied" stdout="" stderr=""`
	if counts != wantCounts || detail != wantDetail {
		t.Fatalf("SYNTHETIC classifier self-check: counts=%+v want=%+v; detail=%q want=%q", counts, wantCounts, detail, wantDetail)
	}
	t.Logf("SYNTHETIC classifier only: attempted=%d completed=%d failures=%d refusals=%d; %s", counts.attempted, counts.completed, counts.failures, counts.refusals, detail)
}

func runApprovedCommandForegroundChild(t *testing.T) {
	t.Helper()
	const (
		phaseCount     = 500
		workerCount    = 8
		lockedInterval = 125 // Four StartLocked calls per phase; all others use Run.
		truePath       = "/usr/bin/true"
	)

	abi := ProbeLandlockABI()
	t.Logf("detected Landlock ABI version: %d (0 means unavailable)", abi)
	if abi <= 0 {
		t.Fatalf("NOT RUN: Landlock unavailable (detected ABI version: %d)", abi)
	}
	backend, ok := NewLinuxBackend()
	if !ok || backend == nil || backend.ABIVersion() != abi {
		t.Fatalf("NOT RUN: cannot create the Linux backend for detected Landlock ABI %d", abi)
	}
	if CurrentLinuxBackend() != nil || processSeccompInstalled.Load() {
		t.Fatal("NOT RUN: the isolated helper already has product sandbox state; fresh enforcing setup is required")
	}

	// Own the whole synthetic layout. Retain it, and do not put any files in it.
	root, err := os.MkdirTemp("", "approved-command-foreground-")
	if err != nil {
		t.Fatalf("NOT RUN: create synthetic data root: %s", redactApprovedCommandPaths(err.Error()))
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatalf("NOT RUN: resolve synthetic data root: %s", redactApprovedCommandPaths(err.Error()))
	}
	work := filepath.Join(root, "workspaces", "w1", "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatalf("NOT RUN: create synthetic working directory: %s", redactApprovedCommandPaths(err.Error()))
	}
	t.Log("synthetic data root and separate workspaces/w1/work directory prepared and retained")

	// Same enforcing operations and discarded-thread ordering as the v2 fixture.
	bootPolicy := DefaultBootPolicyForModel(FilesystemModelOpen, root, nil, nil, nil, nil, nil)
	seccomp := BuildSeccompProgramWithMode(ModeEnforce)
	var applyErr, installErr error
	setupDone := make(chan struct{})
	go func() {
		defer close(setupDone)
		runtime.LockOSThread() // Intentionally never unlocked.
		if applyErr = backend.ApplyWithMode(bootPolicy, ModeEnforce); applyErr == nil {
			installErr = seccomp.Install()
		}
	}()
	<-setupDone
	if applyErr != nil {
		t.Fatalf("NOT RUN: enforcing Landlock setup failed (ABI %d): %s", abi, redactApprovedCommandPaths(applyErr.Error()))
	}
	if installErr != nil {
		t.Fatalf("NOT RUN: enforcing product seccomp install failed: %s", redactApprovedCommandPaths(installErr.Error()))
	}
	if CurrentLinuxBackend() != backend || !backend.PolicyApplied() {
		t.Fatal("NOT RUN: Landlock setup did not register the enforcing Linux backend")
	}
	if !processSeccompInstalled.Load() {
		t.Fatal("NOT RUN: product seccomp Install returned without recording installation")
	}
	t.Logf("ordinary kernel setup succeeded: landlock_abi=%d filesystem_model=%s sandbox_mode=%s; product seccomp installed", abi, FilesystemModelOpen, ModeEnforce)

	turnPolicy := DeriveKernelPolicy(
		fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined},
		TurnPolicyInput{HomePath: root, Model: FilesystemModelOpen},
	)
	limits := Limits{WorkspaceDir: work, KernelPolicy: &turnPolicy}
	launch := func(index int) approvedCommandObservation {
		// Fresh, test-only environment; no inherited account, credentials, or
		// config. The command performs no file access in the synthetic layout.
		env := []string{"HOME=" + root, "TMPDIR=" + work, "PATH=/usr/bin:/bin", "LANG=C"}
		if index%lockedInterval != 0 {
			result, err := Run(context.Background(), []string{truePath}, env, limits)
			completed := err == nil
			if completed && result.Duration <= 0 {
				err = errors.New("Run returned no positive elapsed duration for the child result")
			}
			return approvedCommandObservation{completed: completed, exitCode: result.ExitCode, timedOut: result.TimedOut, err: err, stdout: result.Stdout, stderr: result.Stderr}
		}

		cmd := exec.Command(truePath)
		cmd.Dir, cmd.Env = work, env
		if err := StartLocked(cmd); err != nil {
			return approvedCommandObservation{err: fmt.Errorf("start: %w", err)}
		}
		if cmd.Process == nil || cmd.Process.Pid <= 0 {
			return approvedCommandObservation{err: errors.New("start returned success without a child process")}
		}
		err := cmd.Wait()
		if err != nil {
			err = fmt.Errorf("wait: %w", err)
		}
		if cmd.ProcessState == nil {
			return approvedCommandObservation{err: fmt.Errorf("wait produced no process state (wait error: %v)", err)}
		}
		if err == nil && !cmd.ProcessState.Exited() {
			err = errors.New("wait returned without a normal exit")
		}
		return approvedCommandObservation{completed: true, exitCode: cmd.ProcessState.ExitCode(), err: err}
	}

	report := func(phase string, results []approvedCommandObservation) {
		var foreground, locked approvedCommandCounts
		for i, result := range results {
			index := i + 1
			counts, path := &foreground, "Run"
			if index%lockedInterval == 0 {
				counts, path = &locked, "StartLocked"
			}
			if detail := counts.record(result); detail != "" {
				t.Errorf("phase=%s path=%s attempt=%d: %s", phase, path, index, redactApprovedCommandPaths(detail))
			}
		}
		wantLocked := phaseCount / lockedInterval
		for _, row := range []struct {
			path string
			got  approvedCommandCounts
			want int
		}{{"Run", foreground, phaseCount - wantLocked}, {"StartLocked", locked, wantLocked}} {
			t.Logf("phase=%s path=%s attempted=%d completed=%d failures=%d refusals=%d", phase, row.path, row.got.attempted, row.got.completed, row.got.failures, row.got.refusals)
			if row.got != (approvedCommandCounts{attempted: row.want, completed: row.want}) {
				t.Errorf("phase=%s path=%s: want attempted=%d completed=%d failures=0 refusals=0", phase, row.path, row.want, row.want)
			}
		}
	}

	serial := make([]approvedCommandObservation, phaseCount)
	for i := range serial {
		serial[i] = launch(i + 1)
	}
	report("serial", serial)

	parallel := make([]approvedCommandObservation, phaseCount)
	jobs := make(chan int, phaseCount)
	for i := range parallel {
		jobs <- i
	}
	close(jobs)
	// Each ordinary worker owns at most one start-and-wait at a time. There
	// is no start barrier or timing manipulation in the measured workload.
	var workers sync.WaitGroup
	workers.Add(workerCount)
	for i := 0; i < workerCount; i++ {
		go func() {
			defer workers.Done()
			for i := range jobs {
				parallel[i] = launch(i + 1)
			}
		}()
	}
	workers.Wait()
	report("bounded_parallel", parallel)
}
