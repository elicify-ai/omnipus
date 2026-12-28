package browser

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// The person has approved on their phone, and the page gives no answer when it is
// looked at. Nobody may read then that it has not changed.
func TestSignInStep_ApprovalWhenThePageGivesNoAnswer(t *testing.T) {
	s := newSignInTest(t, `<p id="wait">Approve on your phone</p>`)
	s.card.open = func() *tools.SignInAnswer {
		s.eval(t, "setTimeout(() => { var end = Date.now() + 10000; while (Date.now() < end) {} }, 100); 'x'")
		time.Sleep(500 * time.Millisecond)
		return answered(tools.SignInAnswered, "")()
	}
	res := parityExec(t, s.registry, "browser_wait",
		map[string]any{"selector": "#wait", "state": "gone", "ask_person": "Tap 47 on your phone"})
	require.False(t, res.IsError, res.ForLLM)
	require.Equal(t, map[string]any{"note": "The person says it is done, but the page could not be read, so it is not known " +
		"whether it has changed. Look at the page before you go on."}, decodeJSON(t, res.ForLLM))
	require.Equal(t, lineApproval, res.Hint)
	require.Len(t, s.card.asked, 1)
}
