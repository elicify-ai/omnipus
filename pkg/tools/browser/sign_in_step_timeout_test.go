package browser

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// The card for a code has its own time. An agent that adds timeout_ms by habit still
// gets the card; without a card browser_type has no such option.
func TestSignInStep_Code_TimeoutHasNoEffect(t *testing.T) {
	s := newSignInTest(t, `<input id="code">`)
	s.card.open = answered(tools.SignInAnswered, testCode)
	res := parityExec(t, s.registry, "browser_type", askCode(map[string]any{"clear": false, "timeout_ms": 1000}))
	require.False(t, res.IsError, res.ForLLM)
	require.Len(t, s.card.asked, 1)
	require.Equal(t, testCode, s.eval(t, "code.value"))

	res = parityExec(t, s.registry, "browser_type", askCode(map[string]any{"timeout_ms": 1000, "colour": "red"}))
	require.Contains(t, res.ForLLM, `there is no option or value "colour"`)
	res = parityExec(t, s.registry, "browser_type", map[string]any{"selector": "#code", "text": "x", "timeout_ms": 1000})
	require.Contains(t, res.ForLLM, `there is no option or value "timeout_ms"`)
	require.Len(t, s.card.asked, 1)
	require.Equal(t, testCode, s.eval(t, "code.value"))
}
