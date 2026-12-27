package session

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// T-46 (S-37, FR-40, ADR D6): an accounting-only line is still physically in
// the archive. It cannot consume a visible group or steal a cancellation mark.
func TestImage2310StoredAccountingEntryDoesNotAffectTranscript(t *testing.T) {
	for _, tc := range []struct {
		name         string
		middle       *TranscriptEntry
		visible      []string
		cancelled    string
		messageCount int
		archiveCount int64
	}{
		{"ordinary entry control", &TranscriptEntry{ID: "middle", Type: EntryTypeMessage, Role: "assistant", Content: "another partial answer"}, []string{"question", "partial", "middle", "stop"}, "middle", 3, 4},
		{"no accounting entry", nil, []string{"question", "partial", "stop"}, "partial", 2, 3},
		// Use assistant-shaped accounting deliberately: the type, not a
		// missing role, must keep it from becoming the nearest Stop target.
		{"with accounting entry", &TranscriptEntry{ID: "picture-accounting", Type: "image_call", Role: "assistant", ProviderID: "openrouter", ModelID: "image-model", PromptTokens: 10, CompletionTokens: 20, Tokens: 30}, []string{"question", "partial", "stop"}, "partial", 2, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := NewUnifiedStore(t.TempDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, store.Close()) })
			chat, err := store.NewSession(SessionTypeChat, "webchat", "mia")
			require.NoError(t, err)
			appendEntry := func(entry TranscriptEntry) {
				entry.AgentID = "mia"
				entry.TurnID = "turn-one"
				require.NoError(t, store.AppendTranscriptStrict(chat.ID, entry), "fixture: durable append of %s", entry.ID)
			}
			appendEntry(TranscriptEntry{ID: "question", Type: EntryTypeMessage, Role: "user", Content: "Make a picture"})
			appendEntry(TranscriptEntry{ID: "partial", Type: EntryTypeMessage, Role: "assistant", Content: "I made"})
			if tc.middle != nil {
				appendEntry(*tc.middle)
			}
			appendEntry(TranscriptEntry{ID: "stop", Type: EntryTypeTurnCancelled, CancelMethod: "graceful"})

			transcript, err := store.ReadTranscript(chat.ID)
			require.NoError(t, err)
			assert.Equal(t, tc.visible, historyEntryIDs(transcript), "FR-40: exact transcript order, with no private accounting entry")
			var targets []string
			for _, e := range transcript {
				if e.Truncated {
					targets = append(targets, e.ID)
					assert.Equal(t, "cancelled", e.TruncationReason, "FR-40: cancel reason for %s", e.ID)
				}
			}
			assert.Equal(t, []string{tc.cancelled}, targets, "FR-40: Stop marks the last real answer, not accounting")
			loaded, err := store.GetMeta(chat.ID)
			require.NoError(t, err)
			assert.EqualValues(t, tc.messageCount, loaded.Stats.MessageCount, "S-37: image accounting cannot add a message")

			checkPage := func(t *testing.T) {
				t.Helper()
				page := historyRead(t, store, chat.ID, historyOptions(20))
				assert.Equal(t, tc.visible, historyIDs(page), "FR-40: only the visible archive groups appear in the page")
				var marks []string
				for _, group := range page.Entries {
					if group.Entry.Truncated {
						marks = append(marks, group.Entry.ID)
						assert.Equal(t, "cancelled", group.Entry.TruncationReason)
					}
				}
				assert.Equal(t, []string{tc.cancelled}, marks, "FR-40: paged history preserves the real cancel target")
			}
			t.Run("running", checkPage)
			ctx := context.Background()
			dir := filepath.Join(store.BaseDir(), chat.ID)
			// Preserve the running fixture index aside after the reader exits;
			// otherwise the builder can return unchanged and Publish is a no-op.
			require.NoError(t, os.Rename(filepath.Join(dir, ChatHistoryIndexDirectory), filepath.Join(t.TempDir(), "running-index")))
			build, err := PrepareChatHistoryIndex(ctx, dir, ChatHistoryIndexBuildOptions{})
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, build.Close()) })
			summary := build.Summary()
			require.Equal(t, "create", summary.Action, "fixture: rebuild must publish a fresh index")
			require.Equal(t, tc.archiveCount, summary.ArchiveRecordCount, "fixture: the rebuild really read every written line")
			assert.EqualValues(t, len(tc.visible), summary.SourceGroupCount, "FR-40: accounting cannot count as a rebuilt source group")
			require.NoError(t, build.Publish(ctx))
			t.Run("rebuilt", checkPage)
		})
	}
}
