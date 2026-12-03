package omnpkg_test

// BASE-T04 — one selection resolver (spec-base.md BASE-06, scenario
// BASE-S-07/08, dataset DBASE-2). Oracles: the S5 scope table (roots,
// content, refusals with the frozen reason tokens), the S-07 examples, S-08
// (exclusion wins), DBASE-2 (boundaries, order, workspace Dependencies).
//
// Structural assumptions flagged in the lane report: the engine ElementRef
// carries {Type, ID} and ResolvedSelection exposes the resolved order and the
// left-out rows through two accessors (Refs, LeftOut). Everything else here
// is spec-named.

import (
	"fmt"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// baseSeedAgent installs one agent into the fake source.
func baseSeedAgent(t *testing.T, src *fakeSource, id, name string, core bool) {
	t.Helper()
	rec := baseRecord(id)
	rec["name"] = name
	src.withAgent(t, id, rec, []byte(testSoulBody), nil)
	if core {
		src.coreIDs[id] = true
	}
}

// baseWantReason asserts one S-07 refusal row: 400 export_selection_invalid
// with the frozen reason token.
func baseWantReason(t *testing.T, err error, reason string) {
	t.Helper()
	require.Error(t, err, "expected refusal %s, got success", reason)
	var pe *omnpkg.PackageError
	require.ErrorAs(t, err, &pe)
	require.Equal(t, "export_selection_invalid", pe.Code, "S5: the refusal code is export_selection_invalid")
	require.Equal(t, reason, pe.Detail["reason"], "details.reason is the frozen token")
}

// baseRefsOf returns the resolved refs as kind:id strings.
func baseRefsOf(rs *omnpkg.ResolvedSelection) []string {
	out := make([]string, 0, len(rs.Refs))
	for _, r := range rs.Refs {
		out = append(out, r.Type+":"+r.ID)
	}
	return out
}

func TestBaseScopeRules(t *testing.T) {
	resetBaseKinds(t)
	h := newBaseFakeHost(t)
	src := newFakeSource()
	baseSeedAgent(t, src, "ag-a", "A", false)
	baseSeedAgent(t, src, "ag-b", "B", false)
	baseSeedAgent(t, src, "core-mia", "Mia", true)
	baseGizmo.install("g", "Gizmo One", "gizmo body")

	t.Run("agents_scope_resolves_the_chosen_agent", func(t *testing.T) {
		rs, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{Scope: "agents", AgentIDs: []string{"ag-a"}})
		require.NoError(t, err)
		require.Equal(t, []string{"agent:ag-a"}, baseRefsOf(rs), "S-07 row 1: items is exactly agent A")
	})

	t.Run("agents_scope_empty_is_no_roots", func(t *testing.T) {
		_, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{Scope: "agents", AgentIDs: []string{}})
		baseWantReason(t, err, "no_roots")
	})

	t.Run("agents_scope_with_roots_is_scope_roots_mismatch", func(t *testing.T) {
		_, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{
			Scope: "agents", AgentIDs: []string{"ag-a"}, Roots: baseRefs("agent:ag-b"),
		})
		baseWantReason(t, err, "scope_roots_mismatch")
	})

	t.Run("pick_duplicate_root_is_duplicate_root", func(t *testing.T) {
		_, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{
			Scope: "pick", AgentIDs: []string{"ag-a"}, Roots: baseRefs("agent:ag-a"),
		})
		baseWantReason(t, err, "duplicate_root")
	})

	t.Run("pick_unregistered_root_type_is_root_type_not_exportable", func(t *testing.T) {
		_, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{
			Scope: "pick", Roots: baseRefs("widget:x"),
		})
		baseWantReason(t, err, "root_type_not_exportable")
	})

	t.Run("everything_scope_with_agent_ids_is_scope_roots_mismatch", func(t *testing.T) {
		_, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{
			Scope: "everything", AgentIDs: []string{"ag-a"},
		})
		baseWantReason(t, err, "scope_roots_mismatch")
	})

	t.Run("everything_scope_is_every_custom_agent_no_builtins", func(t *testing.T) {
		rs, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{Scope: "everything"})
		require.NoError(t, err)
		refs := baseRefsOf(rs)
		require.Contains(t, refs, "agent:ag-a", "every custom agent is in the selection")
		require.Contains(t, refs, "agent:ag-b")
		require.Contains(t, refs, "gizmo:g", "every registered kind's catalog items are in the selection")
		require.NotContains(t, refs, "agent:core-mia", "S5: built-ins are never in everything")
		// r3 R4: `types` absent on everything means EverythingDefaultTypes
		// (a server constant, value pending founder Q-BASE-2) — owned parts
		// come along. R6: agents in B2 order, then kinds by Order, with
		// owned parts right after their owner.
		require.Equal(t,
			[]string{
				"agent:ag-a", "basememory:ag-a-mem",
				"agent:ag-b", "basememory:ag-b-mem",
				"gizmo:g", "ownedthing:g-thing",
			},
			refs, "S5 r3: agents, each with its owned parts, then kinds by Order with owned after owner")
	})

	t.Run("types_given_empty_means_none_even_on_everything", func(t *testing.T) {
		// r3 R4/I11: `types: []` (TypesGiven) is not the scope default — it
		// is none, also on everything.
		rs, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{
			Scope: "everything", Types: []string{}, TypesGiven: true,
		})
		require.NoError(t, err)
		refs := baseRefsOf(rs)
		require.NotContains(t, refs, "ownedthing:g-thing", "an explicit [] selects no owned parts")
		require.NotContains(t, refs, "basememory:ag-a-mem", "an explicit [] selects no owned parts")
		require.Contains(t, refs, "agent:ag-a", "the agents themselves stay")
	})

	t.Run("pick_with_types_absent_takes_no_owned_parts", func(t *testing.T) {
		// r3 R4: `types` absent on pick (and agents/workspace) means NONE —
		// the everything default is the one exception.
		_, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{
			Scope: "pick", Roots: baseRefs("gizmo:g"),
		})
		require.NoError(t, err)
		rs, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{
			Scope: "pick", Roots: baseRefs("gizmo:g"),
		})
		require.NoError(t, err)
		require.NotContains(t, baseRefsOf(rs), "ownedthing:g-thing",
			"absent types on pick select no owned parts (only everything has a default)")
	})

	t.Run("exclude_not_in_selection_is_refused", func(t *testing.T) {
		_, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{
			Scope: "agents", AgentIDs: []string{"ag-a"}, Exclude: baseRefs("agent:ag-b"),
		})
		baseWantReason(t, err, "exclude_not_in_selection")
	})

	t.Run("types_without_an_owner_is_owner_missing", func(t *testing.T) {
		_, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{
			Scope: "pick", Roots: baseRefs("gizmo:g"), Types: []string{"memory"}, TypesGiven: true,
		})
		baseWantReason(t, err, "owner_missing")
	})

	t.Run("excluding_an_owner_removes_its_owned_parts", func(t *testing.T) {
		rs, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{
			Scope: "pick", AgentIDs: []string{"ag-a", "ag-b"},
			Types: []string{"memory"}, TypesGiven: true,
			Exclude: baseRefs("agent:ag-b"),
		})
		require.NoError(t, err)
		require.Equal(t, []string{"agent:ag-a", "basememory:ag-a-mem"}, baseRefsOf(rs),
			"S5: exclude always wins; the owned part goes with its owner")
	})
}

func TestBaseExclusionWinsOverDependency(t *testing.T) {
	resetBaseKinds(t)
	h := newBaseFakeHost(t)
	src := newFakeSource()
	baseSeedAgent(t, src, "ag-a", "A", false)
	// baseDep.Dependencies pulls dep:d1 for every chosen agent (S-08's
	// "a test kind that every agent requires").
	rs, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{
		Scope:    "agents",
		AgentIDs: []string{"ag-a"},
		Exclude:  baseRefs("dep:d1"),
	})
	require.NoError(t, err)
	refs := baseRefsOf(rs)
	require.Equal(t, []string{"agent:ag-a"}, refs, "S-08: items has agent A and no dep row")
	require.Len(t, rs.LeftOut, 1, "S-08: the excluded dependency is left out")
	require.Equal(t, "dep:d1", rs.LeftOut[0].Ref, "S-08: the left-out row carries the ref")
	require.Equal(t, "excluded_by_user", rs.LeftOut[0].Reason, "S-08: the left-out reason")
}

func TestBaseSelectionBoundaries(t *testing.T) {
	resetBaseKinds(t)
	h := newBaseFakeHost(t)

	t.Run("fifty_agents_ok_fifty_one_too_many", func(t *testing.T) {
		src50 := newFakeSource()
		for i := 0; i < 50; i++ {
			baseSeedAgent(t, src50, fmt.Sprintf("ag-%02d", i), fmt.Sprintf("A%02d", i), false)
		}
		ids := make([]string, 0, 50)
		for i := 0; i < 50; i++ {
			ids = append(ids, fmt.Sprintf("ag-%02d", i))
		}
		_, err := omnpkg.ResolveSelection(h, src50, omnpkg.Selection{Scope: "agents", AgentIDs: ids})
		require.NoError(t, err, "DBASE-2: 50 agents is exactly at the cap")

		ids51 := append(ids, "ag-51")
		_, err = omnpkg.ResolveSelection(h, src50, omnpkg.Selection{Scope: "agents", AgentIDs: ids51})
		baseWantReason(t, err, "too_many_agents")
	})

	t.Run("five_hundred_roots_ok_five_hundred_one_too_many", func(t *testing.T) {
		src := newFakeSource()
		for i := 0; i < 501; i++ {
			baseGizmo.install(fmt.Sprintf("g%03d", i), fmt.Sprintf("Gizmo %03d", i), "body")
		}
		roots := make([]omnpkg.ElementRef, 0, 500)
		for i := 0; i < 500; i++ {
			roots = append(roots, baseRef("gizmo", fmt.Sprintf("g%03d", i)))
		}
		_, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{Scope: "pick", Roots: roots})
		require.NoError(t, err, "DBASE-2: 500 roots is exactly at the cap")

		roots501 := append(roots, baseRef("gizmo", "g500"))
		_, err = omnpkg.ResolveSelection(h, src, omnpkg.Selection{Scope: "pick", Roots: roots501})
		baseWantReason(t, err, "too_many_roots")
	})

	t.Run("excluding_the_only_root_is_no_roots", func(t *testing.T) {
		src := newFakeSource()
		baseGizmo.install("g", "Gizmo One", "body")
		_, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{
			Scope: "pick", Roots: baseRefs("gizmo:g"), Exclude: baseRefs("gizmo:g"),
		})
		baseWantReason(t, err, "no_roots")
	})

	t.Run("built_in_agent_root_keeps_the_landed_refusal", func(t *testing.T) {
		src := newFakeSource()
		baseSeedAgent(t, src, "core-mia", "Mia", true)
		_, err := omnpkg.ResolveSelection(h, newBaseFakeHost(t), omnpkg.Selection{
			Scope: "agents", AgentIDs: []string{"core-mia"},
		})
		require.Error(t, err, "DBASE-2: a built-in agent root is refused (unchanged)")
		var pe *omnpkg.PackageError
		require.ErrorAs(t, err, &pe)
		require.Equal(t, "core_agent_not_exportable", pe.Code, "the landed code is unchanged")
	})

	t.Run("missing_root_names_the_kind_code", func(t *testing.T) {
		src := newFakeSource()
		baseGizmo.reset(t)
		_, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{
			Scope: "pick", Roots: baseRefs("gizmo:missing"),
		})
		require.Error(t, err, "S5: a missing root is refused")
		var pe *omnpkg.PackageError
		require.ErrorAs(t, err, &pe)
		require.Equal(t, "gizmo_not_found", pe.Code, "S5: 404 with the kind's code")
	})
}

func TestBaseSelectionOrder(t *testing.T) {
	resetBaseKinds(t)
	h := newBaseFakeHost(t)
	src := newFakeSource()
	// DBASE-2: names b, A, a with two equal names (ID tie-break). Folded:
	// "a" == "a" tie between ag-a1 and ag-a2, broken by ID a1 < a2; "b" last.
	baseSeedAgent(t, src, "ag-a1", "A", false)
	baseSeedAgent(t, src, "ag-a2", "a", false)
	baseSeedAgent(t, src, "ag-b", "b", false)
	rs, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{
		Scope: "everything", AgentIDs: []string{"ag-b", "ag-a2", "ag-a1"},
	})
	require.NoError(t, err)
	// DBASE-2: agents in B2 order — folded name, then ID tie-break. r3 R4:
	// everything with absent `types` adds owned parts (right after their
	// owner), so the agent order is asserted as the selection's prefix.
	refs := baseRefsOf(rs)
	require.GreaterOrEqual(t, len(refs), 3, "the three agents resolve")
	require.Equal(t, []string{"agent:ag-a1", "agent:ag-a2", "agent:ag-b"}, refs[:3],
		"DBASE-2: agents first in B2 order — folded name, then ID tie-break")
}

func TestBaseWorkspaceScopeUsesKindDependencies(t *testing.T) {
	resetBaseKinds(t)
	h := newBaseFakeHost(t)
	src := newFakeSource()
	baseSeedAgent(t, src, "ws-agent-1", "Ws One", false)
	baseSeedAgent(t, src, "ws-agent-2", "Ws Two", false)
	// DBASE-2: a test workspace kind whose Dependencies return two agents.
	rs, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{
		Scope: "workspace", Roots: baseRefs("workspace:w"),
	})
	require.NoError(t, err)
	require.Equal(t, []string{"workspace:w", "agent:ws-agent-1", "agent:ws-agent-2", "dep:d1"},
		baseRefsOf(rs),
		"S5 workspace row: the workspace, its team's custom agents (the workspace kind's Dependencies), their dependencies")

	t.Run("workspace_scope_takes_exactly_one_workspace_root", func(t *testing.T) {
		_, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{
			Scope: "workspace", Roots: baseRefs("workspace:w", "workspace:w2"),
		})
		baseWantReason(t, err, "scope_roots_mismatch")
	})
	t.Run("workspace_scope_takes_no_agent_ids", func(t *testing.T) {
		_, err := omnpkg.ResolveSelection(h, src, omnpkg.Selection{
			Scope: "workspace", Roots: baseRefs("workspace:w"), AgentIDs: []string{"ws-agent-1"},
		})
		baseWantReason(t, err, "scope_roots_mismatch")
	})
}
