package browser

import (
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
			s := newSignInTest(t, tc.html)
			res := parityExec(t, s.registry, "browser_handover", tc.args)
			require.Equal(t, tc.over, s.mgr.Live().IsStoodDown(testSessionID), res.ForLLM)
			if tc.over {
				require.False(t, res.IsError, res.ForLLM)
				return
			}
			require.True(t, res.IsError, res.ForLLM)
			require.Equal(t, "browser_handover: this page asks for a code, and the person can give it in the chat. Use browser_type "+
				"with ask_person. Only if the person wants to do it in the browser: call this again with person_asked: true.", res.ForLLM)
		})
	}
}

// An ordinary form can look like the boxes of a code. The refusal says how to go on, and
// the next call hands over.
func TestHandover_FormThatLooksLikeCodeBoxes(t *testing.T) {
	s := newSignInTest(t, `<input placeholder="First name"><input placeholder="Last name"><input placeholder="Street"><input placeholder="City">`)
	res := parityExec(t, s.registry, "browser_handover", nil)
	require.True(t, res.IsError, res.ForLLM)
	require.Contains(t, res.ForLLM, "Only if the person wants to do it in the browser: call this again with person_asked: true.")
	require.False(t, s.mgr.Live().IsStoodDown(testSessionID))

	res = parityExec(t, s.registry, "browser_handover", map[string]any{"person_asked": true})
	require.False(t, res.IsError, res.ForLLM)
	require.True(t, s.mgr.Live().IsStoodDown(testSessionID))
}
