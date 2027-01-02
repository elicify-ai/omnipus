// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package knowledge

// rename_byte_order_mark_test.go — a note that starts with the invisible
// UTF-8 byte order mark still has a header. A new name with a quote and a
// comma is not written into a header link (docs/knowledge.md): the header
// stays as written and still parses, the note is named, the link in the text
// is updated and the mark stays in the file. A plain new name updates both.

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/records"
)

const (
	bomMark   = "\uFEFF"
	bomHeader = bomMark + "---\nsource: \"[[Old]]\"\n---\n\nSee [[Old]] here.\n"
)

// renameOldNextToBOMNote renames Old.md next to a note that starts with the
// mark and returns the result and that note afterwards.
func renameOldNextToBOMNote(t *testing.T, to string) (*RenameResult, string) {
	t.Helper()
	dir, root := a2Collection(t, map[string]string{
		"Old.md":   "# Old\n",
		"links.md": bomHeader,
	})
	res, err := a2Renamer(t, root).Rename(RenameRequest{From: "Old.md", To: to})
	require.NoError(t, err)
	return res, a2Read(t, dir, "links.md")
}

func bomHeaderSource(t *testing.T, note string) string {
	t.Helper()
	fm, err := records.ParseFrontmatter([]byte(note))
	require.NoError(t, err, "the header must still parse: %q", note)
	node, ok := fm.Get("source")
	require.True(t, ok, "the header must still hold source: %q", note)
	return node.Text
}

func TestRename_NoteStartingWithAByteOrderMarkKeepsItsHeader(t *testing.T) {
	res, got := renameOldNextToBOMNote(t, `New "quoted", name.md`)
	assert.Equal(t, bomMark+"---\nsource: \"[[Old]]\"\n---\n\nSee [[New \"quoted\", name]] here.\n", got)
	assert.Equal(t, "[[Old]]", bomHeaderSource(t, got))

	// Read by name so that this file also compiles on a version whose result
	// cannot name such a note at all.
	named := reflect.ValueOf(res).Elem().FieldByName("NotesWithUncertainLinks")
	require.True(t, named.IsValid(), "the rename result has no way to name the note")
	assert.Equal(t, []string{"links.md"}, named.Interface())
}

func TestRename_NoteStartingWithAByteOrderMarkUpdatesItsHeaderForAPlainName(t *testing.T) {
	_, got := renameOldNextToBOMNote(t, "New.md")
	assert.Equal(t, bomMark+"---\nsource: \"[[New]]\"\n---\n\nSee [[New]] here.\n", got)
	assert.Equal(t, "[[New]]", bomHeaderSource(t, got))
}
