package browser

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	newPageR3Value           = "Tea for Ada"
	newPageR3ReadFailureNote = "was filled, but what it shows now could not be read. Look at the page."
	newPageR3ReadFailure     = "site could not read recipient"
	newPageR3ReadDialog      = "Confirm recipient?"
)

// The getter reads native state through a separate path in the witness. The
// site reacts only to a readback after an actual input, never to preflight.
func newPageR3UnreadableField(onRead string) string {
	return `<form><input id="recipient" name="recipient"></form><script>
const recipient = document.querySelector('#recipient');
const nativeRecipient = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').get;
const deliveries = [];
let failedRead = '';
recipient.addEventListener('input', () => deliveries.push(nativeRecipient.call(recipient)));
Object.defineProperty(recipient, 'value', {get() {
  if (!deliveries.length) return nativeRecipient.call(this);
  failedRead = '` + newPageR3ReadFailure + `';
  ` + onRead + `
  throw new Error(failedRead);
}});
</script>`
}

func TestNewPage_R3_FormHandoverKeepsFilledAndUnreadableNote(t *testing.T) {
	notices := captureHandoverNotices(t)
	cfg := parityCfg(t)
	cfg.LiveViewEnabled, cfg.TakeControlEnabled = true, true
	reg := tools.NewToolRegistry()
	mgr := registerToolsForTestAs(t, reg, cfg, security.NewSSRFChecker([]string{"127.0.0.1"}),
		func(m *BrowserManager) ManagerResolver { return newFixedResolver(m) })
	ctx := s027PermittedCtx(t.Name())
	base, _ := newPageSite(t, map[string]http.HandlerFunc{
		"/form": newPageHTML("Delivery form", newPageR3UnreadableField(`
		  recipient.form.hidden = true;
		  const check = document.createElement('div');
		  check.id = 'person-check';
		  check.className = 'geetest_panel_box';
		  check.textContent = 'Please prove that a person is there';
		  check.style.height = '80px';
		  document.body.append(check);`)),
	})
	newPageOpen(t, reg, ctx, base+"/form")
	tab := newPageEvidenceTab(t, mgr)
	res := reg.Execute(ctx, "browser_type", map[string]any{
		"fields": []any{map[string]any{"selector": "#recipient", "text": newPageR3Value}},
	})

	require.Equal(t, "1|"+newPageR3Value+"|"+newPageR3Value+"|"+newPageR3ReadFailure+"|true|Please prove that a person is there",
		newPageR3DOM(t, tab, `[deliveries.length, deliveries[0], nativeRecipient.call(recipient), failedRead,
		  recipient.form.hidden, document.querySelector('#person-check')?.textContent].join('|')`),
		"one native input survived; the failed read, not a timer, revealed the human check")
	require.False(t, res.IsError, "handover is not a failed tool call: %s", res.ForLLM)
	require.Equal(t, testTranscriptSessionID, receiveHandoverNotice(t, notices).ChatSessionID)
	require.Contains(t, res.ForLLM, wantAskedToAnswerCheck)
	require.Contains(t, res.ForLLM, "\nfield 1 (\"#recipient\"): filled", "handover does not undo the delivered input")
	require.NotContains(t, res.ForLLM, "but it shows something else", "there is no readback to report")
	require.Contains(t, res.ForLLM, "Field 1 "+newPageR3ReadFailureNote, "M-153 must survive handover")
}

func TestNewPage_R3_SingleFieldDialogKeepsFilledAndUnreadableNote(t *testing.T) {
	reg, mgr := parityRegistry(t)
	ctx := testsBaseAgentCtx(t.Name())
	base, _ := newPageSite(t, map[string]http.HandlerFunc{
		"/form": newPageHTML("Delivery form", newPageR3UnreadableField(`confirm('`+newPageR3ReadDialog+`');`)),
	})
	newPageOpen(t, reg, ctx, base+"/form")
	tab := newPageEvidenceTab(t, mgr)
	res := reg.Execute(ctx, "browser_type", map[string]any{"selector": "#recipient", "text": newPageR3Value})

	// Only the value getter after a real input can open this dialog. Dismiss
	// it after the type result returns to inspect the unchanged native value.
	dialog := mgr.PendingDialogOnTab(testSessionID, tab)
	require.NotNil(t, dialog, "Chrome really opened the dialog during readback")
	require.Equal(t, newPageR3ReadDialog, dialog.Message)
	closed := answerNewPageDialog(reg, ctx, false)
	require.False(t, closed.IsError, "the independent read can proceed after dismissal: %s", closed.ForLLM)
	require.Equal(t, false, decodeFirstJSON(t, closed.ForLLM)["accepted"])
	require.Equal(t, "1|"+newPageR3Value+"|"+newPageR3Value+"|"+newPageR3ReadFailure,
		newPageR3DOM(t, tab, `[deliveries.length, deliveries[0], nativeRecipient.call(recipient), failedRead].join('|')`),
		"the value was delivered once and its readback reached the refusing site getter")

	require.False(t, res.IsError, "the dialog did not undo the type: %s", res.ForLLM)
	got := decodeFirstJSON(t, res.ForLLM)
	require.Equal(t, true, got["success"], "the single field was filled, not left unfinished")
	require.Contains(t, got["dialog"], `confirm dialog saying "`+newPageR3ReadDialog+`"`, "the original dialog outcome is kept")
	require.NotContains(t, got, "shows", "the result must not invent a value it could not read")
	require.Equal(t, "The field "+newPageR3ReadFailureNote, got["note"], "exact single-field M-153 alongside the dialog")
}
