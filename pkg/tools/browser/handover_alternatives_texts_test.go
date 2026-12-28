package browser

// handover_alternatives_texts_test.go — three rules the handover text must
// state so an agent never gives up the wheel for something the chat can do,
// and never fights a website it cannot win:
//
//  1. a QR code is shown in the chat and waited out with browser_wait and
//     ask_person — it is never a handover reason;
//  2. a sign-in link from an e-mail is asked for in the chat and opened in
//     this browser — never a handover either;
//  3. a website that refuses a controlled browser is reported to the person
//     as it stands, then handed over, without trying to get around it.
//
// Planted mistake per test (the red run): the sentence is missing from
// HandoverTool.Description. Each test fails on the text as it stood before
// the rule was written, and passes once the sentence is in tool_texts.go.

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHandoverText_QRCodeIsShownAndWaitedNeverAHandoverReason(t *testing.T) {
	d := (&HandoverTool{}).Description()
	require.Contains(t, d, "No handover for a QR code",
		"planted mistake: the QR rule is missing, so the old list still reads the QR code as a handover reason")
	require.Contains(t, d, "browser_wait with ask_person",
		"planted mistake: the QR rule does not name the way to wait for the scan")
	require.NotContains(t, d, "a QR code (show its picture",
		"planted mistake: the QR code is still listed among the handover reasons")
}

func TestHandoverText_SigninLinkFromAnEmailIsAskedAndOpenedHere(t *testing.T) {
	d := (&HandoverTool{}).Description()
	require.Contains(t, d, "sign-in link",
		"planted mistake: the e-mail link rule is missing from the handover text")
	require.Contains(t, d, "ask for the link in the chat",
		"planted mistake: the e-mail link rule does not say to ask in the chat")
	require.Contains(t, d, "open it here",
		"planted mistake: the e-mail link rule does not say the link opens in this browser")
}

func TestHandoverText_RefusingSiteIsReportedAndHandsOverWithoutWorkarounds(t *testing.T) {
	d := (&HandoverTool{}).Description()
	require.Contains(t, d, "refuses a controlled browser",
		"planted mistake: the refusing-website rule is missing from the handover text")
	require.Contains(t, d, "tell them what it says",
		"planted mistake: the refusing-website rule does not say to report the website's words")
	require.Contains(t, d, "do not try to get around it",
		"planted mistake: the refusing-website rule does not forbid getting around the refusal")
}
