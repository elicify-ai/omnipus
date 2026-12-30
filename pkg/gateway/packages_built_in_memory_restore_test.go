package gateway

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

var (
	builtInMiaLabel  = regexp.MustCompile(`\bMemory of Mia\b`)
	builtInNewMode   = regexp.MustCompile(`(?i)\b(add as new|new mode|replace or merge|only (with|in) (replace|merge))\b`)
	builtInLeftOut   = regexp.MustCompile(`(?i)\b(left out|skip\w*|not (be |been )?(add\w*|import\w*|includ\w*)|nothing (to |will be )(add\w*|import\w*)|only (with|in))\b`)
	builtInMissing   = regexp.MustCompile(`(?i)\b(missing|absent|not (on|in|available|installed|found|present)|isn.t (on|in|available|installed|present)|does not exist)\b`)
	builtInNoChanges = regexp.MustCompile(`(?i)\b(already (here|present|imported|exists?)|no (new |memory )?(notes|files|changes)|nothing (new|to add|was added)|0 (new )?(notes|files))\b`)
)

// FR-16/19, row 18: the archive is produced by the real source server, then
// the same bytes are uploaded to an independent installation. A collision and
// an unrelated pre-existing note make both overwrite and broad undo fail.
func TestBuiltInMemoryRestoreKeepsExistingNotesAndUndoOnlyRemovesAdditions(t *testing.T) {
	source := newExportMemoryServer(t)
	builtInSeedAgent(t, source, builtInMiaID, builtInFirst, builtInSecond)
	sourceRoom := builtInRoom(source, builtInMiaID)
	builtInRequireNotes(t, sourceRoom, builtInFirst, builtInSecond)
	archive := source.download(t, source.review(t, exportMemoryEverything()))
	manifest, files := builtInInspectDownload(t, archive)
	require.Equal(t, 4, manifest.FormatVersion, "a full backup containing Mia's memory is format 4")
	require.NotContains(t, files, agentRecordPath(builtInMiaID), "Mia herself is never in the backup")
	require.Contains(t, files, exportMemoryArchiveNote("agent", builtInMiaID, builtInFirst))
	require.Contains(t, files, exportMemoryArchiveNote("agent", builtInMiaID, builtInSecond))

	dest := newExportMemoryServer(t)
	require.NotEqual(t, source.server.URL, dest.server.URL)
	require.NotEqual(t, source.api.homePath, dest.api.homePath)
	collision := exportMemoryFact{builtInFirst.id, "Cedarwatch: the locally corrected location prevails.\n"}
	builtInSeedAgent(t, dest, builtInMiaID, builtInExisting, collision)
	destRoom := builtInRoom(dest, builtInMiaID)
	builtInRequireNotes(t, destRoom, builtInExisting, collision)
	preExisting := builtInRoomBytes(t, destRoom)
	miaRecord := fileBytes(t, filepath.Join(dest.api.homePath, "entities", "agents", builtInMiaID+".json"))
	// Historical/manual fixtures can contain a name collision. Only ID may choose
	// the destination; the same-name own agent must receive no built-in memory.
	decoyID := specSourceID
	dest.seedAgent(t, decoyID, "Mia", "")
	decoy := builtInRoom(dest, decoyID)
	seedExportMemoryNote(t, decoy, decoyID, builtInExisting)
	decoyBefore := builtInRoomBytes(t, decoy)

	upload := builtInUpload(t, dest, archive)
	p := builtInReplan(t, dest, upload.StagingId, "replace") // Settings Restore starts in Replace.
	builtInRequireNotes(t, destRoom, builtInExisting, collision)
	result := builtInApply(t, dest, p, "replace", nil)
	require.Empty(t, result.Created, "memory does not create an agent")
	builtInRequireNotes(t, destRoom, builtInExisting, collision, builtInSecond)
	for name, raw := range preExisting {
		require.Equal(t, raw, builtInRoomBytes(t, destRoom)[name], "existing note %q stays byte-identical", name)
	}
	require.Equal(t, decoyBefore, builtInRoomBytes(t, decoy), "same-name own agent is not the target")
	require.Equal(t, miaRecord, fileBytes(t, filepath.Join(dest.api.homePath, "entities", "agents", builtInMiaID+".json")))

	undo := builtInUndo(t, dest, upload.StagingId)
	require.Empty(t, undo.KeptItems, "all of this import's unchanged additions can be undone")
	require.Equal(t, "undone", string(builtInState(t, dest, upload.StagingId).State))
	require.Equal(t, preExisting, builtInRoomBytes(t, destRoom), "Undo removes only the note this import added")
	require.Equal(t, decoyBefore, builtInRoomBytes(t, decoy))
	builtInRequireNotes(t, sourceRoom, builtInFirst, builtInSecond)
}

// FR-19, row 19: new staging ID, same bytes. Reusing an already-committed
// staging ID would test request replay, not duplication of a memory import.
func TestBuiltInMemorySecondImportAddsNothingAndSaysSo(t *testing.T) {
	dest := newExportMemoryServer(t)
	builtInSeedAgent(t, dest, builtInMiaID, builtInExisting)
	room := builtInRoom(dest, builtInMiaID)
	archive := builtInBundle(t, 4, builtInMemoryElement(builtInMiaID, "Memory of Mia", builtInFirst, builtInSecond))
	first := builtInUpload(t, dest, archive)
	builtInApply(t, dest, builtInReplan(t, dest, first.StagingId, "merge"), "merge", nil)
	builtInRequireNotes(t, room, builtInExisting, builtInFirst, builtInSecond)
	firstBytes := builtInRoomBytes(t, room)

	second := builtInUpload(t, dest, archive)
	require.NotEqual(t, first.StagingId, second.StagingId, "second import is a fresh upload")
	result := builtInApply(t, dest, builtInReplan(t, dest, second.StagingId, "merge"), "merge", nil)
	require.Equal(t, firstBytes, builtInRoomBytes(t, room), "second import neither writes over nor adds a note")
	builtInRequireLine(t, builtInResultLines(result), "second import must explicitly report the no-op", builtInNoChanges)
	if result.UndoUntil != nil {
		builtInUndo(t, dest, second.StagingId)
		require.Equal(t, firstBytes, builtInRoomBytes(t, room), "second import cannot claim ownership of first import's notes")
	}
}

// FR-19, row 20: changing one Mia note protects the entire Mia memory item,
// not the unrelated Jim item. Contents, not elapsed time, detect the edit.
func TestBuiltInMemoryUndoKeepsAllNotesOfEditedOwnerOnly(t *testing.T) {
	dest := newExportMemoryServer(t)
	builtInSeedAgent(t, dest, builtInMiaID, builtInExisting)
	builtInSeedAgent(t, dest, builtInJimID, builtInExisting)
	mia, jim := builtInRoom(dest, builtInMiaID), builtInRoom(dest, builtInJimID)
	jimBefore := builtInRoomBytes(t, jim)
	archive := builtInBundle(t, 4,
		builtInMemoryElement(builtInMiaID, "Memory of Mia", builtInFirst, builtInSecond),
		builtInMemoryElement(builtInJimID, "Memory of Jim", builtInFirst))
	upload := builtInUpload(t, dest, archive)
	builtInApply(t, dest, builtInReplan(t, dest, upload.StagingId, "merge"), "merge", nil)
	builtInRequireNotes(t, mia, builtInExisting, builtInFirst, builtInSecond)
	builtInRequireNotes(t, jim, builtInExisting, builtInFirst)

	edited, err := memrooms.ReadMemoryFile(mia.MemoriesDir, builtInFirst.id)
	require.NoError(t, err)
	edited.Body = "Cedarwatch: now the lantern is outside.\n"
	require.NoError(t, memrooms.WriteMemoryFile(mia.MemoriesDir, edited))
	miaAfterEdit := builtInRoomBytes(t, mia)
	undo := builtInUndo(t, dest, upload.StagingId)
	require.Equal(t, miaAfterEdit, builtInRoomBytes(t, mia), "keep both Mia's edited note and her untouched sibling note")
	require.Equal(t, jimBefore, builtInRoomBytes(t, jim), "Jim's unchanged imported note is still removed")
	require.Len(t, undo.KeptItems, 1, "only the changed memory item is named")
	require.Equal(t, builtInMiaRef, undo.KeptItems[0].Ref)
	require.Equal(t, "Memory of Mia", undo.KeptItems[0].Name)
	require.Equal(t, "changed_since_import", string(undo.KeptItems[0].Reason))
	require.Equal(t, "partly_undone", string(builtInState(t, dest, upload.StagingId).State))
}

// FR-20, row 21: assert the *first* upload preview before any mode change.
func TestBuiltInMemoryAddAsNewNamesOmissionInFirstPreviewAndResult(t *testing.T) {
	dest := newExportMemoryServer(t)
	builtInSeedAgent(t, dest, builtInMiaID, builtInExisting)
	room := builtInRoom(dest, builtInMiaID)
	before := builtInRoomBytes(t, room)
	ws := createWorkspaceViaAPI(t, dest.api, "New-mode destination", "")
	archive := builtInBundle(t, 4,
		builtInOwnAgentElement(t, specSourceID, "Ordinary writer"),
		builtInMemoryElement(builtInMiaID, "Memory of Mia", builtInFirst))
	p := builtInUpload(t, dest, archive)
	builtInRequireLine(t, builtInPreviewLines(p), "first preview names what New will leave out and why", builtInMiaLabel, builtInNewMode, builtInLeftOut)
	result := builtInApply(t, dest, p, "new", &ws)
	require.Len(t, result.Created, 1, "the own agent still imports")
	require.Equal(t, specSourceID, result.Created[0].SourceId)
	require.Equal(t, "Ordinary writer", result.Created[0].Name)
	builtInRequireLine(t, builtInResultLines(result), "New result names the reason built-in memory was left out", builtInMiaLabel, builtInNewMode, builtInLeftOut)
	require.Equal(t, before, builtInRoomBytes(t, room), "New never touches Mia's notes")
}

func TestBuiltInMemoryOnlyAddAsNewExplainsRefusalWithoutCommit(t *testing.T) {
	dest := newExportMemoryServer(t)
	builtInSeedAgent(t, dest, builtInMiaID, builtInExisting)
	room := builtInRoom(dest, builtInMiaID)
	before := builtInRoomBytes(t, room)
	p := builtInUpload(t, dest, builtInBundle(t, 4, builtInMemoryElement(builtInMiaID, "Memory of Mia", builtInFirst)))
	builtInRequireLine(t, builtInPreviewLines(p), "first preview explains that New leaves the only item out", builtInMiaLabel, builtInNewMode, builtInLeftOut)
	got := builtInPostApply(t, dest, p, "new", nil)
	// FR-20 fixes the outcome and mode name, not a specific new HTTP status/code.
	require.GreaterOrEqual(t, got.Code, http.StatusBadRequest, "memory-only New is not an empty success; body=%s", got.Body)
	require.Less(t, got.Code, http.StatusInternalServerError, "a clear user refusal, not an internal error; body=%s", got.Body)
	er := decodePackageErr(t, got.Body)
	builtInRequireLine(t, []string{er.Error}, "refusal explains the empty Add as new outcome", regexp.MustCompile(`(?i)\bAdd as new\b`), builtInLeftOut)
	require.Equal(t, "staging", string(builtInState(t, dest, p.StagingId).State), "no empty committed import; the person can choose another mode")
	require.Equal(t, before, builtInRoomBytes(t, room))
}

// FR-16/19, row 22: the same actual archive is restored with and without Mia.
// A same-name own agent on the latter target is a negative ID-match control.
func TestBuiltInMemoryMissingTargetLeavesOutNamedNotesAndSummaryOnly(t *testing.T) {
	source := newExportMemoryServer(t)
	builtInSeedAgent(t, source, builtInMiaID, builtInFirst)
	source.seedAgent(t, specSourceID, "Summary room writer", "")
	const wsID, wsName = "cedarwatch-summaries", "Cedarwatch summaries"
	require.NoError(t, workspace.SaveRecord(source.api.homePath, workspace.Workspace{
		ID: wsID, Name: wsName, Status: "active", CoreTeam: []string{specSourceID, builtInMiaID},
	}))
	reviewWriteFile(t, filepath.Join(workspace.WorkspaceDir(source.api.homePath, wsID), "AGENT.md"), "Keep the observatory log.\n")
	shared := memrooms.ResolveWorkspaceSharedRoom(source.api.homePath, wsID)
	seedExportMemoryNote(t, shared, specSourceID, exportMemorySharedFact)
	const summary = "Cedarwatch: Mia recorded the eclipse schedule.\n"
	summaryPath := filepath.Join("carry-forward", builtInMiaID+".md")
	reviewWriteFile(t, filepath.Join(shared.Root, summaryPath), summary)
	archive := source.download(t, source.review(t, exportMemoryEverything()))
	_, files := builtInInspectDownload(t, archive)
	require.Equal(t, summary, string(files["omnipus/memory/workspace/"+wsID+"/"+filepath.ToSlash(summaryPath)]), "Mia's real workspace summary belongs in Everything")

	for _, hasMia := range []bool{false, true} {
		name := "missing_shipped_id"
		if hasMia {
			name = "same_shipped_id_present"
		}
		t.Run(name, func(t *testing.T) {
			dest := newExportMemoryServer(t)
			if hasMia {
				builtInSeedAgent(t, dest, builtInMiaID, builtInExisting)
			}
			const decoyID = "0a3de283-3bea-4168-a796-7e032607c99e"
			dest.seedAgent(t, decoyID, "Mia", "")
			p := builtInUpload(t, dest, archive)
			result := builtInApply(t, dest, builtInReplan(t, dest, p.StagingId, "replace"), "replace", nil)
			created := importedExportMemoryAgent(t, result, "Summary room writer")
			require.NotEqual(t, decoyID, created)
			ws := result.Created[0].WorkspaceId
			require.NotEmpty(t, ws)
			record, err := readWorkspaceFile(dest.api.homePath, ws)
			require.NoError(t, err)
			require.Equal(t, wsName, record.Name)
			destShared := memrooms.ResolveWorkspaceSharedRoom(dest.api.homePath, ws)
			builtInRequireNotes(t, destShared, exportMemorySharedFact)
			builtInRequireNotes(t, builtInRoom(dest, decoyID))
			if hasMia {
				builtInRequireNotes(t, builtInRoom(dest, builtInMiaID), builtInExisting, builtInFirst)
				require.Equal(t, summary, string(fileBytes(t, filepath.Join(destShared.Root, summaryPath))))
				return
			}
			require.NoDirExists(t, filepath.Join(dest.api.homePath, "agents", builtInMiaID), "no phantom Mia is created")
			require.NoFileExists(t, filepath.Join(destShared.Root, summaryPath))
			require.NoFileExists(t, filepath.Join(destShared.Root, "carry-forward", decoyID+".md"))
			builtInRequireLine(t, builtInResultLines(result), "names missing Mia and the reason for omitting her notes", builtInMiaLabel, builtInMissing)
			builtInRequireLine(t, builtInResultLines(result), "names Mia's omitted workspace summary", regexp.MustCompile(`\bMia\b`), regexp.MustCompile(`(?i)\bsummar\w*\b`), builtInLeftOut)
			if entries, err := os.ReadDir(filepath.Join(destShared.Root, "carry-forward")); !errors.Is(err, os.ErrNotExist) {
				require.NoError(t, err)
				require.Empty(t, entries, "the missing owner's only summary was not reassigned to any agent")
			}
		})
	}
}
