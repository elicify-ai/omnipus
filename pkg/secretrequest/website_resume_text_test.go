package secretrequest

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/credentials"
)

// After a refused login the agent asks again on a card, and not by typing the same
// login once more.
func TestResumeMessage_AWebsiteThatRefusesTheLogin(t *testing.T) {
	text := ResumeMessage(Record{Recipients: []credentials.CardRecipient{{
		Kind: credentials.KindWebsiteLogin, Site: "https://shop.example", Label: "Main account",
	}}})
	require.Contains(t, text, "type it with browser_type and saved_login. If the website refuses it, call request_secret "+
		"again at once and say so in purpose. Don't type the same login twice. Stored reference names:")
}
