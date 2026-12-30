// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package browser

// Oracle: browser-agent-parity-spec.md, FR-052 and S-052.25:
// person_asked; a password without request_secret permission; a password with
// a known captcha; and a page without a password or code are handed over.
// Each case has a fresh browser so no previous handover can satisfy the next.

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// s052HandoverResolver supplies the permission of the run, independently of
// whether any login is stored. All browser and handover behavior stays real.
type s052HandoverResolver struct {
	*fixedResolver
	j3LoginAccess
}

func TestParity_S052_25_HandoverHandsOver_FourCases(t *testing.T) {
	pages := parityPages(t)
	captcha := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, err := w.Write([]byte(`<!doctype html><html><body>
<label>Password <input id="password" type="password"></label>
<div class="geetest_holder" style="width:300px;height:80px">Verify you are human</div>
</body></html>`))
		if err != nil {
			t.Errorf("fixture: serve password and captcha: %v", err)
		}
	}))
	t.Cleanup(captcha.Close)

	cases := []struct {
		name        string
		url         string
		personAsked bool
		mayAsk      bool
	}{
		{"person_asked on a password page", pages.MainURL("/login"), true, true},
		{"password field without request_secret", pages.MainURL("/login"), false, false},
		{"password field and known captcha", captcha.URL, false, true},
		{"page without a password or code field", pages.MainURL("/a"), false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := parityCfg(t)
			cfg.LiveViewEnabled, cfg.TakeControlEnabled = true, true
			ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
			registry := tools.NewToolRegistry()
			registerToolsForTestAs(t, registry, cfg, ssrf,
				func(mgr *BrowserManager) ManagerResolver {
					return &s052HandoverResolver{fixedResolver: newFixedResolver(mgr), j3LoginAccess: j3LoginAccess{mayAsk: tc.mayAsk}}
				})
			parityNavigate(t, registry, tc.url)
			notices := captureHandoverNotices(t)
			res := parityExec(t, registry, "browser_handover", map[string]any{
				"reason": "the person can finish this step", "person_asked": tc.personAsked})
			require.NotNil(t, res)
			require.False(t, res.IsError, "%s is handed over (S-052.25); got: %s", tc.name, res.ForLLM)
			notice := receiveHandoverNotice(t, notices)
			require.Equal(t, testTranscriptSessionID, notice.ChatSessionID)
			require.Equal(t, "the person can finish this step", notice.Reason)
			listed := parityExec(t, registry, "browser_list_tabs", nil)
			require.False(t, listed.IsError, "the agent's next browser call must still work")
			require.Nil(t, listed.Deferred, "the request must not lock the browser")
		})
	}
}
