// Omnipus — issue #2362, the RED tests: failing today on the unreleased code,
// each for the reason the issue reports. Expected values come from the issue,
// #2362's accepted row set and the ratified relation-identity spec — see
// near_links_identity_fixture_test.go for the full oracle list.
//
// The three faults, one cause (bare record number as identity):
//   1. `near` walks typed relations keyed by the bare record number, and
//      follows no ordinary links (body or undeclared header fields).
//   2. The relation filter compares link targets by the bare number, so two
//      records of different types that share a number compare equal.
//   3. Grouping and distinct-value counts bucket by the same bare number.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package knowledgefind_test

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// ---------------------------------------------------------------------------
// corpora
// ---------------------------------------------------------------------------

// plainChainEnv is the plain-chain case: three ordinary notes chained by body
// links, no records, no relations:
//
//	North Pier --link--> Lantern --link--> Mist Bell
func plainChainEnv(t *testing.T) *linkEnv {
	b := newLinkEnvBuilder(t)
	b.write("North Pier.md", "the pier walks to [[Lantern]] at dusk.\n")
	b.write("Lantern.md", "the lantern sees [[Mist Bell]] from above.\n")
	b.write("Mist Bell.md", "the bell rings over the water, linking nowhere.\n")
	return b.finish()
}

// mixedChainEnv mixes a relation and an ordinary link (in both orders, and
// composed with words/type/filter) plus the kept case of a
// note without a number mid-walk. All record ids are prefixed and unique, so
// the identity fault cannot confound these link-walk tests:
//
//	Barge A     --relation(wharf)--> Wharf One --link--> Barge B      (relation, then link)
//	Dock Log    --link-----------> Wharf Two --relation(wharf)--> Barge F (link, then relation)
//	Barge C     --relation(wharf)--> Quay Notes (NO record number) --link--> Barge D
func mixedChainEnv(t *testing.T) *linkEnv {
	b := newLinkEnvBuilder(t)
	b.write("Barge A.md", "---\ntype: barge\nid: \"BG-0001\"\nname: Barge A\nwharf: \"[[Wharf One]]\"\n---\n")
	b.write("Wharf One.md", "---\ntype: wharf\nid: \"WH-0001\"\nname: Wharf One\n---\n\nmoored beside [[Barge B]] all season.\n")
	b.write("Barge B.md", "---\ntype: barge\nid: \"BG-0002\"\nname: Barge B\n---\n")
	b.write("Dock Log.md", "the dock log lists [[Wharf Two]] for tonight.\n")
	b.write("Wharf Two.md", "---\ntype: wharf\nid: \"WH-0002\"\nname: Wharf Two\nmoors: \"[[Barge F]]\"\n---\n")
	b.write("Barge F.md", "---\ntype: barge\nid: \"BG-0006\"\nname: Barge F\n---\n")
	b.write("Barge C.md", "---\ntype: barge\nid: \"BG-0003\"\nname: Barge C\nwharf: \"[[Quay Notes]]\"\n---\n")
	b.write("Quay Notes.md", "the quay keeper's notes point to [[Barge D]].\n")
	b.write("Barge D.md", "---\ntype: barge\nid: \"BG-0004\"\nname: Barge D\n---\n")
	return b.finish()
}

// nearCounterEnv is the issue's counter shape (unprefixed types, numbers
// unique only within one type):
//
//	Partner One (0001) --ally--> Partner Two (0002)
//	Item A (0001) --partner--> Partner One
//	Item B (0002) --partner--> Partner Two
//	Item C (0003) --partner--> Partner One
//
// The issue's seen answer: one step from Partner One also returned Item B,
// which is two steps away.
func nearCounterEnv(t *testing.T) *linkEnv {
	b := newLinkEnvBuilder(t)
	b.write("Partner One.md", "---\ntype: partner\nid: \"0001\"\nname: Partner One\nally: \"[[Partner Two]]\"\n---\n")
	b.write("Partner Two.md", "---\ntype: partner\nid: \"0002\"\nname: Partner Two\n---\n")
	b.write("Item A.md", "---\ntype: item\nid: \"0001\"\nname: Item A\npartner: \"[[Partner One]]\"\n---\n")
	b.write("Item B.md", "---\ntype: item\nid: \"0002\"\nname: Item B\npartner: \"[[Partner Two]]\"\n---\n")
	b.write("Item C.md", "---\ntype: item\nid: \"0003\"\nname: Item C\npartner: \"[[Partner One]]\"\n---\n")
	return b.finish()
}

// filterCounterEnv is the issue's filter shape: two record types without a
// prefix, Item B relating to Partner Two, both numbered 0002 in their own
// types, and no record relating to Item B.
func filterCounterEnv(t *testing.T) *linkEnv {
	b := newLinkEnvBuilder(t)
	b.write("Partner One.md", "---\ntype: partner\nid: \"0001\"\nname: Partner One\n---\n")
	b.write("Partner Two.md", "---\ntype: partner\nid: \"0002\"\nname: Partner Two\n---\n")
	b.write("Item A.md", "---\ntype: item\nid: \"0001\"\nname: Item A\npartner: \"[[Partner One]]\"\n---\n")
	b.write("Item B.md", "---\ntype: item\nid: \"0002\"\nname: Item B\npartner: \"[[Partner Two]]\"\n---\n")
	return b.finish()
}

// groupCounterEnv is the issue's grouping shape: Item C's
// link to another type was written by hand into the file, as in Obsidian.
func groupCounterEnv(t *testing.T) *linkEnv {
	b := newLinkEnvBuilder(t)
	b.write("Partner One.md", "---\ntype: partner\nid: \"0001\"\nname: Partner One\n---\n")
	b.write("Partner Two.md", "---\ntype: partner\nid: \"0002\"\nname: Partner Two\n---\n")
	b.write("Thing One.md", "---\ntype: thing\nid: \"0001\"\nname: Thing One\n---\n")
	b.write("Thing Two.md", "---\ntype: thing\nid: \"0002\"\nname: Thing Two\n---\n")
	b.write("Item A.md", "---\ntype: item\nid: \"0001\"\nname: Item A\npartner: \"[[Partner One]]\"\n---\n")
	b.write("Item B.md", "---\ntype: item\nid: \"0002\"\nname: Item B\npartner: \"[[Partner Two]]\"\n---\n")
	b.write("Item C.md", "---\ntype: item\nid: \"0003\"\nname: Item C\npartner: \"[[Thing Two]]\"\n---\n")
	return b.finish()
}

// noSchemaCounterEnv is the #2362 fault's own shape: the two colliding
// records are notes of types that have NO schema at all, so the index stores
// an EMPTY record type for them (a record type is stored only from a schema)
// and their whole identity on today's code is the bare number. Two declared
// items point at one each.
//
//	Alpha Note (type noschema-alpha, no schema, id 0002)
//	Beta Note  (type noschema-beta,  no schema, id 0002)
//	Item A (item) --partner--> Alpha Note
//	Item B (item) --partner--> Beta Note
func noSchemaCounterEnv(t *testing.T) *linkEnv {
	b := newLinkEnvBuilder(t)
	b.write("Alpha Note.md", "---\ntype: noschema-alpha\nid: \"0002\"\nname: Alpha Note\n---\n")
	b.write("Beta Note.md", "---\ntype: noschema-beta\nid: \"0002\"\nname: Beta Note\n---\n")
	b.write("Item A.md", "---\ntype: item\nid: \"0001\"\nname: Item A\npartner: \"[[Alpha Note]]\"\n---\n")
	b.write("Item B.md", "---\ntype: item\nid: \"0003\"\nname: Item B\npartner: \"[[Beta Note]]\"\n---\n")
	return b.finish()
}

// uniqueCounterEnv is the distinct-count case: two items whose relation targets are
// two DIFFERENT records that share the number 0002 in their own types. The
// distinct-value count must count two targets, not one number.
func uniqueCounterEnv(t *testing.T) *linkEnv {
	b := newLinkEnvBuilder(t)
	b.write("Partner Two.md", "---\ntype: partner\nid: \"0002\"\nname: Partner Two\n---\n")
	b.write("Thing Two.md", "---\ntype: thing\nid: \"0002\"\nname: Thing Two\n---\n")
	b.write("Item B.md", "---\ntype: item\nid: \"0001\"\nname: Item B\npartner: \"[[Partner Two]]\"\n---\n")
	b.write("Item C.md", "---\ntype: item\nid: \"0002\"\nname: Item C\npartner: \"[[Thing Two]]\"\n---\n")
	return b.finish()
}

// cycleEnv is a kept case: a cycle, so the walk must terminate by
// the hop bound with exact sets, never wander or loop.
//
// A ring of FOUR notes (A→B→C→D→A) plus a side note E that only C links to.
// The ring used to have three notes, and the test expected [A, B] at one hop —
// wrong: C links back to A, and the walk counts both directions, so C
// was already a direct neighbour of A at one hop and all three notes fit in
// one hop, leaving the test unable to tell one hop from two. With four, the
// edges (both directions) are A–B, B–C, C–D, D–A, C–E, so one hop from A
// gives {A, B, D}, two hops give {A, B, C, D}, and E — three hops away,
// A→B→C→E — never appears in either answer.
func cycleEnv(t *testing.T) *linkEnv {
	b := newLinkEnvBuilder(t)
	b.write("Cycle A.md", "the cycle starts at [[Cycle B]].\n")
	b.write("Cycle B.md", "the cycle continues at [[Cycle C]].\n")
	b.write("Cycle C.md", "the cycle turns at [[Cycle D]] and shows [[Cycle E]].\n")
	b.write("Cycle D.md", "the cycle closes at [[Cycle A]].\n")
	b.write("Cycle E.md", "the cycle's side note, reached from Cycle C alone.\n")
	return b.finish()
}

// aliasEnv holds the kept link spellings: an alias link and a
// heading link, both of which Store.Links stores with their parsed target.
func aliasEnv(t *testing.T) *linkEnv {
	b := newLinkEnvBuilder(t)
	b.write("North Pier.md", "the pier, quiet tonight.\n")
	b.write("Mist Bell.md", "the bell, quiet tonight.\n")
	b.write("Scrapbook.md", "see [[North Pier|the pier]] and [[Mist Bell#Top]] today.\n")
	return b.finish()
}

// embedNoteEnv holds an embed of a NOTE. The skip rule is about
// the TARGET ("a link to a file that isn't a note ... is skipped too;
// otherwise two notes with the same logo would be neighbours") — so an embed
// whose target IS a note is an edge like any other stored link.
func embedNoteEnv(t *testing.T) *linkEnv {
	b := newLinkEnvBuilder(t)
	b.write("Lantern.md", "the lantern, lit tonight.\n")
	b.write("Poster Wall.md", "the wall shows ![[Lantern]] tonight.\n")
	return b.finish()
}

// headerEnv holds the header-field case: links inside UNDECLARED
// header fields — a single link, a list of links, a link inside a sentence —
// on an ordinary note and on a record, plus a header field without a link
// that must add nothing.
func headerEnv(t *testing.T) *linkEnv {
	b := newLinkEnvBuilder(t)
	b.write("Harbour Log.md", "---\nrelated: \"[[Lantern]]\"\n---\n\nthe harbour log, plain body.\n")
	b.write("Lantern.md", "the lantern, plain body, linking nowhere.\n")
	b.write("Crane One.md", "---\ntype: crane\nid: \"CR-0001\"\nname: Crane One\nmuster: \"[[North Pier]]\"\nmuses:\n  - \"[[Lantern]]\"\n  - \"[[Mist Bell]]\"\nlogline: \"spotted at [[Quay Two]] at dawn\"\n---\n")
	b.write("North Pier.md", "the pier, plain body, linking nowhere.\n")
	b.write("Mist Bell.md", "the bell, plain body, linking nowhere.\n")
	b.write("Quay Two.md", "the quay, plain body, linking nowhere.\n")
	b.write("Blank Note.md", "---\nremark: \"plain text without links\"\n---\n\nnothing to walk to.\n")
	// The parser already
	// stores an UNQUOTED exact wikilink as the text "[[X]]" (FR-030a,
	// wikilink_raw_source_test.go), so the header read covers it like the
	// quoted form. Two shapes: a single value and a list item. Their targets
	// are notes nothing else links to, so every exact set stays clean.
	b.write("Tide Table.md", "---\nrelated: [[Bell Rock]]\n---\n\nthe tide table, plain body.\n")
	b.write("Bell Rock.md", "the rock, plain body, linking nowhere.\n")
	b.write("Watch List.md", "---\nmuses:\n  - [[Fog Horn]]\n---\n\nthe watch list, plain body.\n")
	b.write("Fog Horn.md", "the horn, plain body, linking nowhere.\n")
	return b.finish()
}

// ---------------------------------------------------------------------------
// ordinary links are followed, both directions
// ---------------------------------------------------------------------------

func TestNearLinks_ChainOfPlainNotes_FollowsLinksBothDirections(t *testing.T) {
	env := plainChainEnv(t)

	resp := linkFind(t, env.deps, nearRequest("North Pier", 1))
	assertExactRows(t, "near North Pier hops=1 over a plain-note chain", resp,
		[]string{"Lantern.md", "North Pier.md"})

	resp = linkFind(t, env.deps, nearRequest("North Pier", 2))
	assertExactRows(t, "near North Pier hops=2 over a plain-note chain", resp,
		[]string{"Lantern.md", "Mist Bell.md", "North Pier.md"})

	// Both directions: the graph is undirected (ADR-068 D15.3), so walking out
	// from the chain's END must reach the whole chain through the same links.
	resp = linkFind(t, env.deps, nearRequest("Mist Bell", 1))
	assertExactRows(t, "near Mist Bell hops=1 (reverse direction)", resp,
		[]string{"Lantern.md", "Mist Bell.md"})

	resp = linkFind(t, env.deps, nearRequest("Mist Bell", 2))
	assertExactRows(t, "near Mist Bell hops=2 (reverse direction)", resp,
		[]string{"Lantern.md", "Mist Bell.md", "North Pier.md"})
}

// ---------------------------------------------------------------------------
// a chain mixing a relation and an ordinary link, in
// both orders: relation then link, and link then relation
// ---------------------------------------------------------------------------

func TestNearLinks_MixedRelationAndLinkChain_BothKindsFollowed(t *testing.T) {
	env := mixedChainEnv(t)

	resp := linkFind(t, env.deps, nearRequest("[[Barge A]]", 2))
	assertExactRows(t, "near Barge A hops=2 (relation step, then link step)", resp,
		[]string{"Barge A.md", "Barge B.md", "Wharf One.md"})

	resp = linkFind(t, env.deps, nearRequest("[[Barge B]]", 2))
	assertExactRows(t, "near Barge B hops=2 (reverse: link edge followed back, then relation edge)", resp,
		[]string{"Barge B.md", "Wharf One.md", "Barge A.md"})

	resp = linkFind(t, env.deps, nearRequest("Dock Log", 2))
	assertExactRows(t, "near Dock Log hops=2 (link step, then relation step)", resp,
		[]string{"Dock Log.md", "Wharf Two.md", "Barge F.md"})
}

// ---------------------------------------------------------------------------
// two types without a prefix, same number in both:
// near returns ONLY true neighbours, for 1 and for 2 hops
// ---------------------------------------------------------------------------

func TestNearIdentity_UnprefixedTypesSameNumber_NeighboursOnlyTrueOnes(t *testing.T) {
	env := nearCounterEnv(t)

	// The issue's seen answer for this query: Partner One, Partner Two,
	// Item A — and Item B, "which is two steps away". Item C (a true hop-1
	// neighbour through its own relation) was missing instead.
	resp := linkFind(t, env.deps, nearRequest("[[Partner One]]", 1))
	assertExactRows(t, "near Partner One hops=1 (unprefixed 0001/0002 collision)", resp,
		sortedStrings([]string{"Partner One.md", "Partner Two.md", "Item A.md", "Item C.md"}))

	resp = linkFind(t, env.deps, nearRequest("[[Partner Two]]", 1))
	assertExactRows(t, "near Partner Two hops=1 (unprefixed collision, reverse)", resp,
		sortedStrings([]string{"Partner Two.md", "Partner One.md", "Item B.md"}))

	// At two hops every true neighbour is in: Item B belongs HERE and only here.
	resp = linkFind(t, env.deps, nearRequest("[[Partner One]]", 2))
	assertExactRows(t, "near Partner One hops=2 (unprefixed collision)", resp,
		sortedStrings([]string{
			"Partner One.md", "Partner Two.md",
			"Item A.md", "Item B.md", "Item C.md",
		}))
}

// ---------------------------------------------------------------------------
// a relation filter naming a record of the OTHER type
// with the same number matches nothing; the control (the filter pointing at
// the right record) still matches exactly
// ---------------------------------------------------------------------------

func TestRelationFilter_UnprefixedSameNumber_OtherTypeNumberMatchesNothing(t *testing.T) {
	env := filterCounterEnv(t)
	ask := func(target string) generated.VaultFindRequest {
		typ := "item"
		return generated.VaultFindRequest{Type: &typ, Filter: relationFilter("partner", target)}
	}

	// Control: the issue reports this leg correct today ("partner is Partner
	// Two: correct in both") — stated here so the fault leg cannot pass by an
	// answer that quietly stopped resolving at all.
	resp := linkFind(t, env.deps, ask("Partner Two"))
	assertExactRows(t, "filter partner=[[Partner Two]] (control, unprefixed)", resp,
		[]string{"Item B.md"})

	// The fault: "items whose partner is Item B" — no record relates to Item B,
	// but Item B shares Partner Two's number 0002, so the answer reported one.
	resp = linkFind(t, env.deps, ask("Item B"))
	assertZeroRows(t, "filter partner=[[Item B]]: no record points to an item", resp)
}

// TestRelationFilter_UnprefixedSameNumber_FilterSeparatesTheTwoTargets is the
// forward half of the same fault, over the group corpus: Partner Two (type
// partner) and Thing Two (type thing) both carry the number 0002, and two
// different items relate to them. The filter must pick the referrers of the
// record it NAMES — matching an item whose relation points at the other
// 0002 is a wrong row, not an extra one.
func TestRelationFilter_UnprefixedSameNumber_FilterSeparatesTheTwoTargets(t *testing.T) {
	env := groupCounterEnv(t)
	ask := func(target string) generated.VaultFindRequest {
		typ := "item"
		return generated.VaultFindRequest{Type: &typ, Filter: relationFilter("partner", target)}
	}

	// The control leg, correct today: the filter that names Partner One gets
	// only Item A. Stated so the fault legs cannot pass by an answer that
	// quietly stopped resolving relation values at all.
	resp := linkFind(t, env.deps, ask("Partner One"))
	assertExactRows(t, "filter partner=[[Partner One]] (control)", resp, []string{"Item A.md"})

	// Fault leg 1: Thing Two shares Partner Two's number, so an item pointing
	// at Thing Two matched the filter that names Partner Two.
	resp = linkFind(t, env.deps, ask("Partner Two"))
	assertExactRows(t, "filter partner=[[Partner Two]] must not match the item pointing at Thing Two", resp,
		[]string{"Item B.md"})

	// Fault leg 2, symmetric.
	resp = linkFind(t, env.deps, ask("Thing Two"))
	assertExactRows(t, "filter partner=[[Thing Two]] must not match the item pointing at Partner Two", resp,
		[]string{"Item C.md"})
}

// TestRelationFilterAndGrouping_NoSchemaTypesSameNumber_KeptSeparate is the
// fault's own population: two notes whose types have NO schema, both carrying
// id 0002. The index stores an empty record type for them, so a number is all
// the identity they have on today's code — and a filter and a grouping by a
// relation must still keep the two records apart: each names its own referrer.
// A later fix that identifies these records by their path (or by type plus
// number) satisfies this; identifying them by the bare number does not.
func TestRelationFilterAndGrouping_NoSchemaTypesSameNumber_KeptSeparate(t *testing.T) {
	t.Run("precondition_the_index_stores_an_empty_record_type", func(t *testing.T) {
		env := noSchemaCounterEnv(t)
		// Guarding the fixture itself: if a schema ever matched these types,
		// the notes would carry a stored record type and this row would test
		// a different fault — it could then pass by accident.
		for _, p := range []string{"Alpha Note.md", "Beta Note.md"} {
			var saw *propindex.Candidate
			err := env.store.Candidates(context.Background(), propindex.Selector{PathPrefix: p},
				func(c propindex.Candidate) (propindex.Verdict, error) {
					if c.Path == p {
						cc := c
						saw = &cc
					}
					return propindex.Rejected, nil
				})
			if err != nil {
				t.Fatalf("reading the indexed row for %s: %v", p, err)
			}
			if saw == nil {
				t.Fatalf("the index holds no row for %s; the fixture is not the shape this row is about", p)
			}
			if saw.RecordType != "" || saw.RecordID != "0002" {
				t.Fatalf("%s is stored with record type %q and id %q; this row is about notes whose "+
					"type has NO schema (empty stored type, bare number), and the fixture no longer "+
					"builds that shape", p, saw.RecordType, saw.RecordID)
			}
		}
	})

	t.Run("filter_names_the_right_referrer_only", func(t *testing.T) {
		env := noSchemaCounterEnv(t)
		ask := func(target string) generated.VaultFindRequest {
			typ := "item"
			return generated.VaultFindRequest{Type: &typ, Filter: relationFilter("partner", target)}
		}

		resp := linkFind(t, env.deps, ask("Alpha Note"))
		assertExactRows(t, "filter partner=[[Alpha Note]] (two no-schema types, same number)", resp,
			[]string{"Item A.md"})

		resp = linkFind(t, env.deps, ask("Beta Note"))
		assertExactRows(t, "filter partner=[[Beta Note]] (two no-schema types, same number)", resp,
			[]string{"Item B.md"})
	})

	t.Run("grouping_gives_two_groups", func(t *testing.T) {
		env := noSchemaCounterEnv(t)
		resp := linkFind(t, env.deps, generated.VaultFindRequest{
			Type:    &[]string{"item"}[0],
			GroupBy: &[]generated.VaultFindGroupBy{{Property: "partner"}},
		})
		assertExactGroups(t, "group by partner (two no-schema types, same number)", resp, map[string]struct {
			count int
			paths []string
		}{
			"[[Alpha Note]]": {1, []string{"Item A.md"}},
			"[[Beta Note]]":  {1, []string{"Item B.md"}},
		})
	})
}

// ---------------------------------------------------------------------------
// grouping with a hand-written cross-type link: exact
// groups and exact row counts, labels unchanged
// ---------------------------------------------------------------------------

func TestGroupByRelation_UnprefixedSameNumber_ExactGroupsAndCounts(t *testing.T) {
	env := groupCounterEnv(t)
	resp := linkFind(t, env.deps, generated.VaultFindRequest{
		Type:    &[]string{"item"}[0],
		GroupBy: &[]generated.VaultFindGroupBy{{Property: "partner"}},
	})
	assertExactGroups(t, "group by partner (unprefixed collision)", resp, map[string]struct {
		count int
		paths []string
	}{
		"[[Partner One]]": {1, []string{"Item A.md"}},
		"[[Partner Two]]": {1, []string{"Item B.md"}},
		"[[Thing Two]]":   {1, []string{"Item C.md"}},
	})
}

// ---------------------------------------------------------------------------
// the distinct-value count over two targets sharing one
// number counts TWO, not one
// ---------------------------------------------------------------------------

func TestUniqueAggregate_UnprefixedSameNumber_CountsTwoDistinctTargets(t *testing.T) {
	env := uniqueCounterEnv(t)
	prop := "partner"
	resp := linkFind(t, env.deps, generated.VaultFindRequest{
		Type:      &[]string{"item"}[0],
		Aggregate: &[]generated.VaultFindAggregate{{Op: generated.VaultFindAggregateOpUnique, Property: &prop}},
	})
	if len(resp.Totals) == 0 {
		t.Fatalf("no totals in the answer, want the unique count of partner")
	}
	total := resp.Totals[0]
	if total.Op != generated.VaultFindTotalOpUnique {
		t.Fatalf("total op = %s, want unique", total.Op)
	}
	if total.Value != "2" {
		t.Fatalf("unique(partner) over two DIFFERENT targets sharing number 0002 = %q, want \"2\" — "+
			"counting one is the bare-number identity fault", total.Value)
	}
}

// ---------------------------------------------------------------------------
// a note without a record number is a real STEP in the
// walk ("A note without an ID can then also be a step")
// ---------------------------------------------------------------------------

func TestNearLinks_NoteWithoutNumberIsAStepInTheWalk(t *testing.T) {
	env := mixedChainEnv(t)

	resp := linkFind(t, env.deps, nearRequest("[[Barge C]]", 1))
	assertExactRows(t, "near Barge C hops=1 (relation lands on an idless note)", resp,
		[]string{"Barge C.md", "Quay Notes.md"})

	resp = linkFind(t, env.deps, nearRequest("[[Barge C]]", 2))
	assertExactRows(t, "near Barge C hops=2 (the walk continues THROUGH the idless note)", resp,
		[]string{"Barge C.md", "Quay Notes.md", "Barge D.md"})
}

// ---------------------------------------------------------------------------
// a cycle: exact sets at each hop, no wandering
// ---------------------------------------------------------------------------

func TestNearLinks_CycleStaysWithinExactSets(t *testing.T) {
	env := cycleEnv(t)

	// Ring edges, both directions: A–B, B–C, C–D, D–A, C–E. One hop from A
	// reaches B and D; C is two hops away (A→B→C or A→D→C); E is three
	// (A→B→C→E) and must never appear.
	resp := linkFind(t, env.deps, nearRequest("Cycle A", 1))
	assertExactRows(t, "near Cycle A hops=1 over a four-note cycle", resp,
		[]string{"Cycle A.md", "Cycle B.md", "Cycle D.md"})

	resp = linkFind(t, env.deps, nearRequest("Cycle A", 2))
	assertExactRows(t, "near Cycle A hops=2 over a four-note cycle", resp,
		[]string{"Cycle A.md", "Cycle B.md", "Cycle C.md", "Cycle D.md"})
}

// ---------------------------------------------------------------------------
// alias and heading links are edges
// ---------------------------------------------------------------------------

func TestNearLinks_AliasAndHeadingLinksAreEdges(t *testing.T) {
	env := aliasEnv(t)

	resp := linkFind(t, env.deps, nearRequest("Scrapbook", 1))
	assertExactRows(t, "near Scrapbook hops=1 (alias and heading links)", resp,
		sortedStrings([]string{"Scrapbook.md", "North Pier.md", "Mist Bell.md"}))

	// Undirected, both directions, per link form.
	resp = linkFind(t, env.deps, nearRequest("North Pier", 1))
	assertExactRows(t, "near North Pier hops=1 (alias link followed back)", resp,
		[]string{"North Pier.md", "Scrapbook.md"})

	resp = linkFind(t, env.deps, nearRequest("Mist Bell", 1))
	assertExactRows(t, "near Mist Bell hops=1 (heading link followed back)", resp,
		[]string{"Mist Bell.md", "Scrapbook.md"})
}

// ---------------------------------------------------------------------------
// an embed whose target IS a note
// is an edge (the skip rule is about targets that are not notes) — the
// declared reading of "whatever Store.Links treats
// as a link".
// ---------------------------------------------------------------------------

func TestNearLinks_EmbedOfANoteIsAnEdge(t *testing.T) {
	env := embedNoteEnv(t)

	resp := linkFind(t, env.deps, nearRequest("Poster Wall", 1))
	assertExactRows(t, "near Poster Wall hops=1 (embed of a note)", resp,
		[]string{"Poster Wall.md", "Lantern.md"})

	resp = linkFind(t, env.deps, nearRequest("Lantern", 1))
	assertExactRows(t, "near Lantern hops=1 (embed followed back)", resp,
		[]string{"Lantern.md", "Poster Wall.md"})
}

// ---------------------------------------------------------------------------
// near together with words, type and filter, over link
// steps (composition as today, over the wider graph)
// ---------------------------------------------------------------------------

func TestNearCompose_WordsTypeAndFilter_OverLinkSteps(t *testing.T) {
	env := mixedChainEnv(t)
	// Only Barge B is a word-search hit — the word half stays an intersection
	// (FR-076/AC-F2), so Barge A and Wharf One stay out even though both are
	// inside the walked radius.
	env.text.only = []string{"Barge B.md"}

	typ := "barge"
	words := "barge"
	req := generated.VaultFindRequest{
		Near:  &[]string{"[[Barge A]]"}[0],
		Hops:  &[]int{2}[0],
		Words: &words,
		Type:  &typ,
	}
	prop := "name"
	val := "Barge B"
	op := generated.VaultFilterNodeOpEqual
	req.Filter = &generated.VaultFilterNode{Property: &prop, Op: &op, Value: &val}

	resp := linkFind(t, env.deps, req)
	assertExactRows(t, "near+words+type+filter over link steps", resp, []string{"Barge B.md"})
}

// ---------------------------------------------------------------------------
// links inside undeclared
// header fields are edges, in both directions; a field without a link adds
// nothing
// ---------------------------------------------------------------------------

func TestNearLinks_HeaderFieldLinksAreNeighbours(t *testing.T) {
	env := headerEnv(t)

	t.Run("ordinary_note_single_link_field", func(t *testing.T) {
		resp := linkFind(t, env.deps, nearRequest("Harbour Log", 1))
		assertExactRows(t, "near Harbour Log hops=1 (related: \"[[Lantern]]\")", resp,
			[]string{"Harbour Log.md", "Lantern.md"})
	})

	t.Run("ordinary_note_reverse_direction", func(t *testing.T) {
		// Lantern is linked from Harbour Log's `related` field AND from Crane
		// One's muses list — both header-field edges, both undirected.
		resp := linkFind(t, env.deps, nearRequest("Lantern", 1))
		assertExactRows(t, "near Lantern hops=1 (both header-field edges pointing at it)", resp,
			[]string{"Crane One.md", "Harbour Log.md", "Lantern.md"})
	})

	t.Run("record_single_list_and_sentence_fields", func(t *testing.T) {
		resp := linkFind(t, env.deps, nearRequest("Crane One", 1))
		assertExactRows(t, "near Crane One hops=1 (one link, a list of links, a link in a sentence)", resp,
			sortedStrings([]string{"Crane One.md", "North Pier.md", "Lantern.md", "Mist Bell.md", "Quay Two.md"}))
	})

	t.Run("record_fields_reverse_direction", func(t *testing.T) {
		resp := linkFind(t, env.deps, nearRequest("North Pier", 1))
		assertExactRows(t, "near North Pier hops=1 (Crane One's header-field edge, reversed)", resp,
			[]string{"North Pier.md", "Crane One.md"})

		resp = linkFind(t, env.deps, nearRequest("Quay Two", 1))
		assertExactRows(t, "near Quay Two hops=1 (the sentence link, reversed)", resp,
			[]string{"Quay Two.md", "Crane One.md"})
	})

	t.Run("field_without_a_link_adds_nothing", func(t *testing.T) {
		resp := linkFind(t, env.deps, nearRequest("Blank Note", 1))
		assertExactRows(t, "near Blank Note hops=1 (remark holds no link)", resp,
			[]string{"Blank Note.md"})
	})

	// An UNQUOTED link is stored as the text
	// "[[X]]", so it is a normal row of this test — red today, green with the
	// header read, exactly like the quoted forms.
	t.Run("unquoted_single_value_field", func(t *testing.T) {
		resp := linkFind(t, env.deps, nearRequest("Tide Table", 1))
		assertExactRows(t, "near Tide Table hops=1 (related: [[Bell Rock]], unquoted)", resp,
			[]string{"Tide Table.md", "Bell Rock.md"})

		resp = linkFind(t, env.deps, nearRequest("Bell Rock", 1))
		assertExactRows(t, "near Bell Rock hops=1 (unquoted field edge, reversed)", resp,
			[]string{"Bell Rock.md", "Tide Table.md"})
	})

	t.Run("unquoted_list_item_field", func(t *testing.T) {
		resp := linkFind(t, env.deps, nearRequest("Watch List", 1))
		assertExactRows(t, "near Watch List hops=1 (list item - [[Fog Horn]], unquoted)", resp,
			[]string{"Watch List.md", "Fog Horn.md"})

		resp = linkFind(t, env.deps, nearRequest("Fog Horn", 1))
		assertExactRows(t, "near Fog Horn hops=1 (unquoted list-item edge, reversed)", resp,
			[]string{"Fog Horn.md", "Watch List.md"})
	})
}
