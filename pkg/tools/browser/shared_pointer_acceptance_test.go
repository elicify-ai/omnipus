package browser

import (
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestSharedAgentReleaseKeepsThePersonsButtonHeld(t *testing.T) {
	w := newSharedTypingPage(t)
	tab := w.personTabCtx(t)
	require.NoError(t, runTab(tab, evaluateScript(`window.releases = [];
		document.addEventListener('mouseup', e => releases.push([e.button, e.buttons]));
		document.addEventListener('contextmenu', e => e.preventDefault());`, nil)))
	p := spotOn(t, tab, "start").own
	w.personInput(t, LiveInput{Kind: "mouse_down", Button: "left", X: p.X, Y: p.Y, HasXY: true})
	result := w.exec(t, w.regAgent, parityTurnAgent, "browser_click", map[string]any{"selector": "#start", "button": "right"})
	body := sharedSuccessfulResult(t, result)
	var releases [][2]int
	require.NoError(t, runTab(tab, evaluateScript("window.releases", &releases)))
	// Browser mouse events identify right as button 2 and a left hold as bit 1.
	assert.Equal(t, [][2]int{{2, 1}}, releases, "the agent's right release must preserve the person's held left button")
	w.personInput(t, LiveInput{Kind: "mouse_up", Button: "left", X: p.X, Y: p.Y, HasXY: true})
	require.NoError(t, runTab(tab, evaluateScript("window.releases", &releases)))
	assert.Equal(t, [][2]int{{2, 1}, {0, 0}}, releases, "the person's own release ends the hold")
	const wantHeld = "A person was still holding a mouse button down in this tab when this began, so the result may differ. Look at the page before you go on."
	assert.Equal(t, wantHeld, body["person_holds_button"], "the exhausted wait must disclose the still-held button")
}

func TestSharedWheelDoesNotInterruptAnActionUnderway(t *testing.T) {
	w := newSharedTypingPage(t)
	tab := w.personTabCtx(t)
	require.NoError(t, runTab(tab, evaluateScript(`window.wheels = 0;
		document.addEventListener('wheel', e => { e.preventDefault(); wheels++; }, {passive: false});`, nil)))
	p := spotOn(t, tab, "start").own
	const text = "0123456789012345678901234567890123456789"
	done := make(chan *tools.ToolResult, 1)
	go func() {
		done <- w.exec(t, w.regAgent, parityTurnAgent, "browser_type", map[string]any{"selector": "#agent", "slowly": true, "text": text})
	}()
	require.Eventually(t, func() bool {
		v, err := chromedp.Run(tab, chromedp.Value("#agent"))
		return err == nil && len(v) > 0 && len(v) < len(text)
	}, 5*time.Second, time.Millisecond, "the browser must already have typed part of the text")
	select {
	case result := <-done:
		t.Fatalf("typing finished before the wheel was delivered: %s", result.ForLLM)
	default:
	}
	w.personInput(t, LiveInput{Kind: "wheel", X: p.X, Y: p.Y, HasXY: true, DeltaY: 24})
	var n int
	require.NoError(t, runTab(tab, evaluateScript("window.wheels", &n)))
	require.Equal(t, 1, n, "one real panel wheel event must reach the page")
	select {
	case res := <-done:
		assert.False(t, res.IsError, "%s", res.ForLLM)
		assert.False(t, strings.Contains(res.ForLLM, "clicked or typed"), "a wheel event is not a click or key")
	case <-time.After(5 * time.Second):
		t.Fatal("typing did not finish after the wheel event")
	}
	actual, err := chromedp.Run(tab, chromedp.Value("#agent"))
	require.NoError(t, err)
	assert.Equal(t, text, actual, "wheel traffic alone must not trim the typing sequence")
}
