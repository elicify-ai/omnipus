package gateway

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// FR-20 and repair 5: in a memory-only file, the two owners can be left out for different reasons.
func TestMemoryOnlyAddAsNewRefusalRepeatsBothPreviewReasons(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInJimID)
	archive := builtInBundle(t, 4,
		builtInMemoryElement(builtInJimID, "Memory of Jim", builtInSecond),
		builtInMemoryElement(builtInMiaID, "Memory of Mia", builtInFirst))
	preview := builtInUpload(t, s, archive)
	require.Empty(t, preview.WillAdd, "Add as new cannot add either memory")
	var omission = map[string]string{}
	for _, warning := range preview.Warnings {
		switch warning.Code {
		case "builtin_memory_not_in_new", "builtin_memory_agent_missing":
			require.NotContains(t, omission, warning.Code)
			omission[warning.Code] = warning.Message
		}
	}
	const modeReason, missingReason = "builtin_memory_not_in_new", "builtin_memory_agent_missing"
	require.Len(t, omission, 2, "Preview explains the two distinct reasons")
	require.Regexp(t, `(?i)\bMemory of Jim\b.*\bAdd as new\b.*\b(?:Choose|Use) Replace or Merge\b`, omission[modeReason])
	require.Regexp(t, `\bMemory of Mia\b.*\bMia (?:is not|isn['’]t) on this install\b`, omission[missingReason])

	got := builtInPostApply(t, s, preview, "new", nil)
	refusal := requirePackageStatus(t, got, http.StatusUnprocessableEntity, "no_supported_element")
	require.Contains(t, refusal.Error, omission[missingReason], "switching modes would still leave out the missing agent")
	require.Contains(t, refusal.Error, omission[modeReason], "the refusal repeats how the present agent's memory can be restored")
	require.Equal(t, "staging", string(builtInState(t, s, preview.StagingId).State))
	require.NoDirExists(t, builtInRoom(s, builtInJimID).MemoriesDir)
	require.NoDirExists(t, builtInRoom(s, builtInMiaID).MemoriesDir)
}
