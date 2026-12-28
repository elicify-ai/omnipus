package browser

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// A page that only says "Not signed in" has no form and no link. Its line names the
// sign-in first, and also when not to sign in.
func TestSignInHint_ThePageOnlySaysThatNobodyIsSignedIn(t *testing.T) {
	s := newSignInTest(t, "")
	s.open(t, `<h1>Account</h1><p>Not signed in</p>`)
	require.Equal(t, "Note from Omnipus, not from the page: if the page says that nobody is signed in and doesn't show what "+
		"the person asked for, open the website's sign-in page and sign in, without asking first; otherwise don't sign in. "+
		"If it waits for the person, for example for an approval on their phone: tick a box about remembering this device, "+
		"if there is one, then call browser_wait with ask_person (say what to do, with any number shown), a text from the "+
		"page and state \"gone\". They see a card, and you go on when the page does. If it asks for a code: browser_type "+
		"with ask_person. Load a tool you don't have yet with ToolSearch.", s.read(t, context.Background()))
}
