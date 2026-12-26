// Omnipus — ADR-068 D15.3 / spec FR-065, FR-076, AC-F2: the LINK
// TRAVERSAL `near`/`hops` walks, and its composition with every other filter.
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package knowledgefind

import (
	"context"
	"errors"
	"fmt"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// ---------------------------------------------------------------------------
// WHAT LIVES HERE, AND WHAT DOES NOT (doc.go's boundary, made concrete)
//
// Stage 2 already built the VALIDATION (request.go's applyHops, FR-065's
// third-hop refusal) and the CAPABILITY GATE (query.capabilities' relation-join
// entry, consulted in Find before any retrieval). Neither is touched here.
//
// What this file adds is the WALK: turning `near` + `hops` into the set of
// note PATHS a candidate must belong to, so findRecords can intersect it with
// `words` and the typed filter exactly the way it already intersects those two
// with each other.
//
// A STEP IS A NOTE PATH, never a record number. Every note has a path; an
// ordinary note has no number, and a number is unique only within its record
// type (#2362: Partner 0002 and Item 0002 were one node).
//
// AN EDGE IS ANY LINK THE INDEX HOLDS: a declared relation or person field, a
// link in the body, a link in any other header field.
//
// THE GRAPH IS UNDIRECTED. D5: "a relation is declared on one side and stored
// on one side; the inverse is derived." For a READER WALKING THE GRAPH a
// stored edge and its derived inverse are the SAME HOP — pkg/knowledge's own
// Neighborhood (ADR-067, which D15.3 names as near/hops' conceptual ancestor)
// already walks outbound and inbound links identically, and this graph does
// the same over declared relations and ordinary wikilinks together.
//
// THE ORIGIN COUNTS AS "WITHIN 0 HOPS" and is included in the reachable set —
// again matching Neighborhood's own "Nodes ... including the origin". A query
// with a type filter the seed itself does not satisfy never notices; a query
// with no type filter (or one the seed DOES satisfy) is allowed to return the
// seed's own record, which is the answer a reader actually wants for "Acme and
// everything within 1 hop of it".
// ---------------------------------------------------------------------------

// MaxHopTraversalEdges bounds the stored links a near/hops query may visit
// while building its reachability graph: relations, body links and header-field
// links together, each stored link counted once.
//
// It reuses FR-065a's own reasoning rather than inventing a fourth number: "the
// total number of borrowed values a query may materialise is capped at 50,000
// — the same ceiling as FR-064's B1, deliberately, so there is one number to
// reason about." This traversal has the identical shape — an unbounded cost
// B1 never sees, because the graph scan CANNOT be narrowed by the query's own
// `type`/`kind` (a path from a company to a deal crosses record types by
// definition, D6/D10) — so it borrows the same ceiling for the same reason.
//
// It is a var, not a const, so a bound test can shrink it rather than writing
// 50,001 real link rows for every assertion that needs to see the OTHER
// side of the boundary; production code never assigns it.
var MaxHopTraversalEdges = propindex.BoundNarrowedCandidates

// errHopTraversalBoundExceeded aborts the link streams. It never reaches a
// caller: buildRelationGraph translates it into the wire refusal, exactly the
// way propindex's own BoundError never reaches knowledge_find's response either.
var errHopTraversalBoundExceeded = errors.New("knowledgefind: link graph traversal exceeded its edge bound")

// nearWikilink turns `near`'s two accepted forms, a bare note path or name or a
// [[wikilink]], into one Wikilink for Deps.Resolve. Only the case without a
// Deps.ResolveNear needs it; everything else resolves through ResolveNear.
func nearWikilink(near string) records.Wikilink {
	if wl, ok := records.ParseWikilink(near); ok {
		return wl
	}
	return records.Wikilink{Target: near, Raw: "[[" + near + "]]"}
}

// relationGraph is the undirected reachability graph one query computes once
// and re-uses for every hop level it walks. Its nodes are note paths.
type relationGraph struct {
	adjacency map[string]map[string]bool
}

// add records ONE resolved edge in BOTH directions. A self-loop (a note that
// links to itself) is dropped: it adds no reachability.
func (g *relationGraph) add(a, b string) {
	if a == b {
		return
	}
	if g.adjacency == nil {
		g.adjacency = map[string]map[string]bool{}
	}
	if g.adjacency[a] == nil {
		g.adjacency[a] = map[string]bool{}
	}
	if g.adjacency[b] == nil {
		g.adjacency[b] = map[string]bool{}
	}
	g.adjacency[a][b] = true
	g.adjacency[b][a] = true
}

// within returns every note path reachable from seed in AT MOST hops
// undirected steps, INCLUDING seed itself.
//
// It is a pure SET computation: a node is reachable or it is not, and that
// answer does not depend on the ORDER edges were visited to discover it —
// Go's randomised map iteration changes which goroutine-local order the
// `range`s below run in from one call to the next, and the reachable SET is
// identical regardless, which is what TestNear_DeterministicAcross50Runs
// checks at the response's rendered ROW ORDER rather than at this
// intermediate structure (a set has no order to assert on by itself).
func (g *relationGraph) within(seed string, hops int) map[string]bool {
	reached := map[string]bool{seed: true}
	frontier := map[string]bool{seed: true}
	for level := 0; level < hops; level++ {
		next := map[string]bool{}
		for node := range frontier {
			for nb := range g.adjacency[node] {
				if !reached[nb] {
					next[nb] = true
				}
			}
		}
		if len(next) == 0 {
			break
		}
		for nb := range next {
			reached[nb] = true
		}
		frontier = next
	}
	return reached
}

// buildRelationGraph streams every link in the caller's workspace scope EXACTLY
// ONCE and assembles it into an undirected adjacency graph over note paths.
//
// It cannot narrow by the query's own `type` or `kind`: a path from a company
// to a deal crosses record types by definition, so type-narrowing the SCAN
// would silently prune paths the query never asked to exclude — a worse
// defect than the one B1 exists to prevent, because it would look like a
// SMALLER answer rather than a WRONG one. `PathPrefix` (workspace scope,
// D15.5a) is the one narrowing this scan is allowed, and it is the caller's
// workspace, never the query's own argument.
//
// Two kinds of link add no edge. One that resolves to nothing leads nowhere:
// check_integrity reports it for a relation or a body link, but not for a link in
// any other header field. One to a file that is not a note is skipped by that
// file's own indexed kind: otherwise two notes that embed the same logo would be
// neighbours. An embedded NOTE is an edge like any other link.
//
// Bounded at MaxHopTraversalEdges over all three reads together, enforced as a
// STREAMING ABORT rather than a pre-count: the store exposes no COUNT over the
// child tables (ruling R-A keeps every aggregate off the SQL path — Stage 2
// built exactly one aggregate, CountCandidates over `notes`), so unlike B1 this
// cannot be a precondition. It borrows FR-064's B2 SHAPE (a streaming abort
// during the work) while borrowing FR-065a's B1-sized NUMBER.
func buildRelationGraph(ctx context.Context, d Deps) (*relationGraph, *RefusalError) {
	if d.Store == nil {
		return nil, refuse(problem(generated.RecordProblemCodeIndexUnavailable,
			"the properties index is not open, so the link graph cannot be walked",
			"re-open the knowledge base; run knowledge_describe check_integrity to see the index state"), nil)
	}

	g := &relationGraph{}
	err := streamNoteEdges(ctx, d, g.add)
	if err != nil {
		if errors.Is(err, errHopTraversalBoundExceeded) {
			return nil, refuse(problem(generated.RecordProblemCodeHopTraversalBoundExceeded,
				fmt.Sprintf("this workspace's link graph holds more than %s links; "+
					"near/hops scans every link and relation in scope to cross record types "+
					"safely, and cannot do that here as one call", group3(MaxHopTraversalEdges)),
				"there is no filter that narrows this scan — near/hops walks the whole "+
					"workspace's link graph regardless of near or hops; mount a narrower "+
					"folder into this workspace, or read the neighbourhood a few knowledge_read "+
					"calls at a time instead"), err)
		}
		return nil, linkStreamRefusal(err)
	}
	return g, nil
}

// linkStreamRefusal is the refusal for a link read that stopped before its end.
func linkStreamRefusal(err error) *RefusalError {
	return refuse(problem(generated.RecordProblemCodeIndexUnavailable,
		fmt.Sprintf("the properties index could not stream links and relations: %v", err),
		"run knowledge_describe check_integrity"), err)
}

// streamNoteEdges calls add(from, to) with the two note paths of every link that
// leads to a note. The source is the row's own path; the target is resolved with
// Deps.ResolveNear, once per distinct target.
func streamNoteEdges(ctx context.Context, d Deps, add func(from, to string)) error {
	sel := propindex.Selector{PathPrefix: d.PathPrefix}
	if d.OnLinkWalk != nil {
		defer d.OnLinkWalk()()
	}

	resolved := map[string]string{} // target -> note path, "" when it adds no edge
	links := 0
	edge := func(from, target string) error {
		links++
		if links > MaxHopTraversalEdges {
			return errHopTraversalBoundExceeded
		}
		to, seen := resolved[target]
		if !seen {
			if p, ok := d.ResolveNear(target); ok {
				note, found, err := d.Store.NoteAt(ctx, p)
				if err != nil {
					return err
				}
				if !found || note.Path != p || note.Kind != propindex.KindAttachment {
					to = p
				}
			}
			resolved[target] = to
		}
		if to != "" {
			add(from, to)
		}
		return nil
	}

	if err := d.Store.Relations(ctx, sel, func(h propindex.RelationHit) error {
		return edge(h.Path, h.Relation.Target)
	}); err != nil {
		return err
	}
	link := func(h propindex.LinkHit) error { return edge(h.Path, h.Link.Target) }
	if err := d.Store.Links(ctx, sel, link); err != nil {
		return err
	}
	if err := d.Store.HeaderLinks(ctx, sel, link); err != nil {
		return err
	}
	// A target whose lookup failed, or was cancelled, was left out above as "not
	// resolved".
	if d.ResolveErr != nil {
		if err := d.ResolveErr(); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// lookupRefusal tells a start note that could not be looked up apart from one
// that does not exist: nil means the lookup itself was sound.
func lookupRefusal(ctx context.Context, d Deps) *RefusalError {
	// A cancelled or timed-out question stops the lookup too, and says nothing
	// about whether the note exists. It is refused as when the links stop.
	if err := ctx.Err(); err != nil {
		return linkStreamRefusal(err)
	}
	if d.ResolveErr != nil {
		if err := d.ResolveErr(); err != nil {
			return refuse(problem(generated.RecordProblemCodeIndexUnavailable,
				fmt.Sprintf("the properties index could not be read to find the note near names: %v", err),
				"run knowledge_describe check_integrity"), err)
		}
	}
	return nil
}

// nearReachable resolves q.near/q.hops into the set of note paths the candidate
// stream must intersect against: every note within `hops` links of the anchor,
// the anchor itself included.
//
// A `near` that names no note is REFUSED by name (UAT 2026-09-13, D-58): it is
// typically free text ("budget overrun") from a caller who took `near` for a
// text search, and "COMPLETE: yes — 0 records matched" would be a confident zero
// about a question the engine never evaluated.
//
// The host wires Deps.Resolve and Deps.ResolveNear from one resolver, both or
// neither. Without Resolve every near is refused. With Resolve alone, a near
// that names a record is refused too, because its links cannot be walked, and so
// is one whose lookup failed; one that names nothing Resolve knows returns a nil
// set, a ZERO-HIT answer, because absence cannot be proven without ResolveNear.
func nearReachable(ctx context.Context, d Deps, q *query) (map[string]bool, *RefusalError) {
	noResolver := func() *RefusalError {
		return refuse(problem(generated.RecordProblemCodeIndexUnavailable,
			"near/hops needs relation resolution, and this knowledge base has none wired in",
			"re-open the knowledge base; run knowledge_describe check_integrity to see the index state"), nil)
	}
	if d.Resolve == nil {
		return nil, noResolver()
	}
	if d.ResolveNear == nil {
		if _, ok := d.Resolve(nearWikilink(q.near)); ok {
			return nil, noResolver()
		}
		return nil, lookupRefusal(ctx, d)
	}

	anchor, ok := d.ResolveNear(q.near)
	if !ok || anchor == "" {
		if refusal := lookupRefusal(ctx, d); refusal != nil {
			return nil, refusal
		}
		return nil, refuse(problem(generated.RecordProblemCodeNearUnresolved,
			fmt.Sprintf("near names no note in this knowledge base: %q — near takes a note path or a "+
				"[[wikilink]] and walks the link graph out from it; it is not a text search", q.near),
			"use words for free text, or name a note that exists (knowledge_describe lists record ids; "+
				"knowledge_find words=... finds notes by content) and pass its path or [[title]] as near"), nil)
	}
	g, refusal := buildRelationGraph(ctx, d)
	if refusal != nil {
		return nil, refusal
	}
	return g.within(anchor, q.hops), nil
}
