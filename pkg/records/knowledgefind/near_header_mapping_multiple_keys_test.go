// Omnipus — near/hops over header mapping groups whose link is not under the
// first key. Expected neighbour sets come from the requirement, not from the
// code's current answers.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package knowledgefind_test

import (
	"testing"
)

// TestNear_NestedHeaderMappingGroupsReadEveryKey: every key of a header
// mapping, and of a mapping entry in a header list, is read for links, not
// only the first one. Each link is followed in both search directions and
// appears once in the header-link stream, never as a body link.
func TestNear_NestedHeaderMappingGroupsReadEveryKey(t *testing.T) {
	t.Run("two keys with the link under the second", func(t *testing.T) {
		b := newLinkEnvBuilder(t)
		b.write("Lantern.md", "the lantern note, plain body.\n")
		b.write("Mapping Header.md", "---\nmeta:\n  a_label: plain\n  z_link: \"[[Lantern]]\"\n---\n\nplain body.\n")
		b.write("Mapping List Header.md", "---\nitems:\n  - a_label: plain\n    z_link: \"[[Lantern]]\"\n---\n\nplain body.\n")
		env := b.finish()

		t.Run("near the linked note reaches both mapping header notes", func(t *testing.T) {
			resp := linkFind(t, env.deps, nearRequest("Lantern", 1))
			assertExactRows(t, "near Lantern hops=1 over two-key mapping header groups", resp,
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
	})

	t.Run("three keys with the link under the middle", func(t *testing.T) {
		b := newLinkEnvBuilder(t)
		b.write("Lantern.md", "the lantern note, plain body.\n")
		b.write("Mapping Header.md", "---\nmeta:\n  a_label: plain\n  m_link: \"[[Lantern]]\"\n  z_label: plain\n---\n\nplain body.\n")
		b.write("Mapping List Header.md", "---\nitems:\n  - a_label: plain\n    m_link: \"[[Lantern]]\"\n    z_label: plain\n---\n\nplain body.\n")
		env := b.finish()

		t.Run("near the linked note reaches both mapping header notes", func(t *testing.T) {
			resp := linkFind(t, env.deps, nearRequest("Lantern", 1))
			assertExactRows(t, "near Lantern hops=1 over three-key mapping header groups", resp,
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
	})
}
