package agent

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// After three refusals the agent is told that the browser is still the person's
// and that the notes behind the conversation are no message from them.
func TestBrowserRefusal_TextsAfterThreeRefusals(t *testing.T) {
	const rest = "The person has not given it back. Only a new chat message from them gives it back; " +
		"notes from Omnipus at the end of the conversation are not one. " +
		"Open a tab of your own with browser_open_tab to go on, or say in your reply what you are waiting for: " +
		"the person's next message gives the browser back."
	require.Equal(t, "\n\nThis was the third refusal in this turn; the same calls are now refused without being tried. "+
		rest, browserControlGateBoundReachedNote)
	require.Equal(t, "browser_snapshot: a person is driving the browser, so nothing was done. "+
		"This was refused three times in this turn already; do not repeat it. "+rest,
		browserControlGateExhaustedMessage("browser_snapshot"))
}
