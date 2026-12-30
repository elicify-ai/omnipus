package browser

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
)

// interactiveInputTimeout is the longest one input may run.
const interactiveInputTimeout = webrtc.InputLimit

// navigationInputTimeout bounds "Back", reload, stop and opening an address,
// which arrive as commands and not on the input channels.
const navigationInputTimeout = 2 * time.Second

// InteractiveInputDispatchBudget is the existing bound shared with input transport admission.
const InteractiveInputDispatchBudget = interactiveInputTimeout
const maxHeldInputsPerViewer = 256

// liveInputState uses LiveView.mu for bookkeeping. A gate serializes the browser
// commands of one viewer without holding mu during I/O. Viewers never wait for each
// other: what they share is only the note of who holds what.
type liveInputState struct {
	gates          map[string]chan struct{} // by viewer
	requests       map[*liveInputRequest]struct{}
	held           map[heldInputID]LiveInput
	agentHolds     map[context.Context]int64 // the mouse buttons that an agent holds down, by tab
	pendingRelease map[heldInputID]bool
	skipped        map[heldInputID]bool // by tab and key: somebody let go, but another one still held it
	retired        map[context.Context]bool
	abandoned      map[string]bool
	cleaning       bool
	sources        map[context.Context]bool
}
type liveInputRequest struct {
	viewer string
	target context.Context
	cancel context.CancelFunc
}
type heldInputID struct {
	target context.Context
	viewer string
	key    string
	source context.Context
}

func (lv *LiveView) inputStateLocked() *liveInputState {
	if lv.inputState == nil {
		lv.inputState = &liveInputState{
			gates:          make(map[string]chan struct{}),
			requests:       make(map[*liveInputRequest]struct{}),
			held:           make(map[heldInputID]LiveInput),
			agentHolds:     make(map[context.Context]int64),
			pendingRelease: make(map[heldInputID]bool),
			skipped:        make(map[heldInputID]bool),
			retired:        make(map[context.Context]bool),
			abandoned:      make(map[string]bool),
			sources:        make(map[context.Context]bool),
		}
	}
	return lv.inputState
}

// enterInput waits until the viewer's inputs before this one are done. leave is nil
// with an error.
func (lv *LiveView) enterInput(ctx context.Context, viewer string) (leave func(), err error) {
	lv.mu.Lock()
	state := lv.inputStateLocked()
	gate := state.gates[viewer]
	if gate == nil {
		gate = make(chan struct{}, 1)
		state.gates[viewer] = gate
	}
	lv.mu.Unlock()
	if err := acquireInputGate(ctx, gate); err != nil {
		return nil, err
	}
	return func() { <-gate }, nil
}

// dueLocked reports whether a hold has to end without its viewer letting go.
func (s *liveInputState) dueLocked(id heldInputID) bool {
	return id.target.Err() != nil || s.retired[id.target] || s.abandoned[id.viewer] || s.pendingRelease[id] || inputSourceEnded(id.source)
}

// othersHold reports whether somebody else holds the same key or button in the tab.
func (s *liveInputState) othersHold(id heldInputID) bool {
	for other, held := range s.held {
		if other != id && other.target == id.target && other.key == id.key {
			return true
		}
		if other == id && held.Kind == "mouse_down" && s.agentHolds[id.target]&buttonBits(held.Button) != 0 {
			return true
		}
	}
	return false
}

// endHold ends a hold that is over for its viewer. If it was the last one and somebody's
// release was skipped because of it, the page still has to get one: then it is due.
func (s *liveInputState) endHold(id heldInputID) {
	if s.skipped[heldInputID{target: id.target, key: id.key}] && !s.othersHold(id) {
		s.pendingRelease[id] = true
		return
	}
	delete(s.held, id)
	delete(s.pendingRelease, id)
}

// agentLetsGo ends the hold of the agent. It sends the release itself, unless a person
// holds the same button.
func (s *liveInputState) agentLetsGo(tab context.Context) {
	for id, held := range s.held {
		if id.target == tab && held.Kind == "mouse_down" && s.agentHolds[tab]&buttonBits(held.Button) != 0 {
			s.skipped[heldInputID{target: tab, key: id.key}] = true
		}
	}
	delete(s.agentHolds, tab)
}

// releaseDueInput lets go of what each of these viewers holds and should not any more,
// every viewer in their turn.
func (lv *LiveView) releaseDueInput(ctx context.Context, viewers []string) error {
	errs := make([]error, 0, len(viewers))
	for _, viewer := range viewers {
		leave, err := lv.enterInput(ctx, viewer)
		if err == nil {
			err = lv.flushPendingInput(ctx, viewer)
			leave()
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// viewersWith returns the viewers with a hold that fits.
func (s *liveInputState) viewersWith(fits func(heldInputID) bool) (viewers []string) {
	for id := range s.held {
		if fits(id) && !slices.Contains(viewers, id.viewer) {
			viewers = append(viewers, id.viewer)
		}
	}
	return viewers
}

// InputContext binds an attached viewer's input to its caller and attachment.
func (r *LiveViewRegistry) InputContext(ctx context.Context, sessionID, viewerID string, in LiveInput) error {
	sessionID = r.resolveSessionID(sessionID)
	lv, ok := r.lookup(sessionID)
	if !ok {
		return realInputError("browser live: no active live view for session %q", sessionID)
	}
	if in.Kind != "key_up" && in.Kind != "mouse_up" && r.WatchOnly() {
		return benignInputError("%w", ErrWatchOnly)
	}
	scope, cancel := context.WithCancel(ctx)
	request := &liveInputRequest{viewer: viewerID, cancel: cancel}
	lv.mu.Lock()
	if _, attached := lv.viewers[viewerID]; !attached {
		lv.mu.Unlock()
		cancel()
		return benignInputError("browser live: viewer is not attached")
	}
	lv.inputStateLocked().requests[request] = struct{}{}
	lv.mu.Unlock()
	defer func() { cancel(); lv.mu.Lock(); delete(lv.inputState.requests, request); lv.mu.Unlock() }()
	return lv.dispatchInputContext(scope, viewerID, in)
}

func (lv *LiveView) dispatchInputContext(caller context.Context, viewerID string, in LiveInput) (result error) {
	// The caller cancels a target-derived context through AfterFunc. That
	// relay may win the operation timer and turn deadline expiry into Canceled.
	// Preserve the caller's reason without masking unrelated browser failures.
	defer func() {
		if errors.Is(result, context.Canceled) || errors.Is(result, context.DeadlineExceeded) {
			if callerErr := caller.Err(); callerErr != nil {
				result = realInputError("browser live: input canceled: %w", callerErr)
			}
		}
	}()
	in.observeTiming("live_entry")
	if inputSourceEnded(in.SourceContext) {
		return realInputError("browser live: input source canceled: %w", in.SourceContext.Err())
	}
	if err := caller.Err(); err != nil {
		return realInputError("browser live: input canceled: %w", err)
	}
	if in, result = lv.preflightNavigate(caller, viewerID, in); result != nil {
		return result
	}
	budget := lv.inputBudget(caller, in.Kind)
	lv.mu.Lock()
	targetCtx := lv.inputTargetLocked(in)
	state := lv.inputStateLocked()
	if targetCtx == nil {
		allowed := lv.allowInputLocked(in.Kind)
		lv.mu.Unlock()
		if !allowed {
			return inputRateLimitError(in.Kind)
		}
		return realInputError("browser live: session is not attached")
	}
	defer func() {
		// Leaving or closing the tab ends what is on its way to it.
		if (errors.Is(result, context.Canceled) || targetCtx.Err() != nil) && result != nil && caller.Err() == nil &&
			!inputSourceEnded(in.SourceContext) && lv.inputTargetRetired(targetCtx) {
			result = inputTargetChangedError(in.Kind)
		}
	}()
	ctx, cancel := context.WithTimeout(targetCtx, budget)
	if in.Timing != nil && in.Timing.ObserveBudget != nil {
		in.Timing.ObserveBudget("live_budget", inputRemaining(ctx))
	}
	stop := context.AfterFunc(caller, cancel)
	if in.SourceContext != nil {
		stopSource := context.AfterFunc(in.SourceContext, cancel)
		defer stopSource()
	}
	request := &liveInputRequest{viewer: viewerID, target: targetCtx, cancel: cancel}
	state.requests[request] = struct{}{}
	lv.mu.Unlock()
	defer func() { stop(); cancel(); lv.mu.Lock(); delete(state.requests, request); lv.mu.Unlock() }()
	// A person's click, key or turn of the wheel does not wait for a resize or for an
	// operation on the tabs. It keeps the tab of the moment it arrived: when that one is
	// left meanwhile, the input is refused below and never goes to the next one.
	if lv.mgr != nil && navigationInputKind(in.Kind) {
		in.observeTiming("tab_gate_wait")
		release, err := lv.mgr.acquireLiveTabCommand(ctx, lv.sessionID)
		if err != nil {
			return realInputError("browser live: input canceled while waiting for tab operation: %w", err)
		}
		defer release()
		in.observeTiming("tab_gate_acquired")
	}
	in.observeTiming("input_gate_wait")
	leave, err := lv.enterInput(ctx, viewerID)
	if err != nil {
		return realInputError("browser live: input canceled while queued: %w", err)
	}
	defer leave()
	in.observeTiming("input_gate_acquired")
	if err = cmp.Or(caller.Err(), ctx.Err()); err != nil {
		return realInputError("browser live: input canceled: %w", err)
	}
	if inputSourceEnded(in.SourceContext) {
		return realInputError("browser live: input source canceled: %w", in.SourceContext.Err())
	}
	if err = lv.flushPendingInput(ctx, viewerID); err != nil {
		return realInputError("browser live: held input cleanup failed: %w", err)
	}
	if in.Kind != "mouse_move" {
		lv.startInputCleanup() // what others should have let go of; nobody waits for that
	}
	if lv.inputTargetRetired(targetCtx) {
		return inputTargetChangedError(in.Kind)
	}
	lv.mu.Lock()
	_, tracked := state.held[heldInputID{target: targetCtx, viewer: viewerID, key: inputHoldKey(in), source: in.SourceContext}]
	lv.mu.Unlock()
	releasing := in.Kind == "key_up" || in.Kind == "mouse_up"
	ownRelease := tracked && releasing && (in.TabID == webrtc.NoTabID || lv.namesTab(in, targetCtx))
	// Input is only for the tab that the person saw. A tab keeps its id, so what passes
	// here cannot end in another one. Letting go of what is held also works without an id.
	//
	// The displayed picture never decides whether input runs: a page change or a
	// missing capture leaves it on the same tab. Navigation controls and an
	// already-owned release do not depend on which tab is active either.
	if !ownRelease && (!lv.namesTab(in, targetCtx) || !navigationInputKind(in.Kind) && lv.inputTargetReplaced(targetCtx)) {
		return inputTargetChangedError(in.Kind)
	}
	lv.mu.Lock()
	allowed := ownRelease || lv.allowInputLocked(in.Kind)
	lv.mu.Unlock()
	if !allowed {
		return inputRateLimitError(in.Kind)
	}
	in.observeTiming("admission_done")
	err = lv.dispatchInputCommand(ctx, targetCtx, viewerID, in)
	if err != nil && releasing {
		// A release rejected before command delivery (for example, unavailable
		// coordinate mapping) still owes cleanup of any previously accepted hold.
		lv.recordHeldInput(targetCtx, viewerID, in, false)
	}
	return err
}

// inputTargetRetired reports whether this view has left target for another tab.
func (lv *LiveView) inputTargetRetired(target context.Context) bool {
	lv.mu.Lock()
	defer lv.mu.Unlock()
	return lv.inputStateLocked().retired[target] || lv.tabCtx != target
}

// namesTab reports whether in is for the tab target.
func (lv *LiveView) namesTab(in LiveInput, target context.Context) bool {
	return in.TabID == "" || lv.mgr != nil && lv.mgr.tabHasID(lv.sessionID, target, in.TabID)
}

// inputTargetReplaced reports whether target is no longer known to be the
// panel's active tab. That includes a panel without an entry, without an active
// tab, or with one that has ended: the manager drops its entry before it closes
// the tabs, so an old tab can still look usable. This is about the tab only,
// never about the picture.
func (lv *LiveView) inputTargetReplaced(target context.Context) bool {
	if lv.mgr == nil {
		return true
	}
	active, _, err := lv.mgr.activeTargetSnapshot(lv.sessionID)
	return err != nil || active != target
}

// Rate admission follows serialized press completion so an in-flight press
// cannot make its queued release appear unowned and therefore disposable.
func inputRateLimitError(kind string) error {
	limit := maxDiscreteInputEventsPerSecond
	if isCoalescibleInputKind(kind) {
		limit = maxCoalescibleInputEventsPerSecond
	}
	return benignInputError("%w for %s (%d/s)", errInputRateLimited, kind, limit)
}

var errInputRateLimited = errors.New("browser live: input rate limit exceeded")

// IsInputRateLimited reports whether err refused an input because too many
// came at once.
func IsInputRateLimited(err error) bool { return errors.Is(err, errInputRateLimited) }

// SetInputRateClockForTest replaces the clock of one view's one-second input
// rate window. stop puts time.Now back and may be called twice; it is nil when
// there is no such view. The rate limits, deadlines and timestamps are not
// affected. Test only: no production path calls it.
func (r *LiveViewRegistry) SetInputRateClockForTest(sessionID string, now func() time.Time) (stop func()) {
	lv, ok := r.lookup(r.resolveSessionID(sessionID))
	if !ok {
		return nil
	}
	set := func(clock func() time.Time) {
		lv.mu.Lock()
		defer lv.mu.Unlock()
		lv.inputRateClock = clock
	}
	set(now)
	return func() { set(nil) }
}

func acquireInputGate(ctx context.Context, gate chan struct{}) error {
	select {
	case gate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func inputRemaining(ctx context.Context) time.Duration {
	if deadline, ok := ctx.Deadline(); ok {
		return max(time.Until(deadline), time.Nanosecond)
	}
	return interactiveInputTimeout
}

// inputBudget is the dispatch budget for one kind of input, lowered to a
// shorter configured page timeout and to the caller's deadline.
func (lv *LiveView) inputBudget(caller context.Context, kind string) time.Duration {
	budget := interactiveInputTimeout
	if navigationInputKind(kind) {
		budget = navigationInputTimeout
	}
	if lv.mgr != nil {
		if configured := lv.mgr.PageTimeout(); configured > 0 && configured < budget {
			budget = configured
		}
	}
	if deadline, ok := caller.Deadline(); ok {
		budget = min(budget, time.Until(deadline))
	}
	return budget
}

// preflightNavigate validates a navigate's URL before dispatch (see
// validateNavigateURL); every other kind passes through untouched. A panel
// with no attached tab keeps dispatch's ordinary "not attached" refusal and
// costs no lookup. dispatchInputContext calls this first, and
// dispatchTrackedInput refuses any navigate that skipped it.
func (lv *LiveView) preflightNavigate(caller context.Context, viewerID string, in LiveInput) (LiveInput, error) {
	if in.Kind != "navigate" {
		return in, nil
	}
	lv.mu.Lock()
	target := lv.tabCtx
	lv.mu.Unlock()
	if target == nil {
		return in, nil
	}
	return lv.validateNavigateURL(caller, viewerID, target, in)
}

// lostInputError refuses an input that does not reach the page. The person hears of
// everything but the mouse moving and letting go. Those are routine: what was held is
// let go of by itself.
func lostInputError(kind string, lost error) error {
	switch kind {
	case "mouse_move", "mouse_up", "key_up":
		return benignInputError("%w", lost)
	}
	return realInputError("%w", lost)
}

// otherTabError says that an input was for a tab that is not in front any more.
type otherTabError string

func (e otherTabError) Error() string { return string(e) }

// IsOtherTabError reports whether err refused an input only because of its tab. The
// connection that brought it is fine.
func IsOtherTabError(err error) bool {
	var other otherTabError
	return errors.As(err, &other)
}

// inputTargetChangedError refuses input whose tab changed before dispatch.
// A navigate is one deliberate submission: its refusal says why the address was not
// opened and what to do (docs/browser.md, "Limits and things to watch").
// Letting go is no error: leaving a tab lets go of all that is held there.
func inputTargetChangedError(kind string) error {
	if kind == "key_up" || kind == "mouse_up" {
		return nil
	}
	if kind == "navigate" {
		return lostInputError(kind, otherTabError("browser live: navigation canceled because the active tab changed while the address was being checked; enter the address again on the tab you want"))
	}
	return lostInputError(kind, otherTabError("browser live: the tab changed at that moment, so your last click or key may not have arrived; "+
		"look at the page and do it again if it is still needed"))
}

// inputTargetLocked is the tab an input is dispatched to. A validated
// navigate stays bound to the tab it was validated for: if the shared
// browser moved to another tab meanwhile, dispatch's retirement check then
// refuses it instead of navigating the newly selected page (browser-input
// connection spec R3 — Lifetime). Every other input targets the current tab.
// Must be called with mu held.
func (lv *LiveView) inputTargetLocked(in LiveInput) context.Context {
	if in.validatedTarget != nil {
		return in.validatedTarget
	}
	return lv.tabCtx
}

// validateNavigateURL runs a live navigate's SSRF/scheme pre-check
// (BrowserManager.ValidateURL, the same gate browser_navigate applies) on the
// page-load budget, before the interactive input budget and the tab/input
// gates. The host check resolves DNS; inside the 2s navigation budget —
// shared with the gate waits — a lookup slower than that refused the user's
// navigation as "blocked by SSRF policy" (release run 39029558027, UAT-09b).
// The check stays bounded: by the caller (the gateway's command deadline),
// the input source, PageTimeout, and the target tab — the pending check is
// registered as a request on target, so retiring that tab cancels it like
// any other input bound to it. On success the returned input carries the
// validated URL and target, which dispatch requires.
func (lv *LiveView) validateNavigateURL(caller context.Context, viewerID string, target context.Context, in LiveInput) (LiveInput, error) {
	// Shape first, exactly as dispatch did before the URL gate: a malformed
	// navigate (empty URL, stray x/y) keeps its own refusal and costs no
	// lookup.
	if _, err := buildInputAction(in); err != nil {
		return in, realInputError("%w", err)
	}
	if lv.mgr == nil {
		return in, realInputError("browser live: navigate blocked: no browser manager to validate the URL")
	}
	timeout := lv.mgr.PageTimeout()
	if timeout <= 0 {
		timeout = navigationInputTimeout
	}
	ctx, cancel := context.WithTimeout(caller, timeout)
	defer cancel()
	if in.SourceContext != nil {
		stopSource := context.AfterFunc(in.SourceContext, cancel)
		defer stopSource()
	}
	lv.mu.Lock()
	state := lv.inputStateLocked()
	request := &liveInputRequest{viewer: viewerID, target: target, cancel: cancel}
	state.requests[request] = struct{}{}
	lv.mu.Unlock()
	defer func() { lv.mu.Lock(); delete(state.requests, request); lv.mu.Unlock() }()
	err := lv.mgr.ValidateURL(ctx, in.URL)
	lv.mu.Lock()
	targetChanged := state.retired[target] || lv.tabCtx != target
	lv.mu.Unlock()
	if targetChanged {
		return in, inputTargetChangedError(in.Kind)
	}
	if err != nil {
		return in, realInputError("browser live: navigate blocked: %w", err)
	}
	in.validatedNavigateURL = in.URL
	in.validatedTarget = target
	return in, nil
}

func (lv *LiveView) dispatchTrackedInput(ctx, targetCtx context.Context, viewerID string, in LiveInput) error {
	action, err := buildInputAction(in)
	if err != nil {
		return realInputError("%w", err)
	}
	// The SSRF/scheme gate ran in validateNavigateURL, before the input
	// budget. A navigate that reaches dispatch without that check (or whose
	// URL changed after it) is refused here, so no path dispatches an
	// unvalidated URL. (An empty URL never gets here: buildInputAction above
	// refuses it, so an empty validated URL can never match.)
	if in.Kind == "navigate" && in.validatedNavigateURL != in.URL {
		return realInputError("browser live: navigate blocked: URL was not validated before dispatch")
	}
	if canceledErr := ctx.Err(); canceledErr != nil {
		return realInputError("browser live: input canceled: %w", canceledErr)
	}
	hold := heldInputID{target: targetCtx, viewer: viewerID, key: inputHoldKey(in), source: in.SourceContext}
	lv.mu.Lock()
	_, heldBefore := lv.inputStateLocked().held[hold]
	lv.mu.Unlock()
	skip, buttons, modifiers, err := lv.prepareHeldInput(targetCtx, viewerID, in)
	if err != nil {
		return realInputError("%w", err)
	}
	if skip {
		return nil
	}
	if lv.mgr != nil {
		// Before it goes out: what the page does then is theirs.
		lv.mgr.personActed(lv.sessionID, targetCtx, in.Kind)
	}
	var documentWatch *liveDocumentWatch
	var documentWork *liveDocumentWork
	var historyMoved bool
	if navigationInputKind(in.Kind) {
		documentWatch, documentWork, err = lv.beginInputDocument(targetCtx)
		if err != nil {
			// Right after a tab change the picture can still be that of another tab. The
			// command is for the page, so it goes out all the same.
			logger.WarnCF("browser", "live view: the picture could not be marked as out of date before a page change",
				map[string]any{"session_id": lv.sessionID, "kind": in.Kind, "error": err.Error()})
		}
		if in.Kind == "navigate_back" {
			action = historyBackInputAction{didNavigate: &historyMoved}
		}
	}
	applyHeldInput(action, buttons, modifiers)
	in.observeTiming("cdp_start")
	if in.Timing != nil && in.Timing.ObserveBudget != nil {
		in.Timing.ObserveBudget("cdp_start", inputRemaining(ctx))
	}
	cdpStarted := time.Now()
	err = lv.runCDP(ctx, inputRemaining(ctx), action)
	cdpElapsed := time.Since(cdpStarted)
	in.observeTiming("cdp_done")
	if capture := lv.mgr.CaptureSessionForPanel(lv.sessionID); capture != nil {
		capture.noteInputPressure(in.Kind, cdpElapsed, time.Now())
	}
	// Only an explicit protocol rejection proves a press was not accepted.
	// Other transport failures have uncertain delivery; remember the possible
	// hold for cleanup without replaying the press or typed content.
	var rejection *cdproto.Error
	refused := errors.As(err, &rejection)
	if in.Reached != nil {
		*in.Reached = !refused && (in.Kind != "navigate_back" || historyMoved)
	}
	if refused || err == nil && in.Kind == "navigate_back" && !historyMoved {
		documentWatch.resumeUnchanged(documentWork)
	}
	if err == nil && in.Kind == "stop_loading" {
		documentWatch.resumeStopped(documentWork)
	}
	if !refused || in.Kind == "key_up" || in.Kind == "mouse_up" {
		lv.recordHeldInput(targetCtx, viewerID, in, err == nil)
	} else if !heldBefore {
		lv.mu.Lock()
		lv.inputState.endHold(hold)
		lv.mu.Unlock()
	}
	if in.Kind != "mouse_move" {
		lv.startInputCleanup() // a release can be due now, see endHold
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return realInputError("browser live: input dispatch failed: %w", err)
	}
	return nil
}

// applyHeldInput adds the mouse buttons and modifier keys that are held down
// to a mouse or key event that is about to be sent.
func applyHeldInput(action tabAction, buttons int64, modifiers int) {
	if mouse, ok := commandParams[input.DispatchMouseEventParams](action); ok {
		mouse.Buttons = buttons
		mouse.Modifiers = int64(modifiers)
	}
	if key, ok := commandParams[input.DispatchKeyEventParams](action); ok {
		// Windows reports AltGr as Ctrl and Alt. The panel sends text with both only for a
		// character typed with AltGr, and Chrome on Linux drops text that comes with Ctrl.
		if key.Text != "" && key.Text != "\r" && modifiers&3 == 3 {
			modifiers &^= 3
		}
		key.Modifiers = int64(modifiers)
	}
}

func inputHoldKey(in LiveInput) string {
	switch in.Kind {
	case "key_down", "key_up":
		if in.Code != "" {
			return "key:" + in.Code
		}
		if in.KeyCode > 0 {
			return fmt.Sprintf("keycode:%d", in.KeyCode)
		}
		if in.Key != "" {
			return "key:" + in.Key
		}
	case "mouse_down", "mouse_up":
		if buttonBits(in.Button) != 0 {
			return "mouse:" + in.Button
		}
	}
	return ""
}
func buttonBits(button string) int64 {
	switch button {
	case "left":
		return 1
	case "right":
		return 2
	case "middle":
		return 4
	case "back":
		return 8
	case "forward":
		return 16
	}
	return 0
}
func keyModifier(in LiveInput) int {
	switch in.Key {
	case "AltGraph":
		return 0 // it chooses another character, a held one isn't Alt
	case "Alt":
		return 1
	case "Control":
		return 2
	case "Meta":
		return 4
	case "Shift":
		return 8
	}
	switch in.Code {
	case "AltLeft", "AltRight":
		return 1
	case "ControlLeft", "ControlRight":
		return 2
	case "MetaLeft", "MetaRight":
		return 4
	case "ShiftLeft", "ShiftRight":
		return 8
	}
	return 0
}

// Called with the gate of the viewer held. A press is noted here, before it goes out:
// somebody else's release would end it otherwise.
func (lv *LiveView) prepareHeldInput(target context.Context, viewer string, in LiveInput) (bool, int64, int, error) {
	lv.mu.Lock()
	defer lv.mu.Unlock()
	state := lv.inputStateLocked()
	id := heldInputID{target: target, viewer: viewer, key: inputHoldKey(in), source: in.SourceContext}
	release := in.Kind == "key_up" || in.Kind == "mouse_up"
	if release {
		if _, owned := state.held[id]; !owned {
			return true, 0, 0, nil
		}
	}
	if others, key := state.othersHold(id), (heldInputID{target: target, key: id.key}); !others {
		delete(state.skipped, key)
	} else if release {
		// It comes up when the last one lets go of it.
		state.skipped[key] = true
		delete(state.held, id)
		delete(state.pendingRelease, id)
		return true, 0, 0, nil
	}
	ownCount, buttons := 0, state.agentHolds[target]
	mods := clampModifiers(in.Modifiers)
	if in.Kind == "key_up" {
		mods &^= keyModifier(in)
	}
	for heldID, held := range state.held {
		if heldID.viewer == viewer {
			ownCount++
		}
		if heldID.target != target {
			continue
		}
		if release && heldID == id {
			continue
		}
		buttons |= buttonBits(held.Button)
		if heldID.viewer == viewer {
			mods |= keyModifier(held) // a key that somebody else holds changes nothing here
		}
	}
	if (in.Kind == "key_down" || in.Kind == "mouse_down") && id.key != "" {
		if _, exists := state.held[id]; !exists && ownCount >= maxHeldInputsPerViewer {
			return false, 0, 0, fmt.Errorf("browser live: too many held inputs for this viewer")
		}
		buttons |= buttonBits(in.Button)
		mods |= keyModifier(in)
		state.held[id] = LiveInput{SourceContext: in.SourceContext, Kind: in.Kind, Key: in.Key, Code: in.Code, KeyCode: in.KeyCode, Button: in.Button, X: in.X, Y: in.Y, HasXY: in.HasXY}
		if in.SourceContext != nil && !state.sources[in.SourceContext] {
			state.sources[in.SourceContext] = true
			context.AfterFunc(in.SourceContext, func() { lv.releaseInputSource(in.SourceContext) })
		}
	}
	return false, buttons, mods, nil
}
func (lv *LiveView) recordHeldInput(target context.Context, viewer string, in LiveInput, confirmed bool) {
	lv.mu.Lock()
	defer lv.mu.Unlock()
	state := lv.inputStateLocked()
	id := heldInputID{target: target, viewer: viewer, key: inputHoldKey(in), source: in.SourceContext}
	switch in.Kind {
	case "key_up", "mouse_up":
		if confirmed {
			state.endHold(id)
		} else if _, exists := state.held[id]; exists {
			state.pendingRelease[id] = true
		}
	}
	if confirmed && in.HasXY {
		for heldID, held := range state.held {
			if heldID.target == target && held.Kind == "mouse_down" {
				held.X = in.X
				held.Y = in.Y
				state.held[heldID] = held
			}
		}
	}
}

// detachInput is called after membership removal. No new public request can
// enter for this viewer; cancellation covers requests that were already admitted.
func (lv *LiveView) detachInput(viewer string) {
	lv.mu.Lock()
	state := lv.inputStateLocked()
	state.abandoned[viewer] = true
	var cancels []context.CancelFunc
	for request := range state.requests {
		if request.viewer == viewer {
			cancels = append(cancels, request.cancel)
		}
	}
	lv.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), interactiveInputTimeout)
	defer cancel()
	if err := lv.releaseDueInput(ctx, []string{viewer}); err != nil {
		lv.reportInputCleanup(err)
		return
	}
	lv.mu.Lock()
	delete(state.gates, viewer)
	lv.mu.Unlock()
}

// Tab notifications can originate from event callbacks: what is held in the old tab is
// let go of without blocking the browser's event reader.
func (lv *LiveView) retireInputTarget(oldTarget, newTarget context.Context) {
	lv.mu.Lock()
	state := lv.inputStateLocked()
	maps.DeleteFunc(state.retired, func(tab context.Context, _ bool) bool { return tab.Err() != nil })
	maps.DeleteFunc(state.skipped, func(id heldInputID, _ bool) bool { return id.target.Err() != nil })
	state.retired[oldTarget] = true
	delete(state.retired, newTarget)
	for id := range state.held {
		if id.target == oldTarget {
			state.pendingRelease[id] = true // also when the tab comes back before that
		}
	}
	var cancels []context.CancelFunc
	for request := range state.requests {
		if request.target == oldTarget {
			cancels = append(cancels, request.cancel)
		}
	}
	lv.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	lv.startInputCleanup()
}

// startInputCleanup lets go of every hold that is due. There is one bounded worker at
// a time, and it ends when nothing is due any more.
func (lv *LiveView) startInputCleanup() {
	lv.mu.Lock()
	defer lv.mu.Unlock()
	state := lv.inputStateLocked()
	if state.cleaning || len(state.viewersWith(state.dueLocked)) == 0 {
		return
	}
	state.cleaning = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), interactiveInputTimeout)
		defer cancel()
		var err error
		for {
			lv.mu.Lock()
			due := state.viewersWith(state.dueLocked)
			if err != nil || len(due) == 0 {
				state.cleaning = false
				lv.mu.Unlock()
				break
			}
			lv.mu.Unlock()
			err = lv.releaseDueInput(ctx, due)
		}
		if err != nil {
			lv.reportInputCleanup(err)
		}
	}()
}

// flushPendingInput runs with the gate of the viewer held and lets go of what is due
// of theirs. Failed releases remain pending for the next operation; they are surfaced
// rather than silently lost.
func (lv *LiveView) flushPendingInput(ctx context.Context, viewer string) error {
	for {
		lv.mu.Lock()
		state := lv.inputStateLocked()
		var id heldInputID
		var held LiveInput
		found := false
		for candidate, value := range state.held {
			if candidate.viewer == viewer && state.dueLocked(candidate) {
				id, held, found = candidate, value, true
				break
			}
		}
		if !found {
			delete(state.abandoned, viewer)
			lv.mu.Unlock()
			return nil
		}
		if id.target.Err() != nil {
			delete(state.held, id)
			delete(state.pendingRelease, id)
			lv.mu.Unlock()
			continue
		}
		lv.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		if held.Kind == "key_down" {
			held.Kind = "key_up"
		} else {
			held.Kind = "mouse_up"
		}
		skip, buttons, modifiers, err := lv.prepareHeldInput(id.target, id.viewer, held)
		if err != nil {
			return err
		}
		if skip {
			continue
		}
		action, err := buildInputAction(held)
		if err != nil {
			return err
		}
		applyHeldInput(action, buttons, modifiers)
		commandCtx, cancel := context.WithTimeout(id.target, inputRemaining(ctx))
		stop := context.AfterFunc(ctx, cancel)
		err = lv.runCDP(commandCtx, inputRemaining(ctx), action)
		stop()
		cancel()
		if err != nil {
			return err
		}
		lv.recordHeldInput(id.target, id.viewer, held, true)
	}
}
func (lv *LiveView) reportInputCleanup(err error) {
	logger.WarnCF("browser", "live view: could not release held input; cleanup will retry before the next input", map[string]any{"session_id": lv.sessionID, "error": err.Error()})
}

type navigationInputAction struct{ url string }

func (a navigationInputAction) Do(ctx context.Context, s cdp.Session) error {
	r, err := cdp.Call(ctx, s, page.Navigate, page.NavigateParams{URL: a.url})
	if err != nil {
		return err
	}
	if r.ErrorText != "" {
		return fmt.Errorf("page load error %s", r.ErrorText)
	}
	return nil
}

type historyBackInputAction struct{ didNavigate *bool }

func (a historyBackInputAction) Do(ctx context.Context, s cdp.Session) error {
	history, err := cdp.Call(ctx, s, page.GetNavigationHistory, cdp.Empty{})
	if err != nil {
		return err
	}
	index, entries := history.CurrentIndex, history.Entries
	if index <= 0 || index > int64(len(entries)) {
		return nil
	}
	if a.didNavigate != nil {
		*a.didNavigate = true
	}
	_, err = cdp.Call(ctx, s, page.NavigateToHistoryEntry, page.NavigateToHistoryEntryParams{EntryID: entries[index-1].ID})
	return err
}

func (in *LiveInput) observeTiming(stage string) {
	if in.Timing != nil && in.Timing.Observe != nil {
		in.Timing.Observe(stage)
	}
}

// --- moved from live.go 2026-09-15 ---

// Input dispatches an attached viewer's event with a bounded lifetime. All
// viewers and the agent share the tab.
func (r *LiveViewRegistry) Input(sessionID, viewerID string, in LiveInput) error {
	return r.InputContext(context.Background(), sessionID, viewerID, in)
}

// LiveInputErrorKind classifies a LiveViewRegistry.Input / dispatchInput
// failure (ADR-038 finding #4) so the gateway's handleInput can decide
// whether it's worth surfacing to the user as a browser_status(error) frame.
type LiveInputErrorKind int

func (e *LiveInputError) Error() string { return e.err.Error() }

func (e *LiveInputError) Unwrap() error { return e.err }

const (
	// LiveInputErrorBenign covers expected, high-frequency rejections: people may
	// only watch here, or the per-second rate limit was hit. These are
	// routine and NOT worth a status frame — the previous behavior (Debug
	// log only, no status frame) is preserved for this kind.
	LiveInputErrorBenign LiveInputErrorKind = iota
	// LiveInputErrorReal covers everything else: no live view/session ever
	// attached, the tab context is missing, an unknown/malformed input kind,
	// or — most importantly — a genuine chromedp.Run transport failure,
	// which is the signal that the browser tab crashed or is unreachable.
	// Before this fix ALL of these were logged at Debug and invisible to the
	// user; a dead browser looked identical to a healthy, idle one.
	LiveInputErrorReal
)

// LiveInputError wraps a LiveViewRegistry.Input failure with its
// classification. Implements error (via Unwrap, so errors.Is/As still see
// through to the underlying cause).
type LiveInputError struct {
	Kind LiveInputErrorKind
	err  error
}

func benignInputError(format string, args ...any) error {
	return &LiveInputError{Kind: LiveInputErrorBenign, err: fmt.Errorf(format, args...)}
}

// ErrWatchOnly refuses input while the settings let people only watch the browser
// (tools.browser.take_control_enabled is false). The panel knows it from
// browser_status.watch_only.
var ErrWatchOnly = errors.New("browser live: people can only watch this browser")

// WatchOnly reports whether people may only watch the browser and not use it.
func (r *LiveViewRegistry) WatchOnly() bool { return !r.mgr.cfg.TakeControlEnabled }

func realInputError(format string, args ...any) error {
	return &LiveInputError{Kind: LiveInputErrorReal, err: fmt.Errorf(format, args...)}
}

// IsBenignLiveInputError reports whether err (returned by
// LiveViewRegistry.Input) is a benign, high-frequency rejection that callers
// should log quietly rather than surface to the user (ADR-038 finding #4).
// An error that isn't a *LiveInputError at all (shouldn't happen — every
// return path in this file uses the classified constructors) is treated as
// real/not-benign, the fail-safe direction for a security-adjacent surface.
func IsBenignLiveInputError(err error) bool {
	var liveErr *LiveInputError
	return errors.As(err, &liveErr) && liveErr.Kind == LiveInputErrorBenign
}

// dispatchInput is the internal compatibility entry point. Public callers use
// InputContext, which also verifies viewer attachment and binds its lifetime.
func (lv *LiveView) dispatchInput(viewerID string, in LiveInput) error {
	return lv.dispatchInputContext(context.Background(), viewerID, in)
}

// allowInputLocked applies a simple fixed-window rate limiter. Must be called
// with mu held.
// isCoalescibleInputKind reports whether a dropped event of this kind is
// self-healing: a later event of the same kind fully supersedes it. Position
// updates are; state transitions are not, and must not share their budget.
func isCoalescibleInputKind(kind string) bool {
	return kind == "mouse_move" || kind == "wheel"
}

// Input rate limiting (ADR-038 D6: "browser_input is rate-limited") is split
// into two budgets by event kind, because a single shared one made the limiter
// itself a source of the bug it was meant to be neutral about.
//
// The budget is per SESSION, not per connection — and since
// several people can use the browser together, several senders now draw from it concurrently. Under one shared
// counter a sustained pointer stream could consume the whole allowance and the
// NEXT mouse_up would be refused. A dropped mouse_move is self-healing (the
// following one supersedes it); a dropped mouse_up is not — the remote page
// keeps believing the button is held, which is a stuck drag or a runaway text
// selection with nothing in the UI explaining why.
//
// So: coalescible position kinds get a large bucket, and discrete state
// transitions get their own, which a flood of movement can no longer exhaust.
// Both remain bounded, so a runaway or malicious client is still capped.
const (
	// maxCoalescibleInputEventsPerSecond bounds mouse_move and wheel. The
	// client paces each at ~40/s (MOVE_FLUSH_MS) and coalesces both, so this
	// leaves room for several concurrent viewers plus the agent before anyone
	// is throttled. The old value of 50 sat BELOW what a single 60Hz pointer
	// stream produces on its own, so legitimate input was being dropped
	// routinely — reported as "clicks work only sometimes".
	maxCoalescibleInputEventsPerSecond = 300
	// maxDiscreteInputEventsPerSecond bounds button and key transitions. No
	// human produces anywhere near this; it exists purely to cap automation.
	maxDiscreteInputEventsPerSecond = 100
)

// allowInputLocked charges the event against the bucket for its kind and
// reports whether it may proceed. Both buckets share one fixed window.
func (lv *LiveView) allowInputLocked(kind string) bool {
	now := time.Now()
	if lv.inputRateClock != nil {
		now = lv.inputRateClock()
	}
	if now.Sub(lv.inputWindowStart) >= time.Second {
		lv.inputWindowStart = now
		lv.inputCount = 0
		lv.discreteCount = 0
	}
	if isCoalescibleInputKind(kind) {
		if lv.inputCount >= maxCoalescibleInputEventsPerSecond {
			return false
		}
		lv.inputCount++
		return true
	}
	if lv.discreteCount >= maxDiscreteInputEventsPerSecond {
		return false
	}
	lv.discreteCount++
	return true
}
