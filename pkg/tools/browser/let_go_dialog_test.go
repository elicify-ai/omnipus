package browser

// let_go_dialog_test.go: what is still pressed when the page opens a dialog
// (A28). It comes up exactly once when the dialog is answered, whoever answers
// and however late, and never in another page.
//
// These tests were written together with the code.

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const letGoScript = `<script>
var seen = [];
function see(what) { seen.push(what); if (parent !== window) { parent.postMessage(what, '*'); } }
addEventListener('message', function (e) { seen.push('frame: ' + e.data); });
addEventListener('mouseup', function () { see('mouse up'); });
addEventListener('keyup', function (e) { see(e.key + ' up'); });
</script>`

const letGoHTML = `<!doctype html><html><body>
<button id="one" onmousedown="alert('one')">one</button>
<button id="two" onmousedown="alert('one');alert('two')">two</button>` + letGoScript + `</body></html>`

// clickWithShift presses the button with Shift held. Its dialog opens on the press.
func clickWithShift(t *testing.T, registry *tools.ToolRegistry, args map[string]any) {
	t.Helper()
	args["modifiers"] = []any{"Shift"}
	res := parityExec(t, registry, "browser_click", args)
	require.False(t, res.IsError, "the click is done; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, `\"one\"`, "the click names the dialog")
}

// answerDialog answers the dialog with this text.
func answerDialog(t *testing.T, registry *tools.ToolRegistry, turn, text string) {
	t.Helper()
	ctx := parityAgentCtx(context.Background(), paritySessionKey, parityOwner, turn)
	require.Eventually(t, func() bool {
		res := registry.ExecuteWithContext(ctx, "browser_handle_dialog", map[string]any{"accept": true}, "", "", nil)
		return !res.IsError && strings.Contains(res.ForLLM, `"`+text+`"`)
	}, 5*time.Second, 50*time.Millisecond, "the dialog %q is answered", text)
}

// seenInPage reads what the page saw, past the tools: a tool would itself send
// what is still owed.
func seenInPage(t *testing.T, tab context.Context) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(tab, 5*time.Second)
	defer cancel()
	var seen string
	require.NoError(t, runTab(ctx, evaluateScript("seen.join(', ')", &seen)))
	return seen
}

// requireSeen waits until the page saw want, and checks that nothing follows.
func requireSeen(t *testing.T, tab context.Context, want string) {
	t.Helper()
	last := want[strings.LastIndex(want, ", ")+1:]
	require.Eventually(t, func() bool { return strings.Contains(seenInPage(t, tab), strings.TrimSpace(last)) },
		5*time.Second, 50*time.Millisecond, "the last one comes up")
	time.Sleep(300 * time.Millisecond)
	require.Equal(t, want, seenInPage(t, tab), "everything comes up once and in its order")
}

func TestLetGoBehindDialog_AnsweredAfterTheTimeLimitInTheNextTurn(t *testing.T) {
	const limit = 5 * time.Second
	registry, mgr := parityRegistryPageLimit(t, limit)
	parityNavigate(t, registry, a16PageServer(t).serveAt(t, "/let-go", letGoHTML))
	clickWithShift(t, registry, map[string]any{"selector": "#one"})
	_, _, tab := tabWithDialog(t, mgr)
	mgr.EndTurn(parityTurnID)
	time.Sleep(limit + time.Second)
	answerDialog(t, registry, "the-next-turn", "one")
	requireSeen(t, tab, "mouse up, Shift up")
}

func TestLetGoBehindDialog_TwoDialogsInARow(t *testing.T) {
	registry, mgr := parityRegistry(t)
	parityNavigate(t, registry, a16PageServer(t).serveAt(t, "/let-go", letGoHTML))
	clickWithShift(t, registry, map[string]any{"selector": "#two"})
	_, _, tab := tabWithDialog(t, mgr)
	answerDialog(t, registry, parityTurnID, "one")
	answerDialog(t, registry, parityTurnID, "two")
	requireSeen(t, tab, "mouse up, Shift up")
}

func TestLetGoBehindDialog_AnsweredByAPerson(t *testing.T) {
	registry, mgr := parityRegistry(t)
	parityNavigate(t, registry, a16PageServer(t).serveAt(t, "/let-go", letGoHTML))
	clickWithShift(t, registry, map[string]any{"selector": "#one"})
	_, _, tab := tabWithDialog(t, mgr)
	answer, cancel := context.WithTimeout(tab, 5*time.Second)
	defer cancel()
	require.NoError(t, handleJavaScriptDialogFn(answer, true, "", false), "answering the dialog past the tool")
	requireSeen(t, tab, "mouse up, Shift up")
}

func TestLetGoBehindDialog_AnotherPageGetsNothing(t *testing.T) {
	registry, mgr := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/let-go", letGoHTML))
	clickWithShift(t, registry, map[string]any{"selector": "#one"})
	_, _, tab := tabWithDialog(t, mgr)
	parityNavigate(t, registry, pages.serveAt(t, "/another", `<!doctype html><button id="plain">plain</button>`+letGoScript))
	res := parityExec(t, registry, "browser_click", map[string]any{"selector": "#plain"})
	require.False(t, res.IsError, "the click on the next page works; got: %s", res.ForLLM)
	requireSeen(t, tab, "mouse up") // of the click on this page
}

// The page of another site has a process of its own, and the tab is attached to
// it only until the end of the turn.
func TestLetGoBehindDialog_EmbeddedPageOfAnotherSiteInTheNextTurn(t *testing.T) {
	registry, mgr := parityRegistry(t)
	pages := a16PageServer(t)
	other := strings.Replace(pages.serveAt(t, "/let-go", letGoHTML), "127.0.0.1", "localhost", 1)
	parityNavigate(t, registry, pages.serveAt(t, "/outer", `<!doctype html><iframe title="Own" width="600" height="300" src="`+
		other+`"></iframe>`+letGoScript))
	clickWithShift(t, registry, map[string]any{"selector": "#one", "frame": "Own"})
	_, _, tab := tabWithDialog(t, mgr)
	mgr.EndTurn(parityTurnID)
	answerDialog(t, registry, "the-next-turn", "one")
	requireSeen(t, tab, "frame: mouse up, frame: Shift up")
}

// lateAnswer holds Chrome's answer to an event back until answered is closed.
type lateAnswer struct {
	answered      chan struct{}
	sent, waiting atomic.Int32
}

// unconfirmed sends the event of e with a late answer. arrives says whether the page
// gets the event before that or only then.
func unconfirmed(e lastEvent, arrives bool, late *lateAnswer) lastEvent {
	event := e.event
	e.event = tabActionFunc(func(ctx context.Context, s cdp.Session) error {
		late.sent.Add(1)
		late.waiting.Add(1)
		defer late.waiting.Add(-1)
		if arrives {
			if err := event.Do(ctx, s); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-late.answered:
		}
		if arrives {
			return nil
		}
		return event.Do(ctx, s)
	})
	return e
}

// openForLetGo opens the page and returns its tab and a pointer behind a dialog.
func openForLetGo(t *testing.T, html string) (*tools.ToolRegistry, context.Context, *pointer) {
	t.Helper()
	registry, mgr := parityRegistry(t)
	parityNavigate(t, registry, a16PageServer(t).serveAt(t, "/let-go", html))
	_, tab := onlyTab(t, mgr)
	return registry, tab, pointerBehindDialog(t, tab)
}

func pointerBehindDialog(t *testing.T, tab context.Context) *pointer {
	t.Helper()
	watch, end := context.WithCancelCause(tab)
	end(&dialogOpenedError{PendingDialog{Type: "alert", Message: "one"}})
	p, err := newPointer(tab, tab, func() bool { return false }, dialogWatch{ctx: watch, tab: tab, newTab: &atomic.Value{}})
	require.NoError(t, err)
	return p
}

func sendOwedWithin(t *testing.T, tab context.Context) {
	t.Helper()
	call, cancel := context.WithTimeout(tab, 5*time.Second)
	defer cancel()
	sendOwedReleases(call)
}

// Shift is down in the page, and Chrome takes the command that lets it go only after
// the first call has stopped waiting.
func TestLetGoBehindDialog_NotConfirmed_TheNextCallLetsGo(t *testing.T) {
	registry, tab, p := openForLetGo(t, letGoHTML)
	readLog := testsBaseCaptureLog(t)
	require.NoError(t, p.hold(tab, []chromedp.Modifier{chromedp.ModifierShift}))
	late := &lateAnswer{answered: make(chan struct{})}
	oweReleases(tab, []lastEvent{unconfirmed(p.stillDown()[0], false, late)})

	sendOwedWithin(t, tab)
	require.EqualValues(t, 1, late.sent.Load())
	require.Empty(t, seenInPage(t, tab), "Shift is still down")
	require.Contains(t, readLog(), "Letting go after a dialog is not confirmed", "the key that may be down is logged")

	time.AfterFunc(500*time.Millisecond, func() { close(late.answered) })
	res := parityExec(t, registry, "browser_hover", map[string]any{"selector": "#two"})
	require.False(t, res.IsError, "the next call works; got: %s", res.ForLLM)
	requireSeen(t, tab, "Shift up")
	sendOwedWithin(t, tab)
	require.EqualValues(t, 1, late.sent.Load(), "one release, sent once")
}

// A page that is opened meanwhile has nothing down, and nothing waits for the old one.
func TestLetGoBehindDialog_NotConfirmed_AnotherPageDoesNotWait(t *testing.T) {
	registry, tab, p := openForLetGo(t, letGoHTML)
	require.NoError(t, p.hold(tab, []chromedp.Modifier{chromedp.ModifierShift}))
	late := &lateAnswer{answered: make(chan struct{})}
	oweReleases(tab, []lastEvent{unconfirmed(p.stillDown()[0], false, late)})
	sendOwedWithin(t, tab)
	parityNavigate(t, registry, a16PageServer(t).serveAt(t, "/another", letGoHTML))

	began := time.Now()
	sendOwedWithin(t, tab)
	require.Less(t, time.Since(began), letGoTimeout/2)
	require.Empty(t, seenInPage(t, tab))
	require.EqualValues(t, 1, late.sent.Load())
}

// The key was down when the dialog opened, and its sign has not been typed yet.
func TestLetGoBehindDialog_NotConfirmed_ASignIsNeverTypedTwice(t *testing.T) {
	for _, arrives := range []bool{true, false} {
		_, tab, p := openForLetGo(t, `<!doctype html><input id="field" autofocus>`+letGoScript)
		require.NoError(t, runTab(tab, evaluateScript("document.getElementById('field').focus()", nil)))
		key := input.DispatchKeyEventParams{Type: input.DispatchKeyEventTypeKeyUp, Key: "a", Code: "KeyA", WindowsVirtualKeyCode: 65}
		sign := input.DispatchKeyEventParams{Type: input.DispatchKeyEventTypeChar, Text: "a", UnmodifiedText: "a", Key: "a"}
		p.key, p.sign = &key, &sign
		events := p.stillDown()
		require.Len(t, events, 2)
		late := &lateAnswer{answered: make(chan struct{})}
		events[0] = unconfirmed(events[0], arrives, late)
		oweReleases(tab, events)

		sendOwedWithin(t, tab)
		sendOwedWithin(t, tab)
		close(late.answered)
		sendOwedWithin(t, tab)
		requireSeen(t, tab, "a up")
		require.EqualValues(t, 1, late.sent.Load(), "a sign goes out once")
		var typed string
		require.NoError(t, runTab(tab, evaluateScript("document.getElementById('field').value", &typed)))
		require.Equal(t, "a", typed)
	}
}

// The page works for longer than a call waits for letting go. So the button came up,
// but Chrome's answer is late.
func TestLetGoBehindDialog_NotConfirmed_TheClickCountsOnce(t *testing.T) {
	registry, mgr := parityRegistry(t)
	parityNavigate(t, registry, a16PageServer(t).serveAt(t, "/let-go", `<!doctype html><button id="one" onmousedown="alert('one')"
onmouseup="var end = Date.now() + 3500; while (Date.now() < end) {}" onclick="clicks++">one</button><script>var clicks = 0;</script>`+letGoScript))
	clickWithShift(t, registry, map[string]any{"selector": "#one"})
	_, _, tab := tabWithDialog(t, mgr)
	answerDialog(t, registry, parityTurnID, "one")
	time.Sleep(letGoTimeout + 500*time.Millisecond)
	for try := 0; try < 5 && !strings.Contains(seenInPage(t, tab), "Shift up"); try++ {
		sendOwedWithin(t, tab) // as the next calls do
	}
	time.Sleep(300 * time.Millisecond)
	t.Logf("the page saw: %s", seenInPage(t, tab))
	require.Equal(t, "mouse up, Shift up", seenInPage(t, tab), "each comes up once")
	var clicks int
	require.NoError(t, runTab(tab, evaluateScript("clicks", &clicks)))
	require.Equal(t, 1, clicks, "the click counts once")
}
