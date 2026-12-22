package gateway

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

// B8T-33 / B8R-16: a real Apply arms the observer (positive control).
// Repeated GETs must read that import, not replay it. This is server readback
// coverage; the page's choice to GET rather than resend stays a frontend row.
func TestB8Retention_LostApplyReadbackNeverReapplies(t *testing.T) {
	f := newGetReadbackFixture(t, true)
	require.Equal(t, []string{f.id}, f.applyIDs, "observer saw the real Apply exactly once")
	j := f.journal(t)
	require.Len(t, j.IDs(), 1)
	before := b2WriteImage(t, f.api.homePath)
	require.NotEmpty(t, before)
	journal := fileBytes(t, f.journalPath())
	oldTime := f.at.Add(-time.Hour)
	require.NoError(t, os.Chtimes(f.journalPath(), oldTime, oldTime))
	info := getReadbackJournalInfo(t, f)
	for read := 0; read < 2; read++ {
		got := callGetReadback(t, f)
		require.Equal(t, []string{f.id}, f.applyIDs, "GET %d never sends another Apply", read+1)
		require.Equal(t, before, b2WriteImage(t, f.api.homePath))
		require.Equal(t, journal, fileBytes(t, f.journalPath()))
		require.Equal(t, info.ModTime(), getReadbackJournalInfo(t, f).ModTime(), "readback never rewrites identical journal bytes")
		require.Equal(t, http.StatusOK, got.Code, "lost answer readback; body=%s", got.Body)
		var state gen.PackageImportState
		require.NoError(t, json.Unmarshal(got.Body, &state))
		require.Equal(t, "committed", string(state.State))
		require.NotNil(t, state.Result)
		require.Len(t, state.Result.Created, 1)
		row := state.Result.Created[0]
		require.Equal(t, "agent", row.Type)
		require.Equal(t, specSourceID, row.SourceId)
		require.Equal(t, "Writer", row.Name)
		require.Equal(t, j.IDs()[0], row.NewId, "identity comes from the same import's durable journal")
		require.Equal(t, j.WorkspaceID, row.WorkspaceId)
	}
}

// B8R-22, CA79/92: the literal window is seven days. Equality is closed;
// the expired journal is retained here, so GET is 200 expired, not 404.
// This row deliberately does not invoke a deletion/sweep under NO-DELETE.
func TestB8Retention_SevenDaysClosesAtEquality(t *testing.T) {
	for _, tc := range []struct {
		name    string
		offset  time.Duration
		state   string
		offered bool
	}{
		{"last_nanosecond", 7*24*time.Hour - time.Nanosecond, "committed", true},
		{"at_deadline", 7 * 24 * time.Hour, "expired", false},
		{"after_deadline", 7*24*time.Hour + time.Nanosecond, "expired", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGetReadbackFixture(t, true)
			f.now = f.at.Add(tc.offset)
			require.FileExists(t, f.journalPath(), "retained-journal boundary, not a swept import")
			before := fileBytes(t, f.journalPath())
			got := callGetReadback(t, f)
			require.Equal(t, http.StatusOK, got.Code, "CA92 retained journal; body=%s", got.Body)
			var state gen.PackageImportState
			require.NoError(t, json.Unmarshal(got.Body, &state))
			require.Equal(t, tc.state, string(state.State))
			if tc.offered {
				require.NotNil(t, state.UndoUntil)
				require.Equal(t, f.at.Add(7*24*time.Hour), state.UndoUntil.UTC(), "fixed commit-time deadline, never extended by GET")
			} else {
				requireGetReadbackNoUndoUntil(t, got, state)
			}
			require.Equal(t, before, fileBytes(t, f.journalPath()))
			require.Equal(t, []string{f.id}, f.applyIDs)
		})
	}
}

// Persisted undo journals are reader inputs, not evidence that an Undo was
// actually executed. S-38 exempts unfinished reverse work from expiry; real
// sweep retention and real lost-Undo execution remain OPEN in the report.
func TestB8Retention_UnfinishedReverseReadbackNeverExpires(t *testing.T) {
	for _, phase := range []omnpkg.JournalState{omnpkg.JournalRollingBack, omnpkg.JournalRollbackIncomplete} {
		t.Run(string(phase), func(t *testing.T) {
			f := newGetReadbackFixture(t, true)
			setGetReadbackUndoJournal(t, f, phase)
			private := filepath.Join(filepath.Dir(f.journalPath()), omnpkg.StagingPrivateDir, "b8-before-image")
			require.NoError(t, os.MkdirAll(filepath.Dir(private), 0o700))
			const image = "synthetic saved restore input"
			require.NoError(t, os.WriteFile(private, []byte(image), 0o600))
			before := fileBytes(t, f.journalPath())
			f.now = f.at.Add(7*24*time.Hour + time.Nanosecond)
			got := callGetReadback(t, f)
			require.Equal(t, http.StatusOK, got.Code, "unfinished reverse readback; body=%s", got.Body)
			var state gen.PackageImportState
			require.NoError(t, json.Unmarshal(got.Body, &state))
			require.Equal(t, "applying", string(state.State), "CA112: interrupted Undo is applying, never expired")
			requireGetReadbackNoUndoUntil(t, got, state)
			require.Equal(t, before, fileBytes(t, f.journalPath()), "GET does not complete/resume Undo")
			require.Equal(t, image, string(fileBytes(t, private)))
			require.Equal(t, []string{f.id}, f.applyIDs)
		})
	}
}
