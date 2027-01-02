package omnpkg

// resolve_selection.go — the one selection resolver (epic #1094 landing 1,
// base S5 rules R1–R6; Chief Architect ruling F7). Review, export, catalog
// and CLI call it; no entry point resolves a selection on its own.

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// ResolveSelection turns sel into the list of items (S5): the scope rules
// and their refusals, dependencies to a fixed point (R2), the exclusion
// check (R3), owned parts by types (R4) and the order (R6). Requires after
// exclusion (R5) are written by each kind's Collect from the result; the
// result's Excluded lists what exclude removed.
//
// A B2-shaped request (scope agents or empty, agent IDs only) gives B2's set
// and order. Built-in and core agents named in agent_ids are left to the
// export's own refusal (core_agent_not_exportable, in selection order, as in
// B2); Everything never includes them, but takes their memories along with
// the memory part (builtInMemories).
//
// Each kind's Dependencies is asked once per frontier ref (a kind answers
// per ref, so the union is the answer for the whole frontier, I24); this
// gives required_by for every pulled-in item.
func ResolveSelection(h Host, src ExportSource, sel Selection) (*ResolvedSelection, error) {
	scope := sel.Scope
	if scope == "" {
		scope = ScopeAgents
	}
	if err := checkSelectionShape(h, scope, sel); err != nil {
		return nil, err
	}
	r := &resolver{h: h, src: src, sel: sel, scope: scope}
	roots, err := r.roots()
	if err != nil {
		return nil, err
	}
	excluded := make(map[ElementRef]bool, len(sel.Exclude))
	for _, e := range sel.Exclude {
		excluded[e] = true
	}
	full, err := r.closure(roots, nil)
	if err != nil {
		return nil, err
	}
	kept, err := r.closure(roots, excluded)
	if err != nil {
		return nil, err
	}
	if err = r.checkExcludes(full, kept, excluded); err != nil {
		return nil, err
	}
	owned, err := r.ownedParts(kept, excluded)
	if err != nil {
		return nil, err
	}
	return r.order(kept, owned, r.builtInMemories(excluded))
}

// selectionErr is export_selection_invalid with a word reason (S5 table).
func selectionErr(reason string, kv ...string) *PackageError {
	return newErr(CodeExportSelectionInvalid, append([]string{"reason", reason}, kv...)...)
}

func refText(r ElementRef) string { return r.Type + ":" + r.ID }

// checkSelectionShape applies the S5 scope table: roots per scope, counts,
// duplicates, root eligibility and built-in skills.
func checkSelectionShape(h Host, scope string, sel Selection) error {
	switch scope {
	case ScopeAgents, ScopePick, ScopeWorkspace, ScopeEverything:
	default:
		return selectionErr(SelectionReasonScopeRootsMismatch, "scope", scope)
	}
	if len(sel.Exclude) > MaxSelectionRoots {
		return selectionErr(SelectionReasonTooManyRoots, "count", strconv.Itoa(len(sel.Exclude)), "limit", strconv.Itoa(MaxSelectionRoots))
	}
	switch scope {
	case ScopeEverything:
		if len(sel.AgentIDs) > 0 || len(sel.Roots) > 0 {
			return selectionErr(SelectionReasonScopeRootsMismatch, "scope", scope)
		}
		return nil
	case ScopeAgents:
		if len(sel.Roots) > 0 {
			return selectionErr(SelectionReasonScopeRootsMismatch, "scope", scope)
		}
	}
	total := len(sel.AgentIDs) + len(sel.Roots)
	if total == 0 {
		return selectionErr(SelectionReasonNoRoots)
	}
	if n := len(sel.AgentIDs); n > MaxBundleAgents {
		return selectionErr(SelectionReasonTooManyAgents, "count", strconv.Itoa(n), "limit", strconv.Itoa(MaxBundleAgents))
	}
	if total > MaxSelectionRoots {
		return selectionErr(SelectionReasonTooManyRoots, "count", strconv.Itoa(total), "limit", strconv.Itoa(MaxSelectionRoots))
	}
	seen := make(map[ElementRef]bool, total)
	for _, id := range sel.AgentIDs {
		ref := ElementRef{Type: ElementTypeAgent, ID: id}
		if seen[ref] {
			return selectionErr(SelectionReasonDuplicateRoot, "ref", refText(ref))
		}
		seen[ref] = true
	}
	for _, ref := range sel.Roots {
		if seen[ref] {
			return selectionErr(SelectionReasonDuplicateRoot, "ref", refText(ref))
		}
		seen[ref] = true
		// Agents come in through agent_ids only: the agent kind (Replace and
		// Merge on import, CA ruling 156) is never a root type.
		k, ok := KindOf(ref.Type)
		if !ok || ref.Type == ElementTypeAgent || len(k.Info().OwnerTypes) > 0 {
			return selectionErr(SelectionReasonRootTypeNotExport, "ref", refText(ref))
		}
		if ref.Type == ElementTypeSkill && h != nil && h.IsBuiltinSkill(ref.ID) {
			return selectionErr(SelectionReasonBuiltInSkill, "ref", refText(ref))
		}
	}
	return nil
}

type resolver struct {
	h     Host
	src   ExportSource
	sel   Selection
	scope string
}

// roots are the chosen items: agent_ids then roots, or for Everything every
// custom agent and every exportable item of every root-eligible kind (R1).
func (r *resolver) roots() ([]ElementRef, error) {
	if r.scope != ScopeEverything {
		out := make([]ElementRef, 0, len(r.sel.AgentIDs)+len(r.sel.Roots))
		for _, id := range r.sel.AgentIDs {
			out = append(out, ElementRef{Type: ElementTypeAgent, ID: id})
		}
		return append(out, r.sel.Roots...), nil
	}
	if r.h == nil {
		return nil, fmt.Errorf("omnpkg: resolve everything: no host")
	}
	var out []ElementRef
	for _, a := range customAgents(r.h) {
		out = append(out, ElementRef{Type: ElementTypeAgent, ID: a.ID})
	}
	if len(out) > MaxBundleAgents {
		return nil, selectionErr(SelectionReasonTooManyAgents, "count", strconv.Itoa(len(out)), "limit", strconv.Itoa(MaxBundleAgents))
	}
	for _, k := range Kinds() {
		info := k.Info()
		if len(info.OwnerTypes) > 0 {
			continue
		}
		items, err := k.Catalog(r.h)
		if err != nil {
			return nil, fmt.Errorf("omnpkg: resolve everything: %s catalog: %w", info.Type, err)
		}
		for _, it := range items {
			if !it.Exportable || it.Owner != "" {
				continue
			}
			if info.Type == ElementTypeSkill && r.h.IsBuiltinSkill(it.ID) {
				continue
			}
			out = append(out, ElementRef{Type: info.Type, ID: it.ID})
		}
	}
	return out, nil
}

// closureResult is the R2 closure: the refs in the order they were added,
// whether each was a root, and which items pulled each one in.
type closureResult struct {
	refs       []ElementRef
	in         map[ElementRef]bool
	root       map[ElementRef]bool
	requiredBy map[ElementRef][]string
}

// closure adds the roots, then asks every registered kind about each ref of
// the last round until nothing new appears (R2). Excluded refs are never
// added and never expanded.
func (r *resolver) closure(roots []ElementRef, excluded map[ElementRef]bool) (*closureResult, error) {
	c := &closureResult{in: map[ElementRef]bool{}, root: map[ElementRef]bool{}, requiredBy: map[ElementRef][]string{}}
	var frontier []ElementRef
	for _, ref := range roots {
		if excluded[ref] || c.in[ref] {
			continue
		}
		c.in[ref], c.root[ref] = true, true
		c.refs = append(c.refs, ref)
		frontier = append(frontier, ref)
	}
	kinds := Kinds()
	for len(frontier) > 0 {
		var next []ElementRef
		for _, from := range frontier {
			for _, k := range kinds {
				deps, err := k.Dependencies(r.h, []ElementRef{from})
				if err != nil && slices.Contains(r.sel.Exclude, from) {
					// Only the closure without exclusions gets here: an item
					// left out because it can't be read never blocks the rest.
					continue
				}
				if err != nil {
					return nil, fmt.Errorf("omnpkg: resolve: %s dependencies of %s: %w", k.Info().Type, refText(from), err)
				}
				for _, d := range deps {
					if excluded[d] {
						continue
					}
					if !c.root[d] && !slices.Contains(c.requiredBy[d], refText(from)) {
						c.requiredBy[d] = append(c.requiredBy[d], refText(from))
					}
					if c.in[d] {
						continue
					}
					c.in[d] = true
					c.refs = append(c.refs, d)
					next = append(next, d)
				}
			}
		}
		frontier = next
	}
	return c, nil
}

// allIncludeOptions is every include option, for the R3 owned-exclusion
// check ("whether or not types selects it").
var allIncludeOptions = []string{IncludeMemory, IncludeKnowledge, IncludeFiles}

// checkExcludes applies R3: each exclude entry is in the closure computed
// without exclusions, or is an owned part of an owner that survives them.
func (r *resolver) checkExcludes(full, kept *closureResult, excluded map[ElementRef]bool) error {
	for _, e := range r.sel.Exclude {
		if full.in[e] {
			continue
		}
		ok, err := r.isOwnedPartOfSurvivor(e, kept, excluded)
		if err != nil {
			return err
		}
		if !ok {
			return selectionErr(SelectionReasonExcludeNotInSelected, "ref", refText(e))
		}
	}
	return nil
}

func (r *resolver) isOwnedPartOfSurvivor(e ElementRef, kept *closureResult, excluded map[ElementRef]bool) (bool, error) {
	k, ok := KindOf(e.Type)
	if !ok || len(k.Info().OwnerTypes) == 0 {
		return false, nil
	}
	for _, owner := range r.builtInOwners() {
		if e == memoryRef(owner) {
			return true, nil
		}
	}
	for _, owner := range kept.refs {
		if excluded[owner] || !slices.Contains(k.Info().OwnerTypes, owner.Type) {
			continue
		}
		parts, err := k.Owned(r.h, owner, allIncludeOptions)
		if err != nil {
			return false, fmt.Errorf("omnpkg: resolve: %s owned parts of %s: %w", e.Type, refText(owner), err)
		}
		if slices.Contains(parts, e) {
			return true, nil
		}
	}
	return false, nil
}

// effectiveTypes is R4's include options: exactly the given ones, else the
// Everything default, else none.
func (r *resolver) effectiveTypes() []string {
	switch {
	case r.sel.TypesGiven:
		return r.sel.Types
	case r.scope == ScopeEverything:
		return EverythingDefaultTypes
	}
	return nil
}

// builtInOwners are the built-in agents whose memory this selection can
// carry without the agent: only Everything has any.
func (r *resolver) builtInOwners() []ElementRef {
	if r.scope != ScopeEverything || r.h == nil {
		return nil
	}
	if _, ok := KindOf(ElementTypeAgentMemory); !ok {
		return nil
	}
	return exportableBuiltIns(r.h)
}

// builtInMemories are the memories of built-in agents Everything takes along
// with the memory part, minus excluded ones. An agent without a memory adds
// nothing; one whose memory can't be read stays, so the export names it.
func (r *resolver) builtInMemories(excluded map[ElementRef]bool) []ElementRef {
	if !slices.Contains(r.effectiveTypes(), IncludeMemory) {
		return nil
	}
	var out []ElementRef
	for _, owner := range r.builtInOwners() {
		ref := memoryRef(owner)
		if excluded[ref] {
			continue
		}
		if found, _, err := surveyMemory(r.h, owner, nil); found || err != nil {
			out = append(out, ref)
		}
	}
	return out
}

// ownedParts applies R4: for each surviving owner, the owned parts of every
// owned kind whose include option is on, minus excluded refs. Returns the
// parts per owner. A given option with no matching owner is owner_missing; a
// built-in agent whose memory travels counts as one.
func (r *resolver) ownedParts(kept *closureResult, excluded map[ElementRef]bool) (map[ElementRef][]ElementRef, error) {
	types := r.effectiveTypes()
	out := map[ElementRef][]ElementRef{}
	if len(types) == 0 {
		return out, nil
	}
	seen := map[ElementRef]bool{}
	for _, opt := range types {
		matched := opt == IncludeMemory && len(r.builtInOwners()) > 0
		for _, k := range Kinds() {
			info := k.Info()
			if info.IncludeOption != opt || len(info.OwnerTypes) == 0 {
				continue
			}
			for _, owner := range kept.refs {
				if !slices.Contains(info.OwnerTypes, owner.Type) {
					continue
				}
				matched = true
				parts, err := k.Owned(r.h, owner, []string{opt})
				if err != nil {
					return nil, fmt.Errorf("omnpkg: resolve: %s owned parts of %s: %w", info.Type, refText(owner), err)
				}
				for _, p := range parts {
					if excluded[p] || seen[p] || kept.in[p] {
						continue
					}
					seen[p] = true
					out[owner] = append(out[owner], p)
				}
			}
		}
		if !matched && r.sel.TypesGiven {
			return nil, selectionErr(SelectionReasonOwnerMissing, "type", opt)
		}
	}
	return out, nil
}

// order applies R6: agents in B2 order (name with letter case ignored, then
// ID), then the other kinds by Order (then type, then ID), each owner
// followed right away by its owned parts (by Order, type, ID). The memories of
// built-in agents, whose owner is not an item, come right after the agents.
func (r *resolver) order(kept *closureResult, owned map[ElementRef][]ElementRef, builtIn []ElementRef) (*ResolvedSelection, error) {
	type agentRow struct{ id, name string }
	var agents []agentRow
	var others []ElementRef
	for _, ref := range kept.refs {
		if ref.Type == ElementTypeAgent {
			name, err := r.agentName(ref.ID)
			if err != nil {
				return nil, err
			}
			agents = append(agents, agentRow{ref.ID, name})
			continue
		}
		others = append(others, ref)
	}
	slices.SortStableFunc(agents, func(a, b agentRow) int {
		if c := strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name)); c != 0 {
			return c
		}
		return strings.Compare(a.id, b.id)
	})
	slices.SortStableFunc(others, compareByKind)

	res := &ResolvedSelection{Scope: r.scope, Excluded: slices.Clone(r.sel.Exclude)}
	add := func(ref ElementRef) {
		res.Items = append(res.Items, ResolvedItem{Ref: ref, Root: kept.root[ref], RequiredBy: kept.requiredBy[ref]})
		parts := slices.Clone(owned[ref])
		slices.SortStableFunc(parts, compareByKind)
		for _, p := range parts {
			res.Items = append(res.Items, ResolvedItem{Ref: p, Owner: refText(ref)})
		}
	}
	for _, a := range agents {
		res.AgentIDs = append(res.AgentIDs, a.id)
		add(ElementRef{Type: ElementTypeAgent, ID: a.id})
	}
	for _, ref := range builtIn {
		res.Items = append(res.Items, ResolvedItem{Ref: ref, Owner: ref.ID})
	}
	for _, ref := range others {
		add(ref)
	}
	return res, nil
}

func compareByKind(a, b ElementRef) int {
	if c := kindOrder(a.Type) - kindOrder(b.Type); c != 0 {
		return c
	}
	if c := strings.Compare(a.Type, b.Type); c != 0 {
		return c
	}
	return strings.Compare(a.ID, b.ID)
}

func kindOrder(t string) int {
	if k, ok := KindOf(t); ok {
		return k.Info().Order
	}
	return 0
}

// agentName reads the agent's display name for the B2 order, with the
// export's own refusals for a record it cannot read (collectAgentFiles). A
// core agent is not read: the export refuses it (core_agent_not_exportable).
func (r *resolver) agentName(id string) (string, error) {
	if r.src == nil {
		return "", fmt.Errorf("omnpkg: resolve: no export source for agent %s", id)
	}
	if r.src.IsCoreAgent(id) {
		return "", nil
	}
	raw, err := r.src.AgentRecord(id)
	if err != nil {
		return "", withAgentID(sourceErr("read agent record", err), id)
	}
	if len(raw) > MaxAgentFileBytes {
		return "", newErr(CodeAgentFileUnreadable, "file", AgentRecordName, "check", CheckTooLarge, "agent_id", id)
	}
	var rec struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		return "", fmt.Errorf("omnpkg: agent %s: stored record is not valid JSON: %w", id, err)
	}
	return rec.Name, nil
}
