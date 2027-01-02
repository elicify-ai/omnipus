package gateway

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	memindex "github.com/elicify-ai/omnipus/pkg/memrooms/index"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// FR-19 and repair 4: moving imported dates below a local date must preserve the source order.
func TestMemoryRestorePreservesDateOrderBelowOlderLocalNote(t *testing.T) {
	source := newExportMemoryServer(t)
	t.Setenv("OMNIPUS_HOME", t.TempDir()) // isolate the target's bootstrap from the source
	dest := newExportMemoryServer(t)
	newer := exportMemoryFact{id: "alpha-observation", body: "Observatory: newest source note.\n"}
	older := exportMemoryFact{id: "zulu-observation", body: "Observatory: older source note.\n"}
	local := exportMemoryFact{id: "local-observation", body: "Observatory: kept local note.\n"}
	builtInSeedAgent(t, source, builtInMiaID, newer, older)
	builtInSeedAgent(t, dest, builtInMiaID, local)
	for _, s := range []exportMemoryServer{source, dest} {
		// With the derived index unavailable, the real recall tool orders by date,
		// not relevance. A regular parent file prevents index creation even as root.
		room := builtInRoom(s, builtInMiaID)
		reviewWriteFile(t, filepath.Join(room.Root, filepath.Dir(memindex.IndexSubdir)), "Derived index unavailable.\n")
	}

	day := time.Date(2024, 6, 12, 0, 0, 0, 0, time.UTC)
	memoryClosureNoteTime(t, source, older, day.Add(time.Second))
	memoryClosureNoteTime(t, source, newer, day.Add(2*time.Second))
	memoryClosureNoteTime(t, dest, local, day)
	sourceDates, sourceRecall := memoryClosureRecall(t, source)
	require.Equal(t, []string{newer.body, older.body}, sourceDates, "source recall proves that dates oppose filename order")
	requireMemoryRestorePromptOrder(t, sourceRecall, newer, older)
	requireMemoryRestorePromptOrder(t, memoryRestorePrompt(t, source, builtInMiaID, "Mia"), newer, older)

	// Default agent homes resolve through the process environment. Pin the
	// source while reading its backup, then switch to the restore target.
	t.Setenv("OMNIPUS_HOME", source.api.homePath)
	archive := source.download(t, source.review(t, exportMemoryEverything()))
	_, files := builtInInspectDownload(t, archive)
	wantMemory := make(map[string][]byte, 2)
	for _, fact := range []exportMemoryFact{newer, older} {
		wantMemory[exportMemoryArchiveNote("agent", builtInMiaID, fact)] =
			fileBytes(t, filepath.Join(builtInRoom(source, builtInMiaID).MemoriesDir, fact.id+".md"))
	}
	require.Equal(t, wantMemory, exportMemoryArchiveFiles(files), "both source notes must be in the actual backup")

	t.Setenv("OMNIPUS_HOME", dest.api.homePath)
	upload := builtInUpload(t, dest, archive)
	builtInApply(t, dest, builtInReplan(t, dest, upload.StagingId, "merge"), "merge", nil)
	builtInRequireNotes(t, builtInRoom(dest, builtInMiaID), newer, older, local)
	destDates, destRecall := memoryClosureRecall(t, dest)
	assert.Equal(t, []string{local.body, newer.body, older.body}, destDates,
		"recall keeps the local note first without reversing the two restored notes")
	requireMemoryRestorePromptOrder(t, destRecall, local, newer, older)
	requireMemoryRestorePromptOrder(t, memoryRestorePrompt(t, dest, builtInMiaID, "Mia"), local, newer, older)
}

func memoryClosureNoteTime(t *testing.T, s exportMemoryServer, fact exportMemoryFact, stamp time.Time) {
	t.Helper()
	path := filepath.Join(builtInRoom(s, builtInMiaID).MemoriesDir, fact.id+".md")
	require.NoError(t, os.Chtimes(path, stamp, stamp))
}

func memoryClosureRecall(t *testing.T, s exportMemoryServer) ([]string, string) {
	t.Helper()
	store := agent.NewMemoryStore(filepath.Join(s.api.homePath, "agents", builtInMiaID), s.api.homePath)
	defer store.Close()
	store.SetAgentID(builtInMiaID)
	adapter := agent.NewMemoryStoreAdapter(store)
	entries, err := adapter.SearchEntriesInRoom("", 10, "private", "")
	require.NoError(t, err)
	bodies := make([]string, 0, len(entries))
	for _, entry := range entries {
		bodies = append(bodies, entry.Content)
	}
	result := tools.NewRecallMemoryTool(adapter).Execute(packageCtx(t), map[string]any{"query": "Observatory", "room": "private"})
	require.False(t, result.IsError, "the actual recall tool can read the notes: %s", result.ForLLM)
	return bodies, result.ForLLM
}
