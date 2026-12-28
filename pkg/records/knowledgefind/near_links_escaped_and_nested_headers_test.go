// Omnipus — near/hops over notes whose links are written with an escaped
// display bar, and over links inside nested groups of an undeclared header
// field. Expected neighbour sets come from the requirement, not from the
// code's current answers.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package knowledgefind_test

import (
	"context"
	"sort"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/records/knowledgefind"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// headerLinkTargets returns the targets HeaderLinks streams for one note path,
// sorted.
func headerLinkTargets(t *testing.T, env *linkEnv, path string) []string {
	t.Helper()
	var out []string
	err := env.store.HeaderLinks(context.Background(), propindex.Selector{}, func(h propindex.LinkHit) error {
		if h.Path == path {
			out = append(out, h.Link.Target)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("HeaderLinks: %v", err)
	}
	sort.Strings(out)
	return out
}

// bodyLinkTargets returns the targets the body-links stream (note_links, behind
// file.links and file.embeds) holds for one note path, sorted.
func bodyLinkTargets(t *testing.T, env *linkEnv, path string) []string {
	t.Helper()
	var out []string
	err := env.store.Links(context.Background(), propindex.Selector{}, func(h propindex.LinkHit) error {
		if h.Path == path {
			out = append(out, h.Link.Target)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Links: %v", err)
	}
	sort.Strings(out)
	return out
}

// relationTargets returns the targets the declared-relations stream holds for
// one note path, sorted.
func relationTargets(t *testing.T, env *linkEnv, path string) []string {
	t.Helper()
	var out []string
	err := env.store.Relations(context.Background(), propindex.Selector{}, func(h propindex.RelationHit) error {
		if h.Path == path {
			out = append(out, h.Relation.Target)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Relations: %v", err)
	}
	sort.Strings(out)
	return out
}

func assertStringSet(t *testing.T, label string, got, want []string) {
	t.Helper()
	gotCopy := append([]string(nil), got...)
	wantCopy := append([]string(nil), want...)
	sort.Strings(gotCopy)
	sort.Strings(wantCopy)
	if len(gotCopy) != len(wantCopy) {
		t.Fatalf("%s: got %v, want exactly %v", label, gotCopy, wantCopy)
	}
	for i := range wantCopy {
		if gotCopy[i] != wantCopy[i] {
			t.Fatalf("%s: got %v, want exactly %v (first difference at %d: %q vs %q)",
				label, gotCopy, wantCopy, i, gotCopy[i], wantCopy[i])
		}
	}
}

// TestNear_WikilinkTableEscapedPipeFormsAreEdgesBothDirections: with the
// linked note in a sub-folder, each form whose display bar is escaped gives a
// neighbour edge in both directions.
func TestNear_WikilinkTableEscapedPipeFormsAreEdgesBothDirections(t *testing.T) {
	forms := []struct {
		name string
		link string
	}{
		{"name", `[[Lantern\|shown]]`},
		{"folder path", `[[garden/beds/Lantern\|shown]]`},
		{"name and heading", `[[Lantern#Part\|shown]]`},
	}
	const lanternPath = "garden/beds/Lantern.md"
	for _, tc := range forms {
		t.Run(tc.name, func(t *testing.T) {
			b := newLinkEnvBuilder(t)
			b.write(lanternPath, "the lantern note, plain body.\n")
			b.write("Source Note.md", "| "+tc.link+" |\n")
			env := b.finish()
			want := []string{"Source Note.md", lanternPath}

			t.Run("from the linking note", func(t *testing.T) {
				resp := linkFind(t, env.deps, nearRequest("Source Note", 1))
				assertExactRows(t, tc.name+": near the linking note hops=1", resp, want)
			})
			t.Run("from the linked note", func(t *testing.T) {
				resp := linkFind(t, env.deps, nearRequest("Lantern", 1))
				assertExactRows(t, tc.name+": near the linked note hops=1 (reverse direction)", resp, want)
			})
		})
	}
}

// TestNear_NestedHeaderGroupLinksFollowedBothDirections: a link inside a
// nested group or a nested list entry of an undeclared header field is an edge
// in both directions. Unquoted nested lists that are not a wikilink stay lists
// and add no edge.
func TestNear_NestedHeaderGroupLinksFollowedBothDirections(t *testing.T) {
	b := newLinkEnvBuilder(t)
	b.write("Lantern.md", "the lantern note, plain body.\n")
	b.write("Nested Block Quoted.md", "---\nrelated:\n  - - \"[[Lantern]]\"\n---\n\nplain body.\n")
	b.write("Nested Block Unquoted.md", "---\nrelated:\n  - - [[Lantern]]\n---\n\nplain body.\n")
	b.write("Nested Flow Group.md", "---\nrelated: [[\"[[Lantern]]\"]]\n---\n\nplain body.\n")
	b.write("Bracket List.md", "---\nrelated: [[a, b]]\n---\n\nplain body.\n")
	b.write("Two Groups List.md", "---\nrelated: [[a],[b]]\n---\n\nplain body.\n")
	b.write("a.md", "note a.\n")
	b.write("b.md", "note b.\n")
	b.write("a, b.md", "note a comma b.\n")
	env := b.finish()

	t.Run("near the linked note reaches every nested header link", func(t *testing.T) {
		resp := linkFind(t, env.deps, nearRequest("Lantern", 1))
		assertExactRows(t, "near Lantern hops=1 over nested header links", resp,
			sortedStrings([]string{
				"Lantern.md",
				"Nested Block Quoted.md",
				"Nested Block Unquoted.md",
				"Nested Flow Group.md",
			}))
	})

	for _, path := range []string{"Nested Block Quoted.md", "Nested Block Unquoted.md", "Nested Flow Group.md"} {
		t.Run("reverse direction from "+path, func(t *testing.T) {
			resp := linkFind(t, env.deps, nearRequest(path[:len(path)-len(".md")], 1))
			assertExactRows(t, "near "+path+" hops=1", resp,
				sortedStrings([]string{path, "Lantern.md"}))
		})
	}

	t.Run("unquoted nested lists stay lists, not links", func(t *testing.T) {
		for _, path := range []string{"Bracket List.md", "Two Groups List.md"} {
			resp := linkFind(t, env.deps, nearRequest(path[:len(path)-len(".md")], 1))
			assertExactRows(t, "near "+path+" hops=1", resp, []string{path})
		}
	})

	t.Run("header links stream reads nested entries and nothing from the lists", func(t *testing.T) {
		for _, path := range []string{"Nested Block Quoted.md", "Nested Block Unquoted.md", "Nested Flow Group.md"} {
			assertStringSet(t, "HeaderLinks "+path, headerLinkTargets(t, env, path), []string{"Lantern"})
		}
		for _, path := range []string{"Bracket List.md", "Two Groups List.md"} {
			assertStringSet(t, "HeaderLinks "+path, headerLinkTargets(t, env, path), nil)
		}
	})

	t.Run("header links are not body links", func(t *testing.T) {
		for _, path := range []string{"Nested Block Quoted.md", "Nested Block Unquoted.md", "Nested Flow Group.md"} {
			assertStringSet(t, "Links "+path, bodyLinkTargets(t, env, path), nil)
		}
	})
}

// TestNear_NestedDeclaredRelationFieldStaysInvalid: a declared relation or
// person field holds its value as today, also when that value is a nested
// group and therefore invalid. The nested text adds no edge, matches no filter,
// and is neither a relation row nor a file.links row.
func TestNear_NestedDeclaredRelationFieldStaysInvalid(t *testing.T) {
	b := newLinkEnvBuilder(t)
	b.write("Harbour Partner One.md", "the partner note.\n")
	b.write("Harbour Item.md", "---\ntype: hitem\nid: \"HI-0001\"\nname: Harbour Item\npartner:\n  - - \"[[Harbour Partner One]]\"\n---\n\nplain body.\n")
	env := b.finish()

	t.Run("near does not follow the nested invalid value", func(t *testing.T) {
		resp := linkFind(t, env.deps, nearRequest("Harbour Item", 1))
		assertExactRows(t, "near Harbour Item hops=1", resp, []string{"Harbour Item.md"})
	})

	t.Run("filter does not match the nested invalid value", func(t *testing.T) {
		typ := "hitem"
		resp, err := knowledgefind.Find(context.Background(), env.deps, generated.VaultFindRequest{
			Type:   &typ,
			Filter: relationFilter("partner", "Harbour Partner One"),
		})
		if err != nil {
			t.Fatalf("Find refused: %v", err)
		}
		if resp.Refused {
			t.Fatalf("Find answered refused:true, want an answer: %v", resp.Problems)
		}
		if len(resp.Rows) != 0 {
			t.Fatalf("filter partner=[[Harbour Partner One]] matched %d rows %v, want 0: the nested invalid value is not a relation value",
				len(resp.Rows), rowPathsOf(resp))
		}
	})

	t.Run("no relation, header-link or body-link row from the nested value", func(t *testing.T) {
		assertStringSet(t, "Relations", relationTargets(t, env, "Harbour Item.md"), nil)
		assertStringSet(t, "HeaderLinks", headerLinkTargets(t, env, "Harbour Item.md"), nil)
		assertStringSet(t, "Links", bodyLinkTargets(t, env, "Harbour Item.md"), nil)
	})
}

// TestNear_HeaderLinkStaysARelationAndNotAFileLink: a declared relation link
// in the header is followed once as a relation and is not counted again in
// note_links (file.links / file.embeds) or in HeaderLinks.
func TestNear_HeaderLinkStaysARelationAndNotAFileLink(t *testing.T) {
	b := newLinkEnvBuilder(t)
	b.write("Harbour Partner One.md", "the partner note.\n")
	b.write("Harbour Item.md", "---\ntype: hitem\nid: \"HI-0002\"\nname: Harbour Item\npartner: \"[[Harbour Partner One]]\"\n---\n\nplain body.\n")
	env := b.finish()

	resp := linkFind(t, env.deps, nearRequest("Harbour Item", 1))
	assertExactRows(t, "near Harbour Item hops=1", resp,
		sortedStrings([]string{"Harbour Item.md", "Harbour Partner One.md"}))
	assertStringSet(t, "Relations", relationTargets(t, env, "Harbour Item.md"), []string{"Harbour Partner One"})
	assertStringSet(t, "Links", bodyLinkTargets(t, env, "Harbour Item.md"), nil)
	assertStringSet(t, "HeaderLinks", headerLinkTargets(t, env, "Harbour Item.md"), nil)
}
