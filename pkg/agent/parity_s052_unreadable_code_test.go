package agent

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
)

// S-052.34: the page accepts the write but its value getter throws afterwards.
// Only the external page is changed. The real card, answer, fill and read-back
// paths must report M-121 and refuse the card, never certify an unread field.
func TestParity_S052_34_CodeFieldUnreadableAfterTyping_M121_CardRefused(t *testing.T) {
	e := step52Start(t)
	sid := e.w.chatSession(t)
	e.w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-34-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code")))}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-34-ask", "enter the code the website sent")}},
		{Content: "The field could not be checked.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid, "finish the sign-in")
	card := step52WaitCard(t, e, sid)
	tab, err := e.w.al.BrowserManagers()[0].SessionContext(context.Background(), e.w.keyText()+"/session:"+sid)
	require.NoError(t, err, "fixture: reach the real asking page")
	ctx, cancel := context.WithTimeout(tab, 10*time.Second)
	defer cancel()
	yes := true
	installed, err := chromedp.Call(ctx, runtime.Evaluate, runtime.EvaluateParams{
		Expression: `(function () {
  var field = document.getElementById('code');
  if (!field || field.value !== '') return false;
  window.s05234Writes = 0; window.s05234ReadFailures = 0;
  field.addEventListener('input', function () {
    window.s05234Writes++;
    Object.defineProperty(this, 'value', {configurable: true, get: function () {
      window.s05234ReadFailures++; throw new Error('test page refuses a read');
    }});
  }, {once: true});
  return true;
})()`, ReturnByValue: &yes,
	})
	require.NoError(t, err, "fixture: install the post-write read failure")
	require.Nil(t, installed.ExceptionDetails)
	require.NotNil(t, installed.Result)
	require.Equal(t, "true", string(installed.Result.Value), "fixture: the empty real code field was armed")

	_, answerErr := step52AnswerCode(e, card, step52Owner(t, e, sid), "481516")
	require.Eventually(t, func() bool {
		return e.w.provider.resultForCall(sid, "s052-34-ask") != ""
	}, 30*time.Second, 25*time.Millisecond, "the answered call returns its own result")
	inspectCtx, inspectCancel := context.WithTimeout(tab, 10*time.Second)
	defer inspectCancel()
	observed, err := chromedp.Call(inspectCtx, runtime.Evaluate, runtime.EvaluateParams{
		Expression: `({wroteOnceThenReadFailed: window.s05234Writes === 1 && window.s05234ReadFailures > 0,
  rememberStillChecked: document.querySelector('input#remember[type="checkbox"]')?.checked === true})`, ReturnByValue: &yes,
	})
	require.NoError(t, err, "fixture: inspect the write, read failure, and device checkbox")
	require.Nil(t, observed.ExceptionDetails)
	require.NotNil(t, observed.Result)
	require.JSONEq(t, `{"wroteOnceThenReadFailed":true,"rememberStillChecked":true}`, string(observed.Result.Value),
		"the real write preceded the forced read failure, and the checkbox remains present and checked")
	result := e.w.provider.resultForCall(sid, "s052-34-ask")
	parityFireNoSecretIn(t, "S-052.34 result", result, "481516")
	parityFireNoSecretIn(t, "S-052.34 model requests", e.w.provider.promptsJSON(), "481516")
	require.Equal(t, "browser_type: the field could not be read afterwards. It is not known whether it holds the code"+
		"\nticked: \"Remember this device\"", talk51Unframed(t, result),
		"S-052.34: exact M-121 and the retained tick, not a write refusal or a successful fill")
	require.Equal(t, "refused", step52State(t, e, sid, card.RequestId), "S-052.34: an unread field cannot certify the card")
	require.Error(t, answerErr, "S-052.34: the submitted code is not certified as filled")
}
