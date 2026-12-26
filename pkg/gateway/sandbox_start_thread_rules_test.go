//go:build linux

// Issue #2357 — the start-up step (applySandbox in this package) must leave
// no thread that later does ordinary work carrying the start rules, and
// after the start a connection to a local port outside 53/80/443 must work
// from ordinary threads.
//
// Both tests are fixed order, not luck: the start step runs on a goroutine
// that holds runtime.LockOSThread across the call and the probe, so the
// thread the start ran on is the thread that is judged — the deterministic
// worst case of the production thread lottery (same justification as the
// #1909 scenarios in pkg/sandbox).
//
// "Carries the rules" is judged with an unnamed temporary file: the thread
// tries to create one (open(2) with O_TMPFILE) in a folder outside every
// rule. A clean thread creates it; a thread carrying the start rules is
// refused with EACCES.
//
// Child protocol (both tests re-exec the test binary; every change to a
// process's threads happens in that child, never in the test process):
//   0  expectation met
//   1  spec violation
//   2  unexpected environment error
//   77 kernel sandbox unavailable — NOT RUN, never a silent pass
//   90 the instrument itself could not judge (probe misbehaved) — NOT RUN
//
// Expected values come from the issue and the shipped defaults (the port
// allow-list 53/80/443, the dev-server range and the gateway port from
// pkg/config/validator.go::applyDefaults and the child's boot config), not
// from the implementation. The start rules cover the data folder, /tmp, the
// process temp dir, /dev/null, /dev/shm and the allowed paths — never a
// connected project — so the probe folder lies outside every rule.

package gateway

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"golang.org/x/sys/unix"
)

// Child sentinel env vars and exit codes, shared by the #2357 start-step
// tests in this package.
const (
	omni2357ThreadRulesChildEnv = "OMNIPUS_2357_THREAD_RULES_CHILD"
	omni2357ConnectPortChildEnv = "OMNIPUS_2357_CONNECT_PORT_CHILD"
)

// omni2357OTmpFile is the Linux O_TMPFILE open(2) flag, 020000000|O_DIRECTORY
// per linux/fcntl.h (bits/fcntl-linux.h). x/sys/unix does not export it.
const omni2357OTmpFile = 0o20200000

// omni2357DevServerPortRange is the shipped default dev-server port range
// (pkg/config/validator.go::applyDefaults). The child's config carries it so
// the start rules have the boot shape, with the dev ports and the gateway
// port allow-listed and everything else outside 53/80/443 refused.
var omni2357DevServerPortRange = config.PortRange{18000, 18999}

// omni2357GatewayPort is the gateway listener port the child's config uses.
const omni2357GatewayPort = 5757

// omni2357ProbeThreadRestricted judges one OS thread. The caller must hold
// runtime.LockOSThread so the probe runs on the thread it means to judge.
// restricted=true means the thread carries the start rules; a
// non-EACCES/EPERM errno means the instrument cannot judge this folder and
// the test must not read as passing.
func omni2357ProbeThreadRestricted(outsideDir string) (restricted bool, err error) {
	fd, oerr := unix.Open(outsideDir, omni2357OTmpFile|unix.O_RDWR, 0o600)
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

// omni2357DirOutsideRules reports whether dir is outside every folder the
// boot policy grants, given home: the data folder, /tmp, the process temp
// dir, /dev/null, /dev/shm, and the allowed paths (none configured here).
func omni2357DirOutsideRules(dir, home string) bool {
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

// omni2357FixtureEnvVars carry the child fixture tree from the parent test
// process to the re-exec'd child.
var (
	omni2357EnvHome    = "OMNIPUS_2357_HOME"
	omni2357EnvProject = "OMNIPUS_2357_PROJECT"
	omni2357EnvOutside = "OMNIPUS_2357_OUTSIDE"
)

// omni2357PrepareFixture creates the child's fixture tree OUTSIDE every
// start rule and returns the three folders: home (the data folder), project
// (a connected project — never in the start rules) and outside (the folder
// the thread probe judges). The parent is created under the first candidate
// base that is outside the rules and writable. Cleanup removes this run's
// own freshly created folders only.
func omni2357PrepareFixture(t *testing.T) (home, project, outside string) {
	t.Helper()
	for _, base := range []string{"/var/tmp", "/cache", "/srv", "/opt"} {
		if !omni2357DirOutsideRules(base, filepath.Join(base, "unused-home")) {
			continue
		}
		parent, err := os.MkdirTemp(base, "omnipus-2357-")
		if err != nil {
			continue
		}
		t.Cleanup(func() {
			if err := os.RemoveAll(parent); err != nil {
				t.Errorf("fixture clean-up could not remove %s: %v", parent, err)
			}
		})
		home = filepath.Join(parent, "home")
		project = filepath.Join(parent, "project")
		outside = filepath.Join(parent, "outside")
		for _, d := range []string{home, project, outside} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatalf("fixture dir %s: %v", d, err)
			}
		}
		return home, project, outside
	}
	t.Fatal("no writable folder outside the start rules was found (tried /var/tmp, /cache, /srv, /opt)")
	return "", "", ""
}

// omni2357ChildDirsFromEnv reads the fixture tree the parent prepared.
func omni2357ChildDirsFromEnv() (home, project, outside string) {
	home = os.Getenv(omni2357EnvHome)
	project = os.Getenv(omni2357EnvProject)
	outside = os.Getenv(omni2357EnvOutside)
	if home == "" || project == "" || outside == "" {
		fmt.Fprintln(os.Stderr, "environment error: the child fixture folders were not provided")
		os.Exit(omni2357ExitEnv)
	}
	return home, project, outside
}

// omni2357ChildConfig builds the child's boot config: the named sandbox mode,
// the shipped dev-server port range and a gateway port, mirroring a real
// install's boot inputs. The filesystem model is set explicitly to the
// shipped default "open" (pkg/config/defaults.go seeds it for every install)
// — an empty field would fall back to "confined" in the start step, a shape
// no current install boots with. The confined operator override has its own
// leg in sandbox_start_confined_bind_test.go.
func omni2357ChildConfig(mode string) *config.Config {
	cfg := &config.Config{}
	cfg.Sandbox.Mode = config.SandboxMode(mode)
	cfg.Sandbox.FilesystemModel = string(sandbox.FilesystemModelOpen)
	cfg.Sandbox.DevServerPortRange = omni2357DevServerPortRange
	cfg.Gateway.Port = omni2357GatewayPort
	return cfg
}

// omni2357ApplySandbox runs the real start step (this package's boot
// orchestration) with real rules in the child. The caller must hold
// runtime.LockOSThread — before the fix, the kernel work of the start step
// runs on this very thread, which is what makes the tests below fixed
// order rather than luck.
func omni2357ApplySandbox(mode, home string) error {
	return omni2357ApplySandboxFor(sandbox.FilesystemModelOpen, mode, home)
}

// omni2357ApplySandboxFor is omni2357ApplySandbox with the filesystem model
// named by the caller. After the start it prints the model and mode the
// start really ran with, and fails as a broken instrument when either
// differs from what the test is named for — a test named for a model that
// did not run judges nothing, and that must never happen silently. In
// enforce mode it also requires the start to report Landlock and seccomp
// actually enforced: a degraded start would leave the probes below passing
// for no reason.
func omni2357ApplySandboxFor(model sandbox.FilesystemModel, mode, home string) error {
	cfg := omni2357ChildConfig(mode)
	cfg.Sandbox.FilesystemModel = string(model)
	res, err := applySandbox(SandboxApplyOptions{
		CLIMode:  "",
		Cfg:      cfg,
		HomePath: home,
		Backend:  nil, // SelectBackend in the child: the real LinuxBackend
		GetEnv:   func(string) string { return "" },
		Stderr:   os.Stderr,
	})
	if err != nil {
		return err
	}
	if res == nil {
		fmt.Fprintln(os.Stderr, "INSTRUMENT BROKEN: the start step returned no result to judge")
		os.Exit(omni2357ExitInstrument)
	}
	gotModel := res.ApplyState.FilesystemModel
	gotMode := string(res.ApplyState.Mode)
	if gotModel != model || gotMode != mode {
		fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN: the start ran with filesystem_model=%s sandbox_mode=%s, but this row is named for model=%s mode=%s — it judges nothing\n",
			gotModel, gotMode, model, mode)
		os.Exit(omni2357ExitInstrument)
	}
	if mode == "enforce" && (!res.ApplyState.LandlockEnforced || !res.ApplyState.SeccompEnforced) {
		fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN: the start reports LandlockEnforced=%v SeccompEnforced=%v in enforce mode — there are no kernel rules to test against\n",
			res.ApplyState.LandlockEnforced, res.ApplyState.SeccompEnforced)
		os.Exit(omni2357ExitInstrument)
	}
	fmt.Fprintf(os.Stderr, "START ran with filesystem_model=%s sandbox_mode=%s backend=%s\n", gotModel, gotMode, res.BackendName)
	return nil
}

// omni2357RequireLandlock fails the child when the kernel has no Landlock:
// NOT RUN with a clear reason, never a silent pass.
func omni2357RequireLandlock() {
	if sandbox.ProbeLandlockABI() <= 0 {
		fmt.Fprintf(os.Stderr, "NOT RUN: this kernel has no Landlock (ABI v%d); the row cannot be judged here\n",
			sandbox.ProbeLandlockABI())
		os.Exit(omni2357ExitNotRun)
	}
}

// ---------------------------------------------------------------------------
// After the real start step with real rules, no thread that does ordinary
// work may carry the start rules.
// ---------------------------------------------------------------------------

// TestGatewaySandboxStartLeavesNoRestrictedWorkingThread runs the real start
// step in a child process and then judges the thread the start ran on plus a
// fresh set of locked working threads: no working thread may carry the
// start rules. On the unfixed code the start hands its restricted thread
// back to Go's pool, so the judged thread is refused the unnamed temporary
// file and this test fails — that failure is the evidence the change is
// needed.
func TestGatewaySandboxStartLeavesNoRestrictedWorkingThread(t *testing.T) {
	if os.Getenv(omni2357ThreadRulesChildEnv) == "1" {
		runStartThreadRulesChild()
		return // unreachable — the child ends in os.Exit
	}
	if sandbox.ProbeLandlockABI() <= 0 {
		t.Fatalf("NOT RUN: this kernel has no Landlock (ABI v%d); the row is not judged and never reads as green",
			sandbox.ProbeLandlockABI())
	}
	code, out := omni2357RunChild(t, omni2357ThreadRulesChildEnv, "1", omni2357ChildEnvFixture(omni2357PrepareFixture(t))...)
	omni2357ParentVerdict(t, code, out)
}

func runStartThreadRulesChild() {
	omni2357RequireLandlock()
	home, _, outside := omni2357ChildDirsFromEnv()
	done := make(chan int, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		// Instrument check on this clean thread before any rules exist: the
		// probe must succeed here, or nothing this child says means anything.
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

		// The fixed-order leg: the thread the start step ran on, judged
		// immediately, while this goroutine still holds it.
		restricted, perr := omni2357ProbeThreadRestricted(outside)
		if perr != nil {
			fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN after the start: %v\n", perr)
			done <- omni2357ExitInstrument
			return
		}
		if restricted {
			fmt.Fprintln(os.Stderr, "SPEC VIOLATION: the thread the start step ran on still carries the start rules — it was handed back for ordinary work")
			done <- omni2357ExitViolation
			return
		}

		// Ordinary-work leg: locked threads created after the start, each
		// judged while it does its own work.
		violations := make(chan string, 64)
		var wg sync.WaitGroup
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				runtime.LockOSThread()
				defer runtime.UnlockOSThread()
				r, e := omni2357ProbeThreadRestricted(outside)
				switch {
				case e != nil:
					violations <- "instrument: " + e.Error()
				case r:
					violations <- "a working thread created after the start carries the start rules"
				}
			}()
		}
		wg.Wait()
		close(violations)
		// The first violation decides the verdict (each kind exits the child
		// immediately); receiving once instead of ranging says that exactly.
		if v, ok := <-violations; ok {
			if strings.HasPrefix(v, "instrument:") {
				fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN: %s\n", v)
				done <- omni2357ExitInstrument
				return
			}
			fmt.Fprintf(os.Stderr, "SPEC VIOLATION: %s\n", v)
			done <- omni2357ExitViolation
			return
		}
		fmt.Fprintln(os.Stderr, "no working thread carries the start rules")
		done <- omni2357ExitOK
	}()
	os.Exit(<-done)
}

// omni2357ChildEnvFixture is the extra env the parent hands each child so
// the child finds the fixture tree.
func omni2357ChildEnvFixture(home, project, outside string) []string {
	return []string{
		omni2357EnvHome + "=" + home,
		omni2357EnvProject + "=" + project,
		omni2357EnvOutside + "=" + outside,
	}
}

// ---------------------------------------------------------------------------
// After the same start, an outgoing connection to a local port outside
// 53/80/443 works from ordinary threads.
// ---------------------------------------------------------------------------

// omni2357PortIsListed reports whether port is inside the start rules'
// port allow-list: 53/80/443, the dev-server range and the gateway port the
// child's config carries.
func omni2357PortIsListed(port int) bool {
	if port == 53 || port == 80 || port == 443 || port == omni2357GatewayPort {
		return true
	}
	return port >= int(omni2357DevServerPortRange.Min()) && port <= int(omni2357DevServerPortRange.Max())
}

// omni2357DialOnce performs one full TCP round trip against addr and returns
// the dial error, if any.
func omni2357DialOnce(addr string) error {
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return err
	}
	if _, err := conn.Write([]byte{'x'}); err != nil {
		conn.Close()
		return fmt.Errorf("write on connection: %w", err)
	}
	buf := make([]byte, 1)
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Read(buf); err != nil {
		conn.Close()
		return fmt.Errorf("read on connection: %w", err)
	}
	if err := conn.Close(); err != nil {
		return fmt.Errorf("close: %w", err)
	}
	return nil
}

// TestGatewaySandboxStartConnectToUnlistedLocalPortWorks runs the real start
// step in a child process with a local listener on a port outside
// 53/80/443, then connects from the thread the start ran on and from eight
// parallel ordinary threads: after the start step a connection to such a
// port works from ordinary threads. On the unfixed code a restricted thread
// refuses the connect and this test fails.
func TestGatewaySandboxStartConnectToUnlistedLocalPortWorks(t *testing.T) {
	if os.Getenv(omni2357ConnectPortChildEnv) == "1" {
		runStartConnectPortChild()
		return // unreachable — the child ends in os.Exit
	}
	if sandbox.ProbeLandlockABI() <= 0 {
		t.Fatalf("NOT RUN: this kernel has no Landlock (ABI v%d); the row is not judged and never reads as green",
			sandbox.ProbeLandlockABI())
	}
	if sandbox.ProbeLandlockABI() < 4 {
		t.Fatalf("NOT RUN: Landlock ABI v%d < v4 — this kernel enforces no connect port list, so the row cannot be judged here",
			sandbox.ProbeLandlockABI())
	}
	code, out := omni2357RunChild(t, omni2357ConnectPortChildEnv, "1", omni2357ChildEnvFixture(omni2357PrepareFixture(t))...)
	omni2357ParentVerdict(t, code, out)
}

func runStartConnectPortChild() {
	omni2357RequireLandlock()
	if sandbox.ProbeLandlockABI() < 4 {
		fmt.Fprintf(os.Stderr, "NOT RUN: Landlock ABI v%d < v4 — no connect port list on this kernel\n", sandbox.ProbeLandlockABI())
		os.Exit(omni2357ExitNotRun)
	}
	home, _, outside := omni2357ChildDirsFromEnv()

	// The local server the start rules do not know: bound BEFORE the start
	// step, on a kernel-chosen port that must sit outside the allow-list.
	// If the kernel hands out a listed port the listener is rebuilt — the
	// row refuses to test a port the rules allow.
	var ln net.Listener
	var port int
	for attempt := 0; attempt < 8; attempt++ {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			fmt.Fprintf(os.Stderr, "environment error: local listener: %v\n", err)
			os.Exit(omni2357ExitEnv)
		}
		ta, ok := l.Addr().(*net.TCPAddr)
		if !ok {
			fmt.Fprintln(os.Stderr, "environment error: listener address is not a TCP address")
			os.Exit(omni2357ExitEnv)
		}
		p := ta.Port
		if !omni2357PortIsListed(p) {
			ln, port = l, p
			break
		}
		l.Close()
	}
	if ln == nil {
		fmt.Fprintln(os.Stderr, "environment error: the kernel only offered ports the start rules allow-list")
		os.Exit(omni2357ExitEnv)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				buf := make([]byte, 1)
				c.SetReadDeadline(time.Now().Add(5 * time.Second))
				if n, _ := c.Read(buf); n == 1 {
					c.Write(buf)
				}
				c.Close()
			}(c)
		}
	}()
	addr := fmt.Sprintf("127.0.0.1:%d", port)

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

		// Fixed-order leg: the dial runs on the thread the start step ran
		// on — an ordinary thread of the pool, exactly the case the issue
		// reports.
		if err := omni2357DialOnce(addr); err != nil {
			fmt.Fprintf(os.Stderr, "SPEC VIOLATION: connect to local port %d (outside 53/80/443) refused after the start step: %v\n", port, err)
			done <- omni2357ExitViolation
			return
		}

		// Ordinary-threads leg: eight parallel dials from fresh goroutines.
		dialErrs := make(chan error, 8)
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				dialErrs <- omni2357DialOnce(addr)
			}()
		}
		wg.Wait()
		close(dialErrs)
		for err := range dialErrs {
			if err != nil {
				fmt.Fprintf(os.Stderr, "SPEC VIOLATION: a parallel connect to local port %d failed after the start step: %v\n", port, err)
				done <- omni2357ExitViolation
				return
			}
		}
		fmt.Fprintf(os.Stderr, "connects to local port %d work from ordinary threads after the start step\n", port)
		done <- omni2357ExitOK
	}()
	os.Exit(<-done)
}

// ---------------------------------------------------------------------------
// Omnipus itself calls a model on a port outside 53/80/443, many calls at
// once, on a fresh start, through the program's real model call. The test
// must see the first refusal itself — not a later success after the
// 2s/5s/10s/20s/40s retry ladder (pkg/providers/retry_plan.go) — so it
// asserts per-call latency under the first ladder step and that the local
// server saw exactly one request per call.
// ---------------------------------------------------------------------------

const (
	omni2357ModelCallChildEnv = "OMNIPUS_2357_MODEL_CALL_CHILD"
	omni2357ModelCallsAtOnce  = 8
	// omni2357FirstRetryLadderStepSeconds is the first rung of the model
	// call retry ladder (2s, pkg/providers/retry_plan.go). A call that
	// needed a retry cannot finish under it, so latency under this bound
	// plus an exact server-side request count is what keeps a later
	// success from masking the first refusal.
	omni2357FirstRetryLadderStepSeconds = 2
)

// omni2357ModelReplyBody is a minimal OpenAI-compatible chat completion, the
// shape the program's provider client accepts for a plain reply.
const omni2357ModelReplyBody = `{"object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"row-10 answer"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`

// TestGatewaySandboxStartModelCallOnUnlistedLocalPortWorks drives a small
// local model server bound to a port the start rules do not list. The test
// has two legs. The fixed-order leg opens the TCP connection itself, on
// the thread the start step ran on — an own dial, because Go's HTTP client
// opens its connections in another goroutine, on whatever thread the
// scheduler picks, so a plain model call would not reliably run its
// connect on the judged thread at all. The refusal must show there, not be
// smoothed away by a later retry. The parallel leg drives the program's
// real provider client, many calls at once from ordinary threads: every
// call must succeed on its first attempt, under the first rung of the
// 2s/5s/10s/20s/40s retry ladder, with exactly one server request per
// call. The counts catch a repeat that reached the server; a first
// attempt the kernel refuses never reaches it, so the 2-second first rung
// is what catches that case being retried. Expected values: the issue,
// plus the retry ladder from pkg/providers/retry_plan.go.
func TestGatewaySandboxStartModelCallOnUnlistedLocalPortWorks(t *testing.T) {
	if os.Getenv(omni2357ModelCallChildEnv) == "1" {
		runStartModelCallChild()
		return // unreachable — the child ends in os.Exit
	}
	if sandbox.ProbeLandlockABI() <= 0 {
		t.Fatalf("NOT RUN: this kernel has no Landlock (ABI v%d); the row is not judged and never reads as green",
			sandbox.ProbeLandlockABI())
	}
	if sandbox.ProbeLandlockABI() < 4 {
		t.Fatalf("NOT RUN: Landlock ABI v%d < v4 — this kernel enforces no connect port list, so the row cannot be judged here",
			sandbox.ProbeLandlockABI())
	}
	code, out := omni2357RunChild(t, omni2357ModelCallChildEnv, "1", omni2357ChildEnvFixture(omni2357PrepareFixture(t))...)
	omni2357ParentVerdict(t, code, out)
}

func runStartModelCallChild() {
	omni2357RequireLandlock()
	if sandbox.ProbeLandlockABI() < 4 {
		fmt.Fprintf(os.Stderr, "NOT RUN: Landlock ABI v%d < v4 — no connect port list on this kernel\n", sandbox.ProbeLandlockABI())
		os.Exit(omni2357ExitNotRun)
	}
	home, _, outside := omni2357ChildDirsFromEnv()

	var mu sync.Mutex
	requestCount := 0
	acceptCount := 0
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		requestCount++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, omni2357ModelReplyBody)
	}))
	srv.Listener = &omni2357CountingListener{Listener: srv.Listener, mu: &mu, n: &acceptCount}
	srv.Start()
	defer srv.Close()
	modelAddr, ok := srv.Listener.Addr().(*net.TCPAddr)
	if !ok {
		fmt.Fprintln(os.Stderr, "environment error: model server address is not a TCP address")
		os.Exit(omni2357ExitEnv)
	}
	modelPort := modelAddr.Port
	if omni2357PortIsListed(modelPort) {
		fmt.Fprintf(os.Stderr, "environment error: the local model server got port %d, which the start rules allow-list\n", modelPort)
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
		if err := omni2357ApplySandbox("enforce", home); err != nil {
			fmt.Fprintf(os.Stderr, "START FAILED on a capable kernel: %v\n", err)
			done <- omni2357ExitViolation
			return
		}

		// Fixed-order leg: the connect syscall itself runs on the thread
		// the start step ran on — an own dial (see
		// omni2357DialModelAddr), not the provider client. The leg reports
		// its own count and never ends the run: the real model calls below
		// run whatever this leg shows, and the verdict at the end lists
		// every reason together.
		dialCtx, cancelDial := context.WithTimeout(context.Background(), 10*time.Second)
		dialErr := omni2357DialModelAddr(dialCtx, fmt.Sprintf("127.0.0.1:%d", modelPort))
		cancelDial()
		ownDialOK := dialErr == nil
		if ownDialOK {
			fmt.Fprintln(os.Stderr, "LEG own-dial: tried=1 refused=0")
		} else {
			fmt.Fprintf(os.Stderr, "LEG own-dial: tried=1 refused=1 (%v)\n", dialErr)
		}

		// Real model calls, many at once, from ordinary threads: every call
		// gets its own provider client, so its TCP connection to the local
		// server is its own — a repeat that reached the server shows up as
		// an extra accepted connection, a number, not a stopwatch guess. A
		// first attempt the kernel refuses never reaches the server and
		// adds nothing here; the 2-second limit is what catches that case.
		// This
		// leg is a regression guard, and on the unfixed code it was not
		// refused even once: 0 of 160 calls over twenty runs, because the
		// provider client's connects run on ordinary threads, which the
		// unfixed code leaves clean. The unfixed refusal of this row is the
		// own dial above — this leg pins the calls' first-attempt success
		// and the exact request and connection counts, and must never be
		// read as the proof of the fix.
		type omni2357CallOutcome struct {
			err error
			lat time.Duration
		}
		outcomes := make([]omni2357CallOutcome, omni2357ModelCallsAtOnce)
		var wg sync.WaitGroup
		for i := 0; i < omni2357ModelCallsAtOnce; i++ {
			wg.Add(1)
			go func(n int) {
				defer wg.Done()
				p, perr := newOmni2357ModelProvider(srv.URL)
				if perr != nil {
					outcomes[n] = omni2357CallOutcome{err: fmt.Errorf("model provider: %w", perr)}
					return
				}
				cstart := time.Now()
				err := omni2357CallModel(p)
				outcomes[n] = omni2357CallOutcome{err: err, lat: time.Since(cstart)}
			}(i)
		}
		wg.Wait()
		refused := 0
		for _, o := range outcomes {
			if o.err != nil {
				refused++
			}
		}
		fmt.Fprintf(os.Stderr, "LEG provider: tried=%d refused=%d\n", omni2357ModelCallsAtOnce, refused)

		// The server-side counts, read once after every call is done: one
		// request per call, and one accepted connection per call plus the
		// own dial when it worked. A count above that means a repeat
		// reached the server — a retry after something short of a kernel
		// refusal, which this row does not accept; a refused first attempt
		// never reaches the server, and the 2-second limit is what catches
		// that case.
		mu.Lock()
		saw := requestCount
		acc := acceptCount
		mu.Unlock()
		wantConns := omni2357ModelCallsAtOnce
		if ownDialOK {
			wantConns++
		}
		fmt.Fprintf(os.Stderr, "LEG server: requests=%d connections_accepted=%d (own dial included: %v)\n", saw, acc, ownDialOK)

		// The verdict comes at the end, with every leg's reason together:
		// no leg ends the run, so a refusal in one can never hide the
		// others. Each reason keeps its own message.
		var reasons []string
		if dialErr != nil {
			reasons = append(reasons, fmt.Sprintf("a connect to the model server on local port %d was refused on the start thread after the start step: %v", modelPort, dialErr))
		}
		for _, o := range outcomes {
			if o.err != nil {
				reasons = append(reasons, fmt.Sprintf("a parallel model call failed after the start step: %v", o.err))
			}
		}
		for _, o := range outcomes {
			if o.err == nil && o.lat >= omni2357FirstRetryLadderStepSeconds*time.Second {
				reasons = append(reasons, fmt.Sprintf("a parallel model call took %.2fs — at or past the first retry step (%ds); a first refusal may be hidden behind a retry", o.lat.Seconds(), omni2357FirstRetryLadderStepSeconds))
			}
		}
		if saw != omni2357ModelCallsAtOnce {
			reasons = append(reasons, fmt.Sprintf("the local model server saw %d requests, want exactly %d (one per call)", saw, omni2357ModelCallsAtOnce))
		}
		if acc != wantConns {
			reasons = append(reasons, fmt.Sprintf("the local model server accepted %d connections, want exactly %d (one per call, plus the own dial when it worked)", acc, wantConns))
		}
		if len(reasons) > 0 {
			for _, r := range reasons {
				fmt.Fprintf(os.Stderr, "SPEC VIOLATION: %s\n", r)
			}
			done <- omni2357ExitViolation
			return
		}
		fmt.Fprintf(os.Stderr, "all legs clean after the start step: the connect on the start thread worked and %d real model calls to local port %d all succeeded on the first attempt\n", omni2357ModelCallsAtOnce, modelPort)
		done <- omni2357ExitOK
	}()
	os.Exit(<-done)
}
