package browser

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestSharedStopDuringPersonWaitDoesNotStartAction(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newTestManagerWithFakeTabs(t)
		sid := m.OperatorSessionID()
		seedSharedIdentityTabs(t, m, sid, "A", "B")
		m.personActed(sid, nil, "key_down")
		var requested atomic.Bool
		turn, cancel := context.WithCancel(testsBaseAgentCtx("stop-before-close"))
		defer cancel()
		ctx := WithStopRequested(turn, requested.Load)
		wantedID := testTabIDAt(m, sid, 1)
		done := make(chan *tools.ToolResult, 1)
		go func() {
			done <- (&CloseTabTool{res: newOperatorResolver(m)}).Execute(ctx, map[string]any{"tab_id": wantedID})
		}()
		synctest.Wait()
		select {
		case early := <-done:
			t.Fatalf("the close must wait after the person's key: %s", early.ForLLM)
		default:
		}
		// Stop arrives during the one-second quiet period, before cancellation
		// of the turn context. The close must not begin on either target.
		time.Sleep(100 * time.Millisecond)
		requested.Store(true)
		result := <-done
		require.NoError(t, turn.Err(), "the Stop flag, not turn-context cancellation, is under test")
		assert.Equal(t, []string{"A", "B"}, sharedTabTitles(t, m, sid), "the close must never affect either target after Stop")
		assert.True(t, result.IsError, "a stopped call cannot claim success: %s", result.ForLLM)
	})
}
