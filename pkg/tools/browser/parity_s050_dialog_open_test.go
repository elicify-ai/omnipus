package browser

// The FR-050 rows for a dialog that is open BEFORE a call: the second case
// of the "answered in between" row, the two history moves, the leave-question
// row (refused change, then the answer leaves and loses), the two-tab row
// with a person in the chat, the ten-call row, the three unattended rows and
// the element-picture row of the blocked-tools table. Expected values come
// from the spec — the leave-question wording from its messages M-99 and
// M-100; where the spec pins only "refused with today's text", the row pins
// refusal, dialog state and page effect and names today's text as the oracle.
//
// The dialogs are raised on real fixture pages served by the package's own
// page server; the server's own counters decide what the page saw (no
// assertion rests on a sleep except the recorded-dialog wait, which is the
// row's given "a dialog is open").

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// s050NextHTML — the next page the leave-question's link and timer go to.
const s050NextHTML = `<!doctype html><html><body><p id="there">The next page is here.</p></body></html>`

// s050PlainHTML — a page without any dialog behaviour, for reads and the
// refused page changes.
const s050PlainHTML = `<!doctype html><html><body><p id="probe">The plain page answers.</p></body></html>`

// s050LeaveHTML asks "leave this page?" before it unloads; the link to the
// next page and the note field are the row's props. Variant with the timer:
// the page sends itself on 2.5 s after it loaded, so the question opens after
// the call that typed the text has ended (the row's "after the call").
const s050LeaveHTML = `<!doctype html><html><body>
<input id="note" value="">
<a id="go" href="/s050-next">go on</a>
<script>
window.addEventListener('beforeunload', function (e) {
  e.preventDefault();
  e.returnValue = 'Leave this page?';
});
</script>
</body></html>`

const s050LeaveTimerHTML = `<!doctype html><html><body>
<input id="note" value="">
<a id="go" href="/s050-next">go on</a>
<script>
window.addEventListener('beforeunload', function (e) {
  e.preventDefault();
  e.returnValue = 'Leave this page?';
});
setTimeout(function () { location.href = '/s050-next'; }, 2500);
</script>
</body></html>`

// s050ConfirmHTML — a button opens an ordinary confirm whose words are the
// leave-question's; the page records the answer it receives, and none when it
// never receives one.
const s050ConfirmHTML = `<!doctype html><html><body>
<button id="leave">leave</button>
<script>
document.getElementById('leave').addEventListener('click', function () {
  var answer = confirm('Leave this page?');
  navigator.sendBeacon('/record?id=confirm-' + (answer ? 'yes' : 'no'));
});
</script>
</body></html>`

// s050RaiseAlert opens an alert on the active tab through a page script and
// waits until the manager has recorded it — the recorded state is the rows'
// given, not a sleep.
func s050RaiseAlert(t *testing.T, registry *tools.ToolRegistry, mgr *BrowserManager, text string) {
	t.Helper()
	res := parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": fmt.Sprintf("setTimeout(function () { alert(%q); }, 0);", text)})
	require.NotNil(t, res)
	require.False(t, res.IsError, "scheduling the alert must succeed; got: %s", res.ForLLM)
	s050AwaitDialog(t, mgr)
}

// s050AwaitDialog waits until the manager records a dialog on the harness
// session and returns it.
func s050AwaitDialog(t *testing.T, mgr *BrowserManager) *PendingDialog {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if dlg := mgr.PendingDialogOn(testSessionID); dlg != nil {
			return dlg
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("no dialog was recorded within 10s — the page never raised one, or the listener is not armed on this tab")
	return nil
}

// s050WithinSeconds times one call and fails when it took too long: the
// blocked-tab refusals come back at once (spec: within one second), and the
// working calls of the two-tab row must not wait for the page limit (30 s).
func s050WithinSeconds(t *testing.T, run func() *tools.ToolResult, limit time.Duration, what string) *tools.ToolResult {
	t.Helper()
	began := time.Now()
	res := run()
	require.NotNil(t, res)
	require.Less(t, time.Since(began), limit, "%s did not come back in time; took %s; got: %s", what, time.Since(began), res.ForLLM)
	return res
}

// TestParity_S050_16_PersonAnsweredInTheMiddle_ClickWorksNormally is the
// given row's second case: a dialog is open, but the person answered it in
// between — the click works normally.
func TestParity_S050_16_PersonAnsweredInTheMiddle_ClickWorksNormally(t *testing.T) {
	registry, mgr := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/s05016-two", s050TwoHTML))

	first := parityExec(t, registry, "browser_click", map[string]any{"selector": "#first"})
	require.False(t, first.IsError, "the first click is done and names its dialog; got: %s", first.ForLLM)
	s050AwaitDialog(t, mgr)

	// The person answered the dialog in between.
	answer := parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": false})
	require.False(t, answer.IsError, "the person's answer must succeed; got: %s", answer.ForLLM)
	require.Nil(t, mgr.PendingDialogOn(testSessionID), "the dialog is answered")

	res := parityExec(t, registry, "browser_click", map[string]any{"selector": "#innocent"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "after the person answered, the click works normally; got: %s", res.ForLLM)
	require.Eventually(t, func() bool { return pages.clickCount("innocent") == 1 },
		3*time.Second, 50*time.Millisecond, "the click went out: the page saw it once")
}

// TestParity_S050_17_AlertOpen_NavigateAwayAndBack_DialogGone is the history
// row's two runs: with an alert open, navigate to the other page; in a
// second run action:"back". The other page is there and can be read, and the
// dialog is gone.
func TestParity_S050_17_AlertOpen_NavigateAwayAndBack_DialogGone(t *testing.T) {
	t.Run("navigate to the other page", func(t *testing.T) {
		registry, mgr := parityRegistry(t)
		pages := a16PageServer(t)
		parityNavigate(t, registry, pages.serveAt(t, "/s05017-a", s050PlainHTML))
		s050RaiseAlert(t, registry, mgr, "Held?")

		parityNavigate(t, registry, pages.serveAt(t, "/s05017-b", s050NextHTML))
		read := parityExec(t, registry, "browser_get_text", map[string]any{"selector": "#there"})
		require.False(t, read.IsError, "the other page is there and can be read; got: %s", read.ForLLM)
		require.Contains(t, read.ForLLM, "The next page is here.", "got: %s", read.ForLLM)
		require.Nil(t, mgr.PendingDialogOn(testSessionID), "the dialog is gone")
	})

	t.Run("action back", func(t *testing.T) {
		registry, mgr := parityRegistry(t)
		pages := a16PageServer(t)
		parityNavigate(t, registry, pages.serveAt(t, "/s05017-b", s050NextHTML))
		parityNavigate(t, registry, pages.serveAt(t, "/s05017-a", s050PlainHTML))
		s050RaiseAlert(t, registry, mgr, "Held?")

		res := parityExec(t, registry, "browser_navigate", map[string]any{"action": "back"})
		require.False(t, res.IsError, "the history move works behind an alert; got: %s", res.ForLLM)
		read := parityExec(t, registry, "browser_get_text", map[string]any{"selector": "#there"})
		require.False(t, read.IsError, "the other page is there and can be read; got: %s", read.ForLLM)
		require.Contains(t, read.ForLLM, "The next page is here.", "got: %s", read.ForLLM)
		require.Nil(t, mgr.PendingDialogOn(testSessionID), "the dialog is gone")
	})
}

// TestParity_S050_18_LeaveQuestion_BlocksEveryChange_M99_ThenM100: a click on
// the link to the next page opened the page's leave-question. A navigate to
// another address is refused in under one second with the M-99 wording, and
// the server got no request for it. Then browser_handle_dialog with
// accept:true says the M-100 wording, the click's own navigation goes on, and
// the next page is there and is read.
func TestParity_S050_18_LeaveQuestion_BlocksEveryChange_M99_ThenM100(t *testing.T) {
	registry, mgr := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/s05018-leave", s050LeaveHTML))
	pages.serveAt(t, "/s050-next", s050NextHTML)
	elsewhereURL := pages.serveAt(t, "/s05018-elsewhere", s050PlainHTML)

	// The click opens the leave-question: the click is done and names it.
	click := parityExec(t, registry, "browser_click", map[string]any{"selector": "#go"})
	require.False(t, click.IsError, "the click is done and names its dialog; got: %s", click.ForLLM)
	dlg := s050AwaitDialog(t, mgr)
	require.Equal(t, "beforeunload", dlg.Type, "the question is the page's leave-question; got: %s", dlg.Type)
	require.Equal(t, 0, pages.visitCount("/s050-next"), "the next page is not loaded while the question is open")

	res := s050WithinSeconds(t, func() *tools.ToolResult {
		return parityExec(t, registry, "browser_navigate", map[string]any{"url": elsewhereURL})
	}, time.Second, "the refused page change")
	require.True(t, res.IsError, "a page change behind the leave-question is refused; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "the page asks whether to leave it", "M-99; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "browser_handle_dialog{accept:true} leaves it and loses what was entered there", "M-99; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "{accept:false} stays", "M-99; got: %s", res.ForLLM)
	require.Equal(t, 0, pages.visitCount("/s05018-elsewhere"), "the server got no request for the refused address")

	// The person's yes: the click's own navigation goes on.
	hd := parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": true})
	require.False(t, hd.IsError, "answering must succeed; got: %s", hd.ForLLM)
	require.Contains(t, hd.ForLLM, "Left the page; text that wasn't saved there is lost.", "M-100 after accept:true; got: %s", hd.ForLLM)
	require.Eventually(t, func() bool { return pages.visitCount("/s050-next") >= 1 },
		5*time.Second, 50*time.Millisecond, "the next page loads once the question is answered yes")
	read := parityExec(t, registry, "browser_get_text", map[string]any{"selector": "#there"})
	require.False(t, read.IsError, "the next page is there and is read; got: %s", read.ForLLM)
	require.Contains(t, read.ForLLM, "The next page is here.", "got: %s", read.ForLLM)
}

// parityRegistryTakeControl is the parity registry with take-control ON:
// the state a handover needs to have an effect (the parity registry leaves
// it off, and on an installation without it a handover does nothing on
// purpose — its answer then says take-control is disabled, and no
// handover-pending is set).
func parityRegistryTakeControl(t *testing.T) (*tools.ToolRegistry, *BrowserManager) {
	t.Helper()
	cfg := parityCfg(t)
	cfg.TakeControlEnabled = true
	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
	registry := tools.NewToolRegistry()
	mgr := registerToolsForTestAs(t, registry, cfg, ssrf,
		func(mgr *BrowserManager) ManagerResolver { return newFixedResolver(mgr) })
	return registry, mgr
}

// TestParity_S050_19_AlertInOneOfTwoTabs_PersonInChat, three runs, a person
// in the chat and an alert open in one of two tabs: switch to the other tab
// and read it; close the tab with the alert; hand the browser over. Each
// call comes back without waiting for the page limit.
func TestParity_S050_19_AlertInOneOfTwoTabs_PersonInChat(t *testing.T) {
	const limit = 10 * time.Second // the page limit is 30 s; none of these calls waits for it

	setup := func(t *testing.T, takeControl bool) (*tools.ToolRegistry, *BrowserManager) {
		t.Helper()
		var registry *tools.ToolRegistry
		var mgr *BrowserManager
		if takeControl {
			registry, mgr = parityRegistryTakeControl(t)
		} else {
			registry, mgr = parityRegistry(t)
		}
		pages := a16PageServer(t)
		parityNavigate(t, registry, pages.serveAt(t, "/s05019-a", s050PlainHTML))
		res := parityExec(t, registry, "browser_open_tab", map[string]any{"url": pages.serveAt(t, "/s05019-b", s050NextHTML)})
		require.False(t, res.IsError, "the second tab opens; got: %s", res.ForLLM)
		// The alert is open in the first of the two tabs.
		sw := parityExec(t, registry, "browser_switch_tab", map[string]any{"index": 0})
		require.False(t, sw.IsError, "switching to the first tab; got: %s", sw.ForLLM)
		s050RaiseAlert(t, registry, mgr, "Held?")
		// A person is in the chat: their panel is attached.
		onStatus := func(string) {}
		_, err := mgr.Live().Attach(testSessionID, "person", onStatus, nil, nil)
		require.NoError(t, err, "the person's panel attaches")
		return registry, mgr
	}

	t.Run("switch to the other tab and read", func(t *testing.T) {
		registry, _ := setup(t, false)
		sw := s050WithinSeconds(t, func() *tools.ToolResult {
			return parityExec(t, registry, "browser_switch_tab", map[string]any{"index": 1})
		}, limit, "the switch to the other tab")
		require.False(t, sw.IsError, "the switch works while the alert blocks the other tab; got: %s", sw.ForLLM)
		read := s050WithinSeconds(t, func() *tools.ToolResult {
			return parityExec(t, registry, "browser_get_text", map[string]any{"selector": "#there"})
		}, limit, "the read of the other tab")
		require.False(t, read.IsError, "the other tab is read; got: %s", read.ForLLM)
		require.Contains(t, read.ForLLM, "The next page is here.", "got: %s", read.ForLLM)
	})

	t.Run("close the tab with the alert", func(t *testing.T) {
		registry, _ := setup(t, false)
		closed := s050WithinSeconds(t, func() *tools.ToolResult {
			return parityExec(t, registry, "browser_close_tab", map[string]any{"index": 0})
		}, limit, "the close of the tab with the alert")
		require.False(t, closed.IsError, "the close works while the alert is open; got: %s", closed.ForLLM)
		tabs := parityExec(t, registry, "browser_list_tabs", map[string]any{})
		require.False(t, tabs.IsError, "the tab list answers after the close; got: %s", tabs.ForLLM)
		require.NotContains(t, tabs.ForLLM, "/s05019-a", "the tab with the alert is gone; got: %s", tabs.ForLLM)
		read := parityExec(t, registry, "browser_get_text", map[string]any{"selector": "#there"})
		require.False(t, read.IsError, "the other tab answers; got: %s", read.ForLLM)
		require.Contains(t, read.ForLLM, "The next page is here.", "got: %s", read.ForLLM)
	})

	t.Run("handover", func(t *testing.T) {
		registry, mgr := setup(t, true)
		over := s050WithinSeconds(t, func() *tools.ToolResult {
			return parityExec(t, registry, "browser_handover", map[string]any{"reason": "the dialog needs a person"})
		}, limit, "the handover")
		require.False(t, over.IsError, "the handover works while the alert is open; got: %s", over.ForLLM)
		lv, ok := mgr.Live().lookup(sessionKey(testKey, testOwner))
		require.True(t, ok, "the session has a live view")
		lv.mu.Lock()
		pending := lv.handoverPending
		lv.mu.Unlock()
		require.True(t, pending, "the person has the wheel: the handover is pending on their side")
	})
}

// s050LoginResolver is the parity resolver with the logins connected: a real
// sealed store of its own, usable logins, nobody to ask.
type s050LoginResolver struct {
	*fixedResolver
	store *credentials.Store
}

func (r *s050LoginResolver) LoginStore() (*credentials.Store, bool, error) { return r.store, true, nil }
func (r *s050LoginResolver) LoginUse(context.Context, string) tools.LoginUse {
	return tools.LoginUsable
}
func (r *s050LoginResolver) MayAskForLogin(context.Context) bool { return false }

// TestParity_S050_20_TenCallsWhileADialogIsOpen: with an alert open, the ten
// calls of the row. The two lists and the login list, load and delete work;
// the text of one request, login save and clear, the navigate with a view
// and the navigate with only answers are refused within one second, naming
// the dialog, and nothing was changed.
func TestParity_S050_20_TenCallsWhileADialogIsOpen(t *testing.T) {
	store := j6UnlockStore(t)
	// The same allowlist as every parity registry: the test pages answer on
	// 127.0.0.1, and a checker without it refuses the set-up's own pages.
	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
	registry := tools.NewToolRegistry()
	mgr := registerToolsForTestAs(t, registry, parityCfg(t), ssrf,
		func(mgr *BrowserManager) ManagerResolver {
			return &s050LoginResolver{fixedResolver: newFixedResolver(mgr), store: store}
		})
	pages := a16PageServer(t)

	// A saved login belongs to a workspace, an agent and a name: the parity
	// context names the agent from here on, so the save can store it.
	agentCtx := tools.WithAgentID(context.Background(), "parity-agent-s05020")

	// A saved login for the load and the delete to work on: the state site
	// signs in on /signin, the save names it.
	site := j6StateServer(t)
	parityNavigate(t, registry, site.URL+"/signin")
	parityNavigate(t, registry, site.URL+"/account")
	save := parityExecCtx(t, registry, "browser_login", agentCtx, map[string]any{"action": "save", "name": "main"})
	require.False(t, save.IsError, "the saved login the row needs; got: %s", save.ForLLM)

	// The alert is open on the fixture page.
	parityNavigate(t, registry, pages.serveAt(t, "/s05020", s050TwoHTML))
	s050RaiseAlert(t, registry, mgr, "Held?")

	// The two lists work.
	msgs := parityExec(t, registry, "browser_get_text", map[string]any{"source": "messages"})
	require.False(t, msgs.IsError, "the list of messages works; got: %s", msgs.ForLLM)
	reqs := parityExec(t, registry, "browser_get_text", map[string]any{"source": "network"})
	require.False(t, reqs.IsError, "the list of requests works; got: %s", reqs.ForLLM)

	// Login list, load, delete work — under the same agent, whose login it is.
	list := parityExecCtx(t, registry, "browser_login", agentCtx, map[string]any{"action": "list"})
	require.False(t, list.IsError, "login list works; got: %s", list.ForLLM)
	load := parityExecCtx(t, registry, "browser_login", agentCtx, map[string]any{"action": "load", "name": "main"})
	require.False(t, load.IsError, "login load works; got: %s", load.ForLLM)
	del := parityExecCtx(t, registry, "browser_login", agentCtx, map[string]any{"action": "delete", "name": "main"})
	require.False(t, del.IsError, "login delete works; got: %s", del.ForLLM)

	// The other five are refused at once, naming the dialog, and nothing was
	// changed.
	refused := func(res *tools.ToolResult, what string) {
		t.Helper()
		require.NotNil(t, res)
		require.True(t, res.IsError, "%s is refused while the dialog is open; got: %s", what, res.ForLLM)
		require.Contains(t, res.ForLLM, "the tab is blocked by", "%s names the blocked tab; got: %s", what, res.ForLLM)
		require.Contains(t, res.ForLLM, `a alert dialog saying "Held?"`, "%s names the dialog; got: %s", what, res.ForLLM)
	}
	text := s050WithinSeconds(t, func() *tools.ToolResult {
		return parityExec(t, registry, "browser_get_text", map[string]any{"source": "network", "request": 1})
	}, time.Second, "the text of one request")
	refused(text, "the text of one request")
	saved := s050WithinSeconds(t, func() *tools.ToolResult {
		return parityExecCtx(t, registry, "browser_login", agentCtx, map[string]any{"action": "save", "name": "other"})
	}, time.Second, "login save")
	refused(saved, "login save")
	cleared := s050WithinSeconds(t, func() *tools.ToolResult {
		return parityExec(t, registry, "browser_login", map[string]any{"action": "clear"})
	}, time.Second, "login clear")
	refused(cleared, "login clear")
	elsewhereURL := pages.serveAt(t, "/s05020-view-target", s050PlainHTML)
	nav := s050WithinSeconds(t, func() *tools.ToolResult {
		return parityExec(t, registry, "browser_navigate", map[string]any{"url": elsewhereURL, "view": map[string]any{"preset": "phone"}})
	}, time.Second, "the navigate with a view")
	refused(nav, "the navigate with a view")
	answered := s050WithinSeconds(t, func() *tools.ToolResult {
		return parityExec(t, registry, "browser_navigate", map[string]any{"answers": []any{map[string]any{"address": "*", "body": "checked"}}})
	}, time.Second, "the navigate with only answers")
	refused(answered, "the navigate with only answers")

	// Nothing was changed: the refused address was never requested, the tab
	// is still on the fixture page, and the alert is still open.
	require.Equal(t, 0, pages.visitCount("/s05020-view-target"), "the refused address was never requested")
	tabs := parityExec(t, registry, "browser_list_tabs", map[string]any{})
	require.False(t, tabs.IsError, "the tab list answers; got: %s", tabs.ForLLM)
	require.Contains(t, tabs.ForLLM, "/s05020", "the tab is still on the fixture page; got: %s", tabs.ForLLM)
	require.NotNil(t, mgr.PendingDialogOn(testSessionID), "the alert is still open")
}

// TestParity_S050_21_Unattended_TheRunsOwnLeaveQuestion_AcceptLeaves, two
// runs, unattended: the text is typed, then the leave-question was raised by
// the run's own change — a click on the link to the next page; in a second
// run, by navigating. browser_handle_dialog with accept:true is not refused;
// it says the M-100 wording; the next page is there and is read.
func TestParity_S050_21_Unattended_TheRunsOwnLeaveQuestion_AcceptLeaves(t *testing.T) {
	for _, raised := range []struct{ name string }{
		{"by a click on the link"},
		{"by navigating"},
	} {
		t.Run(raised.name, func(t *testing.T) {
			registry, mgr := parityRegistry(t)
			pages := a16PageServer(t)
			// The next page is served ONCE per run — the fixture's link
			// points at /s050-next, and registering the same address twice
			// fails the set-up.
			nextURL := pages.serveAt(t, "/s050-next", s050NextHTML)
			parityNavigate(t, registry, pages.serveAt(t, "/s05021-leave", s050LeaveHTML))
			// Unattended: this run has nobody to approve anything.
			unattended := tools.WithScheduledRun(context.Background(), true)

			typed := parityExecCtx(t, registry, "browser_type", unattended, map[string]any{"selector": "#note", "text": "draft text"})
			require.False(t, typed.IsError, "the text is typed first; got: %s", typed.ForLLM)

			// The call that raised the question: a click's call is done; a
			// navigate that raises the question itself ends at once as an
			// error with M-99, because the page asked for isn't there
			// (FR-050, the spec head with the navigate case).
			var opened *tools.ToolResult
			if raised.name == "by a click on the link" {
				opened = parityExecCtx(t, registry, "browser_click", unattended, map[string]any{"selector": "#go"})
				require.False(t, opened.IsError, "the click that raised the question is done; got: %s", opened.ForLLM)
			} else {
				opened = parityExecCtx(t, registry, "browser_navigate", unattended, map[string]any{"url": nextURL})
				require.True(t, opened.IsError, "the navigate that raises the question itself ends as an error; got: %s", opened.ForLLM)
				require.Contains(t, opened.ForLLM, "the page asks whether to leave it", "M-99; got: %s", opened.ForLLM)
				require.Contains(t, opened.ForLLM, "browser_handle_dialog{accept:true} leaves it and loses what was entered there", "M-99; got: %s", opened.ForLLM)
				require.Contains(t, opened.ForLLM, "{accept:false} stays", "M-99; got: %s", opened.ForLLM)
			}
			dlg := s050AwaitDialog(t, mgr)
			require.Equal(t, "beforeunload", dlg.Type, "the question is the page's leave-question; got: %s", dlg.Type)

			hd := parityExecCtx(t, registry, "browser_handle_dialog", unattended, map[string]any{"accept": true})
			require.NotNil(t, hd)
			require.False(t, hd.IsError, "accept:true on the run's own leave-question is not refused; got: %s", hd.ForLLM)
			require.Contains(t, hd.ForLLM, "Left the page; text that wasn't saved there is lost.", "M-100 after accept:true; got: %s", hd.ForLLM)
			require.Eventually(t, func() bool { return pages.visitCount("/s050-next") >= 1 },
				5*time.Second, 50*time.Millisecond, "the next page loads once the question is answered yes")
			read := parityExecCtx(t, registry, "browser_get_text", unattended, map[string]any{"selector": "#there"})
			require.False(t, read.IsError, "the next page is there and is read; got: %s", read.ForLLM)
			require.Contains(t, read.ForLLM, "The next page is here.", "got: %s", read.ForLLM)
		})
	}
}

// TestParity_S050_22_Unattended_PageRaisedConfirm_AcceptRefused: a button has
// opened an ordinary confirm with the leave-question's words. Unattended,
// accepting it is refused with today's text — the dialog is still open and
// the page got no answer. (The spec pins refusal + dialog state + page
// effect; today's refusal wording is the oracle, so only the M-100 claim is
// ruled out, not a fixed wording.)
func TestParity_S050_22_Unattended_PageRaisedConfirm_AcceptRefused(t *testing.T) {
	registry, mgr := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/s05022-confirm", s050ConfirmHTML))
	// Unattended: this run has nobody to approve anything.
	unattended := tools.WithScheduledRun(context.Background(), true)

	click := parityExecCtx(t, registry, "browser_click", unattended, map[string]any{"selector": "#leave"})
	require.False(t, click.IsError, "the click is done and names its dialog; got: %s", click.ForLLM)
	dlg := s050AwaitDialog(t, mgr)
	require.Equal(t, "confirm", dlg.Type, "the page's own confirm; got: %s", dlg.Type)

	hd := parityExecCtx(t, registry, "browser_handle_dialog", unattended, map[string]any{"accept": true})
	require.NotNil(t, hd)
	require.True(t, hd.IsError, "accepting the page's question unattended is refused; got: %s", hd.ForLLM)
	require.NotContains(t, hd.ForLLM, "Left the page", "the refusal does not claim the page was left; got: %s", hd.ForLLM)
	require.NotNil(t, mgr.PendingDialogOn(testSessionID), "the dialog is still open")
	require.Equal(t, 0, pages.clickCount("confirm-yes"), "the page got no yes")
	require.Equal(t, 0, pages.clickCount("confirm-no"), "the page got no answer at all")
}

// TestParity_S050_23_Unattended_TimerRaisedLeaveQuestion_AcceptRefusedDismissStays:
// the text is typed; after the call has ended the page's own timer sends the
// page on and the question opens. accept:true is refused with today's text —
// the dialog is still open and the server got no request for the next page.
// Then accept:false answers it (dismissing is never refused): the page is
// still there with the typed text in the field.
func TestParity_S050_23_Unattended_TimerRaisedLeaveQuestion_AcceptRefusedDismissStays(t *testing.T) {
	registry, mgr := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/s05023-timer", s050LeaveTimerHTML))
	pages.serveAt(t, "/s050-next", s050NextHTML)
	// Unattended: this run has nobody to approve anything.
	unattended := tools.WithScheduledRun(context.Background(), true)

	typed := parityExecCtx(t, registry, "browser_type", unattended, map[string]any{"selector": "#note", "text": "timer draft"})
	require.False(t, typed.IsError, "the text is typed first; got: %s", typed.ForLLM)

	// After the call has ended, the page's own timer raises the question.
	dlg := s050AwaitDialog(t, mgr)
	require.Equal(t, "beforeunload", dlg.Type, "the question is the page's leave-question; got: %s", dlg.Type)

	yes := parityExecCtx(t, registry, "browser_handle_dialog", unattended, map[string]any{"accept": true})
	require.NotNil(t, yes)
	require.True(t, yes.IsError, "accepting the page's own question unattended is refused; got: %s", yes.ForLLM)
	require.NotContains(t, yes.ForLLM, "Left the page", "the refusal does not claim the page was left; got: %s", yes.ForLLM)
	require.NotNil(t, mgr.PendingDialogOn(testSessionID), "the dialog is still open")
	require.Equal(t, 0, pages.visitCount("/s050-next"), "the server got no request for the next page")

	no := parityExecCtx(t, registry, "browser_handle_dialog", unattended, map[string]any{"accept": false})
	require.False(t, no.IsError, "dismissing is never refused; got: %s", no.ForLLM)
	read := parityExecCtx(t, registry, "browser_get_text", unattended, map[string]any{"selector": "#note"})
	require.False(t, read.IsError, "the page is still there and answers; got: %s", read.ForLLM)
	require.Contains(t, read.ForLLM, "timer draft", "the typed text is still in the field; got: %s", read.ForLLM)
	require.Equal(t, 0, pages.visitCount("/s050-next"), "the page never went on")
}

// TestParity_S050_PictureOfAnElement_DialogOpen_RefusedAtOnce — the
// blocked-tools table's catch-all: with a dialog open, a picture of one
// element — a tool that needs this page — is refused at once, naming the
// dialog, and no picture reaches the answer.
func TestParity_S050_PictureOfAnElement_DialogOpen_RefusedAtOnce(t *testing.T) {
	registry, mgr := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/s050-pic", s050TwoHTML))
	s050RaiseAlert(t, registry, mgr, "Held?")

	res := s050WithinSeconds(t, func() *tools.ToolResult {
		return parityExec(t, registry, "browser_screenshot",
			map[string]any{"selector": "#innocent", "area": "element"}) // selector needs area "element" (it excludes area "page")
	}, time.Second, "the element's picture")
	require.NotNil(t, res)
	require.True(t, res.IsError, "the picture is refused while the dialog is open; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "the tab is blocked by", "got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, `a alert dialog saying "Held?"`, "got: %s", res.ForLLM)
	require.Empty(t, res.Media, "no picture reached the answer")
	require.Empty(t, res.InspectionImages, "no inspection picture reached the answer")
}
