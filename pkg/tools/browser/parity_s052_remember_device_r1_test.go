package browser

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// S-052.117: only fields actually used for the code are exempt from
// the separate password veto. Two adjacent fields cannot be six code boxes.
func TestParity_S052_R1_AdjacentPasswordPreventsTick(t *testing.T) {
	s := newSignInTest(t, `<style>#code,#password { width: 10em; height: 2em; box-sizing: border-box }</style>
<form><input data-code id="code" maxlength="6" autocomplete="one-time-code"><input id="password" type="password">`+
		rememberBox("r", rememberDeviceName, "")+`</form>`+rememberEvents)
	require.Equal(t, "true:true:true", s.eval(t, `(() => {
  const code = document.querySelector('#code'), password = document.querySelector('#password');
  const a = code.getBoundingClientRect(), b = password.getBoundingClientRect();
  return [code.nextElementSibling === password, a.width === b.width, a.height === b.height].join(':');
})()`), "the password is the adjacent, same-size field")
	got := requireRememberFilled(t, rememberFill(t, s))
	require.Equal(t, testCode+"|", s.eval(t, "code.value + '|' + document.querySelector('#password').value"), "only the code field is filled")
	require.Equal(t, "code:4", s.eval(t, "events.join()"), "the page received no checkbox click")
	require.Equal(t, "0", s.eval(t, rememberChecked), "the device box stays off")
	requireRememberName(t, got, "")
}

// S-052.118: clicking a box that stays checked counts even if the site now
// disables the same control to prevent further changes.
func TestParity_S052_R1_DisabledAfterClickStillReportsTick(t *testing.T) {
	s := newSignInTest(t, `<form>`+rememberCodeField+rememberBox("r", rememberDeviceName, "")+`</form>`+rememberEvents+`<script>
  document.querySelector('#r').onchange = e => { e.currentTarget.disabled = true; };
</script>`)
	got := requireRememberFilled(t, rememberFill(t, s))
	require.Equal(t, testCode, s.eval(t, "code.value"))
	require.Equal(t, "box:r,code:4", s.eval(t, "events.join()"), "only the original box was clicked before the code")
	require.Equal(t, "true:true", s.eval(t, "r.checked + ':' + r.disabled"), "the original box remains checked and is disabled")
	requireRememberName(t, got, rememberDeviceName)
	require.NotContains(t, got, "note", "a retained tick is not M-149")
}

// S-052.119: the clicked element is still present; its namesake does not
// count when the original loses its tick.
func TestParity_S052_R1_NamesakeCannotStandInForOriginalTick(t *testing.T) {
	s := newSignInTest(t, `<form>`+rememberCodeField+rememberBox("r", rememberDeviceName, "")+
		`<div id="second" hidden>`+rememberBox("other", rememberDeviceName, "checked")+`</div></form>`+rememberEvents+`<script>
  const original = document.querySelector('#r');
  original.onchange = () => {
    original.checked = false;
    document.querySelector('#second').hidden = false;
    events.push('namesake-visible');
  };
</script>`)
	got := requireRememberFilled(t, rememberFill(t, s))
	require.Equal(t, testCode, s.eval(t, "code.value"))
	require.Equal(t, "box:r,namesake-visible,code:4", s.eval(t, "events.join()"), "the original click revealed the namesake before typing")
	require.Equal(t, "true:false:true:false", s.eval(t, "[original.isConnected, original.checked, other.checked, second.hidden].join(':')"),
		"the original is present and unticked; the visible namesake is ticked")
	requireRememberName(t, got, "")
	require.Equal(t, rememberTickFailureNote, got["note"], "M-149 reports the original tick that did not hold")
}

// S-052.120: the already-on device choice blocks a lower-priority new tick
// even when the site has disabled the device box.
func TestParity_S052_R1_CheckedDisabledDeviceBlocksStaySignedIn(t *testing.T) {
	s := newSignInTest(t, `<form>`+rememberCodeField+rememberBox("r", rememberDeviceName, "checked disabled")+
		rememberBox("s", "Stay signed in", "")+`</form>`+rememberEvents)
	got := requireRememberFilled(t, rememberFill(t, s))
	require.Equal(t, testCode, s.eval(t, "code.value"))
	require.Equal(t, "code:4", s.eval(t, "events.join()"), "no checkbox changed")
	require.Equal(t, "10", s.eval(t, rememberChecked), "the device choice stays on and Stay signed in stays off")
	require.Equal(t, "true", s.eval(t, "String(r.disabled)"), "the pre-checked device control is disabled")
	requireRememberName(t, got, "")
}

// S-052.121: closing the approval card is independent of the earlier tick.
func TestParity_S052_R1_CancelledApprovalStillReportsTick(t *testing.T) {
	s := newSignInTest(t, rememberBox("r", rememberDeviceName, "")+`<p id="approved" hidden>Ready</p>`+rememberEvents)
	rememberTypeStoredLogin(t, s)
	s.card.open = func() *tools.SignInAnswer {
		s.eval(t, "events.push('card:' + Number(r.checked)); 'card'")
		return answered(tools.SignInCancelled, "")()
	}
	res := rememberWait(t, s)
	require.Len(t, s.card.asked, 1, "one approval card was shown")
	require.False(t, s.card.asked[0].Field, "the approval card did not ask for a code")
	require.Equal(t, "box:r,card:1", s.eval(t, "events.join()"), "the device was already checked when the card opened")
	require.Equal(t, "1", s.eval(t, rememberChecked), "closing the card did not undo the tick")
	require.True(t, res.IsError, "the approval did not complete")
	require.Contains(t, res.ForLLM, "the person closed the card, so nothing was entered.", "M-103: the cancellation remains visible")
	newPageR1RememberTickOnRefusal(t, res)
}

// S-052.122: changing the input to a rejection marker triggers M-120. The
// witness sees the normal input event before the page replaces the value.
func TestParity_S052_R1_RefusedCodeStillReportsTick(t *testing.T) {
	s := newSignInTest(t, `<form>`+rememberCodeField+rememberBox("r", rememberDeviceName, "")+`</form>`+rememberEvents+`<script>
  document.querySelector('#code').addEventListener('input', e => {
    events.push('refused');
    e.target.value = 'rejected';
  });
</script>`)
	res := rememberFill(t, s)
	require.Equal(t, "box:r,code:4,refused", s.eval(t, "events.join()"), "the tick preceded the input that the site rejected")
	require.Equal(t, "rejected", s.eval(t, "code.value"), "the site replaced the submitted code")
	require.Equal(t, "1", s.eval(t, rememberChecked), "refusing the code did not undo the tick")
	require.True(t, res.IsError, "typing a rejected code is not success")
	require.Contains(t, res.ForLLM, "the field does not hold the person's code", "M-120: the site did not keep the code")
	require.NotContains(t, res.ForLLM, testCode, "even the refusal does not echo the code")
	newPageR1RememberTickOnRefusal(t, res)
}

func newPageR1RememberTickOnRefusal(t *testing.T, res *tools.ToolResult) {
	t.Helper()
	// An error result can serialize its field in JSON or on a named line.
	require.Regexp(t, `(?:"ticked"\s*:\s*"Remember this device"|(?m:^ticked:\s*(?:"Remember this device"|Remember this device)\s*$))`,
		res.ForLLM, "the original tick is named separately from the later refusal")
}
