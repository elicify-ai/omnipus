package session

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/memory"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// The kept-window budgets are the specification's literal limits: 8 MiB of
// stored archive record line bytes per chat and 80 MiB in all, newline excluded.
const (
	savingChatKeptBudget = 8 << 20
	savingAllKeptBudget  = 80 << 20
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
	store.mu.Lock()
	old := store.onRead
	store.onRead = tally.hook
	store.mu.Unlock()
	t.Cleanup(func() {
		store.mu.Lock()
		store.onRead = old
		store.mu.Unlock()
	})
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
	require.Equal(t, 6, cold.State.Count)
	require.Equal(t, 2, cold.State.Skip)
	require.Equal(t, 1, cold.PriorUserTurns)
	require.Equal(t, 0, cold.Anchor.Ordinal)
	require.Equal(t, "user", cold.Anchor.Message.Role)
	require.Equal(t, "q0", cold.Anchor.Message.Content)
	require.Equal(t, slots[0].Addr, cold.Anchor.Addr)
	savingRequireLive(t, cold.Live,
		[]int{2, 3, 4, 5},
		[]string{"user", "assistant", "user", "assistant"},
		[]string{"q1", "a1", "q2", "a2"},
		[]ArchiveAddress{slots[2].Addr, slots[3].Addr, slots[4].Addr, slots[5].Addr},
	)
	turn, ok := cold.TurnBefore(2)
	require.True(t, ok)
	require.Equal(t, 2, turn)
	turn, ok = cold.TurnBefore(5)
	require.True(t, ok)
	require.Equal(t, 4, turn)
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
	require.Equal(t, 2, grown.State.Skip)
	require.Len(t, grown.Live, 5)
	require.NotNil(t, grown.Anchor)
	require.Equal(t, 0, grown.Anchor.Ordinal)
	require.Equal(t, "q0", grown.Anchor.Message.Content)
	require.Equal(t, slots[0].Addr, grown.Anchor.Addr)
	savingRequireLive(t, grown.Live,
		[]int{2, 3, 4, 5, 6},
		[]string{"user", "assistant", "user", "assistant", "user"},
		[]string{"q1", "a1", "q2", "a2", "q3"},
		[]ArchiveAddress{slots[2].Addr, slots[3].Addr, slots[4].Addr, slots[5].Addr, next.Addr},
	)
	require.Equal(t, 1, grown.PriorUserTurns)
	turn, ok = grown.TurnBefore(2)
	require.True(t, ok)
	require.Equal(t, 2, turn)
	turn, ok = grown.TurnBefore(6)
	require.True(t, ok)
	require.Equal(t, 4, turn)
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

// Every change that is not a plain append must drop the kept view; a fresh read
// after each change rebuilds the view from disk and the next read is warm again.
// Save stays a no-op, so it must not drop the kept view, and a restart starts
// cold. Turn-end drop lives on the agent turn path, not on a store method here.
func TestWindowKeptViewIsDroppedOnNonAddChangesAndRestart(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)
	slots := savingSixMessages(t, s, sid)

	// A tool call record used to drive a real projection and retraction.
	ownerAddr, err := s.AppendTranscriptAddressed(sid, TranscriptEntry{
		ID: "tool-owner", Type: EntryTypeToolCall, Role: "assistant", AgentID: "mia", Timestamp: savingDay(),
		ToolCalls: []ToolCall{{ID: "call_keep", Tool: "read_file", Status: "pending", Result: map[string]any{"text": "original"}}},
	})
	require.NoError(t, err)
	_, err = s.SettleToolCall(sid, ownerAddr, "pending", ToolCall{ID: "call_keep", Tool: "read_file", Status: "success", Result: map[string]any{"text": "actual"}})
	require.NoError(t, err)

	v0, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	after := v0.State.Clone()
	after.Skip = 2
	anchor := 0
	after.AnchorLine = &anchor
	require.NoError(t, s.CommitWindow(ctx, sid, v0.State, after))

	metaPath := filepath.Join(savingSessionDir(s, sid), archiveBackendMetaFile)
	_, tally := savingInstallTally(t, s, sid)

	// Warm the view and prove the counter sees zero opens while warm.
	cur, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Len(t, cur.Live, 4)
	savingRequireLive(t, cur.Live,
		[]int{2, 3, 4, 5},
		[]string{"user", "assistant", "user", "assistant"},
		[]string{"q1", "a1", "q2", "a2"},
		[]ArchiveAddress{slots[2].Addr, slots[3].Addr, slots[4].Addr, slots[5].Addr},
	)
	tally.reset()
	warmed, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, cur, warmed)
	warmReads, _ := tally.count()
	require.Zero(t, warmReads, "precondition: a warm re-read opens nothing")

	expectDropAndRewarm := func(t *testing.T, label string) WindowView {
		t.Helper()
		tally.reset()
		view, viewErr := s.WindowView(ctx, sid)
		require.NoError(t, viewErr, label)
		reads, _ := tally.count()
		require.Greater(t, reads, 0, "%s must drop the kept view so the next read loads from disk", label)
		tally.reset()
		again, againErr := s.WindowView(ctx, sid)
		require.NoError(t, againErr, label)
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
	require.Equal(t, 6, cur.State.Count)
	require.NotNil(t, cur.Anchor)
	require.Equal(t, 2, cur.Anchor.Ordinal)
	require.Equal(t, "user", cur.Anchor.Message.Role)
	require.Equal(t, "q1", cur.Anchor.Message.Content)
	require.Equal(t, slots[2].Addr, cur.Anchor.Addr)
	savingRequireLive(t, cur.Live,
		[]int{3, 4, 5},
		[]string{"assistant", "user", "assistant"},
		[]string{"a1", "q2", "a2"},
		[]ArchiveAddress{slots[3].Addr, slots[4].Addr, slots[5].Addr},
	)

	// 2. A rollback after an appended entry (take-back retraction span).
	rolled := savingAppendModel(t, s, sid, userMsg("q3"), ViewMembershipBoth)
	require.Equal(t, 6, rolled.Ordinal)
	require.NoError(t, s.RollbackWindow(ctx, sid, cur.State))
	cur = expectDropAndRewarm(t, "rollback window")
	require.Equal(t, []memory.ArchiveSpan{{Start: 6, End: 7}}, cur.Excluded)
	require.Equal(t, 7, cur.State.Count)
	require.Equal(t, 3, cur.State.Skip)
	require.NotNil(t, cur.Anchor)
	require.Equal(t, "q1", cur.Anchor.Message.Content)
	savingRequireLive(t, cur.Live,
		[]int{3, 4, 5},
		[]string{"assistant", "user", "assistant"},
		[]string{"a1", "q2", "a2"},
		[]ArchiveAddress{slots[3].Addr, slots[4].Addr, slots[5].Addr},
	)

	// 3. A restored window that moves the cursor backwards.
	beforeRestore := cur.State.Clone()
	restored := cur.State.Clone()
	restored.Skip = 1
	anchorRestore := 0
	restored.AnchorLine = &anchorRestore
	require.NoError(t, s.RestoreWindow(ctx, sid, beforeRestore, restored))
	cur = expectDropAndRewarm(t, "restore window")
	require.Equal(t, 1, cur.State.Skip)
	require.Equal(t, 7, cur.State.Count)
	require.NotNil(t, cur.Anchor)
	require.Equal(t, 0, cur.Anchor.Ordinal)
	require.Equal(t, "q0", cur.Anchor.Message.Content)
	require.Equal(t, slots[0].Addr, cur.Anchor.Addr)
	require.Equal(t, []memory.ArchiveSpan{{Start: 6, End: 7}}, cur.Excluded)
	savingRequireLive(t, cur.Live,
		[]int{1, 2, 3, 4, 5},
		[]string{"assistant", "user", "assistant", "user", "assistant"},
		[]string{"a0", "q1", "a1", "q2", "a2"},
		[]ArchiveAddress{slots[1].Addr, slots[2].Addr, slots[3].Addr, slots[4].Addr, slots[5].Addr},
	)

	// 4. A projection state change.
	pk := memory.ProjectionKey{ToolCallID: "call_proj", ArchiveLine: 1}
	require.NoError(t, s.SetProjectionState(sid, pk, memory.ProjectionCapped))
	cur = expectDropAndRewarm(t, "projection state")
	require.Equal(t, memory.ProjectionCapped, cur.State.Projection.Entries[pk])
	savingRequireLive(t, cur.Live,
		[]int{1, 2, 3, 4, 5},
		[]string{"assistant", "user", "assistant", "user", "assistant"},
		[]string{"a0", "q1", "a1", "q2", "a2"},
		[]ArchiveAddress{slots[1].Addr, slots[2].Addr, slots[3].Addr, slots[4].Addr, slots[5].Addr},
	)

	// 5. A tool-call projection effect and its retraction.
	effect, err := s.ProjectToolCalls(sid, []ToolCallProjectionEdit{{Target: ownerAddr, ToolCallID: "call_keep", ContentState: "capped", Text: "short"}})
	require.NoError(t, err)
	cur = expectDropAndRewarm(t, "project tool call")
	savingRequireLive(t, cur.Live,
		[]int{1, 2, 3, 4, 5},
		[]string{"assistant", "user", "assistant", "user", "assistant"},
		[]string{"a0", "q1", "a1", "q2", "a2"},
		[]ArchiveAddress{slots[1].Addr, slots[2].Addr, slots[3].Addr, slots[4].Addr, slots[5].Addr},
	)
	_, err = s.RetractToolCallEffects(sid, []ArchiveAddress{effect})
	require.NoError(t, err)
	cur = expectDropAndRewarm(t, "retract tool call effect")
	savingRequireLive(t, cur.Live,
		[]int{1, 2, 3, 4, 5},
		[]string{"assistant", "user", "assistant", "user", "assistant"},
		[]string{"a0", "q1", "a1", "q2", "a2"},
		[]ArchiveAddress{slots[1].Addr, slots[2].Addr, slots[3].Addr, slots[4].Addr, slots[5].Addr},
	)

	// Save is a no-op: it must succeed and leave both the kept view and the
	// saved window image untouched.
	metaBefore := savingReadFile(t, metaPath)
	tally.reset()
	require.NoError(t, s.Save(sid))
	saveReads, _ := tally.count()
	require.Zero(t, saveReads, "Save is a no-op and must not drop the kept view")
	afterSave, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, cur, afterSave)
	saveReads, _ = tally.count()
	require.Zero(t, saveReads)
	savingRequireLive(t, afterSave.Live,
		[]int{1, 2, 3, 4, 5},
		[]string{"assistant", "user", "assistant", "user", "assistant"},
		[]string{"a0", "q1", "a1", "q2", "a2"},
		[]ArchiveAddress{slots[1].Addr, slots[2].Addr, slots[3].Addr, slots[4].Addr, slots[5].Addr},
	)
	require.Equal(t, metaBefore, savingReadFile(t, metaPath), "Save must not change the saved window image")

	// 6. A restart starts cold; the cold read restores the same exact view.
	s = savingRestart(t, dir, s)
	_, tally = savingInstallTally(t, s, sid)
	tally.reset()
	cold, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	coldReads, _ := tally.count()
	require.Greater(t, coldReads, 0, "a restart must start cold and read from disk")
	require.Equal(t, cur, cold)
	savingRequireLive(t, cold.Live,
		[]int{1, 2, 3, 4, 5},
		[]string{"assistant", "user", "assistant", "user", "assistant"},
		[]string{"a0", "q1", "a1", "q2", "a2"},
		[]ArchiveAddress{slots[1].Addr, slots[2].Addr, slots[3].Addr, slots[4].Addr, slots[5].Addr},
	)
	tally.reset()
	rewarmed, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, cold, rewarmed)
	coldReads, _ = tally.count()
	require.Zero(t, coldReads, "after the cold read the view must be warm again")

	// 7. A clear moves the cursor past every entry and clears the kept view.
	beforeClear := cur.State.Clone()
	cleared := cur.State.Clone()
	cleared.Skip = cur.State.Count
	cleared.ClearFloor = cur.State.Count
	cleared.AnchorLine = nil
	cleared.DropExpiryNote = true
	require.NoError(t, s.CommitWindow(ctx, sid, beforeClear, cleared))
	tally.reset()
	clearView, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 7, clearView.State.Count)
	require.Equal(t, 7, clearView.State.Skip)
	require.Equal(t, 7, clearView.State.ClearFloor)
	require.Empty(t, clearView.Live, "a clear must drop every kept entry")
	require.Nil(t, clearView.Anchor)
	tally.reset()
	clearAgain, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, clearView, clearAgain)
	clearReads, _ := tally.count()
	require.Zero(t, clearReads)
	require.NoError(t, s.Close())
}

// A retention expiry that moves the window must drop the warm kept view and
// the next read must load the retained exact entry from disk.
func TestWindowKeptViewIsDroppedByRetentionExpiry(t *testing.T) {
	store, sid, _, _ := wiredModelRetentionSession(t)
	ctx := context.Background()
	// The fixture filled its kept window through real model appends. Restart
	// over the same files so the first tallied read starts from a cold view.
	base := store.BaseDir()
	require.NoError(t, store.Close(), "fixture: close the warm store before the cold restart")
	store, err := NewUnifiedStore(base)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	_, tally := savingInstallTally(t, store, sid)

	cold, err := store.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 4, cold.State.Count)
	require.Len(t, cold.Live, 4)
	coldReads, _ := tally.count()
	require.Greater(t, coldReads, 0, "positive control: the cold read must open retained lines")
	savingRequireLive(t, cold.Live,
		[]int{0, 1, 2, 3},
		[]string{"assistant", "tool", "user", "user"},
		[]string{"day one assistant", "day one tool result", "day one user", "day ten user"},
		[]ArchiveAddress{cold.Live[0].Addr, cold.Live[1].Addr, cold.Live[2].Addr, cold.Live[3].Addr},
	)
	surviving := cold.Live[3]
	tally.reset()
	warm, err := store.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, cold, warm)
	warmReads, _ := tally.count()
	require.Zero(t, warmReads, "precondition: the warm view opens nothing")

	removed, err := store.RetentionSweep(7)
	require.NoError(t, err)
	require.Equal(t, 1, removed, "exactly the aged rolled partition expires")

	tally.reset()
	expired, err := store.WindowView(ctx, sid)
	require.NoError(t, err)
	expiryReads, _ := tally.count()
	require.Greater(t, expiryReads, 0, "an expiry that moves the window must drop the kept view")
	require.Equal(t, 1, tally.openedAny([]ArchiveAddress{surviving.Addr}),
		"the surviving active entry must be read from its exact original address after expiry")
	require.Equal(t, 3, expired.State.Skip)
	require.Equal(t, 3, expired.State.ClearFloor, "what expired is gone: the floor is the cursor")
	require.Equal(t, 4, expired.State.Count)
	require.Contains(t, expired.ExpiryNote, "Retention expired older conversation content")
	require.Len(t, expired.Live, 1)
	require.Equal(t, surviving.Ordinal, expired.Live[0].Ordinal)
	require.Equal(t, surviving.Message.Role, expired.Live[0].Message.Role)
	require.Equal(t, surviving.Message.Content, expired.Live[0].Message.Content)
	require.Equal(t, surviving.Addr, expired.Live[0].Addr,
		"expiring the older rolled partition must preserve the active record's exact address")
	expiredAddr := expired.Live[0].Addr

	tally.reset()
	again, err := store.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, expired, again)
	againReads, _ := tally.count()
	require.Zero(t, againReads, "after the expiry rebuild the view must be warm again")
	require.Equal(t, expiredAddr, again.Live[0].Addr)
	require.NoError(t, store.Close())
}

// savingExactLineRecord builds one valid user model payload record whose encoded
// archive line (without the framing newline) is exactly lineLen bytes, and
// returns the record together with the exact content the fixture gave it.
func savingExactLineRecord(t *testing.T, id string, lineLen int, fill byte, ts time.Time) (ArchiveRecord, string) {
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
	require.GreaterOrEqual(t, pad, 0, "requested line length %d is below the record overhead %d", lineLen, len(line))
	content := strings.Repeat(string(fill), pad)
	rec.ModelMessage.Content = content
	line, err = json.Marshal(rec)
	require.NoError(t, err)
	require.Equal(t, lineLen, len(line), "the planted line must be exactly the requested length")
	return rec, content
}

func savingExactRecordBaseLen(t *testing.T, id string, ts time.Time) int {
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
	return len(line)
}

func savingAppendExactLines(t *testing.T, s *UnifiedStore, sizes []int, fills []byte, ts time.Time) (sid string, addrs []ArchiveAddress, contents []string, tally *savingReadTally) {
	t.Helper()
	require.Len(t, fills, len(sizes))
	sid = savingNewChat(t, s)
	archive, err := s.archiveStore(sid)
	require.NoError(t, err)
	for i, size := range sizes {
		rec, content := savingExactLineRecord(t, fmt.Sprintf("exact-%d", i), size, fills[i], ts)
		addr, appendErr := archive.Append(rec)
		require.NoError(t, appendErr)
		savingPlantRow(t, archive, ordinalRow{Slot: addr, Role: rec.ModelMessage.Role, TS: rec.Timestamp.Unix()})
		addrs = append(addrs, addr)
		contents = append(contents, content)
	}
	_, tally = savingInstallTally(t, s, sid)
	return sid, addrs, contents, tally
}

func savingRequireExactView(t *testing.T, view WindowView, addrs []ArchiveAddress, contents []string) {
	t.Helper()
	require.Equal(t, len(contents), view.State.Count)
	require.Len(t, view.Live, len(contents))
	for i, wantContent := range contents {
		require.Equal(t, i, view.Live[i].Ordinal)
		require.Equal(t, "user", view.Live[i].Message.Role)
		require.Equal(t, wantContent, view.Live[i].Message.Content, "kept message %d must carry its exact content", i)
		require.Equal(t, addrs[i], view.Live[i].Addr, "kept message %d must carry its exact address", i)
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
		sizes := []int{savingChatKeptBudget}
		require.Equal(t, 8*1024*1024, sizes[0], "the per-chat budget is the specification's literal 8 MiB")
		sid, addrs, contents, tally := savingAppendExactLines(t, s, sizes, []byte{'x'}, ts)
		require.Len(t, addrs, 1)
		require.Len(t, contents[0], 8*1024*1024-savingExactRecordBaseLen(t, "exact-0", ts))

		cold, err := s.WindowView(ctx, sid)
		require.NoError(t, err)
		savingRequireExactView(t, cold, addrs, contents)
		coldReads, _ := tally.count()
		require.Greater(t, coldReads, 0, "positive control: the read counter must see the cold read")

		tally.reset()
		warm, err := s.WindowView(ctx, sid)
		require.NoError(t, err)
		savingRequireExactView(t, warm, addrs, contents)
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
		// The two stored line lengths sum to exactly 8 MiB + 1 byte.
		sizes := []int{savingChatKeptBudget - 4096, 4097}
		require.Equal(t, 8*1024*1024+1, sizes[0]+sizes[1])
		sid, addrs, contents, tally := savingAppendExactLines(t, s, sizes, []byte{'a', 'b'}, ts)
		require.Len(t, addrs, 2)

		cold, err := s.WindowView(ctx, sid)
		require.NoError(t, err)
		savingRequireExactView(t, cold, addrs, contents)
		require.Greater(t, func() int { n, _ := tally.count(); return n }(), 0, "positive control: the read counter must see the cold read")

		tally.reset()
		warm1, err := s.WindowView(ctx, sid)
		require.NoError(t, err)
		savingRequireExactView(t, warm1, addrs, contents)
		require.Equal(t, cold, warm1, "the uncached read must return the same view")
		reads1, scans1 := tally.count()
		require.Zero(t, scans1)
		require.Equal(t, 2, reads1, "one byte over 8 MiB must read the kept lines from disk")
		require.Equal(t, 2, tally.openedAny(addrs))

		tally.reset()
		warm2, err := s.WindowView(ctx, sid)
		require.NoError(t, err)
		require.Equal(t, cold, warm2)
		savingRequireExactView(t, warm2, addrs, contents)
		reads2, _ := tally.count()
		require.Equal(t, 2, reads2, "an over-budget chat must stay uncached on every read")
		require.NoError(t, s.Close())
	})
}

// Ten chats with exactly 8 MiB of kept lines each (80 MiB in all) are all kept
// in memory. A separate fixture totals exactly 80 MiB + 1 byte across eleven
// chats while every chat stays within its 8 MiB limit: nine full chats, one
// shrunk chat and one small chat grown by one byte. At that total at least one
// chat must come from disk, while every chat returns its exact content and
// address.
func TestWindowKeepsEightyMiBAcrossChats(t *testing.T) {
	ctx := context.Background()
	ts := savingDay()

	t.Run("exactly eighty MiB", func(t *testing.T) {
		dir := t.TempDir()
		s := savingRestart(t, dir, nil)

		const fullChats = 10
		require.Equal(t, 80*1024*1024, fullChats*savingChatKeptBudget, "ten chats of 8 MiB are the specification's literal 80 MiB")
		sids := make([]string, 0, fullChats)
		tallies := make([]*savingReadTally, 0, fullChats)
		addrsByChat := make([][]ArchiveAddress, 0, fullChats)
		contentsByChat := make([][]string, 0, fullChats)
		for i := 0; i < fullChats; i++ {
			sid, addrs, contents, tally := savingAppendExactLines(t, s, []int{savingChatKeptBudget}, []byte{byte('a' + i)}, ts)
			require.Len(t, addrs, 1)
			require.Len(t, contents, 1)
			sids = append(sids, sid)
			tallies = append(tallies, tally)
			addrsByChat = append(addrsByChat, addrs)
			contentsByChat = append(contentsByChat, contents)
		}

		// Warm every chat: 10 x 8 MiB = exactly 80 MiB kept.
		for i, sid := range sids {
			view, err := s.WindowView(ctx, sid)
			require.NoError(t, err)
			savingRequireExactView(t, view, addrsByChat[i], contentsByChat[i])
			tallies[i].reset()
		}

		// Every chat must still be warm: re-reading all ten opens no line.
		for i, sid := range sids {
			view, err := s.WindowView(ctx, sid)
			require.NoError(t, err)
			savingRequireExactView(t, view, addrsByChat[i], contentsByChat[i])
			reads, _ := tallies[i].count()
			if reads != 0 {
				t.Fatalf("chat %d of 10 at exactly 80 MiB in all was not kept: warm re-read opened %d records", i, reads)
			}
		}
		require.NoError(t, s.Close())
	})

	t.Run("one byte over eighty MiB", func(t *testing.T) {
		dir := t.TempDir()
		s := savingRestart(t, dir, nil)

		baseLen := savingExactRecordBaseLen(t, "exact-0", ts)
		smallSize := baseLen + 1
		grownSmallSize := smallSize + 1
		shrunkSize := savingChatKeptBudget - smallSize
		sizes := make([]int, 0, 11)
		fills := make([]byte, 0, 11)
		for i := 0; i < 9; i++ {
			sizes = append(sizes, savingChatKeptBudget)
			fills = append(fills, byte('a'+i))
		}
		sizes = append(sizes, shrunkSize, grownSmallSize)
		fills = append(fills, 'j', 'z')
		require.Len(t, sizes, 11)
		total := 0
		for i, size := range sizes {
			total += size
			require.LessOrEqual(t, size, savingChatKeptBudget, "chat %d must stay within the 8 MiB per-chat limit", i)
			require.GreaterOrEqual(t, size, baseLen, "chat %d must fit its record", i)
		}
		require.Equal(t, 80*1024*1024+1, total, "the fixture must total exactly 80 MiB + 1 byte")
		require.Equal(t, smallSize+1, grownSmallSize)
		require.Equal(t, savingChatKeptBudget-smallSize, shrunkSize)

		sids := make([]string, 0, len(sizes))
		tallies := make([]*savingReadTally, 0, len(sizes))
		addrsByChat := make([][]ArchiveAddress, 0, len(sizes))
		contentsByChat := make([][]string, 0, len(sizes))
		for i, size := range sizes {
			sid, addrs, contents, tally := savingAppendExactLines(t, s, []int{size}, []byte{fills[i]}, ts)
			require.Len(t, addrs, 1)
			require.Len(t, contents, 1)
			if i == len(sizes)-1 {
				require.Len(t, contents[0], 2, "the small chat carries exactly two content bytes")
			}
			sids = append(sids, sid)
			tallies = append(tallies, tally)
			addrsByChat = append(addrsByChat, addrs)
			contentsByChat = append(contentsByChat, contents)
		}

		for i, sid := range sids {
			view, err := s.WindowView(ctx, sid)
			require.NoError(t, err)
			savingRequireExactView(t, view, addrsByChat[i], contentsByChat[i])
			tallies[i].reset()
		}

		totalOpens := 0
		for i, sid := range sids {
			view, readErr := s.WindowView(ctx, sid)
			require.NoError(t, readErr)
			savingRequireExactView(t, view, addrsByChat[i], contentsByChat[i])
			reads, _ := tallies[i].count()
			totalOpens += reads
		}
		if totalOpens == 0 {
			t.Fatal("with exactly 80 MiB + 1 byte of kept lines in all and no chat over 8 MiB, at least one chat must be read from disk, but every chat was still served from memory")
		}
		require.NoError(t, s.Close())
	})
}
