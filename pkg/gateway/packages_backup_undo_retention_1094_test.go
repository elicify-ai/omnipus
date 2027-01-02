package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #1094, CA 31 Dec 06:36Z: after startup completes a person's Undo, the
// existing readback stays available from the journal alone, never as an offer.
func TestBackupPersonUndoRecoveryRetainsTerminalReadback1094(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit bool
		want gen.PackageImportStateState
	}{
		{"kept_edit_is_partly_undone", true, gen.PackageImportStateStatePartlyUndone},
		{"no_kept_item_is_undone", false, gen.PackageImportStateStateUndone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newExportMemoryServer(t)
			builtInSeedAgent(t, s, builtInMiaID, builtInExisting)
			builtInSeedAgent(t, s, builtInJimID, builtInExisting)
			mia, jim := builtInRoom(s, builtInMiaID), builtInRoom(s, builtInJimID)
			wantMia, wantJim := builtInRoomBytes(t, mia), builtInRoomBytes(t, jim)
			archive := builtInBundle(t, 4,
				builtInMemoryElement(builtInMiaID, "Memory of Mia", builtInFirst),
				builtInMemoryElement(builtInJimID, "Memory of Jim", builtInFirst))
			stage := builtInUpload(t, s, archive).StagingId
			builtInApply(t, s, builtInReplan(t, s, stage, "merge"), "merge", nil)
			builtInRequireNotes(t, mia, builtInExisting, builtInFirst)
			builtInRequireNotes(t, jim, builtInExisting, builtInFirst)
			committed := builtInState(t, s, stage)
			require.Equal(t, gen.PackageImportStateStateCommitted, committed.State, "setup: the original import committed")
			require.NotNil(t, committed.UndoUntil, "setup: the original Undo offer is available")
			miaNote := filepath.Join(mia.MemoriesDir, builtInFirst.id+".md")
			if tc.edit {
				edit, err := memrooms.ReadMemoryFile(mia.MemoriesDir, builtInFirst.id)
				require.NoError(t, err, "setup: read Mia's imported note before editing it")
				edit.Body = "Cedarwatch: the person moved the lantern outside.\n"
				require.NoError(t, memrooms.WriteMemoryFile(mia.MemoriesDir, edit), "setup: save the person's edit")
				wantMia[builtInFirst.id+".md"] = string(fileBytes(t, miaNote))
			}

			dir := filepath.Join(s.api.packageStagingBase(), stage)
			jimNote := filepath.Join(jim.MemoriesDir, builtInFirst.id+".md")
			jimImported := fileBytes(t, jimNote)
			interruptBackupPersonUndoRetention1094(t, s, stage, dir)
			require.Equal(t, jimImported, fileBytes(t, jimNote), "setup: Jim's imported note is still present at the interrupted mark")
			pending := builtInState(t, s, stage)
			require.Equal(t, gen.PackageImportStateStateApplying, pending.State, "setup: actual Undo is unfinished before startup recovery")

			bootRecoverImports(t.Context(), s.api.homePath, s.api.agentLoop.GetConfig(), nil)

			_, err := os.Lstat(jimNote)
			require.ErrorIs(t, err, os.ErrNotExist, "recovery must physically remove Jim's unchanged imported note")
			require.Equal(t, wantJim, builtInRoomBytes(t, jim), "recovery must not change Jim's unrelated note bytes")
			if tc.edit {
				require.Equal(t, wantMia, builtInRoomBytes(t, mia), "recovery must keep Mia's exact edited and pre-existing bytes")
			} else {
				_, err := os.Lstat(miaNote)
				require.ErrorIs(t, err, os.ErrNotExist, "recovery must physically remove Mia's unchanged imported note")
				require.Equal(t, wantMia, builtInRoomBytes(t, mia), "recovery must not change Mia's pre-existing note bytes")
			}

			response := s.call(t, http.MethodGet, builtInImportRoute+"/"+stage, "", nil)
			if assert.Equal(t, http.StatusOK, response.Code, "completed person Undo must remain readable (want HTTP 200); body=%s", response.Body) {
				var state gen.PackageImportState
				require.NoError(t, json.Unmarshal(response.Body, &state), "decode the authenticated terminal readback")
				assert.Equal(t, tc.want, state.State, "terminal readback must distinguish a kept edit from complete removal")
				assert.Nil(t, state.UndoUntil, "terminal person Undo must not offer a new deadline")
				assert.Nil(t, state.Result, "terminal readback must not reissue the original committed result")
			}
			requireBackupPersonUndoJournalOnly1094(t, dir)
		})
	}
}

func interruptBackupPersonUndoRetention1094(t *testing.T, s exportMemoryServer, stage, dir string) {
	t.Helper()
	part := "memory:agent:" + builtInJimID + "/memories/" + builtInFirst.id + ".md"
	stop := errors.New("test: stop at Jim's pre-removal Undo mark")
	var fired atomic.Bool
	restore := fileutil.SetDirSyncFaultForTest(func(path string) error {
		if path != dir {
			return nil
		}
		j, err := omnpkg.ReadJournal(dir)
		if err != nil {
			return err
		}
		if j.State != omnpkg.JournalRollingBack || j.UndoPolicy != omnpkg.UndoPerson {
			return nil
		}
		if fired.Load() || slices.Equal(j.UndoMarks[part], []string{omnpkg.UndoEndAbsent}) {
			fired.Store(true)
			return stop
		}
		return nil
	})
	defer restore()
	res := s.call(t, http.MethodPost, builtInImportRoute+"/"+stage+"/undo", "application/json", nil)
	require.True(t, fired.Load(), "setup: genuine person Undo reached Jim's pre-removal checkpoint")
	require.Equal(t, http.StatusInternalServerError, res.Code, "setup: real Undo reports interruption; body=%s", res.Body)
	var failure gen.ErrorResponse
	require.NoError(t, json.Unmarshal(res.Body, &failure), "decode the interrupted Undo response")
	require.NotNil(t, failure.Code, "setup: real Undo supplied an error code")
	require.Equal(t, "import_rollback_incomplete", *failure.Code, "setup: only startup should finish this Undo")
	pending, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err, "setup: read the actual current-format checkpoint without rewriting it")
	require.Equal(t, omnpkg.JournalVersionItems, pending.Version, "setup: use today's journal format")
	require.Equal(t, omnpkg.JournalRollbackIncomplete, pending.State, "setup: on-disk Undo needs recovery")
	require.Equal(t, omnpkg.UndoPerson, pending.UndoPolicy, "setup: not the automatic rollback policy")
}

func requireBackupPersonUndoJournalOnly1094(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err, "completed person Undo must retain its staging journal")
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	require.Equal(t, []string{omnpkg.JournalName}, names, "terminal person Undo must retain only its journal, not the package or private staging")
	require.True(t, entries[0].Type().IsRegular(), "the sole journal entry must be an ordinary file")
	j, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err, "decode the only retained staging file")
	require.Equal(t, omnpkg.JournalRolledBack, j.State, "retained journal must record completed rollback")
	require.Equal(t, omnpkg.UndoPerson, j.UndoPolicy, "retained journal must belong to a person Undo")
}
