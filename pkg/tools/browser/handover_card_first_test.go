package browser

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestHandover_CardInTheChatFirst(t *testing.T) {
	const (
		password = `<input type="password">`
		code     = `<input autocomplete="one-time-code">`
		captcha  = `<iframe src="https://www.google.com/recaptcha/api2/anchor?size=normal" width="300" height="80"></iframe>`
	)
	inner := a16PageServer(t)
	embedded := `<iframe src="` + inner.serveAt(t, "/inner", code) + `" width="300" height="80"></iframe>`
	for _, tc := range []struct {
		name, html string
		mayAsk     bool
		args       map[string]any
		says       string // "" means handed over
	}{
		{"a password", password, true, nil, "Ask with request_secret and website"},
		{"a password this agent can't ask for", password, false, nil, ""},
		{"a password, the person wants the browser", password, true, map[string]any{"person_asked": true}, ""},
		{"a password and a captcha", password + captcha, true, nil, ""},
		{"a code", code, false, nil, "Use browser_type with ask_person."},
		{"a code in an embedded page", embedded, false, nil, "Use browser_type with ask_person."},
		{"a hidden field", `<div hidden>` + password + code + `</div>`, true, nil, ""},
		{"no such field", `<input name="iban">`, true, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry := tools.NewToolRegistry()
			cfg := parityCfg(t)
			cfg.LiveViewEnabled, cfg.TakeControlEnabled = true, true
			registerToolsForTestAs(t, registry, cfg, security.NewSSRFChecker([]string{"127.0.0.1"}),
				func(mgr *BrowserManager) ManagerResolver {
					return &j5LoginResolver{fixedResolver: newFixedResolver(mgr), mayAsk: tc.mayAsk}
				})
			pages := a16PageServer(t)
			parityNavigate(t, registry, pages.serveAt(t, "/page", "<!doctype html>"+tc.html))

			captureHandoverNotices(t)
			res := parityExec(t, registry, "browser_handover", tc.args)

			if tc.says == "" {
				require.False(t, res.IsError, res.ForLLM)
				// The accepted handover result distinguishes a person's chat
				// message from notes the application appends to the conversation.
				require.Equal(t, "browser_handover: the person has the browser now. "+
					"Conclude your turn: tell them in one short answer what to do, and call no more tools. "+
					"Only a new chat message from them gives it back; notes from Omnipus at the end of the conversation are not one. "+
					"For other browser work, open a tab of your own with browser_open_tab.", res.ForLLM)
				require.NotContains(t, res.ForLLM, "not known")
				return
			}
			require.True(t, res.IsError, res.ForLLM)
			require.Contains(t, res.ForLLM, tc.says)
			// The agent still has the browser.
			res = parityExec(t, registry, "browser_evaluate", map[string]any{"js": "'mine'"})
			require.False(t, res.IsError, res.ForLLM)
			require.Contains(t, res.ForLLM, "mine")
		})
	}
}
