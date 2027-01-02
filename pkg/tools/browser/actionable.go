package browser

// actionable.go — the actionability gate (ADR-075 D2, spec §3).
//
// The problem it exists to solve: before this, a click that could not land
// said "context deadline exceeded". That sentence tells an agent nothing it
// can act on — it cannot tell "the button is not there" from "the button is
// there but a cookie banner is on top of it" from "the button is there and
// disabled". Each of those has a different next move, and the agent was
// choosing between them blind.
//
// The gate replaces that with a CLOSED set of four conditions, checked in a
// fixed order, and an error that names WHICH one was never met:
//
//	visible -> stable -> enabled -> hit-testable
//
// The order is not cosmetic. A later condition is meaningless while an
// earlier one is false (an element with no box has no centre to hit-test),
// so the reported condition is the FIRST one that never became true within
// the budget, not the last one observed failing.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/chromedp/chromedp"
)

// ActionCondition is the CLOSED set the gate reports on failure. ADR-075
// criterion 7 requires the error to name which condition was unmet; a closed
// set is what makes that testable rather than prose.
type ActionCondition string

const (
	// CondVisible — rendered, with a non-zero box.
	CondVisible ActionCondition = "visible"
	// CondStable — two box reads one animation frame apart are identical.
	CondStable ActionCondition = "stable"
	// CondEnabled — not [disabled], not aria-disabled="true".
	CondEnabled ActionCondition = "enabled"
	// CondHitTestable — the node under the element's centre point is this
	// node or a descendant of it.
	CondHitTestable ActionCondition = "hit-testable"
)

// actionConditionOrder is the evaluation order, and the ONLY place the set is
// enumerated. TestActionCondition_SetIsExactlyFour asserts against it so a
// fifth condition cannot be added without a test failure — the closed set is
// the requirement, not an implementation detail.
var actionConditionOrder = []ActionCondition{CondVisible, CondStable, CondEnabled, CondHitTestable}

// hitTestIndeterminate is the value the structured hit_test result field
// carries when the hit test could not be PERFORMED — a closed shadow root, or
// a cross-origin frame. It passes the gate: neither is evidence the click is
// wrong. It is never silent, which is the point; see gateIndeterminateCount.
const hitTestIndeterminate = "indeterminate"

// hitOccluded is what the hit test says when something else lies over the
// element.
const hitOccluded = "occluded"

// hitOutside is what the hit test says when the middle of the element lies
// outside the visible part, so that nothing can be hit there.
const hitOutside = "outside"

// switchedOffLimit is how long a tool waits for an element that is only
// disabled, or only outside the visible part. The time of the call ends the wait
// earlier when it is shorter.
const switchedOffLimit = 5 * time.Second

// ErrNotActionable is the ONLY error type the gate returns on timeout.
//
// It keeps the Err prefix rather than the XxxError form the errname linter
// wants. The name is fixed verbatim by the shared D2 interface contract every
// other browser stream codes against, so renaming it would break those call
// sites to satisfy a naming convention.
//
// The suppression below is ONE line on purpose: gofmt treats //nolint as a
// directive and moves it to the end of the comment block, which tears a
// multi-line rationale off its own opening clause and leaves it scrambled.
//
//nolint:errname // Name fixed by the shared D2 interface contract; see above.
type ErrNotActionable struct {
	// Failed is the FIRST condition, in actionConditionOrder, that never
	// became true within the budget.
	Failed ActionCondition
	// Display is the user-facing locator (displayLocator) — never the
	// internal marker selector.
	Display string
	// Detail is the human-readable reason, e.g. the occluding element for
	// CondHitTestable.
	Detail string
	// Tool is the calling tool, e.g. "browser_click".
	Tool string

	// outside is the element when scrolling could not bring it into the visible
	// part, nil for every other reason.
	outside *foundElement
	// inView lists the other matches that are in the visible part, "" without any. A
	// call without index has no others.
	inView string
}

// outsideErr refuses an element that scrolling could not bring into the visible
// part.
func outsideErr(el *foundElement, tool string) error {
	noteGateFailure(CondHitTestable)
	return &ErrNotActionable{Failed: CondHitTestable, Display: displayLocator(el.loc), Tool: tool, outside: el}
}

func (e *ErrNotActionable) Error() string {
	if e.outside != nil {
		text := fmt.Sprintf("%s: element %q is outside the visible part of the page (its middle counts), and scrolling "+
			"does not bring it into view. Nothing was done to it. ", e.Tool, e.Display)
		const drawn = " If the page draws its own box or button for it, click that or its label."
		if e.inView != "" {
			return text + "Other matches are visible: " + e.inView +
				". To use one of them, set index to its number." + drawn
		}
		return text + "It may be in a closed menu or side bar: open that first. " +
			"Or set a larger view with browser_navigate and view." + drawn
	}
	if e.Failed == CondEnabled {
		return fmt.Sprintf("%s: element %q is switched off (disabled). Nothing was done to it. "+
			"Read the page to see what it still needs. If it only needs time, try again.", e.Tool, e.Display)
	}
	if e.Detail == "" {
		return fmt.Sprintf("%s: element %q is not actionable: %s", e.Tool, e.Display, e.Failed)
	}
	return fmt.Sprintf("%s: element %q is not actionable: %s (%s)", e.Tool, e.Display, e.Failed, e.Detail)
}

// TabNotAnsweringError is what the gate returns when the PAGE never answered
// a single probe, so the gate has no observation of the element at all.
//
// It is deliberately NOT an ErrNotActionable. ErrNotActionable is a statement
// about an element — "it is there and disabled", "it is covered by this
// banner" — and every one of those requires having looked. When a JavaScript
// dialog is open the renderer's main thread is blocked, Runtime.evaluate never
// returns, and every probe dies on the deadline; the gate then reported
// `visible` (firstUnmet's answer for "no condition was ever true"), which
// reads as "your locator matched nothing" and sends the agent back to fix a
// locator that was never the problem. A wrong answer that sounds precise is
// worse than no answer.
//
// The message commits to the ACTION and hedges the CAUSE, the same discipline
// dialogAwareTimeout settled on: browser_handle_dialog first because a dialog
// is both the most common cause and the only one with a one-call fix, then the
// re-navigate that recovers a genuinely wedged tab. A slow-but-healthy page
// that simply outran a short budget lands here too, and the closing clause
// covers it rather than pretending it cannot happen.
//
// Named XxxError rather than ErrXxx because nothing external pins this name
// (unlike ErrNotActionable, whose name is fixed by the shared D2 interface
// contract and carries a lint suppression for it).
type TabNotAnsweringError struct {
	// Display is the user-facing locator the gate was asked about — named
	// only so the agent knows which call this was, never as a claim about it.
	Display string
	// Tool is the calling tool, e.g. "browser_click".
	Tool string
}

func (e *TabNotAnsweringError) Error() string {
	return fmt.Sprintf(
		"%s: the tab never answered while checking %q, so nothing at all was observed about that element — "+
			"this is not a statement about the locator. A JavaScript dialog blocks the page and produces "+
			"exactly this: try browser_handle_dialog{accept:false} first. If that reports no dialog, the tab "+
			"is wedged (crashed, closed, or holding stale CDP state) and a re-navigate recovers it; a page "+
			"that is merely slow needs a longer timeout",
		e.Tool, e.Display,
	)
}

// ---------------------------------------------------------------------------
// FR-034 — the revert switch
// ---------------------------------------------------------------------------

const (
	// ActionabilityGateFull runs all four conditions. The default.
	ActionabilityGateFull = "full"
	// ActionabilityGateVisibleOnly runs the pre-change chromedp.WaitVisible
	// behaviour, verbatim. It exists ONLY so an operator whose site regresses
	// under the stricter gate has something to turn while the regression is
	// diagnosed, and it is expected to be DELETED in the same change that
	// acts on the gate-failure counters below.
	ActionabilityGateVisibleOnly = "visible_only"
)

// actionabilityGate holds the live tools.browser.actionability_gate value.
// One chokepoint, read INSIDE waitElementActionable, so there is no second branch at
// any call site and no restart is needed to flip it.
var actionabilityGate atomic.Value // string

// SetActionabilityGate pushes the live tools.browser.actionability_gate value
// into the gate. Called from the agent loop's browser wiring on first seed and
// on every config reload, mirroring tools.SetPreviewAllLazy.
//
// An unrecognised or empty value means "full" — a typo must not silently
// weaken the gate.
func SetActionabilityGate(v string) {
	if strings.TrimSpace(v) != ActionabilityGateVisibleOnly {
		v = ActionabilityGateFull
	}
	actionabilityGate.Store(strings.TrimSpace(v))
}

func currentActionabilityGate() string {
	if v, ok := actionabilityGate.Load().(string); ok && v == ActionabilityGateVisibleOnly {
		return ActionabilityGateVisibleOnly
	}
	return ActionabilityGateFull
}

// ---------------------------------------------------------------------------
// FR-032 — per-condition telemetry
// ---------------------------------------------------------------------------

// gateFailureCount counts gate failures per condition, and
// gateIndeterminateCount counts hit tests that could not be performed. They
// are package-local atomics with a settable recorder alongside, rather than a
// direct Prometheus registration: pkg/tools/browser has no metrics dependency
// today and the spec assigns no gateway edit site for these names. The
// recorder seam is what lets a later change export them as
// omnipus_browser_gate_failure_total{condition} and
// omnipus_browser_gate_indeterminate_total without touching this file's logic.
var (
	gateFailureCount      [4]atomic.Uint64
	gateIndeterminateHits atomic.Uint64

	// gateMetricRecorder, when set, is called on every failure (with the
	// condition) and on every indeterminate hit test (with
	// hitTestIndeterminate). nil by default; never called under any lock.
	gateMetricRecorder atomic.Value // func(string)
)

// SetGateMetricRecorder installs the sink for the FR-032 counters. Safe to
// call at any time; passing nil is not supported (use a no-op func).
func SetGateMetricRecorder(f func(string)) {
	if f == nil {
		return
	}
	gateMetricRecorder.Store(f)
}

func recordGateMetric(label string) {
	if f, ok := gateMetricRecorder.Load().(func(string)); ok && f != nil {
		f(label)
	}
}

func conditionIndex(c ActionCondition) int {
	for i, k := range actionConditionOrder {
		if k == c {
			return i
		}
	}
	return -1
}

func noteGateFailure(c ActionCondition) {
	if i := conditionIndex(c); i >= 0 {
		gateFailureCount[i].Add(1)
	}
	recordGateMetric(string(c))
}

func noteGateIndeterminate() {
	gateIndeterminateHits.Add(1)
	recordGateMetric(hitTestIndeterminate)
}

// gateFailureTotal reads the per-condition failure counter (test affordance
// and the read side of the recorder seam).
func gateFailureTotal(c ActionCondition) uint64 {
	if i := conditionIndex(c); i >= 0 {
		return gateFailureCount[i].Load()
	}
	return 0
}

func gateIndeterminateTotal() uint64 { return gateIndeterminateHits.Load() }

// ---------------------------------------------------------------------------
// FR-007 — the round-trip counting seam
// ---------------------------------------------------------------------------

// gateEvalCount counts the Runtime.evaluate round trips issued INSIDE the
// actionability check. It is armed on waitElementActionable entry and disarmed on return, so it is
// scoped to the gate and never to the tool: chromedp.Click issues its own
// DOM.getBoxModel, DOM.resolveNode, DOM.scrollIntoViewIfNeeded,
// DOM.getContentQuads and two Input.dispatchMouseEvent AFTER the gate returns,
// and a counter wrapping browser_click would read those too and assert
// something false.
var (
	gateEvalCount  atomic.Int64
	gateEvalArmed  atomic.Bool
	gateEvalActive atomic.Bool
)

func armGateEvalCounter() {
	gateEvalCount.Store(0)
	gateEvalArmed.Store(true)
}

func disarmGateEvalCounter() int64 {
	gateEvalArmed.Store(false)
	return gateEvalCount.Load()
}

func countGateEval() {
	if gateEvalArmed.Load() && gateEvalActive.Load() {
		gateEvalCount.Add(1)
	}
}

// ---------------------------------------------------------------------------
// The gate
// ---------------------------------------------------------------------------

// gateProbe is the JSON shape the in-page probe returns. All of visible,
// enabled and hit-testable are computed IN-PAGE in one call, which is what
// keeps the fast path at two round trips rather than four.
type gateProbe struct {
	Found    bool    `json:"found"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	W        float64 `json:"w"`
	H        float64 `json:"h"`
	PressX   float64 `json:"press_x"` // the point that was looked at
	PressY   float64 `json:"press_y"`
	Visible  bool    `json:"visible"`
	Enabled  bool    `json:"enabled"`
	Hit      string  `json:"hit"`
	Occluder string  `json:"occluder"`
}

func (p gateProbe) sameBox(o gateProbe) bool {
	return p.X == o.X && p.Y == o.Y && p.W == o.W && p.H == o.H
}

// gateOutcome reports the result of a successful actionability check.
type gateOutcome struct {
	// HitTest is "self", "descendant" or hitTestIndeterminate. Callers put
	// it on the tool result when it is indeterminate, so an operator can see
	// that the check could not be performed rather than assuming it passed.
	HitTest string
}

// ---------------------------------------------------------------------------
// Actionability checks for a located element
// ---------------------------------------------------------------------------

// namedJS names an element that is in the way: its tag, its id and what a person
// reads on it.
const namedJS = `
  function named(n) {
    var says = (n.innerText || (n.getAttribute && (n.getAttribute('aria-label') || n.getAttribute('title') || n.getAttribute('alt'))) || '')
      .replace(/\s+/g, ' ').trim();
    if (says.length > 60) { says = says.slice(0, 60) + '...'; }
    return (n.localName || 'page') + (n.id ? '#' + n.id : '') + (says ? ' "' + says + '"' : '');
  }`

// belongsJS is a page function for the checks before and after a press. It says
// whether what a press at node does goes to el: node is el or lies inside it,
// also through web components, or it lies in the label of el or in the field that
// el is the label of.
const belongsJS = `
  function belongs(el, node) {
    for (var n = node; n; n = n.assignedSlot || n.parentNode || n.host) {
      if (n === el || n === el.control) { return true; }
      for (var i = 0; el.labels && i < el.labels.length; i++) {
        if (n === el.labels[i]) { return true; }
      }
    }
    return false;
  }`

// elementProbeJS runs on the element and computes all actionability checks in one pass.
// afterFrame waits for the next picture first, so that two readings show
// whether the element moves. A page that the browser doesn't draw at the moment gets
// no picture, so a timer ends that wait.
//
// With spot it looks at the point that a press goes to (middleOf): the middle of the
// first piece with an area. The middle of a link over two lines can lie beside both.
// Without spot it looks at the middle of the whole element, and being outside is no
// finding.
const elementProbeJS = `function(afterFrame, spot) {
  var el = this, doc = el.ownerDocument, win = doc.defaultView;` + belongsJS + namedJS + `
  function probe() {
    if (!el.isConnected || !win) { return {found: false}; }
    var r = el.getBoundingClientRect();
    var visible = r.width > 0 && r.height > 0 && win.getComputedStyle(el).visibility !== 'hidden';
    var enabled = !(el.matches(':disabled') || el.getAttribute('aria-disabled') === 'true');
    var hit = 'indeterminate', occluder = '';
    var piece = spot && Array.prototype.find.call(el.getClientRects(), function(p) {
      return p.width * p.height >= 1;
    }) || r;
    var cx = piece.x + piece.width / 2, cy = piece.y + piece.height / 2;
    if (visible && (cx < 0 || cy < 0 || cx >= win.innerWidth || cy >= win.innerHeight)) {
      if (spot) { hit = 'outside'; }
    } else if (visible) {
      var node = doc.elementFromPoint(cx, cy);
      while (node && node.shadowRoot) {
        var inner = node.shadowRoot.elementFromPoint(cx, cy);
        if (!inner || inner === node) { break; }
        node = inner;
      }
      if (node === el) {
        hit = 'self';
      } else if (node && belongs(el, node)) {
        hit = 'descendant';
      } else if (node && node.localName !== 'iframe' && node.localName !== 'frame' &&
          !(node.localName.indexOf('-') > 0 && node.shadowRoot === null)) {
        hit = 'occluded';
        occluder = named(node);
      }
    }
    return {found: true, x: r.x, y: r.y, w: r.width, h: r.height, press_x: cx, press_y: cy,
            visible: visible, enabled: enabled, hit: hit, occluder: occluder};
  }
  if (!afterFrame) { return probe(); }
  return new Promise(function(done) {
    var timer = setTimeout(function() { done(probe()); }, 1000);
    win.requestAnimationFrame(function() { clearTimeout(timer); done(probe()); });
  });
}`

// coverProbeJS runs on the <iframe> around an element. x and y are a point in
// the embedded page. It returns that point in the page around it, whether it is
// outside the visible part there, and what lies over the embedded page there, ""
// for nothing.
const coverProbeJS = `function(x, y) {` + namedJS + `
  var doc = this.ownerDocument, win = doc.defaultView, r = this.getBoundingClientRect();
  var px = r.left + (this.clientLeft + x) * (r.width / (this.offsetWidth || 1));
  var py = r.top + (this.clientTop + y) * (r.height / (this.offsetHeight || 1));
  var over = '', outside = px < 0 || py < 0 || px >= win.innerWidth || py >= win.innerHeight;
  if (!outside) {
    var node = doc.elementFromPoint(px, py);
    while (node && node.shadowRoot) {
      var inner = node.shadowRoot.elementFromPoint(px, py);
      if (!inner || inner === node) { break; }
      node = inner;
    }
    if (node && node !== this) { over = named(node); }
  }
  return {x: px, y: py, outside: outside, over: over};
}`

// probe reads the state of the element once. spot is as for waitFor.
func (el *foundElement) probe(spot, afterFrame bool) (gateProbe, error) {
	var p gateProbe
	countGateEval()
	if err := el.call(elementProbeJS, &p, afterFrame, spot); err != nil {
		return p, err
	}
	if !p.Found {
		return p, &elementGoneError{}
	}
	if !afterFrame {
		return p, nil
	}
	err := el.probeAround(&p, spot)
	return p, err
}

// probeAround adds to a reading what the page of the element can't see: what lies
// over the frame that it is in and, with spot, whether the frame is outside the
// visible part. Outside counts more than everything else then. Without spot only an
// element that can be hit in its own page is looked at.
func (el *foundElement) probeAround(p *gateProbe, spot bool) error {
	x, y := p.PressX, p.PressY
	for f := el.page; f.parent != nil; f = f.parent {
		hittable := p.Hit == "self" || p.Hit == "descendant"
		if !hittable && (!spot || !p.Visible || p.Hit == hitOutside) {
			return nil
		}
		var at struct {
			X       float64 `json:"x"`
			Y       float64 `json:"y"`
			Outside bool    `json:"outside"`
			Over    string  `json:"over"`
		}
		if err := callOn(f.parent.ctx, f.owner, coverProbeJS, &at, x, y); err != nil {
			return err
		}
		switch {
		case at.Outside && spot:
			p.Hit = hitOutside
		case at.Over != "" && p.Hit != hitOccluded:
			p.Hit, p.Occluder = hitOccluded, at.Over
		}
		x, y = at.X, at.Y
	}
	return nil
}

// checkInView refuses an element whose point for a press has left the visible part
// since waitElementActionable. It runs when that point is known, right before the
// input: the browser takes a press outside without an error.
func (el *foundElement) checkInView(tool string) error {
	if currentActionabilityGate() == ActionabilityGateVisibleOnly {
		return nil
	}
	p, err := el.probe(true, false)
	if err != nil {
		return err
	}
	if err = el.probeAround(&p, true); err != nil {
		return err
	}
	if p.Hit == hitOutside {
		return outsideErr(el, tool)
	}
	return nil
}

// waitElementActionable is the check before an action that needs a spot on the
// screen: a click, a movement of the pointer, a drag, a tick, a drop of files. It
// scrolls the element into view and refuses one that stays outside.
func waitElementActionable(el *foundElement, tool string) (gateOutcome, error) {
	return el.waitFor(tool, true)
}

// waitElementReady is the check before an action that reaches the element directly:
// text, a key, a choice in a dropdown. Where the element is on the screen doesn't
// matter for it.
func waitElementReady(el *foundElement, tool string) error {
	_, err := el.waitFor(tool, false)
	return err
}

// waitFor waits until the element is visible, rests, is enabled and is not covered.
// spot says that the action needs a spot on the screen. Tools that act call it
// before they send anything; tools that only read, and browser_handle_dialog, don't.
//
// It returns at once when the page has removed the element, and after
// switchedOffLimit when the only thing missing is that the element is enabled, or
// with spot that its middle is in the visible part: what it needs is then most
// likely up to the agent.
func (el *foundElement) waitFor(tool string, spot bool) (gateOutcome, error) {
	gateEvalActive.Store(true)
	defer gateEvalActive.Store(false)
	ctx, display := el.ctx, displayLocator(el.loc)

	if currentActionabilityGate() == ActionabilityGateVisibleOnly {
		err := chromedp.Do(ctx, chromedp.WaitVisible(el.name(), el.byObject()))
		switch {
		case err == nil:
			return gateOutcome{HitTest: hitTestIndeterminate}, nil
		case gateVisibilityLoss(err):
			return gateOutcome{}, visibleOnlyErr(tool, display)
		default:
			return gateOutcome{}, err
		}
	}

	// The browser doesn't draw an embedded page that is out of view. Any other error
	// shows in the checks below: what can't be scrolled to has no box, or stays
	// outside.
	if spot || el.page.parent != nil {
		if err := el.show(nil); isPageGone(err) {
			return gateOutcome{}, err
		}
	}

	everTrue := map[ActionCondition]bool{}
	lastDetail := map[ActionCondition]string{}
	answered, outside := false, false
	refusal := func(failed ActionCondition, detail string) error {
		if failed == CondHitTestable && outside {
			return outsideErr(el, tool)
		}
		noteGateFailure(failed)
		return &ErrNotActionable{Failed: failed, Display: display, Detail: detail, Tool: tool}
	}
	var onlySince time.Time // since when only one thing is missing that waiting rarely brings
	for {
		var only ActionCondition // that one thing, "" when something else is missing
		first, err := el.probe(spot, false)
		if isPageGone(err) {
			return gateOutcome{}, err
		}
		answered = answered || err == nil
		if err == nil && !first.Visible {
			lastDetail[CondVisible] = "the element is present but has no rendered box"
		}
		if err == nil && first.Visible {
			everTrue[CondVisible] = true
			second, serr := el.probe(spot, true)
			if serr == nil {
				outside = second.Hit == hitOutside
			}
			switch {
			case isPageGone(serr):
				return gateOutcome{}, serr
			case serr != nil:
			case !second.sameBox(first):
				lastDetail[CondStable] = "the element is still moving"
			case !second.Enabled:
				everTrue[CondStable] = true
				lastDetail[CondEnabled] = "the element is disabled"
				if second.Hit != hitOccluded {
					only = CondEnabled
				}
			case outside:
				everTrue[CondStable], everTrue[CondEnabled] = true, true
				only = CondHitTestable
				// An element larger than the visible part counts as shown while its
				// middle is not, and the page can have moved it since the last time. Any
				// other error shows in the next look.
				middle := position{X: second.PressX - second.X, Y: second.PressY - second.Y}
				if showErr := el.show(&middle); isPageGone(showErr) {
					return gateOutcome{}, showErr
				}
			case second.Hit == "self" || second.Hit == "descendant":
				return gateOutcome{HitTest: second.Hit}, nil
			case second.Hit == hitTestIndeterminate:
				noteGateIndeterminate()
				return gateOutcome{HitTest: hitTestIndeterminate}, nil
			default:
				everTrue[CondStable], everTrue[CondEnabled] = true, true
				lastDetail[CondHitTestable] = "covered by " + second.Occluder
			}
		}
		switch {
		case only == "":
			onlySince = time.Time{}
		case onlySince.IsZero():
			onlySince = time.Now()
		case time.Since(onlySince) >= switchedOffLimit:
			return gateOutcome{}, refusal(only, lastDetail[only])
		}

		select {
		case <-ctx.Done():
			if !answered {
				return gateOutcome{}, &TabNotAnsweringError{Tool: tool, Display: display}
			}
			return gateOutcome{}, refusal(firstUnmet(everTrue, lastDetail))
		case <-time.After(textResolvePollInterval):
		}
	}
}

// firstUnmet returns the FIRST condition, in actionConditionOrder, that never
// became true — first, not last, because a later condition is meaningless
// while an earlier one is false.
func firstUnmet(everTrue map[ActionCondition]bool, detail map[ActionCondition]string) (ActionCondition, string) {
	for _, c := range actionConditionOrder {
		if !everTrue[c] {
			return c, detail[c]
		}
	}
	// Every condition was true at some point but the pass never lined up in
	// one observation. Hit-testability is the last gate, so that is what the
	// caller was waiting on.
	return CondHitTestable, detail[CondHitTestable]
}

// ---------------------------------------------------------------------------
// FR-037 — a post-gate failure must not escape as a bare timeout
// ---------------------------------------------------------------------------

// postGateErr maps a failure from an action whose actionability check had already
// passed into ErrNotActionable{CondVisible}.
//
// The window is real, not theoretical: the gate runs strictly BEFORE
// chromedp.Click, which then runs its own NodeVisible wait, and when that wait
// fails chromedp's retryWithSleep polls to the context deadline and returns a
// bare "context deadline exceeded" — the exact string this wave exists to
// eliminate. It happens whenever a single-page app re-renders between the gate
// and the dispatch.
//
// The condition reported is `visible` because that is literally what chromedp
// re-checked and lost. NO fifth condition is added: the closed set stays at
// four.
// Returns (translated, true) when it recognised a post-gate visibility loss,
// and (nil, false) for anything else, a nil error included. Callers branch on
// the bool — comparing the returned error against the input to see whether it
// changed reads as an errors.Is mistake and is one wrapping away from being
// one.
func postGateErr(err error, toolName, display string) (error, bool) {
	if err == nil {
		return nil, false
	}
	if gateVisibilityLoss(err) {
		noteGateFailure(CondVisible)
		return &ErrNotActionable{
			Failed:  CondVisible,
			Display: display,
			Detail:  "the element passed the actionability gate and then stopped being visible before the action was dispatched",
			Tool:    toolName,
		}, true
	}
	return nil, false
}

// gateVisibilityLoss is the shared predicate for "chromedp's own visibility
// wait gave up": its ErrNotVisible, or a deadline it polled out against. Both
// the post-gate translator and the visible_only fallback need exactly this
// test, and having it once is what keeps them from drifting into two slightly
// different ideas of the same failure.
//
// It deliberately does NOT match every error. A specific, named CDP failure
// (an unparseable selector, a detached target) is information, and rewriting
// it into "not visible" would replace a true statement with a plausible one.
func gateVisibilityLoss(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, chromedp.ErrNotVisible) || errors.Is(err, context.DeadlineExceeded) ||
		strings.Contains(err.Error(), "context deadline exceeded")
}

// visibleOnlyErr reports a visible_only failure in terms of what visible_only
// ACTUALLY did.
//
// This function exists because the branch used to route its failure through
// postGateErr, whose detail reads "the element passed the actionability gate
// and then stopped being visible before the action was dispatched". Under
// visible_only there IS no four-condition gate to pass: chromedp.WaitVisible
// is the entire check and it is the thing that just failed. The sentence named
// a mechanism that had not run — and it named it in the one mode an operator
// turns on specifically to diagnose a regression, where a wrong cause is
// costliest and hardest to doubt. A wrong cause recorded in code outlives the
// incident as fact.
//
// What replaces it says only what this mode can support, and the second half
// carries as much weight as the first: under the full gate `visible` means
// "and stability, enabledness and hit-testability were checked too"; here it
// means "nothing else was looked at". An agent that cannot tell those apart
// reads a coarse answer as a precise one.
//
// The Failed condition stays CondVisible — that part was always true — so the
// closed set stays at four and the FR-032 counter keeps counting the same
// thing.
func visibleOnlyErr(toolName, display string) error {
	noteGateFailure(CondVisible)
	return &ErrNotActionable{
		Failed:  CondVisible,
		Display: display,
		Detail: "tools.browser.actionability_gate is set to visible_only, so the only check that ran was " +
			"chromedp's visibility wait and the element never became visible within the budget — " +
			"stability, enabledness and hit-testability were not evaluated at all",
		Tool: toolName,
	}
}
