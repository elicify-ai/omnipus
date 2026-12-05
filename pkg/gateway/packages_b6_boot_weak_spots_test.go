package gateway

import (
	"encoding/json"
	"path/filepath"
	"strings"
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
	observed := b6ObserveRecoveryBeforeListener(t)
	require.Equal(t, []map[string]string{
		{"op": omnpkg.RunOpRecover, "result": "b6 persistent inverse failure"},
		{"op": omnpkg.RunOpRecover, "result": "b6 persistent inverse failure"},
	}, b6RecoveryCalls(t, observed.home, "other-error"), "CA119.3: non-gateway inverse failed exactly twice in one real start")
	j, err := omnpkg.ReadJournal(filepath.Join(observed.home, "backups", ".staging", "b6-other-error"))
	require.NoError(t, err, "CA119.3: reopen the real journal after recovery and before any listener can accept requests")
	require.Equal(t, omnpkg.JournalRollbackIncomplete, j.State, "CA119.3: two failures never falsely settle the import")
	require.Len(t, j.Items, 1, "instrument: the still-failing inverse is the only item")
	require.Equal(t, omnpkg.ItemStateWritten, j.Items[0].State, "J3: failed inverse is not checkpointed undone")
}

// oracle: CA119 condition 1: the one startup calls recovery exactly twice,
// never loops until success and never retries a settled journal in pass 2.
func TestB6BootRecoveryExactlyOneExtraPassNeverLoops(t *testing.T) {
	t.Log("oracle: CA119.1 + amended RQ2: exactly one extra recovery pass, never an unbounded retry loop")
	observed := b6ObserveRecoveryBeforeListener(t)
	require.Equal(t, []map[string]string{
		{"op": omnpkg.RunOpRecover, "result": "b6 persistent inverse failure"},
		{"op": omnpkg.RunOpRecover, "result": "b6 persistent inverse failure"},
	}, b6RecoveryCalls(t, observed.home, "other-error"), "CA119.1: exactly one extra attempt, neither missing nor looping until success")
	require.Equal(t, []map[string]string{{"op": omnpkg.RunOpRecover, "result": "recovered"}},
		b6RecoveryCalls(t, observed.home, "first-pass-terminal"), "CA119.1: settled pass-1 control is never retried during pass 2")
	require.NoDirExists(t, filepath.Join(observed.home, "backups", ".staging", "b6-first-pass-terminal"), "J3: terminal control stays retired")
}

// oracle: CA119 condition 2: one start is distinguishable from two starts in
// the operator log. A source-token match or test-authored log is not proof.
func TestB6BootRecoverySecondPassLogSaysPass2(t *testing.T) {
	t.Log("oracle: CA119.2: second-pass recovery's real operator log explicitly says pass 2")
	observed := b6ObserveRecoveryBeforeListener(t)
	summaryPasses, failurePasses := []any{}, []any{}
	for _, line := range strings.Split(strings.TrimSpace(observed.operatorLog), "\n") {
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry), "instrument: parse the actual operator log")
		if entry["msg"] == "packages: start-up recovery" {
			summaryPasses = append(summaryPasses, entry["pass"])
		}
		if diagnostic, ok := entry["error"].(string); ok && strings.Contains(diagnostic, "b6 persistent inverse failure") {
			failurePasses = append(failurePasses, entry["pass"])
		}
	}
	require.Equal(t, []any{float64(1), float64(2)}, summaryPasses, "CA119.2: exactly two actual recovery summaries identify this start's numeric passes")
	require.Equal(t, []any{float64(1), float64(2)}, failurePasses, "CA119.2: the still-failing inverse diagnostic independently identifies numeric pass 2")
}

// oracle: CA119 condition 2: audit identifies pass 2 independently of the
// operator log; a log label alone cannot satisfy the audit requirement.
func TestB6BootRecoverySecondPassAuditSaysPass2(t *testing.T) {
	t.Log("oracle: CA119.2: second-pass recovery's real persisted audit entry explicitly says pass 2")
	observed := b6ObserveRecoveryBeforeListener(t)
	outcomes := map[string]string{}
	for _, entry := range b2RecoveryAudit(t, observed.home) {
		if entry.Details["pass"] != float64(2) {
			continue
		}
		require.Equal(t, float64(2), entry.Details["pass"], "CA119.2: persisted pass is numeric, never a string label")
		id, ok := entry.Details["staging_id"].(string)
		require.True(t, ok, "CA119.2: persisted audit identifies the journal")
		outcome, ok := entry.Details["outcome"].(string)
		require.True(t, ok, "CA119 addenda: settled and still-failing outcomes are explicit")
		require.NotContains(t, outcomes, id, "CA119.2: only one pass-2 audit entry per touched journal")
		outcomes[id] = outcome
	}
	require.Equal(t, map[string]string{
		"b6-needs-services": string(omnpkg.JournalRolledBack),
		"b6-other-error":    string(omnpkg.JournalRollbackIncomplete),
	}, outcomes, "CA119.2: actual persisted pass-2 entries cover both recovery outcomes, not a log-only claim")
}
