package gateway

import (
	"bytes"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const closureNoteLimit = 1_048_576 // FR-21: the inclusive limit includes the header.

func TestMemoryRestoreLimitSizedIndentedAuthorNoteSurvivesNextBackup(t *testing.T) {
	element, fact := memoryClosureIndentedNote(closureNoteLimit)
	notePath := exportMemoryArchiveNote("agent", builtInMiaID, fact)
	sourceNote, _, err := memrooms.ParseMemoryFileQuiet(element.Files[notePath])
	require.NoError(t, err, "the boundary fixture is a valid note")
	require.Equal(t, builtInMiaID, sourceNote.Frontmatter.Author, "the live parser sees the indented author")
	require.Len(t, element.Files[notePath], closureNoteLimit)

	first := newExportMemoryServer(t)
	builtInSeedAgent(t, first, builtInMiaID)
	builtInSeedAgent(t, first, builtInJimID, builtInSecond)
	archive := builtInBundle(t, 4, element)
	staged := builtInUpload(t, first, archive)
	builtInApply(t, first, builtInReplan(t, first, staged.StagingId, "merge"), "merge", nil)
	stored := fileBytes(t, filepath.Join(builtInRoom(first, builtInMiaID).MemoriesDir, fact.id+".md"))
	memoryClosureRequireExactNoteBody(t, stored, fact.body, "first restore")
	assert.LessOrEqual(t, len(stored), closureNoteLimit, "restoring at the limit must leave the note eligible for backup")

	held := memoryBackupHeldReview(t, first, first.review(t, exportMemoryEverything()))
	backup := first.download(t, held)
	_, files := builtInInspectDownload(t, backup)
	require.Contains(t, files, exportMemoryArchiveNote("agent", builtInJimID, builtInSecond), "the next backup did include the healthy control note")
	raw, hasBoundaryNote := files[notePath]
	require.True(t, hasBoundaryNote, "the restored boundary note must not be left out of the next backup")
	memoryClosureRequireExactNoteBody(t, raw, fact.body, "next backup")

	second := newExportMemoryServer(t)
	builtInSeedAgent(t, second, builtInMiaID)
	builtInSeedAgent(t, second, builtInJimID)
	staged = builtInUpload(t, second, backup)
	builtInApply(t, second, builtInReplan(t, second, staged.StagingId, "merge"), "merge", nil)
	restored := fileBytes(t, filepath.Join(builtInRoom(second, builtInMiaID).MemoriesDir, fact.id+".md"))
	memoryClosureRequireExactNoteBody(t, restored, fact.body, "second restore")
	require.LessOrEqual(t, len(restored), closureNoteLimit, "a second restore must not make a future backup drop the note either")
	builtInRequireNotes(t, builtInRoom(second, builtInJimID), builtInSecond)
}

func TestMemoryRestoreIndentedNoteOneByteOverLimitRefusedOnlineAndOffline(t *testing.T) {
	element, fact := memoryClosureIndentedNote(closureNoteLimit + 1)
	notePath := exportMemoryArchiveNote("agent", builtInMiaID, fact)
	require.Len(t, element.Files[notePath], closureNoteLimit+1)
	archive := builtInBundle(t, 4, element)
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	refusal := requirePackageStatus(t, builtInPostUpload(t, s, archive), http.StatusRequestEntityTooLarge, "package_too_large")
	require.Contains(t, refusal.Error, fact.id+".md")
	require.Contains(t, refusal.Error, "limit for one note")
	require.Regexp(t, `(?i)\b(?:1\s*mi?b|1[,. ]?048[,. ]?576\s+bytes)\b`, refusal.Error)

	_, err := omnpkg.Verify(bytes.NewReader(archive))
	var sizeError *omnpkg.PackageError
	require.ErrorAs(t, err, &sizeError, "the offline verifier also refuses the same archive")
	require.Equal(t, "package_too_large", sizeError.Code)
	require.Equal(t, notePath, sizeError.Detail["file"])
	text, named := omnpkg.MemoryFileTooLargeText(sizeError)
	require.True(t, named, "the offline verifier formats the note-specific reason")
	// FR-21 requires the same named refusal reason. Upload also confirms
	// the outcome of an import attempt; offline verify has not attempted one.
	const reason = "the memory file boundary-note.md in the package is larger than 1 MB, the limit for one note"
	require.Equal(t, reason, text, "offline verification names the exact note and its cap")
	require.Equal(t, reason+"; nothing was imported", refusal.Error, "upload gives that same reason and confirms nothing was imported")
	builtInRequireNotes(t, builtInRoom(s, builtInMiaID))
}

func memoryClosureIndentedNote(size int) (b8BundleElement, exportMemoryFact) {
	const id = "boundary-note"
	const header = "---\nid: " + id + "\ntitle: Observatory\ntype: fact\n  author: mia\n---\n\n"
	const first, last = "Observatory first line.\n", "\nObservatory final line.\n"
	fact := exportMemoryFact{id: id, body: first + strings.Repeat("x", size-len(header)-len(first)-len(last)) + last}
	element := builtInMemoryElement(builtInMiaID, "Memory of Mia", fact)
	element.Files[exportMemoryArchiveNote("agent", builtInMiaID, fact)] = []byte(header + fact.body)
	return element, fact
}

func memoryClosureRequireExactNoteBody(t *testing.T, raw []byte, want, step string) {
	t.Helper()
	_, body, found := bytes.Cut(raw, []byte("\n---\n"))
	require.True(t, found, "%s contains a complete header", step)
	body = bytes.TrimPrefix(body, []byte("\n")) // optional separator, not part of this fixture's text
	require.Len(t, body, len(want), "%s preserves the complete text length", step)
	require.True(t, bytes.Equal(body, []byte(want)), "%s preserves every byte of the note text", step)
}
