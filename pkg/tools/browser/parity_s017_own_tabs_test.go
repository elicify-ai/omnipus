package browser

// parity_s017_own_tabs_test.go — FR-017 (row 17) "Own tabs while a person
// drives", the acceptance-level scenarios S-017.1 to S-017.5, S-017.7,
// S-017.10, S-017.12, S-017.13 and S-017.14.
//
// Whole-program rows (S-017.6, S-017.8, .9, .11, .15–.21) live in pkg/agent
// and pkg/gateway per the spec's level table and are NOT this file's:
// S-017.6 (the per-turn deferral counter) and S-017.8 (a person's message
// frees the wheel and forgets the three refusals) are rows about the TURN
// engine's ledger, and they are written in pkg/agent
// (browser_deferral_counter_test.go).
//
// Harness: ONE manager, TWO tool registries — the agent's registry resolves
// every call as a chat session (the package's standard fixedResolver), the
// person's registry resolves as the workspace operator. The person "holds
// the wheel" through mgr.Live().TakeControl on the operator's tab set —
// the same seam the package's control-gate tests use. Every call on either
// side carries its role's TURN id: the own set belongs to a turn (ADR-085),
// and a call without one could never close it.
//
// RED shape: today the person-driving refusal is the live-view deferral
// text (not M-67), open_tab is the escape hatch with its own rules, and the
// list payload has two groups, not three.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// parityWheel is one agent-with-a-driving-person harness: the person's
// registry (workspace operator), the agent's registry (a chat session), and
// the person's wheel.
type parityWheel struct {
	regAgent  *tools.ToolRegistry
	regPerson *tools.ToolRegistry
	mgr       *BrowserManager
	capture   *CaptureSession
	frameTS   uint32
}

// The three roles' turn ids. The own set belongs to a TURN (ADR-085), so
// every call carries its role's id — the agent's own tab set, the counter's
// ledger and the closing of both key off it. context.Background() has none,
// and a call without one could never close its set.
const (
	parityTurnAgent  = "parity-turn-agent-2306"
	parityTurnPerson = "parity-turn-person-2306"
	parityTurnHelper = "parity-turn-helper-2306"
)

func newParityWheel(t *testing.T) *parityWheel {
	t.Helper()
	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
	mgr, err := NewBrowserManager(parityCfg(t), ssrf)
	require.NoError(t, err)
	mgr.key = testKey
	t.Cleanup(mgr.Shutdown)

	w := &parityWheel{mgr: mgr}
	w.regAgent = tools.NewToolRegistry()
	require.NoError(t, RegisterTools(w.regAgent, newFixedResolver(mgr), true, t.TempDir(), true))
	w.regPerson = tools.NewToolRegistry()
	require.NoError(t, RegisterTools(w.regPerson, newOperatorResolver(mgr), true, t.TempDir(), true))
	return w
}

// takeWheel makes the person hold the wheel on their own tab set, as the
// viewer that is attached: "person" (personCaptureReady attaches as
// "person"). "human-viewer" is attached nowhere, so the product counted
// nobody as driving and the agent went on working in the person's tabs —
// the person's page froze and their typing was lost (S-017.2/.3).
func (w *parityWheel) takeWheel(t *testing.T) {
	t.Helper()
	require.True(t, w.mgr.Live().TakeControl(sessionKey(testKey, TabOwnerWorkspace()), "person"),
		"the person took the wheel")
}

// giveWheelBack gives the wheel back (S-017.13's "the wheel was given
// back"): the person's control ends AND the stood-down sets are released.
// ReleaseControl alone leaves the stand-down on — the agent's set would stay
// paused after the hand-back.
func (w *parityWheel) giveWheelBack(t *testing.T) {
	t.Helper()
	// Released as the same attached viewer that took it: "person".
	w.mgr.Live().ReleaseControl(sessionKey(testKey, TabOwnerWorkspace()), "person")
	w.mgr.Live().ReleaseAllStoodDown()
}

// exec runs a tool by name for one of the harness's roles, the way that
// role's call arrives: through registry.ExecuteWithContext with its own
// session key, owner and TURN id.
func (w *parityWheel) exec(t *testing.T, reg *tools.ToolRegistry, turn, name string, args map[string]any) *tools.ToolResult {
	t.Helper()
	role := "agent"
	switch turn {
	case parityTurnPerson:
		role = "person"
	case parityTurnHelper:
		role = "helper"
	}
	owner := ""
	if turn == parityTurnPerson {
		owner = "parity-person"
	}
	ctx := tools.WithSessionKey(context.Background(), "webchat:parity-2306-"+role)
	ctx = tools.WithSessionOwner(ctx, owner)
	// The arguments go through JSON once, exactly like a real call's: a Go
	// map in the test may carry []map[string]any, a decoded call never does
	// (S-049.4 — the call arrived as Go types and the tool's shape
	// check refused it as the wrong type).
	return reg.ExecuteWithContext(tools.WithTurnID(ctx, turn), name, parityArgs(t, args), "", "", nil)
}

// --- S-017.2/.3's person-side instrument (Live().Input plus
// CaptureSession.CommitFrameBoundary typed as the person;
// the page's own frame counter gives the rate; helpers after the issue-695
// trial, 695/logs/zz_trial_695_test.go.txt — no new seam needed). --------

// personTakeWheel attaches the live view the panel uses plus a capture
// session, then takes the wheel as the person on the operator's set.
func (w *parityWheel) personTakeWheel(t *testing.T) {
	t.Helper()
	w.personCaptureReady(t)
	w.takeWheel(t)
}

// personCaptureReady does personTakeWheel's setup WITHOUT taking the wheel:
// the live view attach, the capture session, the first frame transition.
// An S-049 row uses it so the person's own input path (personInput) is
// ready while the wheel is still free, and only the mid-action take is
// timed.
func (w *parityWheel) personCaptureReady(t *testing.T) {
	t.Helper()
	sid := sessionKey(testKey, TabOwnerWorkspace())
	live := w.mgr.Live()
	_, err := live.Attach(sid, "person",
		func(string) {}, func(bool) {}, func([]Tab, int) {})
	require.NoError(t, err, "the person's panel attaches")
	cs, err := NewCaptureSessionWithDeps(w.mgr, "parity", &fakeRelay{}, nil, nil)
	require.NoError(t, err, "the person's capture session starts")
	t.Cleanup(cs.Stop)
	// The harness's own input path reads the capture through w.capture
	// (personInput's frame-state loop), which crashed there on a nil
	// capture because only mgr.captures was set. Store it.
	w.capture = cs
	w.mgr.captureMu.Lock()
	if w.mgr.captures == nil {
		w.mgr.captures = map[string]*CaptureSession{}
	}
	w.mgr.captures[sid] = cs
	w.mgr.captureMu.Unlock()
	_, first, err := w.mgr.activeTargetSnapshot(sid)
	require.NoError(t, err, "the active tab is known")
	_, err = cs.BeginFrameTransition(string(first), 800, 600, 1)
	require.NoError(t, err, "the first frame transition begins")
	require.NoError(t, live.RefreshCaptureFrameContext(context.Background(), sid, cs))
}

// personInput sends one live input as the person, committing a frame
// boundary when the capture is between frames (the trial's retry loop).
func (w *parityWheel) personInput(t *testing.T, in LiveInput) {
	t.Helper()
	sid := sessionKey(testKey, TabOwnerWorkspace())
	deadline := time.Now().Add(10 * time.Second)
	for {
		f := w.capture.FrameState()
		if !f.Ready && f.Generation > 0 {
			w.frameTS += 3000
			w.capture.CommitFrameBoundary(f.Generation, f.TargetID, w.frameTS)
			f = w.capture.FrameState()
		}
		in.CaptureID, in.CaptureGeneration = f.CaptureID, f.Generation
		err := w.mgr.Live().Input(sid, "person", in)
		if err == nil {
			return
		}
		if !IsBenignLiveInputError(err) || time.Now().After(deadline) {
			t.Fatalf("the person's %s input failed: %v (frame %+v)", in.Kind, err, f)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// personTypes types text into the page as the person, letter batch by
// letter batch (the spec's pace: 20 letters per second).
func (w *parityWheel) personTypes(t *testing.T, text string) {
	t.Helper()
	w.personInput(t, LiveInput{Kind: "text", Text: text})
}

// personClickAt clicks the person's pointer at page coordinates.
func (w *parityWheel) personClickAt(t *testing.T, x, y float64) {
	t.Helper()
	for _, kind := range []string{"mouse_down", "mouse_up"} {
		w.personInput(t, LiveInput{Kind: kind, X: x, Y: y, HasXY: true, Button: "left"})
	}
}

// fpsOf measures the page's own render rate on one of the manager's tabs:
// two reads of the page's rAF counter, two seconds apart. It reads the
// manager's tab contexts directly (in-package instrument, like the trial's).
func (w *parityWheel) fpsOf(t *testing.T, sid string, tab int) float64 {
	t.Helper()
	w.mgr.mu.Lock()
	tabCtx := w.mgr.sessions[sid].tabs[tab].ctx
	w.mgr.mu.Unlock()
	read := func() float64 {
		v, err := chromedp.Run(tabCtx, chromedp.Evaluate[float64]("window.frames_"))
		require.NoError(t, err)
		return v
	}
	a, start := read(), time.Now()
	time.Sleep(2 * time.Second)
	return (read() - a) / time.Since(start).Seconds()
}

// TestParity_S017_1_OwnTabPersonUnchanged: while the person drives,
// browser_open_tab opens a tab of the agent's own; the agent reads, types
// and clicks there; the person's tab list and page are unchanged.
func TestParity_S017_1_OwnTabPersonUnchanged(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)

	// The person is on /keys, then takes the wheel.
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	w.takeWheel(t)

	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": srv.MainURL("/a")})
	require.NotNil(t, res)
	require.False(t, res.IsError, "open_tab must open the agent's own tab; got: %s", res.ForLLM)

	// The agent reads, types and clicks IN ITS OWN TAB.
	text, _ := decodeJSON(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text",
		map[string]any{"selector": "#visits"}).ForLLM)["text"].(string)
	require.True(t, strings.Contains(text, "Visits:"),
		"the agent reads its own tab (%s); got: %s", srv.MainURL("/a"), text)

	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_click", map[string]any{"text": "B"})
	require.False(t, res.IsError, "the agent clicks in its own tab; got: %s", res.ForLLM)
	text, _ = decodeJSON(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text",
		map[string]any{"selector": "#text"}).ForLLM)["text"].(string)
	require.True(t, strings.Contains(text, "This is B"),
		"the click moved the agent's own tab to /b; got: %s", text)

	// The person's tab list and page are unchanged: still exactly the /keys
	// tab, still showing the keys page.
	res = w.exec(t, w.regPerson, parityTurnPerson, "browser_list_tabs", map[string]any{})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	data := decodeJSON(t, res.ForLLM)
	tabs, _ := data["tabs"].([]any)
	require.Len(t, tabs, 1, "the person's tab list is unchanged")
	one, _ := tabs[0].(map[string]any)
	url, _ := one["url"].(string)
	require.True(t, strings.Contains(url, "/keys"),
		"the person's page is unchanged (still /keys); got: %s", url)
}

// TestParity_S017_2_PersonTypingUnmoved: the person types 200 letters,
// 20 per second, cursor in the middle; the agent opens a tab of its own and
// works there; all 200 letters stay in the field in order, focus stays on
// the person's field, and the person's tab stays in front. The person's
// keystrokes go through the real live-input path (Live().Input as the
// person, the panel's own frame handling), the page is read directly in Chrome.
func TestParity_S017_2_PersonTypingUnmoved(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate",
		map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	w.personTakeWheel(t)

	// Cursor in the middle: the person clicks into the field.
	sid := sessionKey(testKey, TabOwnerWorkspace())
	w.mgr.mu.Lock()
	tabCtx := w.mgr.sessions[sid].tabs[0].ctx
	w.mgr.mu.Unlock()
	box, err := chromedp.Run(tabCtx, chromedp.Evaluate[[]float64](
		`(() => { const b = document.getElementById('in').getBoundingClientRect(); return [b.x, b.y]; })()`))
	require.NoError(t, err)
	w.personClickAt(t, box[0]+20, box[1]+5)

	const batch = "abcdefghijklmnopqrst" // 20 letters — one second's worth
	personTyping := func() {
		for i := 0; i < 10; i++ {
			w.personTypes(t, batch)
			time.Sleep(1 * time.Second)
		}
	}

	// The agent works in its own tab WHILE the person types.
	type agentWork struct{ text string }
	work := make(chan agentWork, 1)
	go func() {
		var out agentWork
		defer func() { work <- out }()
		r := w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab",
			map[string]any{"url": srv.MainURL("/a")})
		out.text = "open_tab: " + fmtBool(r.IsError)
		r = w.exec(t, w.regAgent, parityTurnAgent, "browser_click", map[string]any{"text": "B"})
		out.text += " click: " + fmtBool(r.IsError)
	}()
	personTyping()

	// All 200 letters in order, focus on the person's field, their tab in
	// front — read directly in Chrome.
	got, err := chromedp.Run(tabCtx, chromedp.Evaluate[string](
		`JSON.stringify({value: document.getElementById('in').value,`+
			` focus: document.activeElement.id, front: document.hasFocus()})`))
	require.NoError(t, err)
	require.Contains(t, got, strings.Repeat(batch, 10),
		"all 200 letters reached the field in order (plus fixture hello); got: %s", got)
	require.Contains(t, got, `"focus":"in"`, "the person's field kept focus; got: %s", got)

	done := <-work
	t.Logf("agent worked while the person typed: %s", done.text)
	_, _, active, err := w.mgr.ListTabsState(sid)
	require.NoError(t, err)
	require.Equal(t, 0, active, "the person's tab stays in front")
}

func fmtBool(b bool) string {
	if b {
		return "error"
	}
	return "ok"
}

// s017MovingPageHTML is the row's own page: the rAF counter of the shared
// fixture PLUS a box that moves on every frame. A page where nothing moves
// lets the browser's own frame saving produce the pictures, so the rate
// would measure the saving and not the background tab; with a box
// moving all the time, every frame carries real work and the rate is the
// tab's own.
const s017MovingPageHTML = `<!doctype html><html><body style="margin:0;height:400px">
<div id="mover" style="position:absolute;left:0;top:0;width:40px;height:40px;background:#345"></div>
<script>
window.frames_ = 0;
(function frame(t) {
  window.frames_++;
  var m = document.getElementById('mover');
  m.style.transform = 'translate(' + (Math.sin((t || 0) / 200) * 120 + 160) + 'px,' +
    (Math.cos((t || 0) / 200) * 120 + 160) + 'px)';
  requestAnimationFrame(frame);
})();
</script>
</body></html>`

// TestParity_S017_3_LiveViewPictureRate: with the live view open (the
// person attached and capturing), the agent opens a tab of its own and works
// there; the person's page's own render rate stays within 10 % of before
// (the page's rAF counter is the instrument).
func TestParity_S017_3_LiveViewPictureRate(t *testing.T) {
	// The row's own page server: the moving page lives here, not on the
	// shared fixture (its other pages must not learn to move).
	mux := http.NewServeMux()
	mux.HandleFunc("/moving", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(s017MovingPageHTML))
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "the moving page's server listens")
	pageSrv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = pageSrv.Serve(ln) }()
	t.Cleanup(func() { _ = pageSrv.Close() })
	movingURL := fmt.Sprintf("http://127.0.0.1:%d/moving", portOf(t, ln))

	srv := parityPages(t)
	w := newParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate",
		map[string]any{"url": movingURL})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	w.personTakeWheel(t)

	sid := sessionKey(testKey, TabOwnerWorkspace())
	before := w.fpsOf(t, sid, 0)
	require.Greater(t, before, float64(10), "the page renders before the agent works")

	// The agent opens its own tab and works there.
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab",
		map[string]any{"url": srv.MainURL("/a")})
	require.False(t, res.IsError, "the agent's own tab opens; got: %s", res.ForLLM)
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text",
		map[string]any{"selector": "#visits"})
	require.False(t, res.IsError, "the agent works in its own tab; got: %s", res.ForLLM)

	during := w.fpsOf(t, sid, 0)
	require.Greater(t, during, before*0.9,
		"the person's page keeps rendering within 10 %% of before (before %.1f, during %.1f)",
		before, during)
}

// TestParity_S017_4_OwnTabSharesLogins: signed in on /login in the normal
// tab, the agent's own tab opens /account and reads "Hello Mia" — logins
// are shared with the normal tabs, same browser.
func TestParity_S017_4_OwnTabSharesLogins(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)

	// The person signs in on /login in THEIR tab (the browser's profile
	// cookie is shared by every tab of this browser).
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/login")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	res = w.exec(t, w.regPerson, parityTurnPerson, "browser_type",
		map[string]any{"selector": "#username", "text": browserpages.LoginUser})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	res = w.exec(t, w.regPerson, parityTurnPerson, "browser_type",
		map[string]any{"selector": "#password", "text": browserpages.LoginPassword})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	res = w.exec(t, w.regPerson, parityTurnPerson, "browser_click", map[string]any{"selector": "#signin"})
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	w.takeWheel(t)

	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": srv.MainURL("/account")})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	// /account answers "Hello Mia" only to a signed-in browser: the agent's
	// own tab shares the logins. The greeting fills in after the page's own
	// fetch, so poll until it settles.
	require.Eventually(t, func() bool {
		r := w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"selector": "#greeting"})
		if r.IsError {
			return false
		}
		text, _ := decodeJSON(t, r.ForLLM)["text"].(string)
		return strings.Contains(text, "Hello Mia")
	}, 5*time.Second, 200*time.Millisecond,
		"the agent's own tab is signed in like the normal tabs (Hello Mia)")
}

// TestParity_S017_5_NoOwnTabClickRefusedM67: without an extra tab, a click
// while the person drives is a DEFERRED call (ADR-085 D2 — not an error)
// carrying M-67, which NAMES browser_open_tab.
func TestParity_S017_5_NoOwnTabClickRefusedM67(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/a")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	w.takeWheel(t)

	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_click", map[string]any{"text": "B"})
	wantDeferred(t, res, "browser_click",
		"a person is driving the browser, so nothing was done",
		"Open a tab of your own with browser_open_tab",
		"or wait for the person's message")
}

// TestParity_S017_7_AfterRefusalsAnOwnTabOpens: three refusals, then
// open_tab /a opens, and the next read works.
func TestParity_S017_7_AfterRefusalsAnOwnTabOpens(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/a")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	w.takeWheel(t)

	for i := 0; i < 3; i++ {
		refused := w.exec(t, w.regAgent, parityTurnAgent, "browser_click", map[string]any{"text": "B"})
		wantDeferred(t, refused, "browser_click",
			"a person is driving the browser, so nothing was done")
	}

	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": srv.MainURL("/a")})
	require.NotNil(t, res)
	require.False(t, res.IsError, "after three refusals the own tab opens; got: %s", res.ForLLM)

	text, _ := decodeJSON(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text",
		map[string]any{"selector": "#visits"}).ForLLM)["text"].(string)
	require.True(t, strings.Contains(text, "Visits:"), "the next read works; got: %s", text)
}

// TestParity_S017_10_HandoverFromExtraTabSaysM31: from the agent's extra tab,
// browser_handover says the person cannot see this tab, puts the address
// into the answer (M-31), and hands nothing over.
func TestParity_S017_10_HandoverFromExtraTabSaysM31(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	w.takeWheel(t)

	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": srv.MainURL("/a")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_handover", map[string]any{"reason": "need the person"})
	// M-31 is a normal result, not an error (spec S-017.10: "not as an
	// error"): nothing was handed over, and the answer tells the agent what
	// to do once the wheel is back.
	require.NotNil(t, res)
	require.False(t, res.IsError, "M-31 is not an error (spec S-017.10); got: %s", res.ForLLM)
	text := res.ForLLM
	require.Contains(t, text, "the person can't see this tab", "got: %s", text)
	require.Contains(t, text, "nothing was handed over", "got: %s", text)
	require.Contains(t, text, srv.MainURL("/a"),
		"M-31 puts the tab's address into the answer; got: %s", text)

	// Nothing handed over: the person still holds the wheel on their set.
	require.True(t, w.mgr.Live().IsControlled(sessionKey(testKey, TabOwnerWorkspace())),
		"the person's wheel is untouched")
}

// TestParity_S017_12_ChromeRestartNoExtraTab: extra tab open, Chrome is
// killed and starts again — no extra tab, the person's set is restored as
// today.
func TestParity_S017_12_ChromeRestartNoExtraTab(t *testing.T) {
	srv := parityPages(t)
	cfg := parityCfgProfile(t, t.TempDir())
	// A fresh normal set lands on this page; no old target identity or URL is
	// promised to survive a Chrome crash.
	cfg.StartPageURL = srv.MainURL("/keys")
	coord := NewBrowserCoordinator(t.TempDir(), cfg)
	t.Cleanup(coord.Shutdown)

	// Count only successful real launches, not probes or calls to a fake.
	launch := coord.pipeLauncher
	var startsMu sync.Mutex
	var starts []*exec.Cmd
	coord.pipeLauncher = func(ctx context.Context, path string, options pipeLaunchConfig) (*pipeLaunchResult, error) {
		result, err := launch(ctx, path, options)
		if err == nil && result != nil && result.cmd != nil && result.cmd.Process != nil {
			startsMu.Lock()
			starts = append(starts, result.cmd)
			startsMu.Unlock()
		}
		return result, err
	}
	launched := func() []*exec.Cmd {
		startsMu.Lock()
		defer startsMu.Unlock()
		return append([]*exec.Cmd(nil), starts...)
	}

	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
	mgr, err := NewBrowserManager(cfg, ssrf)
	require.NoError(t, err)
	mgr.AttachSharedChrome(coord, testKey)
	t.Cleanup(mgr.Shutdown)
	regAgent := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(regAgent, newFixedResolver(mgr), true, t.TempDir(), true))
	regPerson := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(regPerson, newOperatorResolver(mgr), true, t.TempDir(), true))
	w := &parityWheel{regAgent: regAgent, regPerson: regPerson, mgr: mgr}

	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	w.takeWheel(t)
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": srv.MainURL("/a")})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	own, err := TabOwnerTurn(parityTurnAgent)
	require.NoError(t, err)
	ownSID := sessionKey(testKey, own)
	_, extra, _, err := mgr.ListTabsState(ownSID)
	require.NoError(t, err)
	require.Len(t, extra, 1, "premise: the agent really opened one extra tab")
	require.Contains(t, w.targetURLs(t), srv.MainURL("/a"), "premise: the extra page is really in Chrome")
	require.Contains(t, w.targetURLs(t), srv.MainURL("/keys"), "premise: the person's page is really in Chrome")

	first := launched()
	require.Len(t, first, 1, "exactly one real Chrome started before the crash")
	firstPID := first[0].Process.Pid
	require.Positive(t, firstPID)
	require.Equal(t, firstPID, coord.PID(), "the coordinator owns the Chrome this test will kill")
	firstRoot, ok := coord.RootContext()
	require.True(t, ok)
	firstBrowser := chromedp.FromContext(firstRoot).Browser
	require.NotNil(t, firstBrowser)
	t.Logf("Chrome start 1: pid=%d", firstPID)
	require.NoError(t, first[0].Process.Kill(), "kill only the test coordinator's first real Chrome")

	// The real coordinator observes the lost pipe and relaunches. A normal
	// person-driving refusal cannot satisfy this restart observation.
	require.Eventually(t, func() bool {
		select {
		case <-firstBrowser.LostConnection:
		default:
			return false
		}
		commands := launched()
		if len(commands) != 2 {
			return false
		}
		coord.mu.Lock()
		ready := coord.launched && coord.rootCtx != nil && coord.rootCtx.Err() == nil
		coord.mu.Unlock()
		return ready && coord.PID() == commands[1].Process.Pid && coord.PID() != firstPID
	}, 30*time.Second, 500*time.Millisecond, "the coordinator starts a second real Chrome after the first connection dies")
	second := launched()
	require.Len(t, second, 2, "Chrome must have started twice, not merely returned a non-error answer")
	require.NotEqual(t, firstPID, second[1].Process.Pid)
	t.Logf("Chrome start 2: pid=%d; successful real starts=%d", second[1].Process.Pid, len(second))

	root, ok := coord.RootContext()
	require.True(t, ok)
	browser := chromedp.FromContext(root).Browser
	require.NotNil(t, browser)
	require.NotSame(t, firstBrowser, browser, "the recovered pipe belongs to the second Chrome")
	pageURLs := func() []string {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		listed, listErr := cdp.Call(ctx, browser, target.GetTargets, target.GetTargetsParams{})
		require.NoError(t, listErr, "the restarted Chrome answers its actual page-target list")
		var urls []string
		for _, info := range listed.TargetInfos {
			if info.Type == "page" {
				urls = append(urls, info.URL)
			}
		}
		return urls
	}
	require.NotContains(t, pageURLs(), srv.MainURL("/a"), "no extra tab comes back in the real restarted Chrome")
	_, extra, _, err = mgr.ListTabsState(ownSID)
	require.NoError(t, err)
	require.Len(t, extra, 0, "the crashed turn's extra set has no tab")

	// Reconnect the person's normal set as the live panel does. Read the page
	// itself: !IsError on a gated navigation is not evidence of recovery.
	connectCtx, cancelConnect := context.WithTimeout(context.Background(), mgr.PageTimeout())
	defer cancelConnect()
	personCtx, err := mgr.SessionContext(connectCtx, mgr.OperatorSessionID())
	require.NoError(t, err, "the person's normal set is usable again through the same manager")
	readCtx, cancelRead := context.WithTimeout(personCtx, 5*time.Second)
	defer cancelRead()
	location, err := chromedp.Run(readCtx, chromedp.Location())
	require.NoError(t, err, "the person's recovered page answers a real browser read")
	require.Equal(t, srv.MainURL("/keys"), location, "the normal set reached its configured recovery page")
	value, err := chromedp.Run(readCtx, chromedp.Value("#in"))
	require.NoError(t, err)
	require.Equal(t, "hello", value, "the recovered normal page really loaded the test fixture")
	state, personTabs, active, err := mgr.ListTabsState(mgr.OperatorSessionID())
	require.NoError(t, err)
	require.Equal(t, TabStateOpen, state, "the person's normal set is restored")
	require.Len(t, personTabs, 1)
	require.Equal(t, 0, active)

	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_list_tabs", map[string]any{})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "/a", "no extra tab comes back after the restart; got: %s", res.ForLLM)
	require.NotContains(t, pageURLs(), srv.MainURL("/a"), "restoring the person's set must not restore an extra tab")
	_, extra, _, err = mgr.ListTabsState(ownSID)
	require.NoError(t, err)
	require.Len(t, extra, 0, "the listing must not recreate the turn's extra set")
	require.Len(t, launched(), 2, "restoring the person's set must not launch a third Chrome")
}

// TestParity_S017_13_ListTabsThreeGroups: the wheel was given back; list
// tabs shows three groups — the person's, the agent's normal, the agent's
// extra (which stays listed until the turn ends) — and each number leads to
// the tab it names.
func TestParity_S017_13_ListTabsThreeGroups(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	w.takeWheel(t)
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": srv.MainURL("/a")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	w.giveWheelBack(t)

	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_list_tabs", map[string]any{})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	// Three groups: the operator's tabs, the agent's own tabs, and the
	// extra tabs — the extra tab's address is in the payload, in a group of
	// its own (the shape is the implementation's; the three groups and the
	// address are the spec's).
	require.Contains(t, res.ForLLM, "/keys", "the person's group lists their tab")
	require.Contains(t, res.ForLLM, "/a", "the extra tab stays listed after hand-back")
	data := decodeJSON(t, res.ForLLM)
	require.Contains(t, data, "operator_tabs", "the person's group is named")
	groupNames := 0
	for key := range data {
		if strings.Contains(key, "tab") || strings.Contains(key, "extra") {
			groupNames++
		}
	}
	require.GreaterOrEqual(t, groupNames, 3,
		"three groups are listed (person, own, extra); got keys of: %s", res.ForLLM)

	// Each number leads to the tab it names. After the hand-back the agent's
	// next call acts in its NORMAL tab, so it must switch by the listed
	// number before reading the extra tab's page: find the extra tab's index in the payload,
	// switch to it, and only then read.
	var extraIndex float64
	var findExtra func(node any)
	findExtra = func(node any) {
		switch v := node.(type) {
		case []any:
			for _, e := range v {
				findExtra(e)
			}
		case map[string]any:
			url, _ := v["url"].(string)
			if strings.Contains(url, "/a") {
				if idx, ok := v["index"].(float64); ok {
					extraIndex = idx
				}
			}
			for _, e := range v {
				findExtra(e)
			}
		}
	}
	findExtra(data)
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_switch_tab",
		map[string]any{"index": extraIndex})
	require.False(t, res.IsError,
		"switching by the listed number works; got: %s", res.ForLLM)

	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"selector": "#visits"})
	require.False(t, res.IsError, "reading after hand-back works; got: %s", res.ForLLM)
	text, _ := decodeJSON(t, res.ForLLM)["text"].(string)
	require.True(t, strings.Contains(text, "Visits:"),
		"the number led to the tab it names (the extra tab's /a); got: %s", text)
}

// TestParity_S017_14_HelperLockedOutOfPersonsTab: a helper of the agent
// cannot click in the person's tab — refused as today, and the person's page
// is untouched.
func TestParity_S017_14_HelperLockedOutOfPersonsTab(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	w.takeWheel(t)

	// A helper: another chat session's resolver on the same manager.
	helperReg := tools.NewToolRegistry()
	helperOwner, err := TabOwnerSession("helper-chat-2306")
	require.NoError(t, err)
	require.NoError(t, RegisterTools(helperReg, &fixedResolver{mgr: w.mgr, key: testKey, owner: helperOwner},
		true, t.TempDir(), true))

	res = w.exec(t, helperReg, parityTurnHelper, "browser_click", map[string]any{"text": "B"})
	// The helper's click is a DEFERRED call (ADR-085 D2), not an error: it
	// has no tab of its own and cannot reach the person's.
	wantDeferred(t, res, "browser_click")

	// The person still holds the wheel, and the person's page is untouched.
	// The page is read DIRECTLY in Chrome — reading it through
	// browser_get_text on the person's set would itself be a gated capture
	// now (ADR-085 D5 moved get_text into the capture class), so the direct
	// read is the honest instrument here.
	require.True(t, w.mgr.Live().IsControlled(sessionKey(testKey, TabOwnerWorkspace())),
		"the person still holds the wheel")
	personCtx, err := w.mgr.Session(w.mgr.OperatorSessionID())
	require.NoError(t, err, "the person's tab is open in Chrome")
	fieldValue, err := chromedp.Run(personCtx, chromedp.Value("#in"))
	require.NoError(t, err, "reading the person's field directly")
	require.True(t, strings.Contains(fieldValue, "hello"),
		"the person's page is untouched (the keys field still holds hello); got: %q", fieldValue)
}

// secondAgentRegistry builds a registry for a SECOND chat of the same agent:
// its resolver addresses another transcript's tab set on the same manager,
// the way two chats of one agent are two tab-set owners (key_test.go's
// TestTabs_OwnerKeyIsTranscriptNotRouting).
func secondAgentRegistry(t *testing.T, w *parityWheel, chat string) *tools.ToolRegistry {
	t.Helper()
	owner, err := TabOwnerSession(chat)
	require.NoError(t, err)
	reg := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(reg, &fixedResolver{mgr: w.mgr, key: testKey, owner: owner},
		true, t.TempDir(), true))
	return reg
}

// TestParity_S017_16_TwoChatsSameAgentIsolated: two chats with the same
// agent, a turn running in each, each with a tab of its own. Each lists its
// tabs, acts by the other's tab number — and sees and reaches none of the
// other's. When the first turn ends, its tab set is gone and the second's
// still answers.
func TestParity_S017_16_TwoChatsSameAgentIsolated(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	w.takeWheel(t)

	regB := secondAgentRegistry(t, w, "parity-chat-b-2306")

	// A tab of its own for each chat, while the person drives.
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": srv.MainURL("/a")})
	require.False(t, res.IsError, "chat A's own tab opens; got: %s", res.ForLLM)
	res = w.exec(t, regB, parityTurnHelper, "browser_open_tab", map[string]any{"url": srv.MainURL("/b")})
	require.False(t, res.IsError, "chat B's own tab opens; got: %s", res.ForLLM)

	// B lists its tabs: its own /b is there, A's /a is not.
	res = w.exec(t, regB, parityTurnHelper, "browser_list_tabs", map[string]any{})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "/b", "B sees its own tab")
	require.NotContains(t, res.ForLLM, "/a", "B must not see A's tab")

	// B reads without switching: its own tab is the active one, and it never
	// shows A's page. A call names an element to read (selector "body").
	res = w.exec(t, regB, parityTurnHelper, "browser_get_text", map[string]any{"selector": "body"})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "This is B.", "B reads its own tab")
	require.NotContains(t, res.ForLLM, "Page A", "B never reads A's tab")

	// B acts "by the other's number": across the browser's tabs 0 is the
	// person's, 1 is B's own — 2 is the number only A's set holds. B closing
	// that number must not land in A's set, whatever B's own answer is.
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": srv.MainURL("/a")})
	require.False(t, res.IsError, "chat A opens a second own tab; got: %s", res.ForLLM)
	res = w.exec(t, regB, parityTurnHelper, "browser_close_tab", map[string]any{"index": 2})
	// Whether B's index 2 is refused (out of range) or closed is B's own
	// set's business; the row's oracle is that A's tabs survive it.
	require.NotNil(t, res, "the close answered at all")

	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"selector": "body"})
	require.False(t, res.IsError, "A's tab survives everything B did; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "Page A", "A's page is intact")

	// The first turn ends: its tab set is gone, the second's is still there
	// and answers.
	w.mgr.EndTurn(parityTurnAgent)
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_list_tabs", map[string]any{})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "/a", "the first turn's tabs are gone after its end")
	res = w.exec(t, regB, parityTurnHelper, "browser_get_text", map[string]any{"selector": "body"})
	require.False(t, res.IsError, "the second turn's tab is still there and answers; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "This is B.", "the second turn's own page")
}

// TestParity_S017_17_AgentAndHelperEachInTheirOwnTab: the agent and its
// helper both open a tab of their own and type in theirs at once; each text
// lands in its own tab only.
func TestParity_S017_17_AgentAndHelperEachInTheirOwnTab(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	w.takeWheel(t)

	regHelper := secondAgentRegistry(t, w, "parity-helper-2306")

	// A tab of its own for each, both on /form so both have the same field
	// to type into — in DIFFERENT tab sets.
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": srv.MainURL("/form")})
	require.False(t, res.IsError, "the agent's own tab opens; got: %s", res.ForLLM)
	res = w.exec(t, regHelper, parityTurnHelper, "browser_open_tab", map[string]any{"url": srv.MainURL("/form")})
	require.False(t, res.IsError, "the helper's own tab opens; got: %s", res.ForLLM)

	// Both type in theirs AT ONCE.
	var agentRes, helperRes *tools.ToolResult
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		agentRes = w.exec(t, w.regAgent, parityTurnAgent, "browser_type",
			map[string]any{"selector": "#f-name", "clear": true, "text": "agent text"})
	}()
	go func() {
		defer wg.Done()
		helperRes = w.exec(t, regHelper, parityTurnHelper, "browser_type",
			map[string]any{"selector": "#f-name", "clear": true, "text": "helper text"})
	}()
	wg.Wait()
	require.False(t, agentRes.IsError, "the agent typed in its own tab; got: %s", agentRes.ForLLM)
	require.False(t, helperRes.IsError, "the helper typed in its own tab; got: %s", helperRes.ForLLM)

	// Each text is in its own tab only.
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"selector": "#f-name"})
	require.Contains(t, res.ForLLM, "agent text", "the agent reads its own text")
	require.NotContains(t, res.ForLLM, "helper text", "the helper's text never crossed over")
	res = w.exec(t, regHelper, parityTurnHelper, "browser_get_text", map[string]any{"selector": "#f-name"})
	require.Contains(t, res.ForLLM, "helper text", "the helper reads its own text")
	require.NotContains(t, res.ForLLM, "agent text", "the agent's text never crossed over")
}

// S-017.20 has MOVED to pkg/agent (browser_agent_deleted_reload_test.go): the row is about the
// reload of the configuration that deleting an agent triggers, and that
// seam is the agent loop's (loop_wire.go's prune pass), not a parity-wheel
// seam — and the reload must keep the workspace's
// running browser, its tabs and the person's wheel, while the deleted
// agent's own tab goes. Ending the turn here covered only the second half.

// TestParity_S017_21_ProgramRestartNoExtraTabComesBack: extra tab open, the
// program ends and starts — no extra tab comes back. The program end is the
// manager shutdown in AgentLoop.Close's order; the start is a fresh manager
// on the SAME profile directory. Tab sets are process memory (manager.go's
// sessions map), so a set that "came back" would mean a persisted or
// restored extra tab — exactly what this row forbids. Chrome's own
// restore-on-start behaviour is S-017.12's surface, already covered above.
func TestParity_S017_21_ProgramRestartNoExtraTabComesBack(t *testing.T) {
	profile := t.TempDir()
	srv := parityPages(t)
	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
	mgr, err := NewBrowserManager(parityCfgProfile(t, profile), ssrf)
	require.NoError(t, err)
	mgr.key = testKey
	regAgent := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(regAgent, newFixedResolver(mgr), true, t.TempDir(), true))
	regPerson := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(regPerson, newOperatorResolver(mgr), true, t.TempDir(), true))
	w := &parityWheel{regAgent: regAgent, regPerson: regPerson, mgr: mgr}

	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	w.takeWheel(t)
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": srv.MainURL("/a")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	own, err := TabOwnerTurn(parityTurnAgent)
	require.NoError(t, err)
	require.Equal(t, TabStateOpen,
		mustListState(t, mgr, sessionKey(testKey, own)),
		"premise: the agent's own set exists before the restart")

	// The program ends: the manager shuts down (AgentLoop.Close's first
	// step), then the whole test's Chrome with it.
	mgr.Shutdown()

	// The program starts again: a fresh manager on the same profile, and
	// FRESH REGISTRIES ON IT — w.regAgent/w.regPerson still lead to the old,
	// shut-down manager, and no row of this test may drive that one after the restart.
	mgr2, err := NewBrowserManager(parityCfgProfile(t, profile), ssrf)
	require.NoError(t, err)
	mgr2.key = testKey
	t.Cleanup(mgr2.Shutdown)
	regAgent2 := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(regAgent2, newFixedResolver(mgr2), true, t.TempDir(), true))
	regPerson2 := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(regPerson2, newOperatorResolver(mgr2), true, t.TempDir(), true))

	// No extra tab comes back: no set for the agent's turn ...
	require.Equal(t, TabStateNoContext,
		mustListState(t, mgr2, sessionKey(testKey, own)),
		"the agent's turn-owned set did not come back after the restart")
	transcript, err := TabOwnerSession("webchat:parity-2306-agent")
	require.NoError(t, err)
	require.Equal(t, TabStateNoContext,
		mustListState(t, mgr2, sessionKey(testKey, transcript)),
		"the agent's transcript set did not come back either")
	// ... and when the new program drives Chrome again, no /a tab is there.
	res2 := w.exec(t, regPerson2, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res2.IsError, "the new program drives Chrome again; got: %s", res2.ForLLM)
	require.Equal(t, TabStateNoContext,
		mustListState(t, mgr2, sessionKey(testKey, own)),
		"still no agent set after the new program's first call")
}

// mustListState reads one set's TabState and fails the test on a real lookup
// error ("nothing here" is a state, not an error — manager_tabs.go).
func mustListState(t *testing.T, mgr *BrowserManager, sid string) TabState {
	t.Helper()
	state, _, _, err := mgr.ListTabsState(sid)
	require.NoError(t, err, "ListTabsState(%s)", sid)
	return state
}

// TestParity_S017_22_HandClosedTabSaysGone: the agent's extra tab is closed
// by hand (the way Chrome's own close does it: the target is destroyed
// under the manager); the agent's next read THERE refuses and says that the
// tab is gone — never "not known whether it arrived" (FR-050's distinction)
// — and Chrome's full list of tab identities is the same before and after
// the call: the refused call must not rebuild a set (that would change the
// target list).
func TestParity_S017_22_HandClosedTabSaysGone(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	w.takeWheel(t)
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": srv.MainURL("/a")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	own, err := TabOwnerTurn(parityTurnAgent)
	require.NoError(t, err)
	sid := sessionKey(testKey, own)

	// Chrome's full list of tab identities, read on the browser's own CDP
	// session (the package's runTab + cdp.Call form, as coordinator_window_
	// size_test.go uses it).
	w.mgr.mu.Lock()
	browserCtx := w.mgr.sessions[sid].browserCtx
	w.mgr.mu.Unlock()
	require.NotNil(t, browserCtx, "the agent's set has a browser")
	pageIDs := func() map[string]bool {
		var ids map[string]bool
		require.NoError(t, runTab(browserCtx, tabActionFunc(func(ctx context.Context, s cdp.Session) error {
			res, callErr := cdp.Call(ctx, s, target.GetTargets, target.GetTargetsParams{})
			if callErr != nil {
				return callErr
			}
			ids = map[string]bool{}
			for _, ti := range res.TargetInfos {
				if ti.Type == "page" {
					ids[string(ti.TargetID)] = true
				}
			}
			return nil
		})), "Chrome's target list")
		return ids
	}

	// Close the extra tab BY HAND: Chrome's own close destroys the target.
	w.mgr.mu.Lock()
	tabCtx := w.mgr.sessions[sid].tabs[0].ctx
	w.mgr.mu.Unlock()
	var targetID string
	require.NoError(t, runTab(tabCtx, tabActionFunc(func(ctx context.Context, s cdp.Session) error {
		info, callErr := cdp.Call(ctx, s, target.GetTargetInfo, target.GetTargetInfoParams{})
		if callErr != nil {
			return callErr
		}
		if info.TargetInfo == nil {
			return errors.New("no target info for the extra tab")
		}
		targetID = string(info.TargetInfo.TargetID)
		return nil
	})), "the extra tab's target id")
	// The close itself goes through the browser's own CDP connection, not
	// through the tab: chromedp refuses target.CloseTarget on a tab-bound
	// session. The product sends the same
	// command via its browser handle for the same reason.
	w.mgr.mu.Lock()
	browser := chromedp.FromContext(browserCtx).Browser
	w.mgr.mu.Unlock()
	require.NotNil(t, browser, "the browser's own CDP connection")
	closeCtx, cancelClose := context.WithTimeout(context.Background(), 5*time.Second)
	_, err = cdp.Call(closeCtx, browser, target.CloseTarget, target.CloseTargetParams{TargetID: target.ID(targetID)})
	cancelClose()
	require.NoError(t, err, "the hand close")
	require.Eventually(t, func() bool { return !pageIDs()[targetID] },
		10*time.Second, 100*time.Millisecond, "Chrome destroyed the target")

	// The list "before" is taken NOW — after the hand close, once the closed
	// tab is really gone from Chrome's list, right before the call: the row compares
	// the list the refused
	// call must leave alone.
	before := pageIDs()
	require.NotContains(t, before, targetID, "premise: the closed tab is out of the list")

	// The agent reads THERE. The read names its element, so the only reason
	// left to refuse it is the gone tab.
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"selector": "body"})
	require.True(t, res.IsError, "the read refuses; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "your own tab is gone",
		"the refusal says that the tab is gone; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "not known whether it arrived",
		"a gone tab is not an unknown arrival (FR-050); got: %s", res.ForLLM)

	// Chrome's full list of tab identities is the same before and after the
	// call: nothing was rebuilt, nobody else's tab was touched.
	after := pageIDs()
	require.Equal(t, before, after,
		"the refused call changed Chrome's tab identities (before %v, after %v)", before, after)
}

// targetURLs lists every page target's URL in the shared Chrome, read on
// the browser's own CDP connection through the person's set (the set that
// survives the rows' turn ends) — the oracle surface for "no tab stays"
// and "the person's tab is unchanged".
func (w *parityWheel) targetURLs(t *testing.T) []string {
	t.Helper()
	ctx := w.personTabCtx(t)
	browser := chromedp.FromContext(ctx).Browser
	require.NotNil(t, browser, "the browser's own CDP connection")
	listCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := cdp.Call(listCtx, browser, target.GetTargets, target.GetTargetsParams{})
	require.NoError(t, err, "Chrome's target list")
	urls := make([]string, 0, len(res.TargetInfos))
	for _, ti := range res.TargetInfos {
		if ti.Type == "page" {
			urls = append(urls, ti.URL)
		}
	}
	return urls
}

// hasTargetSuffix reports whether any listed target's URL ends with suffix.
func hasTargetSuffix(urls []string, suffix string) bool {
	for _, u := range urls {
		if strings.HasSuffix(u, suffix) {
			return true
		}
	}
	return false
}

// groupHasSuffix reports whether a tabs wire group holds a URL with suffix.
func groupHasSuffix(group []any, suffix string) bool {
	for _, entry := range group {
		m, _ := entry.(map[string]any)
		if u, _ := m["url"].(string); strings.HasSuffix(u, suffix) {
			return true
		}
	}
	return false
}

// TestParity_S017_15_OtherAgentSeesAndReachesNothing — S-017.15: agent A has an extra
// tab; agent B lists tabs and acts by A's tab number — B sees and reaches
// none of A's. B here is a second SESSION owner on the same manager: the
// tab sets are keyed by transcript owner (key_test.go's
// TestTabs_OwnerKeyIsTranscriptNotRouting), so another agent's session is
// another owner exactly the way another chat's is.
func TestParity_S017_15_OtherAgentSeesAndReachesNothing(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	// An own tab exists only while a person drives (FR-017) — without the
	// wheel held, the open lands in the person's normal tabs and B would see
	// it there.
	w.takeWheel(t)
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": srv.MainURL("/a")})
	require.False(t, res.IsError, "agent A's extra tab opens; got: %s", res.ForLLM)

	regB := secondAgentRegistry(t, w, "parity-agent-b-2306")

	// B lists its tabs: A's /a is nowhere in B's payload — not in B's own
	// group and not in the person's.
	res = w.exec(t, regB, parityTurnAgent2, "browser_list_tabs", map[string]any{})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "/a", "B sees none of A's tabs; got: %s", res.ForLLM)

	// B acts by A's tab number (A's extra tab is index 1 in A's own list):
	// whether B's answer is a refusal or a close of its own, A's tab
	// survives it.
	res = w.exec(t, regB, parityTurnAgent2, "browser_close_tab", map[string]any{"index": 1})
	require.NotNil(t, res, "the close answered at all")
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"selector": "body"})
	require.False(t, res.IsError, "A's tab survives everything B did; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "Page A", "A's page is intact")
}

// TestParity_S017_11_TurnEndGoneEveryWay — S-017.11: extra tab open; the turn ends by
// answer, by Stop, by error — three runs. The extra tabs are gone each
// time, and the person's tab is unchanged. The engine's three endings reach
// ONE funnel (loop.go's defer closeTurnBrowserTabs on the turn path ->
// mgr.EndTurn), so the EndTurn each run drives IS the ending the engine
// performs; the runs differ in what precedes it, the way the endings
// differ: the answer's call returned, the Stop's call is cut short in
// flight, the error run's call failed and opened nothing.
func TestParity_S017_11_TurnEndGoneEveryWay(t *testing.T) {
	for _, ending := range []struct{ name, page string }{
		{"answer", "/a"},
		{"stop", "/neverdone"},
		{"error", ""}, // the refused open of the error run opens nothing
	} {
		t.Run(ending.name, func(t *testing.T) {
			srv := parityPages(t)
			w := newParityWheel(t)
			res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
			require.False(t, res.IsError, "got: %s", res.ForLLM)
			// The extra tab is the turn's own, and a turn has one only while
			// a person drives (FR-017) — without the wheel held, the open
			// lands in the person's normal tabs and no turn's end closes it.
			w.takeWheel(t)

			switch ending.name {
			case "stop":
				// The Stop lands while the open is still in flight: the
				// never-finishing page keeps the call under way.
				rp := restStart(t)
				done := make(chan *tools.ToolResult, 1)
				go func() {
					done <- w.exec(t, w.regAgent, parityTurnAgent,
						"browser_open_tab", map[string]any{"url": rp.URL("/neverdone")})
				}()
				time.Sleep(150 * time.Millisecond)
				w.mgr.EndTurn(parityTurnAgent)
				stopped := <-done
				t.Logf("the open that the Stop cut short answered: %s", stopped.ForLLM)
			case "error":
				res = w.exec(t, w.regAgent, parityTurnAgent,
					"browser_open_tab", map[string]any{"url": "http://10.0.0.1/x"})
				require.True(t, res.IsError, "the error run's open is refused; got: %s", res.ForLLM)
				w.mgr.EndTurn(parityTurnAgent)
			default:
				res = w.exec(t, w.regAgent, parityTurnAgent,
					"browser_open_tab", map[string]any{"url": srv.MainURL("/a")})
				require.False(t, res.IsError, "got: %s", res.ForLLM)
				w.mgr.EndTurn(parityTurnAgent)
			}

			urls := w.targetURLs(t)
			if ending.page != "" {
				require.False(t, hasTargetSuffix(urls, ending.page),
					"the extra tab is gone after the turn ended by %s; targets: %v", ending.name, urls)
			} else {
				require.False(t, hasTargetSuffix(urls, "/x"),
					"the refused open left no tab behind; targets: %v", urls)
			}
			require.True(t, hasTargetSuffix(urls, "/keys"),
				"the person's tab is unchanged; targets: %v", urls)
		})
	}
}

// TestParity_S017_18_PopupLandsInTheAgentsGroup — S-017.18: a click in the agent's
// extra tab opens a window (window.open); the listing puts it in the
// agent's own group, and the person's list is unchanged.
func TestParity_S017_18_PopupLandsInTheAgentsGroup(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	// The extra tab needs the person driving (FR-017); without the wheel
	// held, the open lands in the person's normal tabs.
	w.takeWheel(t)
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": srv.MainURL("/popups")})
	require.False(t, res.IsError, "the agent's extra tab opens; got: %s", res.ForLLM)
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_click", map[string]any{"selector": "#pop"})
	require.False(t, res.IsError, "the click that opens the window; got: %s", res.ForLLM)

	// The agent's listing: the popup (/b) sits in the agent's own group —
	// and in no other group of the payload.
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_list_tabs", map[string]any{})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	payload := decodeJSON(t, res.ForLLM)
	agentGroup, ok := payload["agent_tabs"].([]any)
	require.True(t, ok, "the agent's own group lists its tabs; got: %s", res.ForLLM)
	require.True(t, groupHasSuffix(agentGroup, "/b"),
		"the popup is in the agent's own group; got: %v", agentGroup)
	if operatorGroup, ok := payload["operator_tabs"].([]any); ok {
		require.False(t, groupHasSuffix(operatorGroup, "/b"),
			"the person's list is unchanged; got: %v", operatorGroup)
	}

	// The person's own listing never shows the popup either.
	res = w.exec(t, w.regPerson, parityTurnPerson, "browser_list_tabs", map[string]any{})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "/b", "the person's list is unchanged; got: %s", res.ForLLM)
}

// TestParity_S017_19_StopWhileATabIsJustOpening — S-017.19: an extra tab is just
// opening (a slow page); Stop — no tab stays, also after the page has
// answered. Stop reaches the manager as EndTurn on the turn (loop.go's
// defer closeTurnBrowserTabs); the open is in flight when it lands, and the
// slow page only answers afterwards.
func TestParity_S017_19_StopWhileATabIsJustOpening(t *testing.T) {
	srv := parityPages(t)
	rp := restStart(t)
	w := newParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	// The just-opening tab is the turn's own, and a turn has one only while a
	// person drives (FR-017); without the wheel held, the open lands in the
	// person's normal tabs and the Stop would rightly leave it.
	w.takeWheel(t)

	// The extra tab is just opening: /hold answers only after 900 ms, so
	// the open is in flight when the Stop lands.
	done := make(chan *tools.ToolResult, 1)
	go func() {
		done <- w.exec(t, w.regAgent, parityTurnAgent,
			"browser_open_tab", map[string]any{"url": rp.URL("/hold")})
	}()
	time.Sleep(150 * time.Millisecond)
	w.mgr.EndTurn(parityTurnAgent) // the Stop
	opened := <-done
	t.Logf("the just-opening open answered after the Stop: %s", opened.ForLLM)

	// No tab stays — also after the page has answered.
	urls := w.targetURLs(t)
	require.False(t, hasTargetSuffix(urls, "/hold"),
		"no tab of the just-opening open stays; targets: %v", urls)
	require.True(t, hasTargetSuffix(urls, "/keys"),
		"the person's tab is unchanged; targets: %v", urls)
}
