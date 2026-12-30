package gateway

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var closureSummaryLimit = regexp.MustCompile(`(?i)\b(?:64\s*ki?b|65[,. ]?536\s+bytes)\b`)

// FR-21 and repair 2: the summary limit applies even above the separate 1 MiB note limit.
func TestMemoryBackupDownloadNamesSummaryAboveNoteLimit(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	const ws, workspaceName, writer = "summary-observatory", "Summary Observatory", "Observatory Writer"
	room := seedMemoryBackupWorkspace(t, s, ws, workspaceName)
	s.seedAgent(t, specSourceID, writer, "")
	seedMemoryBackupSummary(t, room, builtInMiaID, strings.Repeat("m", 1_048_577))

	held := memoryBackupHeldReview(t, s, s.review(t, exportMemoryEverything()))
	var omittedSummaries []string
	for _, row := range held.LeftOut {
		if row.Reason == "summary_too_large" {
			omittedSummaries = append(omittedSummaries, exportMemoryLeftOutText(row.Message, row.Items))
		}
	}
	require.Len(t, omittedSummaries, 1, "Download must classify the one large memory as a summary, not an oversized note")
	memoryClosureRequireSummarySize(t, omittedSummaries, "Download")
	_, files := builtInInspectDownload(t, s.download(t, held))
	require.NotContains(t, files, memoryBackupSummaryPath(ws, builtInMiaID))
	require.Contains(t, string(files[agentRecordPath(specSourceID)]), writer, "the healthy agent travels in the same backup")
}

func TestMemoryRestoreSummaryAboveNoteLimitOnlyOmitsTheSummary(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	builtInSeedAgent(t, s, builtInJimID)
	const source, target, label, writer = "summary-source", "summary-target", "Summary Observatory", "Observatory Writer"
	const healthySummary = "The observation was made at dawn.\n"
	room := seedMemoryBackupWorkspace(t, s, target, label)
	summaries := memoryRestoreSummaryElement(source, "Shared memory", builtInMiaID, builtInJimID)
	summaries.Files[memoryBackupSummaryPath(source, builtInMiaID)] = []byte(strings.Repeat("m", 1_048_577))
	summaries.Files[memoryBackupSummaryPath(source, builtInJimID)] = []byte(healthySummary)
	archive := builtInBundle(t, 4, builtInOwnAgentElement(t, specSourceID, writer),
		b8WorkspaceElement(t, source, label, []string{specSourceID}), summaries)

	upload := builtInUpload(t, s, archive)
	preview := builtInReplan(t, s, upload.StagingId, "merge")
	var previewWarnings []string
	for _, row := range preview.Warnings {
		if row.Code == "memory_summary_too_long" {
			previewWarnings = append(previewWarnings, exportMemoryLeftOutText(row.Message, row.Items))
		}
	}
	require.Len(t, previewWarnings, 1, "Preview reports exactly one oversized summary")
	memoryClosureRequireSummarySize(t, previewWarnings, "Preview")

	result := builtInApply(t, s, preview, "merge", nil)
	var resultWarnings []string
	for _, row := range result.Warnings {
		if row.Code == "memory_summary_too_long" {
			resultWarnings = append(resultWarnings, exportMemoryLeftOutText(row.Message, row.Items))
		}
	}
	require.Len(t, resultWarnings, 1, "the import response reports exactly one named omission, not just the log")
	memoryClosureRequireSummarySize(t, resultWarnings, "Result")
	importedExportMemoryAgent(t, result, writer)
	require.Equal(t, healthySummary, string(fileBytes(t, filepath.Join(room.Root, "carry-forward", builtInJimID+".md"))))
	_, err := os.Stat(filepath.Join(room.Root, "carry-forward", builtInMiaID+".md"))
	require.ErrorIs(t, err, os.ErrNotExist, "the oversized summary alone is absent")
}

func TestMemoryRestoreOversizedNoteStillRefusedWithHealthyAgentInBundle(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	fact := exportMemoryFact{id: "large-note", body: strings.Repeat("n", 1_048_577)}
	archive := builtInBundle(t, 4, builtInOwnAgentElement(t, specSourceID, "Observatory Writer"),
		builtInMemoryElement(builtInMiaID, "Memory of Mia", fact))
	memoryClosureRequireOversizedNoteRefused(t, s, archive, fact.id+".md")
}

func memoryClosureRequireOversizedNoteRefused(t *testing.T, s exportMemoryServer, archive []byte, name string) {
	t.Helper()
	refusal := requirePackageStatus(t, builtInPostUpload(t, s, archive), http.StatusRequestEntityTooLarge, "package_too_large")
	require.Contains(t, refusal.Error, name, "the refusal names the offending note")
	require.Regexp(t, `(?i)\b(?:1\s*mi?b|1[,. ]?048[,. ]?576\s+bytes)\b`, refusal.Error)
	require.Contains(t, refusal.Error, "limit for one note", "the refusal is not about the whole archive")
}

func memoryClosureRequireSummarySize(t *testing.T, lines []string, step string) {
	t.Helper()
	builtInRequireLine(t, lines, step+" names the agent and the summary's own limit",
		regexp.MustCompile(`\bMia\b`), regexp.MustCompile(`(?i)\bsummar(?:y|ies)\b`), closureSummaryLimit)
	require.NotContains(t, strings.Join(lines, "\n"), "Jim", "a healthy summary is not named as omitted")
}
