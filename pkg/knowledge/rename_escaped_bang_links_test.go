// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package knowledge

// rename_escaped_bang_links_test.go — ruling of the Chief Architect
// (2 Jan 2027, links after renaming): in `\![[Name]]` and `\![text](Name.md)`
// the backslash makes only the `!` plain text; the link after it is a real
// link. A rename rewrites that link and leaves the `\!` characters alone.
// The guards stay as before: `\[[Name]]` and `!\[[Name]]` are plain text,
// while `\\![[Name]]` is a real embed and its target is rewritten.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRename_BackslashBeforeBangRenamesLinkAndKeepsBackslashBang covers both
// forms named in the ruling: a wikilink and a markdown link after `\!`.
func TestRename_BackslashBeforeBangRenamesLinkAndKeepsBackslashBang(t *testing.T) {
	t.Run("wikilink", func(t *testing.T) {
		const src = "See \\![[Name]] here.\n"
		const want = "See \\![[New]] here.\n"

		dir, root := a2Collection(t, map[string]string{
			"Name.md":  "# Name\n",
			"links.md": src,
		})
		r := a2Renamer(t, root)
		res, err := r.Rename(RenameRequest{From: "Name.md", To: "New.md"})
		require.NoError(t, err)
		assert.Empty(t, res.NotesWithUncertainLinks,
			"the link after \\! is a clear link, so the note must not be named as uncertain")
		assert.Equal(t, want, a2Read(t, dir, "links.md"))
	})

	t.Run("markdown link", func(t *testing.T) {
		const src = "See \\![shown](Name.md) here.\n"
		const want = "See \\![shown](New.md) here.\n"

		dir, root := a2Collection(t, map[string]string{
			"Name.md":  "# Name\n",
			"links.md": src,
		})
		r := a2Renamer(t, root)
		res, err := r.Rename(RenameRequest{From: "Name.md", To: "New.md"})
		require.NoError(t, err)
		assert.Empty(t, res.NotesWithUncertainLinks,
			"the markdown link after \\! is a clear link, so the note must not be named as uncertain")
		assert.Equal(t, want, a2Read(t, dir, "links.md"))
	})
}

// TestRename_EscapedLinkGuardsStayPlainOrEmbed pins the three shapes the
// ruling leaves unchanged: an escaped opening bracket stays plain text, also
// after `!`; two backslashes before `!` leave a real embed, which is renamed.
func TestRename_EscapedLinkGuardsStayPlainOrEmbed(t *testing.T) {
	const src = "Plain: \\[[Name]]\n" +
		"Embed marker escaped: !\\[[Name]]\n" +
		"Escaped backslash then embed: \\\\![[Name]]\n"
	const want = "Plain: \\[[Name]]\n" +
		"Embed marker escaped: !\\[[Name]]\n" +
		"Escaped backslash then embed: \\\\![[New]]\n"

	dir, root := a2Collection(t, map[string]string{
		"Name.md":    "# Name\n",
		"escaped.md": src,
	})
	r := a2Renamer(t, root)
	_, err := r.Rename(RenameRequest{From: "Name.md", To: "New.md"})
	require.NoError(t, err)
	assert.Equal(t, want, a2Read(t, dir, "escaped.md"))
}
