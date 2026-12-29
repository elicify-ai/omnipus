package session

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// T-46 / FR-40: drive the real readers from a stored image_call, without
// relying on the image recorder. An ordinary inserted row is the positive
// control for both the page boundary and the target of cancellation.
func TestLaneB22310ImageCallDoesNotChangeHistoryOrCancelTarget(t *testing.T) {
	const pageSize = 20 // Smallest supported history page.
	olderIDs := make([]string, pageSize)
	olderIDs[0] = "before"
	for i := 1; i < pageSize-1; i++ {
		olderIDs[i] = fmt.Sprintf("older-%02d", i)
	}
	olderIDs[pageSize-1] = "assistant-before"
	latestIDs := make([]string, pageSize)
	latestIDs[0] = "after"
	for i := 1; i < pageSize; i++ {
		latestIDs[i] = fmt.Sprintf("later-%02d", i)
	}
	for _, tc := range []struct {
		name       string
		insertType EntryType
		truncated  string
	}{
		{"no_insertion", "", "assistant-before"},
		{"image_call", EntryTypeImageCall, "assistant-before"},
		{"ordinary_control", EntryTypeMessage, "inserted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t)
			m, err := s.NewSession(SessionTypeChat, "webchat", "mia")
			require.NoError(t, err)
			day := time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
			setArchiveDay(s, &day)
			appendRow := func(entry TranscriptEntry) {
				entry.AgentID = "mia"
				entry.Timestamp = day
				_, appendErr := s.AppendTranscriptAddressed(m.ID, entry)
				require.NoError(t, appendErr, "fixture row %s", entry.ID)
			}
			appendRow(TranscriptEntry{ID: "before", Role: "user", TurnID: "turn", Content: "show a picture"})
			for _, id := range olderIDs[1 : pageSize-1] {
				appendRow(TranscriptEntry{ID: id, Role: "user", Content: "earlier history row"})
			}
			appendRow(TranscriptEntry{ID: "assistant-before", Role: "assistant", TurnID: "turn", Content: "ordinary answer"})
			if tc.insertType != "" {
				row := TranscriptEntry{ID: "inserted", Type: tc.insertType, Role: "assistant", TurnID: "turn"}
				if tc.insertType == EntryTypeMessage {
					row.Content = "ordinary control row"
				} else {
					// Role and turn make this a potential cancel target unless
					// image_call is hidden as a type, not merely as empty text.
					row.ProviderID, row.ModelID, row.Tokens = "openrouter", "picture-history", 25
				}
				appendRow(row)
			}
			appendRow(TranscriptEntry{ID: "after", Role: "user", TurnID: "next-turn", Content: "hello again"})
			for _, id := range latestIDs[1:] {
				appendRow(TranscriptEntry{ID: id, Role: "user", Content: "later history row"})
			}
			if tc.insertType == EntryTypeImageCall {
				rows := imageCallDiskRows(t, s.BaseDir(), m.ID)
				require.Len(t, rows, 2*pageSize+1)
				require.Equal(t, EntryTypeImageCall, rows[pageSize].Type, "hidden row sits at the real archive page border")
				require.Equal(t, []string{"assistant-before", "inserted", "after"},
					[]string{rows[pageSize-1].ID, rows[pageSize].ID, rows[pageSize+1].ID})
			}
			ordinary := tc.insertType == EntryTypeMessage
			wantVisible, wantOlder := slices.Concat(olderIDs, latestIDs), olderIDs
			if ordinary {
				// An ordinary middle row fills the preceding page and pushes its oldest row to a third page.
				wantVisible = slices.Concat(olderIDs, []string{"inserted"}, latestIDs)
				wantOlder = slices.Concat(olderIDs[1:], []string{"inserted"})
			}
			assertProjection := func(reader *UnifiedStore) {
				entries, readErr := reader.ReadTranscript(m.ID)
				require.NoError(t, readErr)
				require.Equal(t, wantVisible, historyEntryIDs(entries))
				meta, metaErr := reader.GetMeta(m.ID)
				require.NoError(t, metaErr)
				require.Equal(t, len(wantVisible), meta.Stats.MessageCount)
				opts := historyOptions(pageSize)
				latest := historyRead(t, reader, m.ID, opts)
				require.Equal(t, latestIDs, historyIDs(latest))
				require.True(t, latest.HasEarlier)
				require.NotEmpty(t, latest.NextBefore)
				opts.Before = latest.NextBefore
				previous := historyRead(t, reader, m.ID, opts)
				require.Equal(t, wantOlder, historyIDs(previous))
				require.Equal(t, ordinary, previous.HasEarlier)
				if ordinary {
					require.NotEmpty(t, previous.NextBefore)
					opts.Before = previous.NextBefore
					oldest := historyRead(t, reader, m.ID, opts)
					require.Equal(t, []string{"before"}, historyIDs(oldest))
					require.False(t, oldest.HasEarlier)
				}
			}
			assertProjection(s)

			// Rebuild from canonical files with the current message count on disk,
			// independent of when the background stats flusher runs.
			require.NoError(t, s.FlushSessionStats(m.ID))
			copyRoot := t.TempDir()
			copyDir := filepath.Join(copyRoot, m.ID)
			require.NoError(t, os.Mkdir(copyDir, 0700))
			for name, data := range canonicalFileBytes(t, filepath.Join(s.BaseDir(), m.ID)) {
				path := filepath.Join(copyDir, name)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
				require.NoError(t, os.WriteFile(path, []byte(data), 0600))
			}
			build, err := PrepareChatHistoryIndex(t.Context(), copyDir, ChatHistoryIndexBuildOptions{})
			require.NoError(t, err)
			require.Equal(t, "create", build.Summary().Action)
			require.NoError(t, build.Publish(t.Context()))
			require.NoError(t, build.Close())
			reopened, err := NewUnifiedStore(copyRoot)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, reopened.Close()) })
			assertProjection(reopened)
			for _, reader := range []*UnifiedStore{s, reopened} {
				require.NoError(t, reader.AppendTranscript(m.ID, TranscriptEntry{ID: "cancel", Type: EntryTypeTurnCancelled,
					AgentID: "mia", TurnID: "turn", CancelMethod: "graceful", Timestamp: day}))
				entries, readErr := reader.ReadTranscript(m.ID)
				require.NoError(t, readErr)
				var truncated []string
				for _, e := range entries {
					if e.Truncated {
						truncated = append(truncated, e.ID)
						require.Equal(t, "cancelled", e.TruncationReason)
					}
				}
				require.Equal(t, []string{tc.truncated}, truncated, "an image_call must never displace the ordinary assistant's cancel mark")
			}
		})
	}
}
