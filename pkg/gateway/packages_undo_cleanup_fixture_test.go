package gateway

// B8R-22 / CA ruling 122 point 3: the real failed-apply cleanup keeps its
// BeginApply reservation through its final journal durability step. Only the
// filesystem rename failure and directory-sync pause are injected; publication,
// compensation, the delete cascade, reservation and HTTP routes remain real.

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func undoAddonRealRunningCleanup(t *testing.T, f *undoRouteFixture) (releaseAndJoin func()) {
	t.Helper()
	ws := createWorkspaceViaAPI(t, f.api, "Cleanup isolated destination", "")
	id := b2Preview(t, f.api, "Cleanup published agent", "Cleanup pending agent").StagingId
	require.NotEqual(t, f.id, id, "fixture: cleanup belongs to another real import on the same gateway")
	dir := filepath.Join(f.api.packageStagingBase(), id)
	req := f.request(t, http.MethodPost, "/api/v1/packages/import/"+id+"/apply",
		strings.NewReader(b2ApplyBody(t, ws)), f.headers())

	paused := make(chan omnpkg.JournalFile, 1)
	resume := make(chan struct{})
	done := make(chan struct{})
	var pauseOnce, releaseOnce sync.Once
	var got packageHTTP
	var publications []string
	previousRename := packageT5.PublishRename
	packageT5.PublishRename = func(from, _ string) error {
		publications = append(publications, strings.TrimSuffix(filepath.Base(from), ".pending"))
		if len(publications) == 2 {
			return errors.New("CANARY_RUNTIME_CLEANUP_RENAME")
		}
		return nil // the production store performs the first real rename
	}
	restoreSync := fileutil.SetDirSyncFaultForTest(func(syncDir string) error {
		if syncDir != dir {
			return nil
		}
		j, err := omnpkg.ReadJournal(dir)
		if err != nil {
			return err
		}
		if j.State == omnpkg.JournalRolledBack {
			// Real cleanup has removed the published and pending agents, but
			// this durability step and FinishApply have not returned yet.
			pauseOnce.Do(func() {
				paused <- j
				<-resume
			})
		}
		return nil // resume the real directory sync; never fake its result
	})
	releaseAndJoin = func() {
		releaseOnce.Do(func() {
			close(resume)
			<-done
			restoreSync()
			packageT5.PublishRename = previousRename
			requirePackageStatus(t, got, http.StatusInternalServerError, "import_rolled_back")
			state, err := f.api.packageRegistry().State(id)
			require.NoError(t, err)
			require.Equal(t, omnpkg.StagingDone, state, "fixture: real cleanup released its runtime reservation")
			t.Log("cleanup fixture: real rollback joined; reservation released")
		})
	}
	// Always release and JOIN before the fixture's other process-wide cleanup.
	// Neither worker callback above calls Fatal/require from its goroutine.
	t.Cleanup(releaseAndJoin)
	go func() {
		defer close(done)
		w := httptest.NewRecorder()
		f.chain.ServeHTTP(w, req)
		got = packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()}
	}()

	select {
	case j := <-paused:
		require.Equal(t, omnpkg.JournalRolledBack, j.State, "fixture: actual cleanup journal, not a forward-apply pause")
		require.Len(t, publications, 2, "fixture: first agent published; second real rename failed")
		require.Equal(t, publications, j.IDs(), "fixture: cleanup journal names exactly this real two-agent import")
		require.NotContains(t, publications, f.ids[0], "fixture: original committed Undo target is not a cleanup agent")
		state, err := f.api.packageRegistry().State(id)
		require.NoError(t, err)
		require.Equal(t, omnpkg.StagingApplying, state, "fixture: real BeginApply reservation still belongs to running cleanup, not NeedsCleanup")
		for _, agentID := range publications {
			require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), agentID+".json"), "fixture: real cleanup removed the published record")
			require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), agentID+".pending"), "fixture: real cleanup discarded the pending record")
			require.NoDirExists(t, filepath.Join(f.api.homePath, "agents", agentID), "fixture: real cleanup removed its agent home")
		}
		require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), f.ids[0]+".json"), "fixture: original Undo target is still real and committed")
		require.Equal(t, omnpkg.JournalDone, f.journal(t).State)
		t.Log("cleanup fixture: real rollback held at final journal sync with active runtime reservation")
	case <-done:
		t.Fatalf("BLOCKED: real runtime cleanup finished without reaching its rolled_back journal-sync pause — required by B8R-22/ruling 122 point 3; HTTP %d body=%s; no cleanup/Undo concurrency was exercised", got.Code, got.Body)
	}
	return releaseAndJoin
}
