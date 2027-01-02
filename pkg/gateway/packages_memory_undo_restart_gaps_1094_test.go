package gateway

// Tests for #1094, docs/internal/specs/export-memory-and-full-backup-spec.md
// FR-19: "That also holds when Omnipus stops at any step of the undo: after
// the next start such a note is back under its name, or, if the name was taken
// again, it lies under `undo-kept/` in the same memory room and is named with
// that place in the result (after a restart: in the audit entry of the
// start-up recovery). An existing file is never overwritten."

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

type restartGap1094 struct {
	s        exportMemoryServer
	id       string
	room     memrooms.Room
	first    string // path of the first imported note
	imported []byte // its bytes as the import wrote them
	sibling  []byte // the second note's, never touched
}

const restartGapEdited1094 = "Saved over the moved note while the undo ran.\n"

var restartGapNotes1094 = []exportMemoryFact{
	{id: "first-note", body: "Cedarwatch: first imported note.\n"},
	{id: "second-note", body: "Cedarwatch: second imported note.\n"},
}

// restartGapImported1094 reads what an applied import left on disk.
func restartGapImported1094(t *testing.T, s exportMemoryServer, id string, room memrooms.Room) restartGap1094 {
	t.Helper()
	builtInRequireNotes(t, room, restartGapNotes1094...)
	first := filepath.Join(room.MemoriesDir, restartGapNotes1094[0].id+".md")
	return restartGap1094{
		s: s, id: id, room: room, first: first, imported: fileBytes(t, first),
		sibling: fileBytes(t, filepath.Join(room.MemoriesDir, restartGapNotes1094[1].id+".md")),
	}
}

func restartGapBuiltIn1094(t *testing.T) restartGap1094 {
	t.Helper()
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	upload := builtInUpload(t, s, builtInBundle(t, 4, builtInMemoryElement(builtInMiaID, "Memory of Mia", restartGapNotes1094...)))
	builtInApply(t, s, builtInReplan(t, s, upload.StagingId, "merge"), "merge", nil)
	return restartGapImported1094(t, s, upload.StagingId, builtInRoom(s, builtInMiaID))
}

// restartGapAddedAgent1094 adds the person's own agent with its memory
// ("Add as new").
func restartGapAddedAgent1094(t *testing.T) restartGap1094 {
	t.Helper()
	s, ws := emptyExportMemoryDestination(t, exportMemoryServer{})
	archive := builtInBundle(t, 4, builtInOwnAgentElement(t, "cedar-writer", "Cedar Writer"),
		builtInMemoryElement("cedar-writer", "Memory of Cedar Writer", restartGapNotes1094...))
	upload := builtInUpload(t, s, archive)
	result := builtInApply(t, s, upload, "new", &ws)
	require.Len(t, result.Created, 1)
	return restartGapImported1094(t, s, upload.StagingId, builtInRoom(s, result.Created[0].NewId))
}

// restartAfterFirstMove1094 stops the undo right after the first note was
// moved aside, saves over it (and, when retaken is not nil, saves a file under
// its name again), then runs start-up recovery. It returns what the recovery
// wrote to the audit log.
func (g restartGap1094) restartAfterFirstMove1094(t *testing.T, retaken []byte) string {
	t.Helper()
	rel := "memories/" + restartGapNotes1094[0].id + ".md"
	sum := sha256.Sum256([]byte(rel))
	aside := filepath.Join(g.room.Root, fmt.Sprintf(".undo-%x", sum[:16]))
	const cut = "undo interrupted after the first move"
	restore := omnpkg.SetMemoryUndoStepForTest(func(moment, moved string) {
		if moment != omnpkg.MemoryUndoMovedAside || moved != rel {
			return
		}
		require.NoError(t, os.WriteFile(aside, []byte(restartGapEdited1094), 0o600))
		if retaken != nil {
			require.NoError(t, os.WriteFile(g.first, retaken, 0o600))
		}
		panic(cut)
	})
	defer restore()
	req := httptest.NewRequest(http.MethodPost, builtInImportRoute+"/"+g.id+"/undo", nil).WithContext(packageCtx(t))
	require.PanicsWithValue(t, cut, func() { g.s.api.handlePackageImportUndo(httptest.NewRecorder(), req) })
	restore()
	require.FileExists(t, aside, "fixture: the note is aside at the stop")

	var audit []string
	bootRecoverImports(packageCtx(t), g.s.api.homePath, g.s.api.agentLoop.GetConfig(), func(_ string, fields map[string]any) error {
		if fields["staging_id"] == g.id {
			audit = append(audit, fmt.Sprint(fields["message"], " ", fields["leftovers"]))
		}
		return nil
	})
	return strings.Join(audit, "\n")
}

func (g restartGap1094) requireFile1094(t *testing.T, rel string, want []byte, why string) {
	t.Helper()
	p := filepath.Join(g.room.Root, filepath.FromSlash(rel))
	require.FileExists(t, p, why)
	require.Equal(t, string(want), string(fileBytes(t, p)), why)
}

// FR-19: "An existing file is never overwritten." A copy an earlier undo left
// in undo-kept/ is such a file.
func TestMemoryUndoRestartLeavesAnOlderKeptCopy1094(t *testing.T) {
	g := restartGapBuiltIn1094(t)
	older := []byte("Kept by an earlier undo; still the person's.\n")
	kept := filepath.Join(g.room.Root, "undo-kept", "memories")
	require.NoError(t, os.MkdirAll(kept, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(kept, "first-note.md"), older, 0o600))

	audit := g.restartAfterFirstMove1094(t, []byte("A new note under the first name.\n"))

	g.requireFile1094(t, "undo-kept/memories/first-note.md", older, "the older copy is unchanged")
	g.requireFile1094(t, "undo-kept-2/memories/first-note.md", []byte(restartGapEdited1094), "the edit gets its own place")
	g.requireFile1094(t, "memories/first-note.md", []byte("A new note under the first name.\n"), "the new note keeps the name")
	require.Contains(t, audit, "undo-kept-2/memories/first-note.md", "recovery names the place of the edit")
}

// FR-19 and docs/export-import.md: "the new one keeps the name, and the
// changed one is kept beside it". The new file has the imported text, so only
// the recovery's own record says the name was taken; the result must still say
// that the notes were kept.
func TestMemoryUndoRestartReportsATakenNameAsPartlyUndone1094(t *testing.T) {
	g := restartGapBuiltIn1094(t)

	audit := g.restartAfterFirstMove1094(t, g.imported)

	g.requireFile1094(t, "memories/first-note.md", g.imported, "the file saved again keeps the name")
	g.requireFile1094(t, "memories/second-note.md", g.sibling, "the agent's imported notes stay")
	g.requireFile1094(t, "undo-kept/memories/first-note.md", []byte(restartGapEdited1094), "the edit is kept beside it")
	require.Equal(t, "partly_undone", string(builtInState(t, g.s, g.id).State))
	require.Contains(t, audit, "undo-kept/memories/first-note.md", "recovery names the place of the edit")
}

// FR-19 for an agent added with "Add as new".
func TestMemoryUndoRestartPutsBackTheNoteOfAnAddedAgent1094(t *testing.T) {
	g := restartGapAddedAgent1094(t)

	g.restartAfterFirstMove1094(t, nil)

	g.requireFile1094(t, "memories/first-note.md", []byte(restartGapEdited1094), "the edited note is back under its name")
	require.Equal(t, "partly_undone", string(builtInState(t, g.s, g.id).State))
}

// FR-19 for an agent added with "Add as new", the name taken again.
func TestMemoryUndoRestartKeepsBothFilesOfAnAddedAgent1094(t *testing.T) {
	g := restartGapAddedAgent1094(t)

	audit := g.restartAfterFirstMove1094(t, g.imported)

	g.requireFile1094(t, "memories/first-note.md", g.imported, "the file saved again keeps the name")
	g.requireFile1094(t, "undo-kept/memories/first-note.md", []byte(restartGapEdited1094), "the edit is kept beside it")
	require.Equal(t, "partly_undone", string(builtInState(t, g.s, g.id).State))
	require.Contains(t, audit, "undo-kept/memories/first-note.md", "recovery names the place of the edit")
}
