package webrtc

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
)

// maxInputSequence is JavaScript's Number.MAX_SAFE_INTEGER: the largest
// sequence value a browser can emit exactly. Typed int64 so the constant
// also compiles where int is 32 bits; there the comparison is vacuously
// satisfied, which loses nothing — the binary input decoder caps integral
// fields at math.MaxInt32 on those platforms before a frame reaches this
// queue, and no legitimate epoch comes near 2^31 counters because every
// control epoch counts reliable, hover, and barrier from zero.
const maxInputSequence int64 = 1<<53 - 1

// InputLimit is the longest an input may wait, and the longest it may run. It is
// one limit for every kind of input, also where the input is carried out.
const InputLimit = 3 * time.Second

const (
	inputDropExpired  = "reliable input queue expired"
	inputDropCapacity = "reliable input queue full"
)

const (
	heldReleaseAttempts   = 3
	heldReleaseRetryDelay = 250 * time.Millisecond
	heldReleaseFailed     = "Previous input release failed. Retry input."
)

type queuedDedicatedInput struct {
	frame                                         generated.BrowserInputFrame
	enqueued                                      time.Time
	firstReliableSeq, lastReliableSeq, inputCount int
	// refused is set for an input that keeps its place in the order but is
	// never dispatched.
	refused bool
}

// InputQueueTiming describes admitted inputs represented by one serial dispatch.
// EnqueuedAt always belongs to the oldest input, including when wheels merge.
type InputQueueTiming struct {
	EnqueuedAt       time.Time
	FirstReliableSeq int
	LastReliableSeq  int
	InputCount       int
}

// inputLane is the numbering of one control epoch. A command and the inputs
// made after it travel on different connections, so inputs of a later epoch
// can arrive, and are numbered, before their command is applied.
type inputLane struct {
	reliable, hoverSequence, barrier int
	held                             map[string]bool
}

// inputReport is one message for the panel. finished means that every input up
// to seq has ended; otherwise the inputs up to seq were dropped, and lost says
// whether any of them had not started.
type inputReport struct {
	control, seq   int
	finished, lost bool
}

type inputDropNotice struct {
	control int
	reason  string
	waited  time.Duration
}

// dedicatedInputQueue merges one reliable FIFO and one replaceable hover slot.
// Only its worker dispatches browser operations. A control change cancels that
// worker before returning; callers join done before applying the change. A drop
// replaces only the input source: the worker releases everything the old source
// held and then goes on with the same connection.
type dedicatedInputQueue struct {
	mu            sync.Mutex
	parent        context.Context
	peer, control int
	inputLane
	future         map[int]*inputLane // epochs whose command has not been applied
	paused, closed bool
	lost           bool // closing dropped an input that counts and didn't reach the browser

	work     context.Context // lifetime of the current worker
	stopWork context.CancelFunc
	done     chan struct{}
	wake     chan struct{}

	ctx     context.Context // source of the inputs being dispatched
	cancel  context.CancelCauseFunc
	outcome *inputOutcome
	retired context.Context // dropped source whose held input is not released yet

	frames               []queuedDedicatedInput
	hover                *queuedDedicatedInput
	active               *queuedDedicatedInput
	activeDeadline       time.Time
	cutOff               bool // active reached its limit and its source is canceled
	renewSource          bool // replace the source once active has ended
	activeDispatchBudget time.Duration
	expiry               *time.Timer

	drops   []inputReport // waiting inputs dropped while active still runs
	unclear int           // epoch whose cut-off input the person was told to check, -1 without one
	refused *inputReport  // refusal for too many at once, still open to merging
	outbox  []inputReport
	notices []inputDropNotice
	flushMu sync.Mutex // keeps reports in outbox order; taken before mu

	sink         func(context.Context, generated.BrowserInputFrame)
	fail         func(string)
	send         func(inputReport) error
	releaseHeld  func(ctx, retired context.Context) error
	observeDrop  func(control int, reason string, waited time.Duration)
	observeQueue func(generated.BrowserInputFrame, InputQueueTiming)
	dropNoted    map[string]bool // silent-suppression paths already reported (diagnostic)
}

// noteDropLocked reports, at most once per distinct reason per queue, a frame
// that reached submit() and was silently NOT enqueued. Those paths return ""
// — no fail(), no log — by design (duplicate suppression, control takeover),
// but each one is indistinguishable from "the SPA never sent" to an operator
// reading the gateway log. That ambiguity is exactly the shape the ui-browser
// shard's input failures wore: every hop instrumented and clean, zero frames
// dispatched, nothing anywhere saying why. One Warn line per reason bounds
// the noise while making the silent paths observable.
func (q *dedicatedInputQueue) noteDropLocked(reason, detail string) {
	if q.dropNoted == nil {
		q.dropNoted = make(map[string]bool)
	}
	if q.dropNoted[reason] {
		return
	}
	q.dropNoted[reason] = true
	dedicatedInputLogf("input frame NOT enqueued: %s (%s) — further ones are not logged", reason, detail)
}

func newDedicatedInputQueue(parent context.Context, peer, control int, sink func(context.Context, generated.BrowserInputFrame), fail func(string)) *dedicatedInputQueue {
	q := &dedicatedInputQueue{parent: parent, peer: peer, control: control, inputLane: newInputLane(), future: make(map[int]*inputLane), unclear: -1, sink: sink, fail: fail}
	q.startLocked()
	return q
}

func newInputLane() inputLane { return inputLane{held: make(map[string]bool)} }

func (q *dedicatedInputQueue) setActiveDispatchBudget(budget time.Duration) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.activeDispatchBudget = budget
}

func (q *dedicatedInputQueue) setTimingObserver(observer func(generated.BrowserInputFrame, InputQueueTiming)) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.observeQueue = observer
}

func (q *dedicatedInputQueue) startLocked() {
	q.work, q.stopWork = context.WithCancel(q.parent)
	q.done = make(chan struct{})
	q.wake = make(chan struct{}, 1)
	q.renewSourceLocked()
	go q.run(q.work, q.done, q.wake)
}

// renewSourceLocked starts a source for the inputs that follow. All inputs of
// one source see the same context: held input is recorded under it.
func (q *dedicatedInputQueue) renewSourceLocked() {
	q.outcome = &inputOutcome{}
	q.ctx, q.cancel = context.WithCancelCause(context.WithValue(q.work, inputOutcomeKey{}, q.outcome))
}

func (q *dedicatedInputQueue) run(work context.Context, done chan struct{}, wake <-chan struct{}) {
	defer close(done)
	for work.Err() == nil {
		if !q.releaseRetired(work) {
			return
		}
		if q.dispatchNext(work) {
			continue
		}
		select {
		case <-work.Done():
		case <-wake:
		}
	}
}

// dispatchNext runs the next input, if there is one, and settles its reports.
func (q *dedicatedInputQueue) dispatchNext(work context.Context) bool {
	q.mu.Lock()
	if work.Err() != nil {
		q.mu.Unlock()
		return false
	}
	if q.expireLocked(time.Now()) {
		q.armExpiryLocked()
		q.mu.Unlock()
		q.flush()
		return true
	}
	if q.retired != nil {
		q.mu.Unlock()
		return true
	}
	next := q.takeLocked()
	if next == nil {
		q.mu.Unlock()
		return false
	}
	budget := q.activeDispatchBudget
	if budget <= 0 {
		budget = InputLimit
	}
	q.active, q.activeDeadline = next, time.Now().Add(budget)
	q.outcome.refused.Store(false)
	q.outcome.unclear.Store(false)
	source, observer := q.ctx, q.observeQueue
	q.armExpiryLocked()
	q.mu.Unlock()
	if !next.refused {
		if observer != nil {
			observer(next.frame, InputQueueTiming{EnqueuedAt: next.enqueued, FirstReliableSeq: next.firstReliableSeq, LastReliableSeq: next.lastReliableSeq, InputCount: next.inputCount})
		}
		if source.Err() == nil {
			q.sink(source, next.frame)
		} else {
			ReportInputCutOff(source, false)
		}
	}
	q.mu.Lock()
	q.expireLocked(time.Now())
	if next.refused && next.frame.Kind == "mouse_up" {
		// The button it should have let go must not stay pressed.
		q.renewSource = true
	}
	q.endActiveLocked()
	q.armExpiryLocked()
	q.mu.Unlock()
	q.flush()
	return true
}

// takeLocked removes the next input of the current control epoch. Inputs whose
// command has not been applied keep waiting without holding up the others.
func (q *dedicatedInputQueue) takeLocked() *queuedDedicatedInput {
	if i := q.nextFrameLocked(); i >= 0 {
		next := q.frames[i]
		q.frames = slices.Delete(q.frames, i, i+1)
		return &next
	}
	next := q.hover
	q.hover = nil
	return next
}

func (q *dedicatedInputQueue) nextFrameLocked() int {
	return slices.IndexFunc(q.frames, func(f queuedDedicatedInput) bool { return *f.frame.ControlEpoch == q.control })
}

// endActiveLocked settles the input that has just ended, and then every drop
// that had to wait for it.
func (q *dedicatedInputQueue) endActiveLocked() {
	active, cutOff := q.active.frame, q.cutOff
	last := q.active.lastReliableSeq
	q.active, q.activeDeadline, q.cutOff = nil, time.Time{}, false
	if q.closed {
		// The person is told only once: to check, when the browser may have this one.
		q.lost = (q.lost || q.outcome.refused.Load() && CountsAsLostInput(active.Kind)) && !q.outcome.unclear.Load()
		return
	}
	if last > 0 && q.paused {
		q.settleCutOffLocked(*active.ControlEpoch, last, CountsAsLostInput(active.Kind))
	}
	if last > 0 && !q.paused {
		switch {
		case q.outcome.refused.Load() && !cutOff:
			q.refuseForRateLocked(last)
		default:
			q.reportLocked(inputReport{control: q.control, seq: last, finished: true})
			if cutOff && len(q.drops) == 0 {
				q.drops = append(q.drops, inputReport{control: q.control, seq: last})
			}
		}
	}
	q.settleLocked()
}

// settleCutOffLocked settles an input that a control change cut off or met. One that didn't
// reach the browser is lost, if it counts. When that isn't known, the person is told to
// check, and nothing dropped with it is reported as lost besides. A report covers it in any
// case, its own or that of a later input dropped with it: the panel gives up a connection
// that leaves an input without one.
func (q *dedicatedInputQueue) settleCutOffLocked(control, seq int, counts bool) {
	unclear, refused := q.outcome.unclear.Load(), q.outcome.refused.Load()
	dropped := false
	for i := range q.drops {
		if q.drops[i].control == control {
			dropped = true
			q.drops[i].lost = q.drops[i].lost && !unclear
		}
	}
	if unclear {
		q.unclear = control
	}
	if unclear || refused || dropped {
		q.dropLocked(control, seq, counts && refused)
		return
	}
	q.reportLocked(inputReport{control: control, seq: seq, finished: true})
}

// refuseForRateLocked counts an input refused for too many at once as dropped.
// Its report stays open while more inputs wait, so that a run of refusals gives
// one report, ahead of the next finished input.
func (q *dedicatedInputQueue) refuseForRateLocked(seq int) {
	if q.refused != nil {
		q.refused.seq = seq
	} else {
		q.refused = &inputReport{control: q.control, seq: seq, lost: true}
	}
	q.renewSource = true
}

// settleLocked publishes the drops once no input runs, and replaces their
// source. While paused, the control change releases held input itself.
func (q *dedicatedInputQueue) settleLocked() {
	for _, drop := range q.drops {
		q.reportLocked(drop)
	}
	q.drops = nil
	if q.refused != nil && (q.paused || q.nextFrameLocked() < 0) {
		q.outbox = append(q.outbox, *q.refused)
		q.refused = nil
	}
	if !q.renewSource || q.paused {
		q.renewSource = false
		return
	}
	q.renewSource = false
	q.cancel(nil)
	// An earlier source still waiting for its release blocks all dispatch, so
	// the one replaced here cannot have held anything.
	if q.retired == nil {
		q.retired = q.ctx
	}
	q.renewSourceLocked()
	q.wakeLocked()
}

// reportLocked queues a report behind an open rate refusal, or merges the two
// when both say that inputs were dropped before they started.
func (q *dedicatedInputQueue) reportLocked(report inputReport) {
	if refused := q.refused; refused != nil {
		q.refused = nil
		if report.lost && report.control == refused.control {
			report.seq = max(report.seq, refused.seq)
		} else {
			q.outbox = append(q.outbox, *refused)
		}
	}
	q.outbox = append(q.outbox, report)
}

// flush sends queued reports in order and passes drop notices on. It must run
// without mu: a failed send closes the connection, which takes mu again.
func (q *dedicatedInputQueue) flush() {
	q.flushMu.Lock()
	var err error
	for err == nil {
		q.mu.Lock()
		if q.closed || len(q.outbox) == 0 {
			q.outbox = nil
			q.mu.Unlock()
			break
		}
		report, send := q.outbox[0], q.send
		q.outbox = q.outbox[1:]
		q.mu.Unlock()
		if send != nil {
			err = send(report)
		}
	}
	q.flushMu.Unlock()
	if err != nil {
		dedicatedInputLogf("input report was not sent: %v", err)
		q.failWith("input data channel failed")
	}
	q.mu.Lock()
	notices, observer := q.notices, q.observeDrop
	q.notices = nil
	q.mu.Unlock()
	for _, n := range notices {
		if observer != nil {
			observer(n.control, n.reason, n.waited)
		} else {
			dedicatedInputLogf("inputs dropped: control_epoch=%d waited=%s: %s", n.control, n.waited, n.reason)
		}
	}
}

// releaseRetired releases what a dropped source held before any later input
// runs. It retries without waiting for new input, and gives the connection up
// when the release keeps failing.
func (q *dedicatedInputQueue) releaseRetired(work context.Context) bool {
	for attempt := 1; ; attempt++ {
		q.mu.Lock()
		retired, release := q.retired, q.releaseHeld
		if release == nil {
			q.retired = nil //nolint:fatcontext // Drops the kept context; no context is derived from an earlier round.
		}
		q.mu.Unlock()
		if retired == nil || release == nil {
			return true
		}
		ctx, cancel := context.WithTimeout(work, InputLimit)
		err := release(ctx, retired)
		cancel()
		if work.Err() != nil {
			return false
		}
		if err == nil {
			q.mu.Lock()
			q.retired = nil
			q.mu.Unlock()
			return true
		}
		dedicatedInputLogf("held input release failed (attempt %d of %d): %v", attempt, heldReleaseAttempts, err)
		if attempt == heldReleaseAttempts {
			q.failWith(heldReleaseFailed)
			return false
		}
		select {
		case <-work.Done():
			return false
		case <-time.After(heldReleaseRetryDelay):
		}
	}
}

func (q *dedicatedInputQueue) failWith(reason string) {
	q.close()
	if q.fail != nil {
		q.fail(reason)
	}
}

// expiryDeadlineLocked is when the running input or the oldest waiting one
// reaches its limit. An input canceled earlier has no deadline left.
func (q *dedicatedInputQueue) expiryDeadlineLocked() time.Time {
	var deadline time.Time
	if q.active != nil && !q.cutOff && !q.paused {
		deadline = q.activeDeadline
	}
	if len(q.frames) > 0 {
		if waiting := q.frames[0].enqueued.Add(InputLimit); deadline.IsZero() || waiting.Before(deadline) {
			deadline = waiting
		}
	}
	return deadline
}

// expireLocked applies the limit. A running input that reached it is cut off
// together with everything that waits. When only a waiting input reached it,
// the younger running one may finish.
func (q *dedicatedInputQueue) expireLocked(now time.Time) bool {
	switch {
	case q.closed:
		return false
	case q.active != nil && !q.cutOff && !q.paused && !now.Before(q.activeDeadline):
		q.cutOff = true
		q.cancel(nil)
		q.dropWaitingLocked(inputDropExpired, now.Sub(q.active.enqueued))
	case len(q.frames) > 0 && !now.Before(q.frames[0].enqueued.Add(InputLimit)):
		q.dropWaitingLocked(inputDropExpired, now.Sub(q.frames[0].enqueued))
	default:
		return false
	}
	return true
}

// dropWaitingLocked discards everything that waits. The report follows once the
// running input has ended, because it would otherwise claim an end for it too.
func (q *dedicatedInputQueue) dropWaitingLocked(reason string, waited time.Duration) {
	for _, f := range q.frames {
		q.dropLocked(*f.frame.ControlEpoch, f.lastReliableSeq, true)
	}
	q.frames, q.hover = nil, nil
	q.held = make(map[string]bool)
	for _, lane := range q.future {
		lane.held = make(map[string]bool)
	}
	q.renewSource = true
	q.notices = append(q.notices, inputDropNotice{control: q.control, reason: reason, waited: waited})
	if q.active == nil {
		q.settleLocked()
	}
}

// CountsAsLostInput reports whether the person hears of an input that a control command
// dropped. Letting go and moving the mouse are routine: the server lets go of
// everything held before it applies the command.
func CountsAsLostInput(kind string) bool {
	return kind != "mouse_move" && kind != "mouse_up" && kind != "key_up"
}

// dropLocked keeps one report per control epoch, because each counts by itself.
func (q *dedicatedInputQueue) dropLocked(control, seq int, lost bool) {
	lost = lost && control != q.unclear
	for i := range q.drops {
		if q.drops[i].control == control {
			q.drops[i].seq, q.drops[i].lost = max(q.drops[i].seq, seq), q.drops[i].lost || lost
			return
		}
	}
	q.drops = append(q.drops, inputReport{control: control, seq: seq, lost: lost})
}

// This timer also bounds hung sinks, independently of whether their
// implementation cooperates with its own browser-operation timeout.
func (q *dedicatedInputQueue) armExpiryLocked() {
	q.stopExpiryLocked()
	deadline := q.expiryDeadlineLocked()
	if q.closed || deadline.IsZero() {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(time.Until(deadline), func() {
		q.mu.Lock()
		if q.expiry != timer {
			q.mu.Unlock()
			return
		}
		q.expireLocked(time.Now())
		q.armExpiryLocked()
		q.mu.Unlock()
		q.flush()
	})
	q.expiry = timer
}

func (q *dedicatedInputQueue) stopExpiryLocked() {
	if q.expiry != nil {
		q.expiry.Stop()
		q.expiry = nil
	}
}

// Only a waiting tail can merge. Comparing the remaining complete frame also
// fences optional geometry and any otherwise irrelevant claims; nothing crosses
// an action, direction reversal, or held-input transition.
func mergePendingWheel(tail *queuedDedicatedInput, next generated.BrowserInputFrame) bool {
	previous := tail.frame
	if previous.Kind != "wheel" || next.Kind != "wheel" || previous.X == nil || previous.Y == nil || previous.DeltaX == nil || previous.DeltaY == nil || next.DeltaX == nil || next.DeltaY == nil || (previous.Modifiers != nil && *previous.Modifiers != 0) || (previous.Button != nil && *previous.Button != "none") {
		return false
	}
	dx, dy := *previous.DeltaX+*next.DeltaX, *previous.DeltaY+*next.DeltaY
	for _, axis := range [][2]float64{{*previous.DeltaX, *next.DeltaX}, {*previous.DeltaY, *next.DeltaY}} {
		if math.IsNaN(axis[0]) || math.IsNaN(axis[1]) || math.IsInf(axis[0], 0) || math.IsInf(axis[1], 0) || (axis[0] < 0 && axis[1] > 0) || (axis[0] > 0 && axis[1] < 0) {
			return false
		}
	}
	if math.IsInf(dx, 0) || math.IsInf(dy, 0) || math.IsNaN(dx) || math.IsNaN(dy) {
		return false
	}
	a, b := previous, next
	a.ReliableSeq, b.ReliableSeq = nil, nil
	a.DeltaX, b.DeltaX, a.DeltaY, b.DeltaY = nil, nil, nil, nil
	if !reflect.DeepEqual(a, b) {
		return false
	}
	tail.frame.DeltaX, tail.frame.DeltaY = &dx, &dy
	tail.lastReliableSeq = *next.ReliableSeq
	tail.inputCount++
	return true
}
func validInputCounter(v *int, minimum int) bool {
	return v != nil && *v >= minimum && int64(*v) <= maxInputSequence
}
func inputTransition(kind string) bool {
	return kind == "mouse_down" || kind == "mouse_up" || kind == "key_down" || kind == "key_up"
}

func (q *dedicatedInputQueue) submit(hover bool, f generated.BrowserInputFrame) {
	q.admit(hover, f, false)
}

// submitRefused gives a faulty pointer input its place in the order without
// ever dispatching it, so that the inputs around it are not affected.
func (q *dedicatedInputQueue) submitRefused(hover bool, f generated.BrowserInputFrame) {
	q.admit(hover, f, true)
}

func (q *dedicatedInputQueue) admit(hover bool, f generated.BrowserInputFrame, refused bool) {
	q.mu.Lock()
	reason := q.enqueueLocked(hover, queuedDedicatedInput{frame: f, enqueued: time.Now(), inputCount: 1, refused: refused})
	q.mu.Unlock()
	if reason != "" {
		q.failWith(reason)
		return
	}
	q.flush()
}

func (q *dedicatedInputQueue) enqueueLocked(hover bool, in queuedDedicatedInput) string {
	f := in.frame
	if q.closed || q.parent.Err() != nil {
		q.noteDropLocked("connection closed", fmt.Sprintf("closed=%t ctx_err=%v", q.closed, q.parent.Err()))
		return ""
	}
	if !validInputCounter(f.InputEpoch, 1) || !validInputCounter(f.ControlEpoch, 0) || !validInputCounter(f.GestureBarrier, 0) {
		return "invalid input identity"
	}
	if *f.InputEpoch != q.peer {
		q.noteDropLocked("input epoch mismatch", fmt.Sprintf("frame=%d queue=%d", *f.InputEpoch, q.peer))
		return ""
	}
	if hover {
		return q.enqueueHoverLocked(in)
	}
	return q.enqueueReliableLocked(in)
}

func (q *dedicatedInputQueue) enqueueHoverLocked(in queuedDedicatedInput) string {
	f := in.frame
	if f.Kind != "mouse_move" || f.ReliableSeq != nil || !validInputCounter(f.HoverSeq, 1) || (f.Modifiers != nil && *f.Modifiers != 0) || (f.Button != nil && *f.Button != "none") {
		return "invalid hover payload"
	}
	if *f.ControlEpoch != q.control || q.paused {
		q.noteDropLocked("hover outside the current control epoch", fmt.Sprintf("frame=%d queue=%d paused=%t", *f.ControlEpoch, q.control, q.paused))
		return ""
	}
	if *f.GestureBarrier != q.barrier || len(q.held) > 0 || *f.HoverSeq <= q.hoverSequence {
		q.noteDropLocked("hover not admitted", fmt.Sprintf("barrier frame=%d queue=%d held=%d hover_seq frame=%d queue=%d", *f.GestureBarrier, q.barrier, len(q.held), *f.HoverSeq, q.hoverSequence))
		return ""
	}
	q.hoverSequence = *f.HoverSeq
	if in.refused {
		return ""
	}
	q.hover = &in
	q.wakeLocked()
	return ""
}

func (q *dedicatedInputQueue) enqueueReliableLocked(in queuedDedicatedInput) string {
	f := in.frame
	switch f.Kind {
	case "mouse_move", "mouse_down", "mouse_up", "wheel", "key_down", "key_up", "text":
	default:
		return "invalid reliable payload"
	}
	if f.HoverSeq != nil || !validInputCounter(f.ReliableSeq, 1) {
		return "invalid reliable sequence"
	}
	if *f.ControlEpoch < q.control {
		// Its command round is over and its numbering is gone with it. Its report
		// waits only while an input of the same round still runs or has a report
		// that waits, and is then part of that one.
		q.dropLateLocked(f)
		return ""
	}
	lane, reason := q.laneLocked(*f.ControlEpoch)
	if reason != "" {
		return reason
	}
	if *f.ReliableSeq <= lane.reliable {
		q.noteDropLocked("reliable sequence not advancing", fmt.Sprintf("frame=%d last=%d", *f.ReliableSeq, lane.reliable))
		return ""
	}
	if *f.ReliableSeq != lane.reliable+1 {
		return "invalid reliable sequence"
	}
	nextBarrier := lane.barrier
	if inputTransition(f.Kind) {
		nextBarrier++
	}
	if int64(nextBarrier) > maxInputSequence || *f.GestureBarrier != nextBarrier {
		return "invalid gesture barrier"
	}
	lane.reliable = *f.ReliableSeq
	// A compatible pending wheel adds no waiting work, even at capacity.
	// Validate sequence/barrier first and retain the oldest queue deadline.
	if tail := len(q.frames) - 1; tail >= 0 && !in.refused && !q.frames[tail].refused && len(lane.held) == 0 && mergePendingWheel(&q.frames[tail], f) {
		return ""
	}
	lane.barrier = nextBarrier
	if inputTransition(f.Kind) {
		if *f.ControlEpoch == q.control {
			q.hover = nil
		}
		lane.holdLocked(f, in.refused)
	}
	in.firstReliableSeq, in.lastReliableSeq = *f.ReliableSeq, *f.ReliableSeq
	q.frames = append(q.frames, in)
	if len(q.frames) > inputQueueCapacity {
		q.dropWaitingLocked(inputDropCapacity, time.Since(q.frames[0].enqueued))
	}
	q.armExpiryLocked()
	q.wakeLocked()
	return ""
}

func (q *dedicatedInputQueue) dropLateLocked(f generated.BrowserInputFrame) {
	control, seq, lost := *f.ControlEpoch, *f.ReliableSeq, CountsAsLostInput(f.Kind)
	q.noteDropLocked("control epoch is over", fmt.Sprintf("frame=%d queue=%d", control, q.control))
	running := q.active != nil && *q.active.frame.ControlEpoch == control
	if running || slices.ContainsFunc(q.drops, func(r inputReport) bool { return r.control == control }) {
		q.dropLocked(control, seq, lost)
		return
	}
	q.outbox = append(q.outbox, inputReport{control: control, seq: seq, lost: lost && control != q.unclear})
}

// laneLocked returns the numbering for a control epoch that is current or still
// to come. A lane outlives its dropped inputs, so their number is limited here.
func (q *dedicatedInputQueue) laneLocked(control int) (*inputLane, string) {
	if control == q.control {
		return &q.inputLane, ""
	}
	if lane := q.future[control]; lane != nil {
		return lane, ""
	}
	if len(q.future) >= inputQueueCapacity {
		return nil, "invalid input identity"
	}
	lane := newInputLane()
	q.future[control] = &lane
	return &lane, ""
}

// holdLocked follows which keys and buttons the accepted inputs leave pressed.
func (l *inputLane) holdLocked(f generated.BrowserInputFrame, refused bool) {
	key := "key:"
	if f.Code != nil {
		key += *f.Code
	} else if f.Key != nil {
		key += *f.Key
	}
	if f.Kind == "mouse_down" || f.Kind == "mouse_up" {
		key = "button:"
		if f.Button != nil {
			key += *f.Button
		}
	}
	switch f.Kind {
	case "key_down", "mouse_down":
		if !refused {
			l.held[key] = true
		}
	default:
		delete(l.held, key)
	}
}

func (q *dedicatedInputQueue) wakeLocked() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *dedicatedInputQueue) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.cancel(errInputCutOff) // before stopWork, or the source would take over its cause
	q.stopWork()
	q.lost = q.lost || slices.ContainsFunc(q.frames, func(f queuedDedicatedInput) bool { return CountsAsLostInput(f.frame.Kind) }) ||
		slices.ContainsFunc(q.drops, func(d inputReport) bool { return d.lost })
	q.frames, q.hover = nil, nil
	q.drops, q.refused, q.outbox = nil, nil, nil
	q.stopExpiryLocked()
}

// pause retires the current control epoch. Inputs that were waiting for exactly
// this command, or for a later one, keep waiting.
func (q *dedicatedInputQueue) pause(next int) (context.Context, <-chan struct{}, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.parent.Err() != nil || next != q.control+1 || int64(next) > maxInputSequence {
		return nil, nil, errors.New("invalid control epoch")
	}
	q.paused = true
	q.cancel(errInputCutOff) // before stopWork, as in close
	q.stopWork()
	// The caller releases everything held before it applies the change.
	q.retired, q.renewSource, q.hover = nil, false, nil
	kept := make([]queuedDedicatedInput, 0, len(q.frames))
	for _, f := range q.frames {
		if *f.frame.ControlEpoch < next {
			q.dropLocked(*f.frame.ControlEpoch, f.lastReliableSeq, CountsAsLostInput(f.frame.Kind))
		} else {
			kept = append(kept, f)
		}
	}
	q.frames = kept
	q.control = next
	q.inputLane = newInputLane()
	if lane := q.future[next]; lane != nil {
		q.inputLane = *lane
		delete(q.future, next)
	}
	if q.active == nil {
		q.settleLocked()
		// The caller holds locks that a failed send would need.
		go q.flush()
	}
	q.armExpiryLocked()
	return q.ctx, q.done, nil
}

func (q *dedicatedInputQueue) resume(next int) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.parent.Err() != nil || !q.paused || next != q.control {
		return errors.New("input epoch is not resumable")
	}
	select {
	case <-q.done:
	default:
		return errors.New("previous input dispatch still active")
	}
	q.paused = false
	q.startLocked()
	q.armExpiryLocked()
	return nil
}
