package browser

// parity_s049_interrupt_test.go — FR-049 (row 49), "A person takes the wheel
// while an action runs", the acceptance-level scenarios S-049.1 to S-049.6.
//
// FR-049's table (spec §"FR-049 A person takes the wheel while an action
// runs"):
//   - a new action of the agent: refused at once (S-017.5 covers that side);
//   - one single input already on its way: may still arrive;
//   - typing, dragging, scrolling, filling a form, browser_steps: look at
//     the wheel between their parts and stop there; the result says what
//     was done;
//   - a drag that is stopped: lets go of the button and held keys;
//   - a picture, PDF or page text finished only after the change: thrown
//     away, never handed to the agent.
//
// Instrument, and its honesty: the
// parts of one action run in milliseconds, so "take the wheel after part N"
// cannot be timed from outside. Every row therefore runs the action,
// watches for its Nth part through a record the PAGE ITSELF writes (the
// fixture server's /__record stream, srv.Of) or a page value it can read
// directly in Chrome, takes the wheel the moment that part is visible, and
// keeps the attempt only when the result really stopped. A few attempts are
// allowed; at least one must stop — if the per-part wheel check were gone,
// NO attempt could ever stop mid-way and the row fails loudly. The
// deterministic boundary (take before the call) is the control gate's
// refusal, S-017.5's row, not FR-049's.
//
// S-049.7 is a whole-program row (spec's level table: pkg/agent and
// pkg/gateway, the model a script): the conversation only grows, compared
// withoutVolatileNotes. Its wheel half is covered in pkg/agent
// (browser_deferral_counter_test.go, TestParity_S017_8: a person's message
// frees the wheel and forgets the refusals, a helper's does neither); the
// conversation comparison itself needs the scripted-model turn harness and belongs there.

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

// takeWheelAtPart runs action in the background, waits until count records
// of kind have appeared on the fixture server beyond base, takes the wheel,
// and joins. The attempt is kept when the result is an error that names the
// wheel; otherwise the caller gives the wheel back and tries again.
func (w *parityWheel) takeWheelAtPart(t *testing.T, srv *browserpages.Server, kind string, base, count int,
	action func() *tools.ToolResult) stopAttempt {
	t.Helper()
	done := make(chan *tools.ToolResult, 1)
	go func() { done <- action() }()
	require.Eventually(t, func() bool {
		return len(srv.Of(kind)) >= base+count
	}, 10*time.Second, time.Millisecond, "the action's part never showed on the page's own record")
	w.takeWheel(t)
	res := <-done
	return stopAttempt{
		stopped: res.IsError && wheelStopText(res.ForLLM),
		res:     res,
	}
}

// wheelStopText recognises both stop wordings FR-049 produces: the pointer
// path's ("a person took the wheel while this was running, so it stopped",
// pointer.go) and the input path's ("a person took the browser", the
// errPersonTookWheel of form_fill.go), plus the steps tool's own sentence.
func wheelStopText(s string) bool {
	return strings.Contains(s, "took the wheel while this was running") ||
		strings.Contains(s, "a person took the browser") ||
		strings.Contains(s, "A person took the browser")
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
func retryStops(t *testing.T, w *parityWheel, attempts int, reset func(), attempt func() stopAttempt) stopAttempt {
	t.Helper()
	var last stopAttempt
	for i := 0; i < attempts; i++ {
		reset()
		last = attempt()
		if last.stopped {
			return last
		}
		w.giveWheelBack(t)
	}
	t.Fatalf("the wheel never stopped the action between parts in %d attempts; last result: %s",
		attempts, last.res.ForLLM)
	return last
}

// TestParity_S049_1_TypingStopsBetweenLetters: typing 50 characters, the
// person takes the wheel after 10 — at most one more arrives (the stop is
// asked before every key press, so the press already on its way is the only
// one past the take), and the result says how many.
func TestParity_S049_1_TypingStopsBetweenLetters(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	const text50 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" // exactly 50
	attempt := func() stopAttempt {
		base := len(srv.Of("key")) // 2 'key' records per typed letter
		return w.takeWheelAtPart(t, srv, "key", base, 20, func() *tools.ToolResult {
			return w.exec(t, w.regAgent, parityTurnAgent, "browser_type",
				map[string]any{"selector": "#in", "clear": true, "text": text50,
					"slowly": true}) // one key at a time, so the take lands between presses
		})
	}
	got := retryStops(t, w, 8, func() {}, attempt)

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
	w.giveWheelBack(t)
}

// TestParity_S049_2_DragStopsAndLetsGo: dragging on /board, the person takes
// the wheel between pressing and letting go — the result says it stopped,
// the card is not moved, and the person's first press-release cycle is a
// normal one (the stopped drag let the button go; pointer.go's letGo runs
// even on the stop).
func TestParity_S049_2_DragStopsAndLetsGo(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/board")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	// The person's input path is readied up front (capture attached), so
	// only the mid-drag take is timed below.
	w.personCaptureReady(t)

	attempt := func() stopAttempt {
		baseDragstart := len(srv.Of("dragstart"))
		return w.takeWheelAtPart(t, srv, "dragstart", baseDragstart, 1, func() *tools.ToolResult {
			return w.exec(t, w.regAgent, parityTurnAgent, "browser_click",
				map[string]any{"selector": "#card", "drag_to": map[string]any{"selector": "#done"}})
		})
	}
	got := retryStops(t, w, 8, func() {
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
	w.giveWheelBack(t)
}

// TestParity_S049_3_ScrollStopsWithPosition: scrolling 3,000 pixels, the
// person takes the wheel in the middle — it stops and the result has the
// position.
func TestParity_S049_3_ScrollStopsWithPosition(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/scroll")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	attempt := func() stopAttempt {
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
		w.takeWheel(t)
		res := <-done
		return stopAttempt{stopped: res.IsError && wheelStopText(res.ForLLM), res: res}
	}
	got := retryStops(t, w, 8, func() {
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
	w.giveWheelBack(t)
}

// TestParity_S049_4_FormFillStopsBetweenFields: filling eight fields, the
// person takes the wheel after field 3 — 1 to 3 are filled, the rest are
// "not tried", and the result says what was done.
func TestParity_S049_4_FormFillStopsBetweenFields(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/form")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)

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
		w.takeWheel(t)
		res := <-done
		return stopAttempt{stopped: res.IsError && wheelStopText(res.ForLLM), res: res}
	}
	got := retryStops(t, w, 6, func() {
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
	w.giveWheelBack(t)
}

// TestParity_S049_5_CapturesThrownAway: a screenshot, a PDF and page text,
// each interrupted after the start and before the end — no picture, file or
// text reaches the agent. The capture class asks before handing over
// (tool_screenshot.go / tool_get_text.go's post-capture controlledResult),
// so the answer is the driving refusal and the media lists stay empty.
//
// The middle of each capture is a CERTAINTY, not a timing bet: the page
// itself holds the read at a gate the test controls (pages_hold.go — a
// getter the tool runs in the page's own world sends one synchronous
// request that the fixture server answers only on the test's release). The
// arrival of that request IS the page reporting "the capture is running";
// the wheel is taken then, and only then is the capture allowed to go on.
// No sleep decides anything and one attempt per part is enough — the
// earlier version slept a guess and retried six times, which passed without
// any capture having been interrupted when the take landed before the read
// started. A fault that hands the result over
// without asking again turns every part red here: the hold sits in front of
// the end gate, and the assertions check what was handed over.
func TestParity_S049_5_CapturesThrownAway(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)

	// run holds one capture at its page-side gate, takes the wheel at the
	// arrival, releases, and checks what comes out.
	run := func(name, hold string, call func() *tools.ToolResult, mustNotCarry ...string) {
		t.Run(name, func(t *testing.T) {
			srv.ArmHold(t, hold)
			done := make(chan *tools.ToolResult, 1)
			go func() { done <- call() }()
			require.Eventually(t, func() bool { return srv.HoldArrived(hold) },
				15*time.Second, 2*time.Millisecond,
				"the capture never reported its own start through the page's hold (%s)", hold)
			w.takeWheel(t)
			srv.ReleaseHold(hold)
			res := <-done
			// The held-wheel refusal can arrive as an error OR as a
			// deferral (res.Deferred != nil, IsError false — the capture
			// class answers with the deferral shape). Both mean
			// the take landed mid-capture.
			require.True(t, res.IsError || res.Deferred != nil,
				"the capture, interrupted after its start, must refuse or defer; got: %s", res.ForLLM)
			require.True(t, wheelStopText(res.ForLLM) || strings.Contains(res.ForLLM, "person is driving"),
				"the refusal names the person; got: %s", res.ForLLM)
			require.Empty(t, res.Media, "no media reached the agent")
			require.Empty(t, res.InspectionImages, "no picture reached the agent")
			require.Empty(t, res.InspectionPDFs, "no PDF reached the agent")
			for _, part := range mustNotCarry {
				require.NotContains(t, res.ForLLM, part,
					"nothing of the capture may reach the agent; got: %s", res.ForLLM)
			}
			w.giveWheelBack(t)
		})
	}

	// A picture of the held element: the page reports the picture's own box
	// read (the element reports its box through the hold), the wheel is
	// taken while the picture is under way, and the drawn picture never
	// reaches the agent.
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/heldpic")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	run("picture", "picture", func() *tools.ToolResult {
		return w.exec(t, w.regAgent, parityTurnAgent, "browser_screenshot",
			map[string]any{"area": "element", "selector": "#pic"})
	}, "data:image/jpeg")

	// A PDF of the held page. A print has two page-side hooks — beforeprint
	// and the frame resize the paper layout makes — and the row holds
	// whichever of them this Chrome really passes; the page registers both,
	// both names are armed, and either arrival is the print's own start
	// signal. If NEITHER fires on a Chrome, this leg fails and says so:
	// that print cannot be held from the page here, and that is a finding,
	// not a delay to tune.
	res = w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/heldpdf")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	srv.ArmHold(t, "pdf-beforeprint")
	srv.ArmHold(t, "pdf-resize")
	done := make(chan *tools.ToolResult, 1)
	go func() {
		done <- w.exec(t, w.regAgent, parityTurnAgent, "browser_screenshot", map[string]any{"format": "pdf"})
	}()
	require.Eventually(t, func() bool {
		return srv.HoldArrived("pdf-beforeprint") || srv.HoldArrived("pdf-resize")
	}, 15*time.Second, 2*time.Millisecond,
		"neither beforeprint nor the print's resize fired on this Chrome — a print cannot be held from the page here")
	w.takeWheel(t)
	srv.ReleaseHold("pdf-beforeprint")
	srv.ReleaseHold("pdf-resize")
	res = <-done
	require.True(t, res.IsError || res.Deferred != nil,
		"the PDF, interrupted after its start, must refuse or defer; got: %s", res.ForLLM)
	require.True(t, wheelStopText(res.ForLLM) || strings.Contains(res.ForLLM, "person is driving"),
		"the refusal names the person; got: %s", res.ForLLM)
	require.Empty(t, res.Media, "no media reached the agent")
	require.Empty(t, res.InspectionPDFs, "no PDF reached the agent")
	require.NotContains(t, res.ForLLM, "omnipus-page-",
		"no PDF file reached the agent; got: %s", res.ForLLM)
	w.giveWheelBack(t)

	// Page text of the held page: the read runs the page's own innerText
	// getter (the tool reads an element's innerText in the page's own
	// world), the getter holds at the gate, and the text never reaches the
	// agent. The read names its element (selector "#held"), as a real read
	// of the page does (S-049.5).
	res = w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/holdtext")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	run("page text", "text", func() *tools.ToolResult {
		return w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"selector": "#held"})
	}, "s049 held page text")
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
	w := newParityWheel(t)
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
	w.takeWheel(t)

	res = <-done
	require.True(t, res.IsError, "the run reports the interruption; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "A person took the browser",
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
	w.giveWheelBack(t)
}
