package gateway

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/session"
)

// T-46 (S-37 / FR-40): look at real gateway pages on either side of a full
// 20-entry page boundary, in the running index and after a published rebuild.
func TestImage2310AccountingDoesNotMoveGatewayHistoryPageBorder(t *testing.T) {
	for _, tc := range []struct {
		name     string
		insert   *session.TranscriptEntry
		wantLeft []string
		leftMore bool
	}{
		{"ordinary entry control", &session.TranscriptEntry{ID: "extra-message", Type: session.EntryTypeMessage, Role: "user", Content: "visible on the older page"}, append(pagingWantIDs("left", 2, 20), "extra-message"), true},
		{"no accounting entry", nil, pagingWantIDs("left", 1, 20), false},
		{"with accounting entry", &session.TranscriptEntry{ID: "image-accounting", Type: "image_call", ProviderID: "openrouter", ModelID: "image-model", PromptTokens: 10, CompletionTokens: 20, Tokens: 30}, pagingWantIDs("left", 1, 20), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api, cleanup := newTestRestAPI(t)
			defer cleanup()
			sid := createTestSession(t, api)
			store := api.agentLoop.GetSessionStore()
			pagingSeed(t, store, sid, "left", 20)
			if tc.insert != nil {
				entry := *tc.insert
				entry.AgentID = "mia"
				require.NoError(t, store.AppendTranscriptStrict(sid, entry), "fixture: persist intervening line")
			}
			pagingSeed(t, store, sid, "right", 20)
			wantRight := pagingWantIDs("right", 1, 20)
			checkPages := func(t *testing.T) {
				t.Helper()
				latest := pagingRead(t, api, sid, "limit=20")
				assert.Equal(t, wantRight, pagingIDs(latest), "newest page: exact neighbour sequence")
				assert.True(t, latest.HasEarlier)
				assert.False(t, latest.HasLater)
				require.NotNil(t, latest.NextBefore, "the older page must be reachable")
				older := pagingRead(t, api, sid, "limit=20&before="+*latest.NextBefore)
				assert.Equal(t, tc.wantLeft, pagingIDs(older), "older page: the private line must not consume a page slot")
				assert.Equal(t, tc.leftMore, older.HasEarlier, "only the added ordinary message creates one more older page")
				assert.Equal(t, 20, older.PageInfo.SourceGroupCount, "all 20 slots must be real conversations")
				require.NotNil(t, older.NextAfter, "the newer page must be reachable from the older page")
				newer := pagingRead(t, api, sid, "limit=20&after="+*older.NextAfter)
				assert.Equal(t, wantRight, pagingIDs(newer), "round-trip across the page border stays exclusive")
			}
			t.Run("running", checkPages)
			ctx := context.Background()
			dir := filepath.Join(store.BaseDir(), sid)
			// Preserve the running fixture index aside so the builder must
			// publish from the archive and cannot reuse the previous index.
			require.NoError(t, os.Rename(filepath.Join(dir, session.ChatHistoryIndexDirectory), filepath.Join(t.TempDir(), "running-index")))
			build, err := session.PrepareChatHistoryIndex(ctx, dir, session.ChatHistoryIndexBuildOptions{})
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, build.Close()) })
			require.Equal(t, "create", build.Summary().Action, "fixture: rebuild must publish a fresh index")
			require.NoError(t, build.Publish(ctx), "rebuild the derived index from the stored archive")
			t.Run("rebuilt", checkPages)
		})
	}
}
