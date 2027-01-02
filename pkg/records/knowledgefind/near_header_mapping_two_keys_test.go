// Omnipus — near/hops over header mapping groups whose two keys each carry a
// link: both keys are read, not only the first. Expected neighbour sets come
// from the requirement, not from the code's current answers.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package knowledgefind_test

import "testing"

// TestNear_HeaderMappingTwoKeysBothWithLinkFollowedForBoth: in a header
// mapping, and in a mapping entry of a header list, with two keys each
// carrying a link to a different note, both links are edges in both search
// directions and each appears once in the header-link stream, never as a body
// link.
func TestNear_HeaderMappingTwoKeysBothWithLinkFollowedForBoth(t *testing.T) {
	b := newLinkEnvBuilder(t)
	b.write("Lantern.md", "the lantern note, plain body.\n")
	b.write("Compass.md", "the compass note, plain body.\n")
	b.write("Mapping Header.md",
		"---\nmeta:\n  first_link: \"[[Lantern]]\"\n  second_link: \"[[Compass]]\"\n---\n\nplain body.\n")
	b.write("Mapping List Header.md",
		"---\nitems:\n  - first_link: \"[[Lantern]]\"\n    second_link: \"[[Compass]]\"\n---\n\nplain body.\n")
	env := b.finish()

	for _, linked := range []string{"Lantern", "Compass"} {
		t.Run("near "+linked+" reaches both mapping header notes", func(t *testing.T) {
			resp := linkFind(t, env.deps, nearRequest(linked, 1))
			assertExactRows(t, "near "+linked+" hops=1 over two-key mapping header groups", resp,
				sortedStrings([]string{
					linked + ".md",
					"Mapping Header.md",
					"Mapping List Header.md",
				}))
		})
	}

	for _, source := range []string{"Mapping Header.md", "Mapping List Header.md"} {
		note := source[:len(source)-len(".md")]
		t.Run("near "+note+" reaches both linked notes", func(t *testing.T) {
			resp := linkFind(t, env.deps, nearRequest(note, 1))
			assertExactRows(t, "near "+note+" hops=1", resp,
				sortedStrings([]string{source, "Lantern.md", "Compass.md"}))
		})
		t.Run("HeaderLinks "+note+" reads both keys once", func(t *testing.T) {
			assertStringSet(t, "HeaderLinks "+source, headerLinkTargets(t, env, source),
				[]string{"Lantern", "Compass"})
		})
		t.Run("Links "+note+" has no body links", func(t *testing.T) {
			assertStringSet(t, "Links "+source, bodyLinkTargets(t, env, source), nil)
		})
	}
}
