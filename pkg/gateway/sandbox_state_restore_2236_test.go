// sandbox_state_restore_2236_test.go — guard for issue #2236: gateway boot
// tests that run through testutil.StartTestGateway boot the real server, and
// the boot path writes the process-wide sandbox turn-policy base
// (pkg/sandbox/turn_policy.go turnPolicyBase, written via
// sandbox.RegisterTurnPolicyBase from pkg/gateway/sandbox_apply.go):
// an enforcing boot registers the operator's TurnPolicyInput, a permissive or
// degraded boot unregisters it (registers nil), and nothing unregisters or
// re-registers anything when the test gateway stops. A test running after
// such a boot then starts from a different base than when it runs alone.
//
// This guard plants a sentinel base — the same shape an enforcing boot
// registers — boots the gateway through the shared helper with the sandbox
// explicitly permissive (the boot then clears the base on every machine:
// the permissive branch registers nil, and so does the degraded branch when
// the kernel cannot apply Landlock), and asserts in cleanup, after the
// helper's own teardown, that the base is exactly what it planted. Against
// the unfixed helper the boot clears the base and leaves it cleared, so the
// assertion fails naming the leak. Traces to #2236.
//
// The guard deliberately uses permissive, not enforce: permissive is
// audit-only, so the boot leaves no enforcing kernel state behind in this
// test process, while still exercising the same registration seam an
// enforcing boot writes (an enforcing boot would additionally confine this
// process — kernel rulesets themselves cannot be unregistered from test
// code; the registered base, the issue's seam, can).
package gateway

import (
	"reflect"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// turnPolicyBaseEqual2236 compares two registered bases. WarnFn is compared
// by code pointer: reflect.DeepEqual treats every non-nil func pair as
// unequal, but a correct restoration legitimately carries the same func
// reference through RegisterTurnPolicyBase's defensive copy.
func turnPolicyBaseEqual2236(a, b sandbox.TurnPolicyInput) bool {
	if (a.WarnFn == nil) != (b.WarnFn == nil) {
		return false
	}
	if a.WarnFn != nil &&
		reflect.ValueOf(a.WarnFn).Pointer() != reflect.ValueOf(b.WarnFn).Pointer() {
		return false
	}
	a.WarnFn, b.WarnFn = nil, nil
	return reflect.DeepEqual(a, b)
}

func Test2236GatewayBootRestoresTurnPolicyBase(t *testing.T) {
	// The sentinel mirrors what an enforcing boot registers
	// (pkg/gateway/sandbox_apply.go as.registerTurnPolicyBase(true)).
	sentinel := sandbox.TurnPolicyInput{
		HomePath:         "/test-2236-sentinel-home",
		Model:            sandbox.FilesystemModelConfined,
		AllowedPaths:     []string{"/test-2236-allowed"},
		AllowedExecPaths: []string{"/test-2236-exec"},
		BindPorts:        []uint16{42236},
		ConnectPorts:     []uint16{52236},
		WarnFn:           func(msg string, path string) {},
	}
	sandbox.RegisterTurnPolicyBase(&sentinel)
	before, beforeOK := sandbox.RegisteredTurnPolicyBase()
	if !beforeOK {
		t.Fatal("#2236 precondition: sentinel base not installed immediately after RegisterTurnPolicyBase")
	}

	// The guard's own teardown runs last (registered first, LIFO): whatever
	// the assertion found, leave the process at "no base" so this guard
	// cannot leak its own sentinel into other tests.
	t.Cleanup(func() {
		sandbox.RegisterTurnPolicyBase(nil)
	})

	// Registered BEFORE StartTestGateway so LIFO runs it after the helper's
	// gateway Close and stderr cleanups — it observes exactly what a test
	// running after this one would see.
	t.Cleanup(func() {
		after, afterOK := sandbox.RegisteredTurnPolicyBase()
		if afterOK != beforeOK {
			t.Errorf("#2236: gateway boot left the process-wide turn-policy base uninstalled, want installed — the state planted before boot was not restored (before=%+v)", before)
			return
		}
		if !turnPolicyBaseEqual2236(before, after) {
			t.Errorf("#2236: gateway boot left the process-wide turn-policy base changed and did not restore it: before=%+v after=%+v", before, after)
		}
	})

	gw := testutil.StartTestGateway(t,
		testutil.WithAllowEmpty(),
		testutil.WithSandboxConfig(config.OmnipusSandboxConfig{Mode: config.SandboxModePermissive}))
	_ = gw

	// Leak-path proof: a permissive boot unregisters the base while the
	// gateway is up (the permissive branch registers nil; the degraded
	// branch does the same on a kernel that cannot apply Landlock). If this
	// stops holding, this test no longer exercises #2236's leak and must be
	// revisited, not quietly kept green.
	if _, duringOK := sandbox.RegisteredTurnPolicyBase(); duringOK {
		t.Errorf("#2236 leak-path check: expected the permissive boot to unregister the turn-policy base while the gateway is up; base still installed — this run does not exercise the leak this guard exists for")
	}
}

// Test2236BaseZeroAfterLeakers2236 is the second #2236 proof: selected with an
// ordered -run regex AFTER the four tests that boot applySandbox directly
// (TestApplySandbox_FallbackBackend_LogsDegradedWhenEnforceRequested,
// TestApplySandbox_SecretSetLog_Linux_Enforce_Protected,
// TestApplySandbox_SecretSetLog_Linux_Permissive_UNPROTECTED,
// TestApplySandbox_SecretSetLog_ModelIncludedInBothVariants), it asserts the
// process-wide sandbox state is back at the zero state once they ended — each
// of them restores what it changed at cleanup. Two pieces of state are
// checked: the turn-policy base (an enforcing call registers; permissive and
// degraded paths unregister) and the component startup-grants record (CA
// 15:17Z: the enforce + confined path stores one for the whole process,
// pkg/gateway/sandbox_apply.go:835-837 and :519-524; nothing but an explicit
// SetStartupGrants(nil) clears it).
// This file sorts after both leaker files, so declaration order runs this
// test last; the proof job records the actual order with -v.
func Test2236BaseZeroAfterLeakers2236(t *testing.T) {
	if sandbox.TurnPolicyBaseInstalled() {
		base, _ := sandbox.RegisteredTurnPolicyBase()
		t.Errorf("#2236: the process-wide turn-policy base is installed after the four applySandbox boot tests ran; want the zero state (nothing registered). residue=%+v", base)
	}
	if component.StartupGrantsActive() {
		t.Errorf("#2236: component startup grants are still active after the four applySandbox boot tests ran; want inactive (no record stored) — the enforce + confined path leaves its record for the whole process and a later Office/PDF preview test would be refused")
	}
}
