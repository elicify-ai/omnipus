package browser

// dialog_already_open_test.go: a dialog that is open before a call (S-050.16).
// Every tool that needs the page answers at once and names the dialog. The tools
// that don't need it keep working, and so does every tool once the dialog is
// answered, whoever answered it.
//
// These tests were written together with the code.

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// dialogOpenLimit is the longest that a refusal may take.
const dialogOpenLimit = time.Second

// dialogOpenLeft is M-100.
const dialogOpenLeft = "Left the page; text that wasn't saved there is lost."

// dialogOpenAsksToLeave makes a page ask before it is left.
const dialogOpenAsksToLeave = `<script>addEventListener('beforeunload', function (e) { e.preventDefault(); e.returnValue = 'x'; });</script>`

const dialogOpenHTML = `<!doctype html><html><head><title>Held</title></head><body>
<button id="first" onclick="console.error('about to ask'); alert('Held?')">first</button>
<button id="innocent" onclick="navigator.sendBeacon('/record?id=innocent')">innocent</button>
<p id="words">plain words</p>
<input id="name" oninput="navigator.sendBeacon('/record?id=typed')">
<select id="list" onchange="navigator.sendBeacon('/record?id=chosen')"><option>One</option><option>Two</option></select>
<input id="photo" type="file" onchange="navigator.sendBeacon('/record?id=attached')">
</body></html>`

// openDialogByClick clicks the button that opens the alert of dialogOpenHTML.
func openDialogByClick(t *testing.T, registry *tools.ToolRegistry) {
	t.Helper()
	res := parityExec(t, registry, "browser_click", map[string]any{"selector": "#first"})
	require.False(t, res.IsError, "the click that opens the dialog is done; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "Held?", "the click names the dialog that it opened; got: %s", res.ForLLM)
}

// tabWithDialog returns the one tab that has a recorded dialog.
func tabWithDialog(t *testing.T, mgr *BrowserManager) (sid string, id target.ID, tab context.Context) {
	t.Helper()
	mgr.mu.Lock()
	defer mgr.mu.Unlock()
	for s, se := range mgr.sessions {
		for _, te := range se.tabs {
			if se.pendingDialogs[te.targetID] != nil {
				return s, te.targetID, te.ctx
			}
		}
	}
	t.Fatal("no tab has a recorded dialog")
	return "", "", nil
}

func TestDialogOpenBefore_EveryToolThatNeedsThePage_NamesItAtOnce(t *testing.T) {
	registry, home := parityAreaRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/held", dialogOpenHTML))
	catPNG, _ := parityUploadFixture(t, home)
	openDialogByClick(t, registry)

	rows := []struct {
		name, tool string
		args       map[string]any
	}{
		{"click", "browser_click", map[string]any{"selector": "#innocent"}},
		{"click at a point", "browser_click", map[string]any{"x": 5, "y": 5}},
		{"hover", "browser_hover", map[string]any{"selector": "#innocent"}},
		{"scroll", "browser_hover", map[string]any{"scroll": "down"}},
		{"key", "browser_press_key", map[string]any{"key": "Tab"}},
		{"key in an element", "browser_press_key", map[string]any{"key": "a", "selector": "#name"}},
		{"type", "browser_type", map[string]any{"selector": "#name", "text": "Mia"}},
		{"fields", "browser_type", map[string]any{"fields": []any{
			map[string]any{"selector": "#name", "text": "Mia"},
			map[string]any{"selector": "#list", "option": "Two"},
		}}},
		{"select", "browser_select_option", map[string]any{"selector": "#list", "label": "Two"}},
		{"upload", "browser_upload_file", map[string]any{"selector": "#photo", "path": catPNG}},
		{"wait", "browser_wait", map[string]any{"selector": "#words"}},
		{"wait until gone", "browser_wait", map[string]any{"selector": "#words", "state": "gone"}},
		{"text of an element", "browser_get_text", map[string]any{"selector": "#words"}},
		{"text of the page", "browser_get_text", map[string]any{"source": "page"}},
		{"snapshot", "browser_snapshot", map[string]any{}},
		{"script", "browser_evaluate", map[string]any{"js": "document.title"}},
		{"picture of the page", "browser_screenshot", map[string]any{}},
		{"picture of an element", "browser_screenshot", map[string]any{"area": "element", "selector": "#words"}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			began := time.Now()
			res := parityExecCtx(t, registry, row.tool, s020PermittedCtx(), row.args) // "fields" chooses in a list
			took := time.Since(began)
			assert.True(t, res.IsError, "%s is refused while a dialog is open; got: %s", row.tool, res.ForLLM)
			assert.True(t, strings.HasPrefix(res.ForLLM, row.tool+": "), "the refusal names the tool; got: %s", res.ForLLM)
			assert.Contains(t, res.ForLLM, `the tab is blocked by a alert dialog saying "Held?"`, "the refusal names the dialog")
			assert.Contains(t, res.ForLLM, "browser_handle_dialog", "the refusal names the tool that answers it")
			assert.Less(t, took, dialogOpenLimit, "%s must not wait for a page that is known to be blocked", row.tool)
		})
	}

	// None of the refused calls may arrive late, when the page runs again.
	res := parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": false})
	require.False(t, res.IsError, "the dialog is answered; got: %s", res.ForLLM)
	dialog, ok := decodeJSON(t, res.ForLLM)["dialog"].(map[string]any)
	require.True(t, ok, "the result describes the dialog; got: %s", res.ForLLM)
	require.Equal(t, "Held?", dialog["message"],
		"the dialog was still there after all refusals; got: %s", res.ForLLM)
	for _, id := range []string{"innocent", "typed", "chosen", "attached"} {
		assert.Equal(t, 0, pages.clickCount(id), "nothing reached the page: %s", id)
	}

	res = parityExec(t, registry, "browser_click", map[string]any{"selector": "#innocent"})
	require.False(t, res.IsError, "the same click works once the dialog is answered; got: %s", res.ForLLM)
	require.Equal(t, 1, pages.clickCount("innocent"), "the click arrived once")
}

// heldRefusal is what a tool says behind the alert of dialogOpenHTML.
const heldRefusal = `the tab is blocked by a alert dialog saying "Held?"`

// requireRefusedAtOnce runs a call that the open dialog must refuse with a text.
func requireRefusedAtOnce(t *testing.T, text string, run func() *tools.ToolResult) {
	t.Helper()
	began := time.Now()
	res := run()
	took := time.Since(began)
	require.True(t, res.IsError, "the call is refused while a dialog is open; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, text, "the refusal says what is in the way")
	require.Contains(t, res.ForLLM, "browser_handle_dialog", "the refusal names the tool that answers it")
	require.Less(t, took, dialogOpenLimit, "the call must not wait for a page that is known to be blocked")
}

// Going to another page closes an alert, so it is a way out and must stay one.
func TestDialogOpenBefore_AnotherPageIsAWayOut(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := a16PageServer(t)
	held := pages.serveAt(t, "/held", dialogOpenHTML)
	for name, row := range map[string]struct {
		args map[string]any
		path string
	}{
		"address": {map[string]any{"url": pages.url + "/submitted"}, "/submitted"},
		"back":    {map[string]any{"action": "back"}, "/gone"},
	} {
		t.Run(name, func(t *testing.T) {
			parityNavigate(t, registry, pages.url+"/gone")
			parityNavigate(t, registry, held)
			openDialogByClick(t, registry)

			res := parityExec(t, registry, "browser_navigate", row.args)
			require.False(t, res.IsError, "the tab leaves the page with the dialog; got: %s", res.ForLLM)
			require.Contains(t, res.ForLLM, pages.url+row.path, "the other page is there; got: %s", res.ForLLM)

			res = parityExec(t, registry, "browser_get_text", map[string]any{"selector": "body"})
			require.False(t, res.IsError, "the other page can be read; got: %s", res.ForLLM)
			res = parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": false})
			require.False(t, res.IsError, "asking for a dialog is not an error; got: %s", res.ForLLM)
			require.Nil(t, decodeJSON(t, res.ForLLM)["dialog"], "the dialog went with its page; got: %s", res.ForLLM)
		})
	}
}

// The view of the tab can't change behind a dialog.
func TestDialogOpenBefore_AnotherView_NamesItAtOnce(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/held", dialogOpenHTML))
	openDialogByClick(t, registry)

	phone := map[string]any{"preset": "phone"}
	for name, args := range map[string]map[string]any{
		"alone":           {"view": phone},
		"with an address": {"view": phone, "url": pages.url + "/gone"},
	} {
		t.Run(name, func(t *testing.T) {
			requireRefusedAtOnce(t, heldRefusal, func() *tools.ToolResult {
				return parityExec(t, registry, "browser_navigate", args)
			})
		})
	}
	require.Equal(t, 0, pages.visitCount("/gone"), "the address was not asked for")
}

// The question whether to leave the page holds the tab: no other page comes until
// it is answered.
func TestDialogOpenBefore_LeaveQuestion_NamesItAtOnce(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.url+"/submitted")
	parityNavigate(t, registry, pages.serveAt(t, "/stay", `<!doctype html><html><body>
<button id="leave" onclick="location.href='/gone'">leave</button>
<script>addEventListener('beforeunload', function (e) { e.preventDefault(); e.returnValue = 'x'; });</script>
</body></html>`))
	res := parityExec(t, registry, "browser_click", map[string]any{"selector": "#leave"})
	require.False(t, res.IsError, "the click that opens the question is done; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "beforeunload", "the click names the question; got: %s", res.ForLLM)

	for _, row := range []struct {
		name, tool string
		args       map[string]any
	}{
		{"address", "browser_navigate", map[string]any{"url": pages.url + "/entered"}},
		{"back", "browser_navigate", map[string]any{"action": "back"}},
		{"click", "browser_click", map[string]any{"selector": "#leave"}},
		{"text", "browser_get_text", map[string]any{"selector": "#leave"}},
		{"script", "browser_evaluate", map[string]any{"js": "document.title"}},
		{"picture", "browser_screenshot", map[string]any{}},
	} {
		t.Run(row.name, func(t *testing.T) {
			requireRefusedAtOnce(t, row.tool+": the page asks whether to leave it. browser_handle_dialog{accept:true} "+
				"leaves it and loses what was entered there, {accept:false} stays.", func() *tools.ToolResult {
				return parityExec(t, registry, row.tool, row.args)
			})
		})
	}
	require.Equal(t, 0, pages.visitCount("/entered"), "the address was not asked for")
	require.Equal(t, 1, pages.visitCount("/submitted"), "the page before was not opened again")

	// Both answers do what the text says.
	res = parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": false})
	require.False(t, res.IsError, "the question is answered; got: %s", res.ForLLM)
	require.Nil(t, decodeJSON(t, res.ForLLM)["note"], "accept:false left nothing")
	res = parityExec(t, registry, "browser_get_text", map[string]any{"selector": "#leave"})
	require.False(t, res.IsError, "accept:false stays on the page; got: %s", res.ForLLM)
	require.Equal(t, 0, pages.visitCount("/gone"), "accept:false opened no other page")

	res = parityExec(t, registry, "browser_click", map[string]any{"selector": "#leave"})
	require.False(t, res.IsError, "the click asks again; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "beforeunload", "the click names the question; got: %s", res.ForLLM)
	res = parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": true})
	require.False(t, res.IsError, "the question is answered; got: %s", res.ForLLM)
	require.Equal(t, dialogOpenLeft, decodeJSON(t, res.ForLLM)["note"], "the answer says what leaving did")
	res = parityExec(t, registry, "browser_evaluate", map[string]any{"js": "location.pathname"})
	require.False(t, res.IsError, "the other page answers; got: %s", res.ForLLM)
	require.Equal(t, "/gone", decodeJSON(t, res.ForLLM)["result"], "accept:true leads to the other page")
	require.Equal(t, 1, pages.visitCount("/gone"), "the other page was opened once")
}

// In a run without a person nobody can approve what a page asks. Finishing a step
// of the agent that leaves the page is the exception.
func TestDialogOpenBefore_RunWithoutAPerson_AcceptsOnlyItsOwnLeaving(t *testing.T) {
	pages := a16PageServer(t)
	// Every row has a browser of its own: the page of the row before would ask
	// when the next one is opened.
	type run struct {
		registry *tools.ToolRegistry
		mgr      *BrowserManager
		alone    func(tool string, args map[string]any) *tools.ToolResult
	}
	start := func(t *testing.T) run {
		t.Helper()
		registry, mgr := parityRegistry(t)
		return run{registry, mgr, func(tool string, args map[string]any) *tools.ToolResult {
			t.Helper()
			return parityExecCtx(t, registry, tool, tools.WithScheduledRun(context.Background(), true), args)
		}}
	}
	requireAcceptRefused := func(t *testing.T, r run, kind string) {
		t.Helper()
		res := r.alone("browser_handle_dialog", map[string]any{"accept": true})
		require.True(t, res.IsError, "nobody can approve this; got: %s", res.ForLLM)
		require.Contains(t, res.ForLLM, "this run has nobody to approve that", "the refusal says why")
		sid, _, tab := tabWithDialog(t, r.mgr)
		require.Equal(t, kind, r.mgr.PendingDialogOnTab(sid, tab).Type, "the refused dialog stays recorded")
	}

	for _, row := range []struct{ name, kind, script, dismissed string }{
		{"alert", "alert", `alert('Sure?'); answer = 'closed'`, "closed"},
		{"confirm", "confirm", `answer = String(confirm('Sure?'))`, "false"},
		{"prompt", "prompt", `answer = String(prompt('Sure?'))`, "null"},
		{"confirm with the words of the leave question", "confirm", `answer = String(confirm('Leave this page?'))`, "false"},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := start(t)
			parityNavigate(t, r.registry, pages.serveAt(t, "/ask-"+strings.ReplaceAll(row.name, " ", "-"), `<!doctype html><html><body>
<script>var answer = 'none';</script><button id="ask" onclick="`+row.script+`">ask</button></body></html>`))
			res := r.alone("browser_click", map[string]any{"selector": "#ask"})
			require.False(t, res.IsError, "the click that opens the dialog is done; got: %s", res.ForLLM)
			requireAcceptRefused(t, r, row.kind)

			res = r.alone("browser_handle_dialog", map[string]any{"accept": false})
			require.False(t, res.IsError, "dismissing always works; got: %s", res.ForLLM)
			res = r.alone("browser_evaluate", map[string]any{"js": "answer"})
			require.False(t, res.IsError, "the page answers again; got: %s", res.ForLLM)
			require.Equal(t, row.dismissed, decodeJSON(t, res.ForLLM)["result"], "the page got a no")
		})
	}

	for _, row := range []struct {
		name, tool string
		args       map[string]any
	}{
		{"left by a click", "browser_click", map[string]any{"selector": "#next"}},
		{"left by an address", "browser_navigate", map[string]any{"url": pages.url + "/gone"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := start(t)
			before := pages.visitCount("/gone")
			parityNavigate(t, r.registry, pages.serveAt(t, "/"+strings.ReplaceAll(row.name, " ", "-"),
				`<!doctype html><html><body><input id="name"><a id="next" href="/gone">next</a>`+dialogOpenAsksToLeave+`</body></html>`))
			res := r.alone("browser_type", map[string]any{"selector": "#name", "text": "typed"})
			require.False(t, res.IsError, "the text is typed; got: %s", res.ForLLM)
			res = r.alone(row.tool, row.args)
			require.Contains(t, res.ForLLM, "browser_handle_dialog", "the step names the question; got: %s", res.ForLLM)
			require.Equal(t, before, pages.visitCount("/gone"), "the question holds the page")

			res = r.alone("browser_handle_dialog", map[string]any{"accept": true})
			require.False(t, res.IsError, "this finishes the agent's own step; got: %s", res.ForLLM)
			require.Equal(t, dialogOpenLeft, decodeJSON(t, res.ForLLM)["note"], "the answer says what leaving did")
			res = r.alone("browser_evaluate", map[string]any{"js": "location.pathname"})
			require.False(t, res.IsError, "the other page answers; got: %s", res.ForLLM)
			require.Equal(t, "/gone", decodeJSON(t, res.ForLLM)["result"], "accept:true leads to the other page")
			require.Equal(t, before+1, pages.visitCount("/gone"), "the other page was opened once")
		})
	}

	// The page wants to leave by itself, once with no call running and once while
	// a tool only waits.
	for _, waiting := range []bool{false, true} {
		name := map[bool]string{false: "timer after the call", true: "timer during a wait"}[waiting]
		t.Run(name, func(t *testing.T) {
			r := start(t)
			before := pages.visitCount("/gone")
			parityNavigate(t, r.registry, pages.serveAt(t, "/"+strings.ReplaceAll(name, " ", "-"),
				`<!doctype html><html><body><input id="name">
<button id="later" onclick="setTimeout(function () { location.href = '/gone'; }, 3000)">later</button>`+dialogOpenAsksToLeave+`</body></html>`))
			res := r.alone("browser_type", map[string]any{"selector": "#name", "text": "typed"})
			require.False(t, res.IsError, "the text is typed; got: %s", res.ForLLM)
			res = r.alone("browser_click", map[string]any{"selector": "#later"})
			require.False(t, res.IsError, "the click is done; got: %s", res.ForLLM)
			require.NotContains(t, res.ForLLM, "beforeunload", "the click ended before the page wants to leave")
			if waiting {
				res = r.alone("browser_wait", map[string]any{"selector": "#never", "timeout_ms": 8000})
				require.True(t, res.IsError, "nothing comes; got: %s", res.ForLLM)
			}
			require.Eventually(t, func() bool {
				r.mgr.mu.Lock()
				defer r.mgr.mu.Unlock()
				for _, se := range r.mgr.sessions {
					if len(se.pendingDialogs) > 0 {
						return true
					}
				}
				return false
			}, 10*time.Second, 50*time.Millisecond, "the page asks by itself")
			requireAcceptRefused(t, r, "beforeunload")
			require.Equal(t, before, pages.visitCount("/gone"), "the other page was not asked for")

			res = r.alone("browser_handle_dialog", map[string]any{"accept": false})
			require.False(t, res.IsError, "dismissing always works; got: %s", res.ForLLM)
			res = r.alone("browser_evaluate", map[string]any{"js": "document.getElementById('name').value"})
			require.False(t, res.IsError, "the page is still there; got: %s", res.ForLLM)
			require.Equal(t, "typed", decodeJSON(t, res.ForLLM)["result"], "the text is still there")
			require.Equal(t, before, pages.visitCount("/gone"), "the other page was not asked for")
		})
	}
}

// A person can take the wheel while a longer step of the agent runs. A question
// that the person's click raises is not the agent's.
func TestDialogOpenBefore_RunWithoutAPerson_KeepsAPersonsLeaving(t *testing.T) {
	registry, mgr := parityRegistry(t)
	pages := a16PageServer(t)
	alone := func(tool string, args map[string]any) *tools.ToolResult {
		return parityExecCtx(t, registry, tool, tools.WithScheduledRun(context.Background(), true), args)
	}
	parityNavigate(t, registry, pages.serveAt(t, "/persons-text",
		`<!doctype html><html><body><input id="name"><a id="next" href="/gone">next</a>`+dialogOpenAsksToLeave+`</body></html>`))
	res := alone("browser_type", map[string]any{"selector": "#name", "text": "typed"})
	require.False(t, res.IsError, "the text is typed; got: %s", res.ForLLM)

	var sid string
	var tab context.Context
	mgr.mu.Lock()
	for s, se := range mgr.sessions {
		if te := se.active(); te != nil {
			sid, tab = s, te.ctx
		}
	}
	mgr.mu.Unlock()
	require.NotNil(t, tab, "the page has a tab")

	stepOver := make(chan struct{})
	go func() {
		defer close(stepOver)
		alone("browser_evaluate", map[string]any{"js": "window.stepRuns = true; new Promise(function (done) { setTimeout(done, 6000); })"})
	}()
	t.Cleanup(func() { <-stepOver })
	require.Eventually(t, func() bool {
		var runs bool
		err := runTab(tab, evaluateScript("window.stepRuns === true", &runs))
		return err == nil && runs
	}, 5*time.Second, 20*time.Millisecond, "the step of the agent runs")

	require.True(t, mgr.Live().EnsureControlForInput(sid, "person"), "the person takes the wheel with the click")
	require.True(t, mgr.writeLeases().isHeld(sid), "the step still runs when the person clicks")
	click, stopClick := context.WithTimeout(tab, 10*time.Second)
	defer stopClick()
	go func() { _ = runTab(click, tabStep(chromedp.Click(chromedp.CSS("#next")))) }()
	require.Eventually(t, func() bool { return mgr.PendingDialogOnTab(sid, tab) != nil },
		5*time.Second, 20*time.Millisecond, "the click of the person raises the question")

	res = alone("browser_handle_dialog", map[string]any{"accept": true})
	require.True(t, res.IsError, "the agent must not throw away what the person typed; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "this run has nobody to approve that", "the refusal says why")
	require.Equal(t, "beforeunload", mgr.PendingDialogOnTab(sid, tab).Type, "the question stays open")
	require.Equal(t, 0, pages.visitCount("/gone"), "the other page was not asked for")

	res = alone("browser_handle_dialog", map[string]any{"accept": false})
	require.False(t, res.IsError, "dismissing always works; got: %s", res.ForLLM)
	<-stepOver
	mgr.Live().ReleaseStoodDown(sid)
	res = alone("browser_evaluate", map[string]any{"js": "location.pathname + ' ' + document.getElementById('name').value"})
	require.False(t, res.IsError, "the page answers; got: %s", res.ForLLM)
	require.Equal(t, "/persons-text typed", decodeJSON(t, res.ForLLM)["result"], "the page and its text are still there")
}

// After accept:true the page can stay all the same, when the answer is a file or
// empty. Then nothing was left, and there is no page to wait for.
func TestDialogOpenBefore_LeavingThatEndsOnTheSamePage_DoesNotClaimIt(t *testing.T) {
	pages := a16PageServer(t)
	pages.mux.HandleFunc("/empty", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	pages.mux.HandleFunc("/file", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="a.bin"`)
		_, _ = w.Write([]byte("data"))
	})
	for _, to := range []string{"/empty", "/file"} {
		for _, by := range []string{"browser_click", "browser_navigate"} {
			t.Run(by+" to "+to, func(t *testing.T) {
				registry, _ := parityRegistry(t) // a new one: the page of the row before would ask
				path := "/stays-" + by + "-" + to[1:]
				parityNavigate(t, registry, pages.serveAt(t, path, `<!doctype html><html><body><input id="name">
<a id="next" href="`+to+`">next</a>`+dialogOpenAsksToLeave+`</body></html>`))
				res := parityExec(t, registry, "browser_type", map[string]any{"selector": "#name", "text": "typed"})
				require.False(t, res.IsError, "the text is typed; got: %s", res.ForLLM)
				args := map[string]any{"selector": "#next"}
				if by == "browser_navigate" {
					args = map[string]any{"url": pages.url + to}
				}
				res = parityExec(t, registry, by, args)
				require.Contains(t, res.ForLLM, "browser_handle_dialog", "the step names the question; got: %s", res.ForLLM)

				began := time.Now()
				res = parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": true})
				took := time.Since(began)
				require.False(t, res.IsError, "the question is answered; got: %s", res.ForLLM)
				answer := decodeJSON(t, res.ForLLM)
				require.Nil(t, answer["note"], "nothing was left; got: %s", res.ForLLM)
				require.Nil(t, answer["page_change"], "no page is on its way; got: %s", res.ForLLM)
				require.Less(t, took, dialogHandleTimeout-time.Second, "the call must not wait for a page that doesn't come")
				res = parityExec(t, registry, "browser_evaluate",
					map[string]any{"js": "location.pathname + ' ' + document.getElementById('name').value"})
				require.False(t, res.IsError, "the page answers; got: %s", res.ForLLM)
				require.Equal(t, path+" typed", decodeJSON(t, res.ForLLM)["result"], "the page and its text are still there")
			})
		}
	}
}

// The old page is still there while the next one is late.
func TestDialogOpenBefore_LeavingToALatePage_DoesNotClaimItYet(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := a16PageServer(t)
	pages.mux.HandleFunc("/late", func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(dialogHandleTimeout + 2*time.Second)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><body>late</body></html>`))
	})
	parityNavigate(t, registry, pages.serveAt(t, "/before-late",
		`<!doctype html><html><body><a id="next" href="/late">next</a>`+dialogOpenAsksToLeave+`</body></html>`))
	res := parityExec(t, registry, "browser_click", map[string]any{"selector": "#next"})
	require.Contains(t, res.ForLLM, "browser_handle_dialog", "the click names the question; got: %s", res.ForLLM)

	res = parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": true})
	require.False(t, res.IsError, "the question is answered; got: %s", res.ForLLM)
	answer := decodeJSON(t, res.ForLLM)
	require.Nil(t, answer["note"], "the page is not left yet; got: %s", res.ForLLM)
	require.Equal(t, "This call was done, don't repeat it. The next page is still loading; your next call waits for it.",
		answer["page_change"], "the answer says that the page is late")
	res = parityExec(t, registry, "browser_evaluate", map[string]any{"js": "location.pathname"})
	require.False(t, res.IsError, "the next call waits for the page; got: %s", res.ForLLM)
	require.Equal(t, "/late", decodeJSON(t, res.ForLLM)["result"], "the late page came")
}

// Saving a login and signing out need the open page. The list doesn't.
func TestDialogOpenBefore_Login_NamesItAtOnce(t *testing.T) {
	store := j5UnlockStore(t)
	registry, _ := j5LoginRegistry(t, store, tools.LoginUsable, true)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/held", dialogOpenHTML))
	openDialogByClick(t, registry)

	login := func(args map[string]any) *tools.ToolResult {
		return j5ExecAsAgent(t, registry, "agent-a", "browser_login", args)
	}
	save := map[string]any{"action": "save", "name": "shop"}
	for name, args := range map[string]map[string]any{"save": save, "clear": {"action": "clear"}} {
		t.Run(name, func(t *testing.T) {
			requireRefusedAtOnce(t, heldRefusal, func() *tools.ToolResult { return login(args) })
		})
	}
	res := login(map[string]any{"action": "list"})
	require.False(t, res.IsError, "the list works while a dialog is open; got: %s", res.ForLLM)
	require.Empty(t, decodeJSON(t, res.ForLLM)["logins"], "nothing was saved; got: %s", res.ForLLM)

	res = parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": false})
	require.False(t, res.IsError, "the dialog is answered; got: %s", res.ForLLM)
	res = login(save)
	require.False(t, res.IsError, "saving works once the dialog is answered; got: %s", res.ForLLM)
}

func TestDialogOpenBefore_ToolsThatDoNotNeedThePage_KeepWorking(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/held", dialogOpenHTML))
	openDialogByClick(t, registry)

	exec := func(tool string, args map[string]any) *tools.ToolResult {
		t.Helper()
		res := parityExec(t, registry, tool, args)
		require.False(t, res.IsError, "%s works while a dialog is open; got: %s", tool, res.ForLLM)
		return res
	}
	res := exec("browser_get_text", map[string]any{"source": "messages"})
	require.Contains(t, res.ForLLM, "about to ask", "the messages of the page can be read; got: %s", res.ForLLM)
	res = exec("browser_get_text", map[string]any{"source": "network"})
	number := regexp.MustCompile(`(\d+) GET \S*/held `).FindStringSubmatch(res.ForLLM)
	require.NotNil(t, number, "the requests of the page can be read; got: %s", res.ForLLM)

	// The list is written down, but only the page has the text of an answer.
	requireRefusedAtOnce(t, heldRefusal, func() *tools.ToolResult {
		return parityExec(t, registry, "browser_get_text",
			map[string]any{"source": "network", "request": json.Number(number[1])})
	})

	exec("browser_open_tab", map[string]any{"url": pages.url + "/gone"})
	res = exec("browser_list_tabs", map[string]any{})
	require.Len(t, decodeJSON(t, res.ForLLM)["tabs"], 2, "both tabs are listed; got: %s", res.ForLLM)

	// The dialog of one tab doesn't block another one.
	res = exec("browser_get_text", map[string]any{"selector": "body"})
	require.Contains(t, res.ForLLM, "gone", "the new tab can be read; got: %s", res.ForLLM)

	exec("browser_switch_tab", map[string]any{"index": 0})
	res = parityExec(t, registry, "browser_get_text", map[string]any{"selector": "#words"})
	require.True(t, res.IsError, "the first tab is still blocked; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "Held?", "the refusal names the dialog; got: %s", res.ForLLM)

	exec("browser_close_tab", map[string]any{"index": 0})
	res = exec("browser_get_text", map[string]any{"selector": "body"})
	require.Contains(t, res.ForLLM, "gone", "the other tab is left; got: %s", res.ForLLM)
}

// The dialog is answered past the tool, as a person does it in the browser.
func TestDialogOpenBefore_AnsweredByAPerson_TheRecordGoesAndToolsWork(t *testing.T) {
	registry, mgr := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/held", dialogOpenHTML))
	openDialogByClick(t, registry)

	sid, _, tab := tabWithDialog(t, mgr)
	answer, cancel := context.WithTimeout(tab, 5*time.Second)
	defer cancel()
	require.NoError(t, handleJavaScriptDialogFn(answer, true, "", false), "answering the dialog past the tool")

	res := parityExec(t, registry, "browser_click", map[string]any{"selector": "#innocent"})
	require.False(t, res.IsError, "the click works, the dialog is gone; got: %s", res.ForLLM)
	require.Equal(t, 1, pages.clickCount("innocent"), "the click arrived once")
	require.Eventually(t, func() bool { return mgr.PendingDialogOnTab(sid, tab) == nil },
		2*time.Second, 20*time.Millisecond, "Chrome says that the dialog closed, and the record goes")

	res = parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": false})
	require.False(t, res.IsError, "asking for a dialog that is gone is not an error; got: %s", res.ForLLM)
	require.Nil(t, decodeJSON(t, res.ForLLM)["dialog"], "no dialog is left to answer; got: %s", res.ForLLM)
}

// A record without a dialog must not refuse a call, even when Chrome never said
// that the dialog closed.
func TestDialogOpenBefore_RecordWithoutADialog_DoesNotRefuse(t *testing.T) {
	registry, mgr := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/held", dialogOpenHTML))
	openDialogByClick(t, registry)
	sid, id, tab := tabWithDialog(t, mgr)
	res := parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": true})
	require.False(t, res.IsError, "the dialog is answered; got: %s", res.ForLLM)

	// The page has answered this, so the closed dialog has been reported before
	// the record is put back.
	res = parityExec(t, registry, "browser_get_text", map[string]any{"selector": "#words"})
	require.False(t, res.IsError, "the page answers again; got: %s", res.ForLLM)
	mgr.recordPendingDialog(sid, id, &page.EventJavascriptDialogOpening{Type: page.DialogTypeAlert, Message: "Old?"})
	require.NotNil(t, mgr.PendingDialogOnTab(sid, tab), "the old record is there")

	res = parityExec(t, registry, "browser_click", map[string]any{"selector": "#innocent"})
	require.False(t, res.IsError, "an old record doesn't refuse the click; got: %s", res.ForLLM)
	require.Equal(t, 1, pages.clickCount("innocent"), "the click arrived once")
}
