package webrtc

import "sync"

// soundGate keeps sound and picture on the same tab. A feed's sound goes out
// only while its tab is the shown one and the last whole picture sent is of
// that tab too. Around a tab change there is therefore a short silence. A new
// capture of the same tab passes at once: the last picture sent already shows
// it. A viewer who joins later can hear the shown tab shortly before its own
// first picture, but never another tab.
type soundGate struct {
	mu      sync.Mutex
	shown   string // the tab the live view shows; empty until it is known
	picture string // the tab of the last whole picture sent
}

func (g *soundGate) show(targetID string) {
	g.mu.Lock()
	g.shown = targetID
	g.mu.Unlock()
}

func (g *soundGate) pictureSent(targetID string) {
	g.mu.Lock()
	g.picture = targetID
	g.mu.Unlock()
}

// open reports whether sound of targetID may go out. An offer that names no
// tab gives nothing to compare, so its sound always passes.
func (g *soundGate) open(targetID string) bool {
	if targetID == "" {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.picture == targetID && (g.shown == "" || g.shown == targetID)
}

// ShowSoundOf names the tab the live view shows from now on. Sound of every
// other tab stops here; sound of this tab starts with its first picture. It
// only sets a value and never waits for a packet, so callers may hold locks.
// One packet (20 ms) whose write has already begun can therefore still go out.
func (s *Session) ShowSoundOf(targetID string) {
	s.sound.show(targetID)
}
