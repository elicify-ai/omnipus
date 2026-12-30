package browser

// testViewerInputGate gives admission and cancellation probes control over
// one actual viewer's queue without changing any other viewer's queue.
func testViewerInputGate(lv *LiveView, viewer string) chan struct{} {
	lv.mu.Lock()
	defer lv.mu.Unlock()
	state := lv.inputStateLocked()
	gate := state.gates[viewer]
	if gate == nil {
		gate = make(chan struct{}, 1)
		state.gates[viewer] = gate
	}
	return gate
}
