package session

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// T-46 / FR-40: drive the real readers from a stored image_call, without
// relying on the image recorder. An ordinary inserted row is the positive
// control for both the page boundary and the target of cancellation.
func TestLaneB22310ImageCallDoesNotChangeHistoryOrCancelTarget(t *testing.T) {
	for _, tc := range []struct {
		name          string
		insertType    EntryType
		latest, older []string
		visible       []string
		truncated     string
	}{
		{"no_insertion", "", []string{"assistant-before", "after"}, []string{"before"},
			[]string{"before", "assistant-before", "after"}, "assistant-before"},
		{"image_call", "image_call", []string{"assistant-before", "after"}, []string{"before"},
			[]string{"before", "assistant-before", "after"}, "assistant-before"},
		{"ordinary_control", EntryTypeMessage, []string{"inserted", "after"}, []string{"before", "assistant-before"},
			[]string{"before", "assistant-before", "inserted", "after"}, "inserted"},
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
			appendRow(TranscriptEntry{ID: "assistant-before", Role: "assistant", TurnID: "turn", Content: "ordinary answer"})
			if tc.insertType != "" {
				row := TranscriptEntry{ID: "inserted", Type: tc.insertType, Role: "assistant", TurnID: "turn"}
				if tc.insertType == EntryTypeMessage {
					row.Content = "ordinary control row"
				} else {
					// Role and turn make this a potential cancel target unless
					// image_call is hidden as a type, not merely as empty text.
					row.ProviderID, row.Model, row.Tokens = "openrouter", "picture-history", 25
				}
				appendRow(row)
			}
			appendRow(TranscriptEntry{ID: "after", Role: "user", TurnID: "next-turn", Content: "hello again"})
			if tc.insertType == EntryType("image_call") {
				rows := imageCallDiskRows(t, s.BaseDir(), m.ID)
				require.Len(t, rows, 4)
				require.Equal(t, EntryType("image_call"), rows[2].Type, "hidden row must be present in the real canonical file")
			}
			assertProjection := func(reader *UnifiedStore) {
				entries, readErr := reader.ReadTranscript(m.ID)
				require.NoError(t, readErr)
				require.Equal(t, tc.visible, historyEntryIDs(entries))
				meta, metaErr := reader.GetMeta(m.ID)
				require.NoError(t, metaErr)
				require.Equal(t, len(tc.visible), meta.Stats.MessageCount)
				opts := historyOptions(2)
				opts.MinRows = 1
				latest := historyRead(t, reader, m.ID, opts)
				require.Equal(t, tc.latest, historyIDs(latest))
				require.True(t, latest.HasEarlier)
				require.NotEmpty(t, latest.NextBefore)
				opts.Before = latest.NextBefore
				previous := historyRead(t, reader, m.ID, opts)
				require.Equal(t, tc.older, historyIDs(previous))
				require.False(t, previous.HasEarlier)
			}
			assertProjection(s)

			// Rebuild from a distinct copy containing canonical files only;
			// no files are removed from the live store or the test fixture.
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
