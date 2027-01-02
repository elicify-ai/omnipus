package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// #2487: a refusal excludes the refused suffix, not an ordinary, confirmed
// live prefix. A prefix above the held-node cap uses the last published page.
func TestChatHistoryPage_QueuedConfirmedPrefixSurvivesRefusedSuffix(t *testing.T) {
	for _, tc := range []struct {
		name  string
		calls int
	}{{"ordinary_prefix", 0}, {"over_8_mib_prefix", 6000}} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t)
			sid, day := historyLiveChat(t, s)
			settleChatPages(t, s, sid)
			a, err := s.archiveStore(sid)
			require.NoError(t, err)
			owner := s.historyOwner(sid)
			owner.mu.Lock()
			defer owner.mu.Unlock()
			dir := historyIndexDir(s, sid)
			published := historyTree(t, dir)
			require.Contains(t, published, "checkpoint.json", "fixture: seed checkpoint was published")
			defer func() {
				require.Equal(t, published, historyTree(t, dir), "reader did not publish while the derived owner was locked")
			}()

			const facts, limit = 70, 40
			var wantIDs, wantBodies []string
			for i := 1; i <= facts; i++ {
				id, body := fmt.Sprintf("confirmed-%03d", i), fmt.Sprintf("confirmed body %03d", i)
				_, appendErr := s.AppendTranscriptAddressedContext(TurnWaitsLater, sid, TranscriptEntry{
					ID: id, Content: body, Role: "user", AgentID: "mia", ViewMembership: ViewMembershipChat,
					Timestamp: day.Add(time.Duration(i+1) * time.Second),
				})
				require.NoError(t, appendErr, "fixture: canonical confirmed prefix append %d", i)
				if i > facts-limit {
					wantIDs, wantBodies = append(wantIDs, id), append(wantBodies, body)
				}
			}
			if tc.calls != 0 {
				// Use the same input shape as the established oversized held-node
				// fixture, but fully confirm it before the refused suffix.
				_, appendErr := s.AppendTranscriptAddressedContext(TurnWaitsLater, sid, TranscriptEntry{
					ID: "confirmed-large-group", Type: EntryTypeToolCall, Role: "assistant", AgentID: "mia",
					ViewMembership: ViewMembershipChat, ToolCalls: historyHeldNodeCalls(tc.calls), Timestamp: day.Add(2 * time.Minute),
				})
				require.NoError(t, appendErr)
				wantIDs = []string{"seed-1", "seed-2"}
				wantBodies = []string{"saved seed line seed-1", "saved seed line seed-2"}
			}
			historyWaitSaved(t, s, sid)
			s.saver.mu.Lock()
			state := s.saver.chats[a]
			queued := state != nil && state.failure == nil && state.accepted == state.confirmed && state.page != nil && !state.pageBusy
			s.saver.mu.Unlock()
			require.True(t, queued, "fixture: all earlier appends confirmed and real page work queued")
			require.Equal(t, published, historyTree(t, dir), "fixture: only the seed page has been published")

			refusal := errors.New("test archive confirmation refusal")
			hit := historyCanonicalRefusal(t, s, sid, refusal)
			const refusedID, refusedBody = "refused-after-confirmed-queue", "refused suffix staged on disk"
			_, err = s.AppendTranscriptAddressed(sid, TranscriptEntry{
				ID: refusedID, Content: refusedBody, Role: "user", AgentID: "mia",
				ViewMembership: ViewMembershipChat, Timestamp: day.Add(3 * time.Minute),
			})
			historyRequireKnownRefusal(t, err, refusal, "the writer")
			select {
			case <-hit:
			default:
				t.Fatal("fixture: real canonical sync did not hit the refusal")
			}
			archive, err := os.ReadFile(filepath.Join(savingSessionDir(s, sid), archiveCurrentFile))
			require.NoError(t, err)
			require.Contains(t, string(archive), refusedBody, "fixture: refused bytes did reach the archive")

			ctx, cancel := context.WithTimeout(context.Background(), savingGuard)
			defer cancel()
			waits := 0
			ctx = WithChatHistoryReadPreparation(ctx, func(wait func() error) error {
				waits++
				return wait()
			}, func() {})
			page, err := s.ReadChatHistoryPage(ctx, sid, historyOptions(limit))
			historyRequireKnownRefusal(t, err, refusal, "the page reader")
			require.Zero(t, waits, "a known refusal does not put the reader behind publication")
			require.Equal(t, sid, page.SessionID)
			require.NotContains(t, historyIDs(page), refusedID, "unconfirmed refused row does not become saved history")
			require.Equal(t, wantIDs, historyIDs(page), "return the exact permitted prefix slice, not a stale or duplicated one")
			bodies := make([]string, 0, len(page.Entries))
			for _, r := range page.Entries {
				bodies = append(bodies, r.Entry.Content)
			}
			require.Equal(t, wantBodies, bodies)
		})
	}
}
