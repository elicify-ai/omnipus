package session

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// RULING-B (P/RULING-B.md): "A refused save, also in the middle of reading:
// only the confirmed part plus the known error, never 'index damaged'". The
// same rule covers the backlog border (addition of the brief, item 11): with
// more than 64 confirmed lines not yet in the page and the next save refused,
// the reader gets the last published page plus the known save error, never an
// endless wait.
//
// Oracle: ChatSaveRefusedReply / IsChatSaveRefused (the known error), the
// acceptance order of the appends (the confirmed part), and the absence of
// ErrChatHistoryUnavailable ("index damaged"). Only the disk confirmation is
// faked, through the approved SetSyncChatFileForTest hook.

// historyCanonicalRefusal refuses the next canonical confirmation of one chat
// (never the derived page index), and reports when it refused.
func historyCanonicalRefusal(t *testing.T, s *UnifiedStore, sid string, refusal error) <-chan struct{} {
	t.Helper()
	sessionUnder := savingUnderDir(savingSessionDir(s, sid))
	indexUnder := savingUnderDir(historyIndexDir(s, sid))
	hit := make(chan struct{})
	var once sync.Once
	s.SetSyncChatFileForTest(func(f *os.File, syncFn func() error) error {
		if sessionUnder(f.Name()) && !indexUnder(f.Name()) {
			once.Do(func() { close(hit) })
			return refusal
		}
		return syncFn()
	})
	t.Cleanup(func() { s.SetSyncChatFileForTest(nil) })
	return hit
}

func historyRequireKnownRefusal(t *testing.T, err, refusal error, where string) {
	t.Helper()
	require.Error(t, err, "%s must report the known save error", where)
	require.True(t, IsChatSaveRefused(err), "%s must report the refused save, got: %v", where, err)
	require.True(t, errors.Is(err, refusal), "%s must carry the refusal cause, got: %v", where, err)
	require.False(t, errors.Is(err, ErrChatHistoryUnavailable),
		"%s must never degrade to 'index damaged': %v", where, err)
}

// TestChatHistoryPage_RefusedSaveServesConfirmedPart (brief item 5a): a save
// refused before the read; the page holds the confirmed part and the known
// error, and returns at once.
func TestChatHistoryPage_RefusedSaveServesConfirmedPart(t *testing.T) {
	s := newTestStore(t)
	sid, day := historyLiveChat(t, s)
	settleChatPages(t, s, sid)

	refusal := errors.New("planted chat confirmation refusal")
	hit := historyCanonicalRefusal(t, s, sid, refusal)
	_, err := s.AppendTranscriptAddressed(sid, TranscriptEntry{
		ID: "refused-line", Role: "user", Content: "never confirmed", AgentID: "mia",
		Timestamp: day.Add(time.Minute), ViewMembership: ViewMembershipChat,
	})
	historyRequireKnownRefusal(t, err, refusal, "the writer")
	select {
	case <-hit:
	default:
		t.Fatal("SETUP: the refusal hook was never reached")
	}

	page, readErr := historyReadWithin(t, s, sid, historyOptions(40), savingGuard)
	historyRequireKnownRefusal(t, readErr, refusal, "the page reader")
	require.Equal(t, []string{"seed-1", "seed-2"}, historyIDs(page),
		"the confirmed part is served whole; the refused line is not on it")
}

// TestChatHistoryPage_RefusedSaveInTheMiddleOfReading (brief item 5b): the
// save is refused while a page read is paused at its cut; the read still ends
// with the confirmed part and the known error, never an endless wait and never
// 'index damaged'.
func TestChatHistoryPage_RefusedSaveInTheMiddleOfReading(t *testing.T) {
	s := newTestStore(t)
	sid, day := historyLiveChat(t, s)
	settleChatPages(t, s, sid)

	gate := make(chan struct{})
	captured := make(chan struct{})
	var gateOnce, captureOnce sync.Once
	release := func() { gateOnce.Do(func() { close(gate) }) }
	old := chatHistoryReadHook
	chatHistoryReadHook = func(_ context.Context, e chatHistoryReadEvent) error {
		if e.Scope == "page" && e.Phase == "cut_captured" {
			captureOnce.Do(func() {
				close(captured)
				<-gate
			})
		}
		return nil
	}
	t.Cleanup(func() {
		release()
		chatHistoryReadHook = old
	})

	type pageResult struct {
		page ChatHistoryPage
		err  error
	}
	result := make(chan pageResult, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), savingGuard)
		defer cancel()
		page, readErr := s.ReadChatHistoryPage(ctx, sid, historyOptions(40))
		result <- pageResult{page: page, err: readErr}
	}()
	select {
	case <-captured:
	case <-time.After(savingGuard):
		t.Fatal("the read never reached its cut")
	}

	refusal := errors.New("planted chat confirmation refusal")
	hit := historyCanonicalRefusal(t, s, sid, refusal)
	_, err := s.AppendTranscriptAddressed(sid, TranscriptEntry{
		ID: "refused-mid-read", Role: "user", Content: "never confirmed", AgentID: "mia",
		Timestamp: day.Add(time.Minute), ViewMembership: ViewMembershipChat,
	})
	historyRequireKnownRefusal(t, err, refusal, "the writer during the read")
	select {
	case <-hit:
	default:
		t.Fatal("SETUP: the refusal hook was never reached")
	}

	release()
	var paused pageResult
	select {
	case paused = <-result:
	case <-time.After(savingGuard):
		t.Fatal("the page read never ended after the refused save (endless wait)")
	}
	historyRequireKnownRefusal(t, paused.err, refusal, "the page reader")
	require.Equal(t, []string{"seed-1", "seed-2"}, historyIDs(paused.page),
		"the confirmed part is served whole; the refused line is not on it")
}

// TestChatHistoryPage_RefusedSaveWithConfirmedBacklog (brief item 11): more
// than 64 confirmed lines are not yet in the page (their page publication was
// refused) and the next save is refused. The reader gets the last published
// page plus the known save error, and returns at once — no endless wait, no
// rebuild, no 'index damaged'.
func TestChatHistoryPage_RefusedSaveWithConfirmedBacklog(t *testing.T) {
	s := newTestStore(t)
	sid, day := historyLiveChat(t, s)
	settleChatPages(t, s, sid)

	// 70 confirmed canonical lines are behind the published page: their bytes
	// are in the archive (real append and fsync), only derived publication is
	// bypassed. The published page still ends at the two seeds.
	historyUnpublishedArchive(t, s, sid, 70)

	// The next save is refused.
	refusal := errors.New("planted chat confirmation refusal")
	hit := historyCanonicalRefusal(t, s, sid, refusal)
	_, err := s.AppendTranscriptAddressed(sid, TranscriptEntry{
		ID: "refused-after-backlog", Role: "user", Content: "never confirmed", AgentID: "mia",
		Timestamp: day.Add(2 * time.Minute), ViewMembership: ViewMembershipChat,
	})
	historyRequireKnownRefusal(t, err, refusal, "the writer")
	select {
	case <-hit:
	default:
		t.Fatal("SETUP: the refusal hook was never reached")
	}

	page, readErr := historyReadWithin(t, s, sid, historyOptions(40), savingGuard)
	historyRequireKnownRefusal(t, readErr, refusal, "the page reader")
	require.Equal(t, []string{"seed-1", "seed-2"}, historyIDs(page),
		"the reader gets the last published page, not a rebuild and not an endless wait")
}
