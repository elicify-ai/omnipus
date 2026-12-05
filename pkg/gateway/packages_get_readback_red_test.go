package gateway

// #1094 GET-only RED pack. Every expected value comes from spec-base line
// 579 (I33), spec-b8 B8R-22/16/B8T-33, or the pinned generated carriers.
// CA ruling 92 resolves expiry: retained journal = 200 expired; after an
// explicit sweep removes it = 404 import_not_found (B8-S-38 line 329).
// Sweep timing is deliberately not pinned.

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

func TestPackageGetReadback_States(t *testing.T) {
	t.Run("staging", func(t *testing.T) {
		f := newGetReadbackFixture(t, false)
		require.NoFileExists(t, f.journalPath(), "fixture: upload has not sent Apply")
		requireGetReadbackState(t, f, "staging", false)
	})

	t.Run("applying", func(t *testing.T) {
		f := newGetReadbackFixture(t, false)
		require.NoError(t, f.api.packageRegistry().BeginApply(f.id))
		j := omnpkg.NewImportJournal(omnpkg.JournalStarted, f.id, "", nil)
		require.NoError(t, omnpkg.WriteJournal(filepath.Dir(f.journalPath()), j))
		requireGetReadbackState(t, f, "applying", false)
	})

	t.Run("committed", func(t *testing.T) {
		f := newGetReadbackFixture(t, true)
		requireGetReadbackState(t, f, "committed", true)
	})

	t.Run("undone", func(t *testing.T) {
		f := newGetReadbackFixture(t, true)
		setGetReadbackUndoJournal(t, f, omnpkg.JournalRolledBack)
		requireGetReadbackState(t, f, "undone", false)
	})

	t.Run("partly_undone_omits_undo_until", func(t *testing.T) {
		f := newGetReadbackFixture(t, true)
		setGetReadbackUndoJournal(t, f, omnpkg.JournalRolledBack)
		j := f.journal(t)
		j.Items[0].State = omnpkg.ItemStateKept
		require.NoError(t, omnpkg.WriteJournal(filepath.Dir(f.journalPath()), j))
		// State schema (CA77): kept-item evidence, not a new journal state;
		// this readback must not offer a second Undo after partial completion.
		requireGetReadbackState(t, f, "partly_undone", false)
	})
}

func TestPackageGetReadback_CommittedResult(t *testing.T) {
	f := newGetReadbackFixture(t, true)
	got := callGetReadback(t, f)
	requireGetReadbackStatus(t, got, http.StatusOK, "")
	var state gen.PackageImportState
	require.NoError(t, json.Unmarshal(got.Body, &state))
	require.Equal(t, gen.PackageImportStateStateCommitted, state.State)
	require.NotNil(t, state.Result, "I33 / B8R-16: a lost apply answer is read back as a committed result, not only a state")
	require.Equal(t, gen.PackageImportResultModeNew, state.Result.Mode, "result mode equals the fixture's requested new mode")
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(got.Body, &fields))
	var resultFields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(fields["result"], &resultFields))
	for _, key := range []string{"mode", "created", "warnings", "needs_secrets", "activation"} {
		require.Contains(t, resultFields, key, "PackageImportResult requires %s", key)
	}
	// PackageImportResult: one created row per added agent. Expected identity
	// comes from the input bundle and the same journal, never captured output.
	require.Len(t, state.Result.Created, 1, "read back the one agent this import added")
	created := state.Result.Created[0]
	require.Equal(t, "agent", created.Type)
	require.Equal(t, specSourceID, created.SourceId)
	require.Equal(t, "Writer", created.Name)
	j := f.journal(t)
	require.Equal(t, j.IDs()[0], created.NewId, "GET identifies the journal's agent, never a new import")
	require.Equal(t, j.WorkspaceID, created.WorkspaceId)
	// Missing/null required arrays must not decode as usable zero values.
	// Historic warnings and activation after edits/restarts are unspecified.
	require.NotNil(t, state.Result.Warnings, "required warnings is an array, even if empty")
	require.NotNil(t, state.Result.NeedsSecrets, "required needs_secrets is an array, even if empty")
	require.True(t, state.Result.Activation.Valid(), "activation is a contract enum, not its zero value")
}

// B8R-22/CA79/B8T-33: strict-before deadline, closed at equality.
// The +1ns case is ExpirySweep's retained-journal leaf below.
func TestPackageGetReadback_SevenDayBoundary(t *testing.T) {
	t.Run("last_nanosecond", func(t *testing.T) {
		f := newGetReadbackFixture(t, true)
		f.now = f.at.Add(7*24*time.Hour - time.Nanosecond)
		requireGetReadbackState(t, f, "committed", true)
	})
	t.Run("at_deadline", func(t *testing.T) {
		f := newGetReadbackFixture(t, true)
		f.now = f.at.Add(7 * 24 * time.Hour)
		require.FileExists(t, f.journalPath(), "fixture: expiry is not a sweep")
		requireGetReadbackState(t, f, "expired", false)
	})
}

// CA92 / amended B8-S-38: two distinct reads with a real, explicit sweep
// BETWEEN them. A subtest failure does not suppress the second leaf's RED.
func TestPackageGetReadback_ExpirySweep(t *testing.T) {
	f := newGetReadbackFixture(t, true)
	f.now = f.at.Add(7*24*time.Hour + time.Nanosecond)
	t.Run("retained_journal_is_expired", func(t *testing.T) {
		require.FileExists(t, f.journalPath(), "fixture: +1ns retained journal")
		requireGetReadbackState(t, f, "expired", false)
	})

	f.api.packageRegistry().Sweep()
	require.NoDirExists(t, filepath.Dir(f.journalPath()), "fixture: the explicit Sweep removed the expired import")
	t.Run("after_explicit_sweep_is_import_not_found", func(t *testing.T) {
		got := callGetReadback(t, f)
		requireGetReadbackStatus(t, got, http.StatusNotFound, "import_not_found")
	})
}

func TestPackageGetReadback_UnfinishedUndoNotExpired(t *testing.T) {
	for _, journalState := range []omnpkg.JournalState{omnpkg.JournalRollingBack, omnpkg.JournalRollbackIncomplete} {
		t.Run(string(journalState), func(t *testing.T) {
			f := newGetReadbackFixture(t, true)
			setGetReadbackUndoJournal(t, f, journalState)
			private := filepath.Join(filepath.Dir(f.journalPath()), omnpkg.StagingPrivateDir, "before-image")
			require.NoError(t, os.MkdirAll(filepath.Dir(private), 0o700))
			const image = "retained undo input, not a result"
			require.NoError(t, os.WriteFile(private, []byte(image), 0o600))
			before := fileBytes(t, f.journalPath())
			f.now = f.at.Add(7*24*time.Hour + time.Nanosecond)
			// B8R-22 explicitly exempts unfinished undo from the real sweep;
			// CA92's expiry of finished imports does not change this exception.
			kept := f.api.packageRegistry().Sweep()
			require.Equal(t, []omnpkg.UnfinishedImport{{
				StagingID: f.id, AgentID: f.journal(t).IDs()[0], AgentIDs: f.journal(t).IDs(),
			}}, kept, "fixture: Sweep retains this unfinished undo for recovery")
			require.Equal(t, before, fileBytes(t, f.journalPath()), "unfinished journal survives Sweep unchanged")
			require.Equal(t, image, string(fileBytes(t, private)), "unfinished undo retains its before-image")

			got := callGetReadback(t, f)
			requireGetReadbackStatus(t, got, http.StatusOK, "")
			var state gen.PackageImportState
			require.NoError(t, json.Unmarshal(got.Body, &state))
			require.True(t, state.State.Valid(), "unfinished undo still has a contract state")
			require.NotEqual(t, gen.PackageImportStateStateExpired, state.State, "B8R-22 / B8T-33: unfinished undo is never expired")
			if journalState == omnpkg.JournalRollingBack {
				require.Equal(t, gen.PackageImportStateStateApplying, state.State, "state schema: an undo in progress is applying")
			}
			requireGetReadbackNoUndoUntil(t, got, state)
			require.Equal(t, before, fileBytes(t, f.journalPath()), "readback does not resume or complete the unfinished undo")
			require.Equal(t, image, string(fileBytes(t, private)))
		})
	}
}

func TestPackageGetReadback_UnknownID(t *testing.T) {
	f := newGetReadbackFixture(t, false)
	// Canonical UUID, but not the randomly allocated live staging's ID.
	f.id = "94949494-9494-4494-8494-949494949494"
	require.NoDirExists(t, filepath.Dir(f.journalPath()), "fixture: requested ID has never existed")
	got := callGetReadback(t, f)
	requireGetReadbackStatus(t, got, http.StatusNotFound, "staging_not_found")
}

func TestPackageGetReadback_ReadOnly(t *testing.T) {
	t.Run("staging_does_not_send_apply", func(t *testing.T) {
		f := newGetReadbackFixture(t, true)
		// Positive control above sent one real Apply, observed its exact ID,
		// and proved the store image detects it. Now read a SECOND upload.
		f.id = stageUpload(t, f.api, validMainPackage(t)).StagingId
		beforeCalls := append([]string(nil), f.applyIDs...)
		before := b2StoreImage(t, f.api.homePath)
		require.NotEmpty(t, before, "instrument: store image covers real files")
		for read := 0; read < 2; read++ { // Reload/lost-answer retry, B8R-16.
			got := callGetReadback(t, f)
			require.Equal(t, beforeCalls, f.applyIDs, "GET %d never sends Apply", read+1)
			stagingState, err := f.api.packageRegistry().State(f.id)
			require.NoError(t, err)
			require.Equal(t, omnpkg.StagingReady, stagingState, "GET leaves the upload ready, never BeginApply")
			require.Equal(t, before, b2StoreImage(t, f.api.homePath), "GET leaves stores and staging unchanged")
			requireGetReadbackStatus(t, got, http.StatusOK, "")
			var state gen.PackageImportState
			require.NoError(t, json.Unmarshal(got.Body, &state))
			require.Equal(t, gen.PackageImportStateStateStaging, state.State)
		}
	})

	t.Run("committed_does_not_repeat_apply_or_rewrite_journal", func(t *testing.T) {
		f := newGetReadbackFixture(t, true)
		beforeCalls := append([]string(nil), f.applyIDs...)
		before := b2StoreImage(t, f.api.homePath)
		journal := fileBytes(t, f.journalPath())
		// Give identical-byte rewrites a deterministic, distinct mtime;
		// no timing tolerance or sleep is used as an oracle.
		oldTime := f.at.Add(-time.Hour)
		require.NoError(t, os.Chtimes(f.journalPath(), oldTime, oldTime))
		info := getReadbackJournalInfo(t, f)
		for read := 0; read < 2; read++ {
			got := callGetReadback(t, f)
			require.Equal(t, beforeCalls, f.applyIDs, "GET %d never repeats Apply", read+1)
			require.Equal(t, journal, fileBytes(t, f.journalPath()), "I33: same journal read, never rewritten")
			afterInfo := getReadbackJournalInfo(t, f)
			require.Equal(t, info.ModTime(), afterInfo.ModTime(), "even rewriting identical journal bytes is forbidden")
			require.Equal(t, info.Mode(), afterInfo.Mode(), "readback never changes journal permissions")
			require.Equal(t, before, b2StoreImage(t, f.api.homePath), "readback never replays apply or removes imported data")
			requireGetReadbackStatus(t, got, http.StatusOK, "")
			var state gen.PackageImportState
			require.NoError(t, json.Unmarshal(got.Body, &state))
			require.Equal(t, gen.PackageImportStateStateCommitted, state.State)
		}
	})
}
