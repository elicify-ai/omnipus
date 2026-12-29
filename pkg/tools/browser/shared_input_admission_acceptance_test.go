package browser

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSharedPersonKeyDoesNotQueueBehindTabOperation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var keys []string
		lv := newNavigateTestLiveView(t, func(_ context.Context, _ time.Duration, actions ...tabAction) error {
			for _, action := range actions {
				if key, ok := commandParams[input.DispatchKeyEventParams](action); ok {
					keys = append(keys, key.Key)
				}
			}
			return nil
		})
		installInputTestPicture(t, lv)
		lv.mgr.cfg.TakeControlEnabled = true
		registry := lv.mgr.Live()
		registry.views[lv.sessionID] = lv
		lv.viewers["key-viewer"] = struct{}{}
		finish, err := lv.mgr.acquireLiveTabCommand(context.Background(), lv.sessionID)
		require.NoError(t, err)
		defer finish()

		// The tab operation is held throughout the check. The caller deadline
		// only bounds the fixture; the product assertion is delivery before release.
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		err = registry.InputContext(ctx, lv.sessionID, "key-viewer", LiveInput{Kind: "key_down", Key: "a", Code: "KeyA", KeyCode: 65})
		assert.NoError(t, err, "the person's key must not wait behind non-input tab work")
		assert.Equal(t, []string{"a"}, keys, "the key must reach the original target exactly once before the tab operation releases")
	})
}
