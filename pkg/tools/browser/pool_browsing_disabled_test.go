package browser

// pool_browsing_disabled_test.go — #1302: the pool's launch gate is the
// ONE place every Chrome start passes
// (BrowserPool.Acquire is the only constructor of a chromeInstance, and
// Register funnels into it). With tools.browser.enabled=false the gate is
// shut: a manager handed out before the switch-off, a lookup mid-flight, or
// the warm start cannot start a Chrome — not on the launch path and not by
// reusing an instance that is already running.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPool_BrowsingDisabled_GateShutsEveryPath(t *testing.T) {
	f := newPoolFixture(t)
	key := browserTestKey("gate-off-ws")

	// Off: Acquire refuses by name, with the same sentence every other
	// refusal uses.
	f.pool.SetBrowsingEnabled(false)
	_, err := f.pool.Acquire(context.Background(), key)
	require.ErrorIs(t, err, ErrBrowsingDisabled)
	require.EqualError(t, err,
		"the browser is switched off in the settings (tools.browser.enabled=false)")

	// Register reaches Chrome only through Acquire, so it refuses the same
	// way — this is the handed-out manager's path.
	m := newTestManagerWithFakeTabs(t)
	_, _, err = f.pool.Register(context.Background(), key, m)
	require.ErrorIs(t, err, ErrBrowsingDisabled,
		"a manager handed out before the switch-off must be refused at the pool gate")

	// On: the gate opens and a launch proceeds through the fixture's fake
	// launcher (no real Chrome anywhere).
	f.pool.SetBrowsingEnabled(true)
	inst, err := f.pool.Acquire(context.Background(), key)
	require.NoError(t, err)
	require.NotNil(t, inst)

	// Off again with the instance STILL LIVE: the reuse path refuses too —
	// off means off, and a running Chrome is not handed out behind the
	// switch.
	f.pool.SetBrowsingEnabled(false)
	_, err = f.pool.Acquire(context.Background(), key)
	require.ErrorIs(t, err, ErrBrowsingDisabled,
		"even an already-running instance must not be handed out while the family is off")
}
