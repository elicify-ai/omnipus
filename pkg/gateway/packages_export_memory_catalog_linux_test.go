//go:build linux

package gateway

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/stretchr/testify/require"
)

// FR-1, row 13: listing a populated room uses file metadata, not content.
// A positive control proves every note is watched; no stopwatch or mocked reader.
func TestExportMemoryCatalog_NoNoteContentOpens(t *testing.T) {
	s := newExportMemoryServer(t)
	home := s.seedAgent(t, specSourceID, "Metadata-only writer", "")
	wsID := createWorkspaceViaAPI(t, s.api, "Metadata-only workspace", "")
	owners := []struct {
		ref, label string
		room       memrooms.Room
		facts      []exportMemoryFact
	}{
		{"agent:" + specSourceID, "Agent memory", memrooms.ResolveAgentPrivateRoom(home), []exportMemoryFact{exportMemoryFactOne, exportMemoryFactTwo}},
		{"workspace:" + wsID, "Shared memory", memrooms.ResolveWorkspaceSharedRoom(s.api.homePath, wsID), []exportMemoryFact{exportMemorySharedFact}},
	}
	sizes := make(map[string]int64)
	var paths []string
	for _, owner := range owners {
		for _, fact := range owner.facts {
			raw := seedExportMemoryNote(t, owner.room, specSourceID, fact)
			sizes[owner.ref] += int64(len(raw))
			paths = append(paths, filepath.Join(owner.room.MemoriesDir, fact.id+".md"))
		}
	}
	watch := newOpenWatch(t, paths)
	for _, path := range paths {
		_, err := os.ReadFile(path)
		require.NoError(t, err)
		watch.requireProbeSeen(t, "each actual note-body open must be visible to the instrument")
	}

	catalog, _ := s.catalog(t)
	watch.requireNoOpens(t, "GET catalog may list or stat notes but must not open a private or shared note body")
	for _, owner := range owners {
		t.Run(owner.label, func(t *testing.T) {
			expectExportMemoryRow(t, catalog, owner.ref, owner.label, true)
			for _, row := range catalog.Items {
				if row.Ref == "agent_memory:"+owner.ref {
					require.NotNil(t, row.Bytes, "the list uses metadata to calculate size")
					require.Equal(t, sizes[owner.ref], *row.Bytes, "catalog size is the exact sum of that room's note files")
				}
			}
		})
	}
}
