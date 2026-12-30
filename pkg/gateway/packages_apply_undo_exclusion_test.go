package gateway

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func TestPackageImportApplyRefusesDuringUndoRemoval(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	room := builtInRoom(s, builtInMiaID)
	first := stageExclusionNote(t, s, builtInFirst)
	builtInApply(t, s, first, "merge", nil)
	second := stageExclusionNote(t, s, builtInSecond)
	builtInRequireNotes(t, room, builtInFirst)

	entered, release := make(chan struct{}), make(chan struct{})
	rel := "memories/" + builtInFirst.id + ".md"
	t.Cleanup(omnpkg.SetMemoryUndoStepForTest(func(moment, path string) {
		if moment == omnpkg.MemoryUndoMovedAside && path == rel {
			close(entered)
			<-release
		}
	}))
	wait := startExclusionRequest(t, s, first.StagingId, "undo", nil, entered, release)
	require.NoFileExists(t, filepath.Join(room.MemoriesDir, builtInFirst.id+".md"), "Undo is paused after moving the note")
	auditBefore := applyAuditEntries(t, s.api.homePath)
	got := builtInPostApply(t, s, second, "merge", nil)
	requirePackageStatus(t, got, http.StatusConflict, "import_in_progress")
	require.Equal(t, "staging", string(builtInState(t, s, second.StagingId).State), "the refused backup can be retried")
	require.NoFileExists(t, filepath.Join(room.MemoriesDir, builtInSecond.id+".md"), "the refused import has written no note")
	after := applyAuditEntries(t, s.api.homePath)
	require.Len(t, after, len(auditBefore)+1, "one refused apply audit entry")
	entry := after[len(auditBefore)]
	require.Equal(t, "export-memory-owner", entry.User)
	require.Empty(t, entry.AgentID)
	require.Equal(t, map[string]any{
		"operation": "import", "staging_id": second.StagingId, "mode": "merge", "outcome": "refused", "reason": "import_in_progress",
	}, entry.Details)

	undo := wait()
	require.Equal(t, http.StatusOK, undo.Code, "paused Undo can complete; body=%s", undo.Body)
	require.Equal(t, "undone", string(builtInState(t, s, first.StagingId).State))
	builtInApply(t, s, builtInReplan(t, s, second.StagingId, "merge"), "merge", nil)
	builtInRequireNotes(t, room, builtInSecond)
}

func TestPackageImportUndoRefusesDuringApplyAndAutomaticRollback(t *testing.T) {
	for _, rollback := range []bool{false, true} {
		name := "applying"
		if rollback {
			name = "automatically_rolling_back"
		}
		t.Run(name, func(t *testing.T) {
			s := newExportMemoryServer(t)
			builtInSeedAgent(t, s, builtInMiaID)
			room := builtInRoom(s, builtInMiaID)
			first := stageExclusionNote(t, s, builtInFirst)
			builtInApply(t, s, first, "merge", nil)
			second := stageExclusionNote(t, s, builtInSecond)
			entered, release := make(chan struct{}), make(chan struct{})
			pauseApplyJournal(t, s.api.homePath, second.StagingId, rollback, entered, release)
			body := b8JSON(t, gen.PackageImportApplyRequest{Mode: "merge", PlanDigest: second.PlanDigest})
			wait := startExclusionRequest(t, s, second.StagingId, "apply", body, entered, release)
			builtInRequireNotes(t, room, builtInFirst, builtInSecond)
			before := builtInRoomBytes(t, room)

			got := s.call(t, http.MethodPost, builtInImportRoute+"/"+first.StagingId+"/undo", "application/json", nil)
			requirePackageStatus(t, got, http.StatusConflict, "import_in_progress")
			require.Equal(t, before, builtInRoomBytes(t, room), "refused Undo removed no file")

			apply := wait()
			if rollback {
				requirePackageStatus(t, apply, http.StatusInternalServerError, "import_rolled_back")
				builtInRequireNotes(t, room, builtInFirst)
			} else {
				require.Equal(t, http.StatusOK, apply.Code, "paused import can complete; body=%s", apply.Body)
			}
			builtInUndo(t, s, first.StagingId)
			if rollback {
				builtInRequireNotes(t, room)
			} else {
				builtInRequireNotes(t, room, builtInSecond)
			}
		})
	}
}

func stageExclusionNote(t *testing.T, s exportMemoryServer, fact exportMemoryFact) gen.PackageImportPreview {
	t.Helper()
	p := builtInUpload(t, s, builtInBundle(t, 4, builtInMemoryElement(builtInMiaID, "Memory of Mia", fact)))
	return builtInReplan(t, s, p.StagingId, "merge")
}

func pauseApplyJournal(t *testing.T, home, id string, rollback bool, entered, release chan struct{}) {
	t.Helper()
	dir := filepath.Dir(b2JournalPath(home, id))
	pause := sync.OnceFunc(func() {
		close(entered)
		<-release
	})
	t.Cleanup(fileutil.SetDirSyncFaultForTest(func(syncDir string) error {
		if syncDir != dir {
			return nil
		}
		j, err := omnpkg.ReadJournal(dir)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		switch j.State {
		case omnpkg.JournalCommitting:
			if rollback {
				return errors.New("commit journal did not sync")
			}
			pause()
		case omnpkg.JournalRollingBack:
			if rollback && j.UndoPolicy == omnpkg.UndoAutomatic {
				pause()
			}
		}
		return nil
	}))
}

func startExclusionRequest(t *testing.T, s exportMemoryServer, id, action string, body []byte, entered, release chan struct{}) func() packageHTTP {
	t.Helper()
	ctx := packageCtx(t)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.server.URL+builtInImportRoute+"/"+id+"/"+action, bytes.NewReader(body))
	require.NoError(t, err)
	req.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: s.cookie})
	req.AddCookie(&http.Cookie{Name: "csrf", Value: "exclusion-test"})
	req.Header.Set("X-Csrf-Token", "exclusion-test")
	req.Header.Set("Content-Type", "application/json")
	type reply struct {
		got packageHTTP
		err error
	}
	var result reply
	done := make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	go func() {
		defer close(done)
		resp, err := s.server.Client().Do(req)
		if err != nil {
			result.err = err
			return
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		result = reply{got: packageHTTP{Code: resp.StatusCode, Body: raw}, err: err}
	}()
	t.Cleanup(func() {
		resume()
		<-done
	})
	select {
	case <-entered:
	case <-done:
		t.Fatalf("%s did not reach the pause: status=%d body=%s err=%v", action, result.got.Code, result.got.Body, result.err)
	case <-ctx.Done():
		t.Fatalf("%s did not reach the pause: %v", action, ctx.Err())
	}
	return func() packageHTTP {
		resume()
		<-done
		require.NoError(t, result.err)
		return result.got
	}
}
