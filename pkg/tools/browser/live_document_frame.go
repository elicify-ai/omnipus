package browser

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

const documentPaintTimeout = 15 * time.Second

// errCaptureReconnecting says that nobody could be asked for the picture of the new
// document, because the capture was reconnecting.
var errCaptureReconnecting = errors.New("browser live: document recapture was not admitted while the capture was reconnecting")

// Each watch belongs to one attachment and target. Its work retains the exact
// capture/token; late browser events cannot discover and modify a replacement.
type liveDocumentWatch struct {
	lv          *LiveView
	ctx, target context.Context
	mu          sync.Mutex
	frameID     cdp.FrameID
	loaderID    cdp.LoaderID
	loadingID   cdp.LoaderID
	requestID   network.RequestID
	work        *liveDocumentWork
	events      chan liveDocumentEvent
	eventMu     sync.Mutex // serializes only the nonblocking queue producers
	observed    atomic.Uint64
	processed   atomic.Uint64
	failed      atomic.Bool
	cancel      context.CancelFunc
	spent       atomic.Pointer[liveDocumentWork] // the page change whose two rounds both failed
}

type liveDocumentEvent struct {
	sequence uint64
	value    any
}

type liveDocumentInitial struct {
	work     *liveDocumentWork
	loaderID cdp.LoaderID
}

type liveDocumentWork struct {
	cs              *CaptureSession
	token           *captureDocumentTransition
	loaderID        cdp.LoaderID
	settling        bool
	deadline        time.Time
	committed       bool
	reconciled      bool
	retried         bool
	failureReported bool
	historyURL      string // where a history navigation goes, without its fragment
	phase           uint64
	phaseCancel     context.CancelFunc
}

// Called under lv.mu. Listener registration does no browser I/O; initial
// frame discovery runs asynchronously. A tab-switch refresh already owns its
// picture transition, so that replacement watch discovers metadata only.
func (lv *LiveView) installDocumentWatchLocked(listenCtx, targetCtx context.Context, initializePicture bool) {
	lv.documentWatch = nil
	if lv.mgr == nil || chromedp.FromContext(targetCtx) == nil {
		return
	}
	ctx, cancel := context.WithCancel(listenCtx)
	w := &liveDocumentWatch{lv: lv, ctx: ctx, target: targetCtx, cancel: cancel, events: make(chan liveDocumentEvent, 128)}
	lv.documentWatch = w
	listenTab(ctx, w.enqueue)
	go func() {
		w.initialize(initializePicture)
		w.processEvents()
	}()
}

// Chrome invokes listeners on its protocol reader. Never acquire manager or
// capture locks there: a command holding such a lock may await that reader.
func (w *liveDocumentWatch) enqueue(event any) {
	switch e := event.(type) {
	case *page.EventFrameStartedNavigating, *page.EventNavigatedWithinDocument, *liveDocumentInitial:
	case *page.EventFrameNavigated:
		if e.Frame != nil && e.Frame.ParentID != "" {
			return
		}
	case *network.EventLoadingFailed:
		if e.Type != network.ResourceTypeDocument {
			return
		}
	case *network.EventRequestWillBeSent:
		if e.Type != network.ResourceTypeDocument {
			return
		}
	default:
		return
	}
	if w.ctx.Err() != nil {
		return
	}
	w.eventMu.Lock()
	defer w.eventMu.Unlock()
	entry := liveDocumentEvent{sequence: w.observed.Add(1), value: event}
	select {
	case w.events <- entry:
	default:
		if w.ctx.Err() == nil {
			w.cancel()
			go w.giveUp()
		}
	}
}

// giveUp runs on its own goroutine after the event queue was full: it takes locks
// that the protocol reader must not wait for. Events were lost, so the shown
// picture proves nothing any more: the page change opened here stays open until
// a new watch takes over. failed is set last, so that watch always comes later.
func (w *liveDocumentWatch) giveUp() {
	w.lv.mu.Lock()
	current := w.lv.documentWatch == w
	w.lv.mu.Unlock()
	cs := w.lv.mgr.CaptureSessionForPanel(w.lv.sessionID)
	active, target, err := w.lv.mgr.activeTargetSnapshot(w.lv.sessionID)
	if current && cs != nil && err == nil && active == w.target {
		_, err = cs.beginDocumentTransition(string(target))
	}
	w.failed.Store(true)
	logger.WarnCF("browser", "live view could not keep up with page changes", map[string]any{"session_id": w.lv.sessionID, "error": err})
}

// ended reports whether only a new watch can bring the picture back.
func (w *liveDocumentWatch) ended() bool {
	work := w.spent.Load()
	return w.failed.Load() || work != nil && work.cs.documentTransitionCurrent(work.token)
}

func (w *liveDocumentWatch) processEvents() {
	for {
		select {
		case <-w.ctx.Done():
			return
		case event := <-w.events:
			w.onEvent(event.value)
			w.processed.Store(event.sequence)
		}
	}
}

func (w *liveDocumentWatch) inputPending() bool {
	return w != nil && (w.failed.Load() || w.observed.Load() != w.processed.Load())
}

func (w *liveDocumentWatch) active() bool {
	if w.ctx.Err() != nil {
		return false
	}
	active, _, err := w.lv.mgr.activeTargetSnapshot(w.lv.sessionID)
	return err == nil && active == w.target
}

func (w *liveDocumentWatch) initialize(initializePicture bool) {
	ctx, cancel := context.WithTimeout(w.ctx, documentPaintTimeout)
	defer cancel()
	w.mu.Lock()
	var work *liveDocumentWork
	var beginErr error
	var phase uint64
	if initializePicture && w.work == nil {
		work, beginErr = w.beginLocked("")
		if work != nil {
			phase = work.phase
		}
	}
	w.mu.Unlock()
	if beginErr != nil {
		w.reportFailure(work, beginErr)
		return
	}
	var tree *page.FrameTree
	err := w.lv.runCDP(ctx, documentPaintTimeout, tabActionFunc(func(ctx context.Context, s cdp.Session) error {
		var err error
		tree, err = readFrameTree(ctx, s)
		return err
	}))
	if err != nil {
		if work != nil {
			w.endRound(work, phase, err)
		} else if w.lv.mgr.CaptureSessionForPanel(w.lv.sessionID) == nil {
			w.reportFailure(nil, err)
		}
		return
	}
	if tree == nil || tree.Frame == nil || !w.active() {
		return
	}
	w.mu.Lock()
	if w.frameID == "" {
		w.frameID, w.loaderID = tree.Frame.ID, tree.Frame.LoaderID
	}
	w.mu.Unlock()
	// Discover the main frame before consuming queued events, so subframes
	// can be ignored correctly. Complete this exact initial work only after
	// preceding browser events; a newer UI command also invalidates its token.
	w.enqueue(&liveDocumentInitial{work: work, loaderID: tree.Frame.LoaderID})
}

func (w *liveDocumentWatch) beginLocked(loader cdp.LoaderID) (*liveDocumentWork, error) {
	if !w.active() {
		return nil, ErrStaleCaptureFrame
	}
	cs := w.lv.mgr.CaptureSessionForPanel(w.lv.sessionID)
	if cs == nil {
		return nil, nil //nolint:nilnil // No active capture means no document work, not an operation failure.
	}
	active, target, err := w.lv.mgr.activeTargetSnapshot(w.lv.sessionID)
	if err != nil {
		return nil, err
	}
	if active != w.target {
		return nil, ErrStaleCaptureFrame
	}
	token, err := cs.beginDocumentTransitionWhen(string(target), func() bool {
		currentTarget := cs.frames.snapshot().Geometry.TargetID
		return w.ctx.Err() == nil && (currentTarget == "" || currentTarget == string(target))
	})
	if errors.Is(err, context.Canceled) {
		return nil, nil //nolint:nilnil // No active capture means no document work, not an operation failure.
	}
	if err != nil {
		return nil, err
	}
	work := &liveDocumentWork{cs: cs, token: token, loaderID: loader}
	w.work = work
	w.startPhaseLocked(work, false)
	return work, nil
}

// Navigation can wait on the network indefinitely. Paint gets its own bounded
// budget only after a committed document (or Stop recovery) can be inspected.
// Caller holds w.mu. Canceling the old phase also bounds live timer goroutines.
func (w *liveDocumentWatch) startPhaseLocked(work *liveDocumentWork, painting bool) {
	if work.phaseCancel != nil {
		work.phaseCancel()
	}
	work.phase++
	work.committed = painting
	work.deadline = time.Now().Add(documentPaintTimeout)
	ctx, cancel := context.WithCancel(work.token.ctx)
	work.phaseCancel = cancel
	go w.watchDeadline(work, work.phase, work.deadline, ctx)
}

func (w *liveDocumentWatch) watchDeadline(work *liveDocumentWork, phase uint64, deadline time.Time, phaseCtx context.Context) {
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-w.ctx.Done():
	case <-phaseCtx.Done():
	case <-timer.C:
		w.mu.Lock()
		if w.work != work || work.phase != phase || !w.owns(work) {
			w.mu.Unlock()
			return
		}
		painting := work.committed
		w.mu.Unlock()
		if painting {
			w.endRound(work, phase, fmt.Errorf("new document did not provide a confirmed picture in time"))
		} else {
			logger.InfoCF("browser", "live view navigation is still pending", map[string]any{"session_id": w.lv.sessionID})
		}
	}
}

// endRound gives a page change exactly one more round for its picture. The round
// is a record of its own, so a late failure of the first one no longer counts.
func (w *liveDocumentWatch) endRound(work *liveDocumentWork, phase uint64, err error) {
	w.reportFailure(work, err, phase)
	w.mu.Lock()
	defer w.mu.Unlock()
	if work.retried || w.work != work || work.phase != phase || !w.owns(work) {
		return
	}
	work.phaseCancel()
	next := &liveDocumentWork{cs: work.cs, token: work.token, loaderID: work.loaderID, historyURL: work.historyURL, settling: true, retried: true}
	w.work = next
	w.startPhaseLocked(next, true)
	go w.resumeUnchangedWithoutFrame(next)
}

// A page that Chrome takes back out of its memory keeps the loader of its first
// load, so its end never carries the loader of the start. The address ties them.
func (work *liveDocumentWork) restoredBy(e *page.EventFrameNavigated) bool {
	return e.Type == page.NavigationTypeBackForwardCacheRestore && work.historyURL != "" && work.historyURL == e.Frame.URL
}

// keepHistoryURL notes where a history navigation goes. Caller holds w.mu.
func (work *liveDocumentWork) keepHistoryURL(e *page.EventFrameStartedNavigating) {
	if work != nil && e.NavigationType == page.FrameStartedNavigatingNavigationTypeHistoryDifferentDocument {
		work.historyURL, _, _ = strings.Cut(e.URL, "#")
	}
}

// waitsForOther reports whether this page change is open and belongs to another
// loader than the given one. Caller holds w.mu.
func (work *liveDocumentWork) waitsForOther(loader cdp.LoaderID) bool {
	return work != nil && work.cs.documentTransitionCurrent(work.token) && work.loaderID != "" && work.loaderID != loader
}

// beginReplacementLocked begins the page change of a restored page that took the
// place of another one, and keeps the address. Caller holds w.mu.
func (w *liveDocumentWatch) beginReplacementLocked(previous *liveDocumentWork, loader cdp.LoaderID) (*liveDocumentWork, error) {
	work, err := w.beginLocked(loader)
	if work != nil {
		work.historyURL = previous.historyURL
	}
	return work, err
}

func (w *liveDocumentWatch) onEvent(event any) {
	if !w.active() {
		return
	}
	w.mu.Lock()
	var work *liveDocumentWork
	var err error
	var paint bool
	switch e := event.(type) {
	case *liveDocumentInitial:
		if e.work != nil && w.work == e.work && w.owns(e.work) && !e.work.settling {
			work = e.work
			work.loaderID = e.loaderID
			paint = true
		}
	case *page.EventFrameStartedNavigating:
		if w.frameID != "" && e.FrameID == w.frameID {
			work, err = w.beginLocked(e.LoaderID)
			work.keepHistoryURL(e)
		}
	case *network.EventRequestWillBeSent:
		if e.Type == network.ResourceTypeDocument && w.frameID != "" && e.FrameID == w.frameID {
			w.loadingID, w.requestID = e.LoaderID, e.RequestID
			work = w.work
			if work == nil || !work.cs.documentTransitionCurrent(work.token) {
				work, err = w.beginLocked(e.LoaderID)
			} else if work.loaderID == "" {
				work.loaderID = e.LoaderID
			}
		}
	case *network.EventLoadingFailed:
		work = w.work
		if work != nil && e.RequestID == w.requestID && work.loaderID == w.loadingID && work.cs.documentTransitionCurrent(work.token) {
			// Unlike frameStoppedLoading, the network failure identifies the
			// exact provisional document. An old request's failure cannot
			// reopen the page underneath a newer navigation.
			if !work.settling && w.frameID != "" {
				work.settling = true
				work.loaderID = w.loaderID
				w.startPhaseLocked(work, true)
				go w.settle(work, w.frameID, w.loaderID)
			}
		}
	case *page.EventFrameNavigated:
		if e.Frame == nil || e.Frame.ParentID != "" {
			break
		}
		w.frameID = e.Frame.ID
		work = w.work
		// A commit for an older provisional document cannot complete the
		// newer navigation that has already retired it.
		if work.waitsForOther(e.Frame.LoaderID) && !work.restoredBy(e) {
			break
		}
		// Another restored page has replaced the one being painted. That paint
		// proof can only fail now, so prove the new page. It keeps the address:
		// one more restore for it may still follow.
		replaced := work.waitsForOther(e.Frame.LoaderID) && work.settling
		w.loaderID = e.Frame.LoaderID
		if replaced {
			work, err = w.beginReplacementLocked(work, e.Frame.LoaderID)
		} else if work == nil || !work.cs.documentTransitionCurrent(work.token) {
			work, err = w.beginLocked(e.Frame.LoaderID)
		}
		if work != nil {
			work.loaderID = e.Frame.LoaderID
			paint = true
		}
	case *page.EventNavigatedWithinDocument:
		if e.FrameID == w.frameID && w.frameID != "" {
			work, err = w.beginLocked(w.loaderID)
			paint = work != nil
		}
	}
	frame := w.frameID
	if paint && !work.settling {
		work.settling = true
		w.startPhaseLocked(work, true)
		go w.settle(work, frame, work.loaderID)
	}
	w.mu.Unlock()
	if err != nil && !errors.Is(err, ErrStaleCaptureFrame) {
		w.reportFailure(work, err)
	}
}

// Explicit navigation retires the old picture before the command reaches
// Chrome. URL validation has already succeeded. Absence of capture must not
// prevent navigation from being used to recover a broken browser panel.
func (lv *LiveView) beginInputDocument(targetCtx context.Context) (*liveDocumentWatch, *liveDocumentWork, error) {
	if lv.mgr == nil {
		return nil, nil, nil
	}
	lv.mu.Lock()
	w := lv.documentWatch
	if w != nil && w.failed.Load() && lv.listenCtx != nil {
		lv.installDocumentWatchLocked(lv.listenCtx, targetCtx, true)
		w = lv.documentWatch
	}
	lv.mu.Unlock()
	if w != nil && w.target == targetCtx && w.active() {
		w.mu.Lock()
		work, err := w.beginLocked("")
		w.mu.Unlock()
		return w, work, err
	}
	cs := lv.mgr.CaptureSessionForPanel(lv.sessionID)
	if cs == nil {
		return nil, nil, nil
	}
	_, target, err := lv.mgr.activeTargetSnapshot(lv.sessionID)
	if err != nil {
		return nil, nil, err
	}
	token, err := cs.beginDocumentTransition(string(target))
	if errors.Is(err, context.Canceled) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return nil, &liveDocumentWork{cs: cs, token: token}, nil
}

// Only a proven no-op or protocol refusal uses this path. A successful
// navigation acknowledgement is never sufficient to reopen input.
func (w *liveDocumentWatch) resumeUnchanged(work *liveDocumentWork) {
	if w == nil || work == nil {
		return
	}
	w.mu.Lock()
	if w.work == work && work.cs.documentTransitionCurrent(work.token) && !work.settling {
		work.settling = true
		work.loaderID = w.loaderID
		w.startPhaseLocked(work, true)
		if w.frameID == "" {
			go w.resumeUnchangedWithoutFrame(work)
		} else {
			go w.settle(work, w.frameID, w.loaderID)
		}
	}
	w.mu.Unlock()
}

// A successful Stop acknowledges cancellation, not which document is current.
// Read Chrome's current tree before the same paint and media proof used elsewhere.
func (w *liveDocumentWatch) resumeStopped(work *liveDocumentWork) {
	if w == nil || work == nil {
		return
	}
	w.mu.Lock()
	if w.work == work && w.owns(work) && !work.settling {
		work.settling = true
		w.startPhaseLocked(work, true)
		go w.resumeUnchangedWithoutFrame(work)
	}
	w.mu.Unlock()
}

func (w *liveDocumentWatch) resumeUnchangedWithoutFrame(work *liveDocumentWork) {
	ctx, cancel := context.WithDeadline(w.ctx, work.deadline)
	stop := context.AfterFunc(work.token.ctx, cancel)
	defer cancel()
	defer stop()
	var tree *page.FrameTree
	err := w.lv.runCDP(ctx, documentPaintTimeout, tabActionFunc(func(ctx context.Context, s cdp.Session) error {
		var err error
		tree, err = readFrameTree(ctx, s)
		return err
	}))
	if err != nil {
		w.reportFailure(work, err)
		return
	}
	w.mu.Lock()
	current := tree != nil && tree.Frame != nil && w.work == work && w.owns(work)
	if current {
		w.frameID, w.loaderID = tree.Frame.ID, tree.Frame.LoaderID
		work.loaderID = tree.Frame.LoaderID
	}
	w.mu.Unlock()
	if current {
		w.settle(work, tree.Frame.ID, tree.Frame.LoaderID)
	}
}

func (w *liveDocumentWatch) owns(work *liveDocumentWork) bool {
	return w.active() && w.lv.mgr.CaptureSessionForPanel(w.lv.sessionID) == work.cs && work.cs.documentTransitionCurrent(work.token)
}

func (w *liveDocumentWatch) settle(work *liveDocumentWork, frame cdp.FrameID, loader cdp.LoaderID) {
	ctx, cancel := context.WithDeadline(w.ctx, work.deadline)
	stopToken := context.AfterFunc(work.token.ctx, cancel)
	defer cancel()
	defer stopToken()
	paint := documentPaintAction{frameID: frame, loaderID: loader}
	if !w.owns(work) {
		return
	}
	recovered := false
	for {
		measured, err := w.paintAndCaptureDocument(ctx, work, paint, stopToken)
		if errors.Is(err, ErrStaleCaptureFrame) && measured.Generation == 0 && !recovered {
			if replacement, ok, recoveryErr := w.reconcileDocument(ctx, work, paint); recoveryErr != nil {
				err = recoveryErr
			} else if ok {
				recovered, paint = true, replacement
				continue
			}
		}
		if err == nil && recovered {
			logger.InfoCF("browser", "live view document recovery", map[string]any{"outcome": "recapture_requested", "attempt": 1})
		}
		if err != nil {
			if measured.Generation != 0 && w.active() && w.lv.mgr.CaptureSessionForPanel(w.lv.sessionID) == work.cs {
				current := work.cs.FrameState()
				if current.CaptureID == measured.CaptureID && current.Generation == measured.Generation {
					// The page change is over, so this is not a failed round of it:
					// only its picture is missing.
					reconnecting := errors.Is(err, errCaptureReconnecting)
					if reconnecting && !w.pictureMissing(ctx, work.cs, measured) {
						return
					}
					w.reportFailure(nil, err)
					if reconnecting {
						work.cs.reportMissingPicture(measured)
					} else {
						work.cs.repeatRefusedPicture(measured)
					}
				}
			} else {
				w.reportFailure(work, err)
			}
		}
		return
	}
}

// pictureMissing waits for the picture that the next connection of the capture asks
// for. It is missing only when the time of the page change is over. A newer picture or
// another capture takes its place, and a watch that ends has nothing to tell.
func (w *liveDocumentWatch) pictureMissing(ctx context.Context, cs *CaptureSession, due CaptureFrameState) bool {
	ticker := time.NewTicker(viewportSettlePollInterval)
	defer ticker.Stop()
	for {
		ended := ctx.Err() // read first, so that a change just before the end still counts
		current := cs.FrameState()
		if current.Ready || current.Generation != due.Generation || w.lv.mgr.CaptureSessionForPanel(w.lv.sessionID) != cs {
			return false
		}
		if ended != nil {
			return errors.Is(ended, context.DeadlineExceeded)
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}

func (w *liveDocumentWatch) paintAndCaptureDocument(ctx context.Context, work *liveDocumentWork, paint documentPaintAction, stopToken func() bool) (CaptureFrameState, error) {
	// Paint waits outside command admission so navigation and held-key
	// cleanup remain usable while the page is slow or changing.
	if err := w.lv.runCDP(ctx, documentPaintTimeout, paint); err != nil {
		return CaptureFrameState{}, err
	}
	work.token.paintPicture, work.token.paintSampled = work.cs.sampleDocumentPictureFloor(work.token)
	work.token.paintAt = time.Now()
	var measured CaptureFrameState
	_, err := w.lv.withViewportAdmission(ctx, w.target, func(operation context.Context) (bool, error) {
		if !w.owns(work) {
			return false, ErrStaleCaptureFrame
		}
		geometry, measureErr := w.lv.measureCaptureFrame(operation, work.cs)
		if measureErr != nil {
			return false, measureErr
		}
		if verifyErr := w.lv.runCDP(operation, viewportScaleTimeout, tabActionFunc(paint.checkDocument)); verifyErr != nil {
			return false, verifyErr
		}
		if convergenceErr := w.lv.acceptViewportConvergence(operation, w.target, geometry, false); convergenceErr != nil {
			return false, convergenceErr
		}
		// Completion retires the token itself. Detach its cancellation hook
		// first; the capture's atomic token check still rejects supersession.
		if !stopToken() || ctx.Err() != nil || !w.owns(work) {
			return false, ErrStaleCaptureFrame
		}
		measured, measureErr = work.cs.completeDocumentTransition(work.token, geometry.Width, geometry.Height, geometry.Scale)
		return measureErr == nil, measureErr
	}, func(operation context.Context) error {
		connection, _ := work.cs.CurrentIngestBinding()
		if !work.cs.RecaptureFrameContext(operation, measured) {
			if work.cs.reconnecting(connection) {
				return errCaptureReconnecting
			}
			return fmt.Errorf("browser live: document recapture was not admitted")
		}
		return nil
	})
	return measured, err
}

// Reconciliation repairs only a previously committed current document. A
// provisional navigation, queued browser event, or replacement token must win.
// The fresh tree is a candidate for another complete paint proof, never input
// authorization by itself. The caller retains the original deadline.
func (w *liveDocumentWatch) reconcileDocument(ctx context.Context, work *liveDocumentWork, previous documentPaintAction) (documentPaintAction, bool, error) {
	w.mu.Lock()
	sequence := w.observed.Load()
	eligible := func() bool {
		w.lv.mu.Lock()
		currentWatch := w.lv.documentWatch == w
		w.lv.mu.Unlock()
		return currentWatch && ctx.Err() == nil && w.work == work && work.committed && !work.failureReported && w.frameID == previous.frameID && w.loaderID == previous.loaderID && work.loaderID == previous.loaderID && !w.inputPending() && w.observed.Load() == sequence && w.owns(work)
	}
	if work.reconciled || !eligible() {
		w.mu.Unlock()
		return documentPaintAction{}, false, nil
	}
	work.reconciled = true
	w.mu.Unlock()
	var tree *page.FrameTree
	err := w.lv.runCDP(ctx, time.Until(work.deadline), tabActionFunc(func(ctx context.Context, s cdp.Session) error {
		var err error
		tree, err = readFrameTree(ctx, s)
		return err
	}))
	w.mu.Lock()
	defer w.mu.Unlock()
	if err != nil {
		return documentPaintAction{}, false, err
	}
	if tree == nil || tree.Frame == nil || tree.Frame.ID != previous.frameID || tree.Frame.LoaderID == "" || tree.Frame.LoaderID == previous.loaderID || !eligible() {
		return documentPaintAction{}, false, nil
	}
	work.loaderID, w.loaderID = tree.Frame.LoaderID, tree.Frame.LoaderID
	logger.InfoCF("browser", "live view document recovery", map[string]any{"outcome": "retrying_committed_picture", "attempt": 1})
	return documentPaintAction{frameID: tree.Frame.ID, loaderID: tree.Frame.LoaderID}, true, nil
}

func (w *liveDocumentWatch) reportFailure(work *liveDocumentWork, err error, phase ...uint64) {
	if !w.active() || work != nil && !w.owns(work) {
		return
	}
	if work != nil {
		w.mu.Lock()
		if work.failureReported || w.work != work || !w.owns(work) || len(phase) > 0 && work.phase != phase[0] {
			w.mu.Unlock()
			return
		}
		work.failureReported = true
		if work.retried {
			w.spent.Store(work)
		}
		w.mu.Unlock()
	}
	logger.WarnCF("browser", "live view document refresh failed", map[string]any{"session_id": w.lv.sessionID, "error": err.Error()})
}
