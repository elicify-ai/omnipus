package browser

import (
	"context"
)

func inputSourceEnded(source context.Context) bool {
	return source != nil && source.Err() != nil
}

func navigationInputKind(kind string) bool {
	switch kind {
	case "navigate", "navigate_back", "reload", "stop_loading":
		return true
	default:
		return false
	}
}

// One callback is registered per original input source. Checking the source on
// each held record also lets the next input flush it before this callback runs.
func (lv *LiveView) releaseInputSource(source context.Context) {
	ctx, cancel := context.WithTimeout(context.Background(), interactiveInputTimeout)
	defer cancel()
	if err := lv.releaseSource(ctx, source); err != nil {
		lv.reportInputCleanup(err)
	}
}

// releaseSource lets go of everything that came over an ended source and is still held.
func (lv *LiveView) releaseSource(ctx context.Context, source context.Context) error {
	lv.mu.Lock()
	state := lv.inputStateLocked()
	delete(state.sources, source)
	viewers := state.viewersWith(func(id heldInputID) bool { return id.source == source })
	lv.mu.Unlock()
	return lv.releaseDueInput(ctx, viewers)
}
