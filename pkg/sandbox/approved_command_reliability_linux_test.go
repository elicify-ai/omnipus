//go:build linux

package sandbox

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Traces to: #2305 authoring brief and fixture-v2 handoff — 20 serial launches,
// then 5 independent overlapping start offers, all of permitted true.
func TestApprovedCommandReliabilityLinux(t *testing.T) {
	const (
		childEnv  = "OMNIPUS_QA_2305_RELIABILITY_V2_CHILD"
		completed = "#2305 fixture v2 completed all 25 true launches"
	)
	if os.Getenv(childEnv) == "1" {
		runApprovedCommandReliabilityFixtureV2(t)
		if !t.Failed() {
			fmt.Println(completed)
		}
		return
	}

	// Keep the one-way kernel changes out of the parent Go test process. The
	// child runs only this same test and does not inherit the parent's env.
	binary, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatalf("NOT RUN: resolve test executable: %v", err)
	}
	cmd := exec.Command(binary, "-test.run=^TestApprovedCommandReliabilityLinux$", "-test.count=1", "-test.v") // #nosec G204 -- re-exec only this test binary for isolated setup.
	cmd.Env = []string{childEnv + "=1", "LANG=C"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("isolated fixture failed: %v\n%s", err, out)
	}
	if !strings.Contains("\n"+string(out), "\n"+completed+"\n") {
		t.Fatalf("NOT RUN: isolated fixture exited without completing the launch checks\n%s", out)
	}
	t.Logf("isolated fixture output:\n%s", out)
}

func runApprovedCommandReliabilityFixtureV2(t *testing.T) {
	t.Helper()
	const (
		serialCount      = 20
		overlappingCount = 5
		truePath         = "/usr/bin/true"
	)

	abi := ProbeLandlockABI()
	t.Logf("detected Landlock ABI version: %d (0 means unavailable)", abi)
	if abi <= 0 {
		t.Fatalf("NOT RUN: Landlock unavailable (detected ABI version: %d); kernel enforcement is required", abi)
	}
	backend, ok := NewLinuxBackend()
	if !ok || backend == nil || backend.ABIVersion() != abi {
		t.Fatalf("NOT RUN: cannot create the Linux backend for detected Landlock ABI %d", abi)
	}
	if CurrentLinuxBackend() != nil || processSeccompInstalled.Load() {
		t.Fatal("NOT RUN: the isolated helper already has product sandbox state; fresh enforcing setup is required")
	}

	newDir := func(parent, pattern string) string {
		t.Helper()
		dir, err := os.MkdirTemp(parent, pattern)
		if err != nil {
			t.Fatalf("NOT RUN: create synthetic fixture directory: %v", err)
		}
		return dir
	}
	// Keep the synthetic directories for CI evidence. No configured additional
	// path, execution, startup-grant, or service-port rules are supplied.
	root := newDir("", "approved-command-reliability-v2-")
	home := newDir(root, "home-")
	work := newDir(root, "work-")
	t.Logf("retained synthetic fixture root: %s", root)

	newCommand := func() *exec.Cmd {
		dir := newDir(work, "launch-")
		cmd := exec.Command(truePath)
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + home, "TMPDIR=" + dir, "PATH=/usr/bin:/bin", "LANG=C"}
		return cmd
	}
	var serial [serialCount]*exec.Cmd
	var overlapping [overlappingCount]*exec.Cmd
	for i := range serial {
		serial[i] = newCommand()
	}
	for i := range overlapping {
		overlapping[i] = newCommand()
	}

	// Match the normal gateway ordering: apply enforcing Landlock, then
	// install the product's enforcing seccomp filter on the same thread.
	// Retire that OS thread instead of releasing it back to Go's pool.
	policy := DefaultBootPolicyForModel(FilesystemModelOpen, home, nil, nil, nil, nil, nil)
	seccomp := BuildSeccompProgramWithMode(ModeEnforce)
	var applyErr, installErr error
	setupDone := make(chan struct{})
	go func() {
		defer close(setupDone)
		runtime.LockOSThread() // Intentionally never unlocked.
		if applyErr = backend.ApplyWithMode(policy, ModeEnforce); applyErr == nil {
			installErr = seccomp.Install()
		}
	}()
	<-setupDone
	if applyErr != nil {
		t.Fatalf("NOT RUN: enforcing Landlock setup failed (ABI %d): %v", abi, applyErr)
	}
	if installErr != nil {
		t.Fatalf("NOT RUN: enforcing product seccomp install failed: %v", installErr)
	}
	if CurrentLinuxBackend() != backend || !backend.PolicyApplied() {
		t.Fatal("NOT RUN: Landlock setup did not register the enforcing Linux backend")
	}
	if !processSeccompInstalled.Load() {
		t.Fatal("NOT RUN: product seccomp Install returned without recording installation")
	}
	t.Logf("ordinary kernel setup succeeded: landlock_abi=%d filesystem_model=%s sandbox_mode=%s; product seccomp installed", abi, FilesystemModelOpen, ModeEnforce)

	started := func(phase string, index int, cmd *exec.Cmd, err error) bool {
		if err != nil {
			t.Errorf("%s %d: start failed (dir=%q): %v; no exit code", phase, index, cmd.Dir, err)
			return false
		}
		if cmd.Process == nil || cmd.Process.Pid <= 0 {
			t.Errorf("%s %d: start returned success without a child process (dir=%q)", phase, index, cmd.Dir)
			return false
		}
		return true
	}
	wait := func(phase string, index int, cmd *exec.Cmd) {
		err := cmd.Wait()
		if cmd.ProcessState == nil {
			t.Errorf("%s %d: start succeeded (pid=%d dir=%q), but no exit status was recorded: wait=%v", phase, index, cmd.Process.Pid, cmd.Dir, err)
			return
		}
		code := cmd.ProcessState.ExitCode()
		if err != nil || !cmd.ProcessState.Exited() || code != 0 {
			t.Errorf("%s %d: start succeeded (pid=%d dir=%q), but did not exit normally with code 0: wait=%v state=%v exit=%d", phase, index, cmd.Process.Pid, cmd.Dir, err, cmd.ProcessState, code)
			return
		}
		t.Logf("%s %d: start succeeded (pid=%d dir=%q); wait succeeded; exit=0", phase, index, cmd.Process.Pid, cmd.Dir)
	}

	for i, cmd := range serial {
		if started("serial", i+1, cmd, StartLocked(cmd)) {
			wait("serial", i+1, cmd)
		}
	}

	type startResult struct {
		index int
		err   error
	}
	ready := make(chan struct{})
	release := make(chan struct{})
	results := make(chan startResult, overlappingCount)
	for i, cmd := range overlapping {
		go func(i int, cmd *exec.Cmd) {
			ready <- struct{}{}
			<-release
			results <- startResult{i, StartLocked(cmd)}
		}(i, cmd)
	}
	// All five workers reach the gate before any offer. Release them as a
	// group and collect every start result before waiting on any child.
	for range overlapping {
		<-ready
	}
	close(release)
	t.Logf("released %d independent start offers from a shared gate", overlappingCount)

	var successful [overlappingCount]bool
	pids := make(map[int]int, overlappingCount)
	for range overlapping {
		result := <-results
		cmd := overlapping[result.index]
		index := result.index + 1
		if !started("overlapping", index, cmd, result.err) {
			continue
		}
		successful[result.index] = true
		if other, exists := pids[cmd.Process.Pid]; exists {
			t.Errorf("overlapping %d and %d returned the same unreaped child pid=%d", other, index, cmd.Process.Pid)
		}
		pids[cmd.Process.Pid] = index
	}
	for i, cmd := range overlapping {
		if successful[i] {
			wait("overlapping", i+1, cmd)
		}
	}
}
