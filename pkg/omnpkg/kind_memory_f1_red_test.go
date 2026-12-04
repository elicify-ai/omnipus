package omnpkg

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// GUARD, not RED: CA ruling 76 (spec-b5-memory.md B5-RM-02) says a person's
// plain parent file wins without silently dropping the blocked retrospective.
// This case may already pass. Two evidence-only test-observation stand-ins
// zero the observed kept count or drop the warning item; assertions stay exact.
// Real memoryKind Plan/Write/Result, filesystem and receipts are under test;
// only the existing B5 Host process edge is a fixture. No warning prose pinned.
func TestB5F1MergePlainParentIsKeptAndReported(t *testing.T) {
	const parent = "retros/2026-01-02"
	const blocked = parent + "/s1_retro.md"
	const added = "memories/n1.md"
	const personBytes = "PERSON PLAIN FILE — do not replace this with a folder\n"

	h := b5ImportHost(t, "merge",
		map[string]Decision{"agent:w": {Action: ItemActionMerge, TargetID: "here-w"}},
		b5Targets{"agent:w": "here-w"}, UndoAutomatic)
	room := b5AgentRoom(t, b5AgentHome(h, "here-w"))
	require.Equal(t, b5TargetRoom(h, "here-w"), room, "fixture: seed the registered target, never a nested .omnipus")
	b5WriteFile(t, room, parent, personBytes)
	parentPath := filepath.Join(room, filepath.FromSlash(parent))
	before, err := os.Lstat(parentPath)
	require.NoError(t, err)
	require.True(t, before.Mode().IsRegular(), "F1 positive control: the obstruction is an actual plain file, not a directory or link")
	seeded, err := os.ReadFile(parentPath)
	require.NoError(t, err)
	require.Equal(t, personBytes, string(seeded))
	require.Equal(t, []string{parent}, b5RoomRel(t, room), "fixture: no imported note already exists")

	el, payload := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: "w"},
		map[string]string{added: b5Note("n1", "One", "w", "s1", "BUNDLE NOTE BODY\n")},
		map[string]string{blocked: "# Retrospective\nBUNDLE RETRO BODY\n"})
	require.Len(t, el.Files, 2, "fixture: both the blocked retrospective and addable note travel")

	preview, _, _ := b5PlanMemory(t, h, el, payload, true)
	require.Len(t, preview.Rows, 1, "B5-13: one owned memory preview row")
	require.Equal(t, RowActionMerge, preview.Rows[0].Action)
	require.Equal(t, "agent:w", preview.Rows[0].Owner)
	require.Equal(t, 1, preview.Rows[0].Counts["kept_yours"], "F1 preview: blocked retrospective is counted, not silently discarded")
	require.Contains(t, strings.Join(preview.Rows[0].Details, "\n"), "Kept as they are here: 1",
		"F1 preview: the person is told one file will be kept")
	afterPreview, err := os.ReadFile(parentPath)
	require.NoError(t, err)
	require.Equal(t, personBytes, string(afterPreview), "Plan is read-only")
	require.Equal(t, []string{parent}, b5RoomRel(t, room), "preview adds no live files")

	_, item, _ := b5PlanMemory(t, h, el, payload, false)
	item.OwnerTarget = "here-w"
	kind := memoryKind{}
	require.NoError(t, kind.Write(context.Background(), h, &item, payload), "F1: parent obstruction is kept, not a step failure")
	require.Equal(t, ItemStateWritten, item.State, "B5-14: the unobstructed note was added")
	after, err := os.Lstat(parentPath)
	require.NoError(t, err)
	require.True(t, after.Mode().IsRegular(), "F1: the person's plain file never becomes a date folder")
	kept, err := os.ReadFile(parentPath)
	require.NoError(t, err)
	require.Equal(t, personBytes, string(kept), "F1/B5-RM-02: the person's entire file stays byte-for-byte unchanged")
	note, err := os.ReadFile(filepath.Join(room, filepath.FromSlash(added)))
	require.NoError(t, err, "F1: an obstruction does not drop the separate addable note")
	require.Equal(t, b5ImportedNote("n1", "One", "here-w", "BUNDLE NOTE BODY\n"), string(note),
		"B5-15: note added with only author and born_in rewritten")
	require.ElementsMatch(t, []string{parent, added}, b5RoomRel(t, room), "no blocked retrospective, replacement folder or temporary file remains")

	row, warnings := b5ResultOf(t, kind, h, item)
	require.Equal(t, 1, row.Counts["kept_yours"], "F1 result: blocked retrospective must count as kept_yours")
	require.Equal(t, map[string]int{"notes": 1, "retrospectives": 0, "summaries": 0, "kept_yours": 1}, row.Counts,
		"B5-17/ruling 67: count actual writes and this one kept room path")
	require.Len(t, warnings, 1, "F1/ruling 76: only the existing warning, no new warning code")
	warning := b5WarningOf(t, warnings, "memory_kept_yours")
	require.Equal(t, "memory_kept_yours", warning.Code, "F1 uses the existing warning code")
	require.Equal(t, []string{blocked}, warning.Items, "F1 result: exact blocked room path is reported, not silently discarded")
	// Message wording deliberately not asserted: singular text awaits voice review.

	done, err := h.Run().Receipts(&item).Completed()
	require.NoError(t, err)
	require.Equal(t, []string{added}, done, "B5-14/ruling 74: receipt contains only the added room-relative path, never a bundle path")
}
