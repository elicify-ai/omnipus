package session

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// #2487: an already confirmed chat whose page is queued starts a live read.
// A different chat's save, admitted only after this open starts, cannot turn
// it into a wait for derived publication.
func TestChatHistoryPage_QueuedConfirmedOpenDoesNotWaitForLaterOtherChat(t *testing.T) {
	s := newTestStore(t)
	sid, day := historyLiveChat(t, s)
	other, otherDay := historyLiveChat(t, s)
	settleChatPages(t, s, sid)
	settleChatPages(t, s, other)
	archive, err := s.archiveStore(sid)
	require.NoError(t, err)

	// The actual saver leaves this page queued when the publication owner is
	// busy. Holding only the owner permits all canonical saves to finish.
	owner := s.historyOwner(sid)
	owner.mu.Lock()
	unlockOwner := sync.OnceFunc(owner.mu.Unlock)
	t.Cleanup(unlockOwner)
	indexDir := historyIndexDir(s, sid)
	published := historyTree(t, indexDir)
	require.Contains(t, published, "checkpoint.json", "fixture: a real published seed page")
	const count, limit = 65, 40 // Cross one live chunk; use the normal recent page size.
	var wantIDs, wantBodies []string
	for i := 1; i <= count; i++ {
		id, body := fmt.Sprintf("queued-%02d", i), fmt.Sprintf("confirmed queued line %02d", i)
		_, appendErr := s.AppendTranscriptAddressedContext(TurnWaitsLater, sid, TranscriptEntry{
			ID: id, Content: body, Role: "user", AgentID: "mia", ViewMembership: ViewMembershipChat,
			Timestamp: day.Add(time.Duration(i+1) * time.Second),
		})
		require.NoError(t, appendErr, "fixture: real append %d", i)
		if i > count-limit {
			wantIDs, wantBodies = append(wantIDs, id), append(wantBodies, body)
		}
	}
	historyWaitSaved(t, s, sid)

	assertOnlyDerivedWork := func() {
		t.Helper()
		s.saver.mu.Lock()
		defer s.saver.mu.Unlock()
		state := s.saver.chats[archive]
		require.NotNil(t, state)
		require.NotNil(t, state.page, "fixture: the real saver queued derived work")
		require.False(t, state.pageBusy, "fixture: publication cannot acquire the held owner")
		for _, chat := range s.saver.chats {
			require.Equal(t, chat.accepted, chat.confirmed, "fixture: no canonical save queued or in flight")
			require.Nil(t, chat.failure, "fixture: all saves are healthy at the open")
		}
	}
	assertOnlyDerivedWork()
	require.Equal(t, published, historyTree(t, indexDir), "fixture: the captured rows have not been published")

	latePath := filepath.Join(savingSessionDir(s, other), archiveCurrentFile)
	late := newSavingSyncHold(func(path string) bool { return path == latePath })
	s.SetSyncChatFileForTest(late.hook)
	t.Cleanup(func() {
		late.shut()
		s.SetSyncChatFileForTest(nil)
	})

	entered, resume := make(chan string, 1), make(chan struct{})
	resumeReader := sync.OnceFunc(func() { close(resume) })
	var first sync.Once
	ctx, cancel := context.WithCancel(context.Background())
	rendezvous := func(path string) {
		first.Do(func() {
			entered <- path
			select {
			case <-resume:
			case <-ctx.Done():
			}
		})
	}
	oldReadHook := chatHistoryReadHook
	chatHistoryReadHook = func(_ context.Context, e chatHistoryReadEvent) error {
		if e.Scope == "page" && e.Phase == "cut_captured" && e.Cut.SessionID() == sid && e.Cut.Generation() != "" {
			rendezvous("pinned page cut")
		}
		return nil
	}
	readContext := WithChatHistoryReadPreparation(ctx, func(wait func() error) error {
		rendezvous("preparation wait")
		return wait()
	}, func() {})
	done := make(chan struct{})
	var page ChatHistoryPage
	var readErr error
	go func() {
		defer close(done)
		page, readErr = s.ReadChatHistoryPage(readContext, sid, historyOptions(limit))
	}()
	t.Cleanup(func() {
		cancel()
		resumeReader()
		unlockOwner()
		late.shut()
		select {
		case <-done:
			chatHistoryReadHook = oldReadHook
		case <-time.After(savingGuard):
			t.Error("opening goroutine did not drain after releasing both barriers")
		}
	})
	select {
	case path := <-entered:
		assertOnlyDerivedWork()
		t.Logf("observed %s with %d already-confirmed unpublished rows and no canonical saves waiting", path, count)
	case <-done:
		t.Fatalf("fixture: reader returned before any cut or preparation-wait event: %v", readErr)
	case <-time.After(savingGuard):
		t.Fatal("fixture: no real cut or preparation-wait event arrived")
	}
	_, err = s.AppendTranscriptAddressedContext(TurnWaitsLater, other, TranscriptEntry{
		ID: "other-after-queued-open", Content: "another chat after the open started", Role: "user", AgentID: "mia",
		ViewMembership: ViewMembershipChat, Timestamp: otherDay.Add(time.Minute),
	})
	require.NoError(t, err)
	select {
	case path := <-late.held:
		require.Equal(t, latePath, path, "fixture: real unrelated canonical sync is parked")
	case <-time.After(savingGuard):
		t.Fatal("fixture: unrelated canonical sync did not reach its barrier")
	}
	unlockOwner()
	t.Log("unrelated save admitted and parked after opening began; publication owner released before resuming the reader")
	resumeReader()
	select {
	case <-done:
		require.NoError(t, readErr, "queued confirmed history must open while the unrelated save remains parked")
		require.Equal(t, sid, page.SessionID)
		require.Equal(t, wantIDs, historyIDs(page), "the captured 40 newest rows in order and without duplicates")
		gotBodies := make([]string, 0, len(page.Entries))
		for _, row := range page.Entries {
			gotBodies = append(gotBodies, row.Entry.Content)
		}
		require.Equal(t, wantBodies, gotBodies, "the complete captured bodies, not an older published slice")
	case <-time.After(savingGuard):
		t.Error("queued confirmed history did not open while the later unrelated canonical sync remained held")
	}
	require.Equal(t, published, historyTree(t, indexDir), "the reader did not publish or rewrite a derived file")
	late.shut()
	historyWaitSaved(t, s, other)
}
