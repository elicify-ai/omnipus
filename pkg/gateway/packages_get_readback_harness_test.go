package gateway

// GET-only fixtures for #1094. Oracles: spec-base I33/getPackageImport;
// spec-b8 B8R-22/16, B8T-33; PackageImportState/PackageImportResult at
// 35716e970. No Undo handler is called: its tests have a different author.
// GREEN and implementation mutation proof are deferred to separate CHECK.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// not-wire-format: local fixture bookkeeping, never serialized.
type getReadbackFixture struct {
	api      *restAPI
	id       string
	at, now  time.Time
	applyIDs []string
}

func newGetReadbackFixture(t *testing.T, apply bool) *getReadbackFixture {
	t.Helper()
	usePackageSeams(t)
	f := &getReadbackFixture{at: time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)}
	f.now = f.at
	packageT5.Now = func() time.Time { return f.now }
	packageT5.Reload = func() (bool, error) { return true, nil }
	f.api = packageAPI(t)
	ws := createWorkspaceViaAPI(t, f.api, "Readback destination", "")
	f.id = stageUpload(t, f.api, validMainPackage(t)).StagingId
	reg := f.api.packageRegistry()
	reg.AfterBeginApply = func(id string) { f.applyIDs = append(f.applyIDs, id) }
	t.Cleanup(func() { reg.AfterBeginApply = nil })
	if apply {
		before := b2StoreImage(t, f.api.homePath)
		got := callPackageApply(t, f.api, f.id, applyBody("new", ws))
		require.Equal(t, http.StatusOK, got.Code, "fixture: real apply completes; body=%s", got.Body)
		require.Equal(t, []string{f.id}, f.applyIDs, "instrument: a real Apply reaches the observer with this ID")
		require.NotEqual(t, before, b2StoreImage(t, f.api.homePath), "instrument: store image detects real Apply writes")
		j := f.journal(t)
		require.Equal(t, omnpkg.JournalDone, j.State, "fixture: retained, completed import")
		require.Len(t, j.IDs(), 1, "fixture: the bundle contains one agent")
		require.NotNil(t, j.CommittedAt, "fixture: the real commit is durable")
		require.True(t, f.at.Equal(*j.CommittedAt), "fixture: commit used the controlled clock")
		f.now = f.at.Add(time.Hour) // Read later so a sliding GET-time deadline fails.
	}
	return f
}

func (f *getReadbackFixture) journalPath() string {
	return b2JournalPath(f.api.homePath, f.id)
}

func (f *getReadbackFixture) journal(t *testing.T) omnpkg.JournalFile {
	t.Helper()
	j, err := omnpkg.ReadJournal(filepath.Dir(f.journalPath()))
	require.NoError(t, err, "fixture journal is readable")
	return j
}

// setGetReadbackUndoJournal supplies a durable snapshot to the reader, not a
// substitute Undo implementation. Reverse side effects are outside these tests.
func setGetReadbackUndoJournal(t *testing.T, f *getReadbackFixture, state omnpkg.JournalState) {
	t.Helper()
	j := f.journal(t)
	j.State, j.UndoPolicy, j.Version = state, omnpkg.UndoPerson, omnpkg.JournalVersionItems
	itemState := omnpkg.ItemStatePublished
	if state == omnpkg.JournalRolledBack {
		itemState = omnpkg.ItemStateUndone
	}
	j.Items = []omnpkg.JournalItem{{
		Ref: "agent:" + specSourceID, Kind: omnpkg.ElementTypeAgent,
		Target: j.IDs()[0], Identity: j.IDs()[0], Action: omnpkg.ItemActionAdd, State: itemState,
	}}
	require.NoError(t, omnpkg.WriteJournal(filepath.Dir(f.journalPath()), j))
}

func callGetReadback(t *testing.T, f *getReadbackFixture) packageHTTP {
	t.Helper()
	req := packageAuthRequest(t, http.MethodGet, "/api/v1/packages/import/"+f.id, nil)
	return serveRegisteredPackage(t, f.api, req)
}

func requireGetReadbackStatus(t *testing.T, got packageHTTP, status int, code string) {
	t.Helper()
	if got.Code == http.StatusNotImplemented && packageErrCode(decodePackageErr(t, got.Body)) == "not_built" {
		t.Fatalf("BLOCKED: GET /packages/import/{staging_id} not implemented — required by spec-base I33/getPackageImport (line 579), B8R-16; want HTTP %d code %q, got HTTP 501 not_built; body=%s", status, code, got.Body)
	}
	require.Equal(t, status, got.Code, "getPackageImport: want code %q; body=%s", code, got.Body)
	if code != "" {
		require.Equal(t, code, packageErrCode(decodePackageErr(t, got.Body)), "getPackageImport error code")
	}
}

func requireGetReadbackNoUndoUntil(t *testing.T, got packageHTTP, state gen.PackageImportState) {
	t.Helper()
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(got.Body, &fields))
	require.NotContains(t, fields, "undo_until", "B8R-22 / state schema: omit, not null, when Undo is not offered")
	require.Nil(t, state.UndoUntil)
}

func requireGetReadbackState(t *testing.T, f *getReadbackFixture, want string, offered bool) gen.PackageImportState {
	t.Helper()
	got := callGetReadback(t, f)
	requireGetReadbackStatus(t, got, http.StatusOK, "")
	var state gen.PackageImportState
	require.NoError(t, json.Unmarshal(got.Body, &state), "GET uses the generated response carrier")
	require.Equal(t, want, string(state.State), "getPackageImport state; body=%s", got.Body)
	if offered {
		require.NotNil(t, state.UndoUntil, "B8R-22: committed readback offers Undo with its deadline")
		// Oracle is Q139's literal seven days, never the production constant.
		deadline := f.at.Add(7 * 24 * time.Hour)
		require.True(t, deadline.Equal(*state.UndoUntil), "undo_until: want commit + seven days %s, got %s", deadline, *state.UndoUntil)
	} else {
		requireGetReadbackNoUndoUntil(t, got, state)
	}
	return state
}

func getReadbackJournalInfo(t *testing.T, f *getReadbackFixture) os.FileInfo {
	t.Helper()
	info, err := os.Stat(f.journalPath())
	require.NoError(t, err, "read journal metadata, never treat an unreadable journal as unchanged")
	return info
}
