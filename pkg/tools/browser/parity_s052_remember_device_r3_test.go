package browser

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestParity_S052_R3_TickedNamesakeInOtherFormDoesNotCount(t *testing.T) {
	s := newSignInTest(t, `<form id="code-form">`+rememberCodeField+rememberBox("r", rememberDeviceName, "")+`</form>
<form id="other-form"></form>`+rememberEvents+`<script>
const code = document.querySelector('#code');
const codeForm = code.form;
const originalBox = document.querySelector('#r');
const otherForm = document.querySelector('#other-form');
originalBox.onchange = () => {
  if (!originalBox.checked) return;
  originalBox.closest('label').remove();
  otherForm.innerHTML = '`+rememberBox("other-box", rememberDeviceName, "checked")+`';
  events.push('other-form-rebuilt');
};
</script>`)
	res := rememberFill(t, s)
	require.Equal(t, "box:r,other-form-rebuilt,code:4", s.eval(t, "events.join()"), "the original click created the decoy before input")
	require.Equal(t, "true|true|true|true|0|true|true|"+rememberDeviceName+"|"+testCode, s.eval(t, `(() => {
  const replacement = otherForm.querySelector('#other-box');
  return [code.isConnected, code.form === codeForm, codeForm === document.querySelector('#code-form'),
    !originalBox.isConnected, codeForm.querySelectorAll('input[type=checkbox]').length,
    replacement.checked, replacement.form !== codeForm, replacement.labels[0].textContent, code.value].join('|');
})()`), "the code went to the original field and form; only the different form has a freshly checked namesake")
	requireRememberName(t, requireRememberFilled(t, res), "")
}

func TestParity_S052_R3_DocumentReplacedAtCodeFocusDoesNotReportTick(t *testing.T) {
	s := newSignInTest(t, "")
	// Remove the code document synchronously at focus. An iframe allows that
	// removal to finish before Chrome can receive a command to type. Merely
	// assigning location in a focus handler would race the next input.
	s.pages.serveAt(t, "/r3-code", `<!doctype html><form>`+rememberCodeField+rememberBox("r", rememberDeviceName, "")+`</form><script>
const evidence = parent.codeEvidence;
const code = document.querySelector('#code');
const box = document.querySelector('#r');
const nativeChecked = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'checked').get;
Object.defineProperty(box, 'checked', {get() {
  const checked = nativeChecked.call(this);
  if (evidence.clicked && checked) evidence.readWhileChecked = true;
  return checked;
}});
box.addEventListener('change', () => { evidence.clicked = nativeChecked.call(box); });
code.addEventListener('input', () => { evidence.oldInputs++; });
code.addEventListener('focus', () => {
  evidence.atFocus = [evidence.clicked, evidence.readWhileChecked, nativeChecked.call(box), code.value].join('|');
  const next = parent.document.createElement('iframe');
  next.id = 'code-frame';
  next.src = '/r3-next';
  frameElement.replaceWith(next);
}, {once: true});
</script>`)
	s.pages.serveAt(t, "/r3-next", `<!doctype html>`+rememberCodeField+`<script>
const evidence = parent.codeEvidence;
document.querySelector('#code').addEventListener('input', () => { evidence.newInputs++; });
const ready = parent.document.createElement('p');
ready.id = 'replacement-ready';
ready.textContent = 'The next code page is ready';
parent.document.body.append(ready);
</script>`)
	s.open(t, `<script>window.codeEvidence = {clicked:false, readWhileChecked:false, oldInputs:0, newInputs:0};</script>
<iframe id="code-frame" src="/r3-code"></iframe>
<script>const originalFrame = document.querySelector('#code-frame');</script>`)
	require.Equal(t, "false", s.eval(t, `String(originalFrame.contentDocument.querySelector('#r').checked)`),
		"the original document and its unchecked box were loaded before entering the code")
	s.card.open = answered(tools.SignInAnswered, testCode)
	res := parityExec(t, s.registry, "browser_type", askCode(nil))

	view, cancel := context.WithTimeout(newPageEvidenceTab(t, s.mgr), newPageFixtureWait)
	defer cancel()
	require.NoError(t, runTab(view, tabStep(chromedp.WaitVisible(chromedp.CSS("#replacement-ready")))),
		"the replacement document loaded for real")
	require.Equal(t, "true|true|true|", s.eval(t, "codeEvidence.atFocus"), "the tick was read as held before focus, when the code field was still empty")
	require.Equal(t, 1, s.pages.visitCount("/r3-next"), "Chrome requested the new document exactly once")
	require.Equal(t, "true|true|/r3-next|0|0||true", s.eval(t, `(() => {
  const replacement = document.querySelector('#code-frame');
  const doc = replacement.contentDocument;
  return [!originalFrame.isConnected, originalFrame.contentDocument === null,
    replacement.contentWindow.location.pathname, codeEvidence.oldInputs, codeEvidence.newInputs,
    doc.querySelector('#code').value, !doc.querySelector('input[type=checkbox]')].join('|');
})()`), "the old document is gone, the new one has no checkbox, and neither saw a character")
	require.True(t, res.IsError, "losing the code document before typing is a refusal: %s", res.ForLLM)
	require.Len(t, s.card.asked, 1, "the refusal occurs after the person supplied the code")
	require.NotContains(t, res.ForLLM, testCode, "the refusal never echoes the code")
	require.NotContains(t, res.ForLLM, "ticked:", "a box in a document known to be gone must not be reported")
	require.NotContains(t, res.ForLLM, `"ticked"`, "the same rule holds if the result is structured")
}
