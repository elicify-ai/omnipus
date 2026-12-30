package omnpkg

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// FR-19: a note edited after Undo's check survives removal with its new contents.
func TestMemoryRestoreUndoKeepsTheMiaNoteChangedAtMark(t *testing.T) {
	ctx := context.Background()
	const owner, target = "agent:mia", "mia"
	const first, middle, last = "memories/a-first.md", "memories/m-middle.md", "memories/z-last.md"
	rels := []string{first, middle, last}
	h := b5ImportHost(t, "merge", map[string]Decision{owner: {Action: ItemActionMerge, TargetID: target}}, b5Targets{owner: target}, UndoPerson)
	el, payload := b5BundleMemoryElement(ElementRef{Type: ElementTypeAgent, ID: target}, map[string]string{
		first:  b5Note("a-first", "First", "mia", "", "First observation."),
		middle: b5Note("m-middle", "Middle", "mia", "", "Middle observation."),
		last:   b5Note("z-last", "Last", "mia", "", "Last observation."),
	}, nil)
	_, item, _ := b5PlanMemory(t, h, el, payload, false)
	item.OwnerTarget, item.Action = target, ItemActionMerge
	k := memoryKind{}
	require.NoError(t, k.Write(ctx, h, &item, payload))
	room := b5TargetRoom(h, target)
	want := make(map[string][]byte, len(rels))
	for _, rel := range rels {
		raw, err := os.ReadFile(filepath.Join(room, filepath.FromSlash(rel)))
		require.NoError(t, err, "%s exists after the import", rel)
		want[rel] = raw
	}
	changed, _, approved, err := k.Changed(ctx, h, item)
	require.NoError(t, err)
	require.False(t, changed)
	require.Len(t, approved, len(rels), "the person originally approved all three notes")
	marks := UndoMarks{}
	edited := false
	h.run.Guard = &UndoGuard{Approved: approved, Marks: marks, Mark: func(ends map[string]string) error {
		for part, end := range ends {
			require.Contains(t, approved, part)
			require.Equal(t, UndoEndAbsent, end)
			marks[part] = append(marks[part], end)
		}
		if !edited {
			for _, rel := range rels {
				path := filepath.Join(room, filepath.FromSlash(rel))
				raw, readErr := os.ReadFile(path)
				require.NoError(t, readErr, "%s is still present before the first removal", rel)
				require.Equal(t, want[rel], raw)
			}
			want[last] = []byte(b5Note("z-last", "Last", "mia", "", "A correction saved during Undo."))
			if writeErr := os.WriteFile(filepath.Join(room, filepath.FromSlash(last)), want[last], 0o600); writeErr != nil {
				return writeErr
			}
			edited = true
		}
		return nil
	}}
	err = k.Undo(ctx, h, item)
	require.True(t, edited, "the existing Mark seam runs before removal")
	assert.ErrorIs(t, err, ErrChangedSinceApproval)
	var part *PartChangedError
	if assert.ErrorAs(t, err, &part) {
		assert.True(t, strings.HasSuffix(part.Part, "/"+last), "name the changed note: %s", part.Part)
	}
	raw, err := os.ReadFile(filepath.Join(room, filepath.FromSlash(last)))
	if assert.NoError(t, err, "keep the note edited during Undo") {
		assert.Equal(t, want[last], raw, "the edit made during Undo stays byte-for-byte")
	}
}
