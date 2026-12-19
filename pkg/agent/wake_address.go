package agent

import "github.com/elicify-ai/omnipus/pkg/session"

// wakeStreamAddress resolves only the turn's destination. Stored metadata is
// never rewritten. A session with an outside reply address (#1931 FR-001: a
// connector conversation with a recorded chat id) streams to it; every other
// session streams in its own web chat.
func wakeStreamAddress(meta *session.UnifiedMeta) (channel, chatID string) {
	if place, peer, _, ok := meta.OutsideReplyAddress(); ok {
		return place, peer
	}
	return "webchat", meta.ID
}
