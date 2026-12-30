package webrtc

import "sync"

// soundGate sends the shown tab's sound from its first packet, without waiting
// for its picture. A decoder that misses the first packets from a new encoder
// can play loud noise.
type soundGate struct {
	mu    sync.Mutex
	shown string // the selected tab; empty until it is known
}

func (g *soundGate) show(targetID string) {
	g.mu.Lock()
	g.shown = targetID
	g.mu.Unlock()
}

// open reports whether sound of targetID may go out. If the offer has no tab
// name or the shown tab is not yet known, there is nothing to compare.
func (g *soundGate) open(targetID string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return targetID == "" || g.shown == "" || g.shown == targetID
}

// ShowSoundOf selects which tab's sound can start a new write. The selected
// tab's sound does not wait for its picture. This only sets a value and never
// waits for a packet, so callers may hold locks. One packet (20 ms) whose
// write has already begun can still go out.
func (s *Session) ShowSoundOf(targetID string) {
	s.sound.show(targetID)
}
