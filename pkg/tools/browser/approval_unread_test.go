package browser

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// The sign that asks for the approval stands in an embedded page of another
// website, which doesn't answer for a while.
func newUnreadTest(t *testing.T, script string) *signInTest {
	t.Helper()
	s := newSignInTest(t, "")
	inner := s.pages.serveAt(t, "/sign", `<!doctype html><p id="sign">Approve on your phone</p><script>
function busy(ms) { var end = Date.now() + ms; while (Date.now() < end) {} }
`+script+`</script>`)
	inner = strings.Replace(inner, "127.0.0.1", "localhost", 1)
	parityNavigate(t, s.registry, s.pages.serveAt(t, "/outer", fmt.Sprintf(`<!doctype html><iframe name="bank" src="%s"></iframe>`, inner)))
	return s
}

func TestSignInStep_Approval_TheSignIsNotReadable(t *testing.T) {
	ask := map[string]any{"selector": "#sign", "state": "gone", "ask_person": "Approve on your phone"}

	t.Run("while the card is open", func(t *testing.T) {
		s := newUnreadTest(t, `onmessage = () => setTimeout(() => {
  busy(6000);
  setTimeout(() => { document.getElementById('sign').remove(); }, 1500);
}, 50);`)
		var asked time.Time
		s.card.open = func() *tools.SignInAnswer {
			asked = time.Now()
			s.eval(t, "frames[0].postMessage('busy', '*'); 'x'")
			return nil
		}
		res := parityExec(t, s.registry, "browser_wait", ask)
		require.False(t, res.IsError, res.ForLLM)
		require.Equal(t, true, decodeJSON(t, res.ForLLM)["gone"])
		require.GreaterOrEqual(t, time.Since(asked), 7*time.Second, "the sign was there until then")
		require.Equal(t, tools.SignInMovedOn, s.card.closed[0])
	})

	t.Run("before the card", func(t *testing.T) {
		s := newUnreadTest(t, `onmessage = () => setTimeout(() => busy(12000), 50);`)
		s.eval(t, "frames[0].postMessage('busy', '*'); 'x'")
		time.Sleep(200 * time.Millisecond)
		s.card.open = answered(tools.SignInAnswered, "")
		res := parityExec(t, s.registry, "browser_wait", ask)
		require.Len(t, s.card.asked, 1, res.ForLLM)
		require.False(t, res.IsError, res.ForLLM)
		got := decodeJSON(t, res.ForLLM)
		require.Equal(t, false, got["gone"])
		require.Contains(t, got["note"], "The person says it is done")
		require.Contains(t, got["note"], "embedded page was not looked into")
	})

	t.Run("the embedded page goes away", func(t *testing.T) {
		s := newUnreadTest(t, "")
		s.card.open = s.does(t, "document.querySelector('iframe').remove(); 'x'")
		res := parityExec(t, s.registry, "browser_wait", ask)
		require.False(t, res.IsError, res.ForLLM)
		require.Equal(t, true, decodeJSON(t, res.ForLLM)["gone"])
	})
}
