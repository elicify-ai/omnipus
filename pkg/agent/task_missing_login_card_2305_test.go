package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

func TestPersonStartedTask_RequestsMissingWebsiteLogin(t *testing.T) {
	const callID = "task-login-request"
	ask := func(site string) providers.LLMResponse {
		return browserAttendanceCall2305(callID, "request_secret", fmt.Sprintf(`{"website":%q,"purpose":%q}`, site, parityFireCardPurpose))
	}

	t.Run("person_answers_in_run_chat", func(t *testing.T) {
		e := step52Start(t)
		al := e.w.al
		main, err := al.GetSessionStore().GetOrCreateMainSessionOwned(testHarnessWorkspaceMembershipID, "mia", "test-person")
		require.NoError(t, err)
		sid := browserAttendanceTask2305(t, e, "person", ask(e.site))
		meta, err := al.GetSessionStore().GetMeta(sid)
		require.NoError(t, err)
		require.Equal(t, main.ID, meta.ParentSessionID, "exercise a run attached to an agent's main chat")

		var cards []gen.SessionStateSecretRequest
		var refusal string
		require.Eventually(t, func() bool {
			cards = al.SecretRequests().Snapshot("test-person", sid)
			refusal = e.w.provider.resultForCall(sid, callID)
			return len(cards) != 0 || refusal != ""
		}, 25*time.Second, 25*time.Millisecond, "the real request produces a card or a refusal")
		require.Empty(t, refusal, "the person-started task may ask for the login")
		require.Len(t, cards, 1, "one secure card in the task chat")
		card := cards[0]
		require.EqualValues(t, "pending", card.State)
		require.Equal(t, "website_login", card.Recipient.Kind)
		require.Equal(t, sid, card.SessionId)
		require.Nil(t, card.RootSessionId, "the card renders in the task's chat, not main")
		require.Empty(t, al.SecretRequests().Snapshot("test-person", main.ID))
		require.Empty(t, al.SecretRequests().Snapshot("other-person", sid))
		require.Equal(t, 1, e.w.provider.callCount(sid), "the task has not continued before Save secret")

		const answer = "The task continued after the login was saved."
		e.w.provider.setScript(sid, []providers.LLMResponse{{Content: answer, FinishReason: "stop"}})
		values := map[string]string{"username": browserpages.LoginUser, "password": browserpages.LoginPassword}
		submitted, err := al.SecretRequests().Submit(card.RequestId, "test-person", gen.SecretSubmitRequest{Values: &values})
		require.NoError(t, err, "the person saves the login using the actual card")
		require.EqualValues(t, "submitted", submitted.Card.State)
		require.Len(t, submitted.Card.ReferenceNames, 1)
		step52WaitSavedCardFollowUp(t, e, sid, card.RequestId, answer)

		e.w.provider.mu.Lock()
		prompts := append([][]providers.Message(nil), e.w.provider.prompts[sid]...)
		e.w.provider.mu.Unlock()
		require.GreaterOrEqual(t, len(prompts), 2)
		followUp, err := json.Marshal(prompts[1])
		require.NoError(t, err)
		require.True(t, strings.Contains(string(followUp), "Secret request "+card.RequestId+" was submitted."),
			"the next model request carries this card's save notice")
		e.w.sweepPassword(t, e.logBuf, e.readAudit(), browserpages.LoginPassword, "website login saved from a task chat")
	})

	t.Run("helper_is_refused", func(t *testing.T) {
		e := step52Start(t)
		parent := e.w.chatSession(t)
		launcher := NewSteerLauncher(e.w.al)
		helper, err := launcher.Launch(t.Context(), steer.LaunchRequest{
			SteeringSessionID: parent, TargetAgentID: "mia", Task: "Check whether the site needs a login",
			Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: "task-login-helper"},
		})
		require.NoError(t, err, "launch a real helper of the same agent")
		e.w.provider.setScript(helper.SessionID, []providers.LLMResponse{
			ask(e.site), {Content: "The helper checked the login.", FinishReason: "stop"},
		})
		_, err = launcher.Dispatch(t.Context(), helper.SessionID, helper.Generation)
		require.NoError(t, err)
		require.Equal(t, "ask your parent to request a secret", browserAttendanceReceipt2305(t, e, helper.SessionID, callID))
		require.Empty(t, step52Snapshot(t, e, helper.SessionID))
		require.Empty(t, step52Snapshot(t, e, parent))
	})
}
