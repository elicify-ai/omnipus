package browser

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Round 5 §15.10: explicit tab commands refer to a tab, not a selector
// aimed at whatever happens to be visible. Reading is likewise allowed.
func TestSharedUnseenTabStillAllowsExplicitTabCommandsAndReads(t *testing.T) {
	for _, tool := range []string{"browser_open_tab", "browser_switch_tab", "browser_close_tab", "browser_snapshot", "browser_screenshot", "browser_get_text", "browser_list_tabs"} {
		t.Run(tool, func(t *testing.T) {
			f := newSharedLookFixture(t)
			f.panelSwitch(t, f.bID, f.bURL)
			args := map[string]any{}
			var opened string
			switch tool {
			case "browser_open_tab":
				opened = a16PageServer(t).serveAt(t, "/explicit-open", sharedTypingPage)
				args["url"] = opened
			case "browser_switch_tab":
				args["tab_id"] = f.aID
			case "browser_close_tab":
				args["tab_id"] = f.bID
			case "browser_get_text":
				args["selector"] = "#clicks"
			}
			out := f.agent(t, tool, args)
			require.False(t, out.IsError, out.ForLLM)
			require.Nil(t, out.Deferred)
			m := f.w.mgr
			switch tool {
			case "browser_open_tab":
				assert.Equal(t, opened, sharedTargetAddress(t, f.w.personTabCtx(t)))
				assert.NotEmpty(t, decodeFirstJSON(t, out.ForLLM)["tab_id"])
			case "browser_switch_tab":
				assert.Equal(t, f.aURL, sharedTargetAddress(t, f.w.personTabCtx(t)))
			case "browser_close_tab":
				tabs, active, err := m.ListTabs(f.sid)
				require.NoError(t, err)
				require.Len(t, tabs, 1)
				assert.Equal(t, f.aID, tabs[active].ID)
			case "browser_snapshot":
				assert.Contains(t, out.ForLLM, `button "Start"`)
				assert.Equal(t, f.bURL, sharedTargetAddress(t, f.w.personTabCtx(t)))
			case "browser_screenshot":
				assert.Equal(t, f.bURL, decodeFirstJSON(t, out.ForLLM)["url"])
				require.NotEmpty(t, out.ArtifactTags)
			case "browser_get_text":
				assert.Equal(t, "0", decodeFirstJSON(t, out.ForLLM)["text"])
			case "browser_list_tabs":
				assert.Contains(t, out.ForLLM, f.aID)
				assert.Contains(t, out.ForLLM, f.bID)
			}
		})
	}
}

// Round 5 §15.13: a closed session is not an unseen tab. Navigating is
// still allowed to create its first new tab after earlier person input.
func TestSharedNavigateCanOpenATabAfterTheOldSessionIsGone(t *testing.T) {
	f := newSharedLookFixture(t)
	f.panelSwitch(t, f.bID, f.bURL)
	point := spotOn(t, f.b, "start").own
	f.w.personClickAt(t, point.X, point.Y)
	require.Equal(t, "1", sharedLookClicks(t, f.b))
	f.w.mgr.CloseSession(f.sid)
	require.False(t, f.w.mgr.sessionExists(f.sid), "no open tab remains in the old set")
	address := a16PageServer(t).serveAt(t, "/after-idle-close", sharedTypingPage)
	out := sharedSuccessfulResult(t, f.agent(t, "browser_navigate", map[string]any{"url": address}))
	assert.Equal(t, address, out["url"])
	assert.Equal(t, address, sharedTargetAddress(t, f.w.personTabCtx(t)))
}
