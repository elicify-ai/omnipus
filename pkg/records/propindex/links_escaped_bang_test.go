// Omnipus — reading links out of note text: a backslash before an embed
// marker makes only the `!` plain text, so the wikilink after it is a real
// link and not an embed.
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package propindex

import "testing"

// TestEscapedBangBeforeWikilinkIsALinkNotEmbed: in `\![[Name]]` the backslash
// turns the `!` into plain text; the link after it is a real link (CommonMark,
// section "Images"; ruling of the Chief Architect, 2 Jan 2027).
func TestEscapedBangBeforeWikilinkIsALinkNotEmbed(t *testing.T) {
	links := ExtractLinks([]byte("\\![[Name]]\n"))
	assertLinkShapes(t, "backslash before the embed marker leaves a link", links, []linkShape{
		{Elem: 0, Target: "Name", Heading: "", Display: "", Embed: false},
	})
	// The `!` is plain text, so it is not part of the link as written.
	if links[0].Raw != "[[Name]]" {
		t.Errorf("Raw = %q, want %q", links[0].Raw, "[[Name]]")
	}
}

// TestEscapedWikilinkMarkerGuardsStayPlainOrEmbed pins the shapes the ruling
// leaves unchanged: `\[[Name]]` and `!\[[Name]]` stay plain text, and
// `\\![[Name]]` is a real embed.
func TestEscapedWikilinkMarkerGuardsStayPlainOrEmbed(t *testing.T) {
	t.Run("escaped opening bracket stays plain text", func(t *testing.T) {
		links := ExtractLinks([]byte("\\[[Name]]\n"))
		assertLinkShapes(t, "escaped opening bracket", links, []linkShape{})
	})

	t.Run("embed marker before an escaped opening bracket stays plain text", func(t *testing.T) {
		links := ExtractLinks([]byte("!\\[[Name]]\n"))
		assertLinkShapes(t, "embed marker then escaped opening bracket", links, []linkShape{})
	})

	t.Run("escaped backslash before an embed marker leaves a real embed", func(t *testing.T) {
		links := ExtractLinks([]byte("\\\\![[Name]]\n"))
		assertLinkShapes(t, "escaped backslash before embed marker", links, []linkShape{
			{Elem: 0, Target: "Name", Heading: "", Display: "", Embed: true},
		})
	})
}
