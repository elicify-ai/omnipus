package session

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/memory"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// Observed archive record opens and scans for the kept-window tests.
type savingReadTally struct {
	mu    sync.Mutex
	reads []ArchiveAddress
	scans int
}

func (r *savingReadTally) hook(kind string, addr ArchiveAddress) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if kind == "scan" {
		r.scans++
		return
	}
	r.reads = append(r.reads, addr)
}

func (r *savingReadTally) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reads = nil
	r.scans = 0
}

func (r *savingReadTally) count() (reads, scans int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.reads), r.scans
}

func (r *savingReadTally) openedAny(addrs []ArchiveAddress) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	known := make(map[ArchiveAddress]bool, len(addrs))
	for _, a := range addrs {
		known[a] = true
	}
	n := 0
	for _, got := range r.reads {
		if known[got] {
			n++
		}
	}
	return n
}

func savingInstallTally(t *testing.T, s *UnifiedStore, sid string) (*ArchiveDayStore, *savingReadTally) {
	t.Helper()
	store, err := s.archiveStore(sid)
	require.NoError(t, err)
	tally := &savingReadTally{}
	old := store.onRead
	store.onRead = tally.hook
	t.Cleanup(func() { store.onRead = old })
	return store, tally
}

func savingSixMessages(t *testing.T, s *UnifiedStore, sid string) []ModelSlot {
	t.Helper()
	out := make([]ModelSlot, 0, 6)
	for _, msg := range []providers.Message{userMsg("q0"), asstMsg("a0"), userMsg("q1"), asstMsg("a1"), userMsg("q2"), asstMsg("a2")} {
		out = append(out, savingAppendModel(t, s, sid, msg, ViewMembershipBoth))
	}
	return out
}

// A window already read once must be served from memory while it fits the kept
// budget: re-reading it opens no old line, and an append extends it without
// reopening the old lines, keeping the full model input.
func TestWarmWindowReusesKeptLinesWithoutReadingDisk(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)
	slots := savingSixMessages(t, s, sid)

	v0, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Len(t, v0.Live, 6)
	after := v0.State.Clone()
	after.Skip = 2
	anchor := 0
	after.AnchorLine = &anchor
	require.NoError(t, s.CommitWindow(ctx, sid, v0.State, after))

	_, tally := savingInstallTally(t, s, sid)
	cold, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Len(t, cold.Live, 4)
	require.NotNil(t, cold.Anchor)
	require.NotEmpty(t, cold.Lead)
	coldReads, coldScans := tally.count()
	require.Greater(t, coldReads, 0, "positive control: the read counter must see a cold window read")
	require.Zero(t, coldScans)

	oldAddrs := make([]ArchiveAddress, 0, 8)
	for _, slot := range cold.Live {
		oldAddrs = append(oldAddrs, slot.Addr)
	}
	for _, slot := range cold.Lead {
		oldAddrs = append(oldAddrs, slot.Addr)
	}
	oldAddrs = append(oldAddrs, cold.Anchor.Addr)

	tally.reset()
	warm, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, cold, warm, "the warm view must be the same view")
	warmReads, warmScans := tally.count()
	require.Zero(t, warmScans)
	if n := tally.openedAny(oldAddrs); n != 0 {
		t.Fatalf("a warm in-budget re-read must open no kept line again, opened %d of %d old lines (%d record reads)", n, len(oldAddrs), warmReads)
	}
	require.Zero(t, warmReads, "a warm in-budget re-read must read no archive record")

	tally.reset()
	next, grown, err := s.AppendModelMessage(ctx, sid, ModelAppend{
		Message: userMsg("q3"), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "user"}, AgentID: "mia",
	})
	require.NoError(t, err)
	require.Equal(t, 6, next.Ordinal)
	require.Equal(t, 7, grown.State.Count)
	require.Len(t, grown.Live, 5)
	if n := tally.openedAny(oldAddrs); n != 0 {
		t.Fatalf("appending must extend the kept view without reopening old lines, opened %d of %d old lines", n, len(oldAddrs))
	}
	msgs, lines := grown.History()
	require.Equal(t, []int{0, 2, 3, 4, 5, 6}, lines, "the full model input stays in order without clipping")
	require.Equal(t, []string{"q0", "q1", "a1", "q2", "a2", "q3"}, []string{
		msgs[0].Content, msgs[1].Content, msgs[2].Content, msgs[3].Content, msgs[4].Content, msgs[5].Content,
	})
	require.Equal(t, slots[0].Addr, cold.Anchor.Addr)

	tally.reset()
	again, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, grown, again)
	againReads, _ := tally.count()
	require.Zero(t, againReads, "after an append extends the kept view, a warm re-read opens no line")
	require.NoError(t, s.Close())
}

// Every change that is not a plain append must drop the kept view, and the turn
// end call must drop it too; a fresh read after each change rebuilds the view
// from disk and the next read is warm again.
func TestWindowKeptViewIsDroppedOnNonAddChangesAndTurnEnd(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)
	savingSixMessages(t, s, sid)

	v0, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	after := v0.State.Clone()
	after.Skip = 2
	anchor := 0
	after.AnchorLine = &anchor
	require.NoError(t, s.CommitWindow(ctx, sid, v0.State, after))

	_, tally := savingInstallTally(t, s, sid)

	// Warm the view and prove the counter sees zero opens while warm.
	cur, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Len(t, cur.Live, 4)
	tally.reset()
	warmed, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, cur, warmed)
	warmReads, _ := tally.count()
	require.Zero(t, warmReads, "precondition: a warm re-read opens nothing")

	expectDropAndRewarm := func(t *testing.T, label string) WindowView {
		t.Helper()
		tally.reset()
		view, err := s.WindowView(ctx, sid)
		require.NoError(t, err, label)
		reads, _ := tally.count()
		require.Greater(t, reads, 0, "%s must drop the kept view so the next read loads from disk", label)
		tally.reset()
		again, err := s.WindowView(ctx, sid)
		require.NoError(t, err, label)
		require.Equal(t, view, again, label)
		reads, _ = tally.count()
		require.Zero(t, reads, "%s: after rebuilding, the view must be warm again", label)
		return view
	}

	// 1. A committed window change.
	before := cur.State.Clone()
	next1 := cur.State.Clone()
	next1.Skip = 3
	anchor1 := 2
	next1.AnchorLine = &anchor1
	require.NoError(t, s.CommitWindow(ctx, sid, before, next1))
	cur = expectDropAndRewarm(t, "commit window")
	require.Equal(t, 3, cur.State.Skip)
	require.NotNil(t, cur.Anchor)
	require.Equal(t, "q1", cur.Anchor.Message.Content)
	require.Len(t, cur.Live, 3)

	// 2. A rollback after an appended entry.
	savingAppendModel(t, s, sid, userMsg("q3"), ViewMembershipBoth)
	require.NoError(t, s.RollbackWindow(ctx, sid, cur.State))
	cur = expectDropAndRewarm(t, "rollback window")
	require.Equal(t, []memory.ArchiveSpan{{Start: 6, End: 7}}, cur.Excluded)
	require.Len(t, cur.Live, 3)
	require.Equal(t, 7, cur.State.Count)

	// 3. A restored window that moves the cursor backwards.
	beforeRestore := cur.State.Clone()
	restored := cur.State.Clone()
	restored.Skip = 1
	anchorRestore := 0
	restored.AnchorLine = &anchorRestore
	require.NoError(t, s.RestoreWindow(ctx, sid, beforeRestore, restored))
	cur = expectDropAndRewarm(t, "restore window")
	require.Equal(t, 1, cur.State.Skip)
	require.NotNil(t, cur.Anchor)
	require.Equal(t, "q0", cur.Anchor.Message.Content)
	require.Len(t, cur.Live, 5)
	require.Equal(t, []memory.ArchiveSpan{{Start: 6, End: 7}}, cur.Excluded)

	// 4. A projection state change.
	pk := memory.ProjectionKey{ToolCallID: "call_proj", ArchiveLine: 1}
	require.NoError(t, s.SetProjectionState(sid, pk, memory.ProjectionCapped))
	cur = expectDropAndRewarm(t, "projection state")
	require.Equal(t, memory.ProjectionCapped, cur.State.Projection.Entries[pk])

	// 5. The turn-end save call.
	require.NoError(t, s.Save(sid))
	cur = expectDropAndRewarm(t, "turn end save")
	require.Equal(t, 7, cur.State.Count)
	require.Len(t, cur.Live, 5)
	require.NoError(t, s.Close())
}

// savingExactLineRecord builds one valid model payload record whose encoded
// archive line (without the newline) is exactly lineLen bytes. It returns the
// record and the content length the decoded model message will carry.
func savingExactLineRecord(t *testing.T, id string, lineLen int, ts time.Time) (ArchiveRecord, int) {
	t.Helper()
	mp, err := EncodeModelPayload(providers.Message{Role: "user"})
	require.NoError(t, err)
	rec := ArchiveRecord{
		TranscriptEntry: TranscriptEntry{ID: id, ViewMembership: ViewMembershipBoth, Timestamp: ts},
		ModelMessage:    &mp,
		Source:          &EntrySource{Kind: "user"},
	}
	line, err := json.Marshal(rec)
	require.NoError(t, err)
	pad := lineLen - len(line)
	require.Greater(t, pad, 0, "requested line length %d is below the record overhead %d", lineLen, len(line))
	require.LessOrEqual(t, lineLen, memory.EncodedLineBound)
	rec.ModelMessage.Content = strings.Repeat("x", pad)
	line, err = json.Marshal(rec)
	require.NoError(t, err)
	require.Equal(t, lineLen, len(line), "the planted line must be exactly the requested length")
	return rec, pad
}

func savingAppendExactLines(t *testing.T, s *UnifiedStore, sizes []int, ts time.Time) (sid string, addrs []ArchiveAddress, contentLens []int, tally *savingReadTally) {
	t.Helper()
	sid = savingNewChat(t, s)
	archive, err := s.archiveStore(sid)
	require.NoError(t, err)
	for i, size := range sizes {
		rec, contentLen := savingExactLineRecord(t, fmt.Sprintf("exact-%d", i), size, ts)
		addr, err := archive.Append(rec)
		require.NoError(t, err)
		savingPlantRow(t, archive, ordinalRow{Slot: addr, Role: rec.ModelMessage.Role, TS: rec.Timestamp.Unix()})
		addrs = append(addrs, addr)
		contentLens = append(contentLens, contentLen)
	}
	_, tally = savingInstallTally(t, s, sid)
	return sid, addrs, contentLens, tally
}

func savingRequireExactView(t *testing.T, view WindowView, contentLens []int) {
	t.Helper()
	require.Equal(t, len(contentLens), view.State.Count)
	require.Len(t, view.Live, len(contentLens))
	for i, wantLen := range contentLens {
		require.Equal(t, i, view.Live[i].Ordinal)
		require.Equal(t, wantLen, len(view.Live[i].Message.Content), "kept message %d must not be clipped", i)
		require.Equal(t, "user", view.Live[i].Message.Role)
	}
}

// At exactly 8 MiB of kept lines for one chat the kept view stays in memory:
// a warm re-read opens no kept line. One byte over 8 MiB the chat is read
// uncached, and the view returned is the same every time.
func TestWindowKeepsLinesUpToEightMiBPerChat(t *testing.T) {
	ctx := context.Background()
	ts := savingDay()

	t.Run("exactly at the cap", func(t *testing.T) {
		dir := t.TempDir()
		s := savingRestart(t, dir, nil)
		sid, addrs, contentLens, tally := savingAppendExactLines(t, s, []int{memory.EncodedLineBound}, ts)
		require.Len(t, addrs, 1)

		cold, err := s.WindowView(ctx, sid)
		require.NoError(t, err)
		savingRequireExactView(t, cold, contentLens)
		coldReads, _ := tally.count()
		require.Greater(t, coldReads, 0, "positive control: the read counter must see the cold read")

		tally.reset()
		warm, err := s.WindowView(ctx, sid)
		require.NoError(t, err)
		savingRequireExactView(t, warm, contentLens)
		require.Equal(t, cold.Live[0].Message.Content, warm.Live[0].Message.Content, "the warm view must be the same content")
		reads, scans := tally.count()
		require.Zero(t, scans)
		if n := tally.openedAny(addrs); n != 0 {
			t.Fatalf("a chat with exactly 8 MiB of kept lines must be reused, but the warm re-read opened %d kept lines (%d record reads)", n, reads)
		}
		require.Zero(t, reads, "a chat with exactly 8 MiB of kept lines must be reused without reading records")
		require.NoError(t, s.Close())
	})

	t.Run("one byte over the cap", func(t *testing.T) {
		dir := t.TempDir()
		s := savingRestart(t, dir, nil)
		sizes := []int{memory.EncodedLineBound - 4096, 4097} // sums to EncodedLineBound + 1
		require.Equal(t, memory.EncodedLineBound+1, sizes[0]+sizes[1])
		sid, addrs, contentLens, tally := savingAppendExactLines(t, s, sizes, ts)
		require.Len(t, addrs, 2)

		cold, err := s.WindowView(ctx, sid)
		require.NoError(t, err)
		savingRequireExactView(t, cold, contentLens)
		require.Greater(t, func() int { n, _ := tally.count(); return n }(), 0, "positive control: the read counter must see the cold read")

		tally.reset()
		warm1, err := s.WindowView(ctx, sid)
		require.NoError(t, err)
		savingRequireExactView(t, warm1, contentLens)
		require.Equal(t, cold, warm1, "the uncached read must return the same view")
		reads1, scans1 := tally.count()
		require.Zero(t, scans1)
		require.Equal(t, 2, reads1, "one byte over 8 MiB must read the kept lines from disk")
		require.Equal(t, 2, tally.openedAny(addrs))

		tally.reset()
		warm2, err := s.WindowView(ctx, sid)
		require.NoError(t, err)
		require.Equal(t, cold, warm2)
		reads2, _ := tally.count()
		require.Equal(t, 2, reads2, "an over-budget chat must stay uncached on every read")
		require.NoError(t, s.Close())
	})
}

// Ten chats with exactly 8 MiB of kept lines each (80 MiB in all) are all kept
// in memory; adding more kept bytes beyond 80 MiB means at least one chat is
// no longer kept, while every chat still returns its exact view.
func TestWindowKeepsEightyMiBAcrossChats(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	ts := savingDay()

	const fullChats = 10
	sids := make([]string, 0, fullChats)
	tallies := make([]*savingReadTally, 0, fullChats)
	contentLens := make([]int, 0, fullChats)
	for i := 0; i < fullChats; i++ {
		sid, addrs, lens, tally := savingAppendExactLines(t, s, []int{memory.EncodedLineBound}, ts)
		require.Len(t, addrs, 1)
		sids = append(sids, sid)
		tallies = append(tallies, tally)
		contentLens = append(contentLens, lens[0])
	}

	// Warm every chat: 10 x 8 MiB = exactly 80 MiB kept.
	for i, sid := range sids {
		view, err := s.WindowView(ctx, sid)
		require.NoError(t, err)
		savingRequireExactView(t, view, []int{contentLens[i]})
		tallies[i].reset()
	}

	// Every chat must still be warm: re-reading all ten opens no line.
	for i, sid := range sids {
		view, err := s.WindowView(ctx, sid)
		require.NoError(t, err)
		savingRequireExactView(t, view, []int{contentLens[i]})
		reads, _ := tallies[i].count()
		if reads != 0 {
			t.Fatalf("chat %d of 10 at exactly 80 MiB in all was not kept: warm re-read opened %d records", i, reads)
		}
	}

	// An 11th chat with a small kept line pushes the total past 80 MiB.
	extraSID, extraAddrs, extraLens, extraTally := savingAppendExactLines(t, s, []int{512}, ts)
	require.Len(t, extraAddrs, 1)
	extraCold, err := s.WindowView(ctx, extraSID)
	require.NoError(t, err)
	savingRequireExactView(t, extraCold, extraLens)

	// Re-read all eleven chats; at least one line must come from disk because
	// the kept bytes now exceed the 80 MiB total budget.
	allSIDs := append(append([]string(nil), sids...), extraSID)
	allLens := append(append([]int(nil), contentLens...), extraLens[0])
	allTallies := append(append([]*savingReadTally(nil), tallies...), extraTally)
	for i := range allTallies {
		allTallies[i].reset()
	}
	totalOpens := 0
	for i, sid := range allSIDs {
		view, err := s.WindowView(ctx, sid)
		require.NoError(t, err)
		savingRequireExactView(t, view, []int{allLens[i]})
		if i == len(allSIDs)-1 {
			require.Equal(t, extraCold.Live[0].Message.Content, view.Live[0].Message.Content)
		}
		reads, _ := allTallies[i].count()
		totalOpens += reads
	}
	if totalOpens == 0 {
		t.Fatal("with more than 80 MiB of kept lines in all, at least one chat must be read from disk, but every chat was still served from memory")
	}
	require.NoError(t, s.Close())
}
