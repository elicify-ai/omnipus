package browser

import (
	"context"
	"errors"
)

// ReleaseInputSourceContext joins cleanup for an already-canceled input source.
// Callers must cancel the source and stop its dispatcher before calling this.
func (r *LiveViewRegistry) ReleaseInputSourceContext(ctx context.Context, sessionID string, source context.Context) error {
	if !inputSourceEnded(source) {
		return errors.New("browser live: input source must be canceled before draining")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	lv, ok := r.lookup(r.resolveSessionID(sessionID))
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, interactiveInputTimeout)
	defer cancel()
	// This also waits for a press that is on its way, because it is noted before it goes
	// out. The callback of the source does the same; either may win.
	return lv.releaseSource(ctx, source)
}

// ReleaseViewerInputContext lets go of the keys and mouse buttons that the viewer
// holds down. What another viewer or an agent holds stays held.
func (r *LiveViewRegistry) ReleaseViewerInputContext(ctx context.Context, sessionID, viewerID string) error {
	lv, ok := r.lookup(r.resolveSessionID(sessionID))
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, interactiveInputTimeout)
	defer cancel()
	leave, err := lv.enterInput(ctx, viewerID)
	if err != nil {
		return err
	}
	defer leave()
	lv.mu.Lock()
	state := lv.inputStateLocked()
	for id := range state.held {
		if id.viewer == viewerID {
			state.pendingRelease[id] = true
		}
	}
	lv.mu.Unlock()
	return lv.flushPendingInput(ctx, viewerID)
}
