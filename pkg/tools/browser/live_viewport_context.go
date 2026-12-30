package browser

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// viewportOperationTimeout is the sum of the existing maximum stage budgets:
// initial bounds plus one retry, scale, compensation, and two settle passes.
// Admission consumes this same budget; it does not add another waiting period.
const viewportOperationTimeout = 3*viewportSetTimeout + viewportScaleTimeout + 2*viewportSettleBudget

// SetViewportContext resizes an already-attached target within the caller's
// lifetime. It never starts or recreates a browser session. A true result means
// the initial bounds were acknowledged, even when a later stage was canceled.
func (r *LiveViewRegistry) SetViewportContext(caller context.Context, sessionID string, width, height int, scale float64) (bool, error) {
	if err := caller.Err(); err != nil {
		return false, err
	}
	sessionID = r.resolveSessionID(sessionID)
	lv, ok := r.lookup(sessionID)
	if !ok {
		return false, nil
	}
	lv.mu.Lock()
	tabCtx := lv.tabCtx
	lv.mu.Unlock()
	return lv.applyViewportContext(caller, tabCtx, width, height, scale)
}

// viewerSize is the window size that a viewer asks for.
type viewerSize struct {
	width, height int
	scale         float64
}

// SetViewerSizeContext fits the tab to a viewer's panel. When several people watch
// the same tab, the size that changed last counts: a viewer who repeats the size
// asked for before doesn't take it back from another one.
func (r *LiveViewRegistry) SetViewerSizeContext(ctx context.Context, sessionID, viewerID string, width, height int, scale float64) (bool, error) {
	change := &sizeChange{viewerID, viewerSize{width, height, scale}}
	applied, err := r.SetViewportContext(context.WithValue(ctx, sizeChangeKey{}, change), sessionID, width, height, scale)
	if errors.Is(err, errSizeRepeated) {
		return false, nil
	}
	if err != nil && ctx.Err() == nil {
		err = errors.Join(err, r.showPresentSize(ctx, r.resolveSessionID(sessionID)))
	}
	return applied, err
}

// KeepViewerSize remembers the size of a command that the next one has overtaken, maybe
// before it began. The next tab gets it. It changes nothing in the browser.
func (r *LiveViewRegistry) KeepViewerSize(sessionID, viewerID string, width, height int, scale float64) {
	lv, ok := r.lookup(r.resolveSessionID(sessionID))
	if !ok || validateViewport(width, height, scale) != nil {
		return
	}
	if (&sizeChange{viewerID, viewerSize{width, height, scale}}).repeats(lv) {
		return
	}
	lv.mu.Lock()
	lv.lastRequestedW, lv.lastRequestedH, lv.lastRequestedScale = width, height, scale
	lv.mu.Unlock()
}

// showPresentSize asks for a picture again after a resize that failed. The picture
// before was given up when the resize began, and the panel would wait for the next.
func (r *LiveViewRegistry) showPresentSize(ctx context.Context, sessionID string) error {
	lv, ok := r.lookup(sessionID)
	if !ok || lv.mgr == nil {
		return nil
	}
	cs := lv.mgr.CaptureSessionForPanel(sessionID)
	if cs == nil || cs.FrameState().Width > 0 {
		return nil
	}
	return r.RefreshCaptureFrameContext(ctx, sessionID, cs)
}

// sizeChange is the wish of one viewer for a size. It travels with the resize, so that
// whether it counts is decided in the same step in which the size changes.
type sizeChange struct {
	viewer string
	size   viewerSize
}

type sizeChangeKey struct{}

// errSizeRepeated ends a resize that only repeats what its viewer asked for before
// another one changed the size.
var errSizeRepeated = errors.New("browser live: this viewer asked for the same size before")

// refused forgets the wish, so that the viewer can ask for their old size again.
func (c *sizeChange) refused(lv *LiveView) {
	lv.mu.Lock()
	defer lv.mu.Unlock()
	delete(lv.sizes, c.viewer)
}

// repeats reports whether another viewer changed the size since the same wish.
func (c *sizeChange) repeats(lv *LiveView) bool {
	lv.mu.Lock()
	defer lv.mu.Unlock()
	return lv.sizes[c.viewer] == c.size && lv.sizeFrom != c.viewer && lv.sizeFrom != ""
}

// done notes that the size of the tab is that of the viewer now.
func (c *sizeChange) done(lv *LiveView) {
	lv.mu.Lock()
	defer lv.mu.Unlock()
	if _, attached := lv.viewers[c.viewer]; !attached {
		return
	}
	if lv.sizes == nil {
		lv.sizes = make(map[string]viewerSize)
	}
	lv.sizes[c.viewer], lv.sizeFrom = c.size, c.viewer
}

// shownPageSize follows the changes of the page size. A click on a picture of the size
// before would hit something else.
type shownPageSize struct {
	changing bool
	since    time.Time
}

// beginSizeChange is called before Chrome gets the command.
func (lv *LiveView) beginSizeChange() {
	lv.mu.Lock()
	defer lv.mu.Unlock()
	lv.pageSize.changing = true
}

func (lv *LiveView) endSizeChange() {
	lv.mu.Lock()
	defer lv.mu.Unlock()
	if lv.pageSize.changing {
		lv.pageSize = shownPageSize{since: time.Now()}
	}
}

// aimedAtOldSize reports whether the size is changing, or changed after the input
// arrived. It never asks for a picture: a missing one doesn't stop input.
func (lv *LiveView) aimedAtOldSize(in LiveInput) bool {
	lv.mu.Lock()
	defer lv.mu.Unlock()
	return lv.pageSize.changing || !in.ReceivedAt.IsZero() && in.ReceivedAt.Before(lv.pageSize.since)
}

func viewportContextError(caller, operation context.Context) error {
	if err := caller.Err(); err != nil {
		return err
	}
	return operation.Err()
}

// withViewportAdmission admits all viewport entry paths in the same order: manager
// tab command, then viewport mutex. A person's input goes on meanwhile. Async target
// reapplication enters here after its source callback has released admission.
func (lv *LiveView) withViewportAdmission(caller, tabCtx context.Context, work func(context.Context) (bool, error), after func(context.Context) error) (applied bool, err error) {
	if callerErr := caller.Err(); callerErr != nil {
		return false, callerErr
	}
	if tabCtx == nil {
		return false, nil
	}
	budget := viewportOperationTimeout
	if deadline, ok := caller.Deadline(); ok {
		budget = min(budget, time.Until(deadline))
	}
	operation, cancel := context.WithTimeout(tabCtx, budget)
	stop := context.AfterFunc(caller, cancel)
	defer cancel()
	defer stop()
	// Preserve the caller's error identity even when its cancellation hook
	// reaches the target-derived operation context asynchronously.
	defer func() {
		if ended := viewportContextError(caller, operation); ended != nil {
			if err == nil {
				err = fmt.Errorf("viewport completion: %w", ended)
			} else if !errors.Is(err, ended) {
				// Caller cancellation still wins, without erasing the failed stage.
				err = fmt.Errorf("%w: %w", err, ended)
			}
		}
	}()
	apply := func() (bool, error) {
		if lv.mgr != nil {
			release, admissionErr := lv.mgr.acquireLiveTabCommand(operation, lv.sessionID)
			if admissionErr != nil {
				return false, fmt.Errorf("viewport tab admission: %w", admissionErr)
			}
			defer release()
		}
		if operationErr := viewportContextError(caller, operation); operationErr != nil {
			return false, operationErr
		}
		if lv.mgr != nil {
			active, _, snapshotErr := lv.mgr.activeTargetSnapshot(lv.sessionID)
			if snapshotErr != nil {
				return false, fmt.Errorf("viewport active target lookup: %w", snapshotErr)
			}
			if active != tabCtx {
				return false, fmt.Errorf("browser live: viewport target changed before resize")
			}
		}
		// Invalidate only once browser work is admitted, while the gate is
		// still held. A canceled waiter must not erase another command's cache.
		defer func() {
			if viewportContextError(caller, operation) != nil {
				lv.invalidateCSSViewportCache()
			}
		}()
		change, _ := caller.Value(sizeChangeKey{}).(*sizeChange)
		if change != nil && change.repeats(lv) {
			return false, errSizeRepeated
		}
		done, workErr := work(operation)
		if workErr != nil && (done || errors.Is(workErr, context.DeadlineExceeded)) {
			// The window may have another size now, so the next click asks the page.
			lv.invalidateCSSViewportCache()
		}
		lv.endSizeChange()
		if change != nil && workErr == nil {
			change.done(lv)
		} else if change != nil {
			change.refused(lv)
		}
		return done, workErr
	}
	applied, err = apply()
	if err == nil && after != nil {
		err = after(operation)
	}
	return applied, err
}

// --- moved from live.go 2026-09-15 ---

// SetViewport resizes sessionID's captured tab to width x height CSS pixels
// and renders it at deviceScaleFactor. Thin wrapper: it resolves the live view
// and the tab context currently bound to it, then hands both to applyViewport,
// which carries the whole mechanism and its doc comment.
//
// Returns false if no live view exists for sessionID (nothing to resize).
func (r *LiveViewRegistry) SetViewport(sessionID string, width, height int, deviceScaleFactor float64) (bool, error) {
	return r.SetViewportContext(context.Background(), sessionID, width, height, deviceScaleFactor)
}

// CSSViewport returns sessionID's cached CSS layout viewport — SetViewport's
// Page.getLayoutMetrics read-back (including its at-most-one chrome-delta
// compensation re-read), the CDP-verified truth of the tab's actual size
// (see SetViewport's mechanism doc comment). ok is false when no live view
// exists for sessionID, or the cache is unset/invalidated (zero — either
// SetViewport has never run for this session, or its last read-back failed
// or came back degenerate; see invalidateCSSViewportCache).
//
// Follow-up to
// docs/internal/browser-viewport-input-rootcause-2026-07-31.md (measured
// 2026-07-31): the gateway's browser_ws.go handleViewport calls this right
// after a successful SetViewport so it can thread the verified dimensions
// through to CaptureSession.RecaptureAt — without them, the encoder's own
// chrome.tabs.get-based resolution can race the OS window reflow and pin
// the WebRTC stream to a stale tab size.
func (r *LiveViewRegistry) CSSViewport(sessionID string) (w, h int, ok bool) {
	sessionID = r.resolveSessionID(sessionID)
	lv, exists := r.lookup(sessionID)
	if !exists {
		return 0, 0, false
	}
	lv.mu.Lock()
	defer lv.mu.Unlock()
	if lv.cssViewportW <= 0 || lv.cssViewportH <= 0 {
		return 0, 0, false
	}
	return lv.cssViewportW, lv.cssViewportH, true
}
