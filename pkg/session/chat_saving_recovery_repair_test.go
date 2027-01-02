package session

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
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

	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/memory"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// Shared setup for the crash-repair and kept-window tests of chat saving.

func savingDay() time.Time {
	return time.Date(2026, 2, 3, 10, 0, 0, 0, time.UTC)
}

// savingRestart closes the previous store when there is one and opens a fresh
// store over the same directory, as a restart would.
func savingRestart(t *testing.T, dir string, old *UnifiedStore) *UnifiedStore {
	t.Helper()
	if old != nil {
		require.NoError(t, old.Close())
	}
	s, err := NewUnifiedStore(dir)
	require.NoError(t, err)
	closeStoreAtCleanup(t, s)
	s.stopStatsFlusher()
	return s
}

func savingNewChat(t *testing.T, s *UnifiedStore) string {
	t.Helper()
	meta, err := s.NewSession(SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	historyArchiveDay(t, s, meta.ID, "2026-02-03")
	return meta.ID
}

func savingAppendModel(t *testing.T, s *UnifiedStore, sid string, msg providers.Message, membership string) ModelSlot {
	t.Helper()
	slot, _, err := s.AppendModelMessage(context.Background(), sid, ModelAppend{
		Message: msg, ViewMembership: membership, Source: EntrySource{Kind: sourceKindForRole(msg.Role)}, AgentID: "mia",
	})
	require.NoError(t, err)
	return slot
}

func savingPayloadRecord(t *testing.T, id, membership string, msg providers.Message, source EntrySource, ts time.Time) ArchiveRecord {
	t.Helper()
	mp, err := EncodeModelPayload(msg)
	require.NoError(t, err)
	return ArchiveRecord{
		TranscriptEntry: TranscriptEntry{
			ID: id, Role: msg.Role, Content: msg.Content, ViewMembership: membership, Timestamp: ts, AgentID: "mia",
		},
		ModelMessage: &mp,
		Source:       &source,
	}
}

// savingPlantRow appends one order record without going through the store's
// public append, so a test can place a complete record for a line it then cuts.
func savingPlantRow(t *testing.T, store *ArchiveDayStore, row ordinalRow) ordinalRow {
	t.Helper()
	store.mu.Lock()
	defer store.mu.Unlock()
	out, err := store.appendOrdinalRowLocked(row)
	require.NoError(t, err)
	return out
}

func savingOrdinalCount(t *testing.T, store *ArchiveDayStore) int {
	t.Helper()
	n, err := store.OrdinalCount()
	require.NoError(t, err)
	return n
}

func savingSessionDir(s *UnifiedStore, sid string) string {
	return filepath.Join(s.BaseDir(), sid)
}

func savingReadFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	return b
}

// savingSplitLines returns the non-empty lines of a file, each without its
// trailing newline.
func savingSplitLines(data []byte) []string {
	text := strings.TrimSuffix(string(data), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// savingExpectedOffsets computes the byte offsets of newline-framed lines.
func savingExpectedOffsets(lines []string) []int64 {
	out := make([]int64, 0, len(lines))
	var off int64
	for _, line := range lines {
		out = append(out, off)
		off += int64(len(line)) + 1
	}
	return out
}

func savingReadOffsets(t *testing.T, path string) []int64 {
	t.Helper()
	data := savingReadFile(t, path)
	require.Zero(t, len(data)%ordinalOffsetSize, "the offsets file must hold whole entries")
	out := make([]int64, 0, len(data)/ordinalOffsetSize)
	for off := 0; off < len(data); off += ordinalOffsetSize {
		out = append(out, int64(binary.BigEndian.Uint64(data[off:off+ordinalOffsetSize])))
	}
	return out
}

func savingRequireLive(t *testing.T, live []ModelSlot, ordinals []int, roles, contents []string, addrs []ArchiveAddress) {
	t.Helper()
	if len(live) != len(ordinals) || len(roles) != len(ordinals) || len(contents) != len(ordinals) || len(addrs) != len(ordinals) {
		t.Fatalf("live window check mismatch: got %d entries, want %d", len(live), len(ordinals))
	}
	for i := range ordinals {
		require.Equal(t, ordinals[i], live[i].Ordinal, "entry %d ordinal", i)
		require.Equal(t, roles[i], live[i].Message.Role, "entry %d role", i)
		require.Equal(t, contents[i], live[i].Message.Content, "entry %d content", i)
		require.Equal(t, addrs[i], live[i].Addr, "entry %d address", i)
	}
}

func savingEncodeOffsets(offsets []int64) []byte {
	out := make([]byte, 0, len(offsets)*ordinalOffsetSize)
	for _, off := range offsets {
		var buf [ordinalOffsetSize]byte
		binary.BigEndian.PutUint64(buf[:], uint64(off))
		out = append(out, buf[:]...)
	}
	return out
}

// A crash can leave complete model lines on disk after the last published order
// record. Reopening the chat must rebuild the missing order for those lines at
// their original addresses and let the chat continue where it stopped.
func TestReopenRebuildsOrderForSavedModelTail(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)

	seed0 := savingAppendModel(t, s, sid, userMsg("first question"), ViewMembershipBoth)
	seed1 := savingAppendModel(t, s, sid, asstMsg("first answer"), ViewMembershipBoth)

	archive, err := s.archiveStore(sid)
	require.NoError(t, err)
	ts := savingDay().Add(2 * time.Hour)
	tsInput := savingDay().Add(time.Hour)

	// Plain chat line: no model content, so it must never take an order place.
	plainAddr, err := archive.Append(ArchiveRecord{TranscriptEntry: TranscriptEntry{
		ID: "plain-line", Role: "user", Content: "plain chat line", ViewMembership: ViewMembershipChat, Timestamp: ts, AgentID: "mia",
	}})
	require.NoError(t, err)

	// Saved input that was never placed into the model view: no order place yet.
	inputRec := savingPayloadRecord(t, "saved-input", ViewMembershipChat, userMsg("saved input not yet placed"), EntrySource{Kind: "user"}, tsInput)
	inputAddr, err := archive.Append(inputRec)
	require.NoError(t, err)

	// A tool-call settle effect: chat-only metadata, no model content.
	_, err = archive.Append(ArchiveRecord{
		TranscriptEntry: TranscriptEntry{ID: "settle-effect", Type: EntryTypeToolCallEffect, ViewMembership: ViewMembershipChat, Timestamp: ts, AgentID: "mia"},
		ToolCallEffect: &ToolCallEffect{Settle: &ToolCallSettle{
			Target: plainAddr, IfStatus: "pending",
			ToolCall: ToolCall{ID: "call_plain", Tool: "web_search", Status: "success"},
		}},
	})
	require.NoError(t, err)

	userRec := savingPayloadRecord(t, "tail-user", ViewMembershipBoth, userMsg("next question"), EntrySource{Kind: "user"}, ts)
	userAddr, err := archive.Append(userRec)
	require.NoError(t, err)

	_, err = archive.Append(ArchiveRecord{TranscriptEntry: TranscriptEntry{
		ID: "plain-between", Role: "assistant", Content: "plain between model lines", ViewMembership: ViewMembershipChat, Timestamp: ts, AgentID: "mia",
	}})
	require.NoError(t, err)

	assistantMessage := providers.Message{
		Role: "assistant", Content: "calling a tool",
		ToolCalls: []providers.ToolCall{{ID: "call_planted", Name: "web_search", Arguments: map[string]any{}}},
	}
	asstRec := savingPayloadRecord(t, "tail-assistant", ViewMembershipBoth, assistantMessage, EntrySource{Kind: "agent"}, ts)
	asstAddr, err := archive.Append(asstRec)
	require.NoError(t, err)

	toolRec := savingPayloadRecord(t, "tail-tool", ViewMembershipModel, providers.Message{Role: "tool", ToolCallID: "call_planted", Content: "tool output"}, EntrySource{Kind: "tool"}, ts)
	toolRec.ToolResultFor = &ToolResultFor{AssistantEntryID: asstRec.ID, ToolCallID: "call_planted"}
	toolAddr, err := archive.Append(toolRec)
	require.NoError(t, err)

	refRec := ArchiveRecord{
		TranscriptEntry: TranscriptEntry{ID: "tail-ref", Type: EntryTypeModelRef, ViewMembership: ViewMembershipModel, Timestamp: ts, AgentID: "mia"},
		ModelRef:        &ModelRef{EntryID: inputAddr.EntryID, PartitionKey: inputAddr.PartitionKey, ByteOffset: inputAddr.ByteOffset},
	}
	refAddr, err := archive.Append(refRec)
	require.NoError(t, err)

	// A second tool call reuses the same call id with its own issuing entry, so
	// the rebuilt order must keep both results attached to their own issuer.
	assistant2Message := providers.Message{
		Role: "assistant", Content: "calling a tool again",
		ToolCalls: []providers.ToolCall{{ID: "call_planted", Name: "web_search", Arguments: map[string]any{}}},
	}
	asst2Rec := savingPayloadRecord(t, "tail-assistant-2", ViewMembershipBoth, assistant2Message, EntrySource{Kind: "agent"}, ts)
	asst2Addr, err := archive.Append(asst2Rec)
	require.NoError(t, err)
	tool2Rec := savingPayloadRecord(t, "tail-tool-2", ViewMembershipModel, providers.Message{Role: "tool", ToolCallID: "call_planted", Content: "second tool output"}, EntrySource{Kind: "tool"}, ts)
	tool2Rec.ToolResultFor = &ToolResultFor{AssistantEntryID: asst2Rec.ID, ToolCallID: "call_planted"}
	tool2Addr, err := archive.Append(tool2Rec)
	require.NoError(t, err)

	// A final plain line so the tail does not end on a model record.
	_, err = archive.Append(ArchiveRecord{TranscriptEntry: TranscriptEntry{
		ID: "plain-after", Role: "assistant", Content: "plain after", ViewMembership: ViewMembershipChat, Timestamp: ts, AgentID: "mia",
	}})
	require.NoError(t, err)

	transcriptPath := filepath.Join(savingSessionDir(s, sid), archiveCurrentFile)
	archiveBefore := savingReadFile(t, transcriptPath)
	rowsBefore := savingReadFile(t, archive.ordinalRowsPath())
	offsetsBefore := savingReadFile(t, archive.ordinalOffsetsPath())

	s = savingRestart(t, dir, s)

	view, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 8, view.State.Count, "reopen must count every saved model entry in the tail")
	if len(view.Live) != 8 {
		t.Fatalf("reopen must rebuild order for the eight saved model entries in the tail, got %d entries", len(view.Live))
	}
	wantRoles := []string{"user", "assistant", "user", "assistant", "tool", "user", "assistant", "tool"}
	wantContents := []string{"first question", "first answer", "next question", "calling a tool", "tool output", "saved input not yet placed", "calling a tool again", "second tool output"}
	wantTurns := []int{1, 1, 2, 2, 2, 3, 3, 3}
	wantAddrs := []ArchiveAddress{seed0.Addr, seed1.Addr, userAddr, asstAddr, toolAddr, refAddr, asst2Addr, tool2Addr}
	wantTS := []int64{seed0.TS, seed1.TS, ts.Unix(), ts.Unix(), ts.Unix(), tsInput.Unix(), ts.Unix(), ts.Unix()}
	for i := range wantRoles {
		got := view.Live[i]
		require.Equal(t, i, got.Ordinal, "entry %d keeps its order number", i)
		require.Equal(t, wantRoles[i], got.Message.Role, "entry %d role", i)
		require.Equal(t, wantContents[i], got.Message.Content, "entry %d content", i)
		require.Equal(t, wantTurns[i], got.UserTurn, "entry %d turn counter", i)
		require.Equal(t, wantAddrs[i], got.Addr, "entry %d keeps its original address", i)
		require.Equal(t, wantTS[i], got.TS, "entry %d timestamp", i)
	}
	require.Equal(t, "call_planted", view.Live[3].Message.ToolCalls[0].ID, "the assistant entry keeps its issued call id")
	require.Equal(t, "call_planted", view.Live[4].Message.ToolCallID, "the tool result keeps its call id")
	require.Equal(t, "call_planted", view.Live[6].Message.ToolCalls[0].ID, "the second assistant shares the call id")
	require.Equal(t, "call_planted", view.Live[7].Message.ToolCallID, "the second tool result keeps its call id")

	archive, err = s.archiveStore(sid)
	require.NoError(t, err)
	require.Equal(t, 8, savingOrdinalCount(t, archive))
	rows, err := archive.readOrdinalRows(0, 8)
	require.NoError(t, err)
	require.Len(t, rows, 8)
	for i, row := range rows {
		require.Equal(t, i, row.Ordinal)
	}
	require.Equal(t, seed0.Addr, rows[0].Slot)
	require.Equal(t, seed1.Addr, rows[1].Slot)
	require.Equal(t, userAddr, rows[2].Slot)
	require.Equal(t, "user", rows[2].Role)
	require.Nil(t, rows[2].Source)
	require.Equal(t, asstAddr, rows[3].Slot)
	require.Equal(t, "assistant", rows[3].Role)
	require.Equal(t, []string{"call_planted"}, rows[3].CallIDs)
	require.Equal(t, toolAddr, rows[4].Slot)
	require.Equal(t, "tool", rows[4].Role)
	require.Equal(t, "call_planted", rows[4].ToolCallID)
	require.Equal(t, refAddr, rows[5].Slot, "a placement record keeps its own address as the slot")
	require.NotNil(t, rows[5].Source)
	require.Equal(t, inputAddr, *rows[5].Source, "the placement record keeps the exact source address")
	require.Equal(t, "user", rows[5].Role)
	require.Equal(t, tsInput.Unix(), rows[5].TS, "the placement record takes the source timestamp")
	require.Equal(t, 3, rows[5].UserTurn)
	require.Equal(t, asst2Addr, rows[6].Slot)
	require.Equal(t, "assistant", rows[6].Role)
	require.Equal(t, []string{"call_planted"}, rows[6].CallIDs)
	require.Equal(t, tool2Addr, rows[7].Slot)
	require.Equal(t, "tool", rows[7].Role)
	require.Equal(t, "call_planted", rows[7].ToolCallID)
	readTool, err := archive.ReadAt(toolAddr)
	require.NoError(t, err)
	require.Equal(t, &ToolResultFor{AssistantEntryID: asstRec.ID, ToolCallID: "call_planted"}, readTool.ToolResultFor, "the first result keeps its own issuer")
	readTool2, err := archive.ReadAt(tool2Addr)
	require.NoError(t, err)
	require.Equal(t, &ToolResultFor{AssistantEntryID: asst2Rec.ID, ToolCallID: "call_planted"}, readTool2.ToolResultFor, "the second result keeps its own issuer even with the same call id")

	rowsAfter := savingReadFile(t, archive.ordinalRowsPath())
	require.True(t, bytes.HasPrefix(rowsAfter, rowsBefore), "existing order bytes must not be renumbered or rewritten")
	require.Len(t, savingSplitLines(rowsAfter), 8)
	offsetsAfter := savingReadFile(t, archive.ordinalOffsetsPath())
	require.True(t, bytes.HasPrefix(offsetsAfter, offsetsBefore), "existing offsets must keep their values")
	require.Equal(t, 8*ordinalOffsetSize, len(offsetsAfter))
	require.Equal(t, archiveBefore, savingReadFile(t, transcriptPath), "rebuilding order must not change archive bytes")

	// Opening a second time must change nothing.
	rowsFixed := append([]byte(nil), rowsAfter...)
	s = savingRestart(t, dir, s)
	view2, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Len(t, view2.Live, 8)
	require.Equal(t, 8, view2.State.Count)
	archive2, err := s.archiveStore(sid)
	require.NoError(t, err)
	require.Equal(t, rowsFixed, savingReadFile(t, archive2.ordinalRowsPath()), "second open must not duplicate the rebuilt order")

	// Writing continues after the rebuilt tail.
	next := savingAppendModel(t, s, sid, asstMsg("after repair"), ViewMembershipBoth)
	require.Equal(t, 8, next.Ordinal)
	view3, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 9, view3.State.Count)
	require.Len(t, view3.Live, 9)
	require.Equal(t, 8, view3.Live[8].Ordinal)
	require.Equal(t, next.Addr, view3.Live[8].Addr)
	require.Equal(t, "after repair", view3.Live[8].Message.Content)
	require.Equal(t, 9, savingOrdinalCount(t, archive2))

	s = savingRestart(t, dir, s)
	view4, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 9, view4.State.Count)
	require.Len(t, view4.Live, 9)
	require.Equal(t, next.Addr, view4.Live[8].Addr)
	require.Equal(t, "after repair", view4.Live[8].Message.Content)
	archive4, err := s.archiveStore(sid)
	require.NoError(t, err)
	require.Equal(t, 9, savingOrdinalCount(t, archive4))
	next2 := savingAppendModel(t, s, sid, userMsg("second after"), ViewMembershipBoth)
	require.Equal(t, 9, next2.Ordinal)

	// Planted fault in a copy of the saved bytes: swap the slots of two saved
	// order records (and their offsets so only the order is wrong) and confirm
	// the same order check notices the change.
	faultRoot := t.TempDir()
	savingCopyTree(t, savingSessionDir(s, sid), filepath.Join(faultRoot, sid))
	faultRowsPath := filepath.Join(faultRoot, sid, ordinalRowsFile)
	faultLines := savingSplitLines(savingReadFile(t, faultRowsPath))
	require.Len(t, faultLines, 10)
	decoded := make([]ordinalRow, len(faultLines))
	for i, line := range faultLines {
		require.NoError(t, json.Unmarshal([]byte(line), &decoded[i]))
	}
	decoded[1].Slot, decoded[2].Slot = decoded[2].Slot, decoded[1].Slot
	rewrittenLines := make([]string, 0, len(decoded))
	var rewritten strings.Builder
	for _, row := range decoded {
		line, marshalErr := json.Marshal(row)
		require.NoError(t, marshalErr)
		rewrittenLines = append(rewrittenLines, string(line))
		rewritten.Write(line)
		rewritten.WriteByte('\n')
	}
	require.NoError(t, os.WriteFile(faultRowsPath, []byte(rewritten.String()), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(faultRoot, sid, ordinalOffsetsFile), savingEncodeOffsets(savingExpectedOffsets(rewrittenLines)), 0o600))
	faultStore := savingRestart(t, faultRoot, nil)
	faultView, faultErr := faultStore.WindowView(ctx, sid)
	require.NoError(t, faultErr, "the planted fault copy must open cleanly so only the order differs")
	wantContentsAll := append(append([]string(nil), wantContents...), "after repair", "second after")
	gotContents := make([]string, len(faultView.Live))
	for i := range faultView.Live {
		gotContents[i] = faultView.Live[i].Message.Content
	}
	require.NotEqual(t, wantContentsAll, gotContents, "swapping two saved order slots in a copy must be noticed by the order check")
	require.NoError(t, faultStore.Close())

	require.NoError(t, s.Close())
}

// A crash can leave the last order record pointing at a model line that never
// reached the disk. Reopening must remove only that trailing record, rebuild
// the offsets and Count, keep the exclusions, and accept the next entry.
func TestReopenDropsOrderWhoseModelLineIsMissing(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)

	q0 := savingAppendModel(t, s, sid, userMsg("q0"), ViewMembershipBoth)
	a0 := savingAppendModel(t, s, sid, asstMsg("a0"), ViewMembershipBoth)
	q1 := savingAppendModel(t, s, sid, userMsg("q1"), ViewMembershipBoth)
	a1 := savingAppendModel(t, s, sid, asstMsg("a1"), ViewMembershipBoth)

	v0, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Len(t, v0.Live, 4)
	after := v0.State.Clone()
	after.Skip = 1
	after.ClearFloor = 1
	anchor := 0
	after.AnchorLine = &anchor
	after.RestoreExpiryNote = "earlier messages expired"
	require.NoError(t, s.CommitWindow(ctx, sid, v0.State, after))

	savingAppendModel(t, s, sid, asstMsg("a2"), ViewMembershipBoth) // ordinal 4
	require.NoError(t, s.RollbackWindow(ctx, sid, after))
	v1, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, []memory.ArchiveSpan{{Start: 4, End: 5}}, v1.Excluded)
	require.Equal(t, "earlier messages expired", v1.ExpiryNote)

	archive, err := s.archiveStore(sid)
	require.NoError(t, err)
	lostTS := savingDay().Add(3 * time.Hour)
	lostRec := savingPayloadRecord(t, "msg_lost_line", ViewMembershipBoth, asstMsg("lost line"), EntrySource{Kind: "agent"}, lostTS)
	lostAddr, err := archive.Append(lostRec)
	require.NoError(t, err)
	lostRow := savingPlantRow(t, archive, ordinalRow{Slot: lostAddr, Role: "assistant", TS: lostTS.Unix()})
	require.Equal(t, 5, lostRow.Ordinal)
	lost2TS := lostTS.Add(time.Minute)
	lost2Rec := savingPayloadRecord(t, "msg_lost_line_2", ViewMembershipBoth, asstMsg("lost line two"), EntrySource{Kind: "agent"}, lost2TS)
	lost2Addr, err := archive.Append(lost2Rec)
	require.NoError(t, err)
	lost2Row := savingPlantRow(t, archive, ordinalRow{Slot: lost2Addr, Role: "assistant", TS: lost2TS.Unix()})
	require.Equal(t, 6, lost2Row.Ordinal)

	transcriptPath := filepath.Join(savingSessionDir(s, sid), archiveCurrentFile)
	require.NoError(t, os.Truncate(transcriptPath, lostAddr.ByteOffset))
	rowsBeforeRepair := savingReadFile(t, archive.ordinalRowsPath())
	linesBefore := savingSplitLines(rowsBeforeRepair)
	require.Len(t, linesBefore, 7)

	s = savingRestart(t, dir, s)

	view, err := s.WindowView(ctx, sid)
	require.NoError(t, err, "a trailing order record whose line is gone must be removed, not fail the open")
	require.Equal(t, 5, view.State.Count)
	if len(view.Live) != 3 {
		t.Fatalf("the surviving window must hold only its three listed entries, got %d", len(view.Live))
	}
	require.Equal(t, []int{1, 2, 3}, []int{view.Live[0].Ordinal, view.Live[1].Ordinal, view.Live[2].Ordinal})
	require.Equal(t, []ArchiveAddress{a0.Addr, q1.Addr, a1.Addr}, []ArchiveAddress{view.Live[0].Addr, view.Live[1].Addr, view.Live[2].Addr})
	require.Equal(t, []string{"a0", "q1", "a1"}, []string{view.Live[0].Message.Content, view.Live[1].Message.Content, view.Live[2].Message.Content})
	require.NotNil(t, view.Anchor, "the saved user anchor must survive the repair")
	require.Equal(t, 0, view.Anchor.Ordinal)
	require.Equal(t, "q0", view.Anchor.Message.Content)
	require.Equal(t, 1, view.State.Skip)
	require.Equal(t, 1, view.State.ClearFloor)
	require.Equal(t, "earlier messages expired", view.ExpiryNote, "the expiry notice must survive the repair")
	require.Equal(t, []memory.ArchiveSpan{{Start: 4, End: 5}}, view.Excluded, "a valid exclusion must survive the repair")
	require.Equal(t, 1, view.PriorUserTurns)
	_ = q0

	archive, err = s.archiveStore(sid)
	require.NoError(t, err)
	require.Equal(t, 5, savingOrdinalCount(t, archive))
	rowsNow := savingSplitLines(savingReadFile(t, archive.ordinalRowsPath()))
	require.Equal(t, linesBefore[:5], rowsNow, "only the trailing order records may be removed; surviving rows keep their bytes")
	require.Equal(t, savingExpectedOffsets(linesBefore[:5]), savingReadOffsets(t, archive.ordinalOffsetsPath()), "offsets must be rebuilt from the surviving rows")
	var repairedMeta archiveBackendMeta
	require.NoError(t, json.Unmarshal(savingReadFile(t, filepath.Join(savingSessionDir(s, sid), archiveBackendMetaFile)), &repairedMeta))
	require.Equal(t, 5, repairedMeta.Count)
	require.Equal(t, 1, repairedMeta.Skip)
	require.Equal(t, 1, repairedMeta.ClearFloor)
	require.Equal(t, "earlier messages expired", repairedMeta.ExpiryNote)
	require.Equal(t, []memory.ArchiveSpan{{Start: 4, End: 5}}, repairedMeta.Retracted)

	next := savingAppendModel(t, s, sid, asstMsg("after dropping"), ViewMembershipBoth)
	require.Equal(t, 5, next.Ordinal, "the next entry reuses the removed trailing order number")
	v3, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 6, v3.State.Count)
	require.Len(t, v3.Live, 4)
	require.Equal(t, []int{1, 2, 3, 5}, []int{v3.Live[0].Ordinal, v3.Live[1].Ordinal, v3.Live[2].Ordinal, v3.Live[3].Ordinal})
	require.Equal(t, []ArchiveAddress{a0.Addr, q1.Addr, a1.Addr, next.Addr}, []ArchiveAddress{v3.Live[0].Addr, v3.Live[1].Addr, v3.Live[2].Addr, v3.Live[3].Addr})
	require.Equal(t, "after dropping", v3.Live[3].Message.Content)
	require.Equal(t, []memory.ArchiveSpan{{Start: 4, End: 5}}, v3.Excluded)

	s = savingRestart(t, dir, s)
	v4, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 6, v4.State.Count)
	require.Len(t, v4.Live, 4)
	require.Equal(t, next.Addr, v4.Live[3].Addr)
	require.Equal(t, "after dropping", v4.Live[3].Message.Content)
	archive4, err := s.archiveStore(sid)
	require.NoError(t, err)
	require.Equal(t, 6, savingOrdinalCount(t, archive4))
	next2 := savingAppendModel(t, s, sid, userMsg("second after"), ViewMembershipBoth)
	require.Equal(t, 6, next2.Ordinal)
	v5, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 7, v5.State.Count)
	require.Len(t, v5.Live, 5)
	require.Equal(t, 6, v5.Live[4].Ordinal)
	require.Equal(t, next2.Addr, v5.Live[4].Addr)
	require.Equal(t, "second after", v5.Live[4].Message.Content)
	require.NoError(t, s.Close())
}

// A crash can cut the last model line mid-way while its order record was
// already published. Reopening must trim the cut bytes, remove the trailing
// order record that no longer has a whole line, and continue.
func TestReopenCutsCutOffFinalLineAndContinues(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)

	seed0 := savingAppendModel(t, s, sid, userMsg("q0"), ViewMembershipBoth)
	seed1 := savingAppendModel(t, s, sid, asstMsg("a0"), ViewMembershipBoth)
	archive, err := s.archiveStore(sid)
	require.NoError(t, err)

	ts := savingDay().Add(90 * time.Minute)
	rec := savingPayloadRecord(t, "msg_cut_line", ViewMembershipBoth, asstMsg("cut final line"), EntrySource{Kind: "agent"}, ts)
	addr, err := archive.Append(rec)
	require.NoError(t, err)
	row := savingPlantRow(t, archive, ordinalRow{Slot: addr, Role: "assistant", TS: ts.Unix()})
	require.Equal(t, 2, row.Ordinal)

	transcriptPath := filepath.Join(savingSessionDir(s, sid), archiveCurrentFile)
	before := savingReadFile(t, transcriptPath)
	size := int64(len(before))
	require.Greater(t, size, addr.ByteOffset)
	cut := addr.ByteOffset + (size-addr.ByteOffset)/2
	require.NoError(t, os.Truncate(transcriptPath, cut))
	validPrefix := append([]byte(nil), before[:addr.ByteOffset]...)
	rowsBefore := savingReadFile(t, archive.ordinalRowsPath())
	linesBefore := savingSplitLines(rowsBefore)
	require.Len(t, linesBefore, 3)

	s = savingRestart(t, dir, s)

	view, err := s.WindowView(ctx, sid)
	require.NoError(t, err, "a cut-off final line must be trimmed, not fail the open")
	require.Equal(t, 2, view.State.Count)
	if len(view.Live) != 2 {
		t.Fatalf("the repaired window must keep its two complete entries, got %d", len(view.Live))
	}
	require.Equal(t, []int{0, 1}, []int{view.Live[0].Ordinal, view.Live[1].Ordinal})
	require.Equal(t, []ArchiveAddress{seed0.Addr, seed1.Addr}, []ArchiveAddress{view.Live[0].Addr, view.Live[1].Addr})
	require.Equal(t, []string{"q0", "a0"}, []string{view.Live[0].Message.Content, view.Live[1].Message.Content})

	gotBytes := savingReadFile(t, transcriptPath)
	require.Equal(t, validPrefix, gotBytes, "only the cut suffix may be trimmed")
	require.Equal(t, byte('\n'), gotBytes[len(gotBytes)-1])

	archive, err = s.archiveStore(sid)
	require.NoError(t, err)
	require.Equal(t, 2, savingOrdinalCount(t, archive))
	require.Equal(t, linesBefore[:2], savingSplitLines(savingReadFile(t, archive.ordinalRowsPath())))
	require.Equal(t, savingExpectedOffsets(linesBefore[:2]), savingReadOffsets(t, archive.ordinalOffsetsPath()))

	next := savingAppendModel(t, s, sid, asstMsg("after cut"), ViewMembershipBoth)
	require.Equal(t, 2, next.Ordinal)
	view2, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 3, view2.State.Count)
	require.Len(t, view2.Live, 3)
	require.Equal(t, 2, view2.Live[2].Ordinal)
	require.Equal(t, next.Addr, view2.Live[2].Addr)
	require.Equal(t, "after cut", view2.Live[2].Message.Content)

	s = savingRestart(t, dir, s)
	view3, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 3, view3.State.Count)
	savingRequireLive(t, view3.Live,
		[]int{0, 1, 2},
		[]string{"user", "assistant", "assistant"},
		[]string{"q0", "a0", "after cut"},
		[]ArchiveAddress{seed0.Addr, seed1.Addr, next.Addr})
	archive3, err := s.archiveStore(sid)
	require.NoError(t, err)
	require.Equal(t, 3, savingOrdinalCount(t, archive3))
	next2 := savingAppendModel(t, s, sid, userMsg("second after cut"), ViewMembershipBoth)
	require.Equal(t, 3, next2.Ordinal)
	view4, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 4, view4.State.Count)
	require.Len(t, view4.Live, 4)
	require.Equal(t, 3, view4.Live[3].Ordinal)
	require.Equal(t, next2.Addr, view4.Live[3].Addr)
	require.Equal(t, "second after cut", view4.Live[3].Message.Content)
	require.NoError(t, s.Close())
}

// A power loss can zero-fill the end of the last model line after its order
// record was published. Reopening must trim the zero-filled suffix, remove the
// trailing order record for that line, and continue.
func TestReopenCutsZeroFilledEndAndContinues(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)

	seed0 := savingAppendModel(t, s, sid, userMsg("q0"), ViewMembershipBoth)
	seed1 := savingAppendModel(t, s, sid, asstMsg("a0"), ViewMembershipBoth)
	archive, err := s.archiveStore(sid)
	require.NoError(t, err)

	ts := savingDay().Add(100 * time.Minute)
	rec := savingPayloadRecord(t, "msg_zero_line", ViewMembershipBoth, asstMsg("zero filled line"), EntrySource{Kind: "agent"}, ts)
	addr, err := archive.Append(rec)
	require.NoError(t, err)
	row := savingPlantRow(t, archive, ordinalRow{Slot: addr, Role: "assistant", TS: ts.Unix()})
	require.Equal(t, 2, row.Ordinal)

	transcriptPath := filepath.Join(savingSessionDir(s, sid), archiveCurrentFile)
	before := savingReadFile(t, transcriptPath)
	validPrefix := append([]byte(nil), before[:addr.ByteOffset]...)
	zeroFrom := addr.ByteOffset + (int64(len(before))-addr.ByteOffset)/2
	require.Greater(t, zeroFrom, addr.ByteOffset)
	zeros := make([]byte, int64(len(before))-zeroFrom)
	f, err := os.OpenFile(transcriptPath, os.O_WRONLY, 0)
	require.NoError(t, err)
	_, err = f.WriteAt(zeros, zeroFrom)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	rowsBefore := savingReadFile(t, archive.ordinalRowsPath())
	linesBefore := savingSplitLines(rowsBefore)
	require.Len(t, linesBefore, 3)

	s = savingRestart(t, dir, s)

	view, err := s.WindowView(ctx, sid)
	require.NoError(t, err, "a zero-filled end must be trimmed, not fail the open")
	require.Equal(t, 2, view.State.Count)
	if len(view.Live) != 2 {
		t.Fatalf("the repaired window must keep its two complete entries, got %d", len(view.Live))
	}
	require.Equal(t, []int{0, 1}, []int{view.Live[0].Ordinal, view.Live[1].Ordinal})
	require.Equal(t, []ArchiveAddress{seed0.Addr, seed1.Addr}, []ArchiveAddress{view.Live[0].Addr, view.Live[1].Addr})
	require.Equal(t, []string{"q0", "a0"}, []string{view.Live[0].Message.Content, view.Live[1].Message.Content})

	gotBytes := savingReadFile(t, transcriptPath)
	require.Equal(t, validPrefix, gotBytes, "only the zero-filled suffix may be trimmed")
	require.Equal(t, byte('\n'), gotBytes[len(gotBytes)-1])

	archive, err = s.archiveStore(sid)
	require.NoError(t, err)
	require.Equal(t, 2, savingOrdinalCount(t, archive))
	require.Equal(t, linesBefore[:2], savingSplitLines(savingReadFile(t, archive.ordinalRowsPath())))
	require.Equal(t, savingExpectedOffsets(linesBefore[:2]), savingReadOffsets(t, archive.ordinalOffsetsPath()))

	next := savingAppendModel(t, s, sid, asstMsg("after zeros"), ViewMembershipBoth)
	require.Equal(t, 2, next.Ordinal)
	view2, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 3, view2.State.Count)
	require.Len(t, view2.Live, 3)
	require.Equal(t, 2, view2.Live[2].Ordinal)
	require.Equal(t, next.Addr, view2.Live[2].Addr)
	require.Equal(t, "after zeros", view2.Live[2].Message.Content)

	s = savingRestart(t, dir, s)
	view3, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 3, view3.State.Count)
	savingRequireLive(t, view3.Live,
		[]int{0, 1, 2},
		[]string{"user", "assistant", "assistant"},
		[]string{"q0", "a0", "after zeros"},
		[]ArchiveAddress{seed0.Addr, seed1.Addr, next.Addr})
	archive3, err := s.archiveStore(sid)
	require.NoError(t, err)
	require.Equal(t, 3, savingOrdinalCount(t, archive3))
	next2 := savingAppendModel(t, s, sid, userMsg("second after zeros"), ViewMembershipBoth)
	require.Equal(t, 3, next2.Ordinal)
	view4, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 4, view4.State.Count)
	require.Len(t, view4.Live, 4)
	require.Equal(t, 3, view4.Live[3].Ordinal)
	require.Equal(t, next2.Addr, view4.Live[3].Addr)
	require.Equal(t, "second after zeros", view4.Live[3].Message.Content)
	require.NoError(t, s.Close())
}

// Damage to a line with complete valid lines after it is interior damage: the
// error must stay visible and nothing may be cut, because a valid later entry
// still lives after the damaged bytes.
func TestReopenKeepsErrorForDamagedLineBeforeGoodLines(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)

	s0 := savingAppendModel(t, s, sid, userMsg("q0"), ViewMembershipBoth)
	s1 := savingAppendModel(t, s, sid, asstMsg("a0"), ViewMembershipBoth)
	s2 := savingAppendModel(t, s, sid, userMsg("q1"), ViewMembershipBoth)
	s3 := savingAppendModel(t, s, sid, asstMsg("a1"), ViewMembershipBoth)
	archive, err := s.archiveStore(sid)
	require.NoError(t, err)
	plainAddr, err := archive.Append(ArchiveRecord{TranscriptEntry: TranscriptEntry{
		ID: "plain-later", Role: "user", Content: "plain later line", ViewMembership: ViewMembershipChat, Timestamp: savingDay().Add(30 * time.Minute), AgentID: "mia",
	}})
	require.NoError(t, err)

	transcriptPath := filepath.Join(savingSessionDir(s, sid), archiveCurrentFile)
	damagedLineFile, err := os.OpenFile(transcriptPath, os.O_WRONLY|os.O_APPEND, 0)
	require.NoError(t, err)
	_, err = damagedLineFile.WriteString("{damaged-json-before-good-lines\n")
	require.NoError(t, err)
	require.NoError(t, damagedLineFile.Close())
	plain2Addr, err := archive.Append(ArchiveRecord{TranscriptEntry: TranscriptEntry{
		ID: "plain-later-2", Role: "user", Content: "plain later line two", ViewMembership: ViewMembershipChat, Timestamp: savingDay().Add(40 * time.Minute), AgentID: "mia",
	}})
	require.NoError(t, err)
	corruptFrom := s2.Addr.ByteOffset
	corruptTo := s3.Addr.ByteOffset - 1 // keep line 3's newline framing, corrupt only line 2's body
	require.Greater(t, corruptTo, corruptFrom)
	junk := bytes.Repeat([]byte("x"), int(corruptTo-corruptFrom))
	f, err := os.OpenFile(transcriptPath, os.O_WRONLY, 0)
	require.NoError(t, err)
	_, err = f.WriteAt(junk, corruptFrom)
	require.NoError(t, err)
	require.NoError(t, f.Close())

	archiveBytes := savingReadFile(t, transcriptPath)
	rowsBytes := savingReadFile(t, archive.ordinalRowsPath())
	offsetsBytes := savingReadFile(t, archive.ordinalOffsetsPath())

	s = savingRestart(t, dir, s)
	archive, err = s.archiveStore(sid)
	require.NoError(t, err)

	_, err = s.WindowView(ctx, sid)
	require.Error(t, err, "an interior damaged line must keep the existing visible error")
	require.ErrorContains(t, err, "model slot 2", "the visible interior error must name the damaged slot")

	rec3, err := archive.ReadAt(s3.Addr)
	require.NoError(t, err, "the valid later line must stay readable")
	require.Equal(t, "a1", rec3.Content)
	plainRec, err := archive.ReadAt(plainAddr)
	require.NoError(t, err, "a valid later unindexed plain line must stay readable")
	require.Equal(t, "plain later line", plainRec.Content)
	plain2Rec, err := archive.ReadAt(plain2Addr)
	require.NoError(t, err, "a valid line after a damaged line must stay readable")
	require.Equal(t, "plain later line two", plain2Rec.Content)

	require.Equal(t, archiveBytes, savingReadFile(t, transcriptPath), "interior damage must not cut archive bytes")
	require.Equal(t, rowsBytes, savingReadFile(t, archive.ordinalRowsPath()), "interior damage must not remove or rewrite order records")
	require.Equal(t, offsetsBytes, savingReadFile(t, archive.ordinalOffsetsPath()))
	require.Equal(t, 4, savingOrdinalCount(t, archive))

	s = savingRestart(t, dir, s)
	archive2, err := s.archiveStore(sid)
	require.NoError(t, err)
	_, err = s.WindowView(ctx, sid)
	require.Error(t, err, "a second open must still surface the interior error")
	require.Equal(t, archiveBytes, savingReadFile(t, transcriptPath))
	require.Equal(t, rowsBytes, savingReadFile(t, archive2.ordinalRowsPath()))
	require.Equal(t, offsetsBytes, savingReadFile(t, archive2.ordinalOffsetsPath()))

	// Planted fault in a copy of the bytes: cut the archive before the damaged
	// line. The same byte-preservation and later-line readability checks must
	// notice the cut.
	faultRoot := t.TempDir()
	savingCopyTree(t, savingSessionDir(s, sid), filepath.Join(faultRoot, sid))
	faultTranscript := filepath.Join(faultRoot, sid, archiveCurrentFile)
	require.NoError(t, os.Truncate(faultTranscript, corruptFrom))
	faultStore := savingRestart(t, faultRoot, nil)
	faultArchive, err := faultStore.archiveStore(sid)
	require.NoError(t, err)
	_, faultReadErr := faultArchive.ReadAt(s3.Addr)
	require.Error(t, faultReadErr, "the readability check must notice a valid later line cut away")
	_, plainFaultErr := faultArchive.ReadAt(plainAddr)
	require.Error(t, plainFaultErr, "the readability check must notice a valid later plain line cut away")
	require.False(t, bytes.Equal(archiveBytes, savingReadFile(t, faultTranscript)), "the byte-preservation check must notice a cut")
	require.NoError(t, faultStore.Close())

	require.NoError(t, s.Close())
	_ = s0
	_ = s1
}

// An order record whose addressed line cannot be read because of an I/O failure
// must not be treated as a proven missing line: the read error stays visible
// and the order rows are left alone.
func TestReopenKeepsDanglingTailRowsOnReadFailure(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)
	savingAppendModel(t, s, sid, userMsg("q0"), ViewMembershipBoth)
	savingAppendModel(t, s, sid, asstMsg("a0"), ViewMembershipBoth)
	sessionDir := savingSessionDir(s, sid)

	archive, err := s.archiveStore(sid)
	require.NoError(t, err)
	// A directory at the partition path makes opening/reading that partition an
	// I/O error rather than a proved missing line.
	const badDay = "2026-02-05"
	require.NoError(t, os.Mkdir(filepath.Join(sessionDir, badDay+".jsonl"), 0o700))
	ghost := ArchiveAddress{PartitionKey: badDay, ByteOffset: 0, EntryID: "ghost-entry"}
	row := savingPlantRow(t, archive, ordinalRow{Slot: ghost, Role: "assistant", TS: savingDay().Add(time.Hour).Unix()})
	require.Equal(t, 2, row.Ordinal)

	rowsBefore := savingReadFile(t, archive.ordinalRowsPath())
	offsetsBefore := savingReadFile(t, archive.ordinalOffsetsPath())
	currentBefore := savingReadFile(t, filepath.Join(sessionDir, archiveCurrentFile))

	s = savingRestart(t, dir, s)
	_, err = s.WindowView(ctx, sid)
	require.Error(t, err, "an I/O failure reading a trailing record's line must stay visible")
	require.NotContains(t, err.Error(), "no record at address", "an I/O failure must not be reported as a missing line")
	archive, err = s.archiveStore(sid)
	require.NoError(t, err)
	require.Equal(t, rowsBefore, savingReadFile(t, archive.ordinalRowsPath()), "an I/O failure must not remove order rows")
	require.Equal(t, offsetsBefore, savingReadFile(t, archive.ordinalOffsetsPath()))
	require.Equal(t, currentBefore, savingReadFile(t, filepath.Join(sessionDir, archiveCurrentFile)))
	require.Equal(t, 3, savingOrdinalCount(t, archive))

	// A new write must not land before the failed repair is resolved.
	_, _, appendErr := s.AppendModelMessage(ctx, sid, ModelAppend{
		Message: asstMsg("blocked by read failure"), ViewMembership: ViewMembershipBoth,
		Source: EntrySource{Kind: sourceKindForRole("assistant")}, AgentID: "mia",
	})
	require.Error(t, appendErr, "a write must not proceed while the open repair cannot read a trailing record")
	archive, err = s.archiveStore(sid)
	require.NoError(t, err)
	require.Equal(t, rowsBefore, savingReadFile(t, archive.ordinalRowsPath()))
	require.Equal(t, 3, savingOrdinalCount(t, archive))

	s = savingRestart(t, dir, s)
	_, err = s.WindowView(ctx, sid)
	require.Error(t, err, "a second open must still surface the read failure")
	require.NotContains(t, err.Error(), "no record at address")
	require.NoError(t, s.Close())
}

// A trailing order record whose partition is known to be gone must not be
// dropped as a proved missing line either.
func TestReopenKeepsDanglingTailRowsWhenPartitionIsGone(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)
	savingAppendModel(t, s, sid, userMsg("q0"), ViewMembershipBoth)
	savingAppendModel(t, s, sid, asstMsg("a0"), ViewMembershipBoth)
	sessionDir := savingSessionDir(s, sid)

	archive, err := s.archiveStore(sid)
	require.NoError(t, err)
	ghost := ArchiveAddress{PartitionKey: "2026-02-06", ByteOffset: 0, EntryID: "gone-partition-entry"}
	row := savingPlantRow(t, archive, ordinalRow{Slot: ghost, Role: "assistant", TS: savingDay().Add(time.Hour).Unix()})
	require.Equal(t, 2, row.Ordinal)

	rowsBefore := savingReadFile(t, archive.ordinalRowsPath())
	offsetsBefore := savingReadFile(t, archive.ordinalOffsetsPath())
	currentBefore := savingReadFile(t, filepath.Join(sessionDir, archiveCurrentFile))

	s = savingRestart(t, dir, s)
	_, err = s.WindowView(ctx, sid)
	require.Error(t, err, "a gone partition must not be treated as a proved missing trailing line")
	require.NotContains(t, err.Error(), "no record at address", "a gone partition must not be reported as a missing line")
	archive, err = s.archiveStore(sid)
	require.NoError(t, err)
	require.Equal(t, rowsBefore, savingReadFile(t, archive.ordinalRowsPath()), "a gone partition must not remove order rows")
	require.Equal(t, offsetsBefore, savingReadFile(t, archive.ordinalOffsetsPath()))
	require.Equal(t, currentBefore, savingReadFile(t, filepath.Join(sessionDir, archiveCurrentFile)))
	require.Equal(t, 3, savingOrdinalCount(t, archive))
	require.NoError(t, s.Close())
}

// Damage in an older rolled day partition must keep its error visible and must
// not cut a valid later entry in the newer active partition.
func TestReopenKeepsGoodLaterDayAfterDamagedOlderDay(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)

	q0 := savingAppendModel(t, s, sid, userMsg("q0"), ViewMembershipBoth)
	a0 := savingAppendModel(t, s, sid, asstMsg("a0"), ViewMembershipBoth)
	q1 := savingAppendModel(t, s, sid, userMsg("q1"), ViewMembershipBoth)
	require.Equal(t, q0.Addr.PartitionKey, a0.Addr.PartitionKey)
	require.Equal(t, q0.Addr.PartitionKey, q1.Addr.PartitionKey)

	historyArchiveDay(t, s, sid, "2026-02-04")
	next := savingAppendModel(t, s, sid, asstMsg("next day answer"), ViewMembershipBoth)
	require.Equal(t, "2026-02-04", next.Addr.PartitionKey)
	nextPlain, err := s.AppendTranscriptAddressed(sid, TranscriptEntry{
		ID: "plain-next-day", Role: "user", Content: "plain next day", AgentID: "mia", Timestamp: savingDay().Add(24 * time.Hour),
	})
	require.NoError(t, err)
	require.Equal(t, "2026-02-04", nextPlain.PartitionKey)

	sessionDir := savingSessionDir(s, sid)
	oldDayPath := filepath.Join(sessionDir, q0.Addr.PartitionKey+".jsonl")
	nextDayPath := filepath.Join(sessionDir, archiveCurrentFile)
	nextBytes := savingReadFile(t, nextDayPath)
	require.Greater(t, q1.Addr.ByteOffset, a0.Addr.ByteOffset)

	// Corrupt the body of a0 inside the older day partition, leaving the valid
	// later q1 line in that same partition and the whole newer day intact.
	corruptFrom := a0.Addr.ByteOffset
	corruptTo := q1.Addr.ByteOffset - 1
	junk := bytes.Repeat([]byte("y"), int(corruptTo-corruptFrom))
	f, err := os.OpenFile(oldDayPath, os.O_WRONLY, 0)
	require.NoError(t, err)
	_, err = f.WriteAt(junk, corruptFrom)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	damagedOld := savingReadFile(t, oldDayPath)
	archiveBefore, err := s.archiveStore(sid)
	require.NoError(t, err)
	rowsBefore := savingReadFile(t, archiveBefore.ordinalRowsPath())

	s = savingRestart(t, dir, s)
	_, err = s.WindowView(ctx, sid)
	require.Error(t, err, "damage in an older day partition must stay visible")
	require.Equal(t, damagedOld, savingReadFile(t, oldDayPath), "damage in an older partition must not cut it")
	require.Equal(t, nextBytes, savingReadFile(t, nextDayPath), "the valid newer day partition must not be cut")
	require.Equal(t, rowsBefore, savingReadFile(t, archiveBefore.ordinalRowsPath()))

	archive, err := s.archiveStore(sid)
	require.NoError(t, err)
	recQ1, err := archive.ReadAt(q1.Addr)
	require.NoError(t, err, "the valid later entry in the damaged older partition must stay readable")
	require.Equal(t, "q1", recQ1.Content)
	recNext, err := archive.ReadAt(next.Addr)
	require.NoError(t, err, "the valid entry in the newer day partition must stay readable")
	require.Equal(t, "next day answer", recNext.Content)
	recPlain, err := archive.ReadAt(nextPlain)
	require.NoError(t, err, "the valid plain entry in the newer day partition must stay readable")
	require.Equal(t, "plain next day", recPlain.Content)

	s = savingRestart(t, dir, s)
	_, err = s.WindowView(ctx, sid)
	require.Error(t, err, "a second open must still surface the older day damage")
	require.Equal(t, damagedOld, savingReadFile(t, oldDayPath))
	require.Equal(t, nextBytes, savingReadFile(t, nextDayPath))

	// Planted fault in a copy: cutting the older partition before the valid
	// later line must be noticed by the byte-preservation and readability checks.
	faultRoot := t.TempDir()
	savingCopyTree(t, sessionDir, filepath.Join(faultRoot, sid))
	faultOld := filepath.Join(faultRoot, sid, q0.Addr.PartitionKey+".jsonl")
	require.NoError(t, os.Truncate(faultOld, corruptFrom))
	faultStore := savingRestart(t, faultRoot, nil)
	faultArchive, err := faultStore.archiveStore(sid)
	require.NoError(t, err)
	_, faultReadErr := faultArchive.ReadAt(q1.Addr)
	require.Error(t, faultReadErr, "the readability check must notice a cut before a valid later line in the same partition")
	require.False(t, bytes.Equal(damagedOld, savingReadFile(t, faultOld)), "the byte-preservation check must notice a cut")
	require.NoError(t, faultStore.Close())
	require.NoError(t, s.Close())
}

// An older saved window image with newer model entries on disk must be repaired
// to the row count on reopen while keeping its non-zero floor, its exclusion,
// its expiry notice, its anchor and its exact projection entries.
func TestReopenRepairsOlderWindowImageKeepingExclusions(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)

	slots := make([]ModelSlot, 0, 8)
	for _, msg := range []providers.Message{userMsg("q0"), asstMsg("a0"), userMsg("q1"), asstMsg("a1")} {
		slots = append(slots, savingAppendModel(t, s, sid, msg, ViewMembershipBoth))
	}

	v0, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Len(t, v0.Live, 4)
	// Append a fifth entry and roll it back, so the saved window carries a valid
	// exclusion span starting at ordinal 4.
	savingAppendModel(t, s, sid, userMsg("q2"), ViewMembershipBoth)
	require.NoError(t, s.RollbackWindow(ctx, sid, v0.State))

	v1, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, []memory.ArchiveSpan{{Start: 4, End: 5}}, v1.Excluded)

	pk1 := memory.ProjectionKey{ToolCallID: "call_one", ArchiveLine: 1}
	pk2 := memory.ProjectionKey{ToolCallID: "call_two", ArchiveLine: 2}
	wantEntries := memory.ProjectionSet{pk1: memory.ProjectionCapped, pk2: memory.ProjectionEmptied}
	wantRunes := map[memory.ProjectionKey]int{pk1: 4321, pk2: 0}
	wantAddr := map[memory.ProjectionKey]memory.RecordAddress{pk1: slots[1].Addr, pk2: slots[2].Addr}

	older := v1.State.Clone()
	older.Skip = 2
	older.ClearFloor = 2
	anchor := 0
	older.AnchorLine = &anchor
	older.RestoreExpiryNote = "earlier messages expired"
	older.Projection = memory.ProjectionMeta{
		Entries:        wantEntries.Clone(),
		SourceRunes:    map[memory.ProjectionKey]int{pk1: 4321, pk2: 0},
		TranscriptAddr: map[memory.ProjectionKey]memory.RecordAddress{pk1: slots[1].Addr, pk2: slots[2].Addr},
	}
	require.NoError(t, s.CommitWindow(ctx, sid, v1.State, older))

	metaPath := filepath.Join(savingSessionDir(s, sid), archiveBackendMetaFile)
	olderImage := savingReadFile(t, metaPath)
	var olderMeta archiveBackendMeta
	require.NoError(t, json.Unmarshal(olderImage, &olderMeta))
	require.Equal(t, 5, olderMeta.Count)
	require.Equal(t, 2, olderMeta.Skip)
	// A retained conversion source is protected state that must survive repairs.
	olderMeta.ConvSourceTorn = true
	olderImage, err = json.Marshal(olderMeta)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(metaPath, olderImage, 0o600))

	// Newer model rows arrive after that older image was saved.
	a2 := savingAppendModel(t, s, sid, asstMsg("a2"), ViewMembershipBoth) // ordinal 5
	q3 := savingAppendModel(t, s, sid, userMsg("q3"), ViewMembershipBoth) // ordinal 6
	a3 := savingAppendModel(t, s, sid, asstMsg("a3"), ViewMembershipBoth) // ordinal 7

	archive, err := s.archiveStore(sid)
	require.NoError(t, err)
	require.Equal(t, 8, savingOrdinalCount(t, archive))
	archiveBefore := savingReadFile(t, filepath.Join(savingSessionDir(s, sid), archiveCurrentFile))

	// Put the older window image back, as a crash before the newer window saves
	// would leave it.
	require.NoError(t, os.WriteFile(metaPath, olderImage, 0o600))

	s = savingRestart(t, dir, s)

	view, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 8, view.State.Count, "the window count must derive from the saved rows")
	require.Equal(t, 2, view.State.Skip)
	require.Equal(t, 2, view.State.ClearFloor, "the non-zero clear floor must survive")
	require.NotNil(t, view.State.AnchorLine)
	require.Equal(t, 0, *view.State.AnchorLine)
	require.NotNil(t, view.Anchor)
	require.Equal(t, 0, view.Anchor.Ordinal)
	require.Equal(t, "q0", view.Anchor.Message.Content)
	require.Equal(t, "earlier messages expired", view.ExpiryNote)
	require.Equal(t, []memory.ArchiveSpan{{Start: 4, End: 5}}, view.Excluded)
	require.Equal(t, wantEntries, view.State.Projection.Entries)
	require.Equal(t, wantRunes, view.State.Projection.SourceRunes)
	require.Equal(t, wantAddr, view.State.Projection.TranscriptAddr)

	wantLiveOrdinals := []int{2, 3, 5, 6, 7}
	wantLiveRoles := []string{"user", "assistant", "assistant", "user", "assistant"}
	wantLiveContents := []string{"q1", "a1", "a2", "q3", "a3"}
	wantLiveAddrs := []ArchiveAddress{slots[2].Addr, slots[3].Addr, a2.Addr, q3.Addr, a3.Addr}
	savingRequireLive(t, view.Live, wantLiveOrdinals, wantLiveRoles, wantLiveContents, wantLiveAddrs)
	require.Equal(t, 1, view.PriorUserTurns)
	turn, ok := view.TurnBefore(2)
	require.True(t, ok)
	require.Equal(t, 2, turn)

	// The repaired count and every protected field must be on disk now.
	var repaired archiveBackendMeta
	require.NoError(t, json.Unmarshal(savingReadFile(t, metaPath), &repaired))
	require.Equal(t, 8, repaired.Count)
	require.Equal(t, 2, repaired.Skip)
	require.Equal(t, 2, repaired.ClearFloor)
	require.Equal(t, "earlier messages expired", repaired.ExpiryNote)
	require.Equal(t, []memory.ArchiveSpan{{Start: 4, End: 5}}, repaired.Retracted, "retraction spans must survive")
	require.NotNil(t, repaired.AnchorLine)
	require.Equal(t, 0, *repaired.AnchorLine)
	require.Equal(t, wantEntries, projectionFromMeta(repaired).Entries)
	require.Equal(t, wantRunes, projectionFromMeta(repaired).SourceRunes)
	require.Equal(t, wantAddr, projectionFromMeta(repaired).TranscriptAddr)
	require.True(t, repaired.ConvSourceTorn, "the retained conversion source flag must survive")
	require.Equal(t, archiveBefore, savingReadFile(t, filepath.Join(savingSessionDir(s, sid), archiveCurrentFile)))

	// A second open returns the same repaired view and still keeps protected fields.
	s = savingRestart(t, dir, s)
	view2, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 8, view2.State.Count)
	require.Equal(t, 2, view2.State.Skip)
	require.Equal(t, 2, view2.State.ClearFloor)
	require.NotNil(t, view2.State.AnchorLine)
	require.Equal(t, 0, *view2.State.AnchorLine)
	require.NotNil(t, view2.Anchor)
	require.Equal(t, 0, view2.Anchor.Ordinal)
	require.Equal(t, "q0", view2.Anchor.Message.Content)
	require.Equal(t, "earlier messages expired", view2.ExpiryNote)
	require.Equal(t, []memory.ArchiveSpan{{Start: 4, End: 5}}, view2.Excluded)
	require.Equal(t, wantEntries, view2.State.Projection.Entries)
	require.Equal(t, wantRunes, view2.State.Projection.SourceRunes)
	require.Equal(t, wantAddr, view2.State.Projection.TranscriptAddr)
	savingRequireLive(t, view2.Live, wantLiveOrdinals, wantLiveRoles, wantLiveContents, wantLiveAddrs)
	require.Equal(t, 1, view2.PriorUserTurns)
	var secondMeta archiveBackendMeta
	require.NoError(t, json.Unmarshal(savingReadFile(t, metaPath), &secondMeta))
	require.True(t, secondMeta.ConvSourceTorn)
	require.Equal(t, []memory.ArchiveSpan{{Start: 4, End: 5}}, secondMeta.Retracted)

	next := savingAppendModel(t, s, sid, userMsg("q4"), ViewMembershipBoth)
	require.Equal(t, 8, next.Ordinal)
	view3, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 9, view3.State.Count)
	require.Len(t, view3.Live, 6)
	require.Equal(t, 8, view3.Live[5].Ordinal)
	require.Equal(t, next.Addr, view3.Live[5].Addr)
	require.Equal(t, "q4", view3.Live[5].Message.Content)
	require.Equal(t, []memory.ArchiveSpan{{Start: 4, End: 5}}, view3.Excluded)
	require.Equal(t, wantEntries, view3.State.Projection.Entries)
	require.Equal(t, "earlier messages expired", view3.ExpiryNote)
	require.NoError(t, s.Close())
}

// When the derived page index is far behind the archive (beyond the bounded
// catch-up limit) and the chat spans a midnight rollover, reopening and asking
// for a page must rebuild the index and keep the exact page order, tool-call
// effects, visibility and discarded-input labels, across repeated opens and
// further writes.
func TestReopenHealsPageIndexFarBehindWithEffectsAndDispositions(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, root, nil)
	meta, err := s.NewSession(SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	sid := meta.ID
	const dayEarly = "2026-02-03"
	const dayNext = "2026-02-04"
	historyArchiveDay(t, s, sid, dayEarly)
	dayTime := time.Date(2026, 2, 3, 12, 0, 0, 0, time.UTC)

	ownerAddr, err := s.AppendTranscriptAddressed(sid, TranscriptEntry{
		ID: "owner", Type: EntryTypeToolCall, Role: "assistant", AgentID: "mia", Timestamp: dayTime,
		ToolCalls: []ToolCall{{ID: "call", Tool: "read_file", Status: "pending", Result: map[string]any{"text": "original"}}},
	})
	require.NoError(t, err)
	_, err = s.SettleToolCall(sid, ownerAddr, "pending", ToolCall{ID: "call", Tool: "read_file", Status: "success", Result: map[string]any{"text": "actual"}})
	require.NoError(t, err)
	_, err = s.SettleToolCall(sid, ownerAddr, "pending", ToolCall{ID: "call", Tool: "read_file", Status: "denied"})
	require.NoError(t, err)
	_, err = s.ProjectToolCalls(sid, []ToolCallProjectionEdit{{Target: ownerAddr, ToolCallID: "call", ContentState: "capped", Text: "short"}})
	require.NoError(t, err)
	emptiedAddr, err := s.ProjectToolCalls(sid, []ToolCallProjectionEdit{{Target: ownerAddr, ToolCallID: "call", ContentState: "emptied", Text: "gone"}})
	require.NoError(t, err)
	_, err = s.RetractToolCallEffects(sid, []ArchiveAddress{emptiedAddr})
	require.NoError(t, err)

	discardedAddr, err := s.AppendTranscriptAddressed(sid, TranscriptEntry{
		ID: "discarded-1", Role: "user", Content: "not delivered", ClientMessageID: "client-1", AgentID: "mia", Timestamp: dayTime,
	})
	require.NoError(t, err)
	require.NoError(t, s.RecordInputDiscarded(sid, "discarded-1", "client-1"))

	archive, err := s.archiveStore(sid)
	require.NoError(t, err)

	// Hold the real per-chat history owner, as an in-flight page operation does,
	// so every canonical write below lands without its derived page update.
	// No fatal check runs while the owner lock is held: setup records the first
	// error, releases the lock, and the test asserts it afterwards.
	owner := s.historyOwner(sid)
	lagAddrs := make([]ArchiveAddress, 0, 66)
	lagIDs := make([]string, 0, 66)
	// Keep the real live page publication failing through the existing
	// publication seam so the 66 accepted records stay unindexed even though
	// the page writer is no longer limited to catching up in setup.
	planted := errors.New("repair fixture: derived page publication unavailable")
	injected := 0
	oldHook := chatHistoryPublicationHook
	chatHistoryPublicationHook = func(e chatHistoryPublicationEvent) error {
		if e.SessionID == sid && e.Operation == "append" && e.Point == "canonical_synced" {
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
		setDay := func(day string) error {
			at, parseErr := time.Parse(transcriptDayLayout, day)
			if parseErr != nil {
				return parseErr
			}
			s.archiveNow = func() time.Time { return at }
			archive.now = s.archiveNow
			return nil
		}
		if dayErr := setDay(dayEarly); dayErr != nil {
			setupErr = dayErr
			return
		}
		for i := 0; i < 65; i++ {
			if i == 33 {
				if dayErr := setDay(dayNext); dayErr != nil {
					setupErr = dayErr
					return
				}
			}
			id := fmt.Sprintf("lag-%03d", i)
			ts := dayTime.Add(time.Duration(i) * time.Minute)
			entry := TranscriptEntry{ID: id, Role: "user", Content: fmt.Sprintf("lag message %02d", i), AgentID: "mia", Timestamp: ts}
			if i%2 == 1 {
				entry.Role = "assistant"
			}
			if i == 21 {
				entry = TranscriptEntry{
					ID: id, Type: EntryTypeToolCall, Role: "assistant", AgentID: "mia", Timestamp: ts,
					ToolCalls: []ToolCall{{ID: "call_lag", Tool: "read_file", Status: "pending", Result: map[string]any{"text": "lag original"}}},
				}
			}
			addr, appendErr := s.AppendTranscriptAddressed(sid, entry)
			if appendErr != nil {
				setupErr = appendErr
				return
			}
			lagAddrs = append(lagAddrs, addr)
			lagIDs = append(lagIDs, id)
			if i == 0 {
				if discardErr := s.RecordInputDiscarded(sid, id, "client-lag"); discardErr != nil {
					setupErr = discardErr
					return
				}
			}
			if i == 21 {
				if _, settleErr := s.SettleToolCall(sid, addr, "pending", ToolCall{ID: "call_lag", Tool: "read_file", Status: "success", Result: map[string]any{"text": "lag actual"}}); settleErr != nil {
					setupErr = settleErr
					return
				}
				if _, projectErr := s.ProjectToolCalls(sid, []ToolCallProjectionEdit{{Target: addr, ToolCallID: "call_lag", ContentState: "capped", Text: "lag short"}}); projectErr != nil {
					setupErr = projectErr
					return
				}
			}
		}
		// The final backlog append is admitted while the publication seam is
		// hooked, so its queued live publication step takes the failing hook.
		lastTS := dayTime.Add(65 * time.Minute)
		lastAddr, lastErr := s.AppendTranscriptAddressed(sid, TranscriptEntry{
			ID: "lag-065", Role: "assistant", Content: "lag message 65", AgentID: "mia", Timestamp: lastTS,
		})
		if lastErr != nil {
			setupErr = lastErr
			return
		}
		lagAddrs = append(lagAddrs, lastAddr)
		lagIDs = append(lagIDs, "lag-065")

		// A model-only entry must stay hidden from the chat page even while it is
		// part of the unindexed canonical suffix.
		hiddenPayload, encodeErr := EncodeModelPayload(asstMsg("model only hidden"))
		if encodeErr != nil {
			setupErr = encodeErr
			return
		}
		hiddenRec := ArchiveRecord{
			TranscriptEntry: TranscriptEntry{ID: "hidden-model-1", Role: "assistant", Content: "model only hidden", ViewMembership: ViewMembershipModel, Timestamp: dayTime, AgentID: "mia"},
			ModelMessage:    &hiddenPayload,
			Source:          &EntrySource{Kind: "agent"},
		}
		if _, appendErr := archive.Append(hiddenRec); appendErr != nil {
			setupErr = appendErr
			return
		}
	}()
	restoreHook := func() { chatHistoryPublicationHook = oldHook }
	restoreHook()
	require.NoError(t, setupErr, "the lag setup writes must succeed")
	require.Len(t, lagAddrs, 66)
	// Let the queued live publication step run and fail with the planted error;
	// the derived index stays far behind instead of catching up in setup.
	s.saver.signal()
	settleChatPagesExpect(t, s, sid, planted)
	require.Positive(t, injected, "positive control: the live page publisher reached the planted failure hook")

	for i, a := range lagAddrs {
		wantDay := dayEarly
		if i >= 33 {
			wantDay = dayNext
		}
		require.Equal(t, wantDay, a.PartitionKey, "lag entry %d partition key", i)
	}
	sessionDir := savingSessionDir(s, sid)
	require.FileExists(t, filepath.Join(sessionDir, dayEarly+".jsonl"))
	require.Equal(t, dayNext, strings.TrimSpace(string(savingReadFile(t, filepath.Join(sessionDir, transcriptDayMarkFile)))))

	// Before opening, the index really is beyond the catch-up limit.
	_, err = s.reconcileChatHistoryIndex(ctx, sid)
	historyRequireUnavailable(t, err, "catchup_limit")

	s = savingRestart(t, root, s)

	page := historyRead(t, s, sid, historyOptions(100))
	wantIDs := append([]string{"owner", "discarded-1"}, lagIDs...)
	wantRoles := make([]string, len(wantIDs))
	wantContents := make([]string, len(wantIDs))
	wantRoles[0], wantContents[0] = "assistant", ""
	wantRoles[1], wantContents[1] = "user", "not delivered"
	for i := 0; i < 66; i++ {
		wantRoles[i+2] = "user"
		wantContents[i+2] = fmt.Sprintf("lag message %02d", i)
		if i%2 == 1 {
			wantRoles[i+2] = "assistant"
		}
		if i == 21 {
			wantRoles[i+2], wantContents[i+2] = "assistant", ""
		}
	}
	require.Equal(t, wantIDs, historyIDs(page), "page keeps exact order and hides the model-only entry")
	require.NotContains(t, historyIDs(page), "hidden-model-1")

	live, err := s.ReadTranscriptWithDispositions(sid)
	require.NoError(t, err)
	require.Len(t, live, len(wantIDs))
	require.Len(t, page.Entries, len(live))
	for i := range live {
		require.Equal(t, live[i], page.Entries[i].Entry, "page entry %d (%s) must match the canonical projection", i, live[i].ID)
		require.Equal(t, wantRoles[i], page.Entries[i].Entry.Role, "role of entry %d (%s)", i, wantIDs[i])
		require.Equal(t, wantContents[i], page.Entries[i].Entry.Content, "content of entry %d (%s)", i, wantIDs[i])
	}

	wantAddrs := append([]ArchiveAddress{ownerAddr, discardedAddr}, lagAddrs...)
	for i := range wantAddrs {
		require.Equal(t, historyExpectedPosition(sid, wantAddrs[i]), page.Entries[i].Position, "position of entry %d (%s)", i, wantIDs[i])
	}

	savingRequireHealedEffectsAndDispositions(t, page)

	afterAddr, err := s.AppendTranscriptAddressed(sid, TranscriptEntry{
		ID: "after-heal", Role: "user", Content: "after heal", AgentID: "mia", Timestamp: dayTime.Add(time.Hour),
	})
	require.NoError(t, err)

	s = savingRestart(t, root, s)
	page2 := historyRead(t, s, sid, historyOptions(100))
	wantAfter := append(append([]string(nil), wantIDs...), "after-heal")
	wantAfterRoles := append(append([]string(nil), wantRoles...), "user")
	wantAfterContents := append(append([]string(nil), wantContents...), "after heal")
	require.Equal(t, wantAfter, historyIDs(page2))
	live2, err := s.ReadTranscriptWithDispositions(sid)
	require.NoError(t, err)
	require.Len(t, page2.Entries, len(live2))
	for i := range live2 {
		require.Equal(t, live2[i], page2.Entries[i].Entry)
		require.Equal(t, wantAfterRoles[i], page2.Entries[i].Entry.Role, "reopened role %d (%s)", i, wantAfter[i])
		require.Equal(t, wantAfterContents[i], page2.Entries[i].Entry.Content, "reopened content %d (%s)", i, wantAfter[i])
	}
	require.Equal(t, historyExpectedPosition(sid, afterAddr), page2.Entries[len(page2.Entries)-1].Position)

	s = savingRestart(t, root, s)
	page3 := historyRead(t, s, sid, historyOptions(100))
	require.Equal(t, wantAfter, historyIDs(page3), "a second reopen must keep the healed page exact")
	for i := range wantAfter {
		require.Equal(t, wantAfterRoles[i], page3.Entries[i].Entry.Role, "second reopen role %d (%s)", i, wantAfter[i])
		require.Equal(t, wantAfterContents[i], page3.Entries[i].Entry.Content, "second reopen content %d (%s)", i, wantAfter[i])
	}
	after2, err := s.AppendTranscriptAddressed(sid, TranscriptEntry{
		ID: "after-heal-2", Role: "assistant", Content: "more after heal", AgentID: "mia", Timestamp: dayTime.Add(2 * time.Hour),
	})
	require.NoError(t, err)
	page4 := historyRead(t, s, sid, historyOptions(100))
	wantFinal := append(append([]string(nil), wantAfter...), "after-heal-2")
	require.Equal(t, wantFinal, historyIDs(page4))
	for i := range wantAfter {
		require.Equal(t, wantAfterContents[i], page4.Entries[i].Entry.Content, "page after append content %d (%s)", i, wantAfter[i])
	}
	require.Equal(t, "more after heal", page4.Entries[len(page4.Entries)-1].Entry.Content)
	require.Equal(t, "assistant", page4.Entries[len(page4.Entries)-1].Entry.Role)
	require.Equal(t, historyExpectedPosition(sid, after2), page4.Entries[len(page4.Entries)-1].Position)
	require.NoError(t, s.Close())
}

func savingRequireHealedEffectsAndDispositions(t *testing.T, page ChatHistoryPage) {
	t.Helper()
	ownerEntry := page.Entries[0].Entry
	require.Len(t, ownerEntry.ToolCalls, 1)
	require.Equal(t, ToolCallID("call"), ownerEntry.ToolCalls[0].ID)
	require.Equal(t, "success", ownerEntry.ToolCalls[0].Status)
	require.Equal(t, "capped", ownerEntry.ToolCalls[0].ContentState)
	require.Equal(t, "short", ownerEntry.ToolCalls[0].Result["text"])

	discarded := page.Entries[1].Entry
	require.NotNil(t, discarded.InputDisposition)
	require.Equal(t, InputStateDiscarded, discarded.InputDisposition.State)
	require.Equal(t, InputReasonStoppedBeforeDelivery, discarded.InputDisposition.Reason)
	require.Equal(t, "client-1", discarded.InputDisposition.ClientMessageID)

	lagZero := page.Entries[2].Entry
	require.Equal(t, "lag-000", lagZero.ID)
	require.NotNil(t, lagZero.InputDisposition, "a discarded label written while the index lagged must survive the rebuild")
	require.Equal(t, InputStateDiscarded, lagZero.InputDisposition.State)
	require.Equal(t, "client-lag", lagZero.InputDisposition.ClientMessageID)

	lagTool := page.Entries[23].Entry
	require.Equal(t, "lag-021", lagTool.ID)
	require.Len(t, lagTool.ToolCalls, 1)
	require.Equal(t, "success", lagTool.ToolCalls[0].Status)
	require.Equal(t, "capped", lagTool.ToolCalls[0].ContentState)
	require.Equal(t, "lag short", lagTool.ToolCalls[0].Result["text"])
}

func savingCopyTree(t *testing.T, src, dst string) {
	t.Helper()
	entries, err := os.ReadDir(src)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(dst, 0o700))
	for _, entry := range entries {
		from := filepath.Join(src, entry.Name())
		to := filepath.Join(dst, entry.Name())
		if entry.IsDir() {
			savingCopyTree(t, from, to)
			continue
		}
		require.NoError(t, os.WriteFile(to, savingReadFile(t, from), 0o600))
	}
}

// Repairing an older window image must write the new image to a temporary file
// and keep the old image in place until that temporary file is confirmed. A
// crash copy taken while the confirmation is held still holds the old image and
// repairs itself on its own open.
func TestOlderWindowImageStaysUntilItsReplacementIsConfirmed(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)

	slots := make([]ModelSlot, 0, 8)
	for _, msg := range []providers.Message{userMsg("q0"), asstMsg("a0"), userMsg("q1"), asstMsg("a1")} {
		slots = append(slots, savingAppendModel(t, s, sid, msg, ViewMembershipBoth))
	}
	v4, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Len(t, v4.Live, 4)
	start := v4.State.Clone()
	start.Skip = 1
	start.ClearFloor = 1
	anchor := 0
	start.AnchorLine = &anchor
	require.NoError(t, s.CommitWindow(ctx, sid, v4.State, start))

	savingAppendModel(t, s, sid, userMsg("q2"), ViewMembershipBoth) // ordinal 4
	require.NoError(t, s.RollbackWindow(ctx, sid, start))

	v5, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, []memory.ArchiveSpan{{Start: 4, End: 5}}, v5.Excluded)

	pk := memory.ProjectionKey{ToolCallID: "call_kept", ArchiveLine: 1}
	older := v5.State.Clone()
	older.Skip = 2
	older.ClearFloor = 2
	older.RestoreExpiryNote = "kept window image"
	older.Projection = memory.ProjectionMeta{
		Entries:        memory.ProjectionSet{pk: memory.ProjectionCapped},
		SourceRunes:    map[memory.ProjectionKey]int{pk: 555},
		TranscriptAddr: map[memory.ProjectionKey]memory.RecordAddress{pk: slots[1].Addr},
	}
	require.NoError(t, s.CommitWindow(ctx, sid, v5.State, older))

	metaPath := filepath.Join(savingSessionDir(s, sid), archiveBackendMetaFile)
	olderImage := savingReadFile(t, metaPath)
	var olderMeta archiveBackendMeta
	require.NoError(t, json.Unmarshal(olderImage, &olderMeta))
	olderMeta.ConvSourceTorn = true
	olderImage, err = json.Marshal(olderMeta)
	require.NoError(t, err)

	a2 := savingAppendModel(t, s, sid, asstMsg("a2"), ViewMembershipBoth) // ordinal 5
	q3 := savingAppendModel(t, s, sid, userMsg("q3"), ViewMembershipBoth) // ordinal 6
	a3 := savingAppendModel(t, s, sid, asstMsg("a3"), ViewMembershipBoth) // ordinal 7
	require.NoError(t, os.WriteFile(metaPath, olderImage, 0o600))

	s = savingRestart(t, dir, s)
	sessionDir := savingSessionDir(s, sid)
	hold := newSavingSyncHold(func(name string) bool {
		clean := filepath.Clean(name)
		return filepath.Dir(clean) == filepath.Clean(sessionDir) && strings.HasPrefix(filepath.Base(clean), ".tmp-")
	})
	t.Cleanup(hold.shut)
	s.SetSyncChatFileForTest(hold.hook)

	type viewResult struct {
		view WindowView
		err  error
	}
	repaired := make(chan viewResult, 1)
	go func() {
		view, viewErr := s.WindowView(ctx, sid)
		repaired <- viewResult{view: view, err: viewErr}
	}()

	var heldName string
	select {
	case heldName = <-hold.held:
	case got := <-repaired:
		require.NoError(t, got.err)
		t.Fatalf("the window image was replaced without its replacement temporary file ever being confirmed; the confirmation seam was not reached")
	case <-time.After(savingGuard):
		t.Fatal("the replacement temporary file's confirmation was never reached")
	}

	// The held file is the temporary replacement itself, in the session folder.
	heldInfo := hold.heldFileInfo()
	require.NotNil(t, heldInfo, "the held confirmation must identify its open file")
	require.Equal(t, filepath.Clean(sessionDir), filepath.Dir(filepath.Clean(heldName)), "the held file must be a temporary file in the session folder")
	heldStat, err := os.Stat(heldName)
	require.NoError(t, err, "the held temporary file must exist at its reported name while held")
	require.True(t, os.SameFile(heldInfo, heldStat), "the held confirmation must be for the file at the reported temporary name")

	// While the replacement is not confirmed, the active image is still the old
	// valid image.
	require.Equal(t, olderImage, savingReadFile(t, metaPath), "the old window image must stay in place until its replacement is confirmed")

	wantRepairedLive := []int{2, 3, 5, 6, 7}
	wantRepairedRoles := []string{"user", "assistant", "assistant", "user", "assistant"}
	wantRepairedContents := []string{"q1", "a1", "a2", "q3", "a3"}
	wantRepairedAddrs := []ArchiveAddress{slots[2].Addr, slots[3].Addr, a2.Addr, q3.Addr, a3.Addr}

	// A crash copy taken at this moment still carries the old image and repairs
	// itself when opened on its own.
	copyRoot := t.TempDir()
	savingCopyTree(t, sessionDir, filepath.Join(copyRoot, sid))
	crashed, err := NewUnifiedStore(copyRoot)
	require.NoError(t, err)
	crashed.stopStatsFlusher()
	crashView, err := crashed.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 8, crashView.State.Count)
	require.Equal(t, 2, crashView.State.Skip)
	require.Equal(t, 2, crashView.State.ClearFloor)
	require.Equal(t, "kept window image", crashView.ExpiryNote)
	require.Equal(t, []memory.ArchiveSpan{{Start: 4, End: 5}}, crashView.Excluded)
	savingRequireLive(t, crashView.Live, wantRepairedLive, wantRepairedRoles, wantRepairedContents, wantRepairedAddrs)
	require.NotNil(t, crashView.Anchor)
	require.Equal(t, 0, crashView.Anchor.Ordinal)
	require.Equal(t, "q0", crashView.Anchor.Message.Content)
	require.Equal(t, memory.ProjectionCapped, crashView.State.Projection.Entries[pk])
	require.Equal(t, 555, crashView.State.Projection.SourceRunes[pk])
	require.Equal(t, slots[1].Addr, crashView.State.Projection.TranscriptAddr[pk])
	var crashMeta archiveBackendMeta
	require.NoError(t, json.Unmarshal(savingReadFile(t, filepath.Join(copyRoot, sid, archiveBackendMetaFile)), &crashMeta))
	require.Equal(t, 8, crashMeta.Count)
	require.Equal(t, 2, crashMeta.Skip)
	require.Equal(t, 2, crashMeta.ClearFloor)
	require.Equal(t, "kept window image", crashMeta.ExpiryNote)
	require.Equal(t, []memory.ArchiveSpan{{Start: 4, End: 5}}, crashMeta.Retracted)
	require.NotNil(t, crashMeta.AnchorLine)
	require.Equal(t, 0, *crashMeta.AnchorLine)
	require.Equal(t, memory.ProjectionCapped, projectionFromMeta(crashMeta).Entries[pk])
	require.Equal(t, 555, projectionFromMeta(crashMeta).SourceRunes[pk])
	require.Equal(t, slots[1].Addr, projectionFromMeta(crashMeta).TranscriptAddr[pk])
	require.True(t, crashMeta.ConvSourceTorn, "the retained conversion source flag must survive repair")
	require.NoError(t, crashed.Close())

	close(hold.release)
	select {
	case got := <-repaired:
		require.NoError(t, got.err)
		require.Equal(t, 8, got.view.State.Count)
		require.Equal(t, 2, got.view.State.Skip)
		require.Equal(t, 2, got.view.State.ClearFloor)
		require.Equal(t, "kept window image", got.view.ExpiryNote)
		require.Equal(t, []memory.ArchiveSpan{{Start: 4, End: 5}}, got.view.Excluded)
		savingRequireLive(t, got.view.Live, wantRepairedLive, wantRepairedRoles, wantRepairedContents, wantRepairedAddrs)
		require.NotNil(t, got.view.Anchor)
		require.Equal(t, 0, got.view.Anchor.Ordinal)
		require.Equal(t, "q0", got.view.Anchor.Message.Content)
		require.Equal(t, memory.ProjectionCapped, got.view.State.Projection.Entries[pk])
		require.Equal(t, 555, got.view.State.Projection.SourceRunes[pk])
		require.Equal(t, slots[1].Addr, got.view.State.Projection.TranscriptAddr[pk])
	case <-time.After(savingGuard):
		t.Fatal("the window read did not finish after its replacement was confirmed and installed")
	}

	// The held temporary file is the file that replaced the active image.
	metaStat, err := os.Stat(metaPath)
	require.NoError(t, err)
	require.True(t, os.SameFile(heldInfo, metaStat), "the confirmed temporary file must become the active window image")
	if runtime.GOOS != "windows" {
		foundDirConfirm := false
		for _, name := range hold.confirmedNames() {
			if filepath.Clean(name) == filepath.Clean(sessionDir) {
				foundDirConfirm = true
				break
			}
		}
		require.True(t, foundDirConfirm, "the session folder confirmation must run after the replacement, saw %v", hold.confirmedNames())
	}

	newImage := savingReadFile(t, metaPath)
	require.NotEqual(t, olderImage, newImage, "the repaired window image must replace the old image after confirmation")
	var saved archiveBackendMeta
	require.NoError(t, json.Unmarshal(newImage, &saved))
	require.Equal(t, 8, saved.Count)
	require.Equal(t, 2, saved.Skip)
	require.Equal(t, 2, saved.ClearFloor)
	require.Equal(t, "kept window image", saved.ExpiryNote)
	require.Equal(t, []memory.ArchiveSpan{{Start: 4, End: 5}}, saved.Retracted)
	require.NotNil(t, saved.AnchorLine)
	require.Equal(t, 0, *saved.AnchorLine)
	require.Equal(t, memory.ProjectionCapped, projectionFromMeta(saved).Entries[pk])
	require.Equal(t, 555, projectionFromMeta(saved).SourceRunes[pk])
	require.Equal(t, slots[1].Addr, projectionFromMeta(saved).TranscriptAddr[pk])
	require.True(t, saved.ConvSourceTorn, "the retained conversion source flag must survive the replaced image")
	require.NoError(t, s.Close())
}

// An older lagging window image is repaired on the first open. The replacement
// must ask for the session folder confirmation exactly once; a refused folder
// confirmation is surfaced, is not retried or followed by another confirmation,
// and a fresh open over the same bytes repairs the image cleanly.
func TestOlderWindowReplacementChecksDirectoryConfirmation(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)

	slots := make([]ModelSlot, 0, 4)
	for _, msg := range []providers.Message{userMsg("q0"), asstMsg("a0"), userMsg("q1")} {
		slots = append(slots, savingAppendModel(t, s, sid, msg, ViewMembershipBoth))
	}
	v3, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	older := v3.State.Clone()
	older.Skip = 1
	older.ClearFloor = 1
	require.NoError(t, s.CommitWindow(ctx, sid, v3.State, older))

	metaPath := filepath.Join(savingSessionDir(s, sid), archiveBackendMetaFile)
	olderImage := savingReadFile(t, metaPath)
	var olderMeta archiveBackendMeta
	require.NoError(t, json.Unmarshal(olderImage, &olderMeta))
	require.Equal(t, 3, olderMeta.Count, "the planted older image must lag behind the saved rows")

	a1 := savingAppendModel(t, s, sid, asstMsg("a1"), ViewMembershipBoth) // ordinal 3
	archive, err := s.archiveStore(sid)
	require.NoError(t, err)
	require.Equal(t, 4, savingOrdinalCount(t, archive), "the saved rows must have moved past the older image's count")
	require.NoError(t, os.WriteFile(metaPath, olderImage, 0o600))

	s = savingRestart(t, dir, s)
	sessionDir := savingSessionDir(s, sid)

	var mu sync.Mutex
	dirCalls := 0
	var metaAtDirConfirm []byte
	s.SetSyncChatFileForTest(func(f *os.File, syncFn func() error) error {
		if filepath.Clean(f.Name()) == filepath.Clean(sessionDir) {
			mu.Lock()
			dirCalls++
			call := dirCalls
			if call == 1 {
				data, readErr := os.ReadFile(metaPath)
				if readErr == nil {
					metaAtDirConfirm = data
				}
			}
			mu.Unlock()
			if call == 1 {
				return errors.New("planted directory confirmation failure")
			}
		}
		return syncFn()
	})

	view, err := s.WindowView(ctx, sid)
	mu.Lock()
	callsAfterOpen := dirCalls
	sampledMeta := append([]byte(nil), metaAtDirConfirm...)
	mu.Unlock()
	if callsAfterOpen == 0 {
		t.Fatalf("the replacement was accepted without ever asking for the session folder confirmation; got view count %d err %v", view.State.Count, err)
	}
	require.Error(t, err, "a failed session folder confirmation must stop the replacement from being reported as done")
	errText := strings.ToLower(err.Error())
	require.Contains(t, errText, "repair", "the existing save error must tell the person to repair the storage")
	require.Contains(t, errText, "restart", "the existing save error must tell the person to restart Omnipus")
	require.NotContains(t, err.Error(), "planted directory confirmation failure", "the user-facing save error must not expose the raw confirmation error")
	require.Equal(t, 1, callsAfterOpen, "the replacement must ask for the session folder confirmation exactly once and not retry the refusal")
	require.NotEmpty(t, sampledMeta, "the folder confirmation must sample the active image while it runs")
	require.NotEqual(t, olderImage, sampledMeta, "the folder confirmation must run after the replacement was installed")
	var replaced archiveBackendMeta
	require.NoError(t, json.Unmarshal(sampledMeta, &replaced))
	require.Equal(t, 4, replaced.Count, "the installed replacement image must carry the four saved rows")
	require.Equal(t, 1, replaced.Skip)
	require.Equal(t, 1, replaced.ClearFloor)

	// Before a restart the refusal stays latched: the next open and write see an
	// error and no further confirmation reaches the files.
	_, retryErr := s.WindowView(ctx, sid)
	require.Error(t, retryErr, "a refused replacement must stay latched until restart")
	_, _, appendErr := s.AppendModelMessage(ctx, sid, ModelAppend{
		Message: userMsg("must stay refused"), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "user"}, AgentID: "mia",
	})
	require.Error(t, appendErr, "a write after a refused replacement must report the refusal")
	mu.Lock()
	callsAfterRetry := dirCalls
	mu.Unlock()
	require.Equal(t, 1, callsAfterRetry, "a refused replacement must not be retried before restart")

	// After the restart the chat opens cleanly, keeps the row before the skip
	// outside the live window, and preserves its historical bytes.
	s.SetSyncChatFileForTest(nil)
	s = savingRestart(t, dir, s)
	reopened, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 4, reopened.State.Count)
	require.Equal(t, 1, reopened.State.Skip)
	require.Equal(t, 1, reopened.State.ClearFloor)
	wantRoles := []string{"assistant", "user", "assistant"}
	wantContents := []string{"a0", "q1", "a1"}
	wantAddrs := []ArchiveAddress{slots[1].Addr, slots[2].Addr, a1.Addr}
	savingRequireLive(t, reopened.Live, []int{1, 2, 3}, wantRoles, wantContents, wantAddrs)
	archive2, err := s.archiveStore(sid)
	require.NoError(t, err)
	rec0, err := archive2.ReadAt(slots[0].Addr)
	require.NoError(t, err, "the row before the skip must keep its historical bytes")
	require.Equal(t, "q0", rec0.Content)
	require.NotEqual(t, olderImage, savingReadFile(t, metaPath), "the clean reopen must install the repaired window image")
	require.NoError(t, s.Close())
}

// The first use of a chat whose trailing order row has no line is a plain
// append, with no reading call before it. The repair must remove the dangling
// row, and the append must wait for the repair's disk confirmation and land
// after the repaired rows.
func TestFirstAppendOfDamagedChatWaitsForRepairConfirmation(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)
	q0 := savingAppendModel(t, s, sid, userMsg("q0"), ViewMembershipBoth)
	a0 := savingAppendModel(t, s, sid, asstMsg("a0"), ViewMembershipBoth)
	sessionDir := savingSessionDir(s, sid)
	transcriptPath := filepath.Join(sessionDir, archiveCurrentFile)
	rowsPath := filepath.Join(sessionDir, ordinalRowsFile)

	archive, err := s.archiveStore(sid)
	require.NoError(t, err)
	ghostTS := savingDay().Add(time.Hour)
	ghostRec := savingPayloadRecord(t, "msg_ghost_line", ViewMembershipBoth, asstMsg("ghost line"), EntrySource{Kind: "agent"}, ghostTS)
	ghostAddr, err := archive.Append(ghostRec)
	require.NoError(t, err)
	ghostRow := savingPlantRow(t, archive, ordinalRow{Slot: ghostAddr, Role: "assistant", TS: ghostTS.Unix()})
	require.Equal(t, 2, ghostRow.Ordinal)
	require.NoError(t, os.Truncate(transcriptPath, ghostAddr.ByteOffset))
	require.Equal(t, 3, savingOrdinalCount(t, archive))
	seedTranscript := savingReadFile(t, transcriptPath)
	require.Len(t, savingSplitLines(seedTranscript), 2)

	// Put the derived page index aside so opening the fresh store performs no
	// page read first: the first use of this damaged chat is the plain append.
	indexDir := historyIndexDir(s, sid)
	if _, statErr := os.Stat(indexDir); statErr == nil {
		require.NoError(t, os.Rename(indexDir, filepath.Join(sessionDir, "page-index-set-aside")))
	} else {
		require.ErrorIs(t, statErr, os.ErrNotExist, "stat derived page index before moving it aside")
	}

	s = savingRestart(t, dir, s)
	// Keep the fixture's day so the first append repairs the damaged chat
	// instead of rolling the partition with the wall clock.
	s.archiveNow = func() time.Time { return savingDay() }

	// The repair runs synchronously while the archive opens, before the append
	// stages its line: it cuts the transcript and the dangling order row (each
	// with a raw file Sync), then rebuilds the derived offsets with
	// WriteFileAtomic before returning. Hold that repair write through the
	// existing file fault seam to prove the append writes no line until the
	// repair and its confirmation finish.
	offsetsPath := filepath.Join(sessionDir, ordinalOffsetsFile)
	repairEntered := make(chan string, 1)
	repairRelease := make(chan struct{})
	var repairHold sync.Once
	restoreWriteFault := fileutil.SetWriteFaultForTest(func(path string, data []byte) error {
		if filepath.Clean(path) != filepath.Clean(offsetsPath) {
			return nil
		}
		repairHold.Do(func() {
			repairEntered <- path
			<-repairRelease
		})
		return nil
	})
	t.Cleanup(restoreWriteFault)

	appendDone := make(chan savingAppendResult, 1)
	go func() {
		slot, view, appendErr := s.AppendModelMessage(context.Background(), sid, ModelAppend{
			Message: userMsg("after repair"), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "user"}, AgentID: "mia",
		})
		appendDone <- savingAppendResult{sid: sid, slot: slot, view: view, err: appendErr}
	}()

	var heldPath string
	select {
	case heldPath = <-repairEntered:
	case res := <-appendDone:
		t.Fatalf("the first append finished without the repair's offsets rebuild ever being held; the repair seam was not reached (write error: %v)", res.err)
	case <-time.After(savingGuard):
		t.Fatalf("the repair's offsets rebuild for the first append was never reached")
	}

	select {
	case res := <-appendDone:
		require.NoError(t, res.err)
		t.Fatalf("the first append returned while the repair write %s was still held", heldPath)
	case <-time.After(300 * time.Millisecond):
	}
	heldTranscript, readErr := os.ReadFile(transcriptPath)
	if readErr != nil {
		t.Fatalf("the transcript %s could not be read while the repair write %s was held: %v", transcriptPath, heldPath, readErr)
	}
	require.Equal(t, seedTranscript, heldTranscript, "the first append must not write its line before the repair and its confirmation finish")
	rowsHeld := savingSplitLines(savingReadFile(t, rowsPath))
	require.Len(t, rowsHeld, 2, "the repair must remove the dangling row before its write is released")
	require.NotContains(t, strings.Join(rowsHeld, "\n"), "ghost-entry")

	close(repairRelease)

	var res savingAppendResult
	select {
	case res = <-appendDone:
		require.NoError(t, res.err, "the first append must succeed once the repair finishes and confirms")
		require.Equal(t, 2, res.slot.Ordinal, "the new entry must land after the repaired rows")
		require.Equal(t, "after repair", res.slot.Message.Content)
	case <-time.After(savingGuard):
		t.Fatalf("the first append did not finish after the repair write returned")
	}
	require.Len(t, res.view.Live, 3)
	savingRequireLive(t, res.view.Live,
		[]int{0, 1, 2},
		[]string{"user", "assistant", "user"},
		[]string{"q0", "a0", "after repair"},
		[]ArchiveAddress{q0.Addr, a0.Addr, res.slot.Addr},
	)

	s = savingRestart(t, dir, s)
	reopened, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 3, reopened.State.Count)
	savingRequireLive(t, reopened.Live,
		[]int{0, 1, 2},
		[]string{"user", "assistant", "user"},
		[]string{"q0", "a0", "after repair"},
		[]ArchiveAddress{q0.Addr, a0.Addr, res.slot.Addr},
	)
	archive2, err := s.archiveStore(sid)
	require.NoError(t, err)
	require.Equal(t, 3, savingOrdinalCount(t, archive2))
	rowsFinal := savingSplitLines(savingReadFile(t, rowsPath))
	require.Len(t, rowsFinal, 3)
	require.NotContains(t, strings.Join(rowsFinal, "\n"), "ghost-entry")
	linesFinal := savingSplitLines(savingReadFile(t, transcriptPath))
	require.Len(t, linesFinal, 3)
	require.Equal(t, savingExpectedOffsets(rowsFinal), savingReadOffsets(t, archive2.ordinalOffsetsPath()))
	require.NoError(t, s.Close())
}

// A broken newline separator in the middle of the archive makes one physical
// line undecodable, while the later valid line at its own recorded address is
// intact. Repair must keep it and its bytes, not cut from the broken separator.
func TestReopenKeepsLaterValidLineAfterBrokenSeparator(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)
	savingAppendModel(t, s, sid, userMsg("q0"), ViewMembershipBoth)
	savingAppendModel(t, s, sid, asstMsg("a0"), ViewMembershipBoth)
	q1 := savingAppendModel(t, s, sid, userMsg("q1"), ViewMembershipBoth)
	a1 := savingAppendModel(t, s, sid, asstMsg("a1"), ViewMembershipBoth)
	archive, err := s.archiveStore(sid)
	require.NoError(t, err)
	// A damaged line after the last indexed row, followed by a valid later
	// line, makes the reopen scan meet damage with a valid entry after it.
	// The tail must not be cut at the damaged bytes.
	garbagePath := filepath.Join(savingSessionDir(s, sid), archiveCurrentFile)
	gf, err := os.OpenFile(garbagePath, os.O_WRONLY|os.O_APPEND, 0)
	require.NoError(t, err)
	_, err = gf.WriteString("damaged-separator-garbage\n")
	require.NoError(t, err)
	require.NoError(t, gf.Close())
	plainAddr, err := archive.Append(ArchiveRecord{TranscriptEntry: TranscriptEntry{
		ID: "plain-after-break", Role: "user", Content: "plain after break", ViewMembership: ViewMembershipChat, Timestamp: savingDay().Add(30 * time.Minute), AgentID: "mia",
	}})
	require.NoError(t, err)

	transcriptPath := filepath.Join(savingSessionDir(s, sid), archiveCurrentFile)
	require.Greater(t, a1.Addr.ByteOffset, q1.Addr.ByteOffset)
	separatorAt := a1.Addr.ByteOffset - 1
	before := savingReadFile(t, transcriptPath)
	require.Equal(t, byte('\n'), before[separatorAt], "the fixture must break the newline ending the middle line")
	f, err := os.OpenFile(transcriptPath, os.O_WRONLY, 0)
	require.NoError(t, err)
	_, err = f.WriteAt([]byte("X"), separatorAt)
	require.NoError(t, err)
	require.NoError(t, f.Close())

	archiveBytes := savingReadFile(t, transcriptPath)
	rowsBytes := savingReadFile(t, archive.ordinalRowsPath())
	offsetsBytes := savingReadFile(t, archive.ordinalOffsetsPath())

	s = savingRestart(t, dir, s)
	archive, err = s.archiveStore(sid)
	require.NoError(t, err)

	_, err = s.WindowView(ctx, sid)
	require.Error(t, err, "a broken separator in the middle must keep the existing visible error")

	rec3, err := archive.ReadAt(a1.Addr)
	require.NoError(t, err, "the later valid line after the broken separator must stay readable")
	require.Equal(t, "a1", rec3.Content)
	plainRec, err := archive.ReadAt(plainAddr)
	require.NoError(t, err, "the later valid plain line after the broken separator must stay readable")
	require.Equal(t, "plain after break", plainRec.Content)

	require.Equal(t, archiveBytes, savingReadFile(t, transcriptPath), "a broken separator must not cut archive bytes")
	require.Equal(t, rowsBytes, savingReadFile(t, archive.ordinalRowsPath()), "a broken separator must not remove or rewrite order records")
	require.Equal(t, offsetsBytes, savingReadFile(t, archive.ordinalOffsetsPath()))
	require.Equal(t, 4, savingOrdinalCount(t, archive))

	s = savingRestart(t, dir, s)
	archive2, err := s.archiveStore(sid)
	require.NoError(t, err)
	_, err = s.WindowView(ctx, sid)
	require.Error(t, err, "a second open must still surface the broken separator error")
	require.Equal(t, archiveBytes, savingReadFile(t, transcriptPath))
	require.Equal(t, rowsBytes, savingReadFile(t, archive2.ordinalRowsPath()))
	require.Equal(t, offsetsBytes, savingReadFile(t, archive2.ordinalOffsetsPath()))

	// Planted fault in a copy of the bytes: cut at the broken separator. The
	// later valid line and its readability check must notice the cut.
	faultRoot := t.TempDir()
	savingCopyTree(t, savingSessionDir(s, sid), filepath.Join(faultRoot, sid))
	faultTranscript := filepath.Join(faultRoot, sid, archiveCurrentFile)
	require.NoError(t, os.Truncate(faultTranscript, q1.Addr.ByteOffset))
	faultStore := savingRestart(t, faultRoot, nil)
	faultArchive, err := faultStore.archiveStore(sid)
	require.NoError(t, err)
	_, faultReadErr := faultArchive.ReadAt(a1.Addr)
	require.Error(t, faultReadErr, "the readability check must notice a later valid line cut away")
	_, plainFaultErr := faultArchive.ReadAt(plainAddr)
	require.Error(t, plainFaultErr, "the readability check must notice a later plain line cut away")
	require.False(t, bytes.Equal(archiveBytes, savingReadFile(t, faultTranscript)), "the byte-preservation check must notice a cut")
	require.NoError(t, faultStore.Close())
	require.NoError(t, s.Close())
}

// During a normal append the window image is written to a temporary file before
// it replaces the active one. While that temporary file's confirmation is held,
// the active window image must still be the old valid image.
func TestNormalAppendKeepsOldWindowUntilTempConfirmed(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)
	sid := savingNewChat(t, s)
	q0 := savingAppendModel(t, s, sid, userMsg("q0"), ViewMembershipBoth)
	a0 := savingAppendModel(t, s, sid, asstMsg("a0"), ViewMembershipBoth)
	sessionDir := savingSessionDir(s, sid)
	metaPath := filepath.Join(sessionDir, archiveBackendMetaFile)
	oldImage := savingReadFile(t, metaPath)
	var oldMeta archiveBackendMeta
	require.NoError(t, json.Unmarshal(oldImage, &oldMeta))
	require.Equal(t, 2, oldMeta.Count, "the active window image before the append must carry the two saved rows")

	hold := newSavingSyncHold(func(name string) bool {
		clean := filepath.Clean(name)
		return filepath.Dir(clean) == filepath.Clean(sessionDir) && strings.HasPrefix(filepath.Base(clean), ".tmp-")
	})
	t.Cleanup(hold.shut)
	s.SetSyncChatFileForTest(hold.hook)

	appendDone := make(chan savingAppendResult, 1)
	go func() {
		slot, view, appendErr := s.AppendModelMessage(context.Background(), sid, ModelAppend{
			Message: userMsg("q1"), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "user"}, AgentID: "mia",
		})
		appendDone <- savingAppendResult{sid: sid, slot: slot, view: view, err: appendErr}
	}()

	var heldName string
	select {
	case heldName = <-hold.held:
	case res := <-appendDone:
		t.Fatalf("the append replaced the window without its temporary file confirmation ever being held; the confirmation seam was not reached (write error: %v)", res.err)
	case <-time.After(savingGuard):
		t.Fatalf("the append's window temporary file confirmation was never reached")
	}
	require.Equal(t, filepath.Clean(sessionDir), filepath.Dir(filepath.Clean(heldName)), "the held file must be a temporary file in the session folder")
	require.Equal(t, oldImage, savingReadFile(t, metaPath), "the old window image must stay active until its temporary replacement is confirmed")
	var activeMeta archiveBackendMeta
	require.NoError(t, json.Unmarshal(savingReadFile(t, metaPath), &activeMeta))
	require.Equal(t, 2, activeMeta.Count, "the active window image must remain the old valid image while the temporary file is held")

	close(hold.release)
	var res savingAppendResult
	select {
	case res = <-appendDone:
		require.NoError(t, res.err, "the strong append must finish after its temporary confirmation is released")
		require.Equal(t, 2, res.slot.Ordinal)
		require.Equal(t, "q1", res.slot.Message.Content)
	case <-time.After(savingGuard):
		t.Fatalf("the append did not finish after its temporary confirmation was released")
	}
	newImage := savingReadFile(t, metaPath)
	require.NotEqual(t, oldImage, newImage, "the confirmed replacement must become the active window image")
	var saved archiveBackendMeta
	require.NoError(t, json.Unmarshal(newImage, &saved))
	require.Equal(t, 3, saved.Count)
	savingRequireLive(t, res.view.Live,
		[]int{0, 1, 2},
		[]string{"user", "assistant", "user"},
		[]string{"q0", "a0", "q1"},
		[]ArchiveAddress{q0.Addr, a0.Addr, res.slot.Addr},
	)

	s = savingRestart(t, dir, s)
	reopened, err := s.WindowView(ctx, sid)
	require.NoError(t, err)
	require.Equal(t, 3, reopened.State.Count)
	savingRequireLive(t, reopened.Live,
		[]int{0, 1, 2},
		[]string{"user", "assistant", "user"},
		[]string{"q0", "a0", "q1"},
		[]ArchiveAddress{q0.Addr, a0.Addr, res.slot.Addr},
	)
	require.NoError(t, s.Close())
}
