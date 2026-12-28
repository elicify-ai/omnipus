package browser

// click_new_tab_unknown_test.go: a click whose look for a new tab fails. The
// result says so: an agent that hears plain success could repeat a click that has
// already opened a window.
//
// Written together with the code.

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

func TestClick_NewTabUnknown_TheResultSaysSo(t *testing.T) {
	const html = `<!doctype html><button id="plain" onclick="window.open('/popup')">plain</button>
<button id="dialog" onclick="window.open('/popup');alert('opened')">dialog</button>`
	for _, button := range []string{"plain", "dialog"} {
		for _, listed := range []bool{true, false} {
			name := button + ", tabs listed"
			if !listed {
				name = button + ", tabs not listed"
			}
			t.Run(name, func(t *testing.T) {
				registry, mgr := parityRegistry(t)
				mgr.memoryPressureFn = func(int) (bool, bool) { return false, true }
				pages := a16PageServer(t)
				pages.serveAt(t, "/popup", "<!doctype html><title>popup</title>popup")
				parityNavigate(t, registry, pages.serveAt(t, "/opens", html))
				_, tab := onlyTab(t, mgr)
				if !listed {
					mgr.mu.Lock()
					mgr.listTargets = func(context.Context) ([]*target.Info, error) {
						return nil, errors.New("the browser didn't answer in time")
					}
					mgr.mu.Unlock()
				}

				res := parityExec(t, registry, "browser_click", map[string]any{"selector": "#" + button})

				require.False(t, res.IsError, "the click itself is done; got: %s", res.ForLLM)
				require.Eventually(t, func() bool {
					ctx, cancel := context.WithTimeout(tab, 5*time.Second)
					defer cancel()
					infos, err := chromedp.Targets(ctx)
					// Behind the dialog the new window has no address yet.
					return err == nil && slices.ContainsFunc(infos, func(info *target.Info) bool {
						return info.OpenerID != ""
					})
				}, 10*time.Second, 50*time.Millisecond, "the click has opened a window")
				out := decodeJSON(t, res.ForLLM)
				require.Equal(t, button == "dialog", out["dialog"] != nil, "the dialog is named when there is one; got: %s", res.ForLLM)
				note, _ := out["note"].(string)
				if listed {
					require.Equal(t, true, out["opened_new_tab"], "the new tab is named; got: %s", res.ForLLM)
					require.NotContains(t, note, "isn't known")
					return
				}
				require.Contains(t, note, "It isn't known whether this click opened a new tab", "got: %s", res.ForLLM)
				require.Contains(t, note, "browser_list_tabs before you repeat the click", "got: %s", res.ForLLM)
			})
		}
	}
}

// The note doesn't replace what the result already says about a tab.
func TestClick_NewTabUnknown_KeepsTheEarlierNote(t *testing.T) {
	result := map[string]any{"note": "opened and switched to new tab 1: /popup"}
	noteNewTabUnknown(result, errors.New("the session changed"))
	require.Equal(t, "opened and switched to new tab 1: /popup It isn't known whether this click opened a new tab: "+
		"looking for it failed. Call browser_list_tabs before you repeat the click.", result["note"])
}
