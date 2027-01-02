package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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

func (h *savingSyncHold) hook(f *os.File, syncFn func() error) error {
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
	return syncFn()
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

// Calls that could block on a wrong product run with their own bound.
func savingWindowViewWithin(t *testing.T, s *UnifiedStore, ctx context.Context, sid string, onTimeout func()) WindowView {
	t.Helper()
	type viewResult struct {
		view WindowView
		err  error
	}
	done := make(chan viewResult, 1)
	go func() {
		view, viewErr := s.WindowView(ctx, sid)
		done <- viewResult{view: view, err: viewErr}
	}()
	select {
	case res := <-done:
		require.NoError(t, res.err, "chat %s must read while another chat is held or refused", sid)
		return res.view
	case <-time.After(savingGuard):
		if onTimeout != nil {
			onTimeout()
		}
		t.Fatalf("the read of chat %s did not return within the bound while another chat was held or refused", sid)
		return WindowView{}
	}
}

func savingWaitSavedWithin(t *testing.T, s *UnifiedStore, ctx context.Context, sid string, onTimeout func()) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- s.WaitSaved(ctx, sid) }()
	select {
	case err := <-done:
		return err
	case <-time.After(savingGuard):
		if onTimeout != nil {
			onTimeout()
		}
		t.Fatalf("WaitSaved for chat %s did not return within the bound", sid)
		return nil
	}
}

// savingHealthyGate holds every core confirmation call of the healthy chats so
// the test can step them and sample, at the moment WaitSaved returns, which
// confirmations had completed. Offsets and derived page files under nested
// folders are not confirmation prerequisites and are ignored.
type savingHealthyCore struct {
	sid     string
	name    string
	base    string
	seq     int
	release chan struct{}
}

type savingHealthyGate struct {
	mu        sync.Mutex
	dirs      map[string]string
	arrived   chan *savingHealthyCore
	nextSeq   map[string]int
	completed map[string][]savingHealthyCore
}

func newSavingHealthyGate(baseDir string, sids []string) *savingHealthyGate {
	g := &savingHealthyGate{
		dirs:      make(map[string]string, len(sids)),
		arrived:   make(chan *savingHealthyCore, 1),
		nextSeq:   make(map[string]int, len(sids)),
		completed: make(map[string][]savingHealthyCore, len(sids)),
	}
	for _, sid := range sids {
		g.dirs[sid] = filepath.Clean(filepath.Join(baseDir, sid))
	}
	return g
}

func (g *savingHealthyGate) coreChatFor(name string) (string, bool) {
	clean := filepath.Clean(name)
	for sid, dir := range g.dirs {
		if clean == dir || filepath.Dir(clean) == dir {
			// Neither the offsets file nor the rebuildable page index is part
			// of a chat confirmation.
			if base := filepath.Base(clean); clean != dir && (base == ordinalOffsetsFile || base == ChatHistoryIndexDirectory) {
				return "", false
			}
			return sid, true
		}
	}
	return "", false
}

func (g *savingHealthyGate) hook(f *os.File, syncFn func() error) error {
	name := f.Name()
	sid, ok := g.coreChatFor(name)
	if !ok {
		return syncFn()
	}
	clean := filepath.Clean(name)
	g.mu.Lock()
	g.nextSeq[sid]++
	call := &savingHealthyCore{sid: sid, name: clean, base: filepath.Base(clean), seq: g.nextSeq[sid], release: make(chan struct{})}
	g.mu.Unlock()
	g.arrived <- call
	<-call.release
	if err := syncFn(); err != nil {
		return err
	}
	g.mu.Lock()
	g.completed[sid] = append(g.completed[sid], *call)
	g.mu.Unlock()
	return nil
}

func (g *savingHealthyGate) snapshot(sid string) ([]savingHealthyCore, int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	done := append([]savingHealthyCore(nil), g.completed[sid]...)
	last := 0
	for _, c := range done {
		if c.seq > last {
			last = c.seq
		}
	}
	return done, last
}

type savingWaitSample struct {
	sid     string
	err     error
	done    []savingHealthyCore
	lastSeq int
}

func savingRequireOwnConfirmations(t *testing.T, sid, sessionDir string, sample savingWaitSample) {
	t.Helper()
	cleanDir := filepath.Clean(sessionDir)
	var hasArchive, hasRows, hasTemp, hasDir bool
	for _, c := range sample.done {
		if c.name == cleanDir {
			hasDir = true
		}
		if filepath.Dir(c.name) == cleanDir {
			switch {
			case c.base == archiveCurrentFile:
				hasArchive = true
			case c.base == ordinalRowsFile:
				hasRows = true
			case strings.HasPrefix(c.base, ".tmp-"):
				hasTemp = true
			}
		}
	}
	require.True(t, hasArchive, "WaitSaved for healthy chat %s returned before its transcript confirmation completed; completed %v", sid, savingCoreNames(sample.done))
	require.True(t, hasRows, "WaitSaved for healthy chat %s returned before its order-row confirmation completed; completed %v", sid, savingCoreNames(sample.done))
	require.True(t, hasTemp, "WaitSaved for healthy chat %s returned before its window temporary-file confirmation completed; completed %v", sid, savingCoreNames(sample.done))
	if runtime.GOOS != "windows" {
		require.True(t, hasDir, "WaitSaved for healthy chat %s returned before its folder confirmation completed; completed %v", sid, savingCoreNames(sample.done))
	}
}

func savingCoreNames(done []savingHealthyCore) []string {
	out := make([]string, 0, len(done))
	for _, c := range done {
		out = append(out, c.base)
	}
	return out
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

			// Every other chat reads its seed while the held confirmation stays open;
			// each read has its own bound so a wrong lock fails instead of hanging.
			for _, sid := range otherSIDs {
				view := savingWindowViewWithin(t, s, ctx, sid, hold.shut)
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
				require.NoError(t, savingWaitSavedWithin(t, s, ctx, sid, hold.shut), "healthy cut for %s must finish after release", sid)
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
	// Build the backlog the same way a busy page writer leaves it: keep the
	// real publication step failing through the existing publication seam for
	// this chat while the 66 unindexed records are accepted.
	planted := errors.New("saving fixture: derived page publication unavailable")
	injected := 0
	oldHook := chatHistoryPublicationHook
	chatHistoryPublicationHook = func(e chatHistoryPublicationEvent) error {
		if e.SessionID == sidA && e.Operation == "append" && e.Point == "canonical_synced" {
			injected++
			return planted
		}
		if oldHook != nil {
			return oldHook(e)
		}
		return nil
	}
	var setupErr error
	func() {
		owner.mu.Lock()
		defer owner.mu.Unlock()
		for i := 0; i < 65; i++ {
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
		// The final backlog append is admitted while the publication seam is
		// hooked, so its queued live publication step takes the failing hook.
		id := "behind-065"
		content := "behind message 65"
		addr, appendErr := s.AppendTranscriptAddressed(sidA, TranscriptEntry{
			ID: id, Role: "user", Content: content, AgentID: "mia", Timestamp: savingDay().Add(65 * time.Minute),
		})
		if appendErr != nil {
			setupErr = appendErr
			return
		}
		lagAddrs = append(lagAddrs, addr)
		wantIDs = append(wantIDs, id)
		wantContents = append(wantContents, content)
	}()
	restoreHook := func() { chatHistoryPublicationHook = oldHook }
	restoreHook()
	require.NoError(t, setupErr)
	require.Len(t, lagAddrs, 66)
	// Let the queued live publication step run and fail with the planted error;
	// the derived index stays at the first record rather than catching up.
	s.saver.signal()
	settleChatPagesExpect(t, s, sidA, planted)
	require.Positive(t, injected, "positive control: the live page publisher reached the planted failure hook")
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

	require.NoError(t, savingWaitSavedWithin(t, s, ctx, sidB, hold.shut))
	require.NoError(t, savingWaitSavedWithin(t, s, ctx, sidA, hold.shut))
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

// A refused confirmation latches only its chat. Beside it, four and then ten
// chats run at the same time and each healthy WaitSaved returns only after all
// of its own confirmations completed. The refusal returns no false success and
// no later confirmation reaches the refused chat's files; a restart keeps every
// predecessor that was confirmed before the refusal.
func TestRefusedConfirmationDoesNotBlockOtherChats(t *testing.T) {
	for _, tc := range []struct {
		name    string
		healthy int
	}{
		{name: "four chats", healthy: 3},
		{name: "ten chats", healthy: 9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			ctx := context.Background()
			s := savingRestart(t, dir, nil)
			const day = "2026-02-03"

			parentMeta, err := s.NewSession(SessionTypeChat, "webchat", "mia")
			require.NoError(t, err)
			refusedSID := savingCreateChat(t, s, parentMeta.ID, "chat-refused-a", day)
			healthySIDs := make([]string, 0, tc.healthy)
			for i := 0; i < tc.healthy; i++ {
				id := fmt.Sprintf("chat-healthy-%d", i)
				healthySIDs = append(healthySIDs, savingCreateChat(t, s, parentMeta.ID, id, day))
			}
			require.Len(t, healthySIDs, tc.healthy)

			seedRefused := savingAppendModel(t, s, refusedSID, userMsg("seed held"), ViewMembershipBoth)
			healthySeeds := make(map[string]ModelSlot, len(healthySIDs))
			for _, sid := range healthySIDs {
				healthySeeds[sid] = savingAppendModel(t, s, sid, userMsg("seed on "+sid), ViewMembershipBoth)
			}

			gate := newSavingHealthyGate(s.BaseDir(), healthySIDs)
			refusing := savingUnderDir(filepath.Join(s.BaseDir(), refusedSID))
			var refusedMu sync.Mutex
			refusedCalls := 0
			refusedAtFirst := 0
			s.SetSyncChatFileForTest(func(f *os.File, syncFn func() error) error {
				name := f.Name()
				if refusing(name) {
					refusedMu.Lock()
					refusedCalls++
					if refusedCalls == 1 {
						refusedAtFirst = refusedCalls
					}
					refusedMu.Unlock()
					return errors.New("planted refused confirmation")
				}
				return gate.hook(f, syncFn)
			})

			refusedDone := make(chan savingAppendResult, 1)
			go func() {
				slot, view, appendErr := s.AppendModelMessage(ctx, refusedSID, ModelAppend{
					Message: userMsg("refused message"), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "user"}, AgentID: "mia",
				})
				refusedDone <- savingAppendResult{sid: refusedSID, slot: slot, view: view, err: appendErr}
			}()
			healthyDone := make(chan savingAppendResult, len(healthySIDs))
			for _, sid := range healthySIDs {
				go func(sid string) {
					slot, view, appendErr := s.AppendModelMessage(ctx, sid, ModelAppend{
						Message: userMsg("healthy later on " + sid), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "user"}, AgentID: "mia",
					})
					healthyDone <- savingAppendResult{sid: sid, slot: slot, view: view, err: appendErr}
				}(sid)
			}

			// The store confirms chats one at a time on its single worker. Start
			// every chat's write together, then hold each of the healthy chats'
			// own confirmations briefly before releasing them, so a waiter that
			// returns early is sampled while its own file confirmation is still
			// held. Each WaitSaved starts only once its chat has reached a
			// confirmation, so its fixed prefix really has a pending cut.
			waitSamples := make(chan savingWaitSample, len(healthySIDs))
			waitStarted := make(map[string]bool, len(healthySIDs))
			samplesBySID := make(map[string]savingWaitSample, len(healthySIDs))
			healthyResults := make(map[string]savingAppendResult, len(healthySIDs))
			startWait := func(sid string) {
				go func() {
					waitErr := s.WaitSaved(ctx, sid)
					done, last := gate.snapshot(sid)
					waitSamples <- savingWaitSample{sid: sid, err: waitErr, done: done, lastSeq: last}
				}()
			}
			consumeSample := func(sample savingWaitSample) {
				if _, ok := samplesBySID[sample.sid]; !ok {
					samplesBySID[sample.sid] = sample
				}
			}

			var refusedRes savingAppendResult
			refusedGot := false
			for len(healthyResults) < len(healthySIDs) || len(samplesBySID) < len(healthySIDs) {
				select {
				case call := <-gate.arrived:
					sid := call.sid
					if !waitStarted[sid] {
						waitStarted[sid] = true
						startWait(sid)
					}
					premature := false
					timer := time.NewTimer(75 * time.Millisecond)
				holdCall:
					for {
						select {
						case sample := <-waitSamples:
							consumeSample(sample)
							if sample.sid == sid && sample.lastSeq < call.seq {
								premature = true
							}
						case <-timer.C:
							break holdCall
						}
					}
					timer.Stop()
					close(call.release)
					if premature {
						t.Fatalf("WaitSaved for healthy chat %s returned while its own disk confirmation %s (call %d) was still held; completed %v",
							sid, call.name, call.seq, savingCoreNames(samplesBySID[sid].done))
					}
				case res := <-healthyDone:
					healthyResults[res.sid] = res
					require.NoError(t, res.err, "healthy chat %s must finish its write while another chat is refused", res.sid)
					require.Equal(t, 1, res.slot.Ordinal)
					require.Equal(t, "healthy later on "+res.sid, res.slot.Message.Content)
				case res := <-refusedDone:
					refusedRes = res
					refusedGot = true
				case sample := <-waitSamples:
					consumeSample(sample)
				case <-time.After(savingGuard):
					t.Fatal("healthy chats did not finish their writes and waiters within the bound")
				}
			}
			if !refusedGot {
				select {
				case refusedRes = <-refusedDone:
					refusedGot = true
				case <-time.After(savingGuard):
					t.Fatal("the refused chat's write did not return after its refusal")
				}
			}
			require.True(t, refusedGot)
			require.Error(t, refusedRes.err, "a refused confirmation must fail the write, not report success")
			require.Contains(t, strings.ToLower(refusedRes.err.Error()), "repair", "the existing save error must tell the person to repair the storage")
			require.Contains(t, strings.ToLower(refusedRes.err.Error()), "restart", "the existing save error must tell the person to restart Omnipus")
			refusedMu.Lock()
			callsAtReturn := refusedCalls
			atFirst := refusedAtFirst
			refusedMu.Unlock()
			require.Equal(t, 1, atFirst)
			require.Equal(t, 1, callsAtReturn, "a refused confirmation must not be followed by another confirmation of that chat's files")
			require.Error(t, savingWaitSavedWithin(t, s, ctx, refusedSID, nil), "WaitSaved must report a refused cut as an error")

			for _, sid := range healthySIDs {
				sample, ok := samplesBySID[sid]
				require.True(t, ok, "healthy chat %s must have a sampled WaitSaved return", sid)
				require.NoError(t, sample.err, "healthy chat %s WaitSaved must succeed", sid)
				savingRequireOwnConfirmations(t, sid, gate.dirs[sid], sample)
				res := healthyResults[sid]
				view, readErr := s.WindowView(ctx, sid)
				require.NoError(t, readErr)
				savingRequireLive(t, view.Live,
					[]int{0, 1},
					[]string{"user", "user"},
					[]string{"seed on " + sid, "healthy later on " + sid},
					[]ArchiveAddress{healthySeeds[sid].Addr, res.slot.Addr},
				)
			}

			// The refused chat stays latched until restart and no later
			// confirmation reaches its files.
			_, _, nextErr := s.AppendModelMessage(ctx, refusedSID, ModelAppend{
				Message: userMsg("still refused"), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "user"}, AgentID: "mia",
			})
			require.Error(t, nextErr, "a refused chat must stay latched until restart")
			refusedMu.Lock()
			callsAfterNext := refusedCalls
			refusedMu.Unlock()
			require.Equal(t, 1, callsAfterNext, "a refused chat must not confirm any more of its files before restart")

			// After restart the refusal is cleared. Every entry confirmed before
			// the refusal is still there at its address; the refused entry is not
			// demanded to be gone, and the next write lands after every survivor.
			s = savingRestart(t, dir, s)
			s.archiveNow = func() time.Time { return savingDay() }
			viewHeld, err := s.WindowView(ctx, refusedSID)
			require.NoError(t, err, "after restart the chat must open and keep its confirmed predecessor")
			require.GreaterOrEqual(t, len(viewHeld.Live), 1, "the confirmed predecessor must survive the refusal and restart")
			require.Equal(t, 0, viewHeld.Live[0].Ordinal)
			require.Equal(t, "user", viewHeld.Live[0].Message.Role)
			require.Equal(t, "seed held", viewHeld.Live[0].Message.Content)
			require.Equal(t, seedRefused.Addr, viewHeld.Live[0].Addr)
			prior := append([]ModelSlot(nil), viewHeld.Live...)
			recovered := savingAppendModel(t, s, refusedSID, userMsg("after restart"), ViewMembershipBoth)
			require.Equal(t, len(prior), recovered.Ordinal, "the next entry must land after every surviving entry")
			viewAfter, err := s.WindowView(ctx, refusedSID)
			require.NoError(t, err)
			require.Len(t, viewAfter.Live, len(prior)+1)
			for i := range prior {
				require.Equal(t, prior[i].Ordinal, viewAfter.Live[i].Ordinal, "surviving entry %d ordinal", i)
				require.Equal(t, prior[i].Message.Role, viewAfter.Live[i].Message.Role, "surviving entry %d role", i)
				require.Equal(t, prior[i].Message.Content, viewAfter.Live[i].Message.Content, "surviving entry %d content", i)
				require.Equal(t, prior[i].Addr, viewAfter.Live[i].Addr, "surviving entry %d address", i)
			}
			last := viewAfter.Live[len(prior)]
			require.Equal(t, recovered.Ordinal, last.Ordinal)
			require.Equal(t, "user", last.Message.Role)
			require.Equal(t, "after restart", last.Message.Content)
			require.Equal(t, recovered.Addr, last.Addr)

			for _, sid := range healthySIDs {
				res := healthyResults[sid]
				view, readErr := s.WindowView(ctx, sid)
				require.NoError(t, readErr)
				savingRequireLive(t, view.Live,
					[]int{0, 1},
					[]string{"user", "user"},
					[]string{"seed on " + sid, "healthy later on " + sid},
					[]ArchiveAddress{healthySeeds[sid].Addr, res.slot.Addr},
				)
			}
			require.NoError(t, s.Close())
		})
	}
}
