// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package knowledge

// byte_order_mark_scan_test.go — a note that starts with the invisible UTF-8
// byte order mark is read like any other note (rules of the Chief Architect,
// 2 Jan 2027 13:54Z): a code block or a heading on its first line is one, a
// link on its first line is found once, positions are those in the file (the
// mark counts) and the mark stays.

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const markBytes = "\xEF\xBB\xBF"

// renameNextTo renames one of two notes and returns what links.md then holds.
func renameNextTo(t *testing.T, src, from string) string {
	t.Helper()
	dir, root := a2Collection(t, map[string]string{
		"A.md":     "# A\n",
		"B.md":     "# B\n",
		"links.md": src,
	})
	_, err := a2Renamer(t, root).Rename(RenameRequest{From: from, To: "New.md"})
	require.NoError(t, err)
	return a2Read(t, dir, "links.md")
}

func TestScanAndRename_ByteOrderMarkBeforeACodeBlock(t *testing.T) {
	for name, marks := range map[string]string{"backticks": "```", "tildes": "~~~"} {
		t.Run(name, func(t *testing.T) {
			src := markBytes + marks + "\n[[A]]\n" + marks + "\n[[B]]\n"

			links := ScanNoteBytes([]byte(src)).Links
			require.Len(t, links, 1, "only the link after the block: %+v", links)
			assert.Equal(t, "B", links[0].Target)
			assert.Equal(t, 4, links[0].Line)
			assert.Equal(t, int64(strings.Index(src, "[[B]]")), links[0].Offset)

			assert.Equal(t, src, renameNextTo(t, src, "A.md"), "the line inside the code stays")
			assert.Equal(t, markBytes+marks+"\n[[A]]\n"+marks+"\n[[New]]\n", renameNextTo(t, src, "B.md"))
		})
	}
}

func TestScan_ByteOrderMarkBeforeAHeading(t *testing.T) {
	headings := ScanNoteBytes([]byte(markBytes + "# Title\n")).Headings
	assert.Equal(t, []Heading{{Level: 1, Text: "Title", Line: 1, Offset: 3}}, headings)
}

func TestScanAndRename_ByteOrderMarkBeforeALinkOnTheFirstLine(t *testing.T) {
	src := markBytes + "[[A]] starts the note.\n"

	links := ScanNoteBytes([]byte(src)).Links
	require.Len(t, links, 1, "%+v", links)
	assert.Equal(t, "[[A]]", links[0].Raw)
	assert.Equal(t, 1, links[0].Line)
	assert.Equal(t, int64(3), links[0].Offset)

	assert.Equal(t, markBytes+"[[New]] starts the note.\n", renameNextTo(t, src, "A.md"))
}
