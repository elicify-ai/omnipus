package browser

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Round 4 row 5: a pending action must not hold the lease while it waits for
// the person, but it must take the lease when it actually starts.
func TestSharedAgentClaimsTheLeaseOnlyAfterThePersonPause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := leaseTestManager(t)
		owner := TabOwnerWorkspace()
		sid := sessionKey(testKey, owner)
		m.personActed(sid, nil, "key_down")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		type admission struct {
			refused *tools.ToolResult
			release func()
		}
		done := make(chan admission, 1)
		go func() {
			refused, release := leaseWrite(ctx, m, testKey, owner, "first-agent", "browser_click")
			done <- admission{refused: refused, release: release}
		}()
		synctest.Wait()
		select {
		case early := <-done:
			early.release()
			t.Fatal("the agent started before the person's quiet interval")
		default:
		}
		assert.False(t, m.writeLeases().isHeld(sid), "an agent still waiting for the person must not hold the driver's lease")
		// The second agent's own call deadline falls after the lease budget
		// but before the person's quiet interval ends. An early lease claim
		// would incorrectly produce a busy reply instead of waiting.
		at := time.Now()
		other, stopOther := context.WithTimeout(context.Background(), 4*m.cfg.LeaseWait)
		defer stopOther()
		refused, finish := leaseWrite(other, m, testKey, owner, "second-agent", "browser_click")
		defer finish()
		require.NotNil(t, refused, "the second call was stopped before the person finished")
		assert.Nil(t, refused.Deferred, "a second agent must not be told that the first is driving while both only wait")
		assert.ErrorIs(t, other.Err(), context.DeadlineExceeded, "it waited for the person rather than a lease owned by the waiting agent")
		assert.Equal(t, at.Add(4*m.cfg.LeaseWait), time.Now())
		started := <-done
		defer started.release()
		require.Nil(t, started.refused, "the released pause must let the first agent act")
		assert.True(t, m.writeLeases().isHeld(sid), "an agent actually acting must exclude the second agent")
	})
}
