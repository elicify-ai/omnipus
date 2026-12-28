package agent

import "context"

// closeDoorAfterStop takes the media off a created picture's result once Stop
// was accepted (#2310 FR-36): the picture stays saved and the call stays a
// success, but nothing is handed over and no media is saved for the call, so
// the picture can't come back later. Every other result is shown as before.
func (ex *agentLoopRunTurnToolsExecute) closeDoorAfterStop() {
	if ex.toolResult == nil || ex.toolResult.CreatedPicture == nil {
		return
	}
	if ex.rx.rr.rq.ri.rf.rt.ts.cancelFired.Load() {
		ex.toolResult.Media = nil
	}
}

// admitHandover decides the handing over of a result's media against Stop
// (#2310 FR-36). It runs after the media was looked up and the audience was
// chosen, as the last step before the media is handed over or kept for the
// call. When Stop was accepted first, a created picture loses its media like
// in closeDoorAfterStop and false comes back: the picture stays saved, is not
// shown, and no media is saved for the call. A handover admitted here stays,
// also when Stop is accepted while it is sent. Media that is not a created
// picture is always admitted.
func (ex *agentLoopRunTurnToolsExecute) admitHandover() bool {
	if ex.toolResult == nil || ex.toolResult.CreatedPicture == nil {
		return true
	}
	if ex.rx.rr.rq.ri.rf.rt.ts.admitUnlessStopped(nil) {
		return true
	}
	ex.toolResult.Media = nil
	return false
}

// handoverContext is the context the media is handed over with. A created
// picture that still waits for its place in the outgoing queue when a Stop
// becomes final is given up with the turn, so it is shown neither live nor
// after a reload (#2310 FR-36). A Stop that lets the turn finish doesn't end
// this context. Every other result keeps the context it had.
func (ex *agentLoopRunTurnToolsExecute) handoverContext() context.Context {
	if ex.toolResult == nil || ex.toolResult.CreatedPicture == nil {
		return ex.rx.ctx
	}
	return ex.rx.rr.rq.ri.rf.rt.turnCtx
}
