package session

import (
	"context"
	"errors"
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
	match    func(name string) bool
	once     sync.Once
	held     chan string
	release  chan struct{}
	mu       sync.Mutex
	seen     []string
	heldInfo os.FileInfo
}

func newSavingSyncHold(match func(string) bool) *savingSyncHold {
	return &savingSyncHold{match: match, held: make(chan string, 1), release: make(chan struct{})}
}

func (h *savingSyncHold) hook(f *os.File) error {
	name := f.Name()
	h.mu.Lock()
	h.seen = append(h.seen, name)
	h.mu.Unlock()
	if h.match(name) {
		first := false
		h.once.Do(func() { first = true })
		if first {
			if info, err := f.Stat(); err == nil {
				h.mu.Lock()
				h.heldInfo = info
				h.mu.Unlock()
			}
			h.held <- name
			<-h.release
		}
	}
	return nil
}

func (h *savingSyncHold) confirmedNames() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.seen...)
}

func (h *savingSyncHold) heldFileInfo() os.FileInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.heldInfo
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

type savingAppendResult struct {
	sid  string
	slot ModelSlot
	view WindowView
	err  error
}

// One chat's disk confirmation is held. Every other chat, including chats that
// share the same old lock shard, must still read and write while it is held;
// after release every healthy write is confirmed and its exact entry is on disk.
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
			seedHeld := savingAppendModel(t, s, heldSID, userMsg("seed on held chat"), ViewMembershipBoth)
			seedSlots := make(map[string]ModelSlot, len(otherSIDs))
			for _, sid := range otherSIDs {
				seedSlots[sid] = savingAppendModel(t, s, sid, userMsg("seed on "+sid), ViewMembershipBoth)
			}

			hold := newSavingSyncHold(savingUnderDir(filepath.Join(s.BaseDir(), heldSID)))
			t.Cleanup(hold.shut)
			s.SetSyncChatFileForTest(hold.hook)

			writeHeld := make(chan savingAppendResult, 1)
			go func() {
				slot, view, appendErr := s.AppendModelMessage(context.Background(), heldSID, ModelAppend{
					Message: userMsg("held message"), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "user"}, AgentID: "mia",
				})
				writeHeld <- savingAppendResult{sid: heldSID, slot: slot, view: view, err: appendErr}
			}()

			var heldName string
			select {
			case heldName = <-hold.held:
			case res := <-writeHeld:
				require.NoError(t, res.err)
				t.Fatalf("the chat's write finished without its disk confirmation ever being held; the confirmation seam was not reached")
			case <-time.After(savingGuard):
				t.Fatal("the chat's disk confirmation was never reached while its write was pending")
			}
			require.True(t, savingUnderDir(filepath.Join(s.BaseDir(), heldSID))(heldName), "the held confirmation must be for the held chat's file")

			// Reading the held chat itself must not wait for its save.
			readHeld := make(chan savingViewResult, 1)
			go func() {
				view, viewErr := s.WindowView(ctx, heldSID)
				readHeld <- savingViewResult{view: view, err: viewErr}
			}()
			select {
			case got := <-readHeld:
				require.NoError(t, got.err)
				require.Len(t, got.view.Live, 2, "the held chat reads its new entry while its save is unconfirmed")
				require.Equal(t, "held message", got.view.Live[1].Message.Content)
				require.Equal(t, 1, got.view.Live[1].Ordinal)
				require.Equal(t, "seed on held chat", got.view.Live[0].Message.Content)
				require.Equal(t, seedHeld.Addr, got.view.Live[0].Addr)
			case <-time.After(savingGuard):
				hold.shut()
				t.Fatal("reading the held chat blocked on its own unconfirmed save")
			}

			// Every other chat reads its seed while the held confirmation stays open.
			for _, sid := range otherSIDs {
				view, readErr := s.WindowView(ctx, sid)
				require.NoError(t, readErr, "chat %s must read while another chat's confirmation is held", sid)
				require.Len(t, view.Live, 1)
				require.Equal(t, 0, view.Live[0].Ordinal)
				require.Equal(t, "seed on "+sid, view.Live[0].Message.Content)
				require.Equal(t, seedSlots[sid].Addr, view.Live[0].Addr)
			}

			// All other chats write at the same time while the held confirmation
			// stays open; each early write must return before release.
			earlyDone := make(chan savingAppendResult, len(otherSIDs))
			for _, sid := range otherSIDs {
				go func(sid string) {
					slot, view, appendErr := s.AppendModelMessage(TurnWaitsLater, sid, ModelAppend{
						Message: asstMsg("early write on " + sid), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "agent"}, AgentID: "mia",
					})
					earlyDone <- savingAppendResult{sid: sid, slot: slot, view: view, err: appendErr}
				}(sid)
			}
			earlySlots := make(map[string]ModelSlot, len(otherSIDs))
			for len(earlySlots) < len(otherSIDs) {
				select {
				case res := <-earlyDone:
					require.NoError(t, res.err, "chat %s must write while another chat's confirmation is held", res.sid)
					require.Equal(t, 1, res.slot.Ordinal)
					require.Equal(t, "early write on "+res.sid, res.slot.Message.Content)
					require.Len(t, res.view.Live, 2)
					require.Equal(t, 1, res.view.Live[1].Ordinal)
					require.Equal(t, "early write on "+res.sid, res.view.Live[1].Message.Content)
					require.Equal(t, res.slot.Addr, res.view.Live[1].Addr)
					earlySlots[res.sid] = res.slot
				case <-time.After(savingGuard):
					hold.shut()
					t.Fatalf("an other chat could not write while chat %s's confirmation was held", heldSID)
				}
			}

			// Release the held confirmation: all healthy cuts finish.
			close(hold.release)
			var heldRes savingAppendResult
			select {
			case heldRes = <-writeHeld:
				require.NoError(t, heldRes.err, "the held chat's write must finish once its confirmation is released")
				require.Equal(t, 1, heldRes.slot.Ordinal)
				require.Equal(t, "held message", heldRes.slot.Message.Content)
			case <-time.After(savingGuard):
				t.Fatal("the held chat's write did not finish after its confirmation was released")
			}
			for _, sid := range append([]string{heldSID}, otherSIDs...) {
				require.NoError(t, s.WaitSaved(ctx, sid), "healthy cut for %s must finish after release", sid)
			}

			for _, sid := range otherSIDs {
				view, readErr := s.WindowView(ctx, sid)
				require.NoError(t, readErr)
				require.Len(t, view.Live, 2)
				require.Equal(t, 0, view.Live[0].Ordinal)
				require.Equal(t, "seed on "+sid, view.Live[0].Message.Content)
				require.Equal(t, seedSlots[sid].Addr, view.Live[0].Addr)
				require.Equal(t, 1, view.Live[1].Ordinal)
				require.Equal(t, "early write on "+sid, view.Live[1].Message.Content)
				require.Equal(t, earlySlots[sid].Addr, view.Live[1].Addr)
			}
			heldView, err := s.WindowView(ctx, heldSID)
			require.NoError(t, err)
			require.Len(t, heldView.Live, 2)
			require.Equal(t, 0, heldView.Live[0].Ordinal)
			require.Equal(t, "seed on held chat", heldView.Live[0].Message.Content)
			require.Equal(t, seedHeld.Addr, heldView.Live[0].Addr)
			require.Equal(t, 1, heldView.Live[1].Ordinal)
			require.Equal(t, "held message", heldView.Live[1].Message.Content)
			require.Equal(t, heldRes.slot.Addr, heldView.Live[1].Addr)

			// The released writes are on disk after a reopen with exact content and addresses.
			s = savingRestart(t, dir, s)
			for _, sid := range otherSIDs {
				view, readErr := s.WindowView(ctx, sid)
				require.NoError(t, readErr)
				require.Len(t, view.Live, 2, "chat %s keeps both entries after reopen", sid)
				require.Equal(t, seedSlots[sid].Addr, view.Live[0].Addr)
				require.Equal(t, "seed on "+sid, view.Live[0].Message.Content)
				require.Equal(t, earlySlots[sid].Addr, view.Live[1].Addr)
				require.Equal(t, "early write on "+sid, view.Live[1].Message.Content)
			}
			view, err := s.WindowView(ctx, heldSID)
			require.NoError(t, err)
			require.Len(t, view.Live, 2, "the held chat keeps both entries after reopen")
			require.Equal(t, seedHeld.Addr, view.Live[0].Addr)
			require.Equal(t, heldRes.slot.Addr, view.Live[1].Addr)
			require.Equal(t, "held message", view.Live[1].Message.Content)

			// A wait must not return before its own entry's confirmation is released.
			checkSID := otherSIDs[0]
			hold2 := newSavingSyncHold(savingUnderDir(filepath.Join(s.BaseDir(), checkSID)))
			t.Cleanup(hold2.shut)
			s.SetSyncChatFileForTest(hold2.hook)
			cutWrite := make(chan savingAppendResult, 1)
			go func() {
				slot, view, appendErr := s.AppendModelMessage(context.Background(), checkSID, ModelAppend{
					Message: userMsg("wait for cut"), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "user"}, AgentID: "mia",
				})
				cutWrite <- savingAppendResult{sid: checkSID, slot: slot, view: view, err: appendErr}
			}()
			select {
			case <-hold2.held:
			case res := <-cutWrite:
				require.NoError(t, res.err)
				t.Fatalf("the strict write finished without its confirmation being held; the confirmation seam was not reached")
			case <-time.After(savingGuard):
				hold2.shut()
				t.Fatal("the strict write's confirmation was never reached")
			}
			waited := make(chan error, 1)
			go func() { waited <- s.WaitSaved(ctx, checkSID) }()
			select {
			case waitErr := <-waited:
				hold2.shut()
				t.Fatalf("WaitSaved returned before the entry's cut confirmation was released (err=%v)", waitErr)
			case <-time.After(300 * time.Millisecond):
			}
			close(hold2.release)
			var cutRes savingAppendResult
			select {
			case cutRes = <-cutWrite:
				require.NoError(t, cutRes.err)
				require.Equal(t, 2, cutRes.slot.Ordinal)
				require.Equal(t, "wait for cut", cutRes.slot.Message.Content)
			case <-time.After(savingGuard):
				t.Fatal("the strict write did not finish after its confirmation was released")
			}
			select {
			case waitErr := <-waited:
				require.NoError(t, waitErr, "WaitSaved must succeed after the entry's cut confirmation is released")
			case <-time.After(savingGuard):
				t.Fatal("WaitSaved did not return after the entry's cut confirmation was released")
			}
			s = savingRestart(t, dir, s)
			cutView, err := s.WindowView(ctx, checkSID)
			require.NoError(t, err)
			require.Len(t, cutView.Live, 3)
			require.Equal(t, 2, cutView.Live[2].Ordinal)
			require.Equal(t, "wait for cut", cutView.Live[2].Message.Content)
			require.Equal(t, cutRes.slot.Addr, cutView.Live[2].Addr)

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
// append before the repair is released; the first repaired page and the
// reopened page must both carry every exact entry.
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

	seedB := savingAppendModel(t, s, sidB, userMsg("seed on b"), ViewMembershipBoth)

	firstAddr, err := s.AppendTranscriptAddressed(sidA, TranscriptEntry{ID: "first", Role: "user", Content: "first message", AgentID: "mia", Timestamp: savingDay()})
	require.NoError(t, err)
	_ = firstAddr
	wantIDs := []string{"first"}
	wantContents := []string{"first message"}
	lagAddrs := make([]ArchiveAddress, 0, 66)
	owner := s.historyOwner(sidA)
	var setupErr error
	func() {
		owner.mu.Lock()
		defer owner.mu.Unlock()
		for i := 0; i < 66; i++ {
			id := fmt.Sprintf("behind-%03d", i)
			content := fmt.Sprintf("behind message %02d", i)
			addr, appendErr := s.AppendTranscriptAddressed(sidA, TranscriptEntry{
				ID: id, Role: "user", Content: content, AgentID: "mia", Timestamp: savingDay().Add(time.Duration(i) * time.Minute),
			})
			if appendErr != nil {
				setupErr = appendErr
				return
			}
			lagAddrs = append(lagAddrs, addr)
			wantIDs = append(wantIDs, id)
			wantContents = append(wantContents, content)
		}
	}()
	require.NoError(t, setupErr)
	require.Len(t, lagAddrs, 66)
	_, err = s.reconcileChatHistoryIndex(ctx, sidA)
	historyRequireUnavailable(t, err, "catchup_limit")

	hold := newSavingSyncHold(savingUnderDir(historyIndexDir(s, sidA)))
	t.Cleanup(hold.shut)
	s.SetSyncChatFileForTest(hold.hook)

	type pageResult struct {
		page ChatHistoryPage
		err  error
	}
	pageDone := make(chan pageResult, 1)
	go func() {
		page, pageErr := s.ReadChatHistoryPage(ctx, sidA, historyOptions(100))
		pageDone <- pageResult{page: page, err: pageErr}
	}()
	select {
	case <-hold.held:
	case res := <-pageDone:
		require.NoError(t, res.err)
		t.Fatalf("the page repair finished without its disk confirmation ever being held; the confirmation seam was not reached")
	case <-time.After(savingGuard):
		hold.shut()
		t.Fatal("the page repair's disk confirmation was never reached")
	}

	writeB := make(chan savingAppendResult, 1)
	go func() {
		slot, view, appendErr := s.AppendModelMessage(TurnWaitsLater, sidB, ModelAppend{
			Message: asstMsg("b while a page held"), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "agent"}, AgentID: "mia",
		})
		writeB <- savingAppendResult{sid: sidB, slot: slot, view: view, err: appendErr}
	}()
	var bRes savingAppendResult
	select {
	case bRes = <-writeB:
		require.NoError(t, bRes.err, "chat B must append while chat A's page repair holds a disk confirmation")
		require.Equal(t, 1, bRes.slot.Ordinal)
		require.Equal(t, "b while a page held", bRes.slot.Message.Content)
	case <-time.After(savingGuard):
		hold.shut()
		t.Fatal("chat B's append was blocked while chat A's page repair held a disk confirmation")
	}

	close(hold.release)
	var firstPage pageResult
	select {
	case firstPage = <-pageDone:
		require.NoError(t, firstPage.err, "chat A's page repair must finish after its confirmation is released")
	case <-time.After(savingGuard):
		t.Fatal("chat A's page repair did not finish after its confirmation was released")
	}
	checkPage := func(label string, page ChatHistoryPage) {
		t.Helper()
		require.Len(t, page.Entries, len(wantIDs), label)
		for i := range wantIDs {
			require.Equal(t, wantIDs[i], page.Entries[i].Entry.ID, "%s entry %d id", label, i)
			require.Equal(t, wantContents[i], page.Entries[i].Entry.Content, "%s entry %d content", label, i)
		}
	}
	checkPage("the first repaired page", firstPage.page)

	require.NoError(t, s.WaitSaved(ctx, sidB))
	require.NoError(t, s.WaitSaved(ctx, sidA))
	viewB, err := s.WindowView(ctx, sidB)
	require.NoError(t, err)
	require.Len(t, viewB.Live, 2)
	require.Equal(t, 0, viewB.Live[0].Ordinal)
	require.Equal(t, "seed on b", viewB.Live[0].Message.Content)
	require.Equal(t, seedB.Addr, viewB.Live[0].Addr)
	require.Equal(t, 1, viewB.Live[1].Ordinal)
	require.Equal(t, "b while a page held", viewB.Live[1].Message.Content)
	require.Equal(t, bRes.slot.Addr, viewB.Live[1].Addr)

	// The repaired page and the other chat's new entry are both on disk after reopen.
	s = savingRestart(t, dir, s)
	checkPage("the reopened page", historyRead(t, s, sidA, historyOptions(100)))
	viewB2, err := s.WindowView(ctx, sidB)
	require.NoError(t, err)
	require.Len(t, viewB2.Live, 2)
	require.Equal(t, seedB.Addr, viewB2.Live[0].Addr)
	require.Equal(t, "seed on b", viewB2.Live[0].Message.Content)
	require.Equal(t, bRes.slot.Addr, viewB2.Live[1].Addr)
	require.Equal(t, "b while a page held", viewB2.Live[1].Message.Content)
	require.NoError(t, s.Close())
}

// A refused confirmation latches only that chat: healthy chats keep reading
// and writing with exact entries, and a restart clears the refusal.
func TestRefusedConfirmationDoesNotBlockOtherChats(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	const day = "2026-02-03"

	parentMeta, err := s.NewSession(SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	heldSID := savingCreateChat(t, s, parentMeta.ID, "chat-refused-a", day)
	other1 := savingCreateChat(t, s, parentMeta.ID, "chat-refused-b", day)
	other2 := savingCreateChat(t, s, parentMeta.ID, "chat-refused-c", day)
	seedHeld := savingAppendModel(t, s, heldSID, userMsg("seed held"), ViewMembershipBoth)
	seed1 := savingAppendModel(t, s, other1, userMsg("seed one"), ViewMembershipBoth)
	seed2 := savingAppendModel(t, s, other2, userMsg("seed two"), ViewMembershipBoth)

	refusing := savingUnderDir(filepath.Join(s.BaseDir(), heldSID))
	var once sync.Once
	refused := false
	s.SetSyncChatFileForTest(func(f *os.File) error {
		if refusing(f.Name()) {
			once.Do(func() { refused = true })
			if refused {
				return errors.New("planted refused confirmation")
			}
		}
		return nil
	})

	_, _, writeErr := s.AppendModelMessage(ctx, heldSID, ModelAppend{
		Message: userMsg("refused message"), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "user"}, AgentID: "mia",
	})
	require.Error(t, writeErr, "a refused confirmation must fail the write, not report success")
	require.Contains(t, strings.ToLower(writeErr.Error()), "repair", "the existing save error must tell the person to repair the storage")
	require.Contains(t, strings.ToLower(writeErr.Error()), "restart", "the existing save error must tell the person to restart Omnipus")
	require.Error(t, s.WaitSaved(ctx, heldSID), "WaitSaved must report a refused cut as an error")

	// Healthy chats keep reading and writing after the refusal.
	for _, tc := range []struct {
		sid  string
		seed ModelSlot
		text string
	}{
		{sid: other1, seed: seed1, text: "healthy one"},
		{sid: other2, seed: seed2, text: "healthy two"},
	} {
		view, readErr := s.WindowView(ctx, tc.sid)
		require.NoError(t, readErr)
		require.Len(t, view.Live, 1)
		require.Equal(t, tc.seed.Addr, view.Live[0].Addr)
		require.Equal(t, tc.seed.Message.Content, view.Live[0].Message.Content)
		next := savingAppendModel(t, s, tc.sid, userMsg(tc.text), ViewMembershipBoth)
		require.Equal(t, 1, next.Ordinal)
		require.NoError(t, s.WaitSaved(ctx, tc.sid), "another chat's healthy cut must finish after this chat's refusal")
		view, readErr = s.WindowView(ctx, tc.sid)
		require.NoError(t, readErr)
		savingRequireLive(t, view.Live,
			[]int{0, 1},
			[]string{"user", "user"},
			[]string{tc.seed.Message.Content, tc.text},
			[]ArchiveAddress{tc.seed.Addr, next.Addr},
		)
	}

	// The refused chat stays latched until restart: the next save sees the error.
	_, _, nextErr := s.AppendModelMessage(ctx, heldSID, ModelAppend{
		Message: userMsg("still refused"), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "user"}, AgentID: "mia",
	})
	require.Error(t, nextErr, "a refused chat must stay latched until restart")

	// After restart the refusal is cleared and the chat writes again with both entries.
	s = savingRestart(t, dir, s)
	viewHeld, err := s.WindowView(ctx, heldSID)
	require.NoError(t, err)
	require.Len(t, viewHeld.Live, 1)
	require.Equal(t, seedHeld.Addr, viewHeld.Live[0].Addr)
	require.Equal(t, "seed held", viewHeld.Live[0].Message.Content)
	recovered := savingAppendModel(t, s, heldSID, userMsg("after restart"), ViewMembershipBoth)
	require.Equal(t, 1, recovered.Ordinal)
	viewAfter, err := s.WindowView(ctx, heldSID)
	require.NoError(t, err)
	savingRequireLive(t, viewAfter.Live,
		[]int{0, 1},
		[]string{"user", "user"},
		[]string{"seed held", "after restart"},
		[]ArchiveAddress{seedHeld.Addr, recovered.Addr},
	)
	require.NoError(t, s.Close())
}
