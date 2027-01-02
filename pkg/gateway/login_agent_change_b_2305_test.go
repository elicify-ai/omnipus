package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/tests/browserpages"
	"github.com/stretchr/testify/require"
)

// Part B: a login card says yes for the agent the task had when the card was
// raised. After the task is given to another agent, a yes is refused (409),
// nothing is saved, the waiting browser_type ends with M-56, and the model's
// following click submits an empty password field.
func TestLoginAgentChangedWhileCardOpen_B_RefusesYesAndReportsM56(t *testing.T) {
	t.Setenv("OMNIPUS_BROWSER_TEST_CHROME", heldWireChrome(t))
	pages := browserpages.Start(t)
	model := loginBrowserScript2305(pages)
	// Setup: with the task Auto off, browser_type is Allow so that only
	// the website-login check asks.
	h := loginModeHarness2305(t, model, "allow")
	site, err := credentials.WebsiteOf(pages.MainURL("/login"))
	require.NoError(t, err)
	seedWaitLogin2305(t, h.api.credStore, l11263Agent, site, "first")
	id := fireLoginTask2305(t, h)
	chat := h.awaitTaskRunSession(t, id)
	// Wait for the login page to load before waiting for the card: on a fresh
	// machine the first Chrome start can take more than 15 seconds, and this
	// separate wait (up to 90 seconds) covers Chrome starting; the card wait
	// below keeps its 15 seconds.
	awaitLoginPageOpen2305(t, model)
	card := awaitTaskCard2305(t, h, model, "2305-login-fill", "browser_type")
	h.requireApprovalFrameTargets(t, card, chat, "login card belongs to the task's chat")
	requireLoginOffer2305(t, h, chat, card.ApprovalID)
	assertPasswordField2305(t, h, chat, pages.MainURL("/login"), false)
	require.Empty(t, pages.Of("login"), "the page has no submission before approval")
	assertLoginApproval2305(t, h, id, "", task.StatusInProgress)

	p := patchTask(t, h.api, id, fmt.Sprintf(`{"agent_id":%q}`, l11263Leaf))
	require.Equal(t, http.StatusOK, p.Code, "the task can be given to another agent: %s", p.Body.String())
	tk, err := h.api.taskStore.Get(id)
	require.NoError(t, err)
	require.Equal(t, l11263Leaf, tk.AgentID, "the task now belongs to the other agent")
	require.Len(t, h.reg.pendingApprovals(), 1, "the card is still open after the reassignment")
	require.Equal(t, card.ApprovalID, h.reg.pendingApprovals()[0].ApprovalID)
	requireLoginOffer2305(t, h, chat, card.ApprovalID)
	assertPasswordField2305(t, h, chat, pages.MainURL("/login"), false)
	require.Empty(t, pages.Of("login"), "reassignment alone types nothing and submits nothing")

	resp := answerLoginCard2305(h, card.ApprovalID, "allow_once", false)
	require.Equal(t, http.StatusConflict, resp.Code, "%s", resp.Body.String())
	var errBody gen.ErrorResponse
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &errBody))
	require.Equal(t, "This task got another agent after this request. Nothing was saved.", errBody.Error)

	// The waiting fill call is released with M-56, then the scripted click
	// submits the form with the password field still empty.
	fill := requireToolReceipt2305(t, model, "2305-login-fill")
	want := fmt.Sprintf("browser_type: the login %q for %s is not approved for this task, so nothing was typed. A person can approve it in the task's Calendar entry under \"Website logins\". Do not try again; report this.", "Main account", site)
	require.Contains(t, fill, want, "the refused card ends the waiting browser_type with M-56")
	requireToolReceipt2305(t, model, "2305-login-submit")
	assertLoginPageSubmission2305(t, pages, false, 1)
	assertLoginApproval2305(t, h, id, "", "")
	require.Empty(t, h.reg.pendingApprovals(), "the refused card is no longer open")
	require.Empty(t, reconnect2305Snapshot(t, h, chat), "a reconnect shows no open card")
	assertPasswordField2305(t, h, chat, pages.MainURL("/login"), false)
	require.Equal(t, 0, countLoginFills2305(t, h, chat), "the login field was never typed")
}
