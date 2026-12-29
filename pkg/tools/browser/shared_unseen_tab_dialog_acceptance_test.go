package browser

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Round 5 §15.12: Chrome must not lose a dialog from the unseen tab on
// the first answer, but a dialog in the agent's previously seen tab works.
func TestSharedDialogAnswerDistinguishesSeenAndUnseenTabs(t *testing.T) {
	for _, frontDialog := range []bool{false, true} {
		name := "seen A while B is front"
		if frontDialog {
			name = "unseen B"
		}
		t.Run(name, func(t *testing.T) {
			f := newSharedLookFixture(t)
			f.panelSwitch(t, f.bID, f.bURL)
			tab, address := f.a, f.aURL
			if frontDialog {
				tab, address = f.b, f.bURL
			}
			const prompt = "round-five-confirmation"
			ctx, cancel := context.WithTimeout(tab, 8*time.Second)
			defer cancel()
			finished := make(chan error, 1)
			go func() {
				finished <- runTab(ctx, evaluateScript(`document.querySelector('#clicks').value = confirm('round-five-confirmation') ? 'accepted' : 'dismissed'`, nil))
			}()
			require.Eventually(t, func() bool {
				dialog := f.w.mgr.dialogOfTab(tab)
				return dialog != nil && dialog.Message == prompt
			}, 5*time.Second, 20*time.Millisecond, "Chrome really opened the dialog in the expected tab")
			answer := func() map[string]any {
				return sharedSuccessfulResult(t, f.agent(t, "browser_handle_dialog", map[string]any{"accept": false}))
			}
			if frontDialog {
				refused := f.agent(t, "browser_handle_dialog", map[string]any{"accept": false})
				requireSharedLookRefusal(t, "browser_handle_dialog", address, refused)
				still := f.w.mgr.dialogOfTab(tab)
				require.NotNil(t, still, "the first attempt did not dismiss the dialog")
				require.Equal(t, prompt, still.Message)
			}
			body := answer()
			require.Equal(t, false, body["accepted"])
			dialog, ok := body["dialog"].(map[string]any)
			require.True(t, ok, "the response must name the dialog that was actually answered")
			assert.Equal(t, address, dialog["url"])
			assert.Equal(t, prompt, dialog["message"])
			select {
			case err := <-finished:
				require.NoError(t, err)
			case <-ctx.Done():
				t.Fatal("the dialog answer did not unblock Chrome")
			}
			assert.Equal(t, "dismissed", sharedLookClicks(t, tab))
		})
	}
}
