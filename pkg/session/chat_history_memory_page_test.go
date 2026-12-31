package session

import (
	"context"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

// RULING-B (P/RULING-B.md, 30 Dec 10:58Z): while a chat has unconfirmed lines
// (a line written but not confirmed), readChatHistoryPage fixes the end of the
// accepted lines, opens the published root read-only, applies the collected
// mutations in memory, runs the normal selection there and throws the tree
// away. So a line that is written but not confirmed is already on the newest
// page, exactly once, in the position the saved page will later give it, and
// the page read from memory equals the page after the confirmation in content,
// order and positions.
//
// Oracle: the decision above and the acceptance order of the appends. The real
// store, saver and reducer are in use; only the disk confirmation is held,
// through the approved SetSyncChatFileForTest hook.

// historyHoldChatSync holds the next real disk confirmation of one chat and
// reports when the save worker reached it.
func historyHoldChatSync(t *testing.T, s *UnifiedStore, sid string) *savingSyncHold {
	t.Helper()
	hold := newSavingSyncHold(savingUnderDir(savingSessionDir(s, sid)))
	s.SetSyncChatFileForTest(hold.hook)
	t.Cleanup(func() {
		hold.shut()
		s.SetSyncChatFileForTest(nil)
	})
	return hold
}

// historyWaitHeld waits until the held confirmation was reached, so the
// unconfirmed write is staged and the saver provably did not confirm it.
func historyWaitHeld(t *testing.T, hold *savingSyncHold) {
	t.Helper()
	select {
	case <-hold.held:
	case <-time.After(savingGuard):
		t.Fatal("the held disk confirmation never reached the sync hook")
	}
}

// historyWaitSaved waits for the released confirmation and fails on any
// refusal.
func historyWaitSaved(t *testing.T, s *UnifiedStore, sid string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), savingGuard)
	defer cancel()
	require.NoError(t, s.WaitSaved(ctx, sid), "the released confirmation must confirm")
}

// historyReadWithin runs one page read with its own bound.
func historyReadWithin(t *testing.T, s *UnifiedStore, sid string, opts ChatHistoryPageOptions, within time.Duration) (ChatHistoryPage, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	return s.ReadChatHistoryPage(ctx, sid, opts)
}

func historyCountID(page ChatHistoryPage, id string) int {
	n := 0
	for _, e := range page.Entries {
		if e.Entry.ID == id {
			n++
		}
	}
	return n
}

// historyLiveChat creates one chat on the fixed archive day with two confirmed
// seed lines.
func historyLiveChat(t *testing.T, s *UnifiedStore) (string, time.Time) {
	t.Helper()
	meta, err := s.NewSession(SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	historyArchiveDay(t, s, meta.ID, "2026-02-03")
	day := savingDay()
	for i, id := range []string{"seed-1", "seed-2"} {
		addr, err := s.AppendTranscriptAddressed(meta.ID, TranscriptEntry{
			ID: id, Role: "user", Content: "saved seed line " + id, AgentID: "mia",
			Timestamp: day.Add(time.Duration(i) * time.Second), ViewMembership: ViewMembershipChat,
		})
		require.NoError(t, err)
		require.NotNil(t, addr)
	}
	return meta.ID, day
}

// historyUnconfirmedCase is one kind of line the decision names: the person's
// message, the answer, the tool end, the refusal, the note and the Stop entry.
type historyUnconfirmedCase struct {
	name string
	// prepare appends the kind's confirmed context; a tool-call owner record is
	// returned so the unconfirmed effect can name it.
	prepare func(t *testing.T, s *UnifiedStore, sid string, day time.Time) ArchiveAddress
	// live appends the one line that stays unconfirmed. It returns the page
	// entry id when the kind adds its own page entry ("" for an effect that
	// only changes an earlier entry) and the address when the position is the
	// test's oracle.
	live func(t *testing.T, s *UnifiedStore, sid string, day time.Time, owner ArchiveAddress) (string, *ArchiveAddress)
	// assert checks the newest page the decision promises.
	assert func(t *testing.T, page ChatHistoryPage, sid, entryID string, addr *ArchiveAddress)
}

func historyUnconfirmedCases() []historyUnconfirmedCase {
	return []historyUnconfirmedCase{
		{
			name:    "persons_message",
			prepare: func(*testing.T, *UnifiedStore, string, time.Time) ArchiveAddress { return ArchiveAddress{} },
			live: func(t *testing.T, s *UnifiedStore, sid string, day time.Time, _ ArchiveAddress) (string, *ArchiveAddress) {
				addr, err := s.AppendTranscriptAddressedContext(TurnWaitsLater, sid, TranscriptEntry{
					ID: "live-user", Role: "user", Content: "live person line", AgentID: "mia",
					Timestamp: day.Add(time.Minute), ViewMembership: ViewMembershipChat,
				})
				require.NoError(t, err, "a turn write is accepted before its confirmation")
				return "live-user", &addr
			},
			assert: func(t *testing.T, page ChatHistoryPage, sid, entryID string, addr *ArchiveAddress) {
				require.Equal(t, []string{"seed-1", "seed-2", "live-user"}, historyIDs(page))
				require.Equal(t, 1, historyCountID(page, "live-user"), "the unconfirmed line is exactly once")
				last := page.Entries[len(page.Entries)-1]
				require.Equal(t, "user", last.Entry.Role)
				require.Equal(t, "live person line", last.Entry.Content)
				require.NotNil(t, addr)
				require.Equal(t, historyExpectedPosition(sid, *addr), last.Position, "same position recipe as the saved page")
			},
		},
		{
			name:    "answer",
			prepare: func(*testing.T, *UnifiedStore, string, time.Time) ArchiveAddress { return ArchiveAddress{} },
			live: func(t *testing.T, s *UnifiedStore, sid string, day time.Time, _ ArchiveAddress) (string, *ArchiveAddress) {
				slot, _, err := s.AppendModelMessage(TurnWaitsLater, sid, ModelAppend{
					Message: asstMsg("live answer"), ViewMembership: ViewMembershipBoth,
					Source: EntrySource{Kind: "agent", Principal: "tester"}, AgentID: "mia",
				})
				require.NoError(t, err, "a turn write is accepted before its confirmation")
				return "", &slot.Addr
			},
			assert: func(t *testing.T, page ChatHistoryPage, sid, entryID string, addr *ArchiveAddress) {
				require.Len(t, page.Entries, 3, "the answer is on the newest page")
				last := page.Entries[len(page.Entries)-1]
				require.Equal(t, "assistant", last.Entry.Role)
				require.Equal(t, "live answer", last.Entry.Content)
				require.NotNil(t, addr)
				require.Equal(t, historyExpectedPosition(sid, *addr), last.Position)
				require.Equal(t, 1, historyCountID(page, last.Entry.ID), "the answer is exactly once")
			},
		},
		{
			name: "tool_end",
			prepare: func(t *testing.T, s *UnifiedStore, sid string, day time.Time) ArchiveAddress {
				return appendCall(t, s, sid, "call-live", "pending", day.Add(2*time.Second))
			},
			live: func(t *testing.T, s *UnifiedStore, sid string, day time.Time, owner ArchiveAddress) (string, *ArchiveAddress) {
				_, err := s.SettleToolCallContext(TurnWaitsLater, sid, owner, "pending", ToolCall{
					ID: "call-live", Tool: "web_search", Status: "success",
					Result: map[string]any{"text": "live result"},
				})
				require.NoError(t, err, "a turn write is accepted before its confirmation")
				return "", nil
			},
			assert: func(t *testing.T, page ChatHistoryPage, sid, entryID string, addr *ArchiveAddress) {
				require.Equal(t, []string{"seed-1", "seed-2", "call-live"}, historyIDs(page),
					"the settled tool-call owner is the newest entry, exactly once")
				call := page.Entries[2].Entry.ToolCalls
				require.Len(t, call, 1)
				require.Equal(t, "success", call[0].Status, "the unconfirmed tool end is already on the page")
				require.Equal(t, map[string]any{"text": "live result"}, call[0].Result)
			},
		},
		{
			name: "refusal",
			prepare: func(t *testing.T, s *UnifiedStore, sid string, day time.Time) ArchiveAddress {
				return appendCall(t, s, sid, "call-refused", "pending", day.Add(2*time.Second))
			},
			live: func(t *testing.T, s *UnifiedStore, sid string, day time.Time, owner ArchiveAddress) (string, *ArchiveAddress) {
				_, err := s.SettleToolCallContext(TurnWaitsLater, sid, owner, "pending", ToolCall{
					ID: "call-refused", Tool: "bash", Status: "denied",
					Result: map[string]any{"error": true, "text": "Not run: stop accepted", "reason": "stop accepted", "permanent": true},
				})
				require.NoError(t, err, "a turn write is accepted before its confirmation")
				return "", nil
			},
			assert: func(t *testing.T, page ChatHistoryPage, sid, entryID string, addr *ArchiveAddress) {
				require.Equal(t, []string{"seed-1", "seed-2", "call-refused"}, historyIDs(page),
					"the refused tool call is the newest entry, exactly once")
				call := page.Entries[2].Entry.ToolCalls
				require.Len(t, call, 1)
				require.Equal(t, "denied", call[0].Status, "the unconfirmed refusal is already on the page")
				require.Equal(t, map[string]any{"error": true, "text": "Not run: stop accepted", "reason": "stop accepted", "permanent": true}, call[0].Result)
			},
		},
		{
			name:    "note",
			prepare: func(*testing.T, *UnifiedStore, string, time.Time) ArchiveAddress { return ArchiveAddress{} },
			live: func(t *testing.T, s *UnifiedStore, sid string, day time.Time, _ ArchiveAddress) (string, *ArchiveAddress) {
				addr, err := s.AppendTranscriptAddressedContext(TurnWaitsLater, sid, TranscriptEntry{
					ID: "live-note", Type: EntryTypeContextWindowNotice, Role: "system", AgentID: "mia",
					TurnID: "turn-note", Timestamp: day.Add(time.Minute), ViewMembership: ViewMembershipChat,
					ContextWindowNotice: &generated.ContextWindowNotice{Kind: "mid_turn", Message: "window filled before opening"},
				})
				require.NoError(t, err, "a turn write is accepted before its confirmation")
				return "live-note", &addr
			},
			assert: func(t *testing.T, page ChatHistoryPage, sid, entryID string, addr *ArchiveAddress) {
				require.Equal(t, []string{"seed-1", "seed-2", "live-note"}, historyIDs(page))
				require.Equal(t, 1, historyCountID(page, "live-note"), "the note is exactly once")
				last := page.Entries[len(page.Entries)-1]
				require.Equal(t, EntryTypeContextWindowNotice, last.Entry.Type)
				require.NotNil(t, last.Entry.ContextWindowNotice, "the classified notice payload stays whole")
				require.Equal(t, generated.ContextWindowNoticeKind("mid_turn"), last.Entry.ContextWindowNotice.Kind)
				require.Equal(t, "window filled before opening", last.Entry.ContextWindowNotice.Message)
				require.NotNil(t, addr)
				require.Equal(t, historyExpectedPosition(sid, *addr), last.Position)
			},
		},
		{
			name: "stop_entry",
			prepare: func(t *testing.T, s *UnifiedStore, sid string, day time.Time) ArchiveAddress {
				_, err := s.AppendTranscriptAddressed(sid, TranscriptEntry{
					ID: "assistant-stop", Role: "assistant", Content: "partial answer", TurnID: "turn-stop",
					AgentID: "mia", Timestamp: day.Add(2 * time.Second), ViewMembership: ViewMembershipChat,
				})
				require.NoError(t, err)
				return ArchiveAddress{}
			},
			live: func(t *testing.T, s *UnifiedStore, sid string, day time.Time, _ ArchiveAddress) (string, *ArchiveAddress) {
				addr, err := s.AppendTranscriptAddressedContext(TurnWaitsLater, sid, TranscriptEntry{
					ID: "live-stop", Type: EntryTypeTurnCancelled, TurnID: "turn-stop", CancelMethod: "graceful",
					AgentID: "mia", Timestamp: day.Add(time.Minute), ViewMembership: ViewMembershipChat,
				})
				require.NoError(t, err, "a turn write is accepted before its confirmation")
				return "live-stop", &addr
			},
			assert: func(t *testing.T, page ChatHistoryPage, sid, entryID string, addr *ArchiveAddress) {
				require.Equal(t, []string{"seed-1", "seed-2", "assistant-stop", "live-stop"}, historyIDs(page))
				require.Equal(t, 1, historyCountID(page, "live-stop"), "the Stop entry is exactly once")
				last := page.Entries[len(page.Entries)-1]
				require.Equal(t, EntryTypeTurnCancelled, last.Entry.Type)
				require.Equal(t, "turn-stop", last.Entry.TurnID)
				require.True(t, page.Entries[2].Entry.Truncated, "the unconfirmed Stop entry already marks the answer truncated")
				require.Equal(t, "cancelled", page.Entries[2].Entry.TruncationReason)
				require.NotNil(t, addr)
				require.Equal(t, historyExpectedPosition(sid, *addr), last.Position)
			},
		},
	}
}

// TestChatHistoryPage_UnconfirmedLineFromMemory (brief item 1) proves the
// held-back page settles: one unconfirmed line of each kind is on the newest
// page, exactly once, in the right place.
func TestChatHistoryPage_UnconfirmedLineFromMemory(t *testing.T) {
	s := newTestStore(t)
	for _, c := range historyUnconfirmedCases() {
		t.Run(c.name, func(t *testing.T) {
			sid, day := historyLiveChat(t, s)
			owner := c.prepare(t, s, sid, day)
			settleChatPages(t, s, sid)
			hold := historyHoldChatSync(t, s, sid)
			entryID, addr := c.live(t, s, sid, day, owner)
			historyWaitHeld(t, hold)
			page := historyRead(t, s, sid, historyOptions(40))
			c.assert(t, page, sid, entryID, addr)
		})
	}
}

// TestChatHistoryPage_MemoryPageEqualsSavedPage (brief item 2) compares the
// whole public page: the page read from memory and the page after the
// confirmation have the same entries, flags and page info.
func TestChatHistoryPage_MemoryPageEqualsSavedPage(t *testing.T) {
	s := newTestStore(t)
	for _, c := range historyUnconfirmedCases() {
		t.Run(c.name, func(t *testing.T) {
			sid, day := historyLiveChat(t, s)
			owner := c.prepare(t, s, sid, day)
			settleChatPages(t, s, sid)
			hold := historyHoldChatSync(t, s, sid)
			entryID, addr := c.live(t, s, sid, day, owner)
			historyWaitHeld(t, hold)

			before := historyRead(t, s, sid, historyOptions(40))
			c.assert(t, before, sid, entryID, addr)

			hold.shut()
			historyWaitSaved(t, s, sid)
			settleChatPages(t, s, sid)
			after := historyRead(t, s, sid, historyOptions(40))

			require.Equal(t, before.Entries, after.Entries, "same content, order and positions after the confirmation")
			require.Equal(t, before.HasEarlier, after.HasEarlier)
			require.Equal(t, before.HasLater, after.HasLater)
			require.Equal(t, before.NextBefore, after.NextBefore)
			require.Equal(t, before.NextAfter, after.NextAfter)
			require.Equal(t, before.PageInfo, after.PageInfo)
		})
	}
}
