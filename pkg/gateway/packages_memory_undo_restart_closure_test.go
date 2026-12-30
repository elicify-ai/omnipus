package gateway

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// FR-19 and repair 1: a restart must not hide edits made during an undo.
func TestMemoryUndoRestartKeepsEditedNotesReadableAndBackedUp(t *testing.T) {
	for _, tc := range []struct {
		name       string
		collision  bool
		secondStop bool
	}{
		{name: "changed_sibling"},
		{name: "name_taken_again", collision: true},
		{name: "interrupted_recovery", secondStop: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newExportMemoryServer(t)
			builtInSeedAgent(t, s, builtInMiaID)
			a, b := exportMemoryFact{id: "first-note", body: "Cedarwatch: first imported note.\n"},
				exportMemoryFact{id: "second-note", body: "Cedarwatch: second imported note.\n"}
			upload := builtInUpload(t, s, builtInBundle(t, 4, builtInMemoryElement(builtInMiaID, "Memory of Mia", a, b)))
			builtInApply(t, s, builtInReplan(t, s, upload.StagingId, "merge"), "merge", nil)
			room := builtInRoom(s, builtInMiaID)
			builtInRequireNotes(t, room, a, b)

			a.body, b.body = "Cedarwatch: first note, edited during undo.\n", "Cedarwatch: second note, edited during undo.\n"
			journalDir := filepath.Dir(b2JournalPath(s.api.homePath, upload.StagingId))
			firstBytes, secondBytes := memoryClosureCutUndo(t, s, upload.StagingId, journalDir, room, a, b)
			current := a
			currentBytes := firstBytes
			if tc.collision {
				current.body = "Cedarwatch: a new note under the first name.\n"
				currentBytes = seedExportMemoryNote(t, room, builtInMiaID, current)
			}

			var audit []string
			recoverAtBoot := func() {
				bootRecoverImports(packageCtx(t), s.api.homePath, s.api.agentLoop.GetConfig(), func(_ string, fields map[string]any) error {
					if fields["staging_id"] == upload.StagingId {
						audit = append(audit, fmt.Sprint(fields["message"], " ", fields["leftovers"]))
					}
					return nil
				})
			}
			if tc.secondStop {
				memoryClosureCutRecovery(t, journalDir, recoverAtBoot)
			}
			recoverAtBoot()

			require.Equal(t, currentBytes, fileBytes(t, filepath.Join(room.MemoriesDir, a.id+".md")), "first name keeps the correct bytes")
			require.Equal(t, secondBytes, fileBytes(t, filepath.Join(room.MemoriesDir, b.id+".md")), "changed sibling keeps its bytes")
			require.Subset(t, recallExportMemory(t, s, builtInMiaID, "private", ""), []string{current.body, b.body}, "the agent can recall both surviving notes")
			_, files := builtInInspectDownload(t, s.download(t, s.review(t, exportMemoryEverything())))
			require.Equal(t, currentBytes, files[exportMemoryArchiveNote("agent", builtInMiaID, a)], "fresh backup preserves the bytes under the first name")
			require.Equal(t, secondBytes, files[exportMemoryArchiveNote("agent", builtInMiaID, b)], "fresh backup preserves the sibling's edited bytes")
			if tc.collision {
				memoryClosureRequireReportedCopy(t, room.Root, a.id+".md", firstBytes, audit)
			}
		})
	}
}

func memoryClosureCutUndo(t *testing.T, s exportMemoryServer, id, journalDir string, room memrooms.Room, a, b exportMemoryFact) ([]byte, []byte) {
	t.Helper()
	// Use the real decision and marks; at their existing sync seam, lay down the
	// filesystem state immediately after the first move and stop the handler.
	// The aside filename is fixture setup, not an expected recovery location.
	rel := "memories/" + a.id + ".md"
	sum := sha256.Sum256([]byte(rel))
	aside := filepath.Join(room.Root, fmt.Sprintf(".undo-%x", sum[:16]))
	var first, second []byte
	const cut = "undo interrupted after a note moved aside"
	restore := fileutil.SetDirSyncFaultForTest(func(dir string) error {
		if dir != journalDir {
			return nil
		}
		j, err := omnpkg.ReadJournal(dir)
		require.NoError(t, err)
		if j.State != omnpkg.JournalRollingBack || j.UndoPolicy != omnpkg.UndoPerson || len(j.UndoMarks) == 0 {
			return nil
		}
		for _, f := range []exportMemoryFact{a, b} {
			part := "memory:agent:" + builtInMiaID + "/memories/" + f.id + ".md"
			require.Equal(t, []string{omnpkg.UndoEndAbsent}, j.UndoMarks[part], "mark persisted before stepping over %s", f.id)
		}
		first = seedExportMemoryNote(t, room, builtInMiaID, a)
		require.NoError(t, os.Rename(filepath.Join(room.Root, filepath.FromSlash(rel)), aside))
		second = seedExportMemoryNote(t, room, builtInMiaID, b)
		panic(cut)
	})
	defer restore()
	req := httptest.NewRequest(http.MethodPost, builtInImportRoute+"/"+id+"/undo", nil).WithContext(packageCtx(t))
	require.PanicsWithValue(t, cut, func() { s.api.handlePackageImportUndo(httptest.NewRecorder(), req) })
	require.NoFileExists(t, filepath.Join(room.Root, filepath.FromSlash(rel)), "the first live name is absent at the cut")
	require.Equal(t, first, fileBytes(t, aside), "the moved file contains the late edit at the cut")
	return first, second
}

func memoryClosureCutRecovery(t *testing.T, journalDir string, recoverAtBoot func()) {
	t.Helper()
	// Stop recovery at the kept-item checkpoint, before the journal sync.
	const cut = "startup repair interrupted at the kept-item checkpoint"
	restore := fileutil.SetDirSyncFaultForTest(func(dir string) error {
		if dir == journalDir {
			j, err := omnpkg.ReadJournal(dir)
			require.NoError(t, err)
			for _, item := range j.Items {
				if j.State == omnpkg.JournalRollingBack && item.Ref == builtInMiaRef && item.State == omnpkg.ItemStateKept {
					panic(cut)
				}
			}
		}
		return nil
	})
	defer restore()
	require.PanicsWithValue(t, cut, recoverAtBoot)
}

func memoryClosureRequireReportedCopy(t *testing.T, root, original string, want []byte, audit []string) {
	t.Helper()
	var copies []string
	require.NoError(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(path)
		if err == nil && string(raw) == string(want) {
			copies = append(copies, path)
		}
		return err
	}))
	require.Len(t, copies, 1, "the displaced edit survives exactly once without overwriting the new note")
	rel, err := filepath.Rel(root, copies[0])
	require.NoError(t, err)
	message := strings.Join(audit, "\n")
	require.Contains(t, message, original, "recovery identifies the note whose name was taken again")
	require.True(t, strings.Contains(message, rel) || strings.Contains(message, filepath.ToSlash(rel)),
		"recovery names the actual place of the displaced note %q; got %q", rel, message)
}
