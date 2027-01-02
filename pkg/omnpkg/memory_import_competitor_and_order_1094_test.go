package omnpkg

// Tests for #1094, docs/internal/specs/export-memory-and-full-backup-spec.md
// FR-19: a note somebody else saves while the import runs is theirs, and notes
// of one second that the import has to move keep their order.

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// lateWriterPayload1094 runs before once, when the step opens the file at.
type lateWriterPayload1094 struct {
	b5Payload
	at     string
	before func()
}

func (p *lateWriterPayload1094) Open(path string) (io.ReadCloser, error) {
	if path == p.at && p.before != nil {
		run := p.before
		p.before = nil
		run()
	}
	return p.b5Payload.Open(path)
}

// FR-19: "They are only added: a note that exists stays [...] and undo takes
// back only what this import added." The other note is saved after the step
// found the name free and before it placed its own.
func TestMemoryImportDoesNotClaimANoteSavedWhileItWrites1094(t *testing.T) {
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, map[string]string{
		"memories/n1.md": b5Note("n1", "One", "w", "s1", "bundle bytes"),
		"memories/n2.md": b5Note("n2", "Two", "w", "s2", "bundle bytes two"),
	}, nil)
	h := b5ImportHost(t, "merge", map[string]Decision{"agent:w": {Action: ItemActionMerge, TargetID: "here-w"}},
		b5Targets{"agent:w": "here-w"}, UndoAutomatic)
	room := b5AgentRoom(t, b5AgentHome(h, "here-w"))
	_, it, _ := b5PlanMemory(t, h, el, p, false)
	it.OwnerTarget = "here-w"

	theirs := b5Note("n1", "Agent One", "here-w", "", "the agent's own bytes")
	var at string
	for _, f := range el.Files {
		if filepath.Base(f) == "n1.md" {
			at = f
		}
	}
	require.NotEmpty(t, at, "fixture: the bundle path of n1")
	late := &lateWriterPayload1094{b5Payload: p, at: at, before: func() {
		b5WriteFile(t, room, "memories/n1.md", theirs)
	}}

	k := memoryKind{}
	require.NoError(t, k.Write(context.Background(), h, &it, late))
	require.Nil(t, late.before, "fixture: the other note was saved during the step")

	done, err := h.Run().Receipts(&it).Completed()
	require.NoError(t, err)
	require.Equal(t, []string{"memories/n2.md"}, done, "only the note the import placed is recorded as its own")
	row, warns := b5ResultOf(t, k, h, it)
	require.Equal(t, 1, row.Counts["kept_yours"], "the other note is reported as kept")
	require.Equal(t, []string{"memories/n1.md"}, b5WarningOf(t, warns, "memory_kept_yours").Items)

	require.Empty(t, b5MemoryLoop(t, h, []JournalItem{it}).Undo(context.Background(), func(int) bool { return true }))
	requireRoomFile1094(t, room, "memories/n1.md", theirs, "undo leaves the note the import did not add")
	require.NoFileExists(t, filepath.Join(room, "memories", "n2.md"), "undo takes back what the import added")
}

// timedPayload1094 gives every bundle file the same entry time.
type timedPayload1094 struct {
	b5Payload
	at time.Time
}

func (p timedPayload1094) EntryTime(string) (time.Time, bool) { return p.at, true }

// FR-19: "notes of the same second come back in a fixed order: the later file
// name counts as newer" and "where their time has to move for that, they keep
// their order among each other". The file time is what says newer.
func TestMemoryImportKeepsTheOrderOfMovedNotesOfOneSecond1094(t *testing.T) {
	el, p := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"}, map[string]string{
		"memories/n1.md": b5Note("n1", "One", "w", "s1", "first"),
		"memories/n2.md": b5Note("n2", "Two", "w", "s2", "second"),
	}, nil)
	h := b5ImportHost(t, "merge", map[string]Decision{"agent:w": {Action: ItemActionMerge, TargetID: "here-w"}},
		b5Targets{"agent:w": "here-w"}, UndoAutomatic)
	room := b5AgentRoom(t, b5AgentHome(h, "here-w"))
	b5WriteFile(t, room, "memories/own.md", b5Note("own", "Own", "here-w", "", "was here first"))
	ownAt := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	require.NoError(t, os.Chtimes(filepath.Join(room, "memories", "own.md"), ownAt, ownAt))

	payload := timedPayload1094{b5Payload: p, at: time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)}
	_, it, _ := b5PlanMemory(t, h, el, p, false)
	it.OwnerTarget = "here-w"
	require.NoError(t, memoryKind{}.Write(context.Background(), h, &it, payload))

	modTime := func(name string) time.Time {
		fi, err := os.Stat(filepath.Join(room, "memories", name))
		require.NoError(t, err)
		return fi.ModTime()
	}
	require.True(t, modTime("n2.md").Before(ownAt), "added notes stay older than the agent's own")
	require.True(t, modTime("n1.md").Before(modTime("n2.md")), "the later file name is the newer one: n1=%s n2=%s",
		modTime("n1.md"), modTime("n2.md"))
}
