package session

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
)

func TestReopenLeavesUnmatchedToolResultsOutOfModelOrder(t *testing.T) {
	ctx := context.Background()
	const private = "row content must not appear in the repair log"

	t.Run("middle_preserves_order_history_and_next_ordinal", func(t *testing.T) {
		dir := t.TempDir()
		s := savingRestart(t, dir, nil)
		sid := savingNewChat(t, s)
		first := savingAppendModel(t, s, sid, userMsg("before"), ViewMembershipBoth)
		archive, err := s.archiveStore(sid)
		require.NoError(t, err)
		plantRecoveryOrphan(t, archive, "orphan-middle", "missing-assistant", "missing-call", private)
		last, err := archive.Append(savingPayloadRecord(t, "after", ViewMembershipBoth, asstMsg("after"), EntrySource{Kind: "agent"}, savingDay()))
		require.NoError(t, err)
		path := filepath.Join(archive.dir(), archiveCurrentFile)
		before := savingReadFile(t, path)
		logs := savingRound4CaptureLogs(t, slog.LevelInfo)

		s = savingRestart(t, dir, s)
		view, err := s.WindowView(ctx, sid)
		require.NoError(t, err, "the already-saved orphan must not refuse the open")
		savingRequireLive(t, view.Live, []int{0, 1}, []string{"user", "assistant"}, []string{"before", "after"}, []ArchiveAddress{first.Addr, last})
		require.Equal(t, []string{first.Addr.EntryID, last.EntryID}, historyIDs(historyRead(t, s, sid, historyOptions(20))), "release history leaves the private result out")
		require.Equal(t, before, savingReadFile(t, path), "opening either view must not alter any canonical bytes")
		requireOrphanRecoveryLog(t, logs, sid, "orphan-middle", 1, 1, private)

		historyArchiveDay(t, s, sid, first.Addr.PartitionKey) // Keep the append on the same day.
		next := savingAppendModel(t, s, sid, userMsg("next"), ViewMembershipBoth)
		require.Equal(t, 2, next.Ordinal, "only the two retained slots count toward the next ordinal")
		require.True(t, bytes.HasPrefix(savingReadFile(t, path), before), "the next save must preserve the recovery input byte-for-byte")
		s = savingRestart(t, dir, s)
		_, err = s.WindowView(ctx, sid)
		require.NoError(t, err)
		requireOrphanRecoveryLog(t, logs, sid, "orphan-middle", 1, 1, private) // No additional omission on this open.
	})

	t.Run("tail_is_idempotent", func(t *testing.T) {
		dir := t.TempDir()
		s := savingRestart(t, dir, nil)
		sid := savingNewChat(t, s)
		first := savingAppendModel(t, s, sid, userMsg("retained"), ViewMembershipBoth)
		archive, err := s.archiveStore(sid)
		require.NoError(t, err)
		plantRecoveryOrphan(t, archive, "orphan-last", "missing-assistant", "missing-call", private)
		path := filepath.Join(archive.dir(), archiveCurrentFile)
		before, orderBefore := savingReadFile(t, path), savingReadFile(t, archive.ordinalRowsPath())
		logs := savingRound4CaptureLogs(t, slog.LevelInfo)
		for attempt := 1; attempt <= 2; attempt++ {
			s = savingRestart(t, dir, s)
			view, err := s.WindowView(ctx, sid)
			require.NoError(t, err)
			savingRequireLive(t, view.Live, []int{0}, []string{"user"}, []string{"retained"}, []ArchiveAddress{first.Addr})
			require.Equal(t, before, savingReadFile(t, path))
			require.Equal(t, orderBefore, savingReadFile(t, archive.ordinalRowsPath()), "no new row on either open")
			requireOrphanRecoveryLog(t, logs, sid, "orphan-last", 1, attempt, private)
		}
	})

	t.Run("wrong_call_and_missing_reference_are_omitted", func(t *testing.T) {
		dir := t.TempDir()
		s := savingRestart(t, dir, nil)
		sid := savingNewChat(t, s)
		issuer := savingAppendModel(t, s, sid, providers.Message{Role: "assistant", Content: "issuer",
			ToolCalls: []providers.ToolCall{{ID: "actual-call", Name: "read"}}}, ViewMembershipBoth)
		archive, err := s.archiveStore(sid)
		require.NoError(t, err)
		plantRecoveryOrphan(t, archive, "wrong-call", issuer.Addr.EntryID, "different-call", private)
		_, err = archive.Append(recoveryOrphanRef("missing-ref", issuer.Addr.PartitionKey, issuer.Addr.ByteOffset))
		require.NoError(t, err)
		notNamed := savingPayloadRecord(t, "no-issuer", ViewMembershipModel,
			providers.Message{Role: "tool", ToolCallID: "unnamed-issuer-call", Content: private}, EntrySource{Kind: "tool"}, savingDay())
		raw, err := json.Marshal(notNamed)
		require.NoError(t, err)
		plantInvalidRecoveryLine(t, archive, notNamed.ID, raw)
		plantInvalidRecoveryLine(t, archive, "wrong-type", []byte(`{"id":"wrong-type","view_membership":"model","model_message":{"role":"assistant"},"agent_id":42}`))
		path := filepath.Join(archive.dir(), archiveCurrentFile)
		before := savingReadFile(t, path)
		logs := savingRound4CaptureLogs(t, slog.LevelInfo)

		s = savingRestart(t, dir, s)
		view, err := s.WindowView(ctx, sid)
		require.NoError(t, err)
		savingRequireLive(t, view.Live, []int{0}, []string{"assistant"}, []string{"issuer"}, []ArchiveAddress{issuer.Addr})
		require.Equal(t, before, savingReadFile(t, path))
		requireOrphanRecoveryLog(t, logs, sid, "wrong-call", 4, 1, private)
	})

	t.Run("expired_issuer_does_not_get_a_new_result", func(t *testing.T) {
		dir := t.TempDir()
		s := savingRestart(t, dir, nil)
		sid := savingNewChat(t, s)
		archive, err := s.archiveStore(sid)
		require.NoError(t, err)
		// Simulate the ordinal left behind after the issuer's day was swept.
		issuer := savingPlantRow(t, archive, ordinalRow{Role: "assistant", CallIDs: []string{"expired-call"},
			Slot: ArchiveAddress{EntryID: "expired-issuer", PartitionKey: "2026-02-02"}})
		kept, _, err := archive.AppendIndexed(savingPayloadRecord(t, "still-here", ViewMembershipBoth, userMsg("kept"), EntrySource{Kind: "user"}, savingDay()))
		require.NoError(t, err)
		plantRecoveryOrphan(t, archive, "expired-result", issuer.Slot.EntryID, "expired-call", private)
		path := filepath.Join(archive.dir(), archiveCurrentFile)
		before := savingReadFile(t, path)
		logs := savingRound4CaptureLogs(t, slog.LevelInfo)

		s = savingRestart(t, dir, s)
		archive, err = s.openArchiveForUse(sid)
		require.NoError(t, err)
		rows, err := archive.readOrdinalRows(0, 3)
		require.NoError(t, err)
		require.Len(t, rows, 2, "no new ordinal for the result of an expired assistant")
		require.Equal(t, issuer, rows[0], "do not renumber the expired prefix")
		require.Equal(t, kept, rows[1].Slot)
		require.Equal(t, before, savingReadFile(t, path))
		requireOrphanRecoveryLog(t, logs, sid, "expired-result", 1, 1, private)
	})

	t.Run("addressed_read_error_refuses_open", func(t *testing.T) {
		dir := t.TempDir()
		s := savingRestart(t, dir, nil)
		sid := savingNewChat(t, s)
		savingAppendModel(t, s, sid, userMsg("kept"), ViewMembershipBoth)
		archive, err := s.archiveStore(sid)
		require.NoError(t, err)
		// An earlier addressed source exists but is a directory. Its legacy key
		// isn't a dated partition the initial inventory will inspect.
		const brokenKey = "0000-broken-source"
		broken := filepath.Join(archive.dir(), brokenKey+".jsonl")
		require.NoError(t, os.Mkdir(broken, 0o700))
		_, err = archive.Append(recoveryOrphanRef("unreadable-ref", brokenKey, 0))
		require.NoError(t, err)
		path := filepath.Join(archive.dir(), archiveCurrentFile)
		before, orderBefore := savingReadFile(t, path), savingReadFile(t, archive.ordinalRowsPath())

		s = savingRestart(t, dir, s)
		_, err = s.WindowView(ctx, sid)
		var readErr *os.PathError
		require.ErrorAs(t, err, &readErr, "a filesystem error must refuse the open")
		require.Equal(t, broken, readErr.Path)
		require.Equal(t, "read", readErr.Op)
		require.Equal(t, before, savingReadFile(t, path))
		require.Equal(t, orderBefore, savingReadFile(t, archive.ordinalRowsPath()))
	})

	t.Run("new_orphan_save_is_refused", func(t *testing.T) {
		s := savingRestart(t, t.TempDir(), nil)
		sid := savingNewChat(t, s)
		seed := savingAppendModel(t, s, sid, userMsg("kept"), ViewMembershipBoth)
		archive, err := s.archiveStore(sid)
		require.NoError(t, err)
		path := filepath.Join(archive.dir(), archiveCurrentFile)
		before := savingReadFile(t, path)
		missing := seed.Addr
		missing.EntryID = "no-such-assistant"
		_, _, err = s.AppendModelMessage(ctx, sid, ModelAppend{
			Message:        providers.Message{Role: "tool", ToolCallID: "missing-call", Content: private},
			ViewMembership: ViewMembershipModel, Source: EntrySource{Kind: "tool"}, ToolResultFor: &missing, AgentID: "mia",
		})
		require.ErrorContains(t, err, "resolve issuing assistant")
		require.ErrorContains(t, err, `not "no-such-assistant"`)
		require.Equal(t, before, savingReadFile(t, path))
		require.Equal(t, 1, savingOrdinalCount(t, archive))
	})
}

func plantRecoveryOrphan(t *testing.T, archive *ArchiveDayStore, id, issuer, call, content string) {
	t.Helper()
	rec := savingPayloadRecord(t, id, ViewMembershipModel, providers.Message{Role: "tool", ToolCallID: call, Content: content}, EntrySource{Kind: "tool"}, savingDay())
	rec.Role, rec.Content = "", "" // Model-only, as saved by the runtime.
	rec.ToolResultFor = &ToolResultFor{AssistantEntryID: issuer, ToolCallID: call}
	_, err := archive.Append(rec) // Canonical data only; no order row was published.
	require.NoError(t, err)
}

func plantInvalidRecoveryLine(t *testing.T, archive *ArchiveDayStore, id string, raw []byte) {
	t.Helper()
	archive.mu.Lock()
	_, err := archive.appendLineLocked(id, raw, nil)
	archive.mu.Unlock()
	require.NoError(t, err)
}

func recoveryOrphanRef(id, day string, offset int64) ArchiveRecord {
	return ArchiveRecord{
		TranscriptEntry: TranscriptEntry{ID: id, Type: EntryTypeModelRef, ViewMembership: ViewMembershipModel, Timestamp: savingDay(), AgentID: "mia"},
		ModelRef:        &ModelRef{EntryID: "missing-source", PartitionKey: day, ByteOffset: offset},
	}
}

func requireOrphanRecoveryLog(t *testing.T, log *savingRound4LogBuffer, sessionID, firstID string, count, opens int, private string) {
	t.Helper()
	require.NotContains(t, log.text(), private)
	var omissions []map[string]any
	for _, event := range savingRound4DecodeLogs(t, log) {
		if _, ok := event["rows_omitted"]; ok {
			omissions = append(omissions, event)
		}
	}
	require.Len(t, omissions, opens, "one omission log per affected open")
	for _, event := range omissions {
		require.Equal(t, sessionID, event["session_id"])
		require.Equal(t, firstID, event["first_record_id"])
		require.Equal(t, json.Number(strconv.Itoa(count)), event["rows_omitted"])
	}
}
