package gateway

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackupWorkspaceUndoBaselinesBuiltInMainChats(t *testing.T) {
	for _, tc := range []struct {
		name   string
		useMia bool
	}{
		{name: "detail read only"},
		{name: "person wrote a message", useMia: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertBackupWorkspaceMainUndo(t, tc.useMia)
		})
	}
}

func assertBackupWorkspaceMainUndo(t *testing.T, useMia bool) {
	t.Helper()
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	builtInSeedAgent(t, s, builtInJimID)
	const source = "quiet-harbor"
	const ref = "workspace:" + source
	ids := []string{builtInJimID, builtInMiaID}
	el := b8WorkspaceElement(t, source, "Quiet Harbor", ids)
	el.Files["omnipus/workspaces/"+source+"/workspace.json"] = b8JSON(t, workspace.ExportRecord{
		Name: "Quiet Harbor", Status: "active", CoreTeam: ids, BuiltinMembers: ids,
	})
	p := builtInUpload(t, s, builtInBundle(t, 3, el))
	r := builtInApply(t, s, p, "new", nil)
	assert.Empty(t, r.Created, "built-in agents themselves do not travel")
	row := b8Row(t, r.Items, ref)
	require.NotNil(t, row.NewId)
	ws := *row.NewId
	rec, err := workspace.LoadRecord(s.api.homePath, ws)
	require.NoError(t, err)
	require.ElementsMatch(t, ids, rec.CoreTeam, "fixture: both installed main agents are on the new team")
	j, err := omnpkg.ReadJournal(filepath.Join(s.api.packageStagingBase(), p.StagingId))
	require.NoError(t, err)
	var baseline omnpkg.UndoParts
	for _, it := range j.Items {
		if it.Ref == ref && it.Phase == omnpkg.PhaseLast {
			baseline = it.Baseline
		}
	}
	require.NotNil(t, baseline, "fixture: the import recorded its final workspace footprint")
	store := s.api.agentLoop.GetSessionStore()
	mains := make([]string, 0, len(ids))
	wantParts := make([]string, 0, len(ids))
	var recordedSessions []string
	for _, id := range ids {
		sid, idErr := session.MainSessionID(ws, id)
		require.NoError(t, idErr)
		mains = append(mains, sid)
		wantParts = append(wantParts, omnpkg.WorkspaceSessionPart+sid)
		_, metaErr := store.GetMeta(sid)
		assert.NoError(t, metaErr, "apply must prepare %s's main chat before returning", id)
	}
	for key := range baseline {
		if strings.HasPrefix(key, omnpkg.WorkspaceSessionPart) {
			recordedSessions = append(recordedSessions, key)
		}
	}
	assert.ElementsMatch(t, wantParts, recordedSessions, "the two already-created mains belong to the baseline before any detail read")
	detail := s.call(t, http.MethodGet, "/api/v1/workspaces/"+ws, "", nil)
	require.Equal(t, http.StatusOK, detail.Code, "opening the workspace does not send a message")
	for _, sid := range mains {
		_, metaErr := store.GetMeta(sid)
		require.NoError(t, metaErr, "the main chat exists after opening workspace detail")
		transcript, transcriptErr := store.ReadTranscript(sid)
		require.NoError(t, transcriptErr)
		assert.Empty(t, transcript, "preparing a chat does not use it")
	}
	const message = "I saved this message after the import."
	if useMia {
		require.NoError(t, store.AppendTranscriptStrict(mains[1], session.TranscriptEntry{
			ID: "message-after-import", AgentID: builtInMiaID, Role: "user", Content: message, Timestamp: time.Now().UTC(),
		}))
	}
	u := builtInUndo(t, s, p.StagingId)
	if useMia {
		assert.Equal(t, []string{ref}, backupUndoKeptRefs(u))
		assert.Empty(t, u.RemovedItems)
		_, loadErr := workspace.LoadRecord(s.api.homePath, ws)
		assert.NoError(t, loadErr, "a workspace with a new chat message is kept")
		transcript, transcriptErr := store.ReadTranscript(mains[1])
		require.NoError(t, transcriptErr)
		require.Len(t, transcript, 1)
		assert.Equal(t, message, transcript[0].Content)
		return
	}
	assert.Empty(t, u.KeptItems, "opening the workspace without using its chats is not a change")
	require.Len(t, u.RemovedItems, 1)
	assert.Equal(t, ref, u.RemovedItems[0].Ref)
	_, err = workspace.LoadRecord(s.api.homePath, ws)
	assert.ErrorIs(t, err, os.ErrNotExist)
	list, err := store.ListSessions()
	require.NoError(t, err)
	for _, entry := range list {
		assert.NotContains(t, mains, entry.ID, "the import-created empty chats went with their workspace")
	}
}
