package browser

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestRememberDeviceBeforeApproval(t *testing.T) {
	for _, tc := range []struct {
		mode     string
		wantTick bool
	}{
		{"no_fill", false},
		{"same_tab", true},
		{"cross_host_redirect", true},
		{"other_tab", false},
		{"explicit_address", false},
		{"evaluate", false},
		{"reload", false},
		{"back", false},
		{"forward", false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			s, loginURL, approvalURL, crossHost := rememberApprovalPages(t)
			h := newAuditHarness(t)
			s.registry.SetAuditLogger(h.log)
			switch tc.mode {
			case "back":
				parityNavigate(t, s.registry, approvalURL)
			case "forward":
				parityNavigate(t, s.registry, loginURL)
				parityNavigate(t, s.registry, approvalURL)
			}
			if tc.mode != "no_fill" {
				if tc.mode == "forward" {
					rememberMoveHistory(t, s, "back")
				} else {
					parityNavigate(t, s.registry, loginURL)
				}
				filled := typeSavedPassword(context.Background(), s.registry, "")
				require.False(t, filled.IsError, filled.ForLLM)
				require.Equal(t, rulesPassword, rememberFixtureValue(t, s, "document.querySelector('#pw').value"), "stored password reached the input")
			}

			switch tc.mode {
			case "other_tab":
				opened := parityExec(t, s.registry, "browser_open_tab", map[string]any{"url": approvalURL})
				require.False(t, opened.IsError, opened.ForLLM)
			case "back", "forward":
				rememberMoveHistory(t, s, tc.mode)
			case "same_tab", "cross_host_redirect", "evaluate", "reload":
				selector := "#continue"
				switch tc.mode {
				case "cross_host_redirect":
					selector, approvalURL = "#redirect", crossHost
				case "evaluate":
					require.Equal(t, "script ran", s.eval(t, "'script ran'"), "the evaluate tool runs without moving the page")
				case "reload":
					parityNavigate(t, s.registry, loginURL)
				}
				clicked := parityExec(t, s.registry, "browser_click", map[string]any{"selector": selector})
				require.False(t, clicked.IsError, clicked.ForLLM)
			default:
				parityNavigate(t, s.registry, approvalURL)
			}
			visible := parityExec(t, s.registry, "browser_wait", map[string]any{"selector": "#r"})
			require.False(t, visible.IsError, visible.ForLLM)
			require.Equal(t, approvalURL, rememberFixtureValue(t, s, "location.href"))
			const checked = "String(document.querySelector('#r').checked)"
			require.Equal(t, "false", rememberFixtureValue(t, s, checked), "the page starts without a tick")
			var stateAtCard string
			s.card.open = func() *tools.SignInAnswer {
				stateAtCard = rememberFixtureValue(t, s, checked)
				return answered(tools.SignInAnswered, "")()
			}
			res := rememberWait(t, s)
			require.False(t, res.IsError, res.ForLLM)
			require.Len(t, s.card.asked, 1, "the approval card is shown independently of the tick")
			require.Equal(t, strconv.FormatBool(tc.wantTick), stateAtCard, "checkbox state at approval card opening")
			got := decodeJSON(t, res.ForLLM)
			ticks := 0
			for _, entry := range h.eventsNamed(t, audit.EventBrowserAction) {
				details, ok := entry["details"].(map[string]any)
				require.True(t, ok, "browser action details are present")
				if details["action"] == "omnipus_tick_remember_device" {
					ticks++
				}
			}
			if tc.wantTick {
				require.Equal(t, rememberDeviceName, got["ticked"])
				require.Equal(t, 1, ticks, "one audit entry for the tick")
			} else {
				require.NotContains(t, got, "ticked")
				require.Zero(t, ticks, "no audit entry without a tick")
			}
		})
	}
}

func rememberApprovalPages(t *testing.T) (s *signInTest, loginURL, approvalURL, crossHost string) {
	t.Helper()
	approvalPage := rememberBox("r", rememberDeviceName, "") + `<p id="approved" hidden>Done</p>`
	s = newSignInTest(t, "")
	other := s.pages.serveAt(t, "/approve", "<!doctype html>"+approvalPage)
	crossHost = strings.Replace(other, "127.0.0.1", "localhost", 1)
	require.NotEqual(t, other, crossHost, "the redirect target uses another host name")
	s.pages.mux.HandleFunc("GET /redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, crossHost, http.StatusFound)
	})
	login, store := rulesLogin(t, `<main id="stage"><input id="pw" type="password">`+
		`<a id="continue" href="/approve">Continue</a><a id="redirect" href="`+s.pages.url+`/redirect">Continue to other site</a></main><template id="approve">`+
		approvalPage+`</template><script>
		if (location.pathname === '/approve') {
		  document.querySelector('#stage').replaceChildren(document.querySelector('#approve').content.cloneNode(true));
		}
		</script>`, "")
	s.card.store, s.card.use = store, tools.LoginUsable
	return s, login.URL + "/login", login.URL + "/approve", crossHost
}

func rememberMoveHistory(t *testing.T, s *signInTest, action string) {
	t.Helper()
	res := parityExec(t, s.registry, "browser_navigate", map[string]any{"action": action})
	require.False(t, res.IsError, res.ForLLM)
}

// rememberFixtureValue uses the test browser directly, not the agent's evaluate tool.
func rememberFixtureValue(t *testing.T, s *signInTest, js string) string {
	t.Helper()
	tab, err := s.mgr.SessionContext(t.Context(), testSessionID)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(tab, s.mgr.PageTimeout())
	defer cancel()
	value, err := chromedp.Run(ctx, chromedp.Evaluate[string](js))
	require.NoError(t, err)
	return value
}

// rememberTypeStoredLogin starts from a login page and follows its link to the approval page.
func rememberTypeStoredLogin(t *testing.T, s *signInTest) {
	t.Helper()
	const password = "sample-approval-password"
	s.card.store, s.card.use = j5UnlockStore(t), tools.LoginUsable
	_, err := s.card.store.CommitCard("approval-login", "approval-session", []credentials.CardValue{{
		BaseName: "approval_login",
		Recipient: credentials.CardRecipient{
			Kind: credentials.KindWebsiteLogin, WorkspaceID: testWorkspaceID, AgentID: "agent-a",
			Site: s.pages.url, Label: "Approval account", Field: "password",
		},
		Value: password, Username: "test-person",
	}}, time.Now())
	require.NoError(t, err)
	parityNavigate(t, s.registry, s.pages.serveAt(t, "/login", `<!doctype html>
		<input id="pw" type="password"><a id="continue" href="/step">Continue</a>`))
	filled := typeSavedPassword(context.Background(), s.registry, "")
	require.False(t, filled.IsError, filled.ForLLM)
	require.Equal(t, password, rememberFixtureValue(t, s, "document.querySelector('#pw').value"))
	clicked := parityExec(t, s.registry, "browser_click", map[string]any{"selector": "#continue"})
	require.False(t, clicked.IsError, clicked.ForLLM)
	require.Equal(t, s.pages.url+"/step", rememberFixtureValue(t, s, "location.href"))
}
