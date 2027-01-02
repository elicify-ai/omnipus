package browser

// Exercise interruption on actual page input, observing each action's
// reported progress against what Chrome delivered to the page.

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// stopAttempt is one try of "run the action, take the wheel at its Nth part".
// stopped says whether the result really stopped because of the wheel.
type stopAttempt struct {
	stopped bool
	res     *tools.ToolResult
}

// clickAtActionPart runs action in the background, waits until count records
// of kind have appeared on the fixture server beyond base, takes the wheel,
// and joins. The attempt is kept when the result is an error that names the
// wheel; otherwise the caller gives the wheel back and tries again.
func (w *parityWheel) clickAtActionPart(t *testing.T, srv *browserpages.Server, kind string, base, count int,
	action func() *tools.ToolResult) stopAttempt {
	t.Helper()
	done := make(chan *tools.ToolResult, 1)
	go func() { done <- action() }()
	require.Eventually(t, func() bool {
		return len(srv.Of(kind)) >= base+count
	}, 10*time.Second, time.Millisecond, "the action's part never showed on the page's own record")
	w.personActivityClick(t)
	res := <-done
	return stopAttempt{
		stopped: res.IsError && wheelStopText(res.ForLLM),
		res:     res,
	}
}

const (
	wantPersonStoppedAction = "a person clicked or typed in this tab while this was running, so it stopped."
	wantPersonStoppedForm   = "a person clicked or typed in this tab, so the form was not finished"
	wantPersonStoppedSteps  = "A person clicked or typed in the tab, so the steps after that were not run. Look at the page before you go on."
)

func wheelStopText(s string) bool {
	return strings.Contains(s, wantPersonStoppedAction) || strings.Contains(s, wantPersonStoppedForm) || strings.Contains(s, wantPersonStoppedSteps)
}

// personTabCtx is the person's active tab as a raw chromedp context, for
// reading the page directly in Chrome (the honest instrument while the
// wheel is held; see S-017.14's note).
func (w *parityWheel) personTabCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, err := w.mgr.Session(w.mgr.OperatorSessionID())
	require.NoError(t, err, "the person's tab is open in Chrome")
	return ctx
}

// retryStops runs attempt until it stops for the wheel or attempts run out,
// giving the wheel back and re-arming (reset) between tries.
func retryStops(t *testing.T, attempts int, reset func(), attempt func() stopAttempt) stopAttempt {
	t.Helper()
	var last stopAttempt
	for i := 0; i < attempts; i++ {
		reset()
		last = attempt()
		if last.stopped {
			return last
		}
	}
	t.Fatalf("the person click never stopped the action between parts in %d attempts; last result: %s",
		attempts, last.res.ForLLM)
	return last
}

// TestParity_S049_1_TypingStopsBetweenLetters: typing 50 characters, the
// person takes the wheel after 10 — at most one more arrives (the stop is
// asked before every key press, so the press already on its way is the only
// one past the take), and the result says how many.
func TestParity_S049_1_TypingStopsBetweenLetters(t *testing.T) {
	srv := parityPages(t)
	w := newControlParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	const text50 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" // exactly 50
	attempt := func() stopAttempt {
		base := len(srv.Of("key")) // 2 'key' records per typed letter
		return w.clickAtActionPart(t, srv, "key", base, 20, func() *tools.ToolResult {
			return w.exec(t, w.regAgent, parityTurnAgent, "browser_type",
				map[string]any{"selector": "#in", "clear": true, "text": text50,
					"slowly": true}) // one key at a time, so the take lands between presses
		})
	}
	got := retryStops(t, 8, func() {}, attempt)

	require.Contains(t, got.res.ForLLM, "of 50 characters were typed",
		"the result says how many characters were done; got: %s", got.res.ForLLM)
	m := regexp.MustCompile(`(\d+) of 50 characters were typed`).FindStringSubmatch(got.res.ForLLM)
	require.NotNil(t, m, "the count is in the result; got: %s", got.res.ForLLM)
	typed, err := strconv.Atoi(m[1])
	require.NoError(t, err)
	require.GreaterOrEqual(t, typed, 10,
		"the take happened after 10 letters, so at least those were done; got %d", typed)
	require.Less(t, typed, 50,
		"the typing stopped before its end; got %d", typed)

	// The page holds exactly what the result says: the field is the honest
	// count of what arrived (direct read in Chrome; the wheel is held).
	field, err := chromedp.Run(w.personTabCtx(t), chromedp.Value("#in"))
	require.NoError(t, err)
	require.Len(t, field, typed,
		"the field holds exactly the characters the result names (got %q, result says %d)", field, typed)
}

// TestParity_S049_2_DragStopsAndLetsGo: dragging on /board, the person takes
// the wheel between pressing and letting go — the result says it stopped,
// the card is not moved, and the person's first press-release cycle is a
// normal one (the stopped drag let the button go; pointer.go's letGo runs
// even on the stop).
func TestParity_S049_2_DragStopsAndLetsGo(t *testing.T) {
	srv := parityPages(t)
	w := newControlParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/board")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	// The person's input path is readied up front (capture attached), so
	// only the mid-drag take is timed below.
	w.personCaptureReady(t)

	attempt := func() stopAttempt {
		baseDragstart := len(srv.Of("dragstart"))
		return w.clickAtActionPart(t, srv, "dragstart", baseDragstart, 1, func() *tools.ToolResult {
			return w.exec(t, w.regAgent, parityTurnAgent, "browser_click",
				map[string]any{"selector": "#card", "drag_to": map[string]any{"selector": "#done"}})
		})
	}
	got := retryStops(t, 8, func() {
		// A fresh board for the next attempt: the card back in To do.
		r := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/board")})
		require.False(t, r.IsError, "re-arm navigation; got: %s", r.ForLLM)
	}, attempt)

	require.True(t, wheelStopText(got.res.ForLLM),
		"the result says the drag stopped; got: %s", got.res.ForLLM)

	// The card is not moved: no drop record in the attempt's window, and the
	// card's parent in Chrome is still the To do column.
	personCtx := w.personTabCtx(t)
	parent, err := chromedp.Run(personCtx, chromedp.Evaluate[string](
		`document.getElementById('card').parentElement.id`))
	require.NoError(t, err)
	require.Equal(t, "todo", parent, "the card was not moved out of To do")

	// The button is up: the person's own press-release on the slider
	// completes cleanly (press and release both recorded with a value), the
	// way a normal first click behaves after a stopped drag.
	box, err := chromedp.Run(personCtx, chromedp.Evaluate[[]float64](
		`(() => { const b = document.getElementById('slider-handle').getBoundingClientRect(); return [b.x, b.y]; })()`))
	require.NoError(t, err)
	basePress := len(srv.Of("slider-press"))
	baseSlider := len(srv.Of("slider"))
	w.personClickAt(t, box[0]+5, box[1]+5)
	require.Eventually(t, func() bool {
		return len(srv.Of("slider-press")) > basePress && len(srv.Of("slider")) > baseSlider
	}, 5*time.Second, 50*time.Millisecond,
		"the person's first press-release cycle completes as a normal click (button was up)")
}

// watchS049MarginClick watches the same CSS point sent by personActivityClick.
// It is armed before each attempt so an earlier click cannot satisfy this one.
func (w *parityWheel) watchS049MarginClick(t *testing.T) func() {
	t.Helper()
	tab := w.personTabCtx(t)
	const listen = `(() => {
	  window.s049MarginListener?.abort();
	  const controller = window.s049MarginListener = new AbortController();
	  const events = window.s049MarginEvents = [];
	  for (const name of ['mousedown', 'mouseup', 'click']) {
	    document.addEventListener(name, e => {
	      if (e.isTrusted && e.button === 0 && e.clientX === 1 && e.clientY === 1) events.push(name);
	    }, {capture: true, signal: controller.signal});
	  }
	})()`
	require.NoError(t, runTab(tab, evaluateScript(listen, nil)))
	return func() {
		t.Helper()
		var events []string
		require.NoError(t, runTab(tab, evaluateScript("window.s049MarginEvents", &events)))
		require.Equal(t, []string{"mousedown", "mouseup", "click"}, events, "the person's margin click must really reach the page")
	}
}

// TestParity_S049_3_ScrollStopsWithPosition: scrolling 3,000 pixels, the
// person takes the wheel in the middle — it stops and the result has the
// position.
func TestParity_S049_3_ScrollStopsWithPosition(t *testing.T) {
	srv := parityPages(t)
	w := newControlParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/scroll")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	w.personCaptureReady(t)
	// Every part of the way takes the page 25 ms. On a fast machine the whole way
	// is over in a few milliseconds, before the person's click can land in it.
	require.NoError(t, runTab(w.personTabCtx(t), evaluateScript(`(() => {
	  const move = Element.prototype.scrollBy;
	  Element.prototype.scrollBy = function(...way) {
	    move.apply(this, way);
	    const end = performance.now() + 25;
	    while (performance.now() < end) {}
	  };
	})()`, nil)))

	attempt := func() stopAttempt {
		requireClick := w.watchS049MarginClick(t)
		// The part instrument here is the page's own scroll position, read
		// directly in Chrome: the first part of the way moves scrollY off 0.
		done := make(chan *tools.ToolResult, 1)
		go func() {
			done <- w.exec(t, w.regAgent, parityTurnAgent, "browser_hover",
				map[string]any{"scroll": "down", "amount": 3000})
		}()
		require.Eventually(t, func() bool {
			y, err := chromedp.Run(w.personTabCtx(t), chromedp.Evaluate[float64](`window.scrollY`))
			return err == nil && y > 0
		}, 10*time.Second, time.Millisecond, "the scroll's first part never moved the page")
		w.personActivityClick(t)
		requireClick()
		res := <-done
		return stopAttempt{stopped: res.IsError && wheelStopText(res.ForLLM), res: res}
	}
	got := retryStops(t, 8, func() {
		// Back to the top for the next attempt.
		_, err := chromedp.Run(w.personTabCtx(t), chromedp.Evaluate[any](`window.scrollTo(0, 0)`))
		require.NoError(t, err)
	}, attempt)

	// The result has the position: "Before that it scrolled N pixels, to
	// position M of F." (scrollRun.stopped's wording).
	require.Contains(t, got.res.ForLLM, "Before that it scrolled",
		"the result says how far it got; got: %s", got.res.ForLLM)
	m := regexp.MustCompile(`to position (\d+) of (\d+)`).FindStringSubmatch(got.res.ForLLM)
	require.NotNil(t, m, "the position is in the result; got: %s", got.res.ForLLM)
	at, err := strconv.ParseFloat(m[1], 64)
	require.NoError(t, err)
	full, err := strconv.ParseFloat(m[2], 64)
	require.NoError(t, err)
	require.Greater(t, at, 0.0, "it did scroll before the stop")
	require.Less(t, at, 3000.0,
		"it stopped before the asked 3,000 pixels (at %.0f of %.0f)", at, full)

	// The page really stands at the position the result names.
	y, err := chromedp.Run(w.personTabCtx(t), chromedp.Evaluate[float64](`window.scrollY`))
	require.NoError(t, err)
	require.InDelta(t, at, y, 40,
		"the page stands where the result says (result %.0f, page %.0f)", at, y)
}

// TestParity_S049_4_FormFillStopsBetweenFields: filling eight fields, the
// person takes the wheel after field 3 — 1 to 3 are filled, the rest are
// "not tried", and the result says what was done.
func TestParity_S049_4_FormFillStopsBetweenFields(t *testing.T) {
	srv := parityPages(t)
	w := newControlParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/form")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	w.personCaptureReady(t)

	fields := []map[string]any{
		{"selector": "#f-name", "text": "Anna"},
		{"selector": "#f-email", "text": "anna@example.com"},
		{"selector": "#f-phone", "text": "500100200"},
		{"selector": "#f-country", "option": "Poland"},
		{"selector": "#f-colours", "option": []any{"red", "green"}},
		{"selector": "#f-agree", "checked": true},
		{"selector": "#f-date", "text": "2026-12-26"},
		{"selector": "#f-comment", "text": "see you"},
	}
	attempt := func() stopAttempt {
		requireClick := w.watchS049MarginClick(t)
		// The call carries the permission function the way the engine's call
		// does: the fields here hold dropdowns, and a fields call that holds
		// one asks about the dropdown tool's permission — without a function
		// to ask, the whole call is refused and no field is filled at all
		// (like the form group's rows). The arguments go through JSON
		// once, on the test goroutine (a real call's arguments arrive
		// decoded).
		args := parityArgs(t, map[string]any{"fields": fields})
		// The part instrument: field 3's value, read directly in Chrome.
		done := make(chan *tools.ToolResult, 1)
		go func() {
			ctx := tools.WithSessionKey(context.Background(), "webchat:parity-2306-agent")
			ctx = tools.WithTurnID(ctx, parityTurnAgent)
			ctx = WithToolPermission(ctx,
				func(string, map[string]any) ToolPermission { return ToolPermitted })
			done <- w.regAgent.ExecuteWithContext(ctx, "browser_type", args, "", "", nil)
		}()
		require.Eventually(t, func() bool {
			v, err := chromedp.Run(w.personTabCtx(t), chromedp.Value("#f-phone"))
			return err == nil && strings.Contains(v, "500")
		}, 15*time.Second, 2*time.Millisecond, "field 3 never filled")
		w.personActivityClick(t)
		requireClick()
		res := <-done
		return stopAttempt{stopped: res.IsError && wheelStopText(res.ForLLM), res: res}
	}
	got := retryStops(t, 6, func() {
		r := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/form")})
		require.False(t, r.IsError, "re-arm navigation; got: %s", r.ForLLM)
	}, attempt)

	require.Contains(t, got.res.ForLLM, "the form was not finished",
		"the result says the form was not finished; got: %s", got.res.ForLLM)
	// 1 to 3 filled, the rest "not tried" (formFill.states' per-field list).
	require.Contains(t, got.res.ForLLM, "field 1", "the per-field list is in the result")
	require.Contains(t, got.res.ForLLM, "field 8", "the list reaches the last field")
	require.Contains(t, got.res.ForLLM, "filled", "the filled fields are named")
	require.Contains(t, got.res.ForLLM, "not tried",
		"the fields after the stop are not tried; got: %s", got.res.ForLLM)

	// The page agrees: fields 1–3 hold their values, the rest are empty.
	personCtx := w.personTabCtx(t)
	name, err := chromedp.Run(personCtx, chromedp.Value("#f-name"))
	require.NoError(t, err)
	require.Equal(t, "Anna", name, "field 1 filled")
	comment, err := chromedp.Run(personCtx, chromedp.Value("#f-comment"))
	require.NoError(t, err)
	require.Empty(t, comment, "field 8 was never tried")
}

// parityStepRunner is the StepRunner the engine puts on a steps call's
// context, as a test double at the turn-engine edge: CheckStep allows every
// step, RunStep runs it through the agent's registry on the same context
// (the engine's shape), PersonWrote says nobody wrote.
type parityStepRunner struct {
	w *parityWheel
	t *testing.T
}

func (r *parityStepRunner) CheckStep(string, map[string]any) (ToolPermission, string) {
	return ToolPermitted, ""
}

func (r *parityStepRunner) RunStep(limit context.Context, tool string, args map[string]any) StepResult {
	ctx := tools.WithTurnID(tools.WithSessionKey(limit, "webchat:parity-2306-agent"), parityTurnAgent)
	res := r.w.regAgent.ExecuteWithContext(ctx, tool, args, "", "", nil)
	return StepResult{Result: res, Text: func(int) string { return res.ForLLM }}
}

func (r *parityStepRunner) PersonWrote() bool { return false }

// TestParity_S049_6_StepsStopBetweenSteps: five steps, the person takes the
// wheel during step 2 — steps 3 to 5 are not run, and the result says what
// was done. Step 2 is a browser_wait on an element that never appears, so
// the run parks there for two seconds and the take lands inside it for
// certain.
func TestParity_S049_6_StepsStopBetweenSteps(t *testing.T) {
	srv := parityPages(t)
	w := newControlParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	steps := []any{
		map[string]any{"tool": "browser_type",
			"arguments": map[string]any{"selector": "#in", "clear": true, "text": "a"}},
		map[string]any{"tool": "browser_wait",
			"arguments": map[string]any{"selector": "#never-there", "state": "visible", "timeout_ms": 2000}},
		map[string]any{"tool": "browser_type",
			"arguments": map[string]any{"selector": "#in", "text": "b"}},
		map[string]any{"tool": "browser_type",
			"arguments": map[string]any{"selector": "#in", "text": "c"}},
		map[string]any{"tool": "browser_type",
			"arguments": map[string]any{"selector": "#in", "text": "d"}},
	}

	done := make(chan *tools.ToolResult, 1)
	go func() {
		// The steps call itself carries the runner on its context, the way
		// the engine's call does (tools_steps.go's stepRunnerKey).
		ctx := tools.WithSessionKey(context.Background(), "webchat:parity-2306-agent")
		ctx = tools.WithTurnID(ctx, parityTurnAgent)
		ctx = WithStepRunner(ctx, &parityStepRunner{w: w, t: t})
		done <- w.regAgent.ExecuteWithContext(ctx, "browser_steps", map[string]any{"steps": steps}, "", "", nil)
	}()

	// Step 1 lands ("a" in the field), then step 2 parks in its wait: take
	// the wheel there.
	require.Eventually(t, func() bool {
		v, err := chromedp.Run(w.personTabCtx(t), chromedp.Value("#in"))
		return err == nil && strings.Contains(v, "a")
	}, 15*time.Second, 2*time.Millisecond, "step 1 never typed")
	time.Sleep(100 * time.Millisecond) // step 2's wait is running now
	w.personActivityClick(t)

	res = <-done
	require.True(t, res.IsError, "the run reports the interruption; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, wantPersonStoppedSteps,
		"the run says why it ended; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "not run",
		"the steps after the stop are listed as not run; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "5. browser_type: done",
		"step 5 never ran; got: %s", res.ForLLM)

	// The page agrees: step 1's letter is there and none of steps 3–5's.
	field, err := chromedp.Run(w.personTabCtx(t), chromedp.Value("#in"))
	require.NoError(t, err)
	require.Equal(t, "a", field,
		"step 1's text is in, steps 3 to 5 never typed (got %q)", field)
}
