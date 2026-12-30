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
	var sourceGeneration uint64
	if previous.Geometry.TargetID == targetID {
		if pending := cs.documentTransition; pending == nil {
			sourceGeneration = previous.Generation
		} else if cs.documentTransitionCurrentLocked(pending) && cs.documentFloorSourceCurrentLocked(pending) {
			// Chrome may announce navigation after the command has already
			// opened a transition. The feed has not changed; only the pending
			// proof owner changes. No sampled timestamp is carried forward.
			sourceGeneration = pending.sourceGeneration
		}
	}
	next, err := cs.frames.beginForced(captureFrameGeometry{TargetID: targetID, TabID: tabID, Scale: scale})
	if err != nil {
		cs.mu.Unlock()
		return nil, err
	}
	cs.retireDocumentTransitionLocked()
	ctx, cancel := context.WithCancel(context.Background())
	token := &captureDocumentTransition{
		ctx: ctx, cancel: cancel, targetID: targetID,
		sourceGeneration: sourceGeneration, pendingGeneration: next.Generation,
		ingestEpoch: cs.ingestEpoch, ingestOffer: cs.ingestOfferID,
	}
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
		lastPicture, haveFloor = cs.readDocumentPictureFloor(token)
		cs.mu.Lock()
		if !cs.documentTransitionCurrentLocked(token) {
			cs.mu.Unlock()
			return CaptureFrameState{}, ErrStaleCaptureFrame
		}
		haveFloor = haveFloor && cs.documentFloorSourceCurrentLocked(token)
	}
	measureLine("sampled", "have", haveFloor, "last", lastPicture, "sourceGen", token.sourceGeneration, "genNow", cs.frames.snapshot().Generation, "pendingGen", token.pendingGeneration, "epochSame", cs.ingestEpoch == token.ingestEpoch, "offerNow", cs.ingestOfferID, "offerThen", token.ingestOffer, "bound", cs.ingestContextBound)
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

type documentPictureFloor struct {
	generation  uint64
	targetID    string
	lastPicture uint32
	oldOffer    uint64
}

// Caller holds cs.mu. Only the current token's pending generation and original ingest may supply
// the floor; a same-target resize or a new connection cannot inherit it.
func (cs *CaptureSession) documentFloorSourceCurrentLocked(token *captureDocumentTransition) bool {
	return token.sourceGeneration != 0 && cs.frames.snapshot().Generation == token.pendingGeneration &&
		cs.ingestEpoch == token.ingestEpoch && cs.ingestOfferID == token.ingestOffer &&
		(!cs.ingestContextBound || cs.ingestBindingCtx != nil && cs.ingestBindingCtx.Err() == nil)
}

func (cs *CaptureSession) readDocumentPictureFloor(token *captureDocumentTransition) (uint32, bool) {
	relay, ok := cs.relay.(interface {
		CurrentVideoBoundary() (uint64, string, uint32, bool)
	})
	if !ok {
		return 0, false
	}
	generation, target, timestamp, current := relay.CurrentVideoBoundary()
	measureLine("relay", "current", current, "gen", generation, "wantGen", token.sourceGeneration, "sameTarget", target == token.targetID)
	return timestamp, current && generation == token.sourceGeneration && target == token.targetID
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
	fmt.Fprintln(f, "FLOOR", time.Now().UnixMilli(), what, values)
}
