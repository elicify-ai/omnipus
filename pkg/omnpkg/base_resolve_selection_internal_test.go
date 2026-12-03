package omnpkg

// base_resolve_selection_internal_test.go — base S5 rules R1–R6 (epic #1094
// landing 1): ResolveSelection over test kinds. Internal because the kind
// registry is swapped per test (withOnlyKinds). The S-30 run with the real
// skill, MCP server and workspace kinds follows when those kinds are on the
// branch.

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// resolveKind is a test kind: Dependencies from a fixed graph, Owned from a
// fixed owner map, Catalog from a fixed list.
type resolveKind struct {
	ItemKind // unused methods
	info     KindInfo
	deps     map[ElementRef][]ElementRef // from -> refs of this kind it uses
	owned    map[ElementRef][]ElementRef // owner -> parts of this kind
	catalog  []CatalogItem
	asked    *[][]ElementRef
}

func (k resolveKind) Info() KindInfo { return k.info }

func (k resolveKind) Catalog(Host) ([]CatalogItem, error) { return k.catalog, nil }

func (k resolveKind) Dependencies(_ Host, chosen []ElementRef) ([]ElementRef, error) {
	if k.asked != nil {
		*k.asked = append(*k.asked, chosen)
	}
	var out []ElementRef
	for _, c := range chosen {
		out = append(out, k.deps[c]...)
	}
	return out, nil
}

func (k resolveKind) Owned(_ Host, owner ElementRef, types []string) ([]ElementRef, error) {
	for _, t := range types {
		if t == k.info.IncludeOption {
			return k.owned[owner], nil
		}
	}
	return nil, nil
}

type resolveHost struct {
	Host     // unused methods
	cfg      *config.Config
	core     map[string]bool
	builtins map[string]bool
}

func (h resolveHost) RunningConfig() *config.Config { return h.cfg }
func (h resolveHost) IsCoreAgent(id string) bool    { return h.core[id] }
func (h resolveHost) IsBuiltinSkill(s string) bool  { return h.builtins[s] }

type resolveSource struct {
	names map[string]string
	core  map[string]bool
	fail  map[string]error
}

func (s resolveSource) AgentRecord(id string) ([]byte, error) {
	if err := s.fail[id]; err != nil {
		return nil, err
	}
	name, ok := s.names[id]
	if !ok {
		return nil, fmt.Errorf("agent %s not found", id)
	}
	return []byte(`{"id":"` + id + `","name":"` + name + `"}`), nil
}
func (s resolveSource) AgentHomeDir(string) (string, error) { return "", nil }
func (s resolveSource) IsCoreAgent(id string) bool          { return s.core[id] }

func tref(t, id string) ElementRef { return ElementRef{Type: t, ID: id} }

// resolveWorld: agents a ("alpha"), b ("Bravo"), z ("zed"); workspace w1 with
// members a and b; a uses skill s1 and server c1; s1 uses server c2; c2 uses
// s1 (a cycle); b uses skill s2. Memory is owned by agents and workspaces,
// work files by workspaces.
func resolveWorld() (resolveHost, resolveSource, []ItemKind) {
	h := resolveHost{
		cfg:      &config.Config{},
		core:     map[string]bool{"core1": true},
		builtins: map[string]bool{"builtin-skill": true},
	}
	h.cfg.Agents.List = []config.AgentConfig{{ID: "z"}, {ID: "core1"}, {ID: "a"}, {ID: "b"}}
	src := resolveSource{names: map[string]string{"a": "alpha", "b": "Bravo", "z": "zed"}, core: map[string]bool{"core1": true}}
	skill := resolveKind{
		info: KindInfo{Type: ElementTypeSkill, Order: OrderSkill},
		deps: map[ElementRef][]ElementRef{
			tref("agent", "a"):      {tref("skill", "s1")},
			tref("agent", "b"):      {tref("skill", "s2")},
			tref("connector", "c2"): {tref("skill", "s1")},
		},
		catalog: []CatalogItem{
			{ID: "s1", Exportable: true}, {ID: "s2", Exportable: true},
			{ID: "builtin-skill", Exportable: true}, {ID: "broken", Exportable: false},
		},
	}
	conn := resolveKind{
		info: KindInfo{Type: ElementTypeConnector, Order: OrderConnector},
		deps: map[ElementRef][]ElementRef{
			tref("agent", "a"):  {tref("connector", "c1")},
			tref("skill", "s1"): {tref("connector", "c2")},
		},
	}
	ws := resolveKind{
		info: KindInfo{Type: ElementTypeWorkspace, Order: OrderWorkspace},
		deps: map[ElementRef][]ElementRef{
			tref("workspace", "w1"): {tref("agent", "a"), tref("agent", "b")},
		},
		catalog: []CatalogItem{{ID: "w1", Exportable: true}},
	}
	// The workspace's team members are agents: the agent "kind" is not
	// registered, so a registered kind answers agent refs (as B6's does).
	mem := resolveKind{
		info: KindInfo{Type: ElementTypeAgentMemory, Order: OrderAgentMemory, OwnerTypes: []string{ElementTypeAgent, ElementTypeWorkspace}, IncludeOption: IncludeMemory},
		owned: map[ElementRef][]ElementRef{
			tref("agent", "a"):      {tref("agent_memory", "a")},
			tref("agent", "b"):      {tref("agent_memory", "b")},
			tref("agent", "z"):      {tref("agent_memory", "z")},
			tref("workspace", "w1"): {tref("agent_memory", "w1")},
		},
	}
	files := resolveKind{
		info:  KindInfo{Type: ElementTypeWorkFiles, Order: OrderWorkFiles, OwnerTypes: []string{ElementTypeWorkspace}, IncludeOption: IncludeFiles},
		owned: map[ElementRef][]ElementRef{tref("workspace", "w1"): {tref("work_files", "w1")}},
	}
	return h, src, []ItemKind{skill, conn, ws, mem, files}
}

func resolvedRefs(res *ResolvedSelection) []string {
	out := make([]string, 0, len(res.Items))
	for _, it := range res.Items {
		s := refText(it.Ref)
		if it.Owner != "" {
			s += "<" + it.Owner
		}
		out = append(out, s)
	}
	return out
}

func requireReason(t *testing.T, err error, reason string) {
	t.Helper()
	require.Error(t, err)
	var pe *PackageError
	require.True(t, errors.As(err, &pe), "want a PackageError, got %v", err)
	require.Equal(t, CodeExportSelectionInvalid, pe.Code)
	require.Equal(t, reason, pe.Detail["reason"])
}

func TestBaseResolveSelection(t *testing.T) {
	t.Run("B2_shaped_request_gives_B2_set_and_order", func(t *testing.T) {
		withOnlyKinds(t)
		h, src, _ := resolveWorld()
		res, err := ResolveSelection(h, src, Selection{AgentIDs: []string{"z", "b", "a"}})
		require.NoError(t, err)
		require.Equal(t, ScopeAgents, res.Scope)
		require.Equal(t, []string{"a", "b", "z"}, res.AgentIDs, "name with letter case ignored: alpha, Bravo, zed")
		require.Equal(t, []string{"agent:a", "agent:b", "agent:z"}, resolvedRefs(res))
		for _, it := range res.Items {
			require.True(t, it.Root)
		}
	})

	t.Run("refusals_S5_table", func(t *testing.T) {
		h, src, kinds := resolveWorld()
		withOnlyKinds(t, kinds...)
		many := func(n int) []string {
			out := make([]string, n)
			for i := range out {
				out[i] = fmt.Sprintf("x%03d", i)
			}
			return out
		}
		manyRoots := make([]ElementRef, 500)
		for i := range manyRoots {
			manyRoots[i] = tref("skill", fmt.Sprintf("s%03d", i))
		}
		for _, tc := range []struct {
			name   string
			sel    Selection
			reason string
		}{
			{"agents_no_roots", Selection{Scope: ScopeAgents}, SelectionReasonNoRoots},
			{"empty_scope_no_roots", Selection{}, SelectionReasonNoRoots},
			{"agents_with_roots", Selection{Scope: ScopeAgents, AgentIDs: []string{"a"}, Roots: []ElementRef{tref("skill", "s1")}}, SelectionReasonScopeRootsMismatch},
			{"agents_501", Selection{AgentIDs: many(501)}, SelectionReasonTooManyAgents},
			{"agents_duplicate", Selection{AgentIDs: []string{"a", "a"}}, SelectionReasonDuplicateRoot},
			{"pick_no_roots", Selection{Scope: ScopePick}, SelectionReasonNoRoots},
			{"pick_501_total", Selection{Scope: ScopePick, AgentIDs: []string{"a"}, Roots: manyRoots}, SelectionReasonTooManyRoots},
			{"pick_duplicate_root", Selection{Scope: ScopePick, Roots: []ElementRef{tref("skill", "s1"), tref("skill", "s1")}}, SelectionReasonDuplicateRoot},
			{"pick_unregistered_type", Selection{Scope: ScopePick, Roots: []ElementRef{tref("task", "t1")}}, SelectionReasonRootTypeNotExport},
			{"pick_owned_kind_root", Selection{Scope: ScopePick, Roots: []ElementRef{tref("agent_memory", "a")}}, SelectionReasonRootTypeNotExport},
			{"pick_builtin_skill", Selection{Scope: ScopePick, Roots: []ElementRef{tref("skill", "builtin-skill")}}, SelectionReasonBuiltInSkill},
			{"workspace_label_same_rules", Selection{Scope: ScopeWorkspace, Roots: []ElementRef{tref("agent_memory", "w1")}}, SelectionReasonRootTypeNotExport},
			{"everything_with_agent_ids", Selection{Scope: ScopeEverything, AgentIDs: []string{"a"}}, SelectionReasonScopeRootsMismatch},
			{"everything_with_roots", Selection{Scope: ScopeEverything, Roots: []ElementRef{tref("skill", "s1")}}, SelectionReasonScopeRootsMismatch},
			{"exclude_not_in_selection", Selection{AgentIDs: []string{"b"}, Exclude: []ElementRef{tref("skill", "s1")}}, SelectionReasonExcludeNotInSelected},
			{"exclude_owned_of_unrelated_owner", Selection{AgentIDs: []string{"b"}, Exclude: []ElementRef{tref("agent_memory", "a")}}, SelectionReasonExcludeNotInSelected},
			{"exclude_owned_of_excluded_owner", Selection{Scope: ScopePick, Roots: []ElementRef{tref("workspace", "w1")}, Exclude: []ElementRef{tref("agent", "a"), tref("agent_memory", "a")}}, SelectionReasonExcludeNotInSelected},
			{"exclude_501", Selection{AgentIDs: []string{"a"}, Exclude: make([]ElementRef, 501)}, SelectionReasonTooManyRoots},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := ResolveSelection(h, src, tc.sel)
				requireReason(t, err, tc.reason)
			})
		}
	})

	t.Run("owner_missing_when_given_option_has_no_owner", func(t *testing.T) {
		h, src, kinds := resolveWorld()
		withOnlyKinds(t, kinds...)
		_, err := ResolveSelection(h, src, Selection{AgentIDs: []string{"a"}, Types: []string{IncludeFiles}, TypesGiven: true})
		requireReason(t, err, SelectionReasonOwnerMissing)
	})

	t.Run("closure_fixed_point_cycle_required_by_and_order", func(t *testing.T) {
		h, src, kinds := resolveWorld()
		withOnlyKinds(t, kinds...)
		res, err := ResolveSelection(h, src, Selection{Scope: ScopePick, Roots: []ElementRef{tref("workspace", "w1")}})
		require.NoError(t, err)
		require.Equal(t, []string{"agent:a", "agent:b", "skill:s1", "skill:s2", "connector:c1", "connector:c2", "workspace:w1"}, resolvedRefs(res),
			"members, their skills and servers, s1's server c2 (fixed point; c2 -> s1 cycle ends); agents first, then by Order")
		require.Equal(t, []string{"a", "b"}, res.AgentIDs)
		byRef := map[string]ResolvedItem{}
		for _, it := range res.Items {
			byRef[refText(it.Ref)] = it
		}
		require.True(t, byRef["workspace:w1"].Root)
		require.False(t, byRef["agent:a"].Root)
		require.Equal(t, []string{"workspace:w1"}, byRef["agent:a"].RequiredBy)
		require.Equal(t, []string{"agent:a", "connector:c2"}, byRef["skill:s1"].RequiredBy)
		require.Equal(t, []string{"skill:s1"}, byRef["connector:c2"].RequiredBy)
		require.Empty(t, byRef["workspace:w1"].RequiredBy)
	})

	t.Run("exclude_wins_and_is_never_expanded", func(t *testing.T) {
		h, src, kinds := resolveWorld()
		withOnlyKinds(t, kinds...)
		res, err := ResolveSelection(h, src, Selection{AgentIDs: []string{"a"}, Exclude: []ElementRef{tref("skill", "s1")}})
		require.NoError(t, err)
		require.Equal(t, []string{"agent:a", "connector:c1"}, resolvedRefs(res), "c2 is reached only through the excluded s1")
		require.Equal(t, []ElementRef{tref("skill", "s1")}, res.Excluded)
	})

	t.Run("excluding_a_root_removes_it_and_its_owned_parts", func(t *testing.T) {
		h, src, kinds := resolveWorld()
		withOnlyKinds(t, kinds...)
		res, err := ResolveSelection(h, src, Selection{Scope: ScopePick, AgentIDs: []string{"b"}, Roots: []ElementRef{tref("workspace", "w1")},
			Exclude: []ElementRef{tref("workspace", "w1")}, Types: []string{IncludeMemory}, TypesGiven: true})
		require.NoError(t, err)
		require.Equal(t, []string{"agent:b", "agent_memory:b<agent:b", "skill:s2"}, resolvedRefs(res))
	})

	t.Run("owned_parts_by_types_right_after_owner", func(t *testing.T) {
		h, src, kinds := resolveWorld()
		withOnlyKinds(t, kinds...)
		res, err := ResolveSelection(h, src, Selection{Scope: ScopeWorkspace, Roots: []ElementRef{tref("workspace", "w1")},
			Types: []string{IncludeMemory, IncludeFiles}, TypesGiven: true, Exclude: []ElementRef{tref("agent_memory", "b")}})
		require.NoError(t, err)
		require.Equal(t, []string{
			"agent:a", "agent_memory:a<agent:a", "agent:b",
			"skill:s1", "skill:s2", "connector:c1", "connector:c2",
			"workspace:w1", "agent_memory:w1<workspace:w1", "work_files:w1<workspace:w1",
		}, resolvedRefs(res), "an owned exclusion of a surviving owner is accepted and applied (R3, R4)")
		require.Equal(t, ScopeWorkspace, res.Scope)
	})

	t.Run("types_absent_none_and_given_empty_none", func(t *testing.T) {
		h, src, kinds := resolveWorld()
		withOnlyKinds(t, kinds...)
		for _, sel := range []Selection{
			{AgentIDs: []string{"z"}},
			{AgentIDs: []string{"z"}, Types: []string{}, TypesGiven: true},
		} {
			res, err := ResolveSelection(h, src, sel)
			require.NoError(t, err)
			require.Equal(t, []string{"agent:z"}, resolvedRefs(res))
		}
	})

	t.Run("everything_takes_custom_agents_and_root_eligible_catalog_with_default_types", func(t *testing.T) {
		h, src, kinds := resolveWorld()
		withOnlyKinds(t, kinds...)
		res, err := ResolveSelection(h, src, Selection{Scope: ScopeEverything})
		require.NoError(t, err)
		got := strings.Join(resolvedRefs(res), " ")
		require.Equal(t, "agent:a agent_memory:a<agent:a agent:b agent_memory:b<agent:b agent:z agent_memory:z<agent:z "+
			"skill:s1 skill:s2 connector:c1 connector:c2 workspace:w1 agent_memory:w1<workspace:w1 work_files:w1<workspace:w1", got,
			"no core agent, no built-in or unexportable skill; memory and files ticked by default (Q130)")
		require.NotContains(t, got, "core1")
		require.NotContains(t, got, "builtin-skill")
		require.NotContains(t, got, "broken")
	})

	t.Run("everything_types_given_empty_means_none", func(t *testing.T) {
		h, src, kinds := resolveWorld()
		withOnlyKinds(t, kinds...)
		res, err := ResolveSelection(h, src, Selection{Scope: ScopeEverything, Types: []string{}, TypesGiven: true})
		require.NoError(t, err)
		require.NotContains(t, strings.Join(resolvedRefs(res), " "), "<")
	})

	t.Run("every_kind_asked_about_every_frontier_ref_agents_included", func(t *testing.T) {
		h, src, kinds := resolveWorld()
		var asked [][]ElementRef
		sk, ok := kinds[0].(resolveKind)
		require.True(t, ok)
		sk.asked = &asked
		kinds[0] = sk
		withOnlyKinds(t, kinds...)
		_, err := ResolveSelection(h, src, Selection{AgentIDs: []string{"a"}})
		require.NoError(t, err)
		var seen []string
		for _, a := range asked {
			for _, r := range a {
				seen = append(seen, refText(r))
			}
		}
		require.Subset(t, seen, []string{"agent:a", "skill:s1", "connector:c1", "connector:c2"})
	})

	t.Run("agent_record_failure_names_the_agent", func(t *testing.T) {
		withOnlyKinds(t)
		h, src, _ := resolveWorld()
		src.fail = map[string]error{"b": errors.New("disk gone")}
		_, err := ResolveSelection(h, src, Selection{AgentIDs: []string{"a", "b"}})
		require.Error(t, err)
		require.Contains(t, err.Error(), "disk gone")
	})

	t.Run("core_agent_left_to_the_export_refusal", func(t *testing.T) {
		withOnlyKinds(t)
		h, src, _ := resolveWorld()
		res, err := ResolveSelection(h, src, Selection{AgentIDs: []string{"a", "core1"}})
		require.NoError(t, err)
		require.Contains(t, res.AgentIDs, "core1")
	})
}
