package browser

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// S-050.47: the server starts no response until the caller has
// returned (standalone) or the next step starts (batch). This forces the
// deadline without depending on a narrow interval between two timers.
func TestNewPage_R1_LateFormStillReportsFilledFields(t *testing.T) {
	reg, _ := parityRegistryPageLimit(t, 4*time.Second)
	ctx := newPageR1FormContext(t)
	base, events, posted, release := newPageR1LateForm(t)
	newPageOpen(t, reg, ctx, base+"/form")
	res := reg.Execute(ctx, "browser_type", newPageR1Fields())
	newPageR1CheckPost(t, events, posted)
	release()
	wantNewPageText(t, reg, ctx, "#receipt", "Order received")
	wantNewPageFormOnce(t, events)
	require.False(t, res.IsError, "all inputs went out before the response deadline: %s", res.ForLLM)
	newPageR1CheckFilled(t, res.ForLLM)
}

// S-050.48: the next step reads the late receipt; only the sender reports M-89.
func TestNewPage_R1_LateFormStepIsDoneAndNextStepReads(t *testing.T) {
	reg, _ := parityRegistryPageLimit(t, 4*time.Second)
	ctx := newPageR1FormContext(t)
	base, events, posted, release := newPageR1LateForm(t)
	newPageOpen(t, reg, ctx, base+"/form")
	runner := &newPageR1ReceiptRunner{a25StepRunner: a25StepRunner{registry: reg}, beforeRead: release}
	res := reg.Execute(WithStepRunner(ctx, runner), "browser_steps", map[string]any{"steps": []any{
		newPageStep("browser_type", newPageR1Fields()),
		newPageStep("browser_get_text", map[string]any{"selector": "#receipt"}),
	}})
	newPageR1CheckPost(t, events, posted)
	require.False(t, res.IsError, "the batch must not stop because the already-sent form is late: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "browser_steps: 2 of 2 steps are done.")
	_, steps, ok := strings.Cut(res.ForLLM, "\n1. browser_type: done\n")
	require.True(t, ok, "the sending step is done: %s", res.ForLLM)
	sender, reader, ok := strings.Cut(steps, "\n2. browser_get_text: done\n")
	require.True(t, ok, "the next step reads the eventual receipt: %s", res.ForLLM)
	newPageR1CheckFilled(t, sender)
	require.Equal(t, "Order received", decodeFirstJSON(t, reader)["text"])
	require.NotContains(t, reader, "page_change", "only the sending step owns the loading note")
	wantNewPageFormOnce(t, events)
}

type newPageR1ReceiptRunner struct {
	a25StepRunner
	beforeRead func()
}

func (r *newPageR1ReceiptRunner) RunStep(ctx context.Context, tool string, args map[string]any) StepResult {
	if tool == "browser_get_text" {
		r.beforeRead()
	}
	return r.a25StepRunner.RunStep(ctx, tool, args)
}

func newPageR1FormContext(t *testing.T) context.Context {
	t.Helper()
	return WithToolPermission(testsBaseAgentCtx(t.Name()), func(string, map[string]any) ToolPermission { return ToolPermitted })
}

func newPageR1Fields() map[string]any {
	return map[string]any{"fields": []any{
		map[string]any{"selector": "#name", "option": "Ada"},
		map[string]any{"selector": "#order", "option": "Tea"},
	}}
}

func newPageR1LateForm(t *testing.T) (string, func() []string, <-chan url.Values, func()) {
	t.Helper()
	ready := make(chan struct{})
	release := sync.OnceFunc(func() { close(ready) })
	posted := make(chan url.Values, 1)
	base, events := newPageActionSite(t, `<form method="post" action="/receipt">
<select id="name" name="name"><option>Pat</option><option>Ada</option></select>
<select id="order" name="order" onchange="this.form.requestSubmit()">
<option value="coffee">Coffee</option><option value="tea">Tea</option>
</select></form>`, func(w http.ResponseWriter, r *http.Request) {
		select {
		case posted <- r.PostForm:
		default: // newPageSite logs duplicate requests even when this channel is full.
		}
		select {
		case <-ready:
			newPageOrderReceipt(w, r)
		case <-r.Context().Done():
		}
	})
	t.Cleanup(release)
	return base, events, posted, release
}

func newPageR1CheckPost(t *testing.T, events func() []string, posted <-chan url.Values) {
	t.Helper()
	select {
	case values := <-posted:
		require.Equal(t, url.Values{"name": {"Ada"}, "order": {"tea"}}, values, "the server got both fields")
	case <-time.After(newPageFixtureWait):
		t.Fatal("the last field never submitted the form")
	}
	wantNewPageFormOnce(t, events)
}

func newPageR1CheckFilled(t *testing.T, text string) {
	t.Helper()
	got := decodeFirstJSON(t, text)
	require.Equal(t, true, got["success"], "the already-submitted inputs were successful")
	require.Equal(t, []any{
		map[string]any{"field": `"#name"`, "state": "filled"},
		map[string]any{"field": `"#order"`, "state": "filled"},
	}, got["fields"], "both fields are reported as filled")
	require.Equal(t, "This call was done, don't repeat it. The next page is still loading; your next call waits for it.",
		got["page_change"], "M-89 is on the sending result")
	require.NotContains(t, got, "new_page", "the receipt is still pending when the sending step finishes")
}

// S-050.49: the receipt is visible before the browser-level close,
// and the call's result is not decorated until after that close.
func TestNewPage_R1_ClosedReceiptTabReportsUnreadablePage(t *testing.T) {
	reg, mgr := parityRegistry(t)
	ctx := testsBaseAgentCtx(t.Name())
	base, events := newPageFormSite(t, `value="tea"`, newPageHTML(newPageThanks, `<p id="receipt">Order received</p>`))
	newPageOpen(t, reg, ctx, base+"/form")
	tab := newPageEvidenceTab(t, mgr)
	attached := chromedp.FromContext(tab)
	require.NotNil(t, attached)
	require.NotNil(t, attached.Target)
	var closed bool
	newPageR1AfterSend(t, mgr, func() {
		view, stop := context.WithTimeout(tab, newPageFixtureWait)
		defer stop()
		require.NoError(t, runTab(view, tabStep(chromedp.WaitVisible(chromedp.CSS("#receipt")))), "the real receipt committed before the tab closed")
		closeCtx, cancel := context.WithTimeout(ctx, newPageFixtureWait)
		defer cancel()
		_, err := cdp.Call(closeCtx, attached.Browser, target.CloseTarget, target.CloseTargetParams{TargetID: attached.Target.TargetID})
		require.NoError(t, err, "Chrome accepted the close on the receipt target")
		require.Eventually(t, func() bool {
			infos, err := cdp.Call(closeCtx, attached.Browser, target.GetTargets, target.GetTargetsParams{})
			if err != nil {
				return false
			}
			for _, info := range infos.TargetInfos {
				if info.TargetID == attached.Target.TargetID {
					return false
				}
			}
			return true
		}, newPageFixtureWait, 10*time.Millisecond, "the target is gone before result decoration")
		closed = true
	})
	res := newPageClick(reg, ctx, "#send")
	require.True(t, closed, "the receipt tab closed before the sending result was returned")
	wantNewPageFormOnce(t, events)
	got := newPageClickJSON(t, res)
	assert.NotRegexp(t, `(?i)\b(?:https?://|chrome(?:-error)?://)`, res.ForLLM, "the result must not invent or leak a destination")
	newPageR1CheckUnreadableNote(t, got)
}

// Pause the first call at the existing ended-watcher boundary, after its
// write lease is released but before result notes run. Neither the product
// tool nor any of its results is replaced. These rows run serially.
func newPageR1AfterSend(t *testing.T, mgr *BrowserManager, checkpoint func()) {
	t.Helper()
	original := callWatchers
	callWatchers = append(append([]callWatcher(nil), original...), callWatcher{
		ended: func(_ context.Context, call browserCall, result *tools.ToolResult) {
			if call.scope.mgr == mgr && call.tool == "browser_click" && call.args["selector"] == "#send" && result != nil && !result.IsError {
				checkpoint()
			}
		},
	})
	t.Cleanup(func() { callWatchers = original })
}

// S-050.50 adds the uncertainty result without changing the existing timed
// busy-script row. The endpoint is held until the tool confirms the answer.
func TestNewPageDialog_R1_BusyScriptReportsUnreadablePage(t *testing.T) {
	reg, _ := parityRegistry(t)
	ctx := testsBaseAgentCtx(t.Name())
	started, hold := make(chan struct{}, 1), make(chan struct{})
	release := sync.OnceFunc(func() { close(hold) })
	base, events := newPageSite(t, map[string]http.HandlerFunc{
		"/form": newPageHTML("Busy form", `<button id="send">Send</button>`+newPageDialogForm+newPageDialogScript+`
<script>
document.querySelector('#send').onclick = () => {
  if (confirm('Really send?')) {
    waitForPageWork('/work');
    document.querySelector('#state').textContent = 'Work finished';
  }
};
</script>`),
		"/work": func(w http.ResponseWriter, r *http.Request) {
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-hold:
				w.WriteHeader(http.StatusNoContent)
			case <-r.Context().Done():
			}
		},
	})
	t.Cleanup(release)
	openNewPageDialog(t, reg, ctx, base+"/form")
	turn, cancel := context.WithTimeout(ctx, newPageFixtureWait)
	defer cancel()
	res := answerNewPageDialog(reg, turn, true)
	select {
	case <-started:
	default:
		t.Fatal("the accepted script did not reach its synchronous work")
	}
	require.Equal(t, []string{"GET /form", "GET /work"}, events(), "the page was still on the in-progress request when the answer returned")
	release()
	wantNewPageText(t, reg, ctx, "#state", "Work finished")
	got := requireNewPageDialogAnswer(t, res, true, base+"/form")
	newPageR1CheckUnreadableNote(t, got)
}

func newPageR1CheckUnreadableNote(t *testing.T, got map[string]any) {
	t.Helper()
	assert.NotContains(t, got, "new_page", "the result must not name an unverified page")
	assert.Equal(t, "The page may have changed, but it could not be read. Look at it before you repeat anything.",
		got["page_change"], "the uncertainty note is exact without claiming a page definitely changed")
}

// S-050.51: two actual clicks in the same Chrome tab. The second click
// completes while the first call is paused immediately before its result notes.
func TestNewPage_R1_InterveningClickMakesEarlierPageUnreadable(t *testing.T) {
	reg, mgr := parityRegistry(t)
	ctx := testsBaseAgentCtx(t.Name())
	base, events := newPageSite(t, map[string]http.HandlerFunc{
		"/form": newPageHTML(newPageFormTitle, `<form action="/receipt" method="post">
<input name="order" value="tea"><button id="send">Send</button></form>`),
		"/receipt": newPageHTML(newPageThanks, `<a id="continue" href="/details">See details</a>`),
		"/details": newPageHTML("Order details", `<p id="details">This is the details page</p>`),
	})
	newPageOpen(t, reg, ctx, base+"/form")
	original := newPageEvidenceTab(t, mgr)
	var intervening *tools.ToolResult
	newPageR1AfterSend(t, mgr, func() {
		wantNewPageFormOnce(t, events)
		other, cancel := context.WithTimeout(ctx, newPageFixtureWait)
		defer cancel()
		intervening = newPageClick(reg, other, "#continue")
	})
	first := newPageClick(reg, ctx, "#send")
	require.NotNil(t, intervening, "the second call ran before the first result's page look")
	wantNewPageText(t, reg, ctx, "#details", "This is the details page")
	second := newPageClickJSON(t, intervening)
	wantNewPage(t, second, base+"/details", "Order details")
	require.Equal(t, []string{"GET /form", "POST /receipt order=tea", "GET /details"}, events(), "the first call sent once and the intervening call opened details")
	require.Same(t, chromedp.FromContext(original).Target, chromedp.FromContext(newPageEvidenceTab(t, mgr)).Target,
		"both clicks acted in the same real Chrome target")
	newPageR1CheckUnreadableNote(t, newPageClickJSON(t, first))
}

// S-050.52: the site's own readiness probe changes the address before the
// disabled button can receive a click. Nothing in the upload changes the DOM.
func TestNewPage_R1_UploadDoesNotClaimSiteNavigationBeforeInput(t *testing.T) {
	reg, home := parityAreaRegistry(t)
	ctx := testsBaseAgentCtx(t.Name())
	path := filepath.Join(home, "order.txt")
	require.NoError(t, os.WriteFile(path, []byte(newPageFormValue), 0o600))
	base, events := newPageSite(t, map[string]http.HandlerFunc{
		"/form": newPageHTML(newPageFormTitle, `<button id="picker" aria-disabled="true">Pick a file</button>
<input id="attachment" type="file" hidden>
<p id="witness">not probed</p>
<script>
const button = document.querySelector('#picker');
const input = document.querySelector('#attachment');
let clicks = 0, handoffs = 0, moved = false;
button.addEventListener('click', () => { clicks++; input.click(); });
input.addEventListener('change', () => { handoffs++; });
const getAttribute = button.getAttribute;
button.getAttribute = function(name) {
  if (name === 'aria-disabled' && !moved) {
    moved = true;
    history.pushState({}, '', '/site-changed');
    document.querySelector('#witness').textContent = 'probed before input';
  }
  return getAttribute.call(this, name);
};
</script>`),
	})
	newPageOpen(t, reg, ctx, base+"/form")
	wantNewPageText(t, reg, ctx, "#witness", "not probed")
	res := reg.Execute(ctx, "browser_upload_file", map[string]any{"selector": "#picker", "path": path})
	witness := reg.Execute(ctx, "browser_evaluate", map[string]any{"js": `[
  location.pathname, document.querySelector('#witness').textContent, clicks, handoffs,
  document.querySelector('#attachment').files.length
].join('|')`})
	require.False(t, witness.IsError, witness.ForLLM)
	require.Equal(t, "/site-changed|probed before input|0|0|0", decodeFirstJSON(t, witness.ForLLM)["result"],
		"the site changed its own address without the upload clicking or handing over any file")
	require.Equal(t, []string{"GET /form"}, events(), "the change was within the same document")
	require.True(t, res.IsError, "the disabled picker did not accept an upload")
	require.Contains(t, res.ForLLM, "switched off (disabled)", "the upload stopped at the disabled button")
	require.NotContains(t, res.ForLLM, "new_page", "navigation before upload input belongs to the site")
}
