// Omnipus — near/hops over links inside header groups written as mappings and
// as lists of mappings. Expected neighbour sets come from the requirement,
// not from the code's current answers.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package knowledgefind_test

import (
	"testing"
)

// TestNear_NestedHeaderMappingGroupsFollowedBothDirections: an undeclared
// header field holding a mapping, and one holding a list of mappings, each
// carry a link that is an edge in both directions. Header links stay out of
// file.links.
func TestNear_NestedHeaderMappingGroupsFollowedBothDirections(t *testing.T) {
	b := newLinkEnvBuilder(t)
	b.write("Lantern.md", "the lantern note, plain body.\n")
	b.write("Mapping Header.md", "---\nmeta:\n  note: \"[[Lantern]]\"\n---\n\nplain body.\n")
	b.write("Mapping List Header.md", "---\nitems:\n  - note: \"[[Lantern]]\"\n---\n\nplain body.\n")
	env := b.finish()

	t.Run("near the linked note reaches both mapping header notes", func(t *testing.T) {
		resp := linkFind(t, env.deps, nearRequest("Lantern", 1))
		assertExactRows(t, "near Lantern hops=1 over mapping header groups", resp,
			sortedStrings([]string{
				"Lantern.md",
				"Mapping Header.md",
				"Mapping List Header.md",
			}))
	})

	for _, path := range []string{"Mapping Header.md", "Mapping List Header.md"} {
		t.Run("reverse direction from "+path, func(t *testing.T) {
			resp := linkFind(t, env.deps, nearRequest(path[:len(path)-len(".md")], 1))
			assertExactRows(t, "near "+path+" hops=1", resp,
				sortedStrings([]string{path, "Lantern.md"}))
		})
	}

	t.Run("header links stream reads each mapping link once", func(t *testing.T) {
		for _, path := range []string{"Mapping Header.md", "Mapping List Header.md"} {
			assertStringSet(t, "HeaderLinks "+path, headerLinkTargets(t, env, path), []string{"Lantern"})
		}
	})

	t.Run("mapping header links are not body links", func(t *testing.T) {
		for _, path := range []string{"Mapping Header.md", "Mapping List Header.md"} {
			assertStringSet(t, "Links "+path, bodyLinkTargets(t, env, path), nil)
		}
	})
}
