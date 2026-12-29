// live_idle_test.go: tests for idle sweeper and stand-down of live views nobody is watching (ADR-085 FR-026a/FR-029/FR-031a/FR-041/FR-047/FR-052).

package browser

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// --- moved from live.go tests 2026-09-15 ---

// A request goes to the asking chat even without a viewer attached (FR-048a; repair round 2 row 12).
func TestAskPerson_RaisesTheWaitingSurfaceNotice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mgr := newHandoverTestManager(t, true)
		ch := make(chan HandoverNotice, 2)
		SetHandoverNoticeSink(func(n HandoverNotice) error { ch <- n; return nil })
		defer SetHandoverNoticeSink(nil)

		const reason = "please sign in"
		askedAt := time.Now().UnixNano()
		require.NoError(t, mgr.Live().AskPerson(testTranscriptSessionID, "notice-turn", testSessionID, reason))
		synctest.Wait()

		require.Len(t, ch, 1, "one request must reach the notice sink exactly once")
		n := <-ch
		assert.Equal(t, reason, n.Reason, "the reason must reach the person's chat")
		assert.Equal(t, testTranscriptSessionID, n.ChatSessionID, "the notice must name the chat that asked")
		assert.Equal(t, askedAt, n.AskedAtUnixNano, "the notice must carry the request's timestamp")
	})
}

// The requesting chat is independent of which tab set the tool acts on.
func TestHandoverRoutesToTheRequestingChat(t *testing.T) {
	m := newHandoverTestManager(t, true)
	m.cfg.LiveViewEnabled = true
	notices := captureHandoverNotices(t)
	const asking = "asking-chat-not-the-tab-owner"
	ctx := tools.WithTranscriptSessionID(handoverTestCtx(t), asking)
	tool := &HandoverTool{res: newFixedResolver(m)}
	result := tool.Execute(ctx, map[string]any{"reason": "choose a date", "person_asked": true})
	require.False(t, result.IsError, "%s", result.ForLLM)
	require.Equal(t, asking, receiveHandoverNotice(t, notices).ChatSessionID)
}
