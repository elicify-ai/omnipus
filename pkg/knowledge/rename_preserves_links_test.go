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
	"errors"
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

// TestRename_MarkdownLinkWhoseLabelEqualsTheFileNameRewritesOnlyTheTarget
// covers a markdown link whose visible text is the old file name: the label
// stays exactly as written and only the destination changes.
func TestRename_MarkdownLinkWhoseLabelEqualsTheFileNameRewritesOnlyTheTarget(t *testing.T) {
	const subject = "# Seed\n"
	const src = "[Seed.md](Seed.md)\n"
	const want = "[Seed.md](New.md)\n"

	dir, root := a2Collection(t, map[string]string{
		"Seed.md":  subject,
		"links.md": src,
	})
	r := a2Renamer(t, root)

	res, err := r.Rename(RenameRequest{From: "Seed.md", To: "New.md"})
	require.NoError(t, err)
	assert.Empty(t, res.NotesWithUncertainLinks)
	assert.Equal(t, want, a2Read(t, dir, "links.md"))
	assert.FileExists(t, filepath.Join(dir, "New.md"))
	_, statErr := os.Stat(filepath.Join(dir, "Seed.md"))
	assert.True(t, errors.Is(statErr, os.ErrNotExist), "the old name must be gone")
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
	const lfLinksAfter = "---\n" +
		"meta:\n" +
		"  ref: '[[Folder/New]]'\n" +
		"---\n" +
		"\n" +
		"`stray\n" +
		"\n" +
		"[[New]]\n" +
		"\n" +
		"[[Folder/New]]\n" +
		"\n" +
		"| [[Folder/New\\|shown]] | tail |\n" +
		"\n" +
		"Written \\[[Name]] as plain text.\n" +
		"\n" +
		"Embed ![[New]] and [[New#Part]] and [[ New ]].\n"
	windowsLinks := strings.ReplaceAll(lfLinks, "\n", "\r\n")
	windowsLinksAfter := strings.ReplaceAll(lfLinksAfter, "\n", "\r\n")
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
	assert.Equal(t, lfLinksAfter, a2Read(t, dir, "Index.md"))
	assert.Equal(t, windowsLinksAfter, a2Read(t, dir, "Windows.md"))

	_, err = r.Rename(RenameRequest{From: "Folder/New.md", To: "Folder/Name.md"})
	require.NoError(t, err)

	assert.Equal(t, lfLinks, a2Read(t, dir, "Index.md"))
	assert.Equal(t, windowsLinks, a2Read(t, dir, "Windows.md"))
	assert.Equal(t, subject, a2Read(t, dir, "Folder/Name.md"))
	_, statErr := os.Stat(filepath.Join(dir, "Folder", "New.md"))
	assert.True(t, errors.Is(statErr, os.ErrNotExist), "the intermediate name must be gone after the reverse rename")
}

// TestRename_CRLFCitingNoteIsRewrittenForwardAndBack compares the whole citing
// file with Windows line endings right after the forward rename, before the
// reverse rename, and again after the round trip.
func TestRename_CRLFCitingNoteIsRewrittenForwardAndBack(t *testing.T) {
	const subject = "# Seed\n"
	const before = "See [[Seed]]\r\nLast line.\r\n"
	const after = "See [[New]]\r\nLast line.\r\n"

	dir, root := a2Collection(t, map[string]string{
		"Seed.md":  subject,
		"links.md": before,
	})
	r := a2Renamer(t, root)

	res, err := r.Rename(RenameRequest{From: "Seed.md", To: "New.md"})
	require.NoError(t, err)
	assert.Empty(t, res.NotesWithUncertainLinks)
	assert.Equal(t, after, a2Read(t, dir, "links.md"))
	assert.FileExists(t, filepath.Join(dir, "New.md"))

	_, err = r.Rename(RenameRequest{From: "New.md", To: "Seed.md"})
	require.NoError(t, err)
	assert.Equal(t, before, a2Read(t, dir, "links.md"))
	assert.Equal(t, subject, a2Read(t, dir, "Seed.md"))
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

// uncertainLinkSpellings are the spellings that point at Seed but cannot be
// recognised as a link with certainty.
var uncertainLinkSpellings = []struct {
	name  string
	spell string
}{
	{"unclosed wikilink", "[[Seed\n"},
	{"nested opener", "[[Other [[Seed]]\n"},
	{"unclosed markdown link", "[label](Folder/Seed.md\n"},
}

// TestRename_UncertainSpellingLeavesTheFileAndNamesTheNote covers a note whose
// only link is an uncertain spelling of the renamed note: the file stays byte
// for byte as it was, the note itself is renamed, and the answer names the
// note that may still use the old name.
func TestRename_UncertainSpellingLeavesTheFileAndNamesTheNote(t *testing.T) {
	const subject = "# Seed\n\n## Part\n"

	for _, tc := range uncertainLinkSpellings {
		t.Run(tc.name+"/renamer leaves the note unchanged", func(t *testing.T) {
			dir, root := a2Collection(t, map[string]string{
				"Folder/Seed.md": subject,
				"links.md":       tc.spell,
			})
			r := a2Renamer(t, root)
			_, err := r.Rename(RenameRequest{From: "Folder/Seed.md", To: "Folder/New.md"})
			require.NoError(t, err)
			assert.Equal(t, tc.spell, a2Read(t, dir, "links.md"))
			assert.FileExists(t, filepath.Join(dir, "Folder", "New.md"))
		})

		t.Run(tc.name+"/knowledge_rename names the note", func(t *testing.T) {
			home, ws, root := a4Fixture(t, "KB")
			a4Note(t, root, "Folder/Seed.md", subject)
			a4Note(t, root, "links.md", tc.spell)
			deps, _ := a4Deps(home)

			res := a4Tool(t, deps, "knowledge_rename").Execute(a4Ctx("jim", ws), map[string]any{
				"collection": "KB", "path": "Folder/Seed.md", "new_name": "New",
			})
			require.False(t, res.IsError, res.ForLLM)
			assert.Equal(t, tc.spell, a4Read(t, root, "links.md"))
			assert.FileExists(t, filepath.Join(root, "Folder", "New.md"))
			assert.Contains(t, res.ForLLM, "1 note may still use the old name")
			assert.Contains(t, res.ForLLM, "links.md")
		})

		t.Run(tc.name+"/knowledge_restructure names the note", func(t *testing.T) {
			home, ws, root := a4Fixture(t, "KB")
			a4Note(t, root, "Folder/Seed.md", subject)
			a4Note(t, root, "links.md", tc.spell)
			deps, _ := a4Deps(home)

			res := NewRestructureTool(deps).Execute(a4Ctx("mia", ws), map[string]any{
				"op": "rename", "collection": "KB", "path": "Folder/Seed.md", "new_name": "New",
			})
			require.False(t, res.IsError, res.ForLLM)
			assert.Equal(t, tc.spell, a4Read(t, root, "links.md"))
			assert.FileExists(t, filepath.Join(root, "Folder", "New.md"))
			assert.Contains(t, res.ForLLM, "1 note may still use the old name")
			assert.Contains(t, res.ForLLM, "links.md")
		})
	}
}

// TestRename_ClearLinksRenameWhileUncertainLinkStays covers a note that holds
// several clear links and one uncertain one: every clear link gets the new
// name, the uncertain link stays byte for byte, and the answer names the note
// once.
func TestRename_ClearLinksRenameWhileUncertainLinkStays(t *testing.T) {
	const subject = "# Seed\n\n## Part\n"
	const src = "Clear [[Seed]], [[Seed|shown]], [[Seed#Part]], ![[Seed]], [label](Seed.md).\n" +
		"Uncertain [[Seed\n"
	const want = "Clear [[New]], [[New|shown]], [[New#Part]], ![[New]], [label](New.md).\n" +
		"Uncertain [[Seed\n"

	t.Run("renamer rewrites only the clear links", func(t *testing.T) {
		dir, root := a2Collection(t, map[string]string{
			"Seed.md":  subject,
			"links.md": src,
		})
		r := a2Renamer(t, root)
		_, err := r.Rename(RenameRequest{From: "Seed.md", To: "New.md"})
		require.NoError(t, err)
		assert.Equal(t, want, a2Read(t, dir, "links.md"))
		assert.FileExists(t, filepath.Join(dir, "New.md"))
	})

	t.Run("knowledge_rename names the note once", func(t *testing.T) {
		home, ws, root := a4Fixture(t, "KB")
		a4Note(t, root, "Seed.md", subject)
		a4Note(t, root, "links.md", src)
		deps, _ := a4Deps(home)

		res := a4Tool(t, deps, "knowledge_rename").Execute(a4Ctx("jim", ws), map[string]any{
			"collection": "KB", "path": "Seed.md", "new_name": "New",
		})
		require.False(t, res.IsError, res.ForLLM)
		assert.Equal(t, want, a4Read(t, root, "links.md"))
		assert.Equal(t, 1, strings.Count(res.ForLLM, "1 note may still use the old name"))
		assert.Contains(t, res.ForLLM, "links.md")
	})

	t.Run("knowledge_restructure names the note once", func(t *testing.T) {
		home, ws, root := a4Fixture(t, "KB")
		a4Note(t, root, "Seed.md", subject)
		a4Note(t, root, "links.md", src)
		deps, _ := a4Deps(home)

		res := NewRestructureTool(deps).Execute(a4Ctx("mia", ws), map[string]any{
			"op": "rename", "collection": "KB", "path": "Seed.md", "new_name": "New",
		})
		require.False(t, res.IsError, res.ForLLM)
		assert.Equal(t, want, a4Read(t, root, "links.md"))
		assert.Equal(t, 1, strings.Count(res.ForLLM, "1 note may still use the old name"))
		assert.Contains(t, res.ForLLM, "links.md")
	})
}

// TestRename_SameNameInTwoFoldersLeavesNameOnlyLinkAndRenamesFolderLink
// covers two notes with the same name in different folders: a link with only
// the name is ambiguous, so it stays unchanged and the note is named, while a
// link that includes the folder is clear and gets the new name.
func TestRename_SameNameInTwoFoldersLeavesNameOnlyLinkAndRenamesFolderLink(t *testing.T) {
	const subject = "# Seed\n\n## Part\n"
	const other = "# Other seed\n"
	const src = "ByName: [[Seed]]\n" +
		"ByFolder: [[Folder/Seed]]\n"
	const want = "ByName: [[Seed]]\n" +
		"ByFolder: [[Folder/New]]\n"

	t.Run("renamer rewrites only the folder link", func(t *testing.T) {
		dir, root := a2Collection(t, map[string]string{
			"Folder/Seed.md": subject,
			"Other/Seed.md":  other,
			"links.md":       src,
		})
		r := a2Renamer(t, root)
		_, err := r.Rename(RenameRequest{From: "Folder/Seed.md", To: "Folder/New.md"})
		require.NoError(t, err)
		assert.Equal(t, want, a2Read(t, dir, "links.md"))
		assert.FileExists(t, filepath.Join(dir, "Folder", "New.md"))
		assert.Equal(t, other, a2Read(t, dir, "Other/Seed.md"))
	})

	t.Run("knowledge_rename names the note", func(t *testing.T) {
		home, ws, root := a4Fixture(t, "KB")
		a4Note(t, root, "Folder/Seed.md", subject)
		a4Note(t, root, "Other/Seed.md", other)
		a4Note(t, root, "links.md", src)
		deps, _ := a4Deps(home)

		res := a4Tool(t, deps, "knowledge_rename").Execute(a4Ctx("jim", ws), map[string]any{
			"collection": "KB", "path": "Folder/Seed.md", "new_name": "New",
		})
		require.False(t, res.IsError, res.ForLLM)
		assert.Equal(t, want, a4Read(t, root, "links.md"))
		assert.Contains(t, res.ForLLM, "1 note may still use the old name")
		assert.Contains(t, res.ForLLM, "links.md")
	})

	t.Run("knowledge_restructure names the note", func(t *testing.T) {
		home, ws, root := a4Fixture(t, "KB")
		a4Note(t, root, "Folder/Seed.md", subject)
		a4Note(t, root, "Other/Seed.md", other)
		a4Note(t, root, "links.md", src)
		deps, _ := a4Deps(home)

		res := NewRestructureTool(deps).Execute(a4Ctx("mia", ws), map[string]any{
			"op": "rename", "collection": "KB", "path": "Folder/Seed.md", "new_name": "New",
		})
		require.False(t, res.IsError, res.ForLLM)
		assert.Equal(t, want, a4Read(t, root, "links.md"))
		assert.Contains(t, res.ForLLM, "1 note may still use the old name")
		assert.Contains(t, res.ForLLM, "links.md")
	})
}

// restructureUncertainNoteLines returns the full note lines printed after the
// "may still use the old name" line in a restructure reply, with indentation
// and surrounding quotes removed, so the whole list can be compared.
func restructureUncertainNoteLines(reply string) []string {
	lines := strings.Split(strings.TrimRight(reply, "\n"), "\n")
	start := -1
	for i, line := range lines {
		if strings.Contains(line, "may still use the old name") {
			start = i + 1
			break
		}
	}
	if start < 0 {
		return nil
	}
	var notes []string
	for _, line := range lines[start:] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		notes = append(notes, strings.Trim(trimmed, `"`))
	}
	return notes
}

// TestRename_RestructureReplyNamesUncertainNoteOnce checks the whole list of
// note lines in the knowledge_restructure reply: one note with uncertain
// links is named exactly once, the singular count agrees, and several
// uncertain links of the same name in one note still name that note once.
func TestRename_RestructureReplyNamesUncertainNoteOnce(t *testing.T) {
	const subject = "# Seed\n"
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "one uncertain link",
			body: "Clear [[Seed]].\nUnclosed [[Seed\n",
			want: "Clear [[New]].\nUnclosed [[Seed\n",
		},
		{
			name: "several uncertain links of the same name",
			body: "Clear [[Seed]].\nUnclosed [[Seed\nIncomplete [label](Seed.md\n",
			want: "Clear [[New]].\nUnclosed [[Seed\nIncomplete [label](Seed.md\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home, ws, root := a4Fixture(t, "KB")
			a4Note(t, root, "Seed.md", subject)
			a4Note(t, root, "links.md", tc.body)
			deps, _ := a4Deps(home)

			res := NewRestructureTool(deps).Execute(a4Ctx("mia", ws), map[string]any{
				"op": "rename", "collection": "KB", "path": "Seed.md", "new_name": "New",
			})
			require.False(t, res.IsError, res.ForLLM)
			assert.Equal(t, tc.want, a4Read(t, root, "links.md"))
			assert.Equal(t, 1, strings.Count(res.ForLLM, "may still use the old name"))
			assert.Contains(t, res.ForLLM, "1 note may still use the old name")
			assert.Equal(t, []string{"kb/links.md"}, restructureUncertainNoteLines(res.ForLLM))
		})
	}
}

// TestRename_SameNameInTwoFoldersWhenRenamedNoteIsResolversPick covers two
// notes with the same name where the renamed note is the shorter path the
// name-only resolver would pick: the name-only link is ambiguous and stays
// unchanged, the note is reported as uncertain, and the folder link follows
// the rename.
func TestRename_SameNameInTwoFoldersWhenRenamedNoteIsResolversPick(t *testing.T) {
	const aBody = "# A seed\n"
	const longerBody = "# Longer seed\n"
	const src = "ByName: [[Seed]]\n" +
		"ByFolder: [[A/Seed]]\n"
	const want = "ByName: [[Seed]]\n" +
		"ByFolder: [[A/New]]\n"

	dir, root := a2Collection(t, map[string]string{
		"A/Seed.md":      aBody,
		"Longer/Seed.md": longerBody,
		"links.md":       src,
	})
	r := a2Renamer(t, root)

	res, err := r.Rename(RenameRequest{From: "A/Seed.md", To: "A/New.md"})
	require.NoError(t, err)
	assert.Equal(t, want, a2Read(t, dir, "links.md"))
	assert.Equal(t, longerBody, a2Read(t, dir, "Longer/Seed.md"))
	assert.Equal(t, []string{"links.md"}, res.NotesWithUncertainLinks)
	assert.FileExists(t, filepath.Join(dir, "A", "New.md"))
	_, statErr := os.Stat(filepath.Join(dir, "A", "Seed.md"))
	assert.True(t, errors.Is(statErr, os.ErrNotExist), "the old name must be gone")
}
