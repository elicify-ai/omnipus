package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/memory"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

func savingCheckpointEnd(s *UnifiedStore, sid, day string) (int64, bool) {
	b, err := os.ReadFile(filepath.Join(historyIndexDir(s, sid), "checkpoint.json"))
	if err != nil {
		return 0, false
	}
	var cp historyCheckpoint
	if json.Unmarshal(b, &cp) != nil {
		return 0, false
	}
	end, ok := cp.ArchiveEnds[day]
	return end, ok
}

type savingPageWaiter interface {
	WaitChatPagesForTest(ctx context.Context, sessionID string) error
}

func savingWaitChatPages(t *testing.T, s *UnifiedStore, sid string, timeout time.Duration) bool {
	t.Helper()
	waiter, ok := any(s).(savingPageWaiter)
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	require.NoError(t, waiter.WaitChatPagesForTest(ctx, sid), "waiting for this chat's page publication to finish")
	return true
}

func savingWaitPublishedEnd(t *testing.T, s *UnifiedStore, sid, day string, want int64) {
	t.Helper()
	if savingWaitChatPages(t, s, sid, savingGuard) {
		end, ok := savingCheckpointEnd(s, sid, day)
		require.True(t, ok && end == want, "published page index must cover the confirmed transcript end (got %d, present %v, want %d)", end, ok, want)
		return
	}
	require.Eventually(t, func() bool {
		end, ok := savingCheckpointEnd(s, sid, day)
		return ok && end == want
	}, savingGuard, 10*time.Millisecond, "published page index must cover the confirmed transcript end")
}

func savingPendingWaiters(s *UnifiedStore, sid string) int {
	s.saver.mu.Lock()
	defer s.saver.mu.Unlock()
	total := 0
	for _, st := range s.saver.chats {
		if st.store.sessionID != sid {
			continue
		}
		for cut, n := range st.waiters {
			if cut > st.confirmed {
				total += n
			}
		}
	}
	return total
}

func savingChatPending(s *UnifiedStore, sid string) bool {
	s.saver.mu.Lock()
	defer s.saver.mu.Unlock()
	for _, st := range s.saver.chats {
		if st.store.sessionID == sid {
			return len(st.pending) > 0
		}
	}
	return false
}

func savingCutConfirmed(s *UnifiedStore, sid string) bool {
	s.saver.mu.Lock()
	defer s.saver.mu.Unlock()
	for _, st := range s.saver.chats {
		if st.store.sessionID == sid && st.accepted == st.confirmed && len(st.pending) == 0 {
			return true
		}
	}
	return false
}

// A confirmed cut whose page publication met a busy page reader must still be
// published afterwards, without any new entry.
func TestConfirmedCutPublishesPageAfterBusyReader(t *testing.T) {
	dir := t.TempDir()
	s := savingRestart(t, dir, nil)
	const day = "2026-02-03"
	sid := savingNewChat(t, s)
	transcript := filepath.Join(savingSessionDir(s, sid), archiveCurrentFile)

	_, err := s.AppendTranscriptAddressed(sid, TranscriptEntry{
		ID: "first", Role: "user", Content: "first message", AgentID: "mia", Timestamp: savingDay(),
	})
	require.NoError(t, err)
	info, err := os.Stat(transcript)
	require.NoError(t, err)
	savingWaitPublishedEnd(t, s, sid, day, info.Size())

	owner := s.historyOwner(sid)
	locked := true
	defer func() {
		if locked {
			owner.mu.Unlock()
		}
	}()
	owner.mu.Lock()

	_, err = s.AppendTranscriptAddressed(sid, TranscriptEntry{
		ID: "second", Role: "user", Content: "second message", AgentID: "mia", Timestamp: savingDay().Add(time.Minute),
	})
	require.NoError(t, err, "a confirmed cut must not wait for a busy page reader")

	require.Eventually(t, func() bool {
		return savingCutConfirmed(s, sid)
	}, savingGuard, 5*time.Millisecond, "the confirmed cut must be ready for page publication while the reader holds the page")
	s.saver.publishOnePage()

	owner.mu.Unlock()
	locked = false

	info, err = os.Stat(transcript)
	require.NoError(t, err)
	savingWaitPublishedEnd(t, s, sid, day, info.Size())
	page := historyRead(t, s, sid, historyOptions(100))
	require.Equal(t, []string{"first", "second"}, historyIDs(page))
	require.NoError(t, s.Close())
}

type savingRoundPageResult struct {
	page ChatHistoryPage
	err  error
}

// Page reads of a chat must not hang while that chat's deletion waits for the
// drive.
func TestPageReadReturnsWhileDeleteWaitsForDrive(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	const day = "2026-02-03"
	sid := savingNewChat(t, s)
	transcript := filepath.Join(savingSessionDir(s, sid), archiveCurrentFile)

	_, err := s.AppendTranscriptAddressed(sid, TranscriptEntry{
		ID: "first", Role: "user", Content: "first message", AgentID: "mia", Timestamp: savingDay(),
	})
	require.NoError(t, err)
	info, err := os.Stat(transcript)
	require.NoError(t, err)
	savingWaitPublishedEnd(t, s, sid, day, info.Size())

	hold := newSavingSyncHold(savingUnderDir(savingSessionDir(s, sid)))
	t.Cleanup(hold.shut)
	s.SetSyncChatFileForTest(hold.hook)

	appendDone := make(chan error, 1)
	go func() {
		_, appendErr := s.AppendTranscriptAddressed(sid, TranscriptEntry{
			ID: "second", Role: "user", Content: "second message", AgentID: "mia", Timestamp: savingDay().Add(time.Minute),
		})
		appendDone <- appendErr
	}()
	select {
	case <-hold.held:
	case <-time.After(savingGuard):
		hold.shut()
		t.Fatal("the confirmation for the second append was never held")
	}

	deleteDone := make(chan error, 1)
	go func() { deleteDone <- s.DeleteSession(sid) }()
	require.Eventually(t, func() bool {
		return savingPendingWaiters(s, sid) >= 2
	}, savingGuard, 5*time.Millisecond, "the deletion must be waiting for the held save before the page read starts")

	readDone := make(chan savingRoundPageResult, 1)
	go func() {
		page, readErr := s.ReadChatHistoryPage(ctx, sid, historyOptions(100))
		readDone <- savingRoundPageResult{page: page, err: readErr}
	}()
	select {
	case res := <-readDone:
		require.NoError(t, res.err)
		require.Equal(t, []string{"first", "second"}, historyIDs(res.page))
	case <-time.After(savingGuard):
		hold.shut()
		select {
		case <-deleteDone:
		case <-time.After(savingGuard):
		}
		select {
		case <-readDone:
		case <-time.After(savingGuard):
		}
		select {
		case <-appendDone:
		case <-time.After(savingGuard):
		}
		t.Fatal("page read hung while the chat's deletion waited for the drive")
	}

	hold.shut()
	select {
	case err := <-appendDone:
		require.NoError(t, err)
	case <-time.After(savingGuard):
		t.Fatal("the held append did not finish after release")
	}
	select {
	case err := <-deleteDone:
		require.NoError(t, err)
	case <-time.After(savingGuard):
		t.Fatal("the deletion did not finish after the save was released")
	}
	_, statErr := os.Stat(savingSessionDir(s, sid))
	require.True(t, errors.Is(statErr, os.ErrNotExist), "the deleted chat directory must be gone")
	require.NoError(t, s.Close())
}

// After deletion, no late page publication may bring any part of the chat back
// and no "index unavailable" line may be logged for it.
func TestDeletedChatHasNoLatePagePublication(t *testing.T) {
	dir := t.TempDir()
	s := savingRestart(t, dir, nil)
	const day = "2026-02-03"
	sidA := savingNewChat(t, s)
	sidB := savingNewChat(t, s)

	_, err := s.AppendTranscriptAddressed(sidA, TranscriptEntry{
		ID: "a-first", Role: "user", Content: "a baseline", AgentID: "mia", Timestamp: savingDay(),
	})
	require.NoError(t, err)
	infoA, err := os.Stat(filepath.Join(savingSessionDir(s, sidA), archiveCurrentFile))
	require.NoError(t, err)
	savingWaitPublishedEnd(t, s, sidA, day, infoA.Size())

	logs := savingRound4CaptureLogs(t, slog.LevelWarn)

	heldA := make(chan struct{}, 1)
	heldB := make(chan struct{}, 1)
	relA := make(chan struct{})
	relB := make(chan struct{})
	var onceA, onceB, releaseAOnce, releaseBOnce sync.Once
	releaseA := func() { releaseAOnce.Do(func() { close(relA) }) }
	releaseB := func() { releaseBOnce.Do(func() { close(relB) }) }
	t.Cleanup(func() { releaseA(); releaseB() })
	matchA := savingUnderDir(savingSessionDir(s, sidA))
	matchB := savingUnderDir(savingSessionDir(s, sidB))
	s.SetSyncChatFileForTest(func(f *os.File, syncFn func() error) error {
		name := f.Name()
		if matchA(name) {
			onceA.Do(func() {
				heldA <- struct{}{}
				<-relA
			})
		}
		if matchB(name) {
			onceB.Do(func() {
				heldB <- struct{}{}
				<-relB
			})
		}
		return syncFn()
	})

	appendA := make(chan error, 1)
	go func() {
		_, appendErr := s.AppendTranscriptAddressed(sidA, TranscriptEntry{
			ID: "a-second", Role: "user", Content: "a second", AgentID: "mia", Timestamp: savingDay().Add(time.Minute),
		})
		appendA <- appendErr
	}()
	select {
	case <-heldA:
	case <-time.After(savingGuard):
		releaseA()
		t.Fatal("chat A's confirmation was never held")
	}

	appendB := make(chan error, 1)
	go func() {
		_, appendErr := s.AppendTranscriptAddressed(sidB, TranscriptEntry{
			ID: "b-first", Role: "user", Content: "b first", AgentID: "mia", Timestamp: savingDay().Add(2 * time.Minute),
		})
		appendB <- appendErr
	}()
	require.Eventually(t, func() bool {
		return savingChatPending(s, sidB)
	}, savingGuard, 5*time.Millisecond, "chat B must be pending while chat A's confirmation is held")

	releaseA()
	select {
	case <-heldB:
	case <-time.After(savingGuard):
		releaseB()
		t.Fatal("chat B's confirmation was never reached while chat A's page stayed ready")
	}
	select {
	case appendErr := <-appendA:
		require.NoError(t, appendErr)
	case <-time.After(savingGuard):
		releaseB()
		t.Fatal("chat A's append did not finish")
	}

	require.NoError(t, s.DeleteSession(sidA), "deleting a chat with a confirmed page-ready cut must succeed")
	_, statErr := os.Stat(savingSessionDir(s, sidA))
	require.True(t, errors.Is(statErr, os.ErrNotExist), "the deleted chat directory must be gone before the worker resumes")

	releaseB()
	select {
	case appendErr := <-appendB:
		require.NoError(t, appendErr)
	case <-time.After(savingGuard):
		t.Fatal("chat B's append did not finish after release")
	}
	infoB, err := os.Stat(filepath.Join(savingSessionDir(s, sidB), archiveCurrentFile))
	require.NoError(t, err)
	savingWaitPublishedEnd(t, s, sidB, day, infoB.Size())

	for _, record := range savingRound4RecordsForSession(t, logs, sidA) {
		require.NotEqual(t, "chat history: derived index unavailable", record["msg"],
			"a deleted chat must not log a derived-index unavailable line")
	}
	_, statErr = os.Stat(savingSessionDir(s, sidA))
	require.True(t, errors.Is(statErr, os.ErrNotExist), "no late publication may bring the deleted chat back")
	require.NoError(t, s.Close())
}

type savingRound4LogBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *savingRound4LogBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *savingRound4LogBuffer) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func savingRound4CaptureLogs(t *testing.T, level slog.Level) *savingRound4LogBuffer {
	t.Helper()
	l := new(savingRound4LogBuffer)
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(l, &slog.HandlerOptions{Level: level})))
	t.Cleanup(func() { slog.SetDefault(old) })
	slog.Log(context.Background(), level, "saving log capture positive control", "saving_control", "yes")
	records := savingRound4DecodeLogs(t, l)
	require.Len(t, records, 1, "the capture must see a real record at the chosen level before trusting an empty result")
	require.Equal(t, "yes", records[0]["saving_control"])
	return l
}

func savingRound4DecodeLogs(t *testing.T, l *savingRound4LogBuffer) []map[string]any {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewBufferString(l.text()))
	decoder.UseNumber()
	var out []map[string]any
	for {
		var record map[string]any
		err := decoder.Decode(&record)
		if errors.Is(err, io.EOF) {
			return out
		}
		require.NoError(t, err)
		out = append(out, record)
	}
}

func savingRound4RecordsForSession(t *testing.T, l *savingRound4LogBuffer, sid string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, record := range savingRound4DecodeLogs(t, l) {
		for _, value := range record {
			if str, ok := value.(string); ok && str == sid {
				out = append(out, record)
				break
			}
		}
	}
	return out
}

func savingRound4HasNumber(record map[string]any, want int64) bool {
	for _, value := range record {
		if n, ok := value.(json.Number); ok {
			if got, err := n.Int64(); err == nil && got == want {
				return true
			}
		}
	}
	return false
}

// A successful first-open repair logs one line carrying the chat id, the bytes
// cut and the lines cut, with no chat contents in it.
func TestRepairAtFirstOpenLogsCountsWithoutContent(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)
	const earlierSecret = "EARLIER-CONTENT-MARKER-4471"
	const cutSecret = "CUT-CONTENT-MARKER-4471"

	seed0 := savingAppendModel(t, s, sid, userMsg(earlierSecret), ViewMembershipBoth)
	seed1 := savingAppendModel(t, s, sid, asstMsg("a0"), ViewMembershipBoth)
	archive, err := s.archiveStore(sid)
	require.NoError(t, err)
	ts := savingDay().Add(90 * time.Minute)
	rec := savingPayloadRecord(t, "msg_cut_line", ViewMembershipBoth, asstMsg(cutSecret), EntrySource{Kind: "agent"}, ts)
	addr, err := archive.Append(rec)
	require.NoError(t, err)
	row := savingPlantRow(t, archive, ordinalRow{Slot: addr, Role: "assistant", TS: ts.Unix()})
	require.Equal(t, 2, row.Ordinal)

	transcriptPath := filepath.Join(savingSessionDir(s, sid), archiveCurrentFile)
	rowsPath := filepath.Join(savingSessionDir(s, sid), ordinalRowsFile)
	before := savingReadFile(t, transcriptPath)
	rowsBefore := savingReadFile(t, rowsPath)
	size := int64(len(before))
	cut := addr.ByteOffset + (size-addr.ByteOffset)/2
	require.NoError(t, os.Truncate(transcriptPath, cut))

	require.NoError(t, s.Close())
	logs := savingRound4CaptureLogs(t, slog.LevelDebug)
	s = savingRestart(t, dir, nil)
	view, err := s.WindowView(ctx, sid)
	require.NoError(t, err, "the torn tail must be repaired on first open")
	require.Equal(t, 2, view.State.Count)
	require.Equal(t, seed0.Addr, view.Live[0].Addr)
	require.Equal(t, seed1.Addr, view.Live[1].Addr)
	transcriptAfter := savingReadFile(t, transcriptPath)
	require.Equal(t, addr.ByteOffset, int64(len(transcriptAfter)), "instrument check: the repair cut the damaged suffix")
	rowsAfter := savingReadFile(t, rowsPath)
	// The test already truncated the transcript to cut; the repair removes the
	// remaining partial transcript bytes and one dangling order row.
	transcriptCut := cut - int64(len(transcriptAfter))
	rowsCut := int64(len(rowsBefore)) - int64(len(rowsAfter))
	wantBytesCut := transcriptCut + rowsCut
	const wantLinesCut = 2

	// The page index may report the damaged chat file in a line of its own.
	// Nothing else may be logged for the chat besides the repair line.
	var records []map[string]any
	for _, line := range savingRound4RecordsForSession(t, logs, sid) {
		encodedLine, err := json.Marshal(line)
		require.NoError(t, err)
		require.NotContains(t, string(encodedLine), cutSecret, "no log line may include cut chat content")
		require.NotContains(t, string(encodedLine), earlierSecret, "no log line may include retained chat content")
		if line["msg"] != healFixUnavailableLog {
			records = append(records, line)
		}
	}
	require.Len(t, records, 1, "first-open repair must log exactly one line for the chat")
	record := records[0]
	require.True(t, savingRound4HasNumber(record, wantBytesCut),
		"the repair line must include the bytes cut (%d = transcript %d + rows %d): %v",
		wantBytesCut, transcriptCut, rowsCut, record)
	require.True(t, savingRound4HasNumber(record, wantLinesCut),
		"the repair line must include the lines cut (%d): %v", wantLinesCut, record)
	encoded, err := json.Marshal(record)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), cutSecret, "repair log must not include cut chat content")
	require.NotContains(t, string(encoded), earlierSecret, "repair log must not include retained chat content")
	require.NoError(t, s.Close())
}

// A failed first-open repair logs one line for the chat, with no chat contents
// in it.
func TestRepairAtFirstOpenFailureLogsOneLineWithoutContent(t *testing.T) {
	dir := t.TempDir()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)
	const secret = "REPAIR-FAILURE-CONTENT-MARKER-4471"
	savingAppendModel(t, s, sid, userMsg(secret), ViewMembershipBoth)

	markPath := filepath.Join(savingSessionDir(s, sid), archiveDayMarkFile)
	require.NoError(t, os.WriteFile(markPath, []byte("not-a-day\n"), 0o600))

	require.NoError(t, s.Close())
	logs := savingRound4CaptureLogs(t, slog.LevelDebug)
	s = savingRestart(t, dir, nil)
	_, err := s.WindowView(context.Background(), sid)
	require.Error(t, err, "first-open repair must refuse an invalid current day")

	records := savingRound4RecordsForSession(t, logs, sid)
	require.Len(t, records, 1, "a failed first-open repair must log exactly one line for the chat")
	encoded, err := json.Marshal(records[0])
	require.NoError(t, err)
	require.NotContains(t, string(encoded), secret, "repair failure log must not include chat contents")
	require.NoError(t, s.Close())
}

// After a refusal, the unconfirmed window state must not be visible to a
// reader.
func TestRefusedWindowStateIsNotVisibleToReader(t *testing.T) {
	s, sid := newEffectsSession(t)
	pk := memory.ProjectionKey{ToolCallID: "call_refused", ArchiveLine: 1}
	before := s.Projection(sid)
	require.NotContains(t, before.Entries, pk)

	s.SetSyncChatFileForTest(func(f *os.File, syncFn func() error) error {
		if savingUnderDir(savingSessionDir(s, sid))(f.Name()) {
			return errors.New("planted meta confirmation refusal")
		}
		return syncFn()
	})
	err := s.SetProjectionState(sid, pk, memory.ProjectionCapped)
	require.Error(t, err)
	require.True(t, IsChatSaveRefused(err), "the meta confirmation refusal must latch the chat: %v", err)

	after := s.Projection(sid)
	require.NotContains(t, after.Entries, pk, "the refused unconfirmed window state must not be visible to a reader")
	require.Equal(t, before, after, "a reader must see only the confirmed window state")
}

func savingRound4RequirePerm(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err, "stat %s", path)
	require.Equal(t, want, info.Mode().Perm(), "permissions of %s", path)
}

func TestChatFolderAndDayFileModes(t *testing.T) {
	t.Run("existing chat", func(t *testing.T) {
		s := newUnifiedStoreForTest(t)
		meta, err := s.NewSession(SessionTypeChat, "webchat", "mia")
		require.NoError(t, err)
		day := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
		setArchiveDay(s, &day)
		_, _, err = s.AppendModelMessage(context.Background(), meta.ID, ModelAppend{
			Message: providers.Message{Role: "user", Content: "day one"}, ViewMembership: ViewMembershipModel,
			Source: EntrySource{Kind: "user"}, AgentID: "mia",
		})
		require.NoError(t, err)
		day = day.AddDate(0, 0, 1)
		setArchiveDay(s, &day)
		_, _, err = s.AppendModelMessage(context.Background(), meta.ID, ModelAppend{
			Message: providers.Message{Role: "assistant", Content: "day two"}, ViewMembership: ViewMembershipModel,
			Source: EntrySource{Kind: "agent"}, AgentID: "mia",
		})
		require.NoError(t, err)
		dir := savingSessionDir(s, meta.ID)
		savingRound4RequirePerm(t, dir, 0o700)
		for _, name := range []string{archiveDayMarkFile, archiveCurrentFile, "2026-03-04.jsonl"} {
			savingRound4RequirePerm(t, filepath.Join(dir, name), 0o600)
		}
	})
	t.Run("first save", func(t *testing.T) {
		s := newUnifiedStoreForTest(t)
		const sid = "chat-first-save-modes"
		day := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
		setArchiveDay(s, &day)
		_, _, err := s.AppendModelMessage(context.Background(), sid, ModelAppend{
			Message: providers.Message{Role: "user", Content: "first"}, ViewMembership: ViewMembershipModel,
			Source: EntrySource{Kind: "user"}, AgentID: "mia",
		})
		require.NoError(t, err)
		dir := savingSessionDir(s, sid)
		savingRound4RequirePerm(t, dir, 0o700)
		for _, name := range []string{archiveDayMarkFile, archiveCurrentFile} {
			savingRound4RequirePerm(t, filepath.Join(dir, name), 0o600)
		}
	})
}
