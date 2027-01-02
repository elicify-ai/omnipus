package browser

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Boxes for one character each are a field for a code, also without a mark.
func TestHandover_BoxesForACode(t *testing.T) {
	boxes := strings.Repeat(`<input maxlength="1">`, 6)
	inner := a16PageServer(t)
	for name, tc := range map[string]struct {
		html string
		args map[string]any
		over bool
	}{
		"six boxes":                 {html: boxes},
		"in an embedded page":       {html: `<iframe src="` + inner.serveAt(t, "/inner", boxes) + `" width="400" height="80"></iframe>`},
		"the person wants the page": {html: boxes, args: map[string]any{"person_asked": true}, over: true},
		"a check for a person": {html: boxes + `<iframe src="https://www.google.com/recaptcha/api2/anchor?size=normal" ` +
			`width="300" height="80"></iframe>`, over: true},
		"three fields": {html: strings.Repeat(`<input>`, 3), over: true},
	} {
		t.Run(name, func(t *testing.T) {
			notices := captureHandoverNotices(t)
			cfg := parityCfg(t)
			cfg.LiveViewEnabled, cfg.TakeControlEnabled = true, true
			s := newSignInTestWithConfig(t, tc.html, cfg)
			res := parityExec(t, s.registry, "browser_handover", tc.args)
			if tc.over {
				require.Equal(t, testTranscriptSessionID, receiveHandoverNotice(t, notices).ChatSessionID)
				require.False(t, res.IsError, res.ForLLM)
				return
			}
			require.True(t, res.IsError, res.ForLLM)
			requireNoHandoverNotice(t, notices)
			require.Equal(t, "browser_handover: this page asks for a code, and the person can give it in the chat. Use browser_type "+
				"with ask_person. Only if the person wants to do it in the browser: call this again with person_asked: true.", res.ForLLM)
		})
	}
}

// shown makes one field for each placeholder.
func shown(placeholders ...string) (html string) {
	for _, p := range placeholders {
		html += `<input placeholder="` + p + `">`
	}
	return html
}

// Fields that say what belongs in them are a form, also without a word between them.
func TestHandover_AFormIsNoCode(t *testing.T) {
	stacked := `<title>Checkout</title><style>input { display: block; width: 300px; }</style>`
	for name, html := range map[string]string{
		"an address":              `<title>Address</title>` + shown("First name", "Last name", "Street", "City"),
		"a checkout, stacked":     stacked + shown("First name", "Last name", "Street", "City", "Postcode", "Phone"),
		"a card":                  `<title>Pay</title>` + shown("1234 1234 1234 1234", "MM/YY", "CVC", "ZIP"),
		"a card without a letter": `<title>Pay</title>` + shown("1234 1234 1234 1234", "12/34", "123", "12345"),
		"only one says it":        shown("", "", "", "City"),
	} {
		t.Run(name, func(t *testing.T) {
			notices := captureHandoverNotices(t)
			cfg := parityCfg(t)
			cfg.LiveViewEnabled, cfg.TakeControlEnabled = true, true
			s := newSignInTestWithConfig(t, html, cfg)
			for tool, args := range pageCalls {
				res := s.chat(t, context.Background(), tool, args)
				require.False(t, res.IsError, res.ForLLM)
				require.Empty(t, res.Hint, tool)
			}
			res := parityExec(t, s.registry, "browser_handover", nil)
			require.False(t, res.IsError, "the first call hands over; got: %s", res.ForLLM)
			require.Equal(t, testTranscriptSessionID, receiveHandoverNotice(t, notices).ChatSessionID)
		})
	}
}

func TestHandover_BoxesStayACode(t *testing.T) {
	read := ""
	for i := range 6 {
		read += fmt.Sprintf(`<input aria-label="Digit %d">`, i+1)
	}
	for name, html := range map[string]string{
		"no placeholder":                strings.Repeat(`<input>`, 6),
		"a zero":                        shown("0", "0", "0", "0", "0", "0"),
		"a hyphen":                      shown("-", "-", "-", "-"),
		"a dot":                         shown("•", "•", "•", "•", "•", "•"),
		"a sign with spaces around it":  shown(" 0 ", " 0 ", " 0 ", " 0 "),
		"words for screen readers only": read,
		"the mark, next to a form":      shown("First name", "Last name", "Street", "City") + codeField,
	} {
		t.Run(name, func(t *testing.T) {
			notices := captureHandoverNotices(t)
			cfg := parityCfg(t)
			cfg.LiveViewEnabled, cfg.TakeControlEnabled = true, true
			s := newSignInTestWithConfig(t, html, cfg)
			for tool, args := range pageCalls {
				res := s.chat(t, context.Background(), tool, args)
				require.False(t, res.IsError, res.ForLLM)
				require.Equal(t, lineCode, res.Hint, tool)
			}
			res := parityExec(t, s.registry, "browser_handover", nil)
			require.True(t, res.IsError, res.ForLLM)
			requireNoHandoverNotice(t, notices)
			require.Contains(t, res.ForLLM, "this page asks for a code")
		})
	}
}
