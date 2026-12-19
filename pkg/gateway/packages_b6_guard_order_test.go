package gateway

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Traces to: /workspace/logs/1094/spec-base.md lines 63 (I38), 475 (U2a), 486 (U2h);
// /workspace/logs/1094/spec-b6-workspace.md lines 481, 534 (B6T-12).
// No timeout, sleeps or a test-owned mutex can prove the real non-reentrant LockID hold.
func TestB6DeleteWorkspaceGuardOrder(t *testing.T) {
	rd := &restAPIHandleWorkspaceDelete{}
	switch any(rd.removeRecord).(type) {
	case func(*omnpkg.UndoGuard) bool, func(...*omnpkg.UndoGuard) bool:
		// The optional argument exists; lock/call observation is still required below.
	default:
		// Base U2h, spec-base.md line 486: the optional guard belongs INSIDE the real removeRecord.
		t.Fatal("BLOCKED: removeRecord has no optional *omnpkg.UndoGuard argument; cannot observe guard -> tasks -> unbind -> record inside its LockID hold — required by spec-base.md:486 and spec-b6-workspace.md:534")
	}
	// B6T-12, spec-b6-workspace.md line 534: assert lock AND call order, not scheduling delay or source-token order.
	b6ObserveWorkspaceGuardOrder(t)
}

// b6ApprovedWorkspaceParts uses the production kind's existing public interface;
// it deliberately does not implement a competing footprint reader in the test.
func b6ApprovedWorkspaceParts(t *testing.T, f *b6DeleteFixture) omnpkg.UndoParts {
	t.Helper()
	kind, ok := omnpkg.KindOf("workspace")
	// D6-12, spec-b6-workspace.md line 191: the actual workspace kind supplies the cascade footprint.
	require.True(t, ok, "workspace kind must be registered")
	checker, ok := kind.(omnpkg.ChangeChecker)
	if !ok {
		// D6-12, spec-b6-workspace.md line 191: never replace the one production footprint function with a test-only guess.
		t.Fatal("BLOCKED: workspace kind does not implement omnpkg.ChangeChecker; cannot obtain the real whole-cascade Approved parts for a late instructions-only edit — required by spec-b6-workspace.md:191,481,534")
	}
	item := omnpkg.JournalItem{Ref: "workspace:" + f.id, Kind: "workspace", Target: f.id, Identity: f.id, Action: "add", State: omnpkg.ItemStateWritten, Phase: 60}
	// oracle: lead brief / BE1 a->d (field a removed from packageHost and packageWorkspaceAccess, BE1 production commit follows); existing behavior oracle retained.
	h := f.api.newPackageHost("alice", nil)
	_, _, parts, err := checker.Changed(context.Background(), h, item)
	// I38, spec-base.md line 63; D6-12, spec-b6-workspace.md line 191: obtain actual live parts, not a hardcoded revision formula.
	require.NoError(t, err)
	// D6-12, spec-b6-workspace.md line 191: a successful empty collector must not turn a missing implementation green.
	require.NotEmpty(t, parts, "BLOCKED: real workspace footprint collector returned no parts")
	item.Baseline = parts
	changed, _, approved, err := checker.Changed(context.Background(), h, item)
	// D6-12, spec-b6-workspace.md line 191: an unchanged real baseline is approvable.
	require.NoError(t, err)
	// D6-12, spec-b6-workspace.md line 191: prove the approvals are complete before staging the sole outside edit.
	require.False(t, changed)
	// I38, spec-base.md line 63: the approved parts must be the same actual footprint just collected.
	require.Equal(t, parts, approved)
	return approved
}

// Traces to: /workspace/logs/1094/spec-base.md lines 63, 475, 477, 486;
// /workspace/logs/1094/spec-b6-workspace.md lines 191, 481, 534.
// Given a valid decide result and an instructions-only edit, the execution guard refuses before every removal.
func TestB6DeleteWorkspaceChangedSinceApproval(t *testing.T) {
	f := newB6DeleteFixture(t, 1)
	approved := b6ApprovedWorkspaceParts(t, f)
	b6Write(t, f.files["instructions"], []byte("Instructions edited AFTER approval"))
	state, err := workspace.ReadState(f.api.homePath, f.id)
	// U2h, spec-base.md line 486: keep the stage's state-only revision check independent of the footprint.
	require.NoError(t, err)
	// B6T-12, spec-b6-workspace.md line 534: only instructions changed, so the state-only record revision still passes.
	require.Equal(t, f.stateRev, state.Revision)
	before := b6TargetSnapshot(t, f)
	marks := 0
	guard := &omnpkg.UndoGuard{Approved: approved, Marks: omnpkg.UndoMarks{}, Mark: func(map[string]string) error {
		marks++
		return nil
	}}
	// CA ruling 108 Q1, /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md line 405:
	// keep the BEFORE-edit combined revision with the person guard; never refresh it to bypass the ruling.
	// oracle: lead brief / BE1 a->d (field a removed from packageHost and packageWorkspaceAccess, BE1 production commit follows); existing behavior oracle retained.
	_, err = f.api.newPackageHost("alice", nil).Workspaces().DeleteWorkspace(context.Background(), f.id, f.combinedRev, f.manifest, guard)
	// R108 Q1 line 405; /workspace/logs/1094/spec-b6-workspace.md lines 481, 534:
	// an instructions-only late edit is specifically ErrChangedSinceApproval, not a generic revision mismatch.
	assert.ErrorIs(t, err, omnpkg.ErrChangedSinceApproval)
	var changed *omnpkg.PartChangedError
	// /workspace/logs/1094/spec-base.md line 63: typed refusal names the changed part.
	if assert.ErrorAs(t, err, &changed) {
		// /workspace/logs/1094/spec-base.md line 481 names ws:instructions;
		// /workspace/logs/1094/spec-b6-workspace.md line 534 explicitly includes the instructions-only edit.
		assert.Equal(t, "ws:instructions", changed.Part)
	}
	// /workspace/logs/1094/spec-base.md line 475: refusal is before marks or destructive calls.
	assert.Zero(t, marks)
	// R108 Q1 line 405; /workspace/logs/1094/spec-b6-workspace.md line 481: nothing removed.
	assert.Equal(t, before, b6TargetSnapshot(t, f))
}
