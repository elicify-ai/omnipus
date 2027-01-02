package omnpkg

// Tests for #1094, docs/internal/specs/export-memory-and-full-backup-spec.md
// FR-19: "That also holds when Omnipus stops at any step of the undo: after
// the next start such a note is back under its name, or, if the name was taken
// again, it lies under `undo-kept/` in the same memory room and is named with
// that place in the result".
//
// The room here belongs to an owner the import added, whose whole memory the
// undo takes away (the memory kind's cleaner). The folder is laid out as a
// stop right after the first note was moved aside leaves it, and the real
// person-undo pass of ImportLoop runs over it again.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// cleanerOwnerKind1094 is the added owner itself: its own removal does
// nothing, so what happens to the room is the memory kind's doing.
type cleanerOwnerKind1094 struct{ ItemKind }

func (cleanerOwnerKind1094) Info() KindInfo {
	return KindInfo{Type: ElementTypeWorkspace, Order: 30, WritePhase: 30, Phases: []int{30}, PublishPhase: 30}
}

func (cleanerOwnerKind1094) Undo(context.Context, Host, JournalItem) error { return nil }

const (
	cleanerFirstRel1094  = "memories/first-note.md"
	cleanerSecondRel1094 = "memories/second-note.md"
	cleanerImported1094  = "Cedarwatch: first note as imported.\n"
	cleanerSibling1094   = "Cedarwatch: second note as imported.\n"
	cleanerEdited1094    = "Cedarwatch: first note, edited while the undo ran.\n"
)

// runCleanerRestart1094 lays out the stopped undo (the first note edited and
// still aside; retaken, when not empty, saved under its name since) and runs
// the person undo again.
func runCleanerRestart1094(t *testing.T, retaken string) (room string, loop *ImportLoop) {
	t.Helper()
	h := b5ImportHost(t, "new", map[string]Decision{}, b5Targets{}, UndoPerson)
	const target = "team-here"
	room = b5WorkspaceRoom(t, h.home, target)
	b5WriteFile(t, room, cleanerFirstRel1094, cleanerImported1094)
	b5WriteFile(t, room, cleanerSecondRel1094, cleanerSibling1094)
	root, err := os.OpenRoot(room)
	require.NoError(t, err)
	defer root.Close()
	approved, err := memoryRoomPartsOf(root, ElementTypeWorkspace, target, true)
	require.NoError(t, err)
	require.Len(t, approved, 2, "fixture: the undo was decided over the two imported notes")

	aside := filepath.Join(room, memoryAsideName(cleanerFirstRel1094))
	require.NoError(t, os.Rename(filepath.Join(room, filepath.FromSlash(cleanerFirstRel1094)), aside))
	require.NoError(t, os.WriteFile(aside, []byte(cleanerEdited1094), 0o644))
	if retaken != "" {
		b5WriteFile(t, room, cleanerFirstRel1094, retaken)
	}

	items := []JournalItem{{
		Ref: "workspace:team", Kind: ElementTypeWorkspace, Target: target,
		Action: ItemActionAdd, State: ItemStatePublished, Approved: approved,
	}}
	loop = NewImportLoop(h, []ItemKind{memoryKind{}, cleanerOwnerKind1094{}}, nil, items,
		func([]JournalItem) error { return nil })
	loop.SetUndoMarks(UndoMarks{
		memoryPartName(ElementTypeWorkspace, target, cleanerFirstRel1094):  {UndoEndAbsent},
		memoryPartName(ElementTypeWorkspace, target, cleanerSecondRel1094): {UndoEndAbsent},
	}, func(UndoMarks) error { return nil })
	require.Empty(t, loop.UndoPerson(context.Background()))
	return room, loop
}

func requireRoomFile1094(t *testing.T, room, rel, want, why string) {
	t.Helper()
	p := filepath.Join(room, filepath.FromSlash(rel))
	require.FileExists(t, p, why)
	got, err := os.ReadFile(p)
	require.NoError(t, err)
	require.Equal(t, want, string(got), why)
}

// FR-19: "after the next start such a note is back under its name".
func TestMemoryOwnerCleanerRestartPutsAnEditedNoteBack1094(t *testing.T) {
	room, loop := runCleanerRestart1094(t, "")

	requireRoomFile1094(t, room, cleanerFirstRel1094, cleanerEdited1094, "the edited note is back under its name")
	require.Equal(t, ItemStateKept, loop.Items()[0].State, "the owner that holds an edited note is kept")
}

// FR-19: "if the name was taken again, it lies under `undo-kept/` in the same
// memory room". The new file has the same text as the imported note: it is
// still not the import's, so it stays.
func TestMemoryOwnerCleanerRestartKeepsBothFilesOfATakenName1094(t *testing.T) {
	room, loop := runCleanerRestart1094(t, cleanerImported1094)

	requireRoomFile1094(t, room, cleanerFirstRel1094, cleanerImported1094, "the file saved again keeps the name")
	requireRoomFile1094(t, room, "undo-kept/"+cleanerFirstRel1094, cleanerEdited1094, "the edited note is kept beside it")
	require.Equal(t, ItemStateKept, loop.Items()[0].State, "the owner that holds a kept note is kept")
}

// FR-19: "is named with that place in the result".
func TestMemoryOwnerCleanerRestartNamesTheKeptPlace1094(t *testing.T) {
	_, loop := runCleanerRestart1094(t, "Cedarwatch: a new note under the first name.\n")

	require.Equal(t, []string{"unverified_addition:workspace:team/.omnipus/undo-kept/memories/first-note.md"},
		loop.UnverifiedAdditions())
}
