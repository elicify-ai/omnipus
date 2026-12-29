package browser

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestSharedHandoverNotifiesOncePerReasonInEachTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		notices := captureHandoverNotices(t)
		m := newHandoverTestManager(t, true)
		m.cfg.LiveViewEnabled = true
		tool := &HandoverTool{res: newFixedResolver(m)}
		ctx := handoverTestCtx(t)
		const first, second = "choose a date", "confirm the location"
		var got []string
		ask := func(turn, reason string) {
			t.Helper()
			result := tool.Execute(tools.WithTurnID(ctx, turn), map[string]any{"reason": reason, "person_asked": true})
			require.False(t, result.IsError, "the request did not reach handover: %s", result.ForLLM)
			require.False(t, result.ParksTurn)
			synctest.Wait() // Also observes delivery on versions with an asynchronous sink.
			for {
				select {
				case notice := <-notices:
					assert.Equal(t, testTranscriptSessionID, notice.ChatSessionID)
					got = append(got, notice.Reason)
				default:
					return
				}
			}
		}
		ask("turn-1", first)
		require.Equal(t, []string{first}, got, "the sink must receive the first request")
		ask("turn-1", first)
		assert.Equal(t, []string{first}, got, "an immediate repeat must not notify")
		ask("turn-1", second)
		assert.Equal(t, []string{first, second}, got, "a different reason must notify in the same turn")
		ask("turn-1", first)
		assert.Equal(t, []string{first, second}, got, "an interleaved repeat is still a duplicate in this turn")
		ask("turn-2", first)
		assert.Equal(t, []string{first, second, first}, got, "the same reason must notify again in a new turn")
	})
}

func TestSharedHandoverRefusesWithLiveViewOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		notices := captureHandoverNotices(t)
		m := newHandoverTestManager(t, true)
		m.cfg.LiveViewEnabled = false
		tool := &HandoverTool{res: newFixedResolver(m)}
		args := map[string]any{"reason": "choose a date", "person_asked": true}
		result := tool.Execute(tools.WithTurnID(handoverTestCtx(t), "view-off"), args)
		synctest.Wait()
		assert.True(t, result.IsError, "handover without a live view cannot reach the person: %s", result.ForLLM)
		assert.Contains(t, result.ForLLM, "the live view is off", "the agent must be told why the notice was refused")
		assert.Empty(t, notices, "refusing the request must not tell the person to use an unavailable surface")

		m.cfg.LiveViewEnabled = true
		allowed := tool.Execute(tools.WithTurnID(handoverTestCtx(t), "view-on"), args)
		require.False(t, allowed.IsError, "the same request must work with the live view enabled: %s", allowed.ForLLM)
		synctest.Wait()
		require.NotEmpty(t, notices, "the enabled path must reach the sink")
		assert.Equal(t, "choose a date", (<-notices).Reason)
	})
}
