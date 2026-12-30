package gateway

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

const memorySummaryLimit = 65_536

var memorySummarySizeReason = regexp.MustCompile(`(?i)\b(too (large|long|big)|64\s*ki?b|65[,. ]?536|size limit|over the limit)\b`)

// FR-16/22: a summary at the 64 KiB limit travels; one byte over is named and left out.
func TestMemoryBackupSummarySizeLimitLeavesOnlyOversizedSummaryOut(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	builtInSeedAgent(t, s, builtInJimID, builtInSecond)
	const id, label = "summary-size-workspace", "Summary Boundary Observatory"
	room := seedMemoryBackupWorkspace(t, s, id, label)
	atLimit := strings.Repeat("m", memorySummaryLimit)
	overLimit := strings.Repeat("j", memorySummaryLimit+1)
	seedMemoryBackupSummary(t, room, "mia", atLimit)
	seedMemoryBackupSummary(t, room, "jim", overLimit)
	held := memoryBackupHeldReview(t, s, s.review(t, exportMemoryEverything()))
	var oversize []string
	for _, row := range held.LeftOut {
		if row.Reason == "summary_too_large" {
			oversize = append(oversize, exportMemoryLeftOutText(row.Message, row.Items))
		}
	}
	require.Len(t, oversize, 1, "exactly one summary exceeds the size limit")
	builtInRequireLine(t, oversize, "Download names Jim's summary and its size reason",
		regexp.MustCompile(`\bJim\b`), memorySummarySizeReason)
	m, files := builtInInspectDownload(t, s.download(t, held))
	require.Equal(t, 4, m.FormatVersion)
	require.True(t, atLimit == string(files[memoryBackupSummaryPath(id, "mia")]), "the summary at exactly 65536 bytes travels unchanged")
	require.NotContains(t, files, memoryBackupSummaryPath(id, "jim"))
	require.Contains(t, files, exportMemoryArchiveNote("agent", "jim", builtInSecond), "Jim's separately stored note still travels")
	require.Contains(t, files, "omnipus/workspaces/"+id+"/workspace.json")
}

// FR-5/21: omitted summaries in a shared room are attributed to the agent, not the workspace or a raw id.
func TestMemoryBackupNamesOwnAndBuiltInOwnersOfOmittedSummaries(t *testing.T) {
	s := newExportMemoryServer(t)
	const id, label = "summary-name-workspace", "Summary Name Observatory"
	const writer = "Cedar Observatory Writer"
	const jimSummary = "Jim remembered the yellow lantern.\n"
	room := seedMemoryBackupWorkspace(t, s, id, label)
	s.seedAgent(t, specSourceID, writer, "")
	require.NoError(t, workspace.SaveRecord(s.api.homePath, workspace.Workspace{
		ID: id, Name: label, Status: "active", CoreTeam: []string{specSourceID},
	}))
	builtInSeedAgent(t, s, builtInMiaID)
	builtInSeedAgent(t, s, builtInJimID)
	seedMemoryBackupSummary(t, room, specSourceID, strings.Repeat("w", memorySummaryLimit+1))
	seedMemoryBackupSummary(t, room, builtInMiaID, strings.Repeat("m", memorySummaryLimit+1))
	seedMemoryBackupSummary(t, room, builtInJimID, jimSummary)

	held := memoryBackupHeldReview(t, s, s.review(t, exportMemoryEverything()))
	var sizeLines []string
	for _, row := range held.LeftOut {
		if row.Reason == "summary_too_large" {
			sizeLines = append(sizeLines, exportMemoryLeftOutText(row.Message, row.Items))
		}
	}
	builtInRequireLine(t, sizeLines, "the own agent's omitted summary names the agent", regexp.MustCompile(regexp.QuoteMeta(writer)), memorySummarySizeReason)
	builtInRequireLine(t, sizeLines, "the built-in agent's omitted summary uses her fixed name", regexp.MustCompile(`\bMia\b`), memorySummarySizeReason)
	require.NotContains(t, strings.Join(sizeLines, "\n"), "Jim", "the healthy summary is not listed as left out")
	_, files := builtInInspectDownload(t, s.download(t, held))
	require.NotContains(t, files, memoryBackupSummaryPath(id, specSourceID))
	require.NotContains(t, files, memoryBackupSummaryPath(id, builtInMiaID))
	require.Equal(t, jimSummary, string(files[memoryBackupSummaryPath(id, builtInJimID)]))
	require.Contains(t, string(files[agentRecordPath(specSourceID)]), writer, "the own agent remains in the backup")
}

// FR-19/22: restoring an oversized summary omits only that summary, not the workspace or valid notes.
func TestMemoryRestoreSummarySizeLimitDisclosedBeforeAndAfterApply(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			s := newExportMemoryServer(t)
			builtInSeedAgent(t, s, builtInMiaID)
			builtInSeedAgent(t, s, builtInJimID)
			const sourceID, targetID, name = "source-summary-boundary", "target-summary-boundary", "Summary Boundary Observatory"
			room := seedMemoryBackupWorkspace(t, s, targetID, name)
			atLimit := strings.Repeat("m", memorySummaryLimit)
			overLimit := strings.Repeat("j", memorySummaryLimit+1)
			summaries := memoryRestoreSummaryElement(sourceID, "Shared memory", "mia", "jim")
			summaries.Files[memoryBackupSummaryPath(sourceID, "mia")] = []byte(atLimit)
			summaries.Files[memoryBackupSummaryPath(sourceID, "jim")] = []byte(overLimit)
			archive := builtInBundle(t, 4, b8WorkspaceElement(t, sourceID, name, nil), summaries,
				builtInMemoryElement("jim", "Memory of Jim", builtInSecond))
			upload := builtInUpload(t, s, archive)
			preview := builtInReplan(t, s, upload.StagingId, mode)
			jim := regexp.MustCompile(`\bJim\b`)
			var previewSizeWarnings []string
			for _, row := range preview.Warnings {
				if row.Code == "memory_summary_too_long" {
					previewSizeWarnings = append(previewSizeWarnings, exportMemoryLeftOutText(row.Message, row.Items))
				}
			}
			builtInRequireLine(t, previewSizeWarnings, "Preview names the oversized Jim summary and why it is left out", jim, memorySummarySizeReason)
			result := builtInApply(t, s, preview, mode, nil)
			var resultSizeWarnings []string
			for _, row := range result.Warnings {
				if row.Code == "memory_summary_too_long" {
					resultSizeWarnings = append(resultSizeWarnings, exportMemoryLeftOutText(row.Message, row.Items))
				}
			}
			builtInRequireLine(t, resultSizeWarnings, "Result names the oversized Jim summary and why it was left out", jim, memorySummarySizeReason)
			miaPath := filepath.Join(room.Root, "carry-forward", "mia.md")
			require.True(t, atLimit == string(fileBytes(t, miaPath)), "the 65536-byte summary is restored in the real target")
			_, err := os.Stat(filepath.Join(room.Root, "carry-forward", "jim.md"))
			require.ErrorIs(t, err, os.ErrNotExist, "the 65537-byte summary was left out")
			builtInRequireNotes(t, memrooms.ResolveAgentPrivateRoom(filepath.Join(s.api.homePath, "agents", "jim")), builtInSecond)
		})
	}
}
