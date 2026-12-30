//go:build darwin || linux

package session

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A model-window staging failure must leave no unadmitted archive bytes and
// no ordinal gap. The rows file is replaced with a directory so the next
// append fails in staging; after restoring it the following entry takes the
// next ordinal.
func TestFailedStagingWriteUndoesModelAppendAndNextEntryGetsNextOrdinal(t *testing.T) {
	dir := t.TempDir()
	s := savingRestart(t, dir, nil)
	t.Cleanup(func() { _ = s.Close() })
	sid := savingNewChat(t, s)

	first := savingAppendModel(t, s, sid, userMsg("kept entry"), ViewMembershipBoth)
	transcriptPath := filepath.Join(savingSessionDir(s, sid), archiveCurrentFile)
	before := savingReadFile(t, transcriptPath)

	rowsPath := filepath.Join(savingSessionDir(s, sid), ordinalRowsFile)
	savedRows := rowsPath + ".saved"
	require.NoError(t, os.Rename(rowsPath, savedRows))
	require.NoError(t, os.Mkdir(rowsPath, 0o700), "SETUP: make the next ordinal staging open fail")

	_, _, appendErr := s.AppendModelMessage(context.Background(), sid, ModelAppend{
		Message:        asstMsg("must be undone"),
		ViewMembership: ViewMembershipBoth,
		Source:         EntrySource{Kind: "agent"},
		AgentID:        "mia",
	})
	require.Error(t, appendErr, "a failed ordinal staging must return an error to the model append caller")
	assert.Contains(t, appendErr.Error(), "ordinal", "the error must name the ordinal staging failure: %v", appendErr)

	after := savingReadFile(t, transcriptPath)
	assert.Equal(t, before, after, "the failed staging write must undo its unadmitted archive bytes")

	require.NoError(t, os.Remove(rowsPath))
	require.NoError(t, os.Rename(savedRows, rowsPath), "SETUP: repair the ordinal rows file")

	next, _, nextErr := s.AppendModelMessage(context.Background(), sid, ModelAppend{
		Message:        userMsg("next entry"),
		ViewMembership: ViewMembershipBoth,
		Source:         EntrySource{Kind: "user"},
		AgentID:        "mia",
	})
	require.NoError(t, nextErr, "after the repair the next model entry must be accepted")
	assert.Equal(t, 1, next.Ordinal, "the next entry gets the next ordinal after the undone one")
	assert.Equal(t, first.Ordinal+1, next.Ordinal)

	entries, err := s.ReadTranscript(sid)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, "kept entry", entries[0].Content)
	assert.Equal(t, "next entry", entries[1].Content)
}

// When the staging undo cannot truncate the staged row back, the append
// records a permanent rowGap: the next model write is refused before writing
// archive bytes, and a restart reopens the chat cleanly.
func TestUndoFailureLeavesModelRowGapUntilRestart(t *testing.T) {
	dir := t.TempDir()
	s := savingRestart(t, dir, nil)
	t.Cleanup(func() { _ = s.Close() })
	sid := savingNewChat(t, s)

	sessionDir := savingSessionDir(s, sid)
	transcriptPath := filepath.Join(sessionDir, archiveCurrentFile)
	rowsPath := filepath.Join(sessionDir, ordinalRowsFile)
	offsetsPath := filepath.Join(sessionDir, ordinalOffsetsFile)
	require.NoError(t, syscall.Mkfifo(offsetsPath, 0o600),
		"SETUP: a FIFO makes the offsets seek fail after the row is staged")

	store, err := s.archiveStore(sid)
	require.NoError(t, err)
	rec, err := newPayloadRecord(store, ModelAppend{
		Message:        userMsg("failed model window line"),
		ViewMembership: ViewMembershipBoth,
		Source:         EntrySource{Kind: "user"},
		AgentID:        "mia",
	})
	require.NoError(t, err)
	batch := chatSaveBatch{}

	type outcome struct {
		addr ArchiveAddress
		row  *ordinalRow
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		addr, row, appendErr := store.appendIndexed(rec, &batch)
		done <- outcome{addr, row, appendErr}
	}()

	// The row is staged before the offset open blocks on the FIFO.
	deadline := time.Now().Add(savingGuard)
	for {
		info, statErr := os.Stat(rowsPath)
		if statErr == nil && info.Size() > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("SETUP: the staged ordinal row never reached %s", rowsPath)
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Make the undo's rows truncate fail while the staged row file is moved aside.
	savedRows := rowsPath + ".held"
	require.NoError(t, os.Rename(rowsPath, savedRows))
	require.NoError(t, os.Mkdir(rowsPath, 0o700), "SETUP: make the undo truncate fail")

	reader, err := os.OpenFile(offsetsPath, os.O_RDONLY, 0)
	require.NoError(t, err, "SETUP: open the FIFO reader so the offsets open completes")
	var res outcome
	select {
	case res = <-done:
	case <-time.After(savingGuard):
		_ = reader.Close()
		t.Fatal("the failed staging append did not return after the offsets seek failed")
	}
	require.NoError(t, reader.Close())

	require.Error(t, res.err, "the failed staging write must return an error")
	require.ErrorIs(t, res.err, errOrdinalStagingUndo,
		"the returned error must report that the staged row could not be undone: %v", res.err)
	failedBytes := savingReadFile(t, transcriptPath)
	require.Contains(t, string(failedBytes), "failed model window line",
		"SETUP: the archive bytes stay because the undo failed")

	// Repair the filesystem so the store can be used again.
	require.NoError(t, os.Remove(rowsPath))
	require.NoError(t, os.Rename(savedRows, rowsPath))
	require.NoError(t, os.Remove(offsetsPath))

	_, _, nextErr := s.AppendModelMessage(context.Background(), sid, ModelAppend{
		Message:        userMsg("must not append over the gap"),
		ViewMembership: ViewMembershipBoth,
		Source:         EntrySource{Kind: "user"},
		AgentID:        "mia",
	})
	require.Error(t, nextErr, "after an un-undone staging failure the next model write must be refused")
	assert.Contains(t, nextErr.Error(), "archive: model order could not be published",
		"the next model write must fail with the rowGap error: %v", nextErr)
	assert.ErrorIs(t, nextErr, errOrdinalStagingUndo,
		"the rowGap error keeps the staging undo cause: %v", nextErr)
	assert.Equal(t, failedBytes, savingReadFile(t, transcriptPath),
		"the rowGap fence must refuse before writing any new archive bytes")

	reopened := savingRestart(t, dir, s)
	t.Cleanup(func() { _ = reopened.Close() })
	view, viewErr := reopened.WindowView(context.Background(), sid)
	require.NoError(t, viewErr, "a restart must reopen the chat cleanly after the undo failure")
	require.Len(t, view.Live, 1)
	assert.Equal(t, "failed model window line", view.Live[0].Message.Content)
}
