package browser

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// S-028.4 for the second question: an object is read by a function in the page.
// Here the page answers that question with a number where a text belongs.
func TestEvaluate_ObjectThatCannotBeDecoded_IsAFailedCall(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := parityPages(t)
	parityNavigate(t, registry, pages.MainURL("/scripted"))

	control := parityExec(t, registry, "browser_evaluate", map[string]any{"js": "({a: 1})"})
	require.False(t, control.IsError, "fixture: the same object is readable before: %s", control.ForLLM)
	require.JSONEq(t, `{"result": {"a": 1}}`, control.ForLLM)

	result := parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": "JSON.stringify = () => 5; ({a: 1})"})
	require.True(t, result.IsError, "got: %s", result.ForLLM)
	require.Equal(t, "browser_evaluate: the script ran, but its result could not be processed, "+
		"so it is not known what it returned.", result.ForLLM)
}
