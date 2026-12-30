package session

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// savingGuard is a hang guard for a signal that must arrive or a call that must
// return while a confirmation is held. It is not a latency assertion.
const savingGuard = 5 * time.Second

// savingSyncHold replaces the store's disk confirmation through the approved
// test function. The first call whose file name matches is held until release;
// every call then lets the real sync run.
type savingSyncHold struct {
	match   func(name string) bool
	once    sync.Once
	held    chan string
	release chan struct{}
}

func newSavingSyncHold(match func(string) bool) *savingSyncHold {
	return &savingSyncHold{match: match, held: make(chan string, 1), release: make(chan struct{})}
}

func (h *savingSyncHold) hook(f *os.File) error {
	name := f.Name()
	if h.match(name) {
		first := false
		h.once.Do(func() { first = true })
		if first {
			h.held <- name
			<-h.release
		}
	}
	return nil
}

func (h *savingSyncHold) shut() {
	select {
	case <-h.release:
	default:
		close(h.release)
	}
}

func savingUnderDir(dir string) func(string) bool {
	prefix := filepath.Clean(dir) + string(os.PathSeparator)
	return func(name string) bool {
		clean := filepath.Clean(name)
		return clean == filepath.Clean(dir) || strings.HasPrefix(clean, prefix)
	}
}

// savingSameShardIDs returns want session ids that all map to the same old lock
// shard, starting with base.
func savingSameShardIDs(t *testing.T, base string, want int) []string {
	t.Helper()
	target := u4ShardFor(base)
	out := []string{base}
	for i := 0; len(out) < want && i < 1_000_000; i++ {
		candidate := fmt.Sprintf("chat-neighbour-%d", i)
		if u4ShardFor(candidate) == target {
			out = append(out, candidate)
		}
	}
	require.Len(t, out, want, "failed to find enough distinct chats sharing one old lock shard")
	return out
}

func savingCreateChat(t *testing.T, s *UnifiedStore, parentID, id, day string) string {
	t.Helper()
	meta, err := s.CreateSessionWithID(id, parentID, SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	historyArchiveDay(t, s, id, day)
	return meta.ID
}

type savingViewResult struct {
	view WindowView
	err  error
}

// One chat's disk confirmation is held. Every other chat, including chats that
// share the same old lock shard, must still read and write before it is
// released; after release every healthy write is confirmed.
func TestOneHeldConfirmationDoesNotBlockOtherChats(t *testing.T) {
	for _, tc := range []struct {
		name      string
		otherChat int
	}{
		{name: "four chats", otherChat: 3}, // held chat, two same-shard neighbours, one more
		{name: "ten chats", otherChat: 9},  // held chat, two same-shard neighbours, seven more
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			ctx := context.Background()
			s := savingRestart(t, dir, nil)
			const day = "2026-02-03"
			parentMeta, err := s.NewSession(SessionTypeChat, "webchat", "mia")
			require.NoError(t, err)

			sameShard := savingSameShardIDs(t, "chat-held-a", 3)
			heldSID := savingCreateChat(t, s, parentMeta.ID, sameShard[0], day)
			otherSIDs := make([]string, 0, tc.otherChat)
			otherSIDs = append(otherSIDs, savingCreateChat(t, s, parentMeta.ID, sameShard[1], day))
			otherSIDs = append(otherSIDs, savingCreateChat(t, s, parentMeta.ID, sameShard[2], day))
			for i := 2; i < tc.otherChat; i++ {
				id := fmt.Sprintf("chat-other-%d", i)
				otherSIDs = append(otherSIDs, savingCreateChat(t, s, parentMeta.ID, id, day))
			}
			require.Len(t, otherSIDs, tc.otherChat)
			require.Equal(t, u4ShardFor(heldSID), u4ShardFor(otherSIDs[0]))
			require.Equal(t, u4ShardFor(heldSID), u4ShardFor(otherSIDs[1]))

			// Every chat starts with one readable entry written normally.
			savingAppendModel(t, s, heldSID, userMsg("seed on held chat"), ViewMembershipBoth)
			for _, sid := range otherSIDs {
				savingAppendModel(t, s, sid, userMsg("seed on "+sid), ViewMembershipBoth)
			}

			hold := newSavingSyncHold(savingUnderDir(filepath.Join(s.BaseDir(), heldSID)))
			t.Cleanup(hold.shut)
			s.SetSyncChatFileForTest(hold.hook)

			writeHeld := make(chan error, 1)
			go func() {
				_, _, err := s.AppendModelMessage(context.Background(), heldSID, ModelAppend{
					Message: userMsg("held message"), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "user"}, AgentID: "mia",
				})
				writeHeld <- err
			}()

			select {
			case <-hold.held:
			case err := <-writeHeld:
				require.NoError(t, err)
				t.Fatalf("the chat's write finished without its disk confirmation ever being held; the confirmation seam was not reached")
			case <-time.After(savingGuard):
				t.Fatal("the chat's disk confirmation was never reached while its write was pending")
			}

			// Reading the held chat itself must not wait for its save.
			readHeld := make(chan savingViewResult, 1)
			go func() {
				view, err := s.WindowView(ctx, heldSID)
				readHeld <- savingViewResult{view: view, err: err}
			}()
			select {
			case got := <-readHeld:
				require.NoError(t, got.err)
				require.Len(t, got.view.Live, 2, "the held chat reads its new entry while its save is unconfirmed")
				require.Equal(t, "held message", got.view.Live[1].Message.Content)
			case <-time.After(savingGuard):
				hold.shut()
				<-readHeld
				<-writeHeld
				t.Fatal("reading the held chat blocked on its own unconfirmed save")
			}

			// Each other chat reads and writes while the held confirmation stays open.
			for _, sid := range otherSIDs {
				view, err := s.WindowView(ctx, sid)
				require.NoError(t, err, "chat %s must read while another chat's confirmation is held", sid)
				require.Len(t, view.Live, 1)
				require.Equal(t, "seed on "+sid, view.Live[0].Message.Content)

				done := make(chan error, 1)
				go func(sid string) {
					_, _, err := s.AppendModelMessage(TurnWaitsLater, sid, ModelAppend{
						Message: asstMsg("early write on " + sid), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "agent"}, AgentID: "mia",
					})
					done <- err
				}(sid)
				select {
				case err := <-done:
					require.NoError(t, err, "chat %s must write while another chat's confirmation is held", sid)
				case <-time.After(savingGuard):
					hold.shut()
					<-done
					<-writeHeld
					t.Fatalf("chat %s could not write while chat %s's confirmation was held", sid, heldSID)
				}
			}

			// Release the held confirmation: all healthy cuts finish.
			close(hold.release)
			select {
			case err := <-writeHeld:
				require.NoError(t, err, "the held chat's write must finish once its confirmation is released")
			case <-time.After(savingGuard):
				t.Fatal("the held chat's write did not finish after its confirmation was released")
			}
			for _, sid := range append([]string{heldSID}, otherSIDs...) {
				require.NoError(t, s.WaitSaved(ctx, sid), "healthy cut for %s must finish after release", sid)
			}

			for _, sid := range otherSIDs {
				view, err := s.WindowView(ctx, sid)
				require.NoError(t, err)
				require.Len(t, view.Live, 2)
				require.Equal(t, "early write on "+sid, view.Live[1].Message.Content)
			}
			heldView, err := s.WindowView(ctx, heldSID)
			require.NoError(t, err)
			require.Len(t, heldView.Live, 2)
			require.Equal(t, "held message", heldView.Live[1].Message.Content)

			// The released writes are on disk after a reopen.
			s = savingRestart(t, dir, s)
			for _, sid := range otherSIDs {
				view, err := s.WindowView(ctx, sid)
				require.NoError(t, err)
				require.Len(t, view.Live, 2, "chat %s keeps both entries after reopen", sid)
			}
			view, err := s.WindowView(ctx, heldSID)
			require.NoError(t, err)
			require.Len(t, view.Live, 2, "the held chat keeps both entries after reopen")

			// Planted fault: a stand-in chat call that waits on a held confirmation
			// must be noticed by the same kind of wait check used above.
			blocked := make(chan struct{})
			waiting := make(chan error, 1)
			go func() {
				<-blocked
				waiting <- nil
			}()
			select {
			case <-waiting:
				t.Fatal("the planted waiting stand-in was not noticed by the wait check")
			case <-time.After(100 * time.Millisecond):
			}
			close(blocked)
			<-waiting

			require.NoError(t, s.Close())
		})
	}
}

// A chat whose page index is far behind is being repaired while a disk
// confirmation of that repair is held. Another chat must still be able to
// append before the repair is released.
func TestOneHeldPageRepairDoesNotBlockAnotherChatAppend(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	const day = "2026-02-03"

	metaA, err := s.NewSession(SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	sidA := metaA.ID
	sidB := savingNewChat(t, s)
	historyArchiveDay(t, s, sidA, day)

	savingAppendModel(t, s, sidB, userMsg("seed on b"), ViewMembershipBoth)

	firstAddr, err := s.AppendTranscriptAddressed(sidA, TranscriptEntry{ID: "first", Role: "user", Content: "first message", AgentID: "mia", Timestamp: savingDay()})
	require.NoError(t, err)
	_ = firstAddr
	owner := s.historyOwner(sidA)
	owner.mu.Lock()
	for i := 0; i < 66; i++ {
		_, err := s.AppendTranscriptAddressed(sidA, TranscriptEntry{
			ID: fmt.Sprintf("behind-%03d", i), Role: "user", Content: "behind", AgentID: "mia", Timestamp: savingDay().Add(time.Duration(i) * time.Minute),
		})
		require.NoError(t, err)
	}
	owner.mu.Unlock()
	_, err = s.reconcileChatHistoryIndex(ctx, sidA)
	require.Error(t, err, "the page index fixture must exceed the catch-up limit")

	hold := newSavingSyncHold(savingUnderDir(historyIndexDir(s, sidA)))
	t.Cleanup(hold.shut)
	s.SetSyncChatFileForTest(hold.hook)

	pageDone := make(chan error, 1)
	go func() {
		_, err := s.ReadChatHistoryPage(ctx, sidA, historyOptions(100))
		pageDone <- err
	}()
	select {
	case <-hold.held:
	case err := <-pageDone:
		require.NoError(t, err)
		t.Fatalf("the page repair finished without its disk confirmation ever being held; the confirmation seam was not reached")
	case <-time.After(savingGuard):
		t.Fatal("the page repair's disk confirmation was never reached")
	}

	writeB := make(chan error, 1)
	go func() {
		_, _, err := s.AppendModelMessage(TurnWaitsLater, sidB, ModelAppend{
			Message: asstMsg("b while a page held"), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "agent"}, AgentID: "mia",
		})
		writeB <- err
	}()
	select {
	case err := <-writeB:
		require.NoError(t, err, "chat B must append while chat A's page repair holds a disk confirmation")
	case <-time.After(savingGuard):
		hold.shut()
		<-writeB
		<-pageDone
		t.Fatal("chat B's append was blocked while chat A's page repair held a disk confirmation")
	}

	close(hold.release)
	select {
	case err := <-pageDone:
		require.NoError(t, err, "chat A's page repair must finish after its confirmation is released")
	case <-time.After(savingGuard):
		t.Fatal("chat A's page repair did not finish after its confirmation was released")
	}
	require.NoError(t, s.WaitSaved(ctx, sidB))
	require.NoError(t, s.WaitSaved(ctx, sidA))

	page := historyRead(t, s, sidA, historyOptions(100))
	require.Len(t, page.Entries, 67)
	require.Equal(t, "first", page.Entries[0].Entry.ID)
	for i := 0; i < 66; i++ {
		require.Equal(t, fmt.Sprintf("behind-%03d", i), page.Entries[i+1].Entry.ID, "repaired page order entry %d", i)
	}
	viewB, err := s.WindowView(ctx, sidB)
	require.NoError(t, err)
	require.Len(t, viewB.Live, 2)
	require.Equal(t, "b while a page held", viewB.Live[1].Message.Content)
	require.NoError(t, s.Close())
}
