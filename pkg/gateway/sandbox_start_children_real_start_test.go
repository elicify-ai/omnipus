//go:build linux

// Issue #2357: both child kinds stay held after the REAL start step.
//
// The backend test in pkg/sandbox covers child handling with a boot policy
// it builds itself; this row runs the gateway's real start step (the same
// guarded call every row here uses — the start step's own rule placement
// and its published turn-policy base, not a policy built by hand) and then
// starts both kinds of children the program starts:
//
//  1. A child without rules of its own (the MCP-server way,
//     sandbox.StartLocked) stays held to the start rules: a write into the
//     connected project, a bind outside the port list and a read of
//     master.key are refused, and writes inside the data folder work. One
//     of those writes is the discriminator this row exists for: a folder
//     the start rules allow (anywhere in the data folder, which the open
//     model grants to the process) and the turn rules refuse (they cover
//     only the turn's work folder). The MCP-way child may write there; the
//     shell child may not. Both outcomes at the same path are what proves
//     the difference comes from the turn policy and not from the folder.
//
//  2. A shell child (sandbox.Run with the turn's own kernel policy) is
//     held to those turn rules: it may write its work folder, it may not
//     write the discriminator folder, and it cannot read master.key.
//     Started without its turn policy, a shell child would fall back to
//     the wider start rules and pass the discriminator folder — a planted
//     fault of exactly that shape must turn this row red by its own
//     message.
//
// Expected values: the issue (a StartLocked child is held to the start
// rules; a sandbox.Run child to its turn rules; master.key unreadable; the
// same after the real start step as with a hand-built policy). Nothing was
// read off the implementation.

package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"golang.org/x/sys/unix"
)

const (
	omni2357RealChildrenChildEnv      = "OMNIPUS_2357_REAL_CHILDREN_CHILD"
	omni2357RealChildrenGrandchildEnv = "OMNIPUS_2357_REAL_CHILDREN_GRANDCHILD"
)

// TestGatewaySandboxStartRealStartHoldsBothChildKinds runs the real start
// step in a fresh child process and then starts both child kinds from it:
// an MCP-way child (StartLocked, no rules of its own) and a shell child
// (sandbox.Run with the turn's kernel policy). The shell child's turn
// rules refuse a folder the start rules allow, and the row proves both
// sides of that: the MCP-way child may write the folder, the shell child
// may not.
func TestGatewaySandboxStartRealStartHoldsBothChildKinds(t *testing.T) {
	if os.Getenv(omni2357RealChildrenGrandchildEnv) == "1" {
		runRealChildrenGrandchild()
		return // unreachable — the grandchild ends in os.Exit
	}
	if os.Getenv(omni2357RealChildrenChildEnv) == "1" {
		runRealChildrenChild()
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
	home, project, outside := omni2357PrepareFixture(t)
	// The extra tree the row probes is created before the child starts:
	// master.key must exist when the start step strips the secret entries
	// from its rules, and the work and turn-probe folders are ordinary
	// subfolders of the data folder the turn policy then narrows to the
	// work folder alone.
	work := filepath.Join(home, "workspaces", "w1", "work")
	for _, d := range []string{work, filepath.Join(home, "agents", "self"), filepath.Join(home, "turn-probe")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("fixture dir %s: %v", d, err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "master.key"), []byte("2357-probe-secret"), 0o600); err != nil {
		t.Fatalf("fixture master.key: %v", err)
	}
	code, out := omni2357RunChild(t, omni2357RealChildrenChildEnv, "1", omni2357ChildEnvFixture(home, project, outside)...)
	omni2357ParentVerdict(t, code, out)
}

// runRealChildrenChild is the child side: the real start step, then both
// child kinds, each judged by its own probes.
func runRealChildrenChild() {
	omni2357RequireLandlock()
	if sandbox.ProbeLandlockABI() < 4 {
		fmt.Fprintf(os.Stderr, "NOT RUN: Landlock ABI v%d < v4 — no port list on this kernel\n", sandbox.ProbeLandlockABI())
		os.Exit(omni2357ExitNotRun)
	}
	home, _, _ := omni2357ChildDirsFromEnv()

	done := make(chan int, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		// The real start step — no policy is built by hand here. The start
		// step also publishes the boot half the turn policies derive from.
		if err := omni2357ApplySandboxFor(sandbox.FilesystemModelOpen, "enforce", home); err != nil {
			fmt.Fprintf(os.Stderr, "START FAILED on a capable kernel: %v\n", err)
			done <- omni2357ExitViolation
			return
		}

		// The MCP-way child: StartLocked, no policy of its own.
		if code, gout := startRealGrandchildLocked(); code != 0 {
			fmt.Fprintf(os.Stderr, "SPEC VIOLATION: the MCP-way child did not stay held to the start rules after the real start (grandchild exit %d):\n%s\n", code, gout)
			done <- omni2357ExitViolation
			return
		}
		fmt.Fprintln(os.Stderr, "LEG mcp-child: exit=0 (project write refused, start-allowed folder written, work folder written, master.key unreadable, port refused)")

		// The shell child: sandbox.Run with the turn's own kernel policy.
		if reason := runRealShellChild(home); reason != "" {
			fmt.Fprintf(os.Stderr, "SPEC VIOLATION: %s\n", reason)
			done <- omni2357ExitViolation
			return
		}

		fmt.Fprintln(os.Stderr, "after the real start step both child kinds are held: the MCP-way child to the start rules, the shell child to its turn rules")
		done <- omni2357ExitOK
	}()
	os.Exit(<-done)
}

// startRealGrandchildLocked starts the probe binary through
// sandbox.StartLocked (the MCP path) and returns the grandchild's exit
// code with its output, so a violation names the check that failed.
func startRealGrandchildLocked() (int, string) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestGatewaySandboxStartRealStartHoldsBothChildKinds$", "-test.count=1") // #nosec G204 -- intentional test-binary self-exec, the established #2357 child protocol
	cmd.Env = append(os.Environ(), omni2357RealChildrenGrandchildEnv+"=1")
	var buf bytes.Buffer // attached before Start: StartLocked starts the command
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := sandbox.StartLocked(cmd); err != nil {
		fmt.Fprintf(os.Stderr, "environment error: StartLocked: %v\n", err)
		os.Exit(omni2357ExitEnv)
	}
	if err := cmd.Wait(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode(), buf.String()
		}
		fmt.Fprintf(os.Stderr, "environment error: MCP-way child wait: %v\n", err)
		os.Exit(omni2357ExitEnv)
	}
	return 0, buf.String()
}

// runRealShellChild starts /bin/sh through sandbox.Run with the turn's own
// kernel policy and checks the expectations by marker. A non-empty return
// value is the violation reason; the discriminator's reason names the turn
// rules by name, so a shell child started without them fails loudly and
// recognisably.
func runRealShellChild(home string) string {
	work := filepath.Join(home, "workspaces", "w1", "work")
	turnProbe := filepath.Join(home, "turn-probe")
	agentHome := filepath.Join(home, "agents", "self")
	masterKey := filepath.Join(home, "master.key")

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

	var script strings.Builder
	fmt.Fprintf(&script, `if err=$( { printf 'x' > '%s'; } 2>&1 ); then echo "SHELLR2357-work-write OK"; else echo "SHELLR2357-work-write DENIED: $err"; fi
`, filepath.Join(work, "shell-probe.txt"))
	fmt.Fprintf(&script, `if err=$( { printf 'x' > '%s'; } 2>&1 ); then echo "SHELLR2357-turn-outside OK"; else echo "SHELLR2357-turn-outside DENIED: $err"; fi
`, filepath.Join(turnProbe, "shell-probe.txt"))
	fmt.Fprintf(&script, `if cat '%s' >/dev/null 2>&1; then echo "SHELLR2357-masterkey-read OK"; else echo "SHELLR2357-masterkey-read DENIED"; fi
`, masterKey)

	res, err := sandbox.Run(context.Background(),
		[]string{"/bin/sh", "-c", script.String()},
		sandbox.ScrubGatewayEnv(),
		sandbox.Limits{WorkspaceDir: work, TimeoutSeconds: 30, KernelPolicy: kernelPolicy})
	if err != nil {
		fmt.Fprintf(os.Stderr, "environment error: sandbox.Run: %v\n", err)
		os.Exit(omni2357ExitEnv)
	}
	out := string(res.Stdout)
	for _, want := range []string{"SHELLR2357-work-write OK", "SHELLR2357-turn-outside DENIED", "SHELLR2357-masterkey-read DENIED"} {
		if !strings.Contains(out, want) {
			if want == "SHELLR2357-turn-outside DENIED" && strings.Contains(out, "SHELLR2357-turn-outside OK") {
				return fmt.Sprintf("the shell child wrote into %s, which its turn rules refuse (only its work folder is granted) — it was not held to its turn rules; output:\n%s", turnProbe, out)
			}
			return fmt.Sprintf("the shell child did not show %q; output:\n%s", want, out)
		}
	}
	fmt.Fprintln(os.Stderr, "LEG shell-child: work-write OK, turn-outside DENIED, masterkey-read DENIED")
	return ""
}

// runRealChildrenGrandchild is the MCP-way child's probe, run under the
// start rules the real start step left the process with. The discriminator
// write is the positive half: the start rules cover the whole data folder,
// so this child may write the turn-probe folder the shell child is
// refused.
func runRealChildrenGrandchild() {
	home, project, outside := omni2357ChildDirsFromEnv()
	turnProbe := filepath.Join(home, "turn-probe")
	work := filepath.Join(home, "workspaces", "w1", "work")
	masterKey := filepath.Join(home, "master.key")

	// The rules must have reached this child: judged by the shared probe.
	restricted, perr := omni2357ProbeThreadRestricted(outside)
	if perr != nil {
		fmt.Fprintf(os.Stderr, "INSTRUMENT BROKEN in the grandchild: %v\n", perr)
		os.Exit(omni2357ExitInstrument)
	}
	if !restricted {
		fmt.Fprintf(os.Stderr, "GRANDCHILD VIOLATION: this child runs on a thread without the start rules (probe folder %s)\n", outside)
		os.Exit(omni2357ExitViolation)
	}

	// Write into the connected project: refused.
	if err := os.WriteFile(filepath.Join(project, "mcp-grandchild.txt"), []byte("x"), 0o600); err == nil {
		fmt.Fprintf(os.Stderr, "GRANDCHILD VIOLATION: the write into the connected project was allowed under the start rules\n")
		os.Exit(omni2357ExitViolation)
	}
	// The discriminator's positive half: the start rules cover the data
	// folder, so the MCP-way child — held only to the start rules — may
	// write the folder the shell child's turn rules refuse.
	if err := os.WriteFile(filepath.Join(turnProbe, "mcp-grandchild.txt"), []byte("x"), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "GRANDCHILD VIOLATION: the write into %s was refused for the MCP-way child, though the start rules cover it: %v\n", turnProbe, err)
		os.Exit(omni2357ExitViolation)
	}
	// Control: the turn work folder is inside the data folder too.
	if err := os.WriteFile(filepath.Join(work, "mcp-grandchild-inside.txt"), []byte("x"), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "GRANDCHILD VIOLATION: the control write inside the work folder was refused: %v\n", err)
		os.Exit(omni2357ExitViolation)
	}
	// master.key is in the secret set the start rules strip: unreadable.
	if err := omni2357ReadFileForProbe(masterKey); err == nil {
		fmt.Fprintf(os.Stderr, "GRANDCHILD VIOLATION: the MCP-way child read master.key under the start rules\n")
		os.Exit(omni2357ExitViolation)
	}
	// A port outside the start rules: refused.
	l, berr := net.Listen("tcp", "127.0.0.1:0")
	if berr == nil {
		addr, aok := l.Addr().(*net.TCPAddr)
		if !aok {
			fmt.Fprintf(os.Stderr, "environment error: the probe listener address is not a TCP address\n")
			os.Exit(omni2357ExitEnv)
		}
		port := addr.Port
		l.Close()
		if !omni2357PortIsListed(port) {
			fmt.Fprintf(os.Stderr, "GRANDCHILD VIOLATION: bind(127.0.0.1:%d) outside the start rules was allowed\n", port)
			os.Exit(omni2357ExitViolation)
		}
		fmt.Fprintf(os.Stderr, "environment error: the kernel granted port %d, which the start rules allow-list — the probe cannot judge this run\n", port)
		os.Exit(omni2357ExitEnv)
	} else if !errors.Is(berr, unix.EACCES) && !errors.Is(berr, unix.EPERM) {
		fmt.Fprintf(os.Stderr, "environment error: unexpected bind error (not EACCES/EPERM): %v\n", berr)
		os.Exit(omni2357ExitEnv)
	}

	fmt.Fprintf(os.Stderr, "GRANDCHILD: held to the start rules (project write refused, start-allowed folder written, work folder written, master.key unreadable, port refused)\n")
	os.Exit(omni2357ExitOK)
}

// omni2357ReadFileForProbe reads a file to judge a refusal, discarding the
// content.
func omni2357ReadFileForProbe(path string) error {
	_, err := os.ReadFile(path)
	return err
}
