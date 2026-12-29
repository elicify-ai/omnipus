package browser

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const sharedTypingPage = `<!doctype html>
<style>input { display:block; width:360px; margin:24px; height:32px }</style>
<button id="start">Start</button>
<input id="agent" aria-label="First field"><input id="person" aria-label="Second field">
<output id="clicks">0</output>
<script>
  document.querySelector('#start').onclick = () => { const n = document.querySelector('#clicks'); n.value = +n.value + 1; };
</script>`

// A person and an agent share one real Chrome tab. Digits and letters are
// disjoint, so the page itself can account for both input streams, even when
// the person clicks back into the first field and inserts text at the cursor.
func TestSharedTabTypingKeepsAllPersonLetters(t *testing.T) {
	for _, field := range []string{"agent", "person"} {
		t.Run(field, func(t *testing.T) {
			w := newSharedTypingPage(t)
			tab := w.personTabCtx(t)
			pick := spotOn(t, tab, field).own
			clicked := w.exec(t, w.regAgent, parityTurnAgent, "browser_click", map[string]any{"selector": "#start"})
			require.False(t, clicked.IsError, clicked.ForLLM)
			var clicks string
			require.NoError(t, runTab(tab, evaluateScript("document.querySelector('#clicks').value", &clicks)))
			require.Equal(t, "1", clicks, "the agent's click must reach this page exactly once")

			// Many single-key inputs give the person a window after the first
			// real agent stroke, without sleeping to guess when typing starts.
			agentText := strings.Repeat("0123456789", 100)
			done := make(chan *tools.ToolResult, 1)
			go func() {
				done <- w.exec(t, w.regAgent, parityTurnAgent, "browser_type", map[string]any{
					"selector": "#agent", "slowly": true, "text": agentText,
				})
			}()
			require.Eventually(t, func() bool {
				v, err := chromedp.Run(tab, chromedp.Value("#agent"))
				return err == nil && strings.HasPrefix(v, "0")
			}, 5*time.Second, time.Millisecond, "the agent must type at least one digit before the person joins")
			select {
			case early := <-done:
				t.Fatalf("agent already finished before the person clicked: %s", early.ForLLM)
			default:
			}
			w.personClickAt(t, pick.X, pick.Y)

			const batch = "abcdefghijklmnopqrst"
			for range 10 {
				w.personTypes(t, batch)
			}
			var stopped *tools.ToolResult
			select {
			case stopped = <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("agent typing did not return after the person's click")
			}

			first, err := chromedp.Run(tab, chromedp.Value("#agent"))
			require.NoError(t, err)
			second, err := chromedp.Run(tab, chromedp.Value("#person"))
			require.NoError(t, err)
			letters := strings.Repeat(batch, 10)
			digits := first
			if field == "person" {
				require.Equal(t, letters, second, "all 200 letters arrive in order in the person's field, without any agent digits")
			} else {
				require.Empty(t, second, "no input reaches the other field")
				digits = strings.Map(onlyTypingDigits, first)
				require.Equal(t, letters, strings.Map(onlyTypingLetters, first), "all 200 letters arrive in order in the shared field")
			}
			require.True(t, stopped.IsError, "multipart agent typing must stop: %s", stopped.ForLLM)
			require.True(t, wheelStopText(stopped.ForLLM), "the result must name the mid-action click: %s", stopped.ForLLM)
			wantTyped := sharedTypingProgress(t, stopped.ForLLM, len(agentText))
			require.Positive(t, wantTyped, "the agent did type before interruption")
			require.Less(t, wantTyped, len(agentText), "the agent did not finish after the person clicked")
			require.Equal(t, agentText[:wantTyped], digits, "the exact reported agent prefix stays in the intended field")
			require.Equal(t, 1, w.mgr.TotalOpenTabs(), "no extra tab can make the input streams look isolated")
		})
	}
}

func newSharedTypingPage(t *testing.T) *parityWheel {
	t.Helper()
	w := newParityWheel(t)
	w.mgr.cfg.TakeControlEnabled = true
	w.regAgent = tools.NewToolRegistry()
	require.NoError(t, RegisterTools(w.regAgent, newOperatorResolver(w.mgr), true, t.TempDir(), true))
	page := a16PageServer(t).serveAt(t, "/shared-typing", sharedTypingPage)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": page})
	require.False(t, res.IsError, res.ForLLM)
	w.personCaptureReady(t)
	// Complete the first capture frame before starting the overlapping work.
	w.personInput(t, LiveInput{Kind: "mouse_move", X: 1, Y: 1, HasXY: true})
	return w
}

func sharedTypingProgress(t *testing.T, text string, total int) int {
	t.Helper()
	m := regexp.MustCompile(`(\d+) of (\d+) characters were typed`).FindStringSubmatch(text)
	require.Len(t, m, 3, "the agent result must give exact progress: %s", text)
	got, err := strconv.Atoi(m[1])
	require.NoError(t, err)
	require.Equal(t, strconv.Itoa(total), m[2])
	return got
}

func onlyTypingDigits(r rune) rune {
	if r >= '0' && r <= '9' {
		return r
	}
	return -1
}

func onlyTypingLetters(r rune) rune {
	if r >= 'a' && r <= 'z' {
		return r
	}
	return -1
}
