// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package knowledge

// rename_preserves_links_test.go — byte-for-byte preservation of link
// spellings when a note is renamed.
//
// Every expected value below is derived from the stated behaviour: the link
// target is the only bytes a rename may change; every other byte — a
// backslash before a table bar, display text, a heading anchor, surrounding
// spaces, line endings, an embed marker, an escape, code — stays exactly as
// written. A spelling that cannot be recognised with certainty is left in
// place, and the answer names the note that may still use the old name.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRename_StrayBacktickBeforeBlankLineRenamesTheLink covers the inline-code
// boundary: a stray backtick does not hide a link after a blank line, and an
// unmatched backtick opens no code span at all.
func TestRename_StrayBacktickBeforeBlankLineRenamesTheLink(t *testing.T) {
	const src = "`stray\n" +
		"\n" +
		"[[Name]]\n" +
		"\n" +
		"`stray then [[Name]]\n" +
		"\n" +
		"A lone ` then [[Name]]\n"
	const want = "`stray\n" +
		"\n" +
		"[[New]]\n" +
		"\n" +
		"`stray then [[New]]\n" +
		"\n" +
		"A lone ` then [[New]]\n"

	dir, root := a2Collection(t, map[string]string{
		"Name.md":  "# Name\n\n## Part\n",
		"links.md": src,
	})
	r := a2Renamer(t, root)
	_, err := r.Rename(RenameRequest{From: "Name.md", To: "New.md"})
	require.NoError(t, err)
	assert.Equal(t, want, a2Read(t, dir, "links.md"))
}

// TestRename_TableLinkWithEscapedBarKeepsBackslashAndDisplayText covers the
// table spelling: the target is renamed, while the backslash before the cell
// bar, the display text and the heading anchor stay byte for byte.
func TestRename_TableLinkWithEscapedBarKeepsBackslashAndDisplayText(t *testing.T) {
	const src = "| note | shown as |\n" +
		"| --- | --- |\n" +
		"| [[Name\\|shown]] | row |\n" +
		"| [[Name#Part\\|shown]] | heading |\n"
	const want = "| note | shown as |\n" +
		"| --- | --- |\n" +
		"| [[New\\|shown]] | row |\n" +
		"| [[New#Part\\|shown]] | heading |\n"

	dir, root := a2Collection(t, map[string]string{
		"Name.md":  "# Name\n\n## Part\n",
		"table.md": src,
	})
	r := a2Renamer(t, root)
	_, err := r.Rename(RenameRequest{From: "Name.md", To: "New.md"})
	require.NoError(t, err)
	assert.Equal(t, want, a2Read(t, dir, "table.md"))
}

// TestRename_LinkInNestedHeaderGroupFollowsTheRename covers links nested in
// header groups: nested mappings and nested lists keep every byte except the
// renamed name.
func TestRename_LinkInNestedHeaderGroupFollowsTheRename(t *testing.T) {
	const src = "---\n" +
		"title: Nested\n" +
		"meta:\n" +
		"  group:\n" +
		"    owner: '[[Name]]'\n" +
		"    related:\n" +
		"      - \"[[Name|the old one]]\"\n" +
		"      - \"[[Name#Part]]\"\n" +
		"  list:\n" +
		"    - - '[[Name]]'\n" +
		"---\n" +
		"\n" +
		"Body without links.\n"
	const want = "---\n" +
		"title: Nested\n" +
		"meta:\n" +
		"  group:\n" +
		"    owner: '[[New]]'\n" +
		"    related:\n" +
		"      - \"[[New|the old one]]\"\n" +
		"      - \"[[New#Part]]\"\n" +
		"  list:\n" +
		"    - - '[[New]]'\n" +
		"---\n" +
		"\n" +
		"Body without links.\n"

	dir, root := a2Collection(t, map[string]string{
		"Name.md":   "# Name\n\n## Part\n",
		"nested.md": src,
	})
	r := a2Renamer(t, root)
	_, err := r.Rename(RenameRequest{From: "Name.md", To: "New.md"})
	require.NoError(t, err)
	assert.Equal(t, want, a2Read(t, dir, "nested.md"))
}

// TestRename_EscapedLinkStaysPlainText covers the escaped-link spelling: a
// backslash before the opening brackets switches the link off, so neither it
// nor an escaped embed is touched; an escaped backslash before the link
// leaves it a real link and it is renamed.
func TestRename_EscapedLinkStaysPlainText(t *testing.T) {
	const src = "Plain text: \\[[Name]]\n" +
		"Embedded escaped: !\\[[Name]]\n" +
		"Even: \\\\[[Name]]\n"
	const want = "Plain text: \\[[Name]]\n" +
		"Embedded escaped: !\\[[Name]]\n" +
		"Even: \\\\[[New]]\n"

	dir, root := a2Collection(t, map[string]string{
		"Name.md":    "# Name\n",
		"escaped.md": src,
	})
	r := a2Renamer(t, root)
	_, err := r.Rename(RenameRequest{From: "Name.md", To: "New.md"})
	require.NoError(t, err)
	assert.Equal(t, want, a2Read(t, dir, "escaped.md"))
}

// TestRename_FolderPathInLinkKeepsFolder covers a link that spells the folder
// as part of the name: the folder segment, the heading, the display text, the
// spaces and the embed marker all survive; only the note name changes.
func TestRename_FolderPathInLinkKeepsFolder(t *testing.T) {
	const src = "See [[Folder/Name]], [[Folder/Name#Part|alias]], ![[Folder/Name]] and [[ Folder/Name ]].\n"
	const want = "See [[Folder/New]], [[Folder/New#Part|alias]], ![[Folder/New]] and [[ Folder/New ]].\n"

	dir, root := a2Collection(t, map[string]string{
		"Folder/Name.md": "# Name\n\n## Part\n",
		"folder.md":      src,
	})
	r := a2Renamer(t, root)
	_, err := r.Rename(RenameRequest{From: "Folder/Name.md", To: "Folder/New.md"})
	require.NoError(t, err)
	assert.Equal(t, want, a2Read(t, dir, "folder.md"))
}

// tableCells splits one markdown table line into its cells. A bar preceded by
// an odd number of backslashes is escaped and stays inside the cell.
func tableCells(line string) []string {
	s := strings.TrimSpace(line)
	s = strings.TrimPrefix(s, "|")
	s = strings.TrimSuffix(s, "|")
	var cells []string
	var cur strings.Builder
	backslashes := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' {
			backslashes++
			cur.WriteByte(c)
			continue
		}
		if c == '|' && backslashes%2 == 0 {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			backslashes = 0
			continue
		}
		backslashes = 0
		cur.WriteByte(c)
	}
	cells = append(cells, strings.TrimSpace(cur.String()))
	return cells
}

// TestRename_TableKeepsItsCellCountOnEveryLine proves that a rename never
// changes how many cells a table line has: a lost backslash before a cell bar
// would add a column.
func TestRename_TableKeepsItsCellCountOnEveryLine(t *testing.T) {
	const src = "| one | two | three |\n" +
		"| --- | --- | --- |\n" +
		"| [[Name\\|shown]] | middle | right |\n" +
		"| left | [[Name]] | right |\n" +
		"| a \\| b | c | d |\n"
	const want = "| one | two | three |\n" +
		"| --- | --- | --- |\n" +
		"| [[New\\|shown]] | middle | right |\n" +
		"| left | [[New]] | right |\n" +
		"| a \\| b | c | d |\n"

	beforeLines := strings.Split(src, "\n")
	for i, line := range beforeLines {
		if line == "" {
			continue
		}
		if got := len(tableCells(line)); got != 3 {
			t.Fatalf("fixture line %d has %d cells, want 3: %q", i+1, got, line)
		}
	}

	dir, root := a2Collection(t, map[string]string{
		"Name.md":  "# Name\n",
		"cells.md": src,
	})
	r := a2Renamer(t, root)
	_, err := r.Rename(RenameRequest{From: "Name.md", To: "New.md"})
	require.NoError(t, err)

	after := a2Read(t, dir, "cells.md")
	afterLines := strings.Split(after, "\n")
	require.Len(t, afterLines, len(beforeLines))
	for i, line := range afterLines {
		if line == "" && beforeLines[i] == "" {
			continue
		}
		if got, wantCount := len(tableCells(line)), len(tableCells(beforeLines[i])); got != wantCount {
			t.Errorf("line %d changed cell count from %d to %d: %q", i+1, wantCount, got, line)
		}
	}
	assert.Equal(t, want, after)
}

// TestRename_ThereAndBackRestoresTheLinkingNotes renames a note forward and
// back with every link spelling in the linking notes, with Unix and Windows
// line endings. The linking notes must compare byte for byte with the files
// before the first rename, and the subject note must return to its exact
// content.
func TestRename_ThereAndBackRestoresTheLinkingNotes(t *testing.T) {
	const lfLinks = "---\n" +
		"meta:\n" +
		"  ref: '[[Folder/Name]]'\n" +
		"---\n" +
		"\n" +
		"`stray\n" +
		"\n" +
		"[[Name]]\n" +
		"\n" +
		"[[Folder/Name]]\n" +
		"\n" +
		"| [[Folder/Name\\|shown]] | tail |\n" +
		"\n" +
		"Written \\[[Name]] as plain text.\n" +
		"\n" +
		"Embed ![[Name]] and [[Name#Part]] and [[ Name ]].\n"
	windowsLinks := strings.ReplaceAll(lfLinks, "\n", "\r\n")
	const subject = "# Name\n\n## Part\n"

	dir, root := a2Collection(t, map[string]string{
		"Folder/Name.md": subject,
		"Index.md":       lfLinks,
		"Windows.md":     windowsLinks,
	})
	r := a2Renamer(t, root)

	_, err := r.Rename(RenameRequest{From: "Folder/Name.md", To: "Folder/New.md"})
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(dir, "Folder", "New.md"))

	_, err = r.Rename(RenameRequest{From: "Folder/New.md", To: "Folder/Name.md"})
	require.NoError(t, err)

	assert.Equal(t, lfLinks, a2Read(t, dir, "Index.md"))
	assert.Equal(t, windowsLinks, a2Read(t, dir, "Windows.md"))
	assert.Equal(t, subject, a2Read(t, dir, "Folder/Name.md"))
	_, statErr := os.Stat(filepath.Join(dir, "Folder", "New.md"))
	assert.True(t, os.IsNotExist(statErr), "the intermediate name must be gone after the reverse rename")
}

// TestRename_EscapedLinkAndLinksInCodeStayUntouched proves that no rewrite
// reaches an escaped link, an inline code span (single line or across two
// lines without a blank line), or a fenced code block.
func TestRename_EscapedLinkAndLinksInCodeStayUntouched(t *testing.T) {
	const src = "Escaped: \\[[Name]]\n" +
		"Embedded escaped: !\\[[Name]]\n" +
		"\n" +
		"Inline code: `[[Name]]`\n" +
		"\n" +
		"Two-line code: `code\n" +
		"[[Name]] in the span`\n" +
		"\n" +
		"```text\n" +
		"[[Name]] in a fence\n" +
		"```\n"

	dir, root := a2Collection(t, map[string]string{
		"Name.md":      "# Name\n",
		"untouched.md": src,
	})
	r := a2Renamer(t, root)
	_, err := r.Rename(RenameRequest{From: "Name.md", To: "New.md"})
	require.NoError(t, err)
	assert.Equal(t, src, a2Read(t, dir, "untouched.md"))
}

// TestRename_UncertainTableSpellingIsLeftAndNamedInTheAnswer covers an
// ambiguous spelling: a wikilink written inside a table cell with an
// unescaped bar cannot be recognised as a link with certainty, so the file
// stays byte for byte as it was, and the answer names the note that may still
// use the old name.
func TestRename_UncertainTableSpellingIsLeftAndNamedInTheAnswer(t *testing.T) {
	const subject = "# Name\n"
	const uncertain = "| note | shown as |\n" +
		"| --- | --- |\n" +
		"| [[Name|shown]] | row |\n"

	t.Run("renamer leaves the uncertain note unchanged", func(t *testing.T) {
		dir, root := a2Collection(t, map[string]string{
			"Name.md":  subject,
			"table.md": uncertain,
		})
		r := a2Renamer(t, root)
		_, err := r.Rename(RenameRequest{From: "Name.md", To: "New.md"})
		require.NoError(t, err)
		assert.Equal(t, uncertain, a2Read(t, dir, "table.md"))
		assert.FileExists(t, filepath.Join(dir, "New.md"))
	})

	t.Run("knowledge_rename names the note", func(t *testing.T) {
		home, ws, root := a4Fixture(t, "KB")
		a4Note(t, root, "Name.md", subject)
		a4Note(t, root, "table.md", uncertain)
		deps, _ := a4Deps(home)

		res := a4Tool(t, deps, "knowledge_rename").Execute(a4Ctx("jim", ws), map[string]any{
			"collection": "KB", "path": "Name.md", "new_name": "New",
		})
		require.False(t, res.IsError, res.ForLLM)
		assert.Equal(t, uncertain, a4Read(t, root, "table.md"))
		assert.FileExists(t, filepath.Join(root, "New.md"))
		assert.Contains(t, res.ForLLM, "1 note may still use the old name")
		assert.Contains(t, res.ForLLM, "table.md")
	})

	t.Run("knowledge_restructure names the note", func(t *testing.T) {
		home, ws, root := a4Fixture(t, "KB")
		a4Note(t, root, "Name.md", subject)
		a4Note(t, root, "table.md", uncertain)
		deps, _ := a4Deps(home)

		res := NewRestructureTool(deps).Execute(a4Ctx("mia", ws), map[string]any{
			"op": "rename", "collection": "KB", "path": "Name.md", "new_name": "New",
		})
		require.False(t, res.IsError, res.ForLLM)
		assert.Equal(t, uncertain, a4Read(t, root, "table.md"))
		assert.FileExists(t, filepath.Join(root, "New.md"))
		assert.Contains(t, res.ForLLM, "1 note may still use the old name")
		assert.Contains(t, res.ForLLM, "table.md")
	})
}
