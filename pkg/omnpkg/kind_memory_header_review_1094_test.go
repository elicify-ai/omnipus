package omnpkg

// Tests for #1094, docs/internal/specs/export-memory-and-full-backup-spec.md
// FR-21: a note is written without author and origin "and otherwise
// unchanged. If that isn't possible either, the file is refused and names the
// note." Text a person wrote after a value is part of the header.

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func memoryHeaderAfterValue1094(id, confidence string, withOrigin bool) string {
	author, born := "", ""
	if withOrigin {
		author, born = "author: mia\n", " born_in: ws-elsewhere\n"
	}
	return "---\n" +
		"id: " + id + "\n" +
		"title: Text after a value\n" +
		"type: fact\n" +
		"tags: []\n" +
		"confidence: " + confidence + "\n" +
		"status: active\n" +
		"supersedes: \"\"\n" +
		author +
		born +
		"---\n\n" +
		"Body that must come across unchanged.\n"
}

// The indented born_in line cannot be emptied in place, and a new header would
// drop the words after the number. So only the author and born_in lines go.
func TestMemoryImportKeepsTextAfterAValue1094(t *testing.T) {
	for _, tc := range []struct{ name, id, confidence string }{
		{"words_in_brackets", "checked-by-me", "0.9 (checked by me)"},
		{"comment", "with-comment", "0.9 # comment"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertAcceptedMemoryControl1094(t, tc.id+".md",
				memoryHeaderAfterValue1094(tc.id, tc.confidence, true),
				memoryHeaderAfterValue1094(tc.id, tc.confidence, false))
		})
	}
}

// A note that starts with a byte order mark has no header the app reads: it is
// refused by name and nothing of the import is written.
func TestMemoryImportRefusesANoteWithAByteOrderMark1094(t *testing.T) {
	const badRel = "memories/06-bom.md"
	note := "\ufeff---\nid: 06-bom\ntitle: Starts with a mark\ntype: fact\ntags: []\nconfidence: 0.9000\n" +
		"status: active\nsupersedes: \"\"\nauthor: mia\nborn_in: \"\"\n---\n\nCANARY_BOM_1094 body text.\n"
	rooms, _, err := memoryHeaderTwoAgents1094(t, badRel, note)
	require.Error(t, err, "FR-21: a note whose header cannot be read is refused")
	require.Contains(t, err.Error(), badRel, "FR-21: the refusal names the note")
	require.NotContains(t, err.Error(), "CANARY_BOM_1094", "the refusal does not carry note text")
	requireExactMemoryFiles(t, rooms["mia"], []string{"memories/existing-mia.md"})
	requireExactMemoryFiles(t, rooms["jim"], []string{"memories/existing-jim.md"})
}
