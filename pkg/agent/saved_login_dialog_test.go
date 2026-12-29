package agent

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// A page that repeats the typed password in a dialog: the agent learns of the
// dialog, and the password is masked wherever the result goes, also when nothing
// put it on the masking list before it is typed.
func TestSavedLogin_DialogThatRepeatsThePassword(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body>
<input id="pw" type="password" oninput="alert('You typed ' + this.value + ' here')"></body></html>`))
	}))
	t.Cleanup(server.Close)
	site, err := credentials.WebsiteOf(server.URL)
	require.NoError(t, err)

	fromACard := func(t *testing.T, w *parityFireWorld) string { return w.cardLogin(t, site) }
	// Saved earlier, and nothing has put the password on the masking list.
	notOnTheList := func(t *testing.T, w *parityFireWorld) string {
		receipt, err := w.store.CommitCard("earlier-login", "earlier-chat", []credentials.CardValue{{
			BaseName: "earlier_login",
			Recipient: credentials.CardRecipient{
				Kind: credentials.KindWebsiteLogin, WorkspaceID: testHarnessWorkspaceMembershipID, AgentID: "mia",
				Site: site, Label: "Main account", Field: "password",
			},
			Value: browserpages.LoginPassword, Username: browserpages.LoginUser,
		}}, time.Now())
		require.NoError(t, err)
		require.Contains(t, w.al.GetConfig().FilterSensitiveData("typed "+browserpages.LoginPassword),
			browserpages.LoginPassword, "the list is fresh")
		return receipt.References[0]
	}
	for _, saved := range []struct {
		name string
		save func(*testing.T, *parityFireWorld) string
	}{{"not_on_the_masking_list", notOnTheList}, {"from_a_card", fromACard}} {
		t.Run(saved.name, func(t *testing.T) {
			w := newParityFireLoop(t, true)
			w.al.GetConfig().Tools.FilterSensitiveData = true // as shipped
			w.al.GetConfig().Agents.List[0].Name = "Mia"      // a card names its agent
			logged := parityFireLogCapture(t)
			w.allow(t, "browser_navigate", "browser_type", "goal_claim")
			readAudit := parityS022Audit(t, w.al)
			const taskID = "saved-login-dialog"
			criteria := []task.AcceptanceCriterion{behaviorCriterion("the saved login was typed", "browser_type")}
			w.taskWithGoal(t, taskID, criteria, criteria)
			w.approveLogin(t, taskID, saved.save(t, w), site)
			sessionID := w.startTask(t, taskID)
			w.provider.setScript(sessionID, []providers.LLMResponse{
				{ToolCalls: []providers.ToolCall{autoToolCall("dialog-open", "browser_navigate", fmt.Sprintf(`{"url":%q}`, server.URL))}},
				{ToolCalls: []providers.ToolCall{autoToolCall("dialog-type", "browser_type", `{"selector":"#pw","saved_login":"password"}`)}},
				{ToolCalls: []providers.ToolCall{autoToolCall("dialog-claim", "goal_claim",
					`{"status":"blocked","evidence":"the saved login was typed and the dialog was checked"}`)}},
				{Content: "done", FinishReason: "stop"},
			})
			_ = waitForUnattendedRunEnd(t, w.al, taskID)

			result := w.provider.resultForCall(sessionID, "dialog-type")
			parityFireNoSecretIn(t, "the result of browser_type", result, browserpages.LoginPassword)
			require.Contains(t, result, "alert dialog saying")
			require.Contains(t, result, "You typed [FILTERED] here")
			w.sweepPassword(t, logged, readAudit(), browserpages.LoginPassword, "a dialog that repeats the password")
		})
	}
}
