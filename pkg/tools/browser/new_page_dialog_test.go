package browser

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	newPageDialogMessage = "Really send?"
	newPageDialogForm    = `<p id="state">Not answered</p>`
	newPageDialogScript  = `<script>
function waitForPageWork(path) {
  const work = new XMLHttpRequest();
  work.open('GET', path, false);
  work.send();
}
</script>`
)

// A and B use the same page. The POST cannot begin until Chrome has resumed
// the code after confirm and its in-progress request is done.
func newPageDialogFormSite(t *testing.T) (string, func() []string) {
	t.Helper()
	return newPageSite(t, map[string]http.HandlerFunc{
		"/form": newPageHTML(newPageFormTitle, fmt.Sprintf(newPageForm, "/receipt", `value="tea"`)+newPageDialogForm+newPageDialogScript+`
<script>
const form = document.querySelector('form');
form.addEventListener('submit', event => {
  event.preventDefault();
  if (confirm('Really send?')) {
    waitForPageWork('/continue');
    form.submit();
  } else {
    document.querySelector('#state').textContent = 'Not sent';
  }
});
</script>`),
		"/continue": func(w http.ResponseWriter, r *http.Request) {
			// Delay the reply to force a gap after the dialog is answered but
			// before navigation begins, comfortably within two seconds.
			timer := time.NewTimer(650 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-timer.C:
				w.WriteHeader(http.StatusNoContent)
			case <-r.Context().Done():
			}
		},
		"/receipt": newPageHTML(newPageThanks, `<p id="receipt">Order received</p>`),
	})
}

func openNewPageDialog(t *testing.T, reg *tools.ToolRegistry, ctx context.Context, address string) {
	t.Helper()
	newPageOpen(t, reg, ctx, address)
	click := newPageClick(reg, ctx, "#send")
	require.False(t, click.IsError, "the click raised a dialog: %s", click.ForLLM)
	got := decodeFirstJSON(t, click.ForLLM)
	require.Contains(t, got["dialog"], `confirm dialog saying "`+newPageDialogMessage+`"`, "the question is still waiting for an answer")
	require.NotContains(t, got, "new_page", "the originating click cannot name a page before the answer")
}

func answerNewPageDialog(reg *tools.ToolRegistry, ctx context.Context, accept bool) *tools.ToolResult {
	return reg.Execute(ctx, "browser_handle_dialog", map[string]any{"accept": accept})
}

func requireNewPageDialogAnswer(t *testing.T, res *tools.ToolResult, accept bool, address string) map[string]any {
	t.Helper()
	require.NotNil(t, res, "the answer returned a tool result")
	require.False(t, res.IsError, "the dialog was answered successfully: %s", res.ForLLM)
	got := decodeJSON(t, res.ForLLM)
	require.Equal(t, accept, got["accepted"], "the result names the choice")
	require.Equal(t, map[string]any{"type": "confirm", "message": newPageDialogMessage, "url": address}, got["dialog"],
		"the result identifies the answered question on the original page")
	return got
}

// FR-050 A: the receipt belongs to the dialog answer, not the Send click.
func TestNewPageDialog_AcceptNamesReceiptOnce(t *testing.T) {
	reg, mgr := parityRegistry(t)
	ctx := testsBaseAgentCtx(t.Name())
	base, events := newPageDialogFormSite(t)
	openNewPageDialog(t, reg, ctx, base+"/form")
	require.Equal(t, []string{"GET /form"}, events(), "the click has not posted the form")

	res := answerNewPageDialog(reg, ctx, true)
	got := requireNewPageDialogAnswer(t, res, true, base+"/form")
	wantNewPage(t, got, base+"/receipt", newPageThanks)
	assert.Equal(t, 1, strings.Count(res.ForLLM, `"new_page"`), "the answer must contain one new_page field: %s", res.ForLLM)

	// Even when the result is missing its receipt, prove that the real page
	// sent the form. This check never supplies the oracle for the result.
	want := []string{"GET /form", "GET /continue", "POST /receipt order=tea"}
	require.Eventually(t, func() bool { return len(events()) >= len(want) }, newPageFixtureWait, 10*time.Millisecond,
		"the page never reached its receipt after confirmation")
	tab, err := mgr.Session(sessionKey(testKey, testOwner))
	require.NoError(t, err, "the receipt still belongs to the original tab")
	view, cancel := context.WithTimeout(tab, newPageFixtureWait)
	defer cancel()
	require.NoError(t, runTab(view, tabStep(chromedp.WaitVisible(chromedp.CSS("#receipt")))), "Chrome displayed the receipt")
	wantNewPageText(t, reg, ctx, "#receipt", "Order received")
	require.Equal(t, want, events(), "accepting the dialog caused exactly one POST after the page resumed")
}

// FR-050 B: dismissing the same dialog does not send the form.
func TestNewPageDialog_DismissDoesNotSendOrNamePage(t *testing.T) {
	reg, _ := parityRegistry(t)
	ctx := testsBaseAgentCtx(t.Name())
	base, events := newPageDialogFormSite(t)
	openNewPageDialog(t, reg, ctx, base+"/form")
	require.Equal(t, []string{"GET /form"}, events(), "the click has not posted the form")

	got := requireNewPageDialogAnswer(t, answerNewPageDialog(reg, ctx, false), false, base+"/form")
	require.NotContains(t, got, "new_page", "dismissing the question did not change the page")
	wantNewPageText(t, reg, ctx, "#state", "Not sent")
	require.Equal(t, []string{"GET /form"}, events(), "dismissal must not send a POST")
}

// FR-050 C: a confirm handler that keeps running cannot hold up the answer
// until it finishes, and its original page is not a replacement page.
func TestNewPageDialog_BusyScriptDoesNotHoldAnswerOrNamePage(t *testing.T) {
	const (
		busyTime    = 15 * time.Second // Keep Chrome busy past even the dialog call's outer limit.
		answerLimit = 4 * time.Second  // FR-050's two seconds plus two seconds of scheduling room.
	)
	reg, _ := parityRegistry(t)
	ctx := testsBaseAgentCtx(t.Name())
	workStarted, workReleased := make(chan time.Time, 1), make(chan time.Time, 1)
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
			workStarted <- time.Now()
			timer := time.NewTimer(busyTime)
			defer timer.Stop()
			select {
			case <-timer.C:
				workReleased <- time.Now()
				w.WriteHeader(http.StatusNoContent)
			case <-r.Context().Done():
			}
		},
	})
	openNewPageDialog(t, reg, ctx, base+"/form")
	require.Equal(t, []string{"GET /form"}, events(), "work cannot begin before confirmation")

	type timedAnswer struct {
		result *tools.ToolResult
		at     time.Time
	}
	answer := make(chan timedAnswer, 1)
	turn, cancel := context.WithTimeout(ctx, busyTime+newPageFixtureWait)
	defer cancel()
	go func() {
		res := answerNewPageDialog(reg, turn, true)
		answer <- timedAnswer{result: res, at: time.Now()}
	}()
	started := newPageDialogTime(t, turn, workStarted, "the accepted script never started work")
	var answered timedAnswer
	select {
	case answered = <-answer:
	case <-turn.Done():
		t.Fatal("the tool did not answer within the fixture watchdog")
	}
	got := requireNewPageDialogAnswer(t, answered.result, true, base+"/form")
	require.NotContains(t, got, "new_page", "the busy script did not navigate")

	// Compare event timestamps, not when the test wakes up. Chrome startup
	// is excluded. The page must finish all its work even in the fault probe.
	released := newPageDialogTime(t, turn, workReleased, "the page's 15 seconds of work did not finish")
	elapsed := answered.at.Sub(started)
	t.Logf("answer returned %v from work start; work unblocked at %v", elapsed, released.Sub(started))
	require.True(t, answered.at.Before(released), "the tool must return while the page is still working")
	require.LessOrEqual(t, elapsed, answerLimit, "dialog answer exceeded the 4s ceiling while Chrome was still busy")
	wantNewPageText(t, reg, ctx, "#state", "Work finished")
	require.Equal(t, []string{"GET /form", "GET /work"}, events(), "the script finished without requesting another page")
}

func newPageDialogTime(t *testing.T, ctx context.Context, signal <-chan time.Time, failure string) time.Time {
	t.Helper()
	select {
	case at := <-signal:
		return at
	case <-ctx.Done():
		t.Fatal(failure)
		return time.Time{}
	}
}
