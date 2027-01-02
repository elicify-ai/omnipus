package browser

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// A Stop after the answer was accepted can come when a part of the code is in the page.
// So the result never says that nothing was entered because of the Stop.
func TestSignInStep_Code_StopAfterTheAnswer(t *testing.T) {
	for name, tc := range map[string]struct {
		atOnce bool
		typed  string
	}{
		"right after it":               {atOnce: true, typed: ",,,,,"},
		"after the third of the boxes": {typed: "4,8,1,,,"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSignInTest(t, codeBoxes(`<input type="text">`, `box.addEventListener('input', () => { if (i === 2) {
  var stop = new XMLHttpRequest(); stop.open('GET', '/stop', false); stop.send(); } });`))
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			s.pages.mux.HandleFunc("/stop", func(http.ResponseWriter, *http.Request) {
				stop()
				time.Sleep(200 * time.Millisecond)
			})
			s.card.open = func() *tools.SignInAnswer {
				if tc.atOnce {
					stop()
				}
				return answered(tools.SignInAnswered, testCode)()
			}
			res := parityExecCtx(t, s.registry, "browser_type", ctx, askCode(nil))
			t.Logf("the result: %s", res.ForLLM)
			require.Error(t, ctx.Err(), "the turn was stopped")
			require.Len(t, s.card.asked, 1)
			require.True(t, res.IsError, res.ForLLM)
			require.NotContains(t, res.ForLLM, "nothing was entered")
			require.NotContains(t, res.ForLLM, testCode)
			require.Equal(t, tools.SignInNotTyped, s.card.closed[0])
			require.Equal(t, tc.typed, s.eval(t, "boxes.map(box => box.value).join()"))
		})
	}
}
