//go:build linux

// Issue #2357 — the error paths of the start step keep their meaning while
// the fix changes the threading around it. A ruleset rejection falls back
// (the kernel cannot deliver the requested rights mask, so the boot keeps
// serving with application-level enforcement and says so), and any other
// apply error stops the start (the caller aborts boot). Errors must come
// back unchanged — including the ruleset-rejection sentinel on the
// fall-back path and a boot abort for the rest.
//
// The kernel-level fault is simulated at the backend boundary — the unit
// under test is the start step's error handling, and a real kernel cannot be
// made to reject a ruleset on demand. The fakes below do nothing at kernel
// level, so this file changes no thread state and runs in the test process.
// These tests pass on the current code and must keep passing: they are the
// regression guard that the new threading does not change what errors mean.

package gateway

import (
	"errors"
	"fmt"
	"os/exec"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// omni2357FakeLinuxBackend is a Linux-shaped backend whose ApplyWithMode
// returns a canned error. It implements the same narrow interface the start
// step uses for the real LinuxBackend.
type omni2357FakeLinuxBackend struct {
	applyErr error
}

func (b *omni2357FakeLinuxBackend) Name() string { return "omni2357-fake" }

func (b *omni2357FakeLinuxBackend) Available() bool { return true }

func (b *omni2357FakeLinuxBackend) Apply(_ sandbox.SandboxPolicy) error { return b.applyErr }

func (b *omni2357FakeLinuxBackend) ApplyToCmd(_ *exec.Cmd, _ sandbox.SandboxPolicy) error { return nil }

func (b *omni2357FakeLinuxBackend) ApplyWithMode(_ sandbox.SandboxPolicy, _ sandbox.Mode) error {
	return b.applyErr
}

// omni2357ErrorPathOptions builds the start-step options for the error-path
// tests and returns the turn-policy-base restore, so these tests leave the
// registered turn-policy base exactly as they found it.
func omni2357ErrorPathOptions(t *testing.T, backend *omni2357FakeLinuxBackend) (SandboxApplyOptions, func()) {
	t.Helper()
	prevBase, prevOK := sandbox.RegisteredTurnPolicyBase()
	cfg := &config.Config{}
	cfg.Sandbox.Mode = config.SandboxMode("enforce")
	opts := SandboxApplyOptions{
		CLIMode:  "",
		Cfg:      cfg,
		HomePath: t.TempDir(),
		Backend:  backend,
		GetEnv:   func(string) string { return "" },
	}
	restore := func() {
		if prevOK {
			sandbox.RegisterTurnPolicyBase(&prevBase)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	}
	return opts, restore
}

// TestIssue2357_RulesetRejectedStillFallsBack asserts the fall-back path: a
// ruleset rejection from the kernel side degrades the start to the
// application-level backend — applySandbox returns no error, the result
// names the fallback backend, the requested mode is preserved, and the
// degradation is recorded in the result notes.
func TestIssue2357_RulesetRejectedStillFallsBack(t *testing.T) {
	sentinel := fmt.Errorf("%w: ruleset rejected by omni2357 fake kernel", sandbox.ErrLandlockRulesetRejected)
	opts, restore := omni2357ErrorPathOptions(t, &omni2357FakeLinuxBackend{applyErr: sentinel})
	defer restore()

	result, err := applySandbox(opts)
	if err != nil {
		t.Fatalf("applySandbox returned an error for a ruleset rejection; the fall-back path must keep serving: %v", err)
	}
	if result == nil {
		t.Fatal("applySandbox returned a nil result for a ruleset rejection")
	}
	fallbackName := sandbox.NewFallbackBackend().Name()
	if result.BackendName != fallbackName {
		t.Errorf("result.BackendName = %q, want %q (the fall-back backend after a ruleset rejection)", result.BackendName, fallbackName)
	}
	if result.Mode != sandbox.ModeEnforce {
		t.Errorf("result.Mode = %q, want %q (the requested mode survives the degrade)", result.Mode, sandbox.ModeEnforce)
	}
	if len(result.ApplyState.ExtraNotes) == 0 {
		t.Error("ApplyState.ExtraNotes is empty; the degradation must be recorded for the operator surfaces")
	}
}

// TestIssue2357_OtherApplyErrorStillStopsTheStart asserts the stop path: any
// apply error that is not a ruleset rejection comes back unchanged and is
// NOT treated as a degrade — the caller must abort the start.
func TestIssue2357_OtherApplyErrorStillStopsTheStart(t *testing.T) {
	boom := errors.New("omni2357 apply boom")
	opts, restore := omni2357ErrorPathOptions(t, &omni2357FakeLinuxBackend{applyErr: boom})
	defer restore()

	result, err := applySandbox(opts)
	if err == nil {
		t.Fatal("applySandbox returned no error for a non-ruleset apply failure; this must stop the start, not degrade")
	}
	if !errors.Is(err, boom) {
		t.Errorf("the apply error did not come back unchanged (errors.Is fails): %v", err)
	}
	if errors.Is(err, sandbox.ErrLandlockRulesetRejected) {
		t.Errorf("a non-ruleset error was classified as a ruleset rejection: %v — the two error paths must stay distinct", err)
	}
	if result == nil {
		t.Error("applySandbox returned a nil result alongside the error; the result stays populated so the caller can inspect what was attempted")
	}
}
