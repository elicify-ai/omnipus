package browser

import (
	"context"
	"fmt"
	"os"
	"time"
)

// A document lifetime is independent of viewport generations. The caller proves
// a new-document paint and measures under the live command gate before completing.
type captureDocumentTransition struct { // not-wire-format: capture-local document lifetime.
	ctx               context.Context
	cancel            context.CancelFunc
	targetID          string
	sourceGeneration  uint64
	pendingGeneration uint64
	paintPicture      uint32
	paintSampled      bool
	paintAt           time.Time
	ingestEpoch       uint64
	ingestOffer       uint64
}

func (cs *CaptureSession) beginDocumentTransition(targetID string) (*captureDocumentTransition, error) {
	return cs.beginDocumentTransitionWhen(targetID, nil)
}

// allowed executes under cs.mu and must only inspect immutable identity or
// cancellation state. It must never acquire manager/view locks or perform I/O.
func (cs *CaptureSession) beginDocumentTransitionWhen(targetID string, allowed func() bool) (*captureDocumentTransition, error) {
	tabID := cs.shownTabID(targetID)
	cs.mu.Lock()
	if cs.stopped {
		cs.mu.Unlock()
		return nil, context.Canceled
	}
	if allowed != nil && !allowed() {
		cs.mu.Unlock()
		return nil, ErrStaleCaptureFrame
	}
	previous := cs.frames.snapshot()
	scale := previous.Geometry.Scale
	if scale == 0 {
		scale = 1
	}
	if _, err := cs.frames.beginForced(captureFrameGeometry{TargetID: targetID, TabID: tabID, Scale: scale}); err != nil {
		cs.mu.Unlock()
		return nil, err
	}
	superseding, replaced := cs.documentPendingLocked(), cs.documentTransition
	cs.retireDocumentTransitionLocked()
	ctx, cancel := context.WithCancel(context.Background())
	token := &captureDocumentTransition{ctx: ctx, cancel: cancel, targetID: targetID, ingestEpoch: cs.ingestEpoch, ingestOffer: cs.ingestOfferID}
	if previous.Geometry.TargetID == targetID {
		if !superseding {
			token.sourceGeneration = previous.Generation
		} else if replaced != nil && replaced.targetID == targetID && replaced.ingestEpoch == token.ingestEpoch && replaced.ingestOffer == token.ingestOffer {
			token.sourceGeneration = replaced.sourceGeneration
		}
	}
	token.pendingGeneration = cs.frames.snapshot().Generation
	cs.documentTransition = token
	cs.replaceFrameLifetimeLocked()
	cs.resetCaptureHealthForFrameLocked()
	event := cs.claimFramePublicationLocked()
	frame, notify := cs.frameStateLocked(), cs.onFrameState
	cs.mu.Unlock()
	if event.Version != 0 {
		cs.emitVideoHealth(event)
	}
	if notify != nil {
		notify(frame)
	}
	return token, nil
}

// Completion always creates a fresh generation: hidden pending geometry and
// measured geometry must never share one immutable wire identity. The token's
// context ends here; subsequent recapture uses the caller's original lifetime.
func (cs *CaptureSession) completeDocumentTransition(token *captureDocumentTransition, width, height int, scale float64) (CaptureFrameState, error) {
	cs.mu.Lock()
	if !cs.documentTransitionCurrentLocked(token) {
		cs.mu.Unlock()
		return CaptureFrameState{}, ErrStaleCaptureFrame
	}
	if width <= 0 || height <= 0 {
		cs.mu.Unlock()
		return CaptureFrameState{}, fmt.Errorf("capture session: document geometry must be measured")
	}
	// This is after paint and geometry proof, but before starting the new feed.
	// The relay may wait for a packet writer, so never sample with cs.mu held.
	var lastPicture uint32
	var haveFloor bool
	if cs.documentFloorSourceCurrentLocked(token) {
		cs.mu.Unlock()
		lastPicture, haveFloor = cs.sampleDocumentPictureFloor(token)
		cs.mu.Lock()
		if !cs.documentTransitionCurrentLocked(token) {
			cs.mu.Unlock()
			return CaptureFrameState{}, ErrStaleCaptureFrame
		}
		haveFloor = haveFloor && cs.documentFloorSourceCurrentLocked(token)
	}
	measureLine("sampled", "have", haveFloor, "last", lastPicture, "paintHave", token.paintSampled, "paintLast", token.paintPicture, "laterMs", int32(lastPicture-token.paintPicture)/90, "afterPaintMs", time.Since(token.paintAt).Milliseconds(), "source", token.sourceGeneration, "pending", token.pendingGeneration)
	if haveFloor && token.paintSampled {
		lastPicture = token.paintPicture
	}
	next, err := cs.frames.beginForced(captureFrameGeometry{TargetID: token.targetID, Width: width, Height: height, Scale: scale})
	if err != nil {
		cs.mu.Unlock()
		return CaptureFrameState{}, err
	}
	cs.retireDocumentTransitionLocked()
	cs.replaceFrameLifetimeLocked()
	if haveFloor {
		cs.documentPictureFloor = &documentPictureFloor{generation: next.Generation, targetID: token.targetID, lastPicture: lastPicture, oldOffer: token.ingestOffer}
	}
	cs.resetCaptureHealthForFrameLocked()
	event := cs.claimFramePublicationLocked()
	frame, notify := cs.frameStateLocked(), cs.onFrameState
	cs.mu.Unlock()
	if event.Version != 0 {
		cs.emitVideoHealth(event)
	}
	if notify != nil {
		notify(frame)
	}
	return frame, nil
}

// documentFloorExtraPictures is the number of additional forwarded pictures to
// leave behind the floor after sampling at proof. No extra delay by default.
const documentFloorExtraPictures = 0

type documentPictureFloor struct {
	generation  uint64
	targetID    string
	lastPicture uint32
	oldOffer    uint64
}

// Caller holds cs.mu. Only the original pending generation and ingest may supply
// the floor; a same-target resize or a new connection cannot inherit it.
func (cs *CaptureSession) documentFloorSourceCurrentLocked(token *captureDocumentTransition) bool {
	return token.sourceGeneration != 0 && cs.frames.snapshot().Generation == token.pendingGeneration &&
		cs.ingestEpoch == token.ingestEpoch && cs.ingestOfferID == token.ingestOffer &&
		(!cs.ingestContextBound || cs.ingestBindingCtx != nil && cs.ingestBindingCtx.Err() == nil)
}

func (cs *CaptureSession) sampleDocumentPictureFloor(token *captureDocumentTransition) (uint32, bool) {
	relay, ok := cs.relay.(interface {
		CurrentVideoBoundary() (uint64, string, uint32, bool)
	})
	if !ok {
		return 0, false
	}
	read := func() (uint32, bool) {
		generation, target, timestamp, current := relay.CurrentVideoBoundary()
		return timestamp, current && generation == token.sourceGeneration && target == token.targetID
	}
	return readDocumentPictureFloor(token.ctx, read, documentFloorExtraPictures)
}

// Count distinct advancing picture timestamps, not packets or elapsed time.
// Sampling can miss an intermediate picture, which only moves the floor later.
func readDocumentPictureFloor(ctx context.Context, read func() (uint32, bool), extraPictures int) (uint32, bool) {
	last, ok := read()
	if !ok || extraPictures == 0 {
		return last, ok
	}
	ctx, cancel := context.WithTimeout(ctx, documentPaintTimeout)
	defer cancel()
	ticker := time.NewTicker(viewportSettlePollInterval)
	defer ticker.Stop()
	for extraPictures > 0 {
		select {
		case <-ctx.Done():
			return 0, false
		case <-ticker.C:
			next, ok := read()
			if !ok {
				return 0, false
			}
			if int32(next-last) > 0 {
				last = next
				extraPictures--
			}
		}
	}
	return last, true
}

func (cs *CaptureSession) documentTransitionCurrent(token *captureDocumentTransition) bool {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return cs.documentTransitionCurrentLocked(token)
}

// Caller holds cs.mu for these predicates and context-only retirement.
func (cs *CaptureSession) documentTransitionCurrentLocked(token *captureDocumentTransition) bool {
	return !cs.stopped && token != nil && token == cs.documentTransition && token.ctx.Err() == nil && token.targetID == cs.frames.snapshot().Geometry.TargetID
}
func (cs *CaptureSession) documentPendingLocked() bool { return cs.documentTransition != nil }
func (cs *CaptureSession) retireDocumentTransitionLocked() {
	if token := cs.documentTransition; token != nil {
		cs.documentTransition = nil
		token.cancel()
	}
}

func measureLine(what string, values ...any) {
	f, err := os.OpenFile("/tmp/browser-floor.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintln(f, "FLOOR", time.Now().UnixMilli(), what, fmt.Sprint(values...))
}
