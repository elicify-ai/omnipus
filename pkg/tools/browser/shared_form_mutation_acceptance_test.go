package browser

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestSharedFormStopsBeforeTheNextMutation(t *testing.T) {
	for _, row := range []struct {
		name, fieldMarkup, original string
		field                       map[string]any
		clear                       bool
	}{
		{"clear", `<input id="next" value="keep" disabled>`, "keep", map[string]any{"selector": "#next", "text": "new"}, true},
		{"dropdown", `<select id="next" disabled><option>Keep</option><option>New</option></select>`, "Keep", map[string]any{"selector": "#next", "option": "New"}, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			w := newSharedTypingPage(t)
			tab := w.personTabCtx(t)
			require.NoError(t, runTab(tab, evaluateScript(`(() => {
				document.querySelector('#person').outerHTML = `+"`"+row.fieldMarkup+"`"+`;
				document.querySelector('#start').addEventListener('click', () => {
					document.querySelector('#next').disabled = false;
				});
			})()`, nil)))
			button := spotOn(t, tab, "start").own
			armGateEvalCounter()
			defer disarmGateEvalCounter()
			turn := WithToolPermission(testsBaseAgentCtx("shared-form"), func(tool string, _ map[string]any) ToolPermission {
				if tool == "browser_select_option" {
					return ToolPermitted
				}
				return ToolForbidden
			})
			ctx, cancel := context.WithCancel(turn)
			defer cancel()
			done := make(chan *tools.ToolResult, 1)
			go func() {
				done <- (&TypeTool{res: newOperatorResolver(w.mgr)}).Execute(ctx, map[string]any{
					"fields": []any{map[string]any{"selector": "#agent", "text": "first"}, row.field}, "clear": row.clear,
				})
			}()
			require.Eventually(t, func() bool {
				value, err := chromedp.Run(tab, chromedp.Value("#agent"))
				// The first mutation has landed and a real gate probe for
				// the disabled next element is in flight. Three probes
				// include the first element's normal two-frame check.
				return err == nil && value == "first" && gateEvalActive.Load() && gateEvalCount.Load() >= 3
			}, 3*time.Second, 5*time.Millisecond, "the first field must be filled and the second still waiting to become enabled")
			w.personClickAt(t, button.X, button.Y)
			var enabled bool
			require.NoError(t, runTab(tab, evaluateScript("!document.querySelector('#next').disabled", &enabled)))
			require.True(t, enabled, "the person's real click must enable the next field")
			result := sharedMutationResult(t, done)
			value, err := chromedp.Run(tab, chromedp.Value("#next"))
			require.NoError(t, err)
			assert.Equal(t, row.original, value, "the newly enabled field must not be changed after the person clicks")
			assert.True(t, result.IsError, "an interrupted form must not be reported complete: %s", result.ForLLM)
			assert.Contains(t, result.ForLLM, wantPersonStoppedForm)
			assert.Regexp(t, `(?m)^field 1 \(.*\): filled\b`, result.ForLLM)
			assert.Regexp(t, `(?m)^field 2 \(.*\): not tried\b`, result.ForLLM)
		})
	}
}

// Round 4 row 2 replaces the former focus-loss refusal. A person may act
// before typing starts; a later focus move made by the page is not their click.
func TestSharedTypingFollowsPageFocusAfterEarlierPersonClick(t *testing.T) {
	w := newSharedTypingPage(t)
	tab := w.personTabCtx(t)
	require.NoError(t, runTab(tab, evaluateScript(`(() => {
		document.querySelector('#start').addEventListener('click', () => {
			// A page may move focus in reaction to input. Arm that behavior
			// with a real panel click, and move focus synchronously after
			// the first character so there is no check-to-delivery race.
			document.querySelector('#agent').addEventListener('input', () => {
				document.querySelector('#person').focus();
			}, {once: true});
		}, {once: true});
	})()`, nil)))
	button := spotOn(t, tab, "start").own
	w.personClickAt(t, button.X, button.Y)
	done := w.exec(t, w.regAgent, parityTurnAgent, "browser_type", map[string]any{"selector": "#agent", "text": "012345", "slowly": true})
	first, err := chromedp.Run(tab, chromedp.Value("#agent"))
	require.NoError(t, err)
	second, err := chromedp.Run(tab, chromedp.Value("#person"))
	require.NoError(t, err)
	var focus string
	require.NoError(t, runTab(tab, evaluateScript("document.activeElement.id", &focus)))
	require.Equal(t, "0", first, "the selected field must have received the first stroke before focus moved")
	require.Equal(t, "person", focus, "the page must really switch focus after the first stroke")
	assert.Equal(t, "12345", second, "the page's advance, not another person's click, selects where the remaining characters go")
	assert.False(t, done.IsError, "a page-driven focus change does not stop typing: %s", done.ForLLM)
	assert.Nil(t, done.Deferred)
}

func sharedMutationResult(t *testing.T, done <-chan *tools.ToolResult) *tools.ToolResult {
	t.Helper()
	select {
	case result := <-done:
		return result
	case <-time.After(5 * time.Second):
		t.Fatal("the form did not return after the person clicked")
		return nil
	}
}
