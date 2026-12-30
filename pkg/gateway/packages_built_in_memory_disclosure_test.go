package gateway

import (
	"fmt"
	"regexp"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/stretchr/testify/require"
)

// FR-21/22, row 27. Two built-ins with different note counts distinguish a
// per-agent disclosure from one aggregate line or a constant count.
func TestBuiltInMemoryPreviewAndResultNameCountsTrustAndNoOverwrites(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			dest := newExportMemoryServer(t)
			builtInSeedAgent(t, dest, builtInMiaID)
			builtInSeedAgent(t, dest, builtInJimID)
			input := []struct {
				id, name, ref string
				notes         []exportMemoryFact
			}{
				{builtInMiaID, "Mia", builtInMiaRef, []exportMemoryFact{builtInFirst, builtInSecond}},
				{builtInJimID, "Jim", builtInJimRef, []exportMemoryFact{builtInFirst}},
			}
			elements := make([]b8BundleElement, 0, len(input))
			for _, a := range input {
				elements = append(elements, builtInMemoryElement(a.id, "Memory of "+a.name, a.notes...))
			}
			upload := builtInUpload(t, dest, builtInBundle(t, 4, elements...))
			p := builtInReplan(t, dest, upload.StagingId, mode)
			for _, a := range input {
				row := b8Row(t, p.Items, a.ref)
				builtInRequireNoOverwrite(t, row, a.name)
				require.NotNil(t, row.Counts, "preview identifies the per-agent count")
				require.Equal(t, len(a.notes), (*row.Counts)["notes"])
				builtInRequireLine(t, builtInPreviewLines(p), "before Import, name this agent, the count, and the trust instruction together",
					regexp.MustCompile(`\b`+regexp.QuoteMeta(a.name)+`\b`),
					regexp.MustCompile(fmt.Sprintf(`\b%d notes?\b`, len(a.notes))),
					regexp.MustCompile(`(?i)\b(add\w*|import\w*)\b`),
					regexp.MustCompile(`(?i)\b(only|trusted)\b.*\b(files?|trust\w*)\b|\btrust\w*\b.*\bfiles?\b`))
				builtInRequireNotes(t, builtInRoom(dest, a.id))
			}
			result := builtInApply(t, dest, p, mode, nil)
			require.Empty(t, result.Created, "built-in memory creates no agent")
			for _, a := range input {
				builtInRequireNoOverwrite(t, b8Row(t, result.Items, a.ref), a.name)
				room := builtInRoom(dest, a.id)
				builtInRequireNotes(t, room, a.notes...)
				for _, note := range a.notes {
					stored, err := memrooms.ReadMemoryFile(room.MemoriesDir, note.id)
					require.NoError(t, err)
					require.Equal(t, "imported", stored.Frontmatter.Author, "do not make imported data look like the built-in agent authored it")
				}
			}
		})
	}
}

func builtInRequireNoOverwrite(t *testing.T, item gen.PackageItemRow, displayName string) {
	t.Helper()
	require.Equal(t, "agent_memory", item.Kind)
	require.Equal(t, "Memory of "+displayName, item.Name)
	if item.OverwriteCount != nil {
		require.Zero(t, *item.OverwriteCount, "memory does not contribute overwritten files")
	}
	if item.Overwrites != nil {
		require.Empty(t, *item.Overwrites, "nothing was written over by this memory item")
	}
}
