package omnpkg_test

// b6_workspace_write_test.go — the workspace kind's Write and Present
// (B6: D6-10, D6-11, D6-13, D6-14, B6W-12, B6W-13, B6W-15, B6R-02, B6R-03;
// B8 W-02, W-03, W-06; base W3, W9). Expected values come from the specs,
// never from the code under test. The phase-40 joins are the loop's; these
// tests do what a join does to the record and hand the last chain revision
// to the phase-60 item in TargetRevision, as request R5 asks the loop to.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

func wwWrite(t *testing.T, h *fakeHost, it *omnpkg.JournalItem, p omnpkg.PayloadSource) error {
	t.Helper()
	return wiKind(t, omnpkg.ElementTypeWorkspace).Write(context.Background(), h, it, p)
}

func wwPresent(t *testing.T, h *fakeHost, it omnpkg.JournalItem) bool {
	t.Helper()
	ok, err := wiKind(t, omnpkg.ElementTypeWorkspace).Present(context.Background(), h, it)
	require.NoError(t, err)
	return ok
}

func wwCombined(t *testing.T, h *fakeHost, id string) string {
	t.Helper()
	st, err := workspace.ReadImportState(h.Home(), id)
	require.NoError(t, err)
	return st.Combined
}

func wwRequireCode(t *testing.T, err error, code string) {
	t.Helper()
	var pe *omnpkg.PackageError
	require.True(t, errors.As(err, &pe), "err = %v", err)
	assert.Equal(t, code, pe.Code)
}

// wwJoin does to the record what the phase-40 joins do (team entry), and
// returns the chain revision after them.
func wwJoin(t *testing.T, h *fakeHost, id string, agents ...string) string {
	t.Helper()
	w, err := workspace.LoadRecord(h.Home(), id)
	require.NoError(t, err)
	for _, a := range agents {
		if !slices.Contains(w.CoreTeam, a) {
			w.CoreTeam = append(w.CoreTeam, a)
		}
	}
	require.NoError(t, workspace.SaveRecord(h.Home(), w))
	return wwCombined(t, h, id)
}

func wwBefore(t *testing.T, h *fakeHost, name string) workspace.RawState {
	t.Helper()
	r, err := h.RunCtx.Private.Open(name)
	require.NoError(t, err)
	defer r.Close()
	raw, err := io.ReadAll(r)
	require.NoError(t, err)
	var st workspace.RawState
	require.NoError(t, json.Unmarshal(raw, &st))
	return st
}

func wwStates(h *fakeHost, ref string, phase int) []string {
	var out []string
	for _, c := range h.Checkpoints {
		if c.Ref == ref && c.Phase == phase {
			out = append(out, c.State)
		}
	}
	return out
}

func wwRecordPath(h *fakeHost, id string) string {
	return filepath.Join(h.Home(), "workspaces", id+".json")
}

// B6-S-05, D6-10, D6-13, B6W-12, B6W-13, B6W-15: a new workspace is built in
// three steps: the folder (exclusive), the instructions and the record with
// the kept built-ins only, then the whole team, settings and lines; each
// step's Present checks its own fields, the last one the final revision.
func TestB6WorkspaceWrite_NewWorkspace(t *testing.T) {
	h := wpHost(t)
	h.ActorName = "dana"
	el, _, p := b6Bundle()
	kp, err := wpPlan(t, h, el, p)
	require.NoError(t, err)
	by := wpByPhase(t, kp.Items)
	p10, p30, p60 := by[omnpkg.PhaseBeforeAgents], by[omnpkg.PhaseWorkspace], by[omnpkg.PhaseLast]
	id := p10.Target

	// Phase 10: the folder, created exclusively.
	require.NoError(t, wwWrite(t, h, &p10, p))
	fi, err := os.Stat(workspace.WorkspaceDir(h.Home(), id))
	require.NoError(t, err)
	assert.True(t, fi.IsDir())
	assert.Equal(t, omnpkg.ItemStateWritten, p10.State)
	assert.Equal(t, []string{omnpkg.ItemStateApplying, omnpkg.ItemStateWritten}, wwStates(h, p10.Ref, omnpkg.PhaseBeforeAgents))
	assert.True(t, wwPresent(t, h, p10))
	again := by[omnpkg.PhaseBeforeAgents]
	assert.Error(t, wwWrite(t, h, &again, p), "the minted folder is never shared")

	// Phase 30: instructions, then the record: kept built-ins only, no lines.
	require.False(t, wwPresent(t, h, p30), "nothing written yet")
	require.NoError(t, wwWrite(t, h, &p30, p))
	w, err := workspace.LoadRecord(h.Home(), id)
	require.NoError(t, err)
	assert.Equal(t, id, w.ID)
	assert.Equal(t, "Acme", w.Name)
	assert.Equal(t, "active", w.Status)
	assert.Equal(t, []string{"jim"}, w.CoreTeam)
	assert.Equal(t, "dana", w.Owner)
	assert.False(t, w.IsDefault)
	assert.False(t, w.SetupPending)
	instr, err := workspace.ReadInstructionsForManagement(h.Home(), id)
	require.NoError(t, err)
	assert.Equal(t, "# Acme", instr)
	edges, _ := workspace.LoadDelegation(h.Home(), id)
	assert.Empty(t, edges, "phase 30 writes no lines")
	assert.Equal(t, omnpkg.ItemStateWritten, p30.State)
	assert.Equal(t, []string{omnpkg.ItemStateApplying, omnpkg.ItemStateWritten}, wwStates(h, p30.Ref, omnpkg.PhaseWorkspace))
	assert.Equal(t, wwCombined(t, h, id), p30.WrittenFingerprint, "chain link 1")
	assert.True(t, wwPresent(t, h, p30))

	// Phase 40 (the loop), then phase 60 with the last chain revision.
	p60.TargetRevision = wwJoin(t, h, id, "L1", "W1")
	require.NoError(t, wwWrite(t, h, &p60, p))
	w, err = workspace.LoadRecord(h.Home(), id)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"L1", "W1", "jim"}, w.CoreTeam)
	edges, _ = workspace.LoadDelegation(h.Home(), id)
	assert.Equal(t, []workspace.DelegationEdge{{FromAgent: "L1", ToAgent: "W1"}}, edges, "the remapped lines are the whole graph")
	assert.Equal(t, omnpkg.ItemStateWritten, p60.State)
	assert.Equal(t, wwCombined(t, h, id), p60.WrittenFingerprint, "the final chain revision")
	assert.Empty(t, p60.Before, "a new workspace has no before-image")
	assert.True(t, wwPresent(t, h, p60))
	assert.True(t, wwPresent(t, h, p30), "phase 60 leaves the phase-30 fields alone")

	// Present of the last item checks the final revision: any edit fails it.
	w.Description = "edited"
	require.NoError(t, workspace.SaveRecord(h.Home(), w))
	assert.False(t, wwPresent(t, h, p60))
}

// D6-11, B6W-15: phase 60 compares the last chain revision before it
// writes; no chain revision, or any change since it (here an instructions
// edit), is target_changed with nothing written.
func TestB6WorkspaceWrite_Phase60ChecksTheChain(t *testing.T) {
	h := wpHost(t)
	el, _, p := b6Bundle()
	kp, err := wpPlan(t, h, el, p)
	require.NoError(t, err)
	by := wpByPhase(t, kp.Items)
	p10, p30, p60 := by[omnpkg.PhaseBeforeAgents], by[omnpkg.PhaseWorkspace], by[omnpkg.PhaseLast]
	id := p10.Target
	require.NoError(t, wwWrite(t, h, &p10, p))
	require.NoError(t, wwWrite(t, h, &p30, p))
	rec := func() []byte {
		b, rerr := os.ReadFile(wwRecordPath(h, id))
		require.NoError(t, rerr)
		return b
	}

	noChain := p60
	before := rec()
	err = wwWrite(t, h, &noChain, p)
	wwRequireCode(t, err, omnpkg.CodeTargetChanged)
	assert.Equal(t, omnpkg.ItemStateRefused, noChain.State)
	assert.Equal(t, before, rec(), "nothing written")

	changed := p60
	changed.TargetRevision = wwJoin(t, h, id, "L1", "W1")
	require.NoError(t, workspace.WriteInstructions(h.Home(), id, "edited by a person"))
	before = rec()
	err = wwWrite(t, h, &changed, p)
	wwRequireCode(t, err, omnpkg.CodeTargetChanged)
	assert.Equal(t, omnpkg.ItemStateRefused, changed.State)
	assert.Equal(t, before, rec(), "nothing written")
	edges, _ := workspace.LoadDelegation(h.Home(), id)
	assert.Empty(t, edges)
}

// D6-6, D6-10: phase 30 re-derives the planned name; a workspace that took
// the name since the plan refuses the step and no record is written.
func TestB6WorkspaceWrite_NameTakenSincePlan(t *testing.T) {
	h := wpHost(t)
	el, _, p := b6Bundle()
	kp, err := wpPlan(t, h, el, p)
	require.NoError(t, err)
	by := wpByPhase(t, kp.Items)
	p10, p30 := by[omnpkg.PhaseBeforeAgents], by[omnpkg.PhaseWorkspace]
	require.NoError(t, wwWrite(t, h, &p10, p))
	require.NoError(t, workspace.SaveRecord(h.Home(), workspace.Workspace{ID: "other", Name: "ACME", Status: "active"}))

	err = wwWrite(t, h, &p30, p)
	wwRequireCode(t, err, omnpkg.CodeTargetChanged)
	assert.Equal(t, omnpkg.ItemStateRefused, p30.State)
	assert.False(t, workspace.Exists(h.Home(), p30.Target), "no record written")
}

// wwExisting is an install with workspace "acme" (ex1): jim and L1 on the
// team, L1's settings set, instructions and description of its own.
func wwExisting(t *testing.T, mode string) (*fakeHost, omnpkg.JournalItem, omnpkg.JournalItem, b6Payload) {
	t.Helper()
	h := wpHost(t)
	h.RunCtx.Mode = mode
	require.NoError(t, workspace.SaveRecord(h.Home(), workspace.Workspace{
		ID: "ex1", Name: "acme", Description: "old", Status: "active", CoreTeam: []string{"jim", "L1"},
		MemberConfigs: map[string]workspace.MemberConfig{"L1": {HiddenFromSidebar: true}},
	}))
	require.NoError(t, workspace.WriteInstructions(h.Home(), "ex1", "old instructions"))
	el, _, p := b6Bundle()
	kp, err := wpPlan(t, h, el, p)
	require.NoError(t, err)
	by := wpByPhase(t, kp.Items)
	require.Len(t, by, 2, "phases 30 and 60")
	return h, by[omnpkg.PhaseWorkspace], by[omnpkg.PhaseLast], p
}

// B6R-02, B8 W-02, base W3, D6-13: Replace phase 30 compares the combined
// revision; an instructions-only edit since the plan refuses with nothing
// written; otherwise the before-image (exact bytes) is written and
// checkpointed with applying, then description, status and instructions
// are replaced and the name is kept.
func TestB6WorkspaceWrite_ReplacePhase30(t *testing.T) {
	h, p30, _, p := wwExisting(t, omnpkg.ItemActionReplace)
	require.NoError(t, workspace.WriteInstructions(h.Home(), "ex1", "edited since the plan"))
	stale := p30
	err := wwWrite(t, h, &stale, p)
	wwRequireCode(t, err, omnpkg.CodeTargetChanged)
	assert.Equal(t, omnpkg.ItemStateRefused, stale.State)
	assert.Empty(t, stale.Before)
	instr, err := workspace.ReadInstructionsForManagement(h.Home(), "ex1")
	require.NoError(t, err)
	assert.Equal(t, "edited since the plan", instr, "nothing written")

	h, p30, _, p = wwExisting(t, omnpkg.ItemActionReplace)
	recBefore, err := os.ReadFile(wwRecordPath(h, "ex1"))
	require.NoError(t, err)
	require.NoError(t, wwWrite(t, h, &p30, p))
	require.NotEmpty(t, p30.Before)
	img := wwBefore(t, h, p30.Before)
	assert.Equal(t, recBefore, img.Record, "exact bytes of the record")
	assert.True(t, img.HasInstructions)
	assert.Equal(t, "old instructions", string(img.Instructions))
	var applying *omnpkg.JournalItem
	for i := range h.Checkpoints {
		if h.Checkpoints[i].Phase == omnpkg.PhaseWorkspace && h.Checkpoints[i].State == omnpkg.ItemStateApplying {
			applying = &h.Checkpoints[i]
			break
		}
	}
	require.NotNil(t, applying, "applying is checkpointed")
	assert.Equal(t, p30.Before, applying.Before, "W3: the before-image is named before the write")

	w, err := workspace.LoadRecord(h.Home(), "ex1")
	require.NoError(t, err)
	assert.Equal(t, "acme", w.Name, "the name is kept")
	assert.Equal(t, "", w.Description, "the bundle's description")
	assert.Equal(t, []string{"jim", "L1"}, w.CoreTeam, "phase 30 leaves the team alone")
	instr, err = workspace.ReadInstructionsForManagement(h.Home(), "ex1")
	require.NoError(t, err)
	assert.Equal(t, "# Acme", instr)
	assert.Equal(t, omnpkg.ItemStateWritten, p30.State)
	assert.Equal(t, wwCombined(t, h, "ex1"), p30.WrittenFingerprint)
	assert.True(t, wwPresent(t, h, p30))
}

// B6R-03, B8 W-03, D6-11: phase 60 into an existing workspace adds only the
// missing members (with their settings) and lines, keeps a member already
// there with its own settings, writes the before-image first, and records a
// done receipt per added member and line only.
func TestB6WorkspaceWrite_ReplacePhase60AddsMissingOnly(t *testing.T) {
	h, p30, p60, p := wwExisting(t, omnpkg.ItemActionReplace)
	require.NoError(t, wwWrite(t, h, &p30, p))
	recBefore, err := os.ReadFile(wwRecordPath(h, "ex1"))
	require.NoError(t, err)
	p60.TargetRevision = p30.WrittenFingerprint // no joins: the last link is phase 30
	require.NoError(t, wwWrite(t, h, &p60, p))

	w, err := workspace.LoadRecord(h.Home(), "ex1")
	require.NoError(t, err)
	assert.Equal(t, []string{"jim", "L1", "W1"}, w.CoreTeam)
	assert.Equal(t, workspace.MemberConfig{HiddenFromSidebar: true}, w.MemberConfigs["L1"], "a member already there keeps its settings")
	edges, _ := workspace.LoadDelegation(h.Home(), "ex1")
	assert.Equal(t, []workspace.DelegationEdge{{FromAgent: "L1", ToAgent: "W1"}}, edges)
	require.NotEmpty(t, p60.Before)
	assert.NotEqual(t, p30.Before, p60.Before)
	assert.Equal(t, recBefore, wwBefore(t, h, p60.Before).Record, "the before-image is the state after phase 30")
	done, err := h.RunCtx.Receipts(&p60).Completed()
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"member:W1", "line:L1>W1"}, done, "only what was added")
	assert.Equal(t, omnpkg.ItemStateWritten, p60.State)
	assert.Equal(t, wwCombined(t, h, "ex1"), p60.WrittenFingerprint)
	assert.True(t, wwPresent(t, h, p60))
}

// B8 W-06, D6-11, D6-13: Merge phase 30 writes nothing, still checks the
// revision (unchanged, link 1 = TargetRevision); a workspace deleted since
// the plan is target_changed.
func TestB6WorkspaceWrite_MergePhase30WritesNothing(t *testing.T) {
	h, p30, p60, p := wwExisting(t, omnpkg.ItemActionMerge)
	recBefore, err := os.ReadFile(wwRecordPath(h, "ex1"))
	require.NoError(t, err)
	require.NoError(t, wwWrite(t, h, &p30, p))
	assert.Equal(t, omnpkg.ItemStateUnchanged, p30.State)
	assert.Equal(t, p30.TargetRevision, p30.WrittenFingerprint)
	assert.Empty(t, p30.Before)
	recAfter, err := os.ReadFile(wwRecordPath(h, "ex1"))
	require.NoError(t, err)
	assert.Equal(t, recBefore, recAfter)
	assert.True(t, wwPresent(t, h, p30))

	p60.TargetRevision = p30.WrittenFingerprint
	require.NoError(t, wwWrite(t, h, &p60, p))
	w, err := workspace.LoadRecord(h.Home(), "ex1")
	require.NoError(t, err)
	assert.Equal(t, "old", w.Description, "merge keeps the settings")
	assert.Equal(t, []string{"jim", "L1", "W1"}, w.CoreTeam)

	h, p30, _, p = wwExisting(t, omnpkg.ItemActionMerge)
	require.NoError(t, os.Remove(wwRecordPath(h, "ex1")))
	err = wwWrite(t, h, &p30, p)
	wwRequireCode(t, err, omnpkg.CodeTargetChanged)
	assert.False(t, wwPresent(t, h, p30), "the target is gone")
}

// D6-11: phase 60 with nothing to add writes nothing and is unchanged.
func TestB6WorkspaceWrite_Phase60NothingToAdd(t *testing.T) {
	h, p30, p60, p := wwExisting(t, omnpkg.ItemActionMerge)
	require.NoError(t, wwWrite(t, h, &p30, p))
	wwJoin(t, h, "ex1", "W1")
	require.NoError(t, workspace.SaveDelegation(h.Home(), "ex1", []workspace.DelegationEdge{{FromAgent: "L1", ToAgent: "W1"}}))
	rev := wwCombined(t, h, "ex1")
	p60.TargetRevision = rev
	require.NoError(t, wwWrite(t, h, &p60, p))
	assert.Equal(t, omnpkg.ItemStateUnchanged, p60.State)
	assert.Empty(t, p60.Before)
	assert.Equal(t, rev, wwCombined(t, h, "ex1"), "nothing written")
	assert.Equal(t, rev, p60.WrittenFingerprint)
}
