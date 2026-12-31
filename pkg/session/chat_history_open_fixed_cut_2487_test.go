package session

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// #2487: an open beyond the 64-line overlay must return its fixed, confirmed
// slice even while canonical saves admitted after capture hold the page queue.
func TestChatHistoryPage_OverflowOpenCompletesAtCapturedCutDespiteLaterSaves(t *testing.T) {
	s := newTestStore(t)
	sid, day := historyLiveChat(t, s)
	other, otherDay := historyLiveChat(t, s)
	settleChatPages(t, s, sid)
	settleChatPages(t, s, other)
	archivePath := func(id string) string { return filepath.Join(savingSessionDir(s, id), archiveCurrentFile) }
	checkpointPath := filepath.Join(historyIndexPath(savingSessionDir(s, sid)), "checkpoint.json")
	published, err := os.ReadFile(checkpointPath)
	require.NoError(t, err, "settled baseline checkpoint")

	early := newSavingSyncHold(func(path string) bool { return path == archivePath(sid) })
	late := newSavingSyncHold(func(path string) bool { return path == archivePath(other) })
	s.SetSyncChatFileForTest(func(f *os.File, syncFn func() error) error {
		if f.Name() == archivePath(other) {
			return late.hook(f, syncFn)
		}
		return early.hook(f, syncFn)
	})
	t.Cleanup(func() {
		early.shut()
		late.shut()
		s.SetSyncChatFileForTest(nil)
	})

	appendLine := func(id, entryID, text string, at time.Time) {
		t.Helper()
		address, appendErr := s.AppendTranscriptAddressedContext(TurnWaitsLater, id, TranscriptEntry{
			ID: entryID, Content: text, Timestamp: at, Role: "user", AgentID: "mia", ViewMembership: ViewMembershipChat,
		})
		require.NoError(t, appendErr, "admit %s", entryID)
		require.NotNil(t, address, "canonical address for %s", entryID)
	}
	const count, limit = 65, 40 // just beyond the overlay; ask only for a recent slice
	var wantIDs, wantText []string
	for i := 1; i <= count; i++ {
		id, text := fmt.Sprintf("captured-%02d", i), fmt.Sprintf("captured line %02d", i)
		appendLine(sid, id, text, day.Add(time.Duration(i+1)*time.Second))
		if i > count-limit {
			wantIDs, wantText = append(wantIDs, id), append(wantText, text)
		}
	}
	historyWaitHeld(t, early)

	captured := make(chan chatHistoryReadEvent, 1)
	resume := make(chan struct{})
	releaseRead := sync.OnceFunc(func() { close(resume) })
	var captureOnce sync.Once
	old := chatHistoryReadHook
	chatHistoryReadHook = func(ctx context.Context, event chatHistoryReadEvent) error {
		if event.SessionID == sid && event.Scope == "page" && event.Phase == "cut_captured" {
			captureOnce.Do(func() {
				captured <- event
				select {
				case <-resume:
				case <-ctx.Done():
				}
			})
		}
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var page ChatHistoryPage
	var readErr error
	go func() {
		defer close(done)
		page, readErr = s.ReadChatHistoryPage(ctx, sid, historyOptions(limit))
	}()
	t.Cleanup(func() {
		cancel()
		releaseRead()
		early.shut()
		late.shut()
		select {
		case <-done:
			chatHistoryReadHook = old
		case <-time.After(savingGuard):
			t.Error("opening goroutine did not drain after cancellation and both sync releases")
		}
	})
	select {
	case event := <-captured:
		require.Equal(t, sid, event.Cut.SessionID(), "actual read captured the existing chat")
		require.NotEmpty(t, event.Cut.Generation(), "capture pinned a published generation")
		t.Logf("observed real page cut after admitting %d open lines, before either later append", count)
	case <-done:
		t.Fatalf("fixture: page returned before its fixed cut was observed: %v", readErr)
	case <-time.After(savingGuard):
		t.Fatal("fixture: read never reached its real cut")
	}

	// The earlier sync stays parked until unrelated canonical work is queued.
	// This leaves no publication turn between the early and late confirmations.
	appendLine(other, "unrelated-late", "later line in the other chat", otherDay.Add(time.Minute))
	early.shut()
	select {
	case path := <-late.held:
		require.Equal(t, archivePath(other), path, "park the other chat's real canonical file sync")
	case <-time.After(savingGuard):
		t.Fatal("fixture: later unrelated append never reached its canonical sync")
	}
	historyWaitSaved(t, s, sid) // No same-chat post-cut line has been admitted yet.
	stillPublished, err := os.ReadFile(checkpointPath)
	require.NoError(t, err)
	require.Equal(t, published, stillPublished, "captured cut confirmed but still exceeds the unpublished overlay")
	appendLine(sid, "same-chat-late", "later pending line in the original chat", day.Add(2*time.Minute))
	t.Log("captured canonical lines confirmed; checkpoint unchanged; later unrelated archive sync held with a later same-chat line admitted behind it")

	releaseRead()
	select {
	case <-done:
		require.NoError(t, readErr, "confirmed cut must open while later sync remains parked")
		require.Equal(t, wantIDs, historyIDs(page), "newest 40 from the captured cut in order, exactly once; exclude later pending writes")
		var gotText []string
		if len(page.Entries) > 0 {
			gotText = make([]string, len(page.Entries))
			for i, row := range page.Entries {
				gotText[i] = row.Entry.Content
			}
		}
		require.Equal(t, wantText, gotText, "retain the whole captured transcript bodies")
	case <-time.After(savingGuard):
		t.Fatal("open did not return its confirmed captured cut while the post-cut unrelated canonical sync remained held")
	}

	late.shut()
	historyWaitSaved(t, s, other)
	historyWaitSaved(t, s, sid)
}
