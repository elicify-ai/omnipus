package agent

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
