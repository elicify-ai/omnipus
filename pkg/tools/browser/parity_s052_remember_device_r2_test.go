package browser

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Round 2e: verify the tick on the one matching box in the rebuilt code form.
// This does not make it safe to type the person's code into a replaced field.
func TestParity_S052_R2_RebuiltCodeFormKeepsReportedTick(t *testing.T) {
	const startForm = `<form id="verify-code">`
	s := newSignInTest(t, startForm+rememberCodeField+rememberBox("r", rememberDeviceName, "")+`</form>`+
		`<template id="replacement">`+startForm+rememberCodeField+rememberBox("r", rememberDeviceName, "checked")+`</form></template>`+
		rememberEvents+`<script>
  const originalForm = document.querySelector('#verify-code');
  const originalCode = originalForm.querySelector('[data-code]');
  const originalBox = originalForm.querySelector('#r');
  originalBox.onchange = () => {
    if (!originalBox.checked) return;
    originalForm.replaceWith(document.querySelector('#replacement').content.cloneNode(true));
    events.push('form-rebuilt');
  };
</script>`)
	res := rememberFill(t, s)
	require.Equal(t, "box:r,form-rebuilt", s.eval(t, "events.join()"), "one tick rebuilt the form; no code input event followed")
	require.Equal(t, "false|false|false|1|true|true|1|true||", s.eval(t, `(() => {
  const form = document.querySelector('#verify-code');
  const code = form.querySelector('[data-code]');
  const box = form.querySelector('#r');
  return [originalForm.isConnected, originalBox.isConnected, originalCode.isConnected,
    document.querySelectorAll('#verify-code').length, form !== originalForm, code !== originalCode,
    form.querySelectorAll('input[type=checkbox]').length, box.checked, originalCode.value, code.value].join('|');
})()`), "the new form uniquely keeps the tick, but neither code field received the code")
	require.True(t, res.IsError, "replacing the code field still refuses to type")
	require.NotEmpty(t, s.card.closed, "the code card was closed")
	require.Equal(t, tools.SignInPageChanged, s.card.closed[0], "the original field can no longer receive the code")
	require.Contains(t, res.ForLLM, "the page has changed since the card was shown", "the reason for refusal is preserved")
	require.NotContains(t, res.ForLLM, "could not tick", "the unambiguous replacement kept the checkbox tick")
	require.NotContains(t, res.ForLLM, testCode, "the refusal does not echo the code")
	newPageR1RememberTickOnRefusal(t, res)
}

// Chief Architect follow-up, like S-052.112: a bare '30 min' suffix is not a
// supported duration phrase. This guard is expected to pass on the old code.
func TestParity_S052_R2_StaySignedIn30MinIsNotTicked(t *testing.T) {
	const label = "Stay signed in 30 min"
	s := newSignInTest(t, `<form>`+rememberCodeField+rememberBox("s", label, "")+`</form>`+rememberEvents)
	require.Equal(t, label, s.eval(t, "document.querySelector('label').innerText"), "there is one box with the exact unsupported wording")
	got := requireRememberFilled(t, rememberFill(t, s))
	require.Equal(t, testCode, s.eval(t, "document.querySelector('#code').value"), "the full code still goes in")
	require.Equal(t, "code:4", s.eval(t, "events.join()"), "no checkbox change preceded the code")
	require.Equal(t, "0", s.eval(t, rememberChecked), "the only box stays unchecked")
	requireRememberName(t, got, "")
}
