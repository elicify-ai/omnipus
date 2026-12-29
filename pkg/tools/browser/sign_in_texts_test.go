package browser

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// What an agent reads before it opens a page or asks: a sign-in is done now, and
// the person's part is on a card.
func TestSignInTexts(t *testing.T) {
	navigate := (&NavigateTool{}).Description()
	require.Contains(t, navigate, "A sign-in is a step, not a stop, and the person does their part on cards in the chat. "+
		"The card is the question: don't ask in words first, and never ask for a password or a code in the chat. "+
		"\"Not signed in\": open the sign-in page. Login: load a kept one, else browser_type with saved_login, else request_secret with website. "+
		"Code: browser_type with ask_person. Approval on a phone: browser_wait with ask_person.")
	require.NotContains(t, navigate, "A sign-in page or a")

	require.Contains(t, (&TypeTool{}).Description(), "puts their answer into the field; "+
		"with several boxes name the first one, the code is spread by itself, so change nothing on the page.")

	wait := (&WaitTool{}).Description()
	require.Contains(t, wait, "timeout_ms caps the wait (100-60000, default 8000); a card has its own time.")
	require.Contains(t, wait, "For an approval on a phone or another device, ask_person asks the person on a card in the chat while")

	require.Contains(t, (&LoginTool{}).Description(), `"list" shows names, sites and dates of these sign-ins, not the user names `+
		"and passwords a person stored. ")
}
