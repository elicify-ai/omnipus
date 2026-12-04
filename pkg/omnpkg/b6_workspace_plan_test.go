package omnpkg_test

// b6_workspace_plan_test.go — the workspace kind's Plan and name allocator
// (B6: D6-5 to D6-9, D6-10 items, D6-14 join targets, B6W-10, B6W-11,
// B6R-01; scenarios B6-S-05 to B6-S-08, B6R-S-01, B6R-S-07; datasets DB6-1,
// DB6-2, DB6-8). Expected values come from the B6 spec, never from the code
// under test.

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// DB6-1: free names are kept; a taken name (any case, trimmed, any status)
// gets " (imported)", then " (imported 2)" … " (imported 99)"; after 99 the
// plan refuses with name_suffix_exhausted; the result never passes 200 bytes
// and is cut at a UTF-8 boundary.
func TestB6WorkspaceName_Allocator(t *testing.T) {
	got, renamed, err := omnpkg.ResolveWorkspaceName("  Acme  ", []string{"Other"})
	require.NoError(t, err)
	assert.Equal(t, "Acme", got)
	assert.False(t, renamed)

	got, renamed, err = omnpkg.ResolveWorkspaceName("Acme", []string{" acme "})
	require.NoError(t, err)
	assert.Equal(t, "Acme (imported)", got)
	assert.True(t, renamed)

	got, _, err = omnpkg.ResolveWorkspaceName("Acme", []string{"ACME", "acme (imported)"})
	require.NoError(t, err)
	assert.Equal(t, "Acme (imported 2)", got)

	taken := []string{"acme", "acme (imported)"}
	for n := 2; n <= 99; n++ {
		taken = append(taken, "Acme (imported "+strconv.Itoa(n)+")")
	}
	_, _, err = omnpkg.ResolveWorkspaceName("Acme", taken)
	var pe *omnpkg.PackageError
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, omnpkg.CodeNameSuffixExhausted, pe.Code)
	assert.Equal(t, "workspace", pe.Detail["type"])

	long := strings.Repeat("é", 100) // 200 bytes, every rune 2 bytes
	got, renamed, err = omnpkg.ResolveWorkspaceName(long, []string{long})
	require.NoError(t, err)
	assert.True(t, renamed)
	assert.LessOrEqual(t, len(got), 200)
	assert.True(t, strings.HasSuffix(got, " (imported)"))
	assert.True(t, isValidUTF8(got), "cut at a rune boundary")

	_, _, err = omnpkg.ResolveWorkspaceName(strings.Repeat("a", 201), nil)
	assert.Error(t, err, "a 201-byte name is refused")
	_, _, err = omnpkg.ResolveWorkspaceName("   ", nil)
	assert.Error(t, err, "an empty name is refused")
}

func isValidUTF8(s string) bool { return utf8.ValidString(s) }

// wpHost is an install with a default workspace "Main", the built-in jim
// registered, and the bundle agents lead and writer planned as L1 and W1.
func wpHost(t *testing.T) *fakeHost {
	t.Helper()
	h := newFakeHost(t)
	h.RunCtx.Op = omnpkg.RunOpPreview
	h.RunCtx.Mode = "new"
	h.RunCtx.Targets = fakeTargets{"agent:lead": "L1", "agent:writer": "W1"}
	h.Config.Agents.List = []config.AgentConfig{{ID: "jim"}, {ID: "omnipus"}, {ID: "L1"}, {ID: "W1"}}
	h.CoreAgents = map[string]bool{"jim": true, "mia": true, "omnipus": true}
	h.WS.DepthCeiling = 10
	require.NoError(t, workspace.SaveRecord(h.Home(), workspace.Workspace{ID: "main1", Name: "Main", Status: "active", IsDefault: true}))
	return h
}

func wpPlan(t *testing.T, h *fakeHost, el omnpkg.ManifestElement, p omnpkg.PayloadSource) (omnpkg.KindPlan, error) {
	t.Helper()
	return wiKind(t, omnpkg.ElementTypeWorkspace).Plan(context.Background(), h, []omnpkg.ManifestElement{el}, p, true)
}

func wpRecord(p b6Payload, rec string) {
	p["omnipus/workspaces/ws1/workspace.json"] = []byte(rec)
}

func wpByPhase(t *testing.T, items []omnpkg.JournalItem) map[int]omnpkg.JournalItem {
	t.Helper()
	out := map[int]omnpkg.JournalItem{}
	for _, it := range items {
		_, dup := out[it.Phase]
		require.False(t, dup, "one item per phase")
		out[it.Phase] = it
	}
	return out
}

func wpHasWarning(kp omnpkg.KindPlan, code string) (omnpkg.Warning, bool) {
	for _, w := range kp.Warnings {
		if w.Code == code {
			return w, true
		}
	}
	return omnpkg.Warning{}, false
}

// B6-S-05, D6-10, B6W-11: no match → a new workspace with items for phases
// 10, 30 and 60, one minted ID as Target and Identity, the bundled team
// joins it; Plan writes nothing.
func TestB6WorkspacePlan_NewWorkspace(t *testing.T) {
	h := wpHost(t)
	el, _, p := b6Bundle()
	kp, err := wpPlan(t, h, el, p)
	require.NoError(t, err)

	require.Len(t, kp.Items, 3)
	byPhase := wpByPhase(t, kp.Items)
	require.Contains(t, byPhase, omnpkg.PhaseBeforeAgents)
	require.Contains(t, byPhase, omnpkg.PhaseWorkspace)
	require.Contains(t, byPhase, omnpkg.PhaseLast)
	id := byPhase[omnpkg.PhaseWorkspace].Target
	require.NotEmpty(t, id)
	assert.NotEqual(t, "main1", id)
	assert.False(t, workspace.Exists(h.Home(), id), "Plan writes nothing")
	for _, it := range kp.Items {
		assert.Equal(t, "workspace:ws1", it.Ref)
		assert.Equal(t, omnpkg.ElementTypeWorkspace, it.Kind)
		assert.Equal(t, omnpkg.ItemActionAdd, it.Action)
		assert.Equal(t, omnpkg.ItemStatePlanned, it.State)
		assert.Equal(t, id, it.Target, "one minted ID for every phase")
		assert.Equal(t, id, it.Identity, "O1: the minted ID is the ownership marker")
	}
	assert.NotEmpty(t, byPhase[omnpkg.PhaseLast].Fingerprint)
	assert.NotEmpty(t, byPhase[omnpkg.PhaseWorkspace].Receipts, "the cleanup manifest needs a ReceiptLog")
	assert.Equal(t, map[string]string{"agent:lead": id, "agent:writer": id}, kp.JoinTargets)

	require.Len(t, kp.Rows, 1)
	row := kp.Rows[0]
	assert.Equal(t, omnpkg.RowActionAdd, row.Action)
	assert.Equal(t, "Acme", row.ProposedName)
	assert.False(t, row.Renamed)
	assert.Equal(t, "workspace", row.OpenTarget)
	assert.Equal(t, 3, row.Counts["members"])
	assert.Equal(t, 1, row.Counts["builtin_members"])
	assert.Equal(t, 1, row.Counts["delegation_lines"])
	assert.ElementsMatch(t, []string{"agent:lead", "agent:writer"}, row.Requires)
	assert.Empty(t, h.Checkpoints)
}

// B6-S-06: the name is taken (other case) → "Acme (imported)".
func TestB6WorkspacePlan_NameTakenIsRenamed(t *testing.T) {
	h := wpHost(t)
	require.NoError(t, workspace.SaveRecord(h.Home(), workspace.Workspace{ID: "x1", Name: "acme", Status: "archived"}))
	el, _, p := b6Bundle()
	kp, err := wpPlan(t, h, el, p)
	require.NoError(t, err)
	require.Len(t, kp.Rows, 1)
	assert.Equal(t, omnpkg.RowActionAdd, kp.Rows[0].Action, "mode new never replaces")
	assert.Equal(t, "Acme (imported)", kp.Rows[0].ProposedName)
	assert.True(t, kp.Rows[0].Renamed)
}

// B6-S-07: a custom agent claimed as built-in refuses with builtin_claim.
func TestB6WorkspacePlan_BuiltinClaimRefused(t *testing.T) {
	h := wpHost(t)
	h.Config.Agents.List = append(h.Config.Agents.List, config.AgentConfig{ID: "mia2"})
	el, _, p := b6Bundle()
	wpRecord(p, `{"name":"Acme","status":"active","core_team":["lead","mia2"],"builtin_members":["mia2"]}`)
	_, err := wpPlan(t, h, el, p)
	var pe *omnpkg.PackageError
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, omnpkg.CodeInvalidElement, pe.Code)
	assert.Equal(t, "builtin_claim", pe.Detail["reason"])
}

// B6-S-07 and B6-S-07b: a shipped built-in this install lacks warns
// member_not_available; Omnipus warns member_not_allowed; both are left out
// with their lines (counted).
func TestB6WorkspacePlan_BuiltinNotAvailableOrNotAllowed(t *testing.T) {
	h := wpHost(t)
	el, _, p := b6Bundle()
	wpRecord(p, `{"name":"Acme","status":"active","core_team":["lead","writer","mia","omnipus"],"builtin_members":["mia","omnipus"]}`)
	p["omnipus/workspaces/ws1/delegation.json"] = []byte(`[{"from_agent":"lead","to_agent":"writer"},{"from_agent":"lead","to_agent":"mia"},{"from_agent":"lead","to_agent":"omnipus"}]`)
	kp, err := wpPlan(t, h, el, p)
	require.NoError(t, err)
	w, ok := wpHasWarning(kp, "member_not_available")
	require.True(t, ok)
	assert.Equal(t, []string{"mia"}, w.Items)
	w, ok = wpHasWarning(kp, "member_not_allowed")
	require.True(t, ok)
	assert.Equal(t, []string{"omnipus"}, w.Items)
	row := kp.Rows[0]
	assert.Equal(t, 2, row.Counts["members"], "only lead and writer")
	assert.Equal(t, 0, row.Counts["builtin_members"])
	assert.Equal(t, 1, row.Counts["delegation_lines"], "lines with a dropped end are dropped")
}

// B6-S-08, D6-8, D6-9: heartbeats arrive off (warning heartbeats_off); a line
// deeper than this install's ceiling is lowered (delegation_depth_lowered).
func TestB6WorkspacePlan_HeartbeatsOffAndDepthLowered(t *testing.T) {
	h := wpHost(t)
	h.WS.DepthCeiling = 2
	el, _, p := b6Bundle()
	wpRecord(p, `{"name":"Acme","status":"active","core_team":["lead","writer","jim"],"builtin_members":["jim"],`+
		`"member_configs":{"writer":{"heartbeat":{"enabled":true,"interval_minutes":30,"body":"check"}}}}`)
	p["omnipus/workspaces/ws1/delegation.json"] = []byte(`[{"from_agent":"lead","to_agent":"writer","depth":5}]`)
	kp, err := wpPlan(t, h, el, p)
	require.NoError(t, err)
	w, ok := wpHasWarning(kp, "heartbeats_off")
	require.True(t, ok)
	assert.Equal(t, []string{"writer"}, w.Items)
	_, ok = wpHasWarning(kp, "delegation_depth_lowered")
	assert.True(t, ok)
	assert.Equal(t, 1, kp.Rows[0].Counts["heartbeats_off"])
}

// B6R-01, B6R-S-01: mode replace matches by trimmed lower-case name; the
// existing workspace is the target of phases 30 and 60 (no folder item),
// TargetRevision is its live combined revision, the team joins it.
func TestB6WorkspacePlan_ReplaceMatchesExisting(t *testing.T) {
	h := wpHost(t)
	h.RunCtx.Mode = omnpkg.ItemActionReplace
	require.NoError(t, workspace.SaveRecord(h.Home(), workspace.Workspace{ID: "s1", Name: " acme ", Status: "active", CoreTeam: []string{"x"}}))
	el, _, p := b6Bundle()
	kp, err := wpPlan(t, h, el, p)
	require.NoError(t, err)

	require.Len(t, kp.Items, 2)
	byPhase := wpByPhase(t, kp.Items)
	require.Contains(t, byPhase, omnpkg.PhaseWorkspace)
	require.Contains(t, byPhase, omnpkg.PhaseLast)
	st, err := workspace.ReadState(h.Home(), "s1")
	require.NoError(t, err)
	want := workspace.CombinedRevision(st.Revision, workspace.RevisionForInstructions(""))
	for _, it := range kp.Items {
		assert.Equal(t, "s1", it.Target)
		assert.Equal(t, omnpkg.ItemActionReplace, it.Action)
		assert.Equal(t, want, it.TargetRevision)
	}
	assert.Equal(t, map[string]string{"agent:lead": "s1", "agent:writer": "s1"}, kp.JoinTargets)
	row := kp.Rows[0]
	assert.Equal(t, omnpkg.RowActionReplace, row.Action)
	assert.Equal(t, "s1", row.TargetID)
	assert.Equal(t, " acme ", row.TargetName)
	assert.Contains(t, row.Details, "Settings and instructions replaced")
	require.NoError(t, omnpkg.CheckRowTargetName(row))
}

// B6R-S-07, D8-1: the default workspace is never a target; an archived
// bundle workspace with its name is imported as new, renamed.
func TestB6WorkspacePlan_DefaultNeverTarget(t *testing.T) {
	h := wpHost(t)
	h.RunCtx.Mode = omnpkg.ItemActionReplace
	el, _, p := b6Bundle()
	wpRecord(p, `{"name":"main","status":"archived","core_team":["lead","writer"]}`)
	kp, err := wpPlan(t, h, el, p)
	require.NoError(t, err)
	assert.Equal(t, omnpkg.RowActionAdd, kp.Rows[0].Action)
	assert.Equal(t, "main (imported)", kp.Rows[0].ProposedName)
	for _, it := range kp.Items {
		assert.NotEqual(t, "main1", it.Target)
	}
}

// D8-2: two matching workspaces need a pick (target_ambiguous no_pick); a
// decision naming one of them is taken; a decision naming another ID is
// target_not_allowed.
func TestB6WorkspacePlan_SeveralMatchesNeedAPick(t *testing.T) {
	h := wpHost(t)
	h.RunCtx.Mode = omnpkg.ItemActionMerge
	require.NoError(t, workspace.SaveRecord(h.Home(), workspace.Workspace{ID: "s1", Name: "Acme", Status: "active"}))
	require.NoError(t, workspace.SaveRecord(h.Home(), workspace.Workspace{ID: "s2", Name: "ACME", Status: "archived"}))
	el, _, p := b6Bundle()
	_, err := wpPlan(t, h, el, p)
	var pe *omnpkg.PackageError
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, omnpkg.CodeTargetAmbiguous, pe.Code)

	h.RunCtx.Decisions = map[string]omnpkg.Decision{"workspace:ws1": {Action: omnpkg.ItemActionMerge, TargetID: "s2"}}
	kp, err := wpPlan(t, h, el, p)
	require.NoError(t, err)
	assert.Equal(t, "s2", kp.Rows[0].TargetID)
	assert.Equal(t, omnpkg.RowActionMerge, kp.Rows[0].Action)

	h.RunCtx.Decisions = map[string]omnpkg.Decision{"workspace:ws1": {Action: omnpkg.ItemActionMerge, TargetID: "main1"}}
	_, err = wpPlan(t, h, el, p)
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, omnpkg.CodeTargetNotAllowed, pe.Code)
}

// D6-14: an agent in two bundled teams joins the first by bundle order.
func TestB6WorkspacePlan_SharedAgentJoinsFirstWorkspace(t *testing.T) {
	h := wpHost(t)
	el, _, p := b6Bundle()
	el2 := el
	el2.SourceID, el2.Ref = "ws2", "workspace:ws2"
	base2 := "omnipus/workspaces/ws2/"
	el2.Files = []string{base2 + "workspace.json", base2 + "delegation.json"}
	p[base2+"workspace.json"] = []byte(`{"name":"Beta","status":"active","core_team":["writer"]}`)
	p[base2+"delegation.json"] = []byte(`[]`)
	kp, err := wiKind(t, omnpkg.ElementTypeWorkspace).Plan(context.Background(), h, []omnpkg.ManifestElement{el, el2}, p, true)
	require.NoError(t, err)
	require.Len(t, kp.Rows, 2)
	first := ""
	for _, it := range kp.Items {
		if it.Ref == "workspace:ws1" {
			first = it.Target
		}
	}
	require.NotEmpty(t, first)
	assert.Equal(t, first, kp.JoinTargets["agent:writer"], "joins the first workspace in bundle order")
}
