// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package knowledge

// links_written_behaviour_test.go — behaviour that docs/knowledge.md and the
// rulings of the Chief Architect (2 Jan 2027) promise for links in notes:
// the edit tool on a note with the byte order mark changes only the property
// it is asked to change; a link in a table is renamed with or without the
// backslash before its bar; a paragraph with too many backtick markers is
// left alone; code blocks in quotes and lists are code; a new name that
// cannot be written into a link leaves that link as it was and names the
// note; and search reads a marked header like an unmarked one.

import (
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestKnowledgeEdit_NoteWithAByteOrderMarkChangesOnlyTheProperty drives the
// edit tool itself, with a governing record type, and compares the whole file.
func TestKnowledgeEdit_NoteWithAByteOrderMarkChangesOnlyTheProperty(t *testing.T) {
	const src = bomMark + "---\ntype: deal\nstatus: prospect\ntags:\n  - alpha\n  - beta\namount: 5\n---\n\nBody line.\n"
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{
			"set a value",
			map[string]any{"property": "status", "value": "won"},
			bomMark + "---\ntype: deal\nstatus: won\ntags:\n  - alpha\n  - beta\namount: 5\n---\n\nBody line.\n",
		},
		{
			"add to a list",
			map[string]any{"property": "tags", "list_op": "add", "value": "gamma"},
			bomMark + "---\ntype: deal\nstatus: prospect\ntags:\n  - alpha\n  - beta\n  - gamma\namount: 5\n---\n\nBody line.\n",
		},
		{
			"remove from a list",
			map[string]any{"property": "tags", "list_op": "remove", "value": "alpha"},
			bomMark + "---\ntype: deal\nstatus: prospect\ntags:\n  - beta\namount: 5\n---\n\nBody line.\n",
		},
		{
			"remove a property",
			map[string]any{"property": "amount", "value": nil},
			bomMark + "---\ntype: deal\nstatus: prospect\ntags:\n  - alpha\n  - beta\n---\n\nBody line.\n",
		},
	}
	endings := []struct{ name, eol string }{{"LF", "\n"}, {"CRLF", "\r\n"}}
	for _, ending := range endings {
		for _, tc := range cases {
			t.Run(ending.name+"/"+tc.name, func(t *testing.T) {
				home, ws, root := a4Fixture(t, "kb")
				veSchema(t, root)
				a4Note(t, root, "Marked.md", strings.ReplaceAll(src, "\n", ending.eol))
				deps, _ := a4Deps(home)
				args := map[string]any{
					"collection": "kb", "op": "set_property", "path": "Marked.md",
					"expect_version": a4Version(t, root, "Marked.md"),
				}
				maps.Copy(args, tc.args)

				res := veTool(deps).Execute(a4Ctx("mia", ws), args)

				require.False(t, res.IsError, "refused: %s", res.ForLLM)
				assert.Equal(t, strings.ReplaceAll(tc.want, "\n", ending.eol), a4Read(t, root, "Marked.md"))
			})
		}
	}
}

// TestRename_TableLinkWithAndWithoutBackslashBothFollowTheRename: ruling of
// the Chief Architect, 2 Jan 2027 15:09Z. Both spellings get the new name,
// nothing else changes, and both are incoming links before and after.
func TestRename_TableLinkWithAndWithoutBackslashBothFollowTheRename(t *testing.T) {
	const table = "| note | shown as |\n" +
		"| --- | --- |\n" +
		"| [[Name\\|shown]] | row one |\n" +
		"| [[Name|shown]] | row two |\n" +
		"\nBehind the table.\n"
	const want = "| note | shown as |\n" +
		"| --- | --- |\n" +
		"| [[New\\|shown]] | row one |\n" +
		"| [[New|shown]] | row two |\n" +
		"\nBehind the table.\n"
	dir, root := a2Collection(t, map[string]string{"Name.md": "# Name\n", "table.md": table})
	incoming := func(note string) []string {
		g, err := BuildLinkGraph(OSLinkFS(), root)
		require.NoError(t, err)
		links := g.Backlinks(note)
		from := make([]string, 0, len(links))
		for _, l := range links {
			from = append(from, l.From)
		}
		return from
	}
	assert.Equal(t, []string{"table.md", "table.md"}, incoming("Name.md"), "incoming links before")

	_, err := a2Renamer(t, root).Rename(RenameRequest{From: "Name.md", To: "New.md"})

	require.NoError(t, err)
	assert.Equal(t, want, a2Read(t, dir, "table.md"))
	assert.Equal(t, []string{"table.md", "table.md"}, incoming("New.md"), "incoming links after")
}

// TestRename_ParagraphWithTooManyBacktickMarkersIsLeftAndNamed: where code
// starts and ends cannot be told, so that paragraph stays as written; the
// rest of the note is still updated (docs/knowledge.md).
func TestRename_ParagraphWithTooManyBacktickMarkersIsLeftAndNamed(t *testing.T) {
	crowded := "[[Old|crowded]] " + strings.Repeat("` ", 65537) + "\n"
	dir, root := a2Collection(t, map[string]string{
		"Old.md":   "# Old\n",
		"links.md": crowded + "\n[[Old|clear]]\n",
	})

	res, err := a2Renamer(t, root).Rename(RenameRequest{From: "Old.md", To: "New.md"})

	require.NoError(t, err)
	got := a2Read(t, dir, "links.md")
	// Compared in two parts so that a failure does not print the long line.
	require.True(t, strings.HasPrefix(got, crowded), "the crowded paragraph was changed; the note starts %.40q", got)
	assert.Equal(t, "\n[[New|clear]]\n", got[len(crowded):])
	assert.Equal(t, []string{"links.md"}, res.NotesWithUncertainLinks)
}

// TestRename_CodeBlocksInsideAQuoteAndAList: the link inside the block stays,
// the link behind it follows the rename. Tildes, so that without the block
// rule the marks could not be read as inline code either.
func TestRename_CodeBlocksInsideAQuoteAndAList(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{
			"quote",
			"> ~~~\n> [[Old|inside]]\n> ~~~\n> [[Old|behind]]\n",
			"> ~~~\n> [[Old|inside]]\n> ~~~\n> [[New|behind]]\n",
		},
		{
			"list",
			"- ~~~\n  [[Old|inside]]\n  ~~~\n  [[Old|behind]]\n",
			"- ~~~\n  [[Old|inside]]\n  ~~~\n  [[New|behind]]\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, root := a2Collection(t, map[string]string{"Old.md": "# Old\n", "links.md": tc.src})

			_, err := a2Renamer(t, root).Rename(RenameRequest{From: "Old.md", To: "New.md"})

			require.NoError(t, err)
			assert.Equal(t, tc.want, a2Read(t, dir, "links.md"))
		})
	}
}

// TestRename_NewNameThatNoteTextCannotHoldLeavesTheLinkAndNamesTheNote:
// docs/knowledge.md lists #, |, [, ] and the backtick for note text.
func TestRename_NewNameThatNoteTextCannotHoldLeavesTheLinkAndNamesTheNote(t *testing.T) {
	const src = "See [[Old]] here.\n"
	for _, to := range []string{"New #1.md", "New | b.md", "New [a].md", "New `b`.md"} {
		t.Run(to, func(t *testing.T) {
			dir, root := a2Collection(t, map[string]string{"Old.md": "# Old\n", "links.md": src})

			res, err := a2Renamer(t, root).Rename(RenameRequest{From: "Old.md", To: to})

			require.NoError(t, err)
			assert.Equal(t, src, a2Read(t, dir, "links.md"))
			assert.Equal(t, "# Old\n", a2Read(t, dir, to), "the note itself is renamed")
			assert.Equal(t, []string{"links.md"}, res.NotesWithUncertainLinks)
		})
	}
}

// TestRename_NewNameWithColonAndSpaceStaysOutOfTheHeader: "Meeting: notes"
// is writable in note text, not in the header (docs/knowledge.md).
func TestRename_NewNameWithColonAndSpaceStaysOutOfTheHeader(t *testing.T) {
	dir, root := a2Collection(t, map[string]string{
		"Old.md":   "# Old\n",
		"links.md": "---\nsource: \"[[Old]]\"\n---\n\nSee [[Old]] here.\n",
	})

	res, err := a2Renamer(t, root).Rename(RenameRequest{From: "Old.md", To: "Meeting: notes.md"})

	require.NoError(t, err)
	assert.Equal(t, "---\nsource: \"[[Old]]\"\n---\n\nSee [[Meeting: notes]] here.\n", a2Read(t, dir, "links.md"))
	assert.Equal(t, []string{"links.md"}, res.NotesWithUncertainLinks)
}

// TestExtractNoteFields_NoteWithAByteOrderMarkReadsLikeTheUnmarkedNote: same
// title and properties; the text starts the three bytes of the mark later.
func TestExtractNoteFields_NoteWithAByteOrderMarkReadsLikeTheUnmarkedNote(t *testing.T) {
	const src = "---\ntitle: Kept title\nowner: Ada\n---\n\nBody line.\n"

	plain, plainStart := extractNoteFields([]byte(src), "Folder/note.md")
	marked, markedStart := extractNoteFields([]byte(bomMark+src), "Folder/note.md")

	require.Equal(t, "Kept title", plain.Title)
	require.Equal(t, []string{"title", "owner"}, plain.PropKeys)
	require.Equal(t, "\nBody line.\n", src[plainStart:])
	assert.Equal(t, plain, marked)
	assert.Equal(t, plainStart+3, markedStart)
}
