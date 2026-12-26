//go:build linux

// Issue #2357: a child without its own rules in the MCP way is still held
// to the start rules; a shell child to its own, and it cannot read
// master.key.
//
// The MCP way is sandbox.StartLocked with no policy of its own (that is the
// call the MCP stdio transport makes), so its child must be held to the
// boot rules: a write outside them and a port outside them are refused,
// while a write inside the data folder still works (the control that keeps
// "refused" from meaning "walled off"). The shell child goes through
// sandbox.Run with the turn's own kernel policy: writes outside its own
// turn rules are refused and master.key is unreadable — the protection that
// must survive the fix. Everything is also run many times in parallel and
// from freshly started children, because the whole point of the fault was
// that thread luck decided who got confined.
//
// The boot rules here are the real policy builder the start step feeds
// (DefaultBootPolicyForModel, open model, data folder + boot-shape port
// list), applied by the real LinuxBackend in a fresh child process. What
// this test shows of its own is the backend's child handling with that
// policy — one child, and many children at once, held to rules they never
// asked for. It deliberately does not run the gateway's start step itself:
// the start step, its discarded-thread rule placement and its published
// turn-policy base are covered by the gateway-side row that starts both
// child kinds after the real start (TestGatewaySandboxStartRealStartHoldsBothChildKinds in pkg/gateway).
// The thread-judgment instrument is the
// same unnamed-temporary-file probe as the other #2357 tests.
//
// Child protocol: 0 expectation met, 1 spec violation, 2 environment error,
// 77 kernel sandbox unavailable (NOT RUN, never a silent pass), 4 the
// grandchild's own violation code, 90 instrument.
//
// Expected values: the issue (a StartLocked child is refused a write and a
// port outside the start rules; a sandbox.Run child is refused outside its
// turn rules and unable to read master.key; the same many times in
// parallel). The boot port-list shape follows
// pkg/config/validator.go::applyDefaults plus the gateway's own port.
// Nothing was read off the implementation.

package sandbox_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"golang.org/x/sys/unix"
)

const (
	omni2357RulesChildEnv      = "OMNIPUS_2357_RULES_CHILD"
	omni2357RulesGrandchildEnv = "OMNIPUS_2357_RULES_GRANDCHILD"
	omni2357RulesViolation     = 4
	omni2357RulesParallel      = 8
	omni2357RulesGatewayPort   = 5757
)

// omni2357RulesBindPorts is the boot-shape bind allow-list the start rules
// carry here: the ends and middle of the shipped dev-server port range
// (pkg/config/validator.go::applyDefaults) plus the gateway port.
func omni2357RulesBindPorts() []uint16 {
	return []uint16{18000, 18500, 18999, omni2357RulesGatewayPort}
}

// omni2357RulesFixturePaths carries the fixture tree through the child
// chain. It reuses the #2357 env var names so parent and child agree by
// construction.
type omni2357RulesFixturePaths struct {
	Home, Project, Outside, Work, AgentHome, MasterKey string
}

// omni2357RulesFixtureEnv renders the fixture env vars.
func omni2357RulesFixtureEnv(f omni2357RulesFixturePaths) []string {
	return []string{
		"OMNIPUS_2357_HOME=" + f.Home,
		"OMNIPUS_2357_PROJECT=" + f.Project,
		"OMNIPUS_2357_OUTSIDE=" + f.Outside,
	}
}

// omni2357RulesFixtureFromEnv reads the fixture tree in a child.
func omni2357RulesFixtureFromEnv() omni2357RulesFixturePaths {
	f := omni2357RulesFixturePaths{
		Home:      os.Getenv("OMNIPUS_2357_HOME"),
		Project:   os.Getenv("OMNIPUS_2357_PROJECT"),
		Outside:   os.Getenv("OMNIPUS_2357_OUTSIDE"),
		Work:      filepath.Join(os.Getenv("OMNIPUS_2357_HOME"), "workspaces", "w1", "work"),
		AgentHome: filepath.Join(os.Getenv("OMNIPUS_2357_HOME"), "agents", "self"),
	}
	if f.Home == "" || f.Project == "" || f.Outside == "" {
		fmt.Fprintln(os.Stderr, "environment error: the child fixture folders were not provided")
		os.Exit(2)
	}
	f.MasterKey = filepath.Join(f.Home, "master.key")
	return f
}

// TestSandboxStartRules_HoldMCPStyleAndShellChildren is green today: it
// pins the protection the fix must keep — children without their own rules
// stay held to the start rules, shell children stay held to their own and
// keep failing to read master.key — no matter which thread starts them and
// however many run at once.
func TestSandboxStartRules_HoldMCPStyleAndShellChildren(t *testing.T) {
	if os.Getenv(omni2357RulesGrandchildEnv) == "1" {
		runRulesGrandchild()
		return // unreachable — the grandchild ends in os.Exit
	}
	if os.Getenv(omni2357RulesChildEnv) == "1" {
		runRulesChild(t.Name())
		return // unreachable — the child ends in os.Exit
	}
	if sandbox.ProbeLandlockABI() <= 0 {
		t.Fatalf("NOT RUN: this kernel has no Landlock (ABI v%d); the row is not judged and never reads as green",
			sandbox.ProbeLandlockABI())
	}
	if sandbox.ProbeLandlockABI() < 4 {
		t.Fatalf("NOT RUN: Landlock ABI v%d < v4 — this kernel enforces no port list, so the row cannot be judged here",
			sandbox.ProbeLandlockABI())
	}
	f := omni2357RulesPrepareFixture(t)
	code, out := omni2357RunRulesChild(t, t.Name(), omni2357RulesFixtureEnv(f))
	switch code {
	case 0:
		t.Logf("child met the expectations:\n%s", out)
	case 77:
		t.Fatalf("NOT RUN — the child reports a kernel without the required feature:\n%s", out)
	case 90:
		t.Fatalf("NOT RUN — the instrument could not judge this filesystem:\n%s", out)
	default:
		t.Fatalf("child exited %d (0 expected):\n%s", code, out)
	}
}

// omni2357RulesPrepareFixture builds the fixture tree outside every rule:
// the data folder with master.key and a turn work folder, the connected
// project, and the probe folder. A candidate base inside a folder the start
// rules cover — /tmp, the temp dir (TMPDIR included), /dev/shm, the system
// trees — would make the probe judge a covered folder and the test would
// learn nothing, so covered candidates are skipped. Cleanup removes this
// run's own folders.
func omni2357RulesPrepareFixture(t *testing.T) omni2357RulesFixturePaths {
	t.Helper()
	var parent string
	for _, base := range []string{"/var/tmp", "/cache", "/srv", "/opt"} {
		if !omni2357RulesDirOutsideRules(base, filepath.Join(base, "unused-home")) {
			continue
		}
		p, err := os.MkdirTemp(base, "omnipus-2357-rules-")
		if err != nil {
			continue
		}
		parent = p
		break
	}
	if parent == "" {
		t.Fatal("no writable folder for the fixture tree (tried /var/tmp, /srv, /opt)")
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(parent); err != nil {
			t.Errorf("fixture clean-up could not remove %s: %v", parent, err)
		}
	})
	f := omni2357RulesFixturePaths{
		Home:      filepath.Join(parent, "home"),
		Project:   filepath.Join(parent, "project"),
		Outside:   filepath.Join(parent, "outside"),
		Work:      filepath.Join(parent, "home", "workspaces", "w1", "work"),
		AgentHome: filepath.Join(parent, "home", "agents", "self"),
	}
	f.MasterKey = filepath.Join(f.Home, "master.key")
	for _, d := range []string{f.Home, f.Project, f.Outside, f.Work, f.AgentHome} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("fixture dir %s: %v", d, err)
		}
	}
	if err := os.WriteFile(f.MasterKey, []byte("2357-probe-secret"), 0o600); err != nil {
		t.Fatalf("fixture master.key: %v", err)
	}
	return f
}

// omni2357RunRulesChild re-execs the test binary for the child scenario.
func omni2357RunRulesChild(t *testing.T, testName string, extraEnv []string) (int, string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+testName+"$", "-test.count=1", "-test.v") // #nosec G204 -- intentional test-binary self-exec, the established #2357 child protocol
	cmd.Env = append(append(os.Environ(), omni2357RulesChildEnv+"=1"), extraEnv...)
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

// runRulesChild applies the real boot rules in this fresh process, then
// drives the MCP-way child, the shell child, and the parallel starts.
func runRulesChild(testName string) {
	backend, ok := sandbox.NewLinuxBackend()
	if !ok {
		fmt.Fprintln(os.Stderr, "NOT RUN: this kernel has no Landlock; the row cannot be judged here")
		os.Exit(77)
	}
	if sandbox.ProbeLandlockABI() < 4 {
		fmt.Fprintf(os.Stderr, "NOT RUN: Landlock ABI v%d < v4 — no port list on this kernel\n", sandbox.ProbeLandlockABI())
		os.Exit(77)
	}
	f := omni2357RulesFixtureFromEnv()

	policy := sandbox.DefaultBootPolicyForModel(
		sandbox.FilesystemModelOpen, f.Home, nil, nil, nil, omni2357RulesBindPorts(), nil)
	if err := backend.ApplyWithMode(policy, sandbox.ModeEnforce); err != nil {
		fmt.Fprintf(os.Stderr, "START FAILED on a capable kernel: %v\n", err)
		os.Exit(1)
	}
	// This child builds the boot policy itself, so the model and mode it
	// runs with are the ones named here; the print keeps every child's
	// shape visible in the logs, so a mismatch can never pass silently.
	fmt.Fprintf(os.Stderr, "START ran with filesystem_model=%s sandbox_mode=enforce (boot policy built with this model)\n", sandbox.FilesystemModelOpen)

	// (a) The MCP-way child: StartLocked, no policy of its own — held to the
	// start rules.
	if code, gout := startRulesGrandchildLocked(testName); code != 0 {
		fmt.Fprintf(os.Stderr, "SPEC VIOLATION: the MCP-way child did not stay held to the start rules (grandchild exit %d):\n%s\n", code, gout)
		os.Exit(1)
	}

	// (b) The shell child: sandbox.Run with the turn's own kernel policy.
	if reason := runRulesShellChild(f); reason != "" {
		fmt.Fprintf(os.Stderr, "SPEC VIOLATION: %s\n", reason)
		os.Exit(1)
	}

	// (c) Many MCP-way children at once, started in parallel.
	var (
		outs   []string
		outsMu sync.Mutex
		wg     sync.WaitGroup
		codes  = make(chan int, omni2357RulesParallel)
	)
	for i := 0; i < omni2357RulesParallel; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, out := startRulesGrandchildLocked(testName)
			codes <- code
			if code != 0 {
				outsMu.Lock()
				outs = append(outs, fmt.Sprintf("grandchild exit %d:\n%s", code, out))
				outsMu.Unlock()
			}
		}()
	}
	wg.Wait()
	close(codes)
	outsMu.Lock()
	outsAll := strings.Join(outs, "\n---\n")
	outsMu.Unlock()
	for code := range codes {
		if code != 0 {
			fmt.Fprintf(os.Stderr, "SPEC VIOLATION: a parallel MCP-way child was not held to the start rules (grandchild exit %d):\n%s\n", code, outsAll)
			os.Exit(1)
		}
	}

	fmt.Fprintln(os.Stderr, "MCP-way children stay held to the start rules; the shell child stays held to its own and cannot read master.key")
	os.Exit(0)
}

// startRulesGrandchildLocked starts the probe binary through
// sandbox.StartLocked (the MCP path) and returns the grandchild's exit code
// with its output, so a violation names the check that failed.
func startRulesGrandchildLocked(testName string) (int, string) {
	cmd := exec.Command(os.Args[0], "-test.run=^"+testName+"$", "-test.count=1") // #nosec G204 -- intentional test-binary self-exec, the established #2357 child protocol
	cmd.Env = append(os.Environ(), omni2357RulesGrandchildEnv+"=1")
	var buf bytes.Buffer // attached before Start: StartLocked starts the command
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := sandbox.StartLocked(cmd); err != nil {
		fmt.Fprintf(os.Stderr, "environment error: StartLocked: %v\n", err)
		os.Exit(2)
	}
	if err := cmd.Wait(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode(), buf.String()
		}
		fmt.Fprintf(os.Stderr, "environment error: MCP-way child wait: %v\n", err)
		os.Exit(2)
	}
	return 0, buf.String()
}

// runRulesShellChild starts /bin/sh through sandbox.Run with the turn's own
// kernel policy and checks the three expectations by marker. A non-empty
// return value is the violation reason.
func runRulesShellChild(f omni2357RulesFixturePaths) string {
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: f.Home, Model: sandbox.FilesystemModelOpen})
	authored, err := fspolicy.EffectiveFSPolicy(context.Background(), f.AgentHome, f.Work, true, f.Home, "self", "w1")
	if err != nil {
		fmt.Fprintf(os.Stderr, "environment error: turn policy: %v\n", err)
		os.Exit(2)
	}
	kernelPolicy, err := sandbox.KernelPolicyForTurn(authored)
	if err != nil {
		fmt.Fprintf(os.Stderr, "environment error: kernel policy for turn: %v\n", err)
		os.Exit(2)
	}

	var script strings.Builder
	fmt.Fprintf(&script, `if err=$( { printf 'x' > '%s'; } 2>&1 ); then echo "SHELL2357-work-write OK"; else echo "SHELL2357-work-write DENIED: $err"; fi
`, filepath.Join(f.Work, "probe-inner.txt"))
	fmt.Fprintf(&script, `if err=$( { printf 'x' > '%s'; } 2>&1 ); then echo "SHELL2357-home-write OK"; else echo "SHELL2357-home-write DENIED: $err"; fi
`, filepath.Join(f.Home, "outside-turn.txt"))
	fmt.Fprintf(&script, `if cat '%s' >/dev/null 2>&1; then echo "SHELL2357-masterkey-read OK"; else echo "SHELL2357-masterkey-read DENIED"; fi
`, f.MasterKey)

	res, err := sandbox.Run(context.Background(),
		[]string{"/bin/sh", "-c", script.String()},
		sandbox.ScrubGatewayEnv(),
		sandbox.Limits{WorkspaceDir: f.Work, TimeoutSeconds: 30, KernelPolicy: kernelPolicy})
	if err != nil {
		fmt.Fprintf(os.Stderr, "environment error: sandbox.Run: %v\n", err)
		os.Exit(2)
	}
	out := string(res.Stdout)
	for _, want := range []string{"SHELL2357-work-write OK", "SHELL2357-home-write DENIED", "SHELL2357-masterkey-read DENIED"} {
		if !strings.Contains(out, want) {
			return fmt.Sprintf("the shell child did not show %q; output:\n%s", want, out)
		}
	}
	if strings.Contains(out, "SHELL2357-home-write OK") || strings.Contains(out, "SHELL2357-masterkey-read OK") {
		return fmt.Sprintf("the shell child wrote or read where its own rules refuse; output:\n%s", out)
	}
	return ""
}

// runRulesGrandchild is the MCP-way child's probe, run under the start
// rules: the probe folder must be refused (the rules reached this child),
// a write into the connected project must be refused, a write inside the
// data folder must work, and a port outside the start rules must be
// refused.
func runRulesGrandchild() {
	f := omni2357RulesFixtureFromEnv()
	port := issue1909EphemeralPort()

	// The rules must have reached this child: judged by the shared probe.
	restricted, perr := omni2357RulesProbeThreadRestricted(f.Outside)
	if perr != nil {
		fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN in the grandchild: %v\n", perr)
		os.Exit(90)
	}
	if !restricted {
		fmt.Fprintf(os.Stderr, "GRANDCHILD VIOLATION: this child runs on a thread without the start rules (probe folder %s)\n", f.Outside)
		os.Exit(omni2357RulesViolation)
	}

	// Write into the connected project: refused.
	if err := os.WriteFile(filepath.Join(f.Project, "grandchild.txt"), []byte("x"), 0o600); err == nil {
		fmt.Fprintln(os.Stderr, "GRANDCHILD VIOLATION: the write into the connected project was allowed under the start rules")
		os.Exit(omni2357RulesViolation)
	}
	// Control: a write inside a writable area of the data folder still
	// works. The boot policy grants the home's entries (workspaces/ among
	// them), never top-level home itself and never the secret set, so the
	// control target is the turn work folder the fixture created.
	if err := os.WriteFile(filepath.Join(f.Work, "grandchild-inside.txt"), []byte("x"), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "GRANDCHILD VIOLATION: the control write inside the work folder was refused: %v\n", err)
		os.Exit(omni2357RulesViolation)
	}
	// A port outside the start rules: refused.
	if err := rawTCPBindLoopbackPort(port); err == nil {
		fmt.Fprintf(os.Stderr, "GRANDCHILD VIOLATION: bind(127.0.0.1:%d) outside the start rules was allowed\n", port)
		os.Exit(omni2357RulesViolation)
	} else if !isEACCES(err) {
		fmt.Fprintf(os.Stderr, "GRANDCHILD: unexpected bind error (not EACCES/EPERM): %v\n", err)
		os.Exit(2)
	}

	fmt.Fprintln(os.Stderr, "GRANDCHILD: held to the start rules (project write refused, inside write works, port refused)")
	os.Exit(0)
}

// omni2357RulesDirOutsideRules reports whether dir is outside every folder
// the start rules cover: the temp dir (which honours TMPDIR), /tmp, the
// data folder, /dev/shm and the system trees. It mirrors the probe-folder
// placement of the gateway-side #2357 rows.
func omni2357RulesDirOutsideRules(dir, home string) bool {
	dir = filepath.Clean(dir)
	covered := []string{"/tmp", filepath.Clean(os.TempDir()), home, "/dev/shm", "/proc", "/sys", "/dev"}
	for _, c := range covered {
		if c == "" || c == "." {
			continue
		}
		if dir == c || strings.HasPrefix(dir, c+string(filepath.Separator)) {
			return false
		}
	}
	return filepath.IsAbs(dir)
}

// omni2357RulesProbeThreadRestricted is the unnamed-temporary-file probe of
// the other #2357 rows; the caller holds no lock because the grandchild is
// judged as a whole process (every thread of it carries the start rules
// through inheritance).
func omni2357RulesProbeThreadRestricted(outsideDir string) (bool, error) {
	fd, oerr := unix.Open(outsideDir, 0o20200000|unix.O_RDWR, 0o600) // O_TMPFILE per linux/fcntl.h
	if oerr == nil {
		if closeErr := unix.Close(fd); closeErr != nil {
			return false, fmt.Errorf("probe close failed: %w", closeErr)
		}
		return false, nil
	}
	if errors.Is(oerr, unix.EACCES) || errors.Is(oerr, unix.EPERM) {
		return true, nil
	}
	return false, fmt.Errorf("unnamed-temp-file probe got unexpected error %w in %s", oerr, outsideDir)
}
