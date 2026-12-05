package gateway

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// oracle: CA110: every boot-available method reads named deps, never API;
// boot ReconcileMCP is a nil-error no-op. Nil API makes an unchecked read fail.
func TestB6BootReconcileMCPNoAPIIsNoOp(t *testing.T) {
	t.Log("oracle: CA110: real boot Host has nil API; boot MCP no-op must neither panic nor return an unavailable error")
	cfg := config.DefaultConfig()
	h := newBootPackageHost(packageHostDeps{config: func() *config.Config { return cfg }, api: nil})
	// oracle: CA ruling 120 / BE1 f73ff4a09 constructor: static return type is now *packageHost; runtime check kept only so no assertion is removed.
	concrete, ok := any(h).(*packageHost)
	require.True(t, ok, "exercise the real production boot constructor")
	require.Nil(t, concrete.d.api, "no running API in boot deps")
	// oracle: lead brief / BE1 a->d (field a removed from packageHost and packageWorkspaceAccess, BE1 production commit follows); existing behavior oracle retained.
	require.Nil(t, concrete.d.api, "no legacy request API on boot Host")
	require.Nil(t, concrete.d.mcp, "fixture represents boot before MCP starts")
	require.NotPanics(t, func() {
		require.NoError(t, h.ReconcileMCP(), "CA110: missing boot MCP pass is a successful no-op")
	})
	require.Same(t, cfg, h.RunningConfig(), "the same boot config remains in place")
}

// oracle: lead boot Run weak spot + newBootPackageHost contract: nil run is
// replaced once by the constructor, not by a fresh equal RunContext per call.
func TestB6BootNilRunReusesConstructorContext(t *testing.T) {
	t.Log("oracle: constructor RunContext contract: nil run seeds one non-nil pointer reused by every Run call")
	cfg := config.DefaultConfig()
	h := newBootPackageHost(packageHostDeps{config: func() *config.Config { return cfg }, run: nil, api: nil})
	// oracle: CA ruling 120 / BE1 f73ff4a09 constructor: static return type is now *packageHost; runtime check kept only so no assertion is removed.
	concrete, ok := any(h).(*packageHost)
	require.True(t, ok, "inspect actual constructor state before invoking Run")
	seeded := concrete.d.run
	require.NotNil(t, seeded, "constructor must seed nil run before the first Run call")
	require.Same(t, seeded, concrete.run, "constructor's dependency and Host field share the one context")
	for i := 0; i < 3; i++ {
		require.Same(t, seeded, h.Run(), "Run call %d must return the constructor-seeded pointer", i+1)
	}
	seeded.Op = omnpkg.RunOpRecover
	require.Same(t, seeded, h.Run(), "same context after updating the constructor's seeded facts")
	require.Equal(t, omnpkg.RunOpRecover, h.Run().Op, "Run must not replace the seeded facts with an empty value")
}

// oracle: CA119 conditions 1/3 and amended B6 RQ2: every unfinished journal,
// including non-gateway errors, is retried once and only once in this start.
func TestB6BootRecoveryOtherErrorStaysIncompleteAfterTwoAttempts(t *testing.T) {
	t.Log("oracle: CA119.3 + amended RQ2: other-error journal remains rollback_incomplete after exactly two attempts")
	t.Fatal("BLOCKED: production startup pass-2 recovery hookup not implemented at 41df160e6 — required by CA119.3/B6 RQ2: drive one real start, count two failing attempts for a non-ErrNeedsRunningGateway journal, reopen it as rollback_incomplete before listener; BE1 hookup needed")
}

// oracle: CA119 condition 1: the one startup calls recovery exactly twice,
// never loops until success and never retries a settled journal in pass 2.
func TestB6BootRecoveryExactlyOneExtraPassNeverLoops(t *testing.T) {
	t.Log("oracle: CA119.1 + amended RQ2: exactly one extra recovery pass, never an unbounded retry loop")
	t.Fatal("BLOCKED: production startup pass-2 recovery hookup not implemented at 41df160e6 — required by CA119.1/B6 RQ2: observe real recovery attempts through listener bind and require exactly two for a still-failing journal and one for a pass-1 terminal control; BE1 hookup needed")
}

// oracle: CA119 condition 2: one start is distinguishable from two starts in
// the operator log. A source-token match or test-authored log is not proof.
func TestB6BootRecoverySecondPassLogSaysPass2(t *testing.T) {
	t.Log("oracle: CA119.2: second-pass recovery's real operator log explicitly says pass 2")
	t.Fatal("BLOCKED: production startup pass-2 recovery/log hookup not implemented at 41df160e6 — required by CA119.2/B6 RQ2: capture the real second-pass log during one startup and assert pass 2; BE1 hookup needed")
}

// oracle: CA119 condition 2: audit identifies pass 2 independently of the
// operator log; a log label alone cannot satisfy the audit requirement.
func TestB6BootRecoverySecondPassAuditSaysPass2(t *testing.T) {
	t.Log("oracle: CA119.2: second-pass recovery's real persisted audit entry explicitly says pass 2")
	t.Fatal("BLOCKED: production startup pass-2 recovery/audit hookup not implemented at 41df160e6 — required by CA119.2/B6 RQ2: reopen the real audit after one startup and assert its second-pass entry says pass 2; BE1 hookup needed")
}
