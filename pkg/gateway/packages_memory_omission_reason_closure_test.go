package gateway

import (
	"os"
	"path/filepath"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// FR-22: the same exclusion is classified using the folder's condition
// when each backup is prepared, not the condition in an earlier catalog.
func TestMemoryBackupPlanReasonUsesCurrentFolderReadability(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	builtInSeedAgent(t, s, builtInJimID, builtInSecond)
	room := builtInRoom(s, builtInMiaID)
	reviewWriteFile(t, room.MemoriesDir, "This path temporarily holds a file.\n")
	catalog, _ := s.catalog(t)
	builtInCatalogMemory(t, catalog, builtInMiaID, "Memory of Mia", false)
	excluded := exportMemoryUnavailable(catalog, "agent_memory")
	require.NotNil(t, excluded)
	require.Equal(t, []gen.PackageElementRef{{Type: "agent_memory", Id: "agent:mia"}}, *excluded,
		"the exclusion comes from the unreadable catalog row, not a person's choice")

	req := exportMemoryEverything()
	req.Exclude = excluded
	miaPath := exportMemoryArchiveNote("agent", builtInMiaID, builtInFirst)
	jimPath := exportMemoryArchiveNote("agent", builtInJimID, builtInSecond)
	jimBytes := fileBytes(t, filepath.Join(builtInRoom(s, builtInJimID).MemoriesDir, builtInSecond.id+".md"))
	const neutral = "Not included in this file."
	checkPlan := func(wantReason string) string {
		t.Helper()
		plan := memoryBackupHeldReview(t, s, s.review(t, req))
		var reasons, messages []string
		for _, row := range plan.LeftOut {
			if row.Ref != nil && *row.Ref == builtInMiaRef {
				require.Equal(t, "agent_memory", row.Type)
				require.Contains(t, exportMemoryLeftOutText(row.Message, row.Items), "Memory of Mia")
				reasons = append(reasons, row.Reason)
				messages = append(messages, row.Message)
			}
		}
		require.Equal(t, []string{wantReason}, reasons, "one named omission with the reason at backup time")
		_, files := builtInInspectDownload(t, s.download(t, plan))
		require.NotContains(t, files, miaPath)
		require.Equal(t, jimBytes, files[jimPath], "the unaffected agent's notes are still in the backup")
		return messages[0]
	}

	blocked := checkPlan("not_carried")
	assert.Regexp(t, memoryBackupReadReason, blocked, "the omitted folder's read failure is explained")
	assert.NotEqual(t, neutral, blocked)

	require.NoError(t, os.Rename(room.MemoriesDir, room.MemoriesDir+".blocked"))
	recovered := seedExportMemoryNote(t, room, builtInMiaID, builtInFirst)
	_, withoutExclusion := builtInInspectDownload(t, s.download(t, s.review(t, exportMemoryEverything())))
	require.Equal(t, recovered, withoutExclusion[miaPath], "the repaired folder is readable; the request still carries its old exclusion")
	assert.Equal(t, neutral, checkPlan("excluded_by_user"), "an earlier unreadable catalog row does not change the new plan")
}
