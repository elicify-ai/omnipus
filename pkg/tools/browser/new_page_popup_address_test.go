package browser

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestNewPage_PopupAddressAfterSignIn(t *testing.T) {
	const password = "sample@popup#value"
	for _, tc := range []struct {
		name, input, field, value string
		shorten                   bool
	}{
		{"password", `<input id="pw" name="password" type="password">`, "password", password, true},
		{"code", `<input id="code" name="code">`, "code", testCode, true},
		{"no_fill", `<input name="view" value="ordinary">`, "view", "ordinary", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSignInTest(t, `<form method="get" target="_blank" action="/review">`+tc.input+`<button id="send">Continue</button></form>`)
			review := s.pages.serveAt(t, "/review", `<title>Review</title><a id="help-link" href="#help">Help</a>`+
				`<p id="help">About this page</p>`+rememberBox("r", rememberDeviceName, "")+`<p id="approved" hidden>Done</p>`)
			h := newAuditHarness(t)
			s.registry.SetAuditLogger(h.log)
			switch tc.name {
			case "password":
				preparePopupLogin(t, s, password)
				filled := typeSavedPassword(context.Background(), s.registry, "")
				require.False(t, filled.IsError, filled.ForLLM)
				require.Equal(t, tc.value, rememberFixtureValue(t, s, "document.querySelector('#pw').value"))
			case "code":
				s.card.open = answered(tools.SignInAnswered, testCode)
				filled := parityExec(t, s.registry, "browser_type", askCode(nil))
				require.False(t, filled.IsError, filled.ForLLM)
				require.Equal(t, tc.value, rememberFixtureValue(t, s, "document.querySelector('#code').value"))
			}
			opened := parityExec(t, s.registry, "browser_click", map[string]any{"selector": "#send"})
			require.False(t, opened.IsError, opened.ForLLM)
			visible := parityExec(t, s.registry, "browser_wait", map[string]any{"selector": "#help-link"})
			require.False(t, visible.IsError, visible.ForLLM)
			address := review + "?" + url.Values{tc.field: {tc.value}}.Encode()
			require.Equal(t, address, rememberFixtureValue(t, s, "location.href"), "Chrome adopted the form's new tab")
			moved := parityExec(t, s.registry, "browser_click", map[string]any{"selector": "#help-link"})
			require.Equal(t, address+"#help", rememberFixtureValue(t, s, "location.href"), "the link leaves the actual address intact")
			wantUntickedPopupApproval(t, s, h)
			wantAddress := address + "#help"
			if tc.shorten {
				wantAddress = review + "..."
			}
			wantNewPage(t, newPageClickJSON(t, moved), wantAddress, "Review")
		})
	}
}

func preparePopupLogin(t *testing.T, s *signInTest, password string) {
	t.Helper()
	s.card.store, s.card.use = j5UnlockStore(t), tools.LoginUsable
	_, err := s.card.store.CommitCard("popup-login", "popup-session", []credentials.CardValue{{
		BaseName: "popup_login",
		Recipient: credentials.CardRecipient{
			Kind: credentials.KindWebsiteLogin, WorkspaceID: testWorkspaceID, AgentID: "agent-a",
			Site: s.pages.url, Label: "Popup account", Field: "password",
		},
		Value: password, Username: "test-person",
	}}, time.Now())
	require.NoError(t, err)
}

func wantUntickedPopupApproval(t *testing.T, s *signInTest, h *auditHarness) {
	t.Helper()
	const checked = "String(document.querySelector('#r').checked)"
	var atCard string
	asked := len(s.card.asked)
	s.card.open = func() *tools.SignInAnswer {
		atCard = rememberFixtureValue(t, s, checked)
		return answered(tools.SignInAnswered, "")()
	}
	approved := rememberWait(t, s)
	require.False(t, approved.IsError, approved.ForLLM)
	require.Len(t, s.card.asked, asked+1, "the new tab still shows the approval card")
	require.Equal(t, "false", atCard, "the opener's sign-in does not let the new tab tick")
	require.Equal(t, "false", rememberFixtureValue(t, s, checked))
	require.NotContains(t, decodeJSON(t, approved.ForLLM), "ticked")
	for _, event := range h.eventsNamed(t, audit.EventBrowserAction) {
		details, ok := event["details"].(map[string]any)
		require.True(t, ok, "browser action details are present")
		require.NotEqual(t, "omnipus_tick_remember_device", details["action"], "there is no audit entry for a tick")
	}
}
