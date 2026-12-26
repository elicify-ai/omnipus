// Omnipus — issue #2362, GREEN-today companions of the near/link/identity
// fix: the behaviour that must be UNCHANGED by it. Each test states its
// expected rows from the issue and its accepted row set, never from the
// code's output. See near_links_identity_fixture_test.go for the oracle
// sources and the wiring.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package knowledgefind_test

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
)

// ---------------------------------------------------------------------------
// prefixed control — the issue's own control legs:
// "The same notes in types with a prefix: 0 records, correct" (filter) and
// "The same notes with prefixes give 3 correct groups" (grouping). Types WITH
// a prefix number their records HP-0001, HI-0002, ... — globally unique — so
// neighbours, filter and grouping are exact today and must stay exact.
// ---------------------------------------------------------------------------

// prefixedCounterEnv is the issue's counter shape with prefixes:
//
//	Harbour Item A --partner--> Harbour Partner One
//	Harbour Item B --partner--> Harbour Partner Two
//	Harbour Item C --partner--> Harbour Partner One
//	Harbour Partner One --ally--> Harbour Partner Two
func prefixedCounterEnv(t *testing.T) *linkEnv {
	b := newLinkEnvBuilder(t)
	b.write("Harbour Partner One.md", "---\ntype: hpartner\nid: \"HP-0001\"\nname: Harbour Partner One\nally: \"[[Harbour Partner Two]]\"\n---\n")
	b.write("Harbour Partner Two.md", "---\ntype: hpartner\nid: \"HP-0002\"\nname: Harbour Partner Two\n---\n")
	b.write("Harbour Item A.md", "---\ntype: hitem\nid: \"HI-0001\"\nname: Harbour Item A\npartner: \"[[Harbour Partner One]]\"\n---\n")
	b.write("Harbour Item B.md", "---\ntype: hitem\nid: \"HI-0002\"\nname: Harbour Item B\npartner: \"[[Harbour Partner Two]]\"\n---\n")
	b.write("Harbour Item C.md", "---\ntype: hitem\nid: \"HI-0003\"\nname: Harbour Item C\npartner: \"[[Harbour Partner One]]\"\n---\n")
	return b.finish()
}

// TestNearLinks_PrefixedTypes_NearExactNeighbourSets is the near control:
// with prefixed ids the neighbour sets are exact today (no number collision
// is possible) and the fix must not disturb them.
func TestNearLinks_PrefixedTypes_NearExactNeighbourSets(t *testing.T) {
	env := prefixedCounterEnv(t)

	resp := linkFind(t, env.deps, nearRequest("[[Harbour Partner One]]", 1))
	assertExactRows(t, "near Harbour Partner One hops=1 (prefixed)", resp,
		sortedStrings([]string{"Harbour Partner One.md", "Harbour Partner Two.md", "Harbour Item A.md", "Harbour Item C.md"}))

	resp = linkFind(t, env.deps, nearRequest("[[Harbour Partner Two]]", 1))
	assertExactRows(t, "near Harbour Partner Two hops=1 (prefixed, inverse ally edge)", resp,
		sortedStrings([]string{"Harbour Partner Two.md", "Harbour Partner One.md", "Harbour Item B.md"}))

	resp = linkFind(t, env.deps, nearRequest("[[Harbour Partner One]]", 2))
	assertExactRows(t, "near Harbour Partner One hops=2 (prefixed)", resp,
		sortedStrings([]string{
			"Harbour Partner One.md", "Harbour Partner Two.md",
			"Harbour Item A.md", "Harbour Item B.md", "Harbour Item C.md",
		}))
}

// TestNearLinks_PrefixedTypes_FilterExactRows is the filter control: the
// filter that points at the right record matches exactly, and the
// filter that points at a record nobody relates to answers 0 — with prefixes
// both are correct today.
func TestNearLinks_PrefixedTypes_FilterExactRows(t *testing.T) {
	env := prefixedCounterEnv(t)
	req := func(target string) generated.VaultFindRequest {
		typ := "hitem"
		return generated.VaultFindRequest{Type: &typ, Filter: relationFilter("partner", target)}
	}

	resp := linkFind(t, env.deps, req("Harbour Partner Two"))
	assertExactRows(t, "filter partner=[[Harbour Partner Two]] (prefixed)", resp,
		[]string{"Harbour Item B.md"})

	resp = linkFind(t, env.deps, req("Harbour Item B"))
	assertZeroRows(t, "filter partner=[[Harbour Item B]] (prefixed): nobody relates to an item", resp)
}

// TestNearLinks_PrefixedTypes_GroupingExactGroups is the grouping control
// (the counter shape with prefixes): three groups of one row each, labels
// unchanged.
func TestNearLinks_PrefixedTypes_GroupingExactGroups(t *testing.T) {
	b := newLinkEnvBuilder(t)
	b.write("Harbour Partner One.md", "---\ntype: hpartner\nid: \"HP-0001\"\nname: Harbour Partner One\n---\n")
	b.write("Harbour Partner Two.md", "---\ntype: hpartner\nid: \"HP-0002\"\nname: Harbour Partner Two\n---\n")
	b.write("Harbour Thing One.md", "---\ntype: hthing\nid: \"HT-0001\"\nname: Harbour Thing One\n---\n")
	b.write("Harbour Thing Two.md", "---\ntype: hthing\nid: \"HT-0002\"\nname: Harbour Thing Two\n---\n")
	b.write("Harbour Item A.md", "---\ntype: hitem\nid: \"HI-0001\"\nname: Harbour Item A\npartner: \"[[Harbour Partner One]]\"\n---\n")
	b.write("Harbour Item B.md", "---\ntype: hitem\nid: \"HI-0002\"\nname: Harbour Item B\npartner: \"[[Harbour Partner Two]]\"\n---\n")
	// Item C's link to another type is the shape the issue describes as
	// "written into the file by hand, for example in Obsidian".
	b.write("Harbour Item C.md", "---\ntype: hitem\nid: \"HI-0003\"\nname: Harbour Item C\npartner: \"[[Harbour Thing Two]]\"\n---\n")
	env := b.finish()

	prop := "partner"
	resp := linkFind(t, env.deps, generated.VaultFindRequest{
		Type:    &[]string{"hitem"}[0],
		GroupBy: &[]generated.VaultFindGroupBy{{Property: prop}},
	})
	want := map[string]struct {
		count int
		paths []string
	}{
		"[[Harbour Partner One]]": {1, []string{"Harbour Item A.md"}},
		"[[Harbour Partner Two]]": {1, []string{"Harbour Item B.md"}},
		"[[Harbour Thing Two]]":   {1, []string{"Harbour Item C.md"}},
	}
	assertExactGroups(t, "group by partner (prefixed control)", resp, want)
}

// assertExactGroups asserts the grouped answer holds EXACTLY the wanted
// groups: same key set (the label is the value rendered as written, and
// #2362 keeps labels unchanged), same row count and same member
// paths per group.
func assertExactGroups(t *testing.T, label string, resp generated.VaultFindResponse, want map[string]struct {
	count int
	paths []string
}) {
	t.Helper()
	if resp.Groups == nil {
		t.Fatalf("%s: no groups in the answer at all, want %d", label, len(want))
	}
	if len(*resp.Groups) != len(want) {
		t.Fatalf("%s: got %d groups, want exactly %d", label, len(*resp.Groups), len(want))
	}
	seen := map[string]bool{}
	for _, g := range *resp.Groups {
		w, ok := want[g.Key]
		if !ok {
			t.Fatalf("%s: unexpected group %q (count %d, paths %v); want only the keys of the wanted set", label, g.Key, g.Count, g.Paths)
		}
		if seen[g.Key] {
			t.Fatalf("%s: group %q appears twice", label, g.Key)
		}
		seen[g.Key] = true
		if g.Count != w.count {
			t.Fatalf("%s: group %q holds %d row(s), want %d — exact row counts, not only the label", label, g.Key, g.Count, w.count)
		}
		gotPaths := append([]string(nil), g.Paths...)
		if len(gotPaths) != len(w.paths) {
			t.Fatalf("%s: group %q member paths %v, want %v", label, g.Key, gotPaths, w.paths)
		}
		for i := range gotPaths {
			if gotPaths[i] != w.paths[i] {
				t.Fatalf("%s: group %q member paths %v, want %v", label, g.Key, gotPaths, w.paths)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// the skip cases: a link that leads nowhere, and two notes that embed the
// same picture, are NOT neighbours — today (nothing reads links) and, the
// part that matters, AFTER the fix (a skipped target adds no edge).
// ---------------------------------------------------------------------------

func TestNearLinks_UnresolvedLinkLeadsNowhere(t *testing.T) {
	b := newLinkEnvBuilder(t)
	b.write("Driftwood.md", "drifts toward [[Nowhere At All]] and nothing else.\n")
	env := b.finish()

	resp := linkFind(t, env.deps, nearRequest("Driftwood", 2))
	assertExactRows(t, "near Driftwood hops=2 over an unresolved link", resp, []string{"Driftwood.md"})
}

func TestNearLinks_SharedEmbedIsNotANeighbour(t *testing.T) {
	b := newLinkEnvBuilder(t)
	b.writeAttachment("assets/logo.png")
	b.write("Pier A.md", "Pier A flies ![[logo.png]] proudly.\n")
	b.write("Pier B.md", "Pier B flies ![[logo.png]] too.\n")
	env := b.finish()

	// hops=2 is the shape worth guarding: if the embed target
	// were followed as a node, A and B would be reachable THROUGH the picture.
	resp := linkFind(t, env.deps, nearRequest("Pier A", 2))
	assertExactRows(t, "near Pier A hops=2 with a shared embedded picture", resp, []string{"Pier A.md"})

	resp = linkFind(t, env.deps, nearRequest("Pier B", 2))
	assertExactRows(t, "near Pier B hops=2 with a shared embedded picture", resp, []string{"Pier B.md"})
}

// ---------------------------------------------------------------------------
// kept case: a note that links to itself adds nothing.
// ---------------------------------------------------------------------------

func TestNearLinks_SelfLinkAddsNothing(t *testing.T) {
	b := newLinkEnvBuilder(t)
	b.write("Echo.md", "the echo answers [[Echo]] softly.\n")
	env := b.finish()

	resp := linkFind(t, env.deps, nearRequest("Echo", 1))
	assertExactRows(t, "near Echo hops=1 with a self link", resp, []string{"Echo.md"})
}

// ---------------------------------------------------------------------------
// kept case: two notes joined by BOTH a declared relation
// and an ordinary body link are ONE neighbour, once in the answer, in both
// directions. Green today (the relation alone already answers it); the point
// is that the fix's second edge source must not duplicate the neighbour.
// ---------------------------------------------------------------------------

func TestNearLinks_RelationAndLinkSamePairIsOneNeighbour(t *testing.T) {
	b := newLinkEnvBuilder(t)
	b.write("Barge One.md", "---\ntype: barge\nid: \"BG-0001\"\nname: Barge One\ntow: \"[[Barge Two]]\"\n---\n"+
		"\ntowed alongside [[Barge Two]] all week.\n")
	b.write("Barge Two.md", "---\ntype: barge\nid: \"BG-0002\"\nname: Barge Two\n---\n")
	env := b.finish()

	resp := linkFind(t, env.deps, nearRequest("[[Barge One]]", 1))
	assertExactRows(t, "near Barge One hops=1, joined by relation AND link", resp,
		sortedStrings([]string{"Barge One.md", "Barge Two.md"}))

	resp = linkFind(t, env.deps, nearRequest("[[Barge Two]]", 1))
	assertExactRows(t, "near Barge Two hops=1, joined by relation AND link (reverse)", resp,
		sortedStrings([]string{"Barge One.md", "Barge Two.md"}))
}

// ---------------------------------------------------------------------------
// kept case: an UNQUOTED link in a
// field DECLARED as a relation is parsed and stored like the quoted form
// already today (FR-030a) — neighbour, filter and grouping answer exactly as
// they would with quotes. Green already today; if this is red, report it at
// once. Prefixed types keep the unprefixed-number identity fault out of the
// picture, so the only variable here is the file-side spelling.
// ---------------------------------------------------------------------------

func TestNearLinks_UnquotedDeclaredRelation_AnswersAsWithQuotes(t *testing.T) {
	b := newLinkEnvBuilder(t)
	b.write("Harbour Partner One.md", "---\ntype: hpartner\nid: \"HP-0001\"\nname: Harbour Partner One\nally: [[Harbour Partner Two]]\n---\n")
	b.write("Harbour Partner Two.md", "---\ntype: hpartner\nid: \"HP-0002\"\nname: Harbour Partner Two\n---\n")
	b.write("Harbour Item A.md", "---\ntype: hitem\nid: \"HI-0001\"\nname: Harbour Item A\npartner: [[Harbour Partner One]]\n---\n")
	b.write("Harbour Item B.md", "---\ntype: hitem\nid: \"HI-0002\"\nname: Harbour Item B\npartner: [[Harbour Partner Two]]\n---\n")
	env := b.finish()

	// Neighbour: the unquoted ally edge is walked like a quoted one.
	resp := linkFind(t, env.deps, nearRequest("[[Harbour Partner One]]", 1))
	assertExactRows(t, "near Harbour Partner One hops=1 (unquoted declared relations)", resp,
		sortedStrings([]string{"Harbour Partner One.md", "Harbour Partner Two.md", "Harbour Item A.md"}))

	// Filter: the unquoted-stored value compares as the same identity.
	typ := "hitem"
	resp = linkFind(t, env.deps, generated.VaultFindRequest{Type: &typ, Filter: relationFilter("partner", "Harbour Partner Two")})
	assertExactRows(t, "filter partner=[[Harbour Partner Two]] (values stored unquoted)", resp,
		[]string{"Harbour Item B.md"})

	resp = linkFind(t, env.deps, generated.VaultFindRequest{Type: &typ, Filter: relationFilter("partner", "Harbour Item B")})
	assertZeroRows(t, "filter partner=[[Harbour Item B]] (values stored unquoted): nobody relates to an item", resp)

	// Grouping: the same buckets the quoted spelling gives.
	prop := "partner"
	resp = linkFind(t, env.deps, generated.VaultFindRequest{
		Type:    &typ,
		GroupBy: &[]generated.VaultFindGroupBy{{Property: prop}},
	})
	assertExactGroups(t, "group by partner (values stored unquoted)", resp, map[string]struct {
		count int
		paths []string
	}{
		"[[Harbour Partner One]]": {1, []string{"Harbour Item A.md"}},
		"[[Harbour Partner Two]]": {1, []string{"Harbour Item B.md"}},
	})
}

// ---------------------------------------------------------------------------
// two links to the SAME unprefixed numbered note count as one group. The
// companion of the 0002-collision rows in the red file: whatever identity a
// numbered note of a type without an identity prefix ends up with, two links
// that name the same note must still bucket together, with both rows in it.
// Green today (the bare number already dedupes same-note links) and green
// after the fix (the path fallback dedupes the same note the same way).
// ---------------------------------------------------------------------------

// sameNoteLinksEnv:
//
//	Partner Two (0002, unprefixed type) — the note both items point at
//	Item A (0001) --partner--> Partner Two
//	Item B (0003) --partner--> Partner Two
//	Partner One (0001) + Item C (0004) --partner--> Partner One, the control
func sameNoteLinksEnv(t *testing.T) *linkEnv {
	b := newLinkEnvBuilder(t)
	b.write("Partner One.md", "---\ntype: partner\nid: \"0001\"\nname: Partner One\n---\n")
	b.write("Partner Two.md", "---\ntype: partner\nid: \"0002\"\nname: Partner Two\n---\n")
	b.write("Item A.md", "---\ntype: item\nid: \"0001\"\nname: Item A\npartner: \"[[Partner Two]]\"\n---\n")
	b.write("Item B.md", "---\ntype: item\nid: \"0003\"\nname: Item B\npartner: \"[[Partner Two]]\"\n---\n")
	b.write("Item C.md", "---\ntype: item\nid: \"0004\"\nname: Item C\npartner: \"[[Partner One]]\"\n---\n")
	return b.finish()
}

func TestGroupByRelation_TwoLinksToOneUnprefixedNoteCountAsOne(t *testing.T) {
	env := sameNoteLinksEnv(t)
	resp := linkFind(t, env.deps, generated.VaultFindRequest{
		Type:    &[]string{"item"}[0],
		GroupBy: &[]generated.VaultFindGroupBy{{Property: "partner"}},
	})
	// Exactly two groups: the double-pointed-at note is ONE group holding both
	// rows, and the control target keeps its own group of one. Three groups of
	// one would mean the two links forked; one group of three would mean the
	// control was swallowed.
	assertExactGroups(t, "group by partner (two links to one numbered note)", resp, map[string]struct {
		count int
		paths []string
	}{
		"[[Partner One]]": {1, []string{"Item C.md"}},
		"[[Partner Two]]": {2, []string{"Item A.md", "Item B.md"}},
	})
}

// sameNoSchemaNoteLinksEnv is the same companion over the fault's own
// population: two links to ONE note whose type has no schema (empty stored
// record type, bare number 0002). Whatever identity such a note ends up
// with, two links naming it must still bucket together.
func sameNoSchemaNoteLinksEnv(t *testing.T) *linkEnv {
	b := newLinkEnvBuilder(t)
	b.write("Gamma Note.md", "---\ntype: noschema-gamma\nid: \"0002\"\nname: Gamma Note\n---\n")
	b.write("Partner One.md", "---\ntype: partner\nid: \"0001\"\nname: Partner One\n---\n")
	b.write("Item A.md", "---\ntype: item\nid: \"0001\"\nname: Item A\npartner: \"[[Gamma Note]]\"\n---\n")
	b.write("Item B.md", "---\ntype: item\nid: \"0003\"\nname: Item B\npartner: \"[[Gamma Note]]\"\n---\n")
	b.write("Item C.md", "---\ntype: item\nid: \"0004\"\nname: Item C\npartner: \"[[Partner One]]\"\n---\n")
	return b.finish()
}

func TestGroupByRelation_TwoLinksToOneNoSchemaNoteCountAsOne(t *testing.T) {
	env := sameNoSchemaNoteLinksEnv(t)
	resp := linkFind(t, env.deps, generated.VaultFindRequest{
		Type:    &[]string{"item"}[0],
		GroupBy: &[]generated.VaultFindGroupBy{{Property: "partner"}},
	})
	assertExactGroups(t, "group by partner (two links to one schema-less numbered note)", resp, map[string]struct {
		count int
		paths []string
	}{
		"[[Gamma Note]]":  {2, []string{"Item A.md", "Item B.md"}},
		"[[Partner One]]": {1, []string{"Item C.md"}},
	})
}
